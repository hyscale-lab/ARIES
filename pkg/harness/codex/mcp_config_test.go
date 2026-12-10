package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	pb "github.com/hyscale-lab/aries/pkg/bridge/grpc/v1"
	adapter "github.com/hyscale-lab/aries/pkg/harness/codex/mcp"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
)

func TestNativeMCPCatalog(t *testing.T) {
	binary := os.Getenv("ARIES_CODEX_BINARY")
	if binary == "" {
		t.Skip("set ARIES_CODEX_BINARY to the pinned Codex binary")
	}
	// Match the runtime archive even if the source distribution contains helpers.
	staged := filepath.Join(t.TempDir(), "codex")
	if output, err := exec.Command("cp", "--", binary, staged).CombinedOutput(); err != nil {
		t.Fatalf("stage Codex: %v: %s", err, output)
	}
	binary = staged
	version, err := exec.Command(binary, "--version").Output()
	if err != nil || strings.TrimSpace(string(version)) != "codex-cli "+supportedVersion {
		t.Fatalf("unexpected Codex version: %s (%v)", version, err)
	}
	for _, model := range []string{"fixture", "gpt-6-astra", "adapter", "unavailable", "child-unavailable"} {
		t.Run(model, func(t *testing.T) { runNativeCatalog(t, binary, model) })
	}
}

type catalogTool struct {
	Name        string
	Description string
	Tools       []catalogTool
}

type catalogSandbox struct {
	pb.SandboxClient
	t     *testing.T
	calls *atomic.Int32
	seen  sync.Map
}

type catalogExec struct {
	pb.UnimplementedSandboxServer
	t      *testing.T
	starts atomic.Int32
}

func (s *catalogExec) Exec(stream pb.Sandbox_ExecServer) error {
	first, err := stream.Recv()
	if err != nil {
		return err
	}
	md, _ := metadata.FromIncomingContext(stream.Context())
	if first.GetStart().GetScript() != "read input" || !slices.Equal(md.Get("aries-tool-call-id"), []string{"root-exec-31"}) {
		s.t.Errorf("unexpected Exec: %v %v", first, md)
	}
	s.starts.Add(1)
	if err := stream.Send(&pb.ExecEvent{Part: &pb.ExecEvent_Accepted{Accepted: &pb.Accepted{}}}); err != nil {
		return err
	}
	input, err := stream.Recv()
	if err != nil {
		return err
	}
	if string(input.GetStdin().GetData()) != "native input" {
		s.t.Errorf("stdin: %v", input)
	}
	if _, err := stream.Recv(); err != io.EOF {
		return fmt.Errorf("expected EOF: %v", err)
	}
	if err := stream.Send(&pb.ExecEvent{Part: &pb.ExecEvent_Output{Output: &pb.Output{Source: pb.OutputSource_OUTPUT_SOURCE_STDOUT, Data: []byte("NATIVE_EXEC_DONE")}}}); err != nil {
		return err
	}
	return stream.Send(&pb.ExecEvent{Part: &pb.ExecEvent_Finished{Finished: &pb.Finished{ExitCode: 7, Reason: pb.Reason_REASON_COMPLETED}}})
}

func (s *catalogSandbox) Stat(ctx context.Context, r *pb.StatRequest, _ ...grpc.CallOption) (*pb.StatResponse, error) {
	md, _ := metadata.FromOutgoingContext(ctx)
	expected := map[string]string{"/task/child": "probe-stat-42", "/task/parent": "root-stat-17"}
	if ids := md.Get("aries-tool-call-id"); expected[r.Path] == "" || !slices.Equal(ids, []string{expected[r.Path]}) {
		s.t.Errorf("native Stat: path=%q id=%v", r.Path, ids)
	}
	if _, duplicate := s.seen.LoadOrStore(r.Path, true); duplicate {
		s.t.Errorf("duplicate native Stat: %q", r.Path)
	}
	s.calls.Add(1)
	return &pb.StatResponse{Exists: true, Size: 42133, Type: pb.FileType_FILE_TYPE_REGULAR}, nil
}

