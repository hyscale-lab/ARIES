//go:build integration

package dsh

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	benchmarkwiring "github.com/hyscale-lab/aries/internal/app/wiring/benchmark"
	bridgewiring "github.com/hyscale-lab/aries/internal/app/wiring/bridge"
	deploymentwiring "github.com/hyscale-lab/aries/internal/app/wiring/deployment"
	"github.com/hyscale-lab/aries/internal/testutil/dockerroute"
	"github.com/hyscale-lab/aries/pkg/benchmark/fdbv3"
	managedbridge "github.com/hyscale-lab/aries/pkg/bridge"
	"github.com/hyscale-lab/aries/pkg/config"
	"github.com/hyscale-lab/aries/pkg/core"
	dockerdeployment "github.com/hyscale-lab/aries/pkg/deployment/docker"
	harnesscommon "github.com/hyscale-lab/aries/pkg/harness"
	"github.com/hyscale-lab/aries/pkg/runner"
	tasksandbox "github.com/hyscale-lab/aries/pkg/sandbox"
	"github.com/moby/moby/client"
)

const dshMCPFinal = "dsh mcp complete"

// dshMCPBenchmark is a task with only an MCP tool server, as FDB-v3's are:
// no sandbox tools, the tool server in the sandbox, its call log checked
// after both isolation gates.
type dshMCPBenchmark struct {
	task      core.Task
	evaluated bool
	// serverDown leaves the tool server unstarted, as a server that fails
	// would be.
	serverDown bool
}

func (b *dshMCPBenchmark) Tasks(context.Context) ([]core.Task, error) {
	return []core.Task{b.task}, nil
}

func (b *dshMCPBenchmark) PrepareSandbox(ctx context.Context, _ core.Task, sandbox runner.Sandbox) error {
	if b.serverDown {
		return nil
	}
	started, err := sandbox.Exec(ctx, core.Command{Path: "/bin/sh", Args: []string{"-c", `mkdir -p -m 700 /var/lib/aries-fdbv3 && nohup python3 -I /opt/fdbv3/tool_server.py --host 0.0.0.0 --port 8400 --log /var/lib/aries-fdbv3/tool_calls.jsonl >/var/lib/aries-fdbv3/tool_server.log 2>&1 &`}})
	if err != nil || started.ExitCode != 0 {
		return fmt.Errorf("start FDB-v3 tool server: %#v, %v", started, err)
	}
	for attempt := 0; ; attempt++ {
		probed, err := sandbox.Exec(ctx, core.Command{Path: "/usr/local/bin/python3", Args: []string{"-I", "-c", "import urllib.request; urllib.request.urlopen('http://127.0.0.1:8400/health', timeout=2).read()"}})
		if err == nil && probed.ExitCode == 0 {
			return nil
		}
		if attempt == 60 {
			return fmt.Errorf("FDB-v3 tool server did not become ready: %#v, %v", probed, err)
		}
		time.Sleep(500 * time.Millisecond)
	}
}

func (b *dshMCPBenchmark) Evaluate(ctx context.Context, _ core.Task, sandbox runner.Sandbox, _ runner.EvaluationSandboxes) (core.Evaluation, error) {
	b.evaluated = true
	logged, err := sandbox.Exec(ctx, core.Command{Path: "/bin/cat", Args: []string{"/var/lib/aries-fdbv3/tool_calls.jsonl"}, User: "0:0"})
	if err != nil || logged.ExitCode != 0 {
		return core.Evaluation{}, fmt.Errorf("read tool call log: %#v, %v", logged, err)
	}
	for _, line := range strings.Split(strings.TrimSpace(logged.Stdout), "\n") {
		var call struct {
			Function string            `json:"function"`
			Args     map[string]string `json:"args"`
		}
		if json.Unmarshal([]byte(line), &call) == nil && call.Function == "search_flights" && call.Args["destination"] == "London" && call.Args["date"] == "2026-08-20" {
			return core.Evaluation{Status: core.StatusSucceeded, VerifierStatus: core.StatusSucceeded, Score: 1, Reward: 1}, nil
		}
	}
	return core.Evaluation{}, fmt.Errorf("search_flights was not logged with the model's arguments: %s", logged.Stdout)
}

// TestRunnerDSHCallsTaskMCPWithoutSandboxTools runs real DSH on a task whose
// only tools are its MCP server: DSH must offer that server's tools and none
// of its own that act in the sandbox, and the call must reach the server.
func TestRunnerDSHCallsTaskMCPWithoutSandboxTools(t *testing.T) {
	runDSHMCPScenario(t, false)
}

// TestRunnerDSHRefusesToStartWhenATaskMCPServerIsDown: DSH would treat the
// failed MCP entry as optional and run without the task's tools, so the
// harness's own probe must fail the start before DSH reaches the model.
func TestRunnerDSHRefusesToStartWhenATaskMCPServerIsDown(t *testing.T) {
	runDSHMCPScenario(t, true)
}

