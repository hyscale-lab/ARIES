package e2b_test

import (
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/dynamicpb"
)

const (
	wireTimeout    = 5 * time.Second
	wireBufferSize = 64 << 10
)

type wireCase struct {
	clientStream bool
	serverStream bool
	requests     []string
	replies      []string
}

func TestUpstreamWire(t *testing.T) {
	pinned := loadDescriptors(t, "testdata/upstream.pb")
	runWireCases(t, pinned, "process.Process", map[string]wireCase{
		"List": {
			requests: []string{`{}`},
			replies:  []string{`{"processes":[{"config":{"cmd":"sample","args":["a b"],"envs":{"KEY":"value"},"cwd":""},"pid":73,"tag":""}]}`},
		},
		"Connect": {
			serverStream: true,
			requests:     []string{`{"process":{"tag":"job"}}`},
			replies:      []string{`{"event":{"start":{"pid":73}}}`, `{"event":{"keepalive":{}}}`},
		},
		"Start": {
			serverStream: true,
			requests:     []string{`{"process":{"cmd":"sample","args":["a b"],"cwd":""},"tag":"","stdin":false}`},
			replies: []string{
				`{"event":{"start":{"pid":73}}}`,
				`{"event":{"data":{"stdout":"AAE="}}}`,
				`{"event":{"end":{"exitCode":-2,"exited":true,"status":"done","error":""}}}`,
			},
		},
		"Update": {
			requests: []string{`{"process":{"pid":73},"pty":{"size":{"cols":80,"rows":24}}}`},
			replies:  []string{`{}`},
		},
		"StreamInput": {
			clientStream: true,
			requests:     []string{`{"start":{"process":{"pid":73}}}`, `{"data":{"input":{"stdin":"YQ=="}}}`, `{"keepalive":{}}`},
			replies:      []string{`{}`},
		},
		"SendInput": {
			requests: []string{`{"process":{"pid":73},"input":{"pty":"AAE="}}`},
			replies:  []string{`{}`},
		},
		"SendSignal": {
			requests: []string{`{"process":{"tag":"job"},"signal":"SIGNAL_SIGTERM"}`},
			replies:  []string{`{}`},
		},
		"CloseStdin": {
			requests: []string{`{"process":{"pid":73}}`},
			replies:  []string{`{}`},
		},
	})
	runWireCases(t, pinned, "filesystem.Filesystem", map[string]wireCase{
		"Stat": {
			requests: []string{`{"path":"link"}`},
			replies:  []string{`{"entry":{"name":"link","type":"FILE_TYPE_FILE","path":"/home/user/link","size":"3","mode":416,"modifiedTime":"2026-01-01T00:00:00Z","symlinkTarget":"data","metadata":{"sample":"first"},"isSymlink":true}}`},
		},
		"MakeDir": {
			requests: []string{`{"path":"dir"}`},
			replies:  []string{`{"entry":{"name":"dir","type":"FILE_TYPE_DIRECTORY"}}`},
		},
		"Move": {
			requests: []string{`{"source":"from","destination":"to"}`},
			replies:  []string{`{"entry":{"name":"to","type":"FILE_TYPE_FILE"}}`},
		},
		"ListDir": {
			requests: []string{`{"path":"dir","depth":2}`},
			replies:  []string{`{"entries":[{"name":"first"},{"name":"second"}]}`},
		},
		"Remove": {
			requests: []string{`{"path":"to"}`},
			replies:  []string{`{}`},
		},
		"WatchDir": {
			serverStream: true,
			requests:     []string{`{"path":"dir","recursive":true,"includeEntry":true,"allowNetworkMounts":true}`},
			replies:      []string{`{"start":{}}`, `{"filesystem":{"name":"data","type":"EVENT_TYPE_WRITE","entry":{"size":"3"}}}`},
		},
		"CreateWatcher": {
			requests: []string{`{"path":"dir","includeEntry":true,"allowNetworkMounts":true}`},
			replies:  []string{`{"watcherId":"watch"}`},
		},
		"GetWatcherEvents": {
			requests: []string{`{"watcherId":"watch"}`},
			replies:  []string{`{"events":[{"name":"data","type":"EVENT_TYPE_CHMOD","entry":{"mode":416}}]}`},
		},
		"RemoveWatcher": {
			requests: []string{`{"watcherId":"watch"}`},
			replies:  []string{`{}`},
		},
	})
}

func TestTransferWire(t *testing.T) {
	runWireCases(t, protoregistry.GlobalFiles, "aries.sandbox.v1.FileTransfer", map[string]wireCase{
		"ReadFile": {
			serverStream: true,
			requests:     []string{`{"path":"data","offset":"2","length":"2"}`},
			replies: []string{
				`{"header":{"size":"6","entry":{"name":"data","metadata":{"sample":"first"}}}}`,
				`{"chunk":"Yw=="}`,
				`{"chunk":"ZA=="}`,
			},
		},
		"WriteFiles": {
			clientStream: true,
			requests: []string{
				`{"header":{"path":"first","size":"2","metadata":{"sample":"first"}}}`,
				`{"chunk":"AA=="}`,
				`{"chunk":"AQ=="}`,
				`{"end":{}}`,
				`{"header":{"path":"second","size":"0"}}`,
				`{"end":{}}`,
			},
			replies: []string{`{"entries":[{"name":"first","size":"2","metadata":{"sample":"first"}},{"name":"second"}]}`},
		},
		"Compose": {
			requests: []string{`{"sourcePaths":["second","first","second"],"destination":"result"}`},
			replies:  []string{`{"entry":{"name":"result","path":"/home/user/result","type":"FILE_TYPE_FILE","size":"5"}}`},
		},
	})
}

