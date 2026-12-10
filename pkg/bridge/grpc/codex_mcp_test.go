package grpc

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	pb "github.com/hyscale-lab/aries/pkg/bridge/grpc/v1"
	adapter "github.com/hyscale-lab/aries/pkg/harness/codex/mcp"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func connectMCP(t *testing.T, target *fakeExecutor) (*mcp.ClientSession, *Manager, string) {
	t.Helper()
	manager, client, endpoint := startBridge(t, target, Options{})
	return mcpSession(t, client), manager, endpoint.LogPaths[0]
}

func mcpSession(t *testing.T, client pb.SandboxClient) *mcp.ClientSession {
	t.Helper()
	server := httptest.NewServer(adapter.NewHandler(client))
	t.Cleanup(server.Close)
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: server.URL + "/mcp"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func callMCP(t *testing.T, session *mcp.ClientSession, name, id string, args map[string]any) map[string]any {
	t.Helper()
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{
		Name: name, Arguments: args, Meta: mcp.Meta{"callId": id},
	})
	if err != nil || result.IsError {
		t.Fatalf("%s: %v, %v", name, result, err)
	}
	var value map[string]any
	if err := json.Unmarshal([]byte(result.Content[0].(*mcp.TextContent).Text), &value); err != nil {
		t.Fatal(err)
	}
	return value
}

func TestCodexMCPStat(t *testing.T) {
	session, manager, log := connectMCP(t, newFakeExecutor(fstest.MapFS{"app/f": {Mode: 0640, Data: []byte("one")}}))
	result := callMCP(t, session, "Stat", "stat-present", map[string]any{"path": "/app/f"})
	if result["exists"] != true || result["size"] != float64(3) || result["mode"] != float64(0640) || result["type"] != "regular" {
		t.Fatal(result)
	}
	if callMCP(t, session, "Stat", "stat-absent", map[string]any{"path": "/missing"})["exists"] != false {
		t.Fatal("missing path exists")
	}
	_, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "Stat", Arguments: map[string]any{"path": "/app/f", "endpoint": "other"}})
	if err == nil {
		t.Fatal("endpoint argument was accepted")
	}
	stop(t, manager)
	records := readToolCalls(t, log)
	if len(records) != 2 || records[0]["tool_call_id"] != "stat-present" || records[1]["tool_call_id"] != "stat-absent" {
		t.Fatal(records)
	}
}

func TestCodexMCPReads(t *testing.T) {
	session, manager, log := connectMCP(t, newFakeExecutor(fstest.MapFS{"f": {Data: []byte("\xff\x00\nsecond\nlast")}}))
	result := callMCP(t, session, "ReadFile", "file-read", map[string]any{"path": "/f", "max_bytes": 2})
	if result["size"] != float64(14) || result["content"] != "/wA=" || result["encoding"] != "base64" || result["truncated"] != true {
		t.Fatal(result)
	}
	result = callMCP(t, session, "ReadLines", "line-read", map[string]any{"path": "/f", "first_line": 2, "max_lines": 1, "max_line_bytes": 3})
	if result["size"] != float64(14) || result["content"] != "sec\n" || result["encoding"] != "text" || result["total_lines"] != float64(2) || result["ends_with_newline"] != false || result["more"] != false {
		t.Fatal(result)
	}
	reply, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "ReadFile", Arguments: map[string]any{"path": "/missing"}})
	if err != nil || !reply.IsError || !strings.Contains(reply.Content[0].(*mcp.TextContent).Text, "NotFound") {
		t.Fatalf("%v %v", reply, err)
	}
	stop(t, manager)
	if records := readToolCalls(t, log); len(records) != 3 {
		t.Fatal(records)
	}
}

func TestCodexMCPWrite(t *testing.T) {
	target := newFakeExecutor(nil)
	session, _, _ := connectMCP(t, target)
	for i, args := range []map[string]any{
		{"path": "/f", "content": "new ✓"},
		{"path": "/f", "encoding": "base64", "content": "/wA="},
		{"path": "/f", "content": ""},
	} {
		result := callMCP(t, session, "WriteFile", fmt.Sprintf("write-%d", i), args)
		want := []string{"new ✓", "\xff\x00", ""}[i]
		if result["created"] != (i == 0) || result["bytes_written"] != float64(len(want)) || string(target.files["f"].Data) != want {
			t.Fatal(result)
		}
	}
	reply, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "WriteFile", Arguments: map[string]any{"path": "/f", "encoding": "base64", "content": "bad?"}})
	if err != nil || !reply.IsError {
		t.Fatalf("%v %v", reply, err)
	}
	if cmds, _, ops := target.snapshot(); len(cmds) != 0 || ops != 3 {
		t.Fatalf("commands=%d operations=%d", len(cmds), ops)
	}
}

type blockedStat struct {
	*fakeExecutor
	entered, finished chan struct{}
}

func (s *blockedStat) StatFile(ctx context.Context, _ string) (fs.FileInfo, error) {
	close(s.entered)
	<-ctx.Done()
	close(s.finished)
	return nil, ctx.Err()
}

func TestCodexMCPCancel(t *testing.T) {
	manager := newTestManager(t, Options{})
	target := &blockedStat{newFakeExecutor(nil), make(chan struct{}), make(chan struct{})}
	endpoint, err := manager.StartTarget(t.Context(), target)
	if err != nil {
		t.Fatal(err)
	}
	session := mcpSession(t, dial(t, endpoint))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	go func() {
		_, _ = session.CallTool(ctx, &mcp.CallToolParams{Name: "Stat", Arguments: map[string]any{"path": "/f"}})
	}()
	select {
	case <-target.entered:
		cancel()
	case <-ctx.Done():
		t.Fatal("Stat did not start")
	}
	select {
	case <-target.finished:
	case <-time.After(5 * time.Second):
		t.Fatal("MCP cancellation did not reach Stat")
	}
}
