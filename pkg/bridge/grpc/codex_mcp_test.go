package grpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	pb "github.com/hyscale-lab/aries/pkg/bridge/grpc/v1"
	"github.com/hyscale-lab/aries/pkg/bridge/target"
	"github.com/hyscale-lab/aries/pkg/core"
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
	return connectClient(t, server.URL)
}

func connectClient(t *testing.T, url string) *mcp.ClientSession {
	t.Helper()
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: url + "/mcp"}, nil)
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

func TestCodexMCPExec(t *testing.T) {
	target := newFakeExecutor(nil)
	target.stdout, target.stderr, target.exitCode = []byte("out"), []byte("err"), 7
	session, manager, log := connectMCP(t, target)
	first := callMCP(t, session, "Exec", "first", map[string]any{"script": "first", "yield_ms": 0})
	id := first["session_id"]
	if id == nil {
		t.Fatal(first)
	}
	callMCP(t, session, "Exec", "second", map[string]any{"script": "second", "close_stdin": true})
	poll := callMCP(t, session, "Exec", "poll", map[string]any{"session_id": id, "yield_ms": 0})
	if poll["session_id"] != id {
		t.Fatal(poll)
	}
	final := callMCP(t, session, "Exec", "finish", map[string]any{"session_id": id, "stdin": "later", "close_stdin": true})
	if final["exit_code"] != float64(7) || final["reason"] != "COMPLETED" || final["truncated"] != false || final["session_id"] != nil || final["stdout"] != "out" || final["stderr"] != "err" {
		t.Fatal(final)
	}
	refuseExec(t, session, map[string]any{"session_id": id}, "unknown command")
	stop(t, manager)
	commands, inputs, _ := target.snapshot()
	if len(commands) != 2 || string(inputs[1]) != "later" {
		t.Fatal(commands, inputs)
	}
	if records := readToolCalls(t, log); len(records) != 2 || records[0]["tool_call_id"] != "second" || records[1]["tool_call_id"] != "first" {
		t.Fatal(records)
	}
}

func TestCodexMCPExecBackendFailure(t *testing.T) {
	target := newFakeExecutor(nil)
	target.execErr = errors.New("backend lost command")
	session, manager, log := connectMCP(t, target)
	id := callMCP(t, session, "Exec", "failed-start", map[string]any{"script": "wait", "yield_ms": 0})["session_id"]
	refuseExec(t, session, map[string]any{"session_id": id, "close_stdin": true}, "Internal desc = sandbox execution failed")
	refuseExec(t, session, map[string]any{"session_id": id}, "unknown command")
	stop(t, manager)
	if records := readToolCalls(t, log); len(records) != 1 || records[0]["tool_call_id"] != "failed-start" {
		t.Fatal(records)
	}
}

func TestCodexMCPExecCancel(t *testing.T) {
	target := newFakeExecutor(nil)
	target.block = true
	session, manager, log := connectMCP(t, target)
	id := callMCP(t, session, "Exec", "cancel-start", map[string]any{"script": "wait", "yield_ms": 0})["session_id"]
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = session.CallTool(ctx, &mcp.CallToolParams{Name: "Exec", Arguments: map[string]any{"session_id": id, "close_stdin": true, "yield_ms": 60000}})
	}()
	for {
		if commands, _, _ := target.snapshot(); len(commands) == 1 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("stdin did not close")
		case <-time.After(5 * time.Millisecond):
		}
	}
	refuseExec(t, session, map[string]any{"session_id": id}, "active call")
	cancel()
	<-done
	deadline := time.Now().Add(5 * time.Second)
	for {
		records := readToolCalls(t, log)
		if len(records) == 1 && records[0]["status"] == "canceled" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(records)
		}
		time.Sleep(10 * time.Millisecond)
	}
	stop(t, manager)
	refuseExec(t, session, map[string]any{"session_id": id}, "unknown command")
}

func refuseExec(t *testing.T, session *mcp.ClientSession, args map[string]any, message string) {
	t.Helper()
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "Exec", Arguments: args})
	if err != nil || !result.IsError || !strings.Contains(result.Content[0].(*mcp.TextContent).Text, message) {
		t.Fatalf("want %q: %v %v", message, result, err)
	}
}

type blockedAdmission struct {
	*fakeExecutor
	entered chan struct{}
}

func (b *blockedAdmission) WithAdmittedExec(ctx context.Context, _ core.Command, _ func(context.Context, target.CommandExec) error) error {
	close(b.entered)
	<-ctx.Done()
	return ctx.Err()
}

func TestCodexMCPExecDeleteDuringAdmission(t *testing.T) {
	b := &blockedAdmission{newFakeExecutor(nil), make(chan struct{})}
	manager := newTestManager(t, Options{})
	ep, err := manager.StartTarget(t.Context(), b)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(adapter.NewHandler(dial(t, ep)))
	defer server.Close()
	child := connectClient(t, server.URL)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	callCtx, cancelCall := context.WithCancel(t.Context())
	defer cancelCall()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = child.CallTool(callCtx, &mcp.CallToolParams{Name: "Exec", Arguments: map[string]any{"script": "wait"}})
	}()
	select {
	case <-b.entered:
	case <-ctx.Done():
		t.Fatal("no admission")
	}
	deleteSession(t, ctx, server, child.ID())
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("DELETE left admission blocked")
	}
	stop(t, manager)
	if calls, _, _ := b.snapshot(); len(calls) != 0 {
		t.Fatal(calls)
	}
}

