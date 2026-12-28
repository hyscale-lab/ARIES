package e2b_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/filesystem"
	"github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/process"
	"github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/transfer"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

type wireFixture struct {
	process.UnimplementedProcessServer
	filesystem.UnimplementedFilesystemServer
	transfer.UnimplementedFileTransferServer
	service protoreflect.ServiceDescriptor
	cases   map[string]wireCase
}

func newWireFixture(service protoreflect.ServiceDescriptor, cases map[string]wireCase) *grpc.Server {
	fixture := &wireFixture{service: service, cases: cases}
	server := grpc.NewServer(grpc.UnaryInterceptor(fixture.unary))
	process.RegisterProcessServer(server, fixture)
	filesystem.RegisterFilesystemServer(server, fixture)
	transfer.RegisterFileTransferServer(server, fixture)
	return server
}

// The generated unary handlers decode requests before this interceptor runs.
func (f *wireFixture) unary(_ context.Context, req any, info *grpc.UnaryServerInfo, _ grpc.UnaryHandler) (any, error) {
	method, exchange, err := f.exchange(info.FullMethod)
	if err != nil {
		return nil, err
	}
	request, ok := req.(proto.Message)
	if !ok {
		return nil, fmt.Errorf("request is not a protobuf message: %T", req)
	}
	if err := checkRequest(request, exchange.requests[0]); err != nil {
		return nil, err
	}
	replyType, err := protoregistry.GlobalTypes.FindMessageByName(method.Output().FullName())
	if err != nil {
		return nil, err
	}
	reply := replyType.New().Interface()
	return reply, protojson.Unmarshal([]byte(exchange.replies[0]), reply)
}

func (f *wireFixture) exchange(path string) (protoreflect.MethodDescriptor, wireCase, error) {
	name, ok := strings.CutPrefix(path, "/"+string(f.service.FullName())+"/")
	if !ok {
		return nil, wireCase{}, fmt.Errorf("unexpected RPC path: %s", path)
	}
	method := f.service.Methods().ByName(protoreflect.Name(name))
	exchange, ok := f.cases[name]
	if !ok || method == nil {
		return nil, wireCase{}, fmt.Errorf("unexpected RPC: %s", path)
	}
	return method, exchange, nil
}

func (f *wireFixture) Connect(req *process.ConnectRequest, stream grpc.ServerStreamingServer[process.ConnectResponse]) error {
	return f.sendReplies(stream, req, &process.ConnectResponse{})
}

func (f *wireFixture) Start(req *process.StartRequest, stream grpc.ServerStreamingServer[process.StartResponse]) error {
	return f.sendReplies(stream, req, &process.StartResponse{})
}

func (f *wireFixture) WatchDir(req *filesystem.WatchDirRequest, stream grpc.ServerStreamingServer[filesystem.WatchDirResponse]) error {
	return f.sendReplies(stream, req, &filesystem.WatchDirResponse{})
}

func (f *wireFixture) StreamInput(stream grpc.ClientStreamingServer[process.StreamInputRequest, process.StreamInputResponse]) error {
	return f.receiveRequests(stream, &process.StreamInputRequest{}, &process.StreamInputResponse{})
}

func (f *wireFixture) ReadFile(req *transfer.RangeReadRequest, stream grpc.ServerStreamingServer[transfer.RangeReadResponse]) error {
	return f.sendReplies(stream, req, &transfer.RangeReadResponse{})
}

func (f *wireFixture) WriteFiles(stream grpc.ClientStreamingServer[transfer.WriteFilesRequest, transfer.WriteFilesResponse]) error {
	return f.receiveRequests(stream, &transfer.WriteFilesRequest{}, &transfer.WriteFilesResponse{})
}

func (f *wireFixture) sendReplies(stream grpc.ServerStream, request, reply proto.Message) error {
	path, _ := grpc.Method(stream.Context())
	_, exchange, err := f.exchange(path)
	if err != nil {
		return err
	}
	if err := checkRequest(request, exchange.requests[0]); err != nil {
		return err
	}
	for _, text := range exchange.replies {
		message := reply.ProtoReflect().New().Interface()
		if err := protojson.Unmarshal([]byte(text), message); err != nil {
			return err
		}
		if err := stream.SendMsg(message); err != nil {
			return err
		}
	}
	return nil
}

func (f *wireFixture) receiveRequests(stream grpc.ServerStream, request, reply proto.Message) error {
	path, _ := grpc.Method(stream.Context())
	_, exchange, err := f.exchange(path)
	if err != nil {
		return err
	}
	for _, text := range exchange.requests {
		message := request.ProtoReflect().New().Interface()
		if err := stream.RecvMsg(message); err != nil {
			return err
		}
		if err := checkRequest(message, text); err != nil {
			return err
		}
	}
	if err := stream.RecvMsg(request); !errors.Is(err, io.EOF) {
		return fmt.Errorf("end of request stream = %v, want EOF", err)
	}
	if err := protojson.Unmarshal([]byte(exchange.replies[0]), reply); err != nil {
		return err
	}
	return stream.SendMsg(reply)
}

func checkRequest(got proto.Message, text string) error {
	want := got.ProtoReflect().New().Interface()
	if err := protojson.Unmarshal([]byte(text), want); err != nil {
		return err
	}
	if !proto.Equal(got, want) {
		return fmt.Errorf("request = %v, want %v", got, want)
	}
	return nil
}
