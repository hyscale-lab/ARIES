//go:build integration

package bridge_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/hyscale-lab/aries/internal/testutil/grpcexec"
	pb "github.com/hyscale-lab/aries/pkg/bridge/grpc/v1"
	"github.com/hyscale-lab/aries/pkg/bridge/internal/bridgekit"
	"github.com/hyscale-lab/aries/pkg/core"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func managedExecClient(t *testing.T, address string, options ...grpc.DialOption) pb.SandboxClient {
	t.Helper()
	options = append(options, grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithNoProxy())
	conn, err := grpc.NewClient(address, options...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return pb.NewSandboxClient(conn)
}

// Keep stdin open. First output confirms that the admitted command ran.
func startLiveExec(t *testing.T, ctx context.Context, client pb.SandboxClient, id, script string) pb.Sandbox_ExecClient {
	t.Helper()
	stream, err := client.Exec(metadata.AppendToOutgoingContext(ctx, "aries-tool-call-id", id))
	if err != nil {
		t.Fatal(err)
	}
	if err := stream.Send(&pb.ExecInput{Part: &pb.ExecInput_Start{Start: &pb.Start{Script: script}}}); err != nil {
		t.Fatal(err)
	}
	event, err := stream.Recv()
	if err != nil || event.GetAccepted() == nil {
		t.Fatalf("%s: expected Accepted, got %v, %v", id, event, err)
	}
	event, err = stream.Recv()
	if err != nil || len(event.GetOutput().GetData()) == 0 {
		t.Fatalf("%s: expected live output, got %T, %v", id, event.GetPart(), err)
	}
	return stream
}

func requireInterruptedStream(t *testing.T, stream pb.Sandbox_ExecClient) {
	t.Helper()
	for {
		event, err := stream.Recv()
		if status.Code(err) == codes.Unavailable || status.Code(err) == codes.Canceled {
			return
		}
		if err != nil || event.GetOutput() == nil {
			t.Fatalf("expected buffered output or cancellation, got %T, %v", event.GetPart(), err)
		}
	}
}

func releaseAndReadAudit(t *testing.T, ctx context.Context, session *managedSession) map[string]bridgekit.ToolCallRecord {
	t.Helper()
	release, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	start := time.Now()
	if err := session.session.Stop(release); err != nil {
		t.Fatal(err)
	}
	if err := release.Err(); err != nil {
		t.Fatalf("release exceeded five seconds: %v", err)
	}
	t.Logf("managed release: %s", time.Since(start))
	data, err := os.ReadFile(session.endpoint.LogPaths[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(t.ArtifactDir(), "tool-calls.jsonl"), data, 0600); err != nil {
		t.Fatal(err)
	}
	records := make(map[string]bridgekit.ToolCallRecord)
	for _, line := range bytes.Split(bytes.TrimSpace(data), []byte("\n")) {
		var record bridgekit.ToolCallRecord
		if err := json.Unmarshal(line, &record); err != nil {
			t.Fatal(err)
		}
		if _, exists := records[record.ToolCallID]; exists {
			t.Fatalf("duplicate audit for %q", record.ToolCallID)
		}
		records[record.ToolCallID] = record
	}
	return records
}

func TestManagedReleaseWithTwoLiveExecStreams(t *testing.T) {
	f := newManagedFixture(t, "hermes-grpc")
	session := f.newSession(t, "release")
	client := managedExecClient(t, session.endpoint.Address, grpc.WithInitialWindowSize(64<<10))
	// Stop reading the first stream while its command produces 4 MiB.
	slow := startLiveExec(t, f.ctx, client, "slow", "head -c 4194304 /dev/zero; read -r line")
	waiting := startLiveExec(t, f.ctx, client, "waiting", "echo ready; read -r line")
	records := releaseAndReadAudit(t, f.ctx, session)
	requireInterruptedStream(t, slow)
	requireInterruptedStream(t, waiting)
	if len(records) != 2 {
		t.Fatalf("expected two calls, got %d", len(records))
	}
	for _, id := range []string{"slow", "waiting"} {
		record := records[id]
		if record.Status != "canceled" || record.ExitCode != -1 || record.StdoutBytes == 0 {
			t.Fatalf("%s: status=%q exit=%d bytes=%d", id, record.Status, record.ExitCode, record.StdoutBytes)
		}
	}
	if records["slow"].StdoutBytes >= 4<<20 {
		t.Fatal("the slow stream drained all output before release")
	}
}

func TestManagedExecConnectionLossDoesNotRestart(t *testing.T) {
	f := newManagedFixture(t, "hermes-grpc")
	session := f.newSession(t, "disconnect")
	first := make(chan net.Conn, 1)
	var once sync.Once
	client := managedExecClient(t, session.endpoint.Address, grpc.WithDefaultCallOptions(grpc.WaitForReady(true)),
		grpc.WithContextDialer(func(ctx context.Context, addr string) (net.Conn, error) {
			conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
			if err == nil {
				once.Do(func() { first <- conn })
			}
			return conn, err
		}))
	live := startLiveExec(t, f.ctx, client, "lost", "echo start >> /work/invocations; echo ready; read -r line")
	// Break TCP without closing the gRPC client or canceling the command RPC.
	if err := (<-first).Close(); err != nil {
		t.Fatal(err)
	}
	requireInterruptedStream(t, live)
	// Let the same client reconnect and complete a different command.
	ctx := metadata.AppendToOutgoingContext(f.ctx, "aries-tool-call-id", "peer")
	result, err := grpcexec.Run(ctx, client, &pb.Start{Script: "echo reconnected; exit 7"})
	if err != nil || result.GetExitCode() != 7 || string(result.Stdout) != "reconnected\n" {
		t.Fatalf("peer on new connection: %v, %v", result, err)
	}
	records := releaseAndReadAudit(t, f.ctx, session)
	lost, peer := records["lost"], records["peer"]
	if len(records) != 2 || lost.Status != "canceled" || lost.ExitCode != -1 || peer.Status != "completed" || peer.ExitCode != 7 {
		t.Fatalf("unexpected audit: lost=%s/%d peer=%s/%d calls=%d", lost.Status, lost.ExitCode, peer.Status, peer.ExitCode, len(records))
	}
	// Check the side effect through the sandbox after release. A borrowed
	// command can survive a disconnected transport.
	count, err := session.sandbox.Exec(f.ctx, core.Command{Path: "/bin/cat", Args: []string{"/work/invocations"}})
	if err != nil || count.ExitCode != 0 || count.Stdout != "start\n" {
		t.Fatalf("command start markers: %q, exit=%d, error=%v", count.Stdout, count.ExitCode, err)
	}
}
