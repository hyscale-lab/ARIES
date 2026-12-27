package probe

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	pb "github.com/hyscale-lab/aries/pkg/bridge/grpc/v1"
	"github.com/hyscale-lab/aries/pkg/bridge/testdata/b7/check"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/dynamicpb"
	"google.golang.org/protobuf/types/known/emptypb"
	"io"
	"maps"
	"net"
	"os"
	"sync"
	"testing"
	"time"
)

const (
	timeout     = 3 * time.Minute
	connectWait = 3 * time.Second
	window      = 64 << 10
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func want(t *testing.T, ok bool, args ...any) {
	t.Helper()
	if !ok {
		t.Fatal(args...)
	}
}

// prefix tells repeated calls of one phase apart in the audit. The driver sets it.
var callPrefix = os.Getenv("B7_PREFIX")

func call(ctx context.Context, id string) context.Context {
	return metadata.AppendToOutgoingContext(ctx, "aries-tool-call-id", callPrefix+id)
}
func code(t *testing.T, err error, c codes.Code) {
	t.Helper()
	if status.Code(err) != c {
		t.Fatalf("want %s, got %v", c, err)
	}
}
func wait(t *testing.T) {
	fmt.Println("B7_READY")
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	must(t, err)
	want(t, line == "continue\n", "bad handshake")
}
func init() {
	// The offline harness runs the same checks in a directory of the host.
	if root := os.Getenv("B7_ROOT"); root != "" {
		check.Root = root
	}
	if home := os.Getenv("B7_HOME"); home != "" {
		check.Home = home
	}
}
func TestProbe(t *testing.T) {
	phase, address := os.Getenv("B7_PHASE"), os.Getenv("B7_ADDR")
	if phase == "" {
		t.Skip("requires driver")
	}
	ctx, cancel := context.WithTimeout(t.Context(), timeout)
	defer cancel()
	switch phase {
	case "listen":
		l, err := net.Listen("tcp4", address)
		must(t, err)
		defer l.Close()
		c, err := net.DialTimeout("tcp", address, connectWait)
		must(t, err)
		c.Close()
		wait(t)
		return
	case "deny", "allow":
		conn, err := net.DialTimeout("tcp", address, connectWait)
		if err == nil {
			conn.Close()
		}
		want(t, (err == nil) == (phase == "allow"), phase, address, err)
		t.Log(phase, address, err)
		return
	}
	first := make(chan net.Conn, 1)
	var once sync.Once
	conn, err := grpc.NewClient("passthrough:///"+address, grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithNoProxy(), grpc.WithInitialWindowSize(window), grpc.WithContextDialer(func(ctx context.Context, addr string) (net.Conn, error) {
		c, err := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
		if err == nil {
			once.Do(func() { first <- c })
		}
		return c, err
	}))
	must(t, err)
	defer conn.Close()
	client := pb.NewSandboxClient(conn)
	switch phase {
	case "routes", "api", "refused", "nonroot", "relative", "setpriv", "place":
		ctx = metadata.AppendToOutgoingContext(ctx, "authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(check.User(phase))))
		values := map[string]string{}
		for _, x := range check.Cases(phase) {
			started := time.Now()
			replies, err := invoke(call(ctx, x.ID), conn, x, values)
			t.Log(x.Step, x.ID, x.Route, x.Mode, err, time.Since(started).Round(time.Millisecond))
			if phase == "routes" {
				code(t, err, codes.PermissionDenied)
			} else {
				maps.Copy(values, x.Kept(replies))
				if err := x.Result(err, replies, values); err != nil {
					// Each case reports its own result, so one run shows each expectation.
					t.Error(err)
				}
			}
		}
		if phase == "routes" {
			err := conn.Invoke(call(ctx, "unknown"), "/aries.sandbox.v1.FileTransfer/Unknown", &emptypb.Empty{}, &emptypb.Empty{})
			code(t, err, codes.Unimplemented)
			want(t, len(status.Convert(err).Details()) == 0, "unknown method returned details")
			t.Log("unknown", err)
		}
		if phase == "setpriv" {
			setprivChecks(t, ctx, conn)
		}
	case "guest":
		guestChecks(t, ctx, conn)
	case "guestloss":
		lossChecks(t, ctx, conn)
	case "files":
		files(t, ctx, client)
	case "exec":
		commands(t, ctx, client)
	case "loss":
		live := start(t, call(ctx, "lost"), client, "echo start >>"+path("invocations")+"; echo ready; read -r line", "")
		output(t, live, "ready\n")
		must(t, (<-first).Close())
		interrupted(t, live)
		peer := start(t, call(ctx, "peer"), client, "echo reconnected; exit 7", "")
		must(t, peer.CloseSend())
		want(t, finish(t, peer, "", "", peerExit, false) == "reconnected\n", "reconnect stdout")
	case "release":
		slow := start(t, call(ctx, "slow"), client, fmt.Sprintf("head -c %d /dev/zero; read -r line", check.SlowBytes), "")
		event, err := slow.Recv()
		must(t, err)
		want(t, event.GetOutput().GetSource() == pb.OutputSource_OUTPUT_SOURCE_STDOUT && len(event.GetOutput().Data) > 0, "no slow output")
		waiting := start(t, call(ctx, "waiting"), client, "echo ready; read -r line", "")
		output(t, waiting, "ready\n")
		wait(t)
		interrupted(t, slow)
		interrupted(t, waiting)
		_, err = client.Stat(call(ctx, "stale"), &pb.StatRequest{Path: check.Root})
		code(t, err, codes.Unavailable)
		t.Log("stale RPC", err)
	default:
		t.Fatal(phase)
	}
}

// invoke sends the frames of a case. It returns the status of the call and
// each reply, for the comparison of the case. It stops an open stream after
// its first event.
func invoke(ctx context.Context, conn *grpc.ClientConn, x check.Case, values map[string]string) ([]protoreflect.Message, error) {
	mode := grpc.StreamDesc{ClientStreams: x.Method.IsStreamingClient(), ServerStreams: x.Method.IsStreamingServer()}
	msgs := x.Messages(values)
	out := dynamicpb.NewMessage(x.Method.Output())
	if !mode.ClientStreams && !mode.ServerStreams {
		err := conn.Invoke(ctx, x.Route, msgs[0], out)
		return []protoreflect.Message{out}, err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stream, err := conn.NewStream(ctx, &mode, x.Route)
	if err != nil {
		return nil, err
	}
	for _, msg := range msgs {
		if err = stream.SendMsg(msg); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, err
		}
	}
	if err = stream.CloseSend(); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	var replies []protoreflect.Message
	for {
		// Each reply is a copy: the next RecvMsg writes into out again.
		if err = stream.RecvMsg(out); err != nil {
			switch {
			case err == io.EOF && len(replies) != 0:
				// The stream ended after its events: the call is complete.
				return replies, nil
			case len(replies) != 0:
				return replies, fmt.Errorf("unexpected response before %v", err)
			}
			return nil, err
		}
		replies = append(replies, proto.Clone(out).ProtoReflect())
		if x.Open {
			// The first event is the result: the stream is open. The status of
			// the canceled call follows and is the result of the case.
			cancel()
			_ = stream.RecvMsg(out)
			return replies, status.FromContextError(ctx.Err()).Err()
		}
	}
}
