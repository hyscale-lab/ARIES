package main

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	pb "github.com/hyscale-lab/aries/pkg/bridge/grpc/v1"
	adapter "github.com/hyscale-lab/aries/pkg/harness/codex/mcp"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/grpc"
)

func TestAdapterDeathStopsNativeProcess(t *testing.T) {
	const grant = "ARIES_TEST_ADAPTER_GRANT"
	if address := os.Getenv(grant); address != "" {
		err := run(t.Context(), []string{"run", address, "/bin/sh", "-c", `echo ready; exec sleep 20`})
		t.Fatal("adapter returned before abrupt termination:", err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	rpc := grpc.NewServer()
	go rpc.Serve(listener)
	defer rpc.Stop()
	t.Setenv(grant, listener.Addr().String())
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestAdapterDeathStopsNativeProcess$")
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	// Child and adapter inherit the write end. Waiting on the adapter cannot
	// close the native child's descriptor, even if the child becomes an orphan.
	cmd.Stdout = w
	err = cmd.Start()
	w.Close()
	if err != nil {
		t.Fatal(err)
	}
	defer cmd.Wait()
	defer cmd.Process.Kill()
	if err := r.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(r)
	if line, err := reader.ReadString('\n'); err != nil || line != "ready\n" {
		t.Fatalf("native startup: %q, %v", line, err)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if _, err := reader.ReadByte(); err != io.EOF {
		t.Fatalf("native child retained stdout after adapter loss: %v", err)
	}
}

func TestAdapterReapsCodexAndReleasesListener(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	rpc := grpc.NewServer()
	backend := &pendingExec{released: make(chan struct{})}
	pb.RegisterSandboxServer(rpc, backend)
	go rpc.Serve(listener)
	defer rpc.Stop()
	address := listener.Addr().String()
	for _, args := range [][]string{{"check", address}, {"run", address, "/bin/true"}, {"run", address, "/missing-codex"}} {
		err := run(t.Context(), args)
		if (err != nil) != (args[len(args)-1] == "/missing-codex") {
			t.Fatalf("%v: %v", args, err)
		}
	}
	for _, cause := range []string{"Codex exit", "revocation"} {
		t.Run(cause, func(t *testing.T) {
			checkRunningCleanup(t, address, rpc, backend, cause)
		})
	}
}

type pendingExec struct {
	pb.UnimplementedSandboxServer
	released chan struct{}
}

func (s *pendingExec) Exec(stream pb.Sandbox_ExecServer) error {
	if _, err := stream.Recv(); err != nil {
		return err
	}
	if err := stream.Send(&pb.ExecEvent{Part: &pb.ExecEvent_Accepted{Accepted: &pb.Accepted{}}}); err != nil {
		return err
	}
	<-stream.Context().Done()
	close(s.released)
	return stream.Context().Err()
}

func checkRunningCleanup(t *testing.T, address string, rpc *grpc.Server, backend *pendingExec, cause string) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	pidFile := filepath.Join(t.TempDir(), "pid")
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, []string{"run", address, "/bin/sh", "-c", `echo $$ > "$1"; exec sleep 60`, "sh", pidFile})
	}()
	var pid int
	for pid == 0 {
		content, _ := os.ReadFile(pidFile)
		pid, _ = strconv.Atoi(strings.TrimSpace(string(content)))
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(5 * time.Millisecond):
		}
	}
	if cause == "Codex exit" {
		client := mcp.NewClient(&mcp.Implementation{Name: "process-loss-test", Version: "1"}, nil)
		session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: "http://127.0.0.1:" + strconv.Itoa(adapter.LoopbackPort) + "/mcp"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer session.Close()
		result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "Exec", Arguments: map[string]any{"script": "wait", "yield_ms": 0}})
		if err != nil || result.IsError {
			t.Fatalf("pending command: %v %v", result, err)
		}
		if err := syscall.Kill(pid, syscall.SIGKILL); err != nil {
			t.Fatal(err)
		}
		if err := <-done; err == nil {
			t.Fatal("abrupt Codex exit succeeded")
		}
		select {
		case <-backend.released:
		case <-ctx.Done():
			t.Fatal("Codex exit did not release its gRPC stream")
		}
	} else {
		rpc.Stop()
		if err := <-done; err == nil || !strings.Contains(err.Error(), "task bridge disconnected") {
			t.Fatalf("revocation: %v", err)
		}
	}
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("Codex PID %d remains: %v", pid, err)
	}
	probe, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(adapter.LoopbackPort)))
	if err != nil {
		t.Fatal(err)
	}
	probe.Close()
}