func runDSHMCPScenario(t *testing.T, serverDown bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	api, err := client.New(client.FromEnv)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = api.Close() })
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	versions, err := config.LoadVersions(filepath.Join(root, "configs/versions.json"))
	if err != nil {
		t.Fatal(err)
	}
	image, err := LocalImage(versions.DSH.Image, versions.DSH.Version)
	if err != nil {
		t.Fatal(err)
	}
	bridgeImage, err := BridgeImage(versions.DSH.Image, versions.DSH.Version)
	if err != nil {
		t.Fatal(err)
	}
	for _, required := range []string{image, bridgeImage} {
		if _, err := api.ImageInspect(ctx, required); err != nil {
			t.Fatalf("required prepared DSH image %s (run aries setup on a DSH profile): %v", required, err)
		}
	}
	specs, err := fdbv3.Images(filepath.Join(root, ".cache", "fdbv3"), benchmarkwiring.FDBv3Pins(versions.FDBv3))
	if err != nil {
		t.Fatalf("FDB-v3 tool image needs a prepared root (run aries setup on an fdbv3 profile): %v", err)
	}
	tools := specs[0]
	if err := dockerdeployment.BuildImage(ctx, "", tools.Image, tools.Dockerfile, tools.Files, tools.BuildArgs); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var problems []string
	offered, calls, results := false, 0, 0
	var offeredNames []string
	fail := func(w http.ResponseWriter, format string, args ...any) {
		mu.Lock()
		problems = append(problems, fmt.Sprintf(format, args...))
		mu.Unlock()
		http.Error(w, fmt.Sprintf(format, args...), http.StatusBadRequest)
	}
	model := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer "+dshIntegrationKey {
			fail(w, "unexpected model request %s %s", r.Method, r.URL.Path)
			return
		}
		var body struct {
			Stream   bool `json:"stream"`
			Messages []struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"messages"`
			Tools []struct {
				Function struct {
					Name string `json:"name"`
				} `json:"function"`
			} `json:"tools"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			fail(w, "decode: %v", err)
			return
		}
		names := map[string]bool{}
		for _, tool := range body.Tools {
			names[tool.Function.Name] = true
		}
		answered := false
		for _, message := range body.Messages {
			if message.Role == "tool" && strings.Contains(string(message.Content), "FL123") {
				answered = true
			}
		}
		mu.Lock()
		called := calls > 0
		mu.Unlock()
		message := map[string]any{"role": "assistant", "content": dshMCPFinal}
		finish := "stop"
		switch {
		case answered:
			mu.Lock()
			results++
			mu.Unlock()
		case len(names) == 0:
			// Auxiliary requests (the session title) carry no tools.
			message["content"] = "flight search"
		case called:
			// Once it has called, the agent's turn is answered only from the
			// tool result.
			var seen []string
			for _, message := range body.Messages {
				content := string(message.Content)
				if len(content) > 160 {
					content = content[:160]
				}
				seen = append(seen, message.Role+": "+content)
			}
			fail(w, "continuation after the MCP call lacks its result (%d tools): %s", len(names), strings.Join(seen, " | "))
			return
		case names["mcp__fdbv3__search_flights"]:
			for _, sandboxTool := range []string{"bash", "pwsh", "read", "read_image", "write", "edit", "glob", "grep", "job_kill", "job_list", "job_output", "workflow"} {
				if names[sandboxTool] {
					fail(w, "DSH offered sandbox tool %s to a task without sandbox tools", sandboxTool)
					return
				}
			}
			mu.Lock()
			offered, calls = true, calls+1
			for name := range names {
				offeredNames = append(offeredNames, name)
			}
			mu.Unlock()
			args, _ := json.Marshal(map[string]any{"destination": "London", "date": "2026-08-20"})
			message = map[string]any{"role": "assistant", "content": nil, "tool_calls": []any{map[string]any{"id": "aries-dsh-mcp", "type": "function", "function": map[string]any{"name": "mcp__fdbv3__search_flights", "arguments": string(args)}}}}
			finish = "tool_calls"
		default:
			var list []string
			for name := range names {
				list = append(list, name)
			}
			fail(w, "the task's MCP tool is not offered among %v", list)
			return
		}
		if body.Stream {
			if toolCalls, ok := message["tool_calls"].([]any); ok {
				toolCalls[0].(map[string]any)["index"] = 0
			}
			w.Header().Set("Content-Type", "text/event-stream")
			for _, chunk := range []map[string]any{{"index": 0, "delta": message, "finish_reason": nil}, {"index": 0, "delta": map[string]any{}, "finish_reason": finish}} {
				data, _ := json.Marshal(map[string]any{"id": "aries-dsh-mcp", "object": "chat.completion.chunk", "created": 1, "model": "aries-deterministic", "choices": []any{chunk}})
				_, _ = fmt.Fprintf(w, "data: %s\n\n", data)
			}
			_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "aries-dsh-mcp", "object": "chat.completion", "created": 1, "model": "aries-deterministic", "choices": []any{map[string]any{"index": 0, "message": message, "finish_reason": finish}}, "usage": map[string]int{"prompt_tokens": 10, "completion_tokens": 10, "total_tokens": 20}})
	})
	listener, err := net.Listen("tcp4", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: model, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	_, port, _ := net.SplitHostPort(listener.Addr().String())

	output, runID := t.TempDir(), fmt.Sprintf("dsh-mcp-%d", time.Now().UnixNano())
	runEnvironment := dockerroute.Environment(t, runID)
	provider, err := dockerdeployment.New(dockerdeployment.Options{})
	if err != nil {
		t.Fatal(err)
	}
	sandbox, err := tasksandbox.New(tasksandbox.Options{Deployment: provider, NewEnvironment: runEnvironment.NewTaskEnvironment, OutputDir: output})
	if err != nil {
		_ = provider.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sandbox.Close() })
	harnessProvider, err := dockerdeployment.New(dockerdeployment.Options{})
	if err != nil {
		t.Fatal(err)
	}
	manager, err := New(Options{Runtime: harnesscommon.RuntimeOptions{Deployment: harnessProvider, Image: image, OutputDir: output, AgentTimeout: 90 * time.Second, CleanupTimeout: 45 * time.Second, APIKeyLookup: func(string) ([]byte, bool) { return []byte(dshIntegrationKey), true }}, Common: harnesscommon.Options{SubagentsEnabled: true}})
	if err != nil {
		_ = harnessProvider.Close()
		t.Fatal(err)
	}
	harness := &dshRunnerHarness{Manager: manager, modelPort: port}
	t.Cleanup(func() {
		cleanup, done := context.WithTimeout(context.Background(), time.Minute)
		defer done()
		_ = harness.Stop(cleanup)
		_ = harness.Close()
	})
	bridgeProvider, err := dockerdeployment.New(dockerdeployment.Options{})
	if err != nil {
		t.Fatal(err)
	}
	launch := bridgewiring.Launch(bridgeImage)
	launch.RuntimeBackend, launch.ResourceMetrics, launch.Config.Backend = "docker", "docker-stats", "docker"
	launch.Config.BackendEndpoint, launch.Request.Mounts = deploymentwiring.DockerExecutionAccess("")
	service, err := managedbridge.NewService(managedbridge.Options{RunID: runID, Placement: core.RuntimePlacement{AttachmentID: runEnvironment.NetworkName()}, Runtime: bridgeProvider, Launch: launch, BridgeType: "dsh-ssh", RetainRawLog: true, OutputDir: filepath.Join(output, "infrastructure", "bridge")})
	if err != nil {
		_ = bridgeProvider.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, done := context.WithTimeout(context.Background(), time.Minute)
		defer done()
		_ = service.Stop(cleanup)
	})
	if err := service.Start(ctx); err != nil {
		t.Fatal(err)
	}
	bridge, err := service.NewSession(output)
	if err != nil {
		t.Fatal(err)
	}
	benchmark := &dshMCPBenchmark{serverDown: serverDown, task: core.Task{
		ID: "dsh-mcp", Instruction: "Find flights to London on 2026-08-20 with the flight search tool.", Timeout: 2 * time.Minute, NoSandboxTools: true,
		Environment: core.Environment{Image: tools.Image, Workdir: "/workspace", MemoryMB: 1024, AllowNetwork: true,
			Services: core.TaskServices{MCP: []core.TaskMCPService{fdbv3.ToolService()}}},
	}}
	run, err := runner.New(benchmark, harness, sandbox, bridge, runner.Options{RunID: runID, OutputDir: output, CleanupTimeout: time.Minute, Model: core.ModelConfig{Provider: "openai", BaseURL: "http://127.0.0.1/v1", Model: "aries-deterministic", APIKeyEnv: "ARIES_DSH_INTEGRATION_KEY"}})
	if err != nil {
		t.Fatal(err)
	}
	result, runErr := run.Run(ctx)
	mu.Lock()
	defer mu.Unlock()
	t.Logf("tools DSH offered: %v", offeredNames)
	if len(problems) != 0 {
		t.Fatalf("model fixture: %s", strings.Join(problems, "; "))
	}
	if serverDown {
		if len(result.Tasks) != 1 || result.Tasks[0].Harness.Status != core.StatusFailed ||
			!strings.Contains(result.Tasks[0].Harness.Error, "did not complete an MCP handshake") || offered || calls != 0 {
			t.Fatalf("a task whose MCP server is down was not refused at start: %v; %#v; offered %t", runErr, result, offered)
		}
		t.Logf("start refused: %s", result.Tasks[0].Harness.Error)
		return
	}
	if runErr != nil || len(result.Tasks) != 1 {
		t.Fatalf("real DSH Runner: %v; %#v", runErr, result)
	}
	task := result.Tasks[0]
	if task.Harness.Status != core.StatusSucceeded || task.Harness.FinalResponse != dshMCPFinal || !benchmark.evaluated || task.Evaluation.Score != 1 ||
		task.Isolation.Status != core.StatusConfirmed || task.Cleanup.Status != core.StatusSucceeded || !offered || calls != 1 || results == 0 {
		t.Fatalf("incomplete Runner result: %#v; offered %t, calls %d, results %d", task, offered, calls, results)
	}
	if errors.Is(runErr, context.DeadlineExceeded) {
		t.Fatal(runErr)
	}
}