func TestTransferReadLengthPresence(t *testing.T) {
	service := serviceDescriptor(t, protoregistry.GlobalFiles, "aries.sandbox.v1.FileTransfer")
	read := service.Methods().ByName("ReadFile")
	if read == nil {
		t.Fatal("ReadFile is not declared")
	}
	desc := read.Input()
	length := desc.Fields().ByName("length")
	if length == nil {
		t.Fatal("ReadFile request has no length field")
	}
	omitted := wireMessage(t, desc, `{"path":"data"}`)
	empty := wireMessage(t, desc, `{"path":"data","length":"0"}`)
	if omitted.Has(length) || !empty.Has(length) {
		t.Fatal("length must distinguish omission from an explicit zero")
	}
}

func runWireCases(t *testing.T, files *protoregistry.Files, name protoreflect.FullName, cases map[string]wireCase) {
	t.Helper()
	service := serviceDescriptor(t, files, name)
	if service.Methods().Len() != len(cases) {
		t.Fatalf("%s has %d methods, want %d", name, service.Methods().Len(), len(cases))
	}
	server := newWireFixture(service, cases)
	info := server.GetServiceInfo()[string(name)]
	if len(info.Methods) != len(cases) {
		t.Fatalf("%s registered %d methods, want %d", name, len(info.Methods), len(cases))
	}
	for _, registered := range info.Methods {
		exchange, ok := cases[registered.Name]
		if !ok || registered.IsClientStream != exchange.clientStream || registered.IsServerStream != exchange.serverStream {
			t.Fatalf("unexpected registered method: %+v", registered)
		}
	}
	conn := wireConn(t, server)
	for methodName, exchange := range cases {
		t.Run(string(name)+"/"+methodName, func(t *testing.T) {
			method := service.Methods().ByName(protoreflect.Name(methodName))
			if method == nil {
				t.Fatal("method missing from client descriptor")
			}
			if method.IsStreamingClient() != exchange.clientStream || method.IsStreamingServer() != exchange.serverStream {
				t.Fatal("wrong client or server stream direction")
			}
			callWireMethod(t, conn, method, exchange)
		})
	}
}

func wireConn(t *testing.T, server *grpc.Server) *grpc.ClientConn {
	t.Helper()
	listener := bufconn.Listen(wireBufferSize)
	t.Cleanup(server.Stop)
	t.Cleanup(func() { _ = listener.Close() })
	go func() { _ = server.Serve(listener) }()
	conn, err := grpc.NewClient("passthrough:///wire-fixture",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return listener.DialContext(ctx)
		}),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func callWireMethod(t *testing.T, conn *grpc.ClientConn, method protoreflect.MethodDescriptor, exchange wireCase) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), wireTimeout)
	defer cancel()
	path := "/" + string(method.Parent().FullName()) + "/" + string(method.Name())
	if !exchange.clientStream && !exchange.serverStream {
		request := wireMessage(t, method.Input(), exchange.requests[0])
		reply := dynamicpb.NewMessage(method.Output())
		if err := conn.Invoke(ctx, path, request, reply); err != nil {
			t.Fatal(err)
		}
		checkReply(t, reply, exchange.replies[0])
		return
	}
	stream, err := conn.NewStream(ctx, &grpc.StreamDesc{
		ClientStreams: exchange.clientStream,
		ServerStreams: exchange.serverStream,
	}, path)
	if err != nil {
		t.Fatal(err)
	}
	for _, request := range exchange.requests {
		if err := stream.SendMsg(wireMessage(t, method.Input(), request)); err != nil {
			t.Fatal(err)
		}
	}
	if err := stream.CloseSend(); err != nil {
		t.Fatal(err)
	}
	for _, expected := range exchange.replies {
		reply := dynamicpb.NewMessage(method.Output())
		if err := stream.RecvMsg(reply); err != nil {
			t.Fatal(err)
		}
		checkReply(t, reply, expected)
	}
	if err := stream.RecvMsg(dynamicpb.NewMessage(method.Output())); !errors.Is(err, io.EOF) {
		t.Fatalf("end of stream = %v, want EOF", err)
	}
}

func checkReply(t *testing.T, got *dynamicpb.Message, text string) {
	t.Helper()
	want := wireMessage(t, got.Descriptor(), text)
	if !proto.Equal(got, want) {
		t.Fatalf("reply = %s, want %s", got, want)
	}
}

func wireMessage(t *testing.T, desc protoreflect.MessageDescriptor, text string) *dynamicpb.Message {
	t.Helper()
	message := dynamicpb.NewMessage(desc)
	if err := protojson.Unmarshal([]byte(text), message); err != nil {
		t.Fatal(err)
	}
	return message
}