func runNativeCatalog(t *testing.T, binary, model string) {
	var calls, responses, unavailableStatCalls atomic.Int32
	var parentSeen, childSeen atomic.Bool
	realAdapter := model == "adapter" || model == "child-unavailable"
	sandbox := &catalogSandbox{t: t, calls: &calls}
	backend := &catalogExec{t: t}
	if model == "adapter" {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		rpc := grpc.NewServer()
		pb.RegisterSandboxServer(rpc, backend)
		go rpc.Serve(listener)
		defer rpc.Stop()
		conn, err := grpc.NewClient(listener.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		sandbox.SandboxClient = pb.NewSandboxClient(conn)
	}
	task := adapter.NewHandler(sandbox)
	idPattern := regexp.MustCompile(`session_id[^A-Z2-7]+([A-Z2-7]{26})`)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/mcp":
			if realAdapter && (model == "adapter" || responses.Load() == 0) {
				task.ServeHTTP(w, r)
				return
			}
			if r.Method != http.MethodPost {
				http.Error(w, "unavailable", http.StatusServiceUnavailable)
				return
			}
			var body struct {
				ID     json.RawMessage
				Method string
				Params struct{ ProtocolVersion, Name string }
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
				return
			}
			if model == "unavailable" || (model == "child-unavailable" && responses.Load() > 0) {
				if body.Method == "tools/call" && body.Params.Name == "Stat" {
					unavailableStatCalls.Add(1)
					http.Error(w, "fixture Stat unavailable", http.StatusServiceUnavailable)
				} else {
					http.Error(w, "unavailable", http.StatusServiceUnavailable)
				}
				return
			}
			var result any
			switch body.Method {
			case "initialize":
				// The adapter must advertise this capability. Otherwise a child
				// can start from the parent's cached catalog during an outage.
				result = map[string]any{
					"protocolVersion": body.Params.ProtocolVersion,
					"serverInfo":      map[string]string{"name": "fixture", "version": "1"},
					"capabilities": map[string]any{"tools": map[string]any{}, "experimental": map[string]any{
						"codex/tool-catalog-cache": map[string]bool{"cacheable": false},
					}},
				}
			case "notifications/initialized":
				w.WriteHeader(http.StatusAccepted)
				return
			case "tools/list":
				var tools []any
				for _, name := range []string{"Stat", "ReadFile", "ReadLines", "WriteFile", "Exec", "Extra"} {
					tools = append(tools, map[string]any{"name": name, "inputSchema": map[string]any{"type": "object", "properties": map[string]any{}}})
				}
				result = map[string]any{"tools": tools}
			case "tools/call":
				if body.Params.Name != "Stat" {
					t.Errorf("unexpected MCP call: %s", body.Params.Name)
				}
				calls.Add(1)
				result = map[string]any{"content": []any{map[string]string{"type": "text", "text": "MCP_RESULT"}}}
			default:
				t.Errorf("unexpected MCP method %s", body.Method)
			}
			w.Header().Set("Content-Type", "application/json")
			json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": body.ID, "result": result})
		case "/v1/responses":
			n := responses.Add(1)
			if n > 16 {
				http.Error(w, "too many requests", http.StatusBadRequest)
				return
			}
			var body struct {
				Tools []catalogTool
				Input []struct {
					Tools                 []catalogTool
					Type, Recipient, Name string
					Output                json.RawMessage
				}
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
				return
			}
			var child, spawned, spawnFailed, statResult, shellRejected, patchRejected, childDone bool
			var statFailed, codeHostMissing, execDone bool
			var commandID string
			for _, i := range body.Input {
				body.Tools = append(body.Tools, i.Tools...)
				child = child || i.Recipient == "/root/probe"
				childDone = childDone || (i.Type == "agent_message" && i.Recipient == "/root")
				spawned = spawned || i.Name == "spawn_agent"
				out := string(i.Output)
				if match := idPattern.FindStringSubmatch(out); match != nil {
					commandID = match[1]
				}
				execDone = execDone || strings.Contains(out, "NATIVE_EXEC_DONE")
				spawnFailed = spawnFailed || (strings.Contains(out, "collab spawn failed") && strings.Contains(out, "required MCP servers failed to initialize"))
				statResult = statResult || strings.Contains(out, "MCP_RESULT") || (realAdapter && strings.Contains(out, "42133"))
				statFailed = statFailed || (i.Type == "function_call_output" && strings.Contains(out, "HTTP 503: fixture Stat unavailable"))
				codeHostMissing = codeHostMissing || (i.Type == "custom_tool_call_output" && strings.Contains(out, "failed to spawn code-mode host") && strings.Contains(out, "No such file or directory"))
				shellRejected = shellRejected || strings.Contains(out, "unsupported call: exec_command")
				patchRejected = patchRejected || strings.Contains(out, "unsupported call: apply_patch")
			}
			checkNativeCatalog(t, body.Tools, model == "gpt-6-astra")
			var item any = map[string]any{"type": "message", "id": "m", "role": "assistant", "content": []any{map[string]string{"type": "output_text", "text": "OK"}}}
			call := func(ns, name, args string) map[string]string {
				f := map[string]string{"type": "function_call", "call_id": fmt.Sprintf("call%d", n), "name": name, "arguments": args}
				if ns != "" {
					f["namespace"] = ns
				}
				item = f
				return f
			}
			switch {
			case !child && !spawned:
				call("collaboration", "spawn_agent", `{"task_name":"probe","message":"Report OK.","fork_turns":"none"}`)
			case model == "child-unavailable":
				if child || !spawnFailed {
					t.Error("child started without required MCP")
				}
				if !statFailed {
					call("mcp__task", "Stat", `{"path":"/task/file"}`)
				} else {
					parentSeen.Store(true)
				}
			case !statResult:
				if child {
					call("mcp__task", "Stat", `{"path":"/task/child"}`)["call_id"] = "probe-stat-42"
				} else {
					call("mcp__task", "Stat", `{"path":"/task/parent"}`)["call_id"] = "root-stat-17"
				}
			case model == "adapter" && !child && !execDone:
				if commandID == "" {
					call("mcp__task", "Exec", `{"script":"read input","yield_ms":0}`)["call_id"] = "root-exec-31"
				} else {
					call("mcp__task", "Exec", fmt.Sprintf(`{"session_id":%q,"stdin":"native input","close_stdin":true}`, commandID))
				}
			case model == "gpt-6-astra" && !codeHostMissing:
				// ARIES stages the CLI without the code-mode host. The advertised
				// custom tool must return the host error in each thread.
				item = map[string]string{
					"type": "custom_tool_call", "namespace": "functions", "name": "exec", "call_id": fmt.Sprintf("code%d", n),
					"input": `text("unexpected code execution")`,
				}
			case !shellRejected:
				call("", "exec_command", `{"cmd":"true"}`)
			case !patchRejected:
				call("", "apply_patch", "{}")
			case child:
				childSeen.Store(true)
			case !childDone:
				call("collaboration", "wait_agent", `{"timeout_ms":10000}`)
			default:
				parentSeen.Store(true)
			}
			w.Header().Set("Content-Type", "text/event-stream")
			for _, event := range []any{
				map[string]any{"type": "response.created", "response": map[string]string{"id": fmt.Sprint(n)}},
				map[string]any{"type": "response.output_item.done", "item": item},
				map[string]any{"type": "response.completed", "response": map[string]string{"id": fmt.Sprint(n), "status": "completed"}},
			} {
				data, _ := json.Marshal(event)
				fmt.Fprintf(w, "data: %s\n\n", data)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	m := testModel()
	m.Model, m.BaseURL = model, server.URL+"/v1"
	config, environments, err := renderMCPConfig(m, Subagents{Enabled: true}, server.Listener.Addr().(*net.TCPAddr).Port)
	if err != nil {
		t.Fatal(err)
	}
	home, work := t.TempDir(), t.TempDir()
	for name, content := range map[string][]byte{"config.toml": config, "environments.toml": environments} {
		if err := os.WriteFile(filepath.Join(home, name), content, 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "exec", "--json", "--skip-git-repo-check", "--ignore-rules", "--cd", work, "--", "Report OK.")
	cmd.Dir = work
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + home, "CODEX_HOME=" + home, m.APIKeyEnv + "=fixture", "HTTPS_PROXY=http://127.0.0.1:1", "NO_PROXY=127.0.0.1"}
	output, err := cmd.CombinedOutput()
	if model == "unavailable" {
		if err == nil || responses.Load() != 0 || !strings.Contains(string(output), "required MCP servers failed to initialize") {
			t.Fatalf("did not fail closed: %s", output)
		}
		return
	}
	if model == "child-unavailable" {
		if err != nil || !parentSeen.Load() || responses.Load() != 3 || calls.Load() != 0 || unavailableStatCalls.Load() != 1 {
			t.Fatalf("unexpected child startup: %v\n%s", err, output)
		}
		return
	}
	if err != nil || !parentSeen.Load() || !childSeen.Load() || calls.Load() != 2 {
		t.Fatalf("parent=%v child=%v calls=%d: %v\n%s", parentSeen.Load(), childSeen.Load(), calls.Load(), err, output)
	}
	if model == "adapter" && backend.starts.Load() != 1 {
		t.Fatalf("Exec dispatches: %d", backend.starts.Load())
	}
}

func checkNativeCatalog(t *testing.T, tools []catalogTool, wantCodeMode bool) {
	t.Helper()
	var task []string
	var codeMode, nestedClock bool
	for _, tool := range tools {
		if tool.Name == "mcp__task" {
			for _, op := range tool.Tools {
				task = append(task, op.Name)
			}
			continue
		}
		for _, other := range append([]catalogTool{tool}, tool.Tools...) {
			switch other.Name {
			case "functions", "clock", "collaboration", "exec", "wait", "sleep", "request_user_input", "request_user_input_async", "list_mcp_resources", "list_mcp_resource_templates", "read_mcp_resource", "get_goal", "create_goal", "update_goal", "followup_task", "interrupt_agent", "list_agents", "send_message", "spawn_agent", "wait_agent":
			default:
				t.Errorf("unexpected native tool: %s", other.Name)
			}
			if other.Name == "exec" {
				codeMode = tool.Name == "functions"
				// Code mode declares its nested tools separately from its examples.
				for _, line := range strings.Split(other.Description, "\n") {
					if nested, ok := strings.CutPrefix(line, "### `"); ok {
						nestedClock = nestedClock || nested == "clock__curr_time`"
						switch strings.TrimSuffix(nested, "`") {
						case "create_goal", "get_goal", "list_mcp_resource_templates", "list_mcp_resources", "read_mcp_resource", "update_goal", "clock__curr_time":
						default:
							t.Errorf("unexpected nested tool: %s", nested)
						}
					}
				}
			}
		}
	}
	if codeMode != wantCodeMode || nestedClock != wantCodeMode {
		t.Errorf("functions.exec=%t nested clock=%t, want code mode=%t", codeMode, nestedClock, wantCodeMode)
	}
	slices.Sort(task)
	want := []string{"Exec", "ReadFile", "ReadLines", "Stat", "WriteFile"}
	if !slices.Equal(task, want) {
		t.Errorf("task tools: %v", task)
	}
}
