package bridge

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hyscale-lab/aries/pkg/bridge/control"
	v1 "github.com/hyscale-lab/aries/pkg/bridge/control/v1"
	"github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/filesystem"
	"github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/process"
	"github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/transfer"
	"github.com/hyscale-lab/aries/pkg/bridge/target"
	"github.com/hyscale-lab/aries/pkg/core"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type bootstrapBackend struct{ target.Backend }

func (bootstrapBackend) ValidateBridgeTarget(context.Context, core.BridgeTarget) error { return nil }

type cleanupNative struct {
	target  target.Executor
	root    string
	stopErr error
}

func (n *cleanupNative) StartTarget(_ context.Context, borrowed target.Executor) (core.ToolEndpoint, error) {
	n.target = borrowed
	return core.ToolEndpoint{Address: "0.0.0.0:2222", Username: "aries", Protocol: "ssh"}, nil
}
func (n *cleanupNative) Stop(ctx context.Context) error {
	if _, err := n.target.ExecStream(ctx, core.Command{Path: "/bin/true"}, nil, io.Discard, io.Discard); err == nil {
		return errors.New("borrowed admission remained open")
	}
	if n.stopErr != nil {
		return n.stopErr
	}
	if err := os.MkdirAll(n.root, 0700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(n.root, "tool-calls.jsonl"), []byte("finalized evidence"), 0600)
}
func TestServeSurvivesIndependentReleases(t *testing.T) {
	root := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- serve(ctx, ServeOptions{Config: LaunchConfig{RunID: "run", BridgeType: "hermes-ssh", Backend: "fixture", OutputDir: root}, Backend: bootstrapBackend{}, NewNative: func(id, output string) (NativeServer, error) {
			if output != filepath.Join(root, id) {
				return nil, errors.New("cross-sandbox evidence path")
			}
			return &cleanupNative{root: output}, nil
		}}, listener)
	}()
	conn, client, err := control.NewClient(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	call, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	register := func(id string) {
		t.Helper()
		a, err := client.RegisterSandbox(call, &v1.RegisterSandboxRequest{SandboxId: id, Target: &v1.Target{RuntimeId: "runtime-" + id, Workdir: "/app"}, Metadata: &v1.Metadata{TaskId: "task"}})
		if err != nil || a.State != v1.State_READY {
			t.Fatal(a, err)
		}
	}
	release := func(id string) {
		t.Helper()
		a, err := client.ReleaseSandbox(call, &v1.SandboxRequest{SandboxId: id})
		if err != nil || a.State != v1.State_RELEASED || len(a.Artifacts) != 1 || a.Artifacts[0].Size != int64(len("finalized evidence")) {
			t.Fatal(a, err)
		}
	}
	register("a")
	register("b")
	_, listErr := process.NewProcessClient(conn).List(call, &process.ListRequest{})
	_, statErr := filesystem.NewFilesystemClient(conn).Stat(call, &filesystem.StatRequest{})
	_, composeErr := transfer.NewFileTransferClient(conn).Compose(call, &transfer.ComposeRequest{})
	for _, err := range []error{listErr, statErr, composeErr} {
		if status.Code(err) != codes.Unimplemented || len(status.Convert(err).Details()) != 0 {
			t.Fatalf("tool service on control listener: %v", err)
		}
	}
	release("a")
	b, err := client.GetSandbox(call, &v1.SandboxRequest{SandboxId: "b"})
	if err != nil || b.State != v1.State_READY {
		t.Fatal(b, err)
	}
	release("b")
	register("c")
	release("c")
	select {
	case err := <-done:
		t.Fatal("idle service exited", err)
	default:
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("service failed to exit")
	}
	for _, id := range []string{"a", "b", "c"} {
		entries, err := os.ReadDir(filepath.Join(root, id))
		if err != nil || len(entries) != 1 || entries[0].Name() != "tool-calls.jsonl" {
			t.Fatal("unexpected staged credentials", entries, err)
		}
	}
}
func TestServeRequiresRunAndInjectedFactory(t *testing.T) {
	if err := Serve(context.Background(), ServeOptions{}); err == nil {
		t.Fatal("missing run/factory admitted")
	}
}
func TestReleaseNamesRawLogByTransport(t *testing.T) {
	for transport, rawLog := range map[string]string{"ssh": "ssh_raw.log", "grpc": "grpc_raw.log"} {
		root := t.TempDir()
		for _, name := range []string{"tool-calls.jsonl", rawLog} {
			if err := os.WriteFile(filepath.Join(root, name), nil, 0600); err != nil {
				t.Fatal(err)
			}
		}
		s := &nativeSandbox{options: ServeOptions{Config: LaunchConfig{RetainRawLog: true}}, transport: transport, root: root, ready: true}
		artifacts, err := s.Release(context.Background())
		if err != nil || len(artifacts) != 2 || artifacts[1].Name != rawLog {
			t.Fatal(artifacts, err)
		}
	}
}
func TestServeRejectsBridgeTypeWithoutTransport(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := Serve(ctx, ServeOptions{Config: LaunchConfig{RunID: "run", BridgeType: "fixture-ssh", ControlAddress: "127.0.0.1:0"}, Backend: bootstrapBackend{}, NewNative: func(string, string) (NativeServer, error) {
		return nil, errors.New("unused")
	}})
	if err == nil {
		t.Fatal("bridge type without transport accepted")
	}
}
