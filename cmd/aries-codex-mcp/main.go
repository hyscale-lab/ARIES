// Command aries-codex-mcp owns the task adapter for one native Codex invocation.
package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strconv"
	"syscall"
	"time"

	pb "github.com/hyscale-lab/aries/pkg/bridge/grpc/v1"
	adapter "github.com/hyscale-lab/aries/pkg/harness/codex/mcp"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/grpc"
	"google.golang.org/grpc/connectivity"
	"google.golang.org/grpc/credentials/insecure"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	if !(len(args) == 2 && args[0] == "check" || len(args) >= 3 && args[0] == "run") {
		return errors.New("expected check ADDRESS or run ADDRESS PROGRAM [ARG ...]")
	}
	conn, err := grpc.NewClient("passthrough:///"+args[1], grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithNoProxy(), grpc.WithDisableRetry(), grpc.WithIdleTimeout(0))
	if err != nil {
		return err
	}
	defer conn.Close()
	start, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	conn.Connect()
	for state := conn.GetState(); state != connectivity.Ready; state = conn.GetState() {
		if !conn.WaitForStateChange(start, state) {
			return fmt.Errorf("connect to task bridge: %w", start.Err())
		}
	}
	listener, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(adapter.LoopbackPort)))
	if err != nil {
		return err
	}
	defer listener.Close()
	server := &http.Server{Handler: adapter.NewHandler(pb.NewSandboxClient(conn))}
	lifetime, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	go func() { stop(server.Serve(listener)) }()
	defer server.Close()
	if args[0] == "check" {
		client := mcp.NewClient(&mcp.Implementation{Name: "readiness", Version: "1"}, nil)
		session, err := client.Connect(start, &mcp.StreamableClientTransport{Endpoint: "http://" + listener.Addr().String() + "/mcp"}, nil)
		if err != nil {
			return fmt.Errorf("initialize task MCP: %w", err)
		}
		return session.Close()
	}
	go func() {
		if conn.WaitForStateChange(lifetime, connectivity.Ready) {
			stop(errors.New("task bridge disconnected"))
		}
	}()
	// Linux delivers Pdeathsig when the spawning thread exits. Keep that
	// thread until Wait reaps Codex, including after a lost bridge connection.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	child := exec.CommandContext(lifetime, args[2], args[3:]...)
	child.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	child.Stdout, child.Stderr = os.Stdout, os.Stderr
	err = child.Run()
	return errors.Join(err, context.Cause(lifetime))
}