func deleteSession(t *testing.T, ctx context.Context, server *httptest.Server, id string) {
	t.Helper()
	request, err := http.NewRequestWithContext(ctx, http.MethodDelete, server.URL+"/mcp", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Mcp-Session-Id", id)
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		t.Fatal(response.Status)
	}
}

func TestCodexMCPExecClientLoss(t *testing.T) {
	target := newFakeExecutor(nil)
	target.block = true
	manager, client, endpoint := startBridge(t, target, Options{})
	server := httptest.NewServer(adapter.NewHandler(client))
	t.Cleanup(server.Close)
	parent, child := connectClient(t, server.URL), connectClient(t, server.URL)
	start := map[string]any{"script": "wait", "yield_ms": 0}
	childID := callMCP(t, child, "Exec", "child", start)["session_id"]
	parentID := callMCP(t, parent, "Exec", "parent", start)["session_id"]
	refuseExec(t, parent, map[string]any{"session_id": childID}, "unknown command")
	refuseExec(t, parent, map[string]any{"session_id": parentID, "script": "duplicate"}, "exactly one")
	oldSession := child.ID()
	callCtx, cancelCall := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancelCall()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = child.CallTool(callCtx, &mcp.CallToolParams{Name: "Exec", Arguments: map[string]any{"session_id": childID, "close_stdin": true, "yield_ms": 60000}})
	}()
	for {
		if commands, _, _ := target.snapshot(); len(commands) == 1 {
			break
		}
		select {
		case <-callCtx.Done():
			t.Fatal("child did not enter continuation")
		case <-time.After(time.Millisecond):
		}
	}
	closeCtx, cancelClose := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancelClose()
	deleteSession(t, closeCtx, server, oldSession)
	select {
	case <-done:
	case <-closeCtx.Done():
		t.Fatal("DELETE left the continuation blocked")
	}
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, server.URL+"/mcp", strings.NewReader(fmt.Sprintf(`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"Exec","arguments":{"session_id":%q}}}`, childID)))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Mcp-Session-Id", oldSession)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusNotFound {
		t.Fatalf("expired session: %s", response.Status)
	}
	// The logical session close must release this stream before bridge revocation.
	deadline := time.Now().Add(5 * time.Second)
	for {
		records := readToolCalls(t, endpoint.LogPaths[0])
		if len(records) == 1 && records[0]["tool_call_id"] == "child" && records[0]["status"] == "canceled" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("session close: %v", records)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if callMCP(t, parent, "Exec", "poll", map[string]any{"session_id": parentID, "yield_ms": 0})["session_id"] != parentID {
		t.Fatal("parent lost stream")
	}
	stop(t, manager)
	refuseExec(t, parent, map[string]any{"session_id": parentID}, "rpc error")
	refuseExec(t, parent, map[string]any{"session_id": parentID}, "unknown command")
	refuseExec(t, parent, start, "Unavailable")
	if records := readToolCalls(t, endpoint.LogPaths[0]); len(records) != 2 {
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

type stagedCommand struct {
	*fakeExecutor
	run func(core.Command, io.Reader, io.Writer, io.Writer) (core.CommandResult, error)
}

func (s *stagedCommand) ExecStream(_ context.Context, cmd core.Command, in io.Reader, out, stderr io.Writer) (core.CommandResult, error) {
	return s.run(cmd, in, out, stderr)
}

func stagedMCP(t *testing.T, b *stagedCommand) (*httptest.Server, *Manager, string) {
	t.Helper()
	manager := newTestManager(t, Options{})
	ep, err := manager.StartTarget(t.Context(), b)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(adapter.NewHandler(dial(t, ep)))
	t.Cleanup(server.Close)
	return server, manager, ep.LogPaths[0]
}

func TestCodexMCPExecOutstandingLimit(t *testing.T) {
	release := make(chan struct{})
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	server, manager, log := stagedMCP(t, &stagedCommand{newFakeExecutor(nil), func(cmd core.Command, _ io.Reader, out, _ io.Writer) (core.CommandResult, error) {
		<-release
		io.WriteString(out, cmd.Args[len(cmd.Args)-1])
		return core.CommandResult{}, nil
	}})
	clients := []*mcp.ClientSession{connectClient(t, server.URL), connectClient(t, server.URL)}
	var ids []any
	for i := range 8 {
		name := fmt.Sprint(i)
		ids = append(ids, callMCP(t, clients[i%2], "Exec", name, map[string]any{"script": name, "yield_ms": 0})["session_id"])
	}
	close(release)
	deadline := time.Now().Add(5 * time.Second)
	for len(readToolCalls(t, log)) != 8 {
		if time.Now().After(deadline) {
			t.Fatal("commands did not finish")
		}
		time.Sleep(time.Millisecond)
	}
	refuseExec(t, clients[0], map[string]any{"script": "overflow"}, "outstanding command limit")
	for i, id := range ids {
		got := callMCP(t, clients[i%2], "Exec", "collect", map[string]any{"session_id": id})
		if got["stdout"] != fmt.Sprint(i) || got["exit_code"] != float64(0) {
			t.Fatal(got)
		}
		if i == 0 {
			got = callMCP(t, clients[1], "Exec", "replacement", map[string]any{"script": "replacement"})
			if got["stdout"] != "replacement" {
				t.Fatal(got)
			}
		}
	}
	stop(t, manager)
	if records := readToolCalls(t, log); len(records) != 9 {
		t.Fatal(records)
	}
}

func TestCodexMCPExecIncremental(t *testing.T) {
	server, manager, log := stagedMCP(t, &stagedCommand{newFakeExecutor(nil), func(_ core.Command, in io.Reader, out, stderr io.Writer) (core.CommandResult, error) {
		buf := make([]byte, 1)
		if _, err := io.ReadFull(in, buf); err != nil || string(buf) != "A" {
			return core.CommandResult{}, fmt.Errorf("prefix input: %q, %v", buf, err)
		}
		io.WriteString(out, "prefix")
		if _, err := io.ReadFull(in, buf); err != nil || string(buf) != "B" {
			return core.CommandResult{}, fmt.Errorf("suffix input: %q, %v", buf, err)
		}
		io.WriteString(stderr, "suffix")
		if rest, err := io.ReadAll(in); err != nil || len(rest) != 0 {
			return core.CommandResult{}, fmt.Errorf("EOF: %q %v", rest, err)
		}
		return core.CommandResult{ExitCode: 7}, nil
	}})
	session := connectClient(t, server.URL)
	id := callMCP(t, session, "Exec", "start", map[string]any{"script": "staged", "yield_ms": 0})["session_id"]
	// Input can race with the output reader. Collect all polls until the frame arrives.
	phase := func(input, stdout, stderr string) {
		t.Helper()
		args := map[string]any{"session_id": id, "yield_ms": 0, "stdin": input}
		deadline := time.Now().Add(3 * time.Second)
		for {
			got := callMCP(t, session, "Exec", "poll", args)
			delete(args, "stdin")
			if got["session_id"] != id {
				t.Fatal(got)
			}
			if got["stdout"] == stdout && got["stderr"] == stderr {
				break
			}
			if got["stdout"] != "" || got["stderr"] != "" || time.Now().After(deadline) {
				t.Fatal(got)
			}
		}
		empty := callMCP(t, session, "Exec", "empty", args)
		if empty["stdout"] != "" || empty["stderr"] != "" || empty["session_id"] != id {
			t.Fatal(empty)
		}
	}
	phase("A", "prefix", "")
	phase("B", "", "suffix")
	got := callMCP(t, session, "Exec", "finish", map[string]any{"session_id": id, "close_stdin": true})
	if got["exit_code"] != float64(7) || got["stdout"] != "" || got["stderr"] != "" {
		t.Fatal(got)
	}
	stop(t, manager)
	if records := readToolCalls(t, log); len(records) != 1 || records[0]["tool_call_id"] != "start" {
		t.Fatal(records)
	}
}

func TestCodexMCPExecTerminalDiagnostics(t *testing.T) {
	release := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	server, manager, log := stagedMCP(t, &stagedCommand{newFakeExecutor(nil), func(_ core.Command, _ io.Reader, out, stderr io.Writer) (core.CommandResult, error) {
		<-release
		io.WriteString(out, "partial")
		stderr.Write([]byte{0xff})
		return core.CommandResult{}, errors.New("backend lost")
	}})
	session := connectClient(t, server.URL)
	id := callMCP(t, session, "Exec", "diagnostics", map[string]any{"script": "staged", "yield_ms": 0})["session_id"]
	unblock()
	deadline := time.Now().Add(3 * time.Second)
	for len(readToolCalls(t, log)) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("command did not finish")
		}
		time.Sleep(time.Millisecond)
	}
	reply, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "Exec", Arguments: map[string]any{"session_id": id}})
	if err != nil || !reply.IsError {
		t.Fatal(reply, err)
	}
	var got map[string]any
	text := reply.Content[0].(*mcp.TextContent).Text
	if err := json.Unmarshal([]byte(text), &got); err != nil {
		t.Fatal(text, err)
	}
	if got["stdout"] != "partial" || got["stderr"] != "/w==" || got["stderr_encoding"] != "base64" || got["outcome"] != "unknown" || got["exit_code"] != nil || !strings.Contains(fmt.Sprint(got["error"]), "Internal desc = sandbox execution failed") {
		t.Fatal(got)
	}
	refuseExec(t, session, map[string]any{"session_id": id}, "unknown command")
	stop(t, manager)
	if records := readToolCalls(t, log); len(records) != 1 {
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
