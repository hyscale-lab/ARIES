//go:build integration

package bridge_test

import (
	"context"
	"errors"
	"io"
	"os"
	"path"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/dynamicpb"
	"google.golang.org/protobuf/types/known/emptypb"
)

func TestManagedE2BRoutes(t *testing.T) {
	data, err := os.ReadFile("grpc/e2b/testdata/upstream.pb")
	if err != nil {
		t.Fatal(err)
	}
	var set descriptorpb.FileDescriptorSet
	if err := proto.Unmarshal(data, &set); err != nil {
		t.Fatal(err)
	}
	files, err := protodesc.NewFiles(&set)
	if err != nil {
		t.Fatal(err)
	}
	f := probeFixture(t)
	s := f.newSession(t, "routes")
	guardProbe(t, s, "")
	conn := probeConn(t, s)
	want := map[string]string{}
	probe := func(route string, mode grpc.StreamDesc, request, reply proto.Message) {
		t.Helper()
		id := "route-" + path.Base(route)
		want[id] = path.Base(route)
		ctx, cancel := context.WithTimeout(probeID(conflictingUser(f.ctx), id), probeWait)
		defer cancel()
		if err := invokeProbe(ctx, conn, route, mode, request, reply); status.Code(err) != codes.PermissionDenied {
			t.Errorf("%s: expected user rejection, got %v", route, err)
		}
	}
	const processMethods, filesystemMethods = 8, 9
	for name, count := range map[protoreflect.FullName]int{"process.Process": processMethods, "filesystem.Filesystem": filesystemMethods} {
		desc, err := files.FindDescriptorByName(name)
		if err != nil {
			t.Fatal(err)
		}
		service, ok := desc.(protoreflect.ServiceDescriptor)
		if !ok || service.Methods().Len() != count {
			t.Fatalf("expected %d methods on %s", count, name)
		}
		for i := range count {
			method := service.Methods().Get(i)
			mode := grpc.StreamDesc{ClientStreams: method.IsStreamingClient(), ServerStreams: method.IsStreamingServer()}
			probe("/"+string(name)+"/"+string(method.Name()), mode, dynamicpb.NewMessage(method.Input()), dynamicpb.NewMessage(method.Output()))
		}
	}
	// Admission rejects the caller before it needs any transfer fields.
	const transfer = "/aries.sandbox.v1.FileTransfer/"
	probe(transfer+"ReadFile", grpc.StreamDesc{ServerStreams: true}, &emptypb.Empty{}, &emptypb.Empty{})
	probe(transfer+"WriteFiles", grpc.StreamDesc{ClientStreams: true}, &emptypb.Empty{}, &emptypb.Empty{})
	probe(transfer+"Compose", grpc.StreamDesc{}, &emptypb.Empty{}, &emptypb.Empty{})

	ctx, cancel := context.WithTimeout(probeID(conflictingUser(f.ctx), "unknown"), probeWait)
	defer cancel()
	err = conn.Invoke(ctx, transfer+"Unknown", &emptypb.Empty{}, &emptypb.Empty{})
	probeStatus(t, err, codes.Unimplemented)
	// A handler records admission even for a rejected request. Unknown routes do not.
	records := releaseAndReadAudit(t, context.Background(), s)
	if _, ok := records["unknown"]; ok {
		t.Error("unknown route reached a handler")
	}
	if len(records) != len(want) {
		t.Errorf("got %d handler records, want %d", len(records), len(want))
	}
	for id, operation := range want {
		if record := records[id]; record.OperationClass != operation || record.Status != "rejected" {
			t.Errorf("%s: handler=%q status=%q", id, record.OperationClass, record.Status)
		}
	}
}

func invokeProbe(ctx context.Context, conn *grpc.ClientConn, route string, mode grpc.StreamDesc, request, reply proto.Message) error {
	if !mode.ClientStreams && !mode.ServerStreams {
		return conn.Invoke(ctx, route, request, reply)
	}
	stream, err := conn.NewStream(ctx, &mode, route)
	if err != nil {
		return err
	}
	// A client stream can receive the rejection before it sends its first frame.
	if err := stream.SendMsg(request); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	if err := stream.CloseSend(); err != nil {
		return err
	}
	return stream.RecvMsg(reply)
}
