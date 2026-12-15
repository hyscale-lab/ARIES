//go:build integration

package codex_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/containerd/errdefs"
	benchmarkwiring "github.com/hyscale-lab/aries/internal/app/wiring/benchmark"
	bridgewiring "github.com/hyscale-lab/aries/internal/app/wiring/bridge"
	deploymentwiring "github.com/hyscale-lab/aries/internal/app/wiring/deployment"
	"github.com/hyscale-lab/aries/internal/testutil/dockerroute"
	"github.com/hyscale-lab/aries/pkg/benchmark/fdbv3"
	managedbridge "github.com/hyscale-lab/aries/pkg/bridge"
	bridgecodex "github.com/hyscale-lab/aries/pkg/bridge/ssh/codex"
	"github.com/hyscale-lab/aries/pkg/config"
	"github.com/hyscale-lab/aries/pkg/core"
	dockerdeployment "github.com/hyscale-lab/aries/pkg/deployment/docker"
	harnesscommon "github.com/hyscale-lab/aries/pkg/harness"
	codexharness "github.com/hyscale-lab/aries/pkg/harness/codex"
	"github.com/hyscale-lab/aries/pkg/harness/qwenaudio"
	tasksandbox "github.com/hyscale-lab/aries/pkg/sandbox"
	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/client"
	"github.com/sirupsen/logrus"
)

const voiceFrontendFrontendKey = "sk-codex-frontend-not-a-real-key"

// The voice-frontend route through real containers: qwen-audio's Gateway in
// the derived image starts codex-acp, which runs the staged, pinned CLI as
// `codex app-server` with ARIES's CODEX_HOME. The control condition submits
// the instruction as a Task. The sandbox is FDB-v3's tool-server image, with
// its tool server started as FDB-v3 starts it, which needs a prepared FDB-v3
// root (`aries setup` on an fdbv3 profile). The frontend's realtime endpoint
// is a refused loopback port, so nothing leaves the host.
//
// The shell scenario proves the App Server uses ARIES's remote environment:
// its command runs in the sandbox through the codex-ssh bridge.
func TestCodexVoiceFrontendBackendDirectShellReachesSandboxThroughBridge(t *testing.T) {
	runVoiceFrontendScenario(t, false)
}

// The MCP scenario is a backend-direct control of the native Codex MCP leg
// that a delegated FDB-v3 task uses: with no sandbox tools Codex offers no
// shell, patch or image tool, and the task's tool server in the sandbox
// records the MCP call the model makes, with its arguments.
func TestCodexVoiceFrontendBackendDirectCallsTaskMCPWithoutSandboxTools(t *testing.T) {
	runVoiceFrontendScenario(t, true)
}

func runVoiceFrontendScenario(t *testing.T, mcp bool) {
	t.Helper()
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	binary := integrationExecutable(t, "ARIES_CODEX_BINARY", filepath.Join(root, ".cache", "codex", "0.157.1", "codex"))
	helper := integrationExecutable(t, "ARIES_CODEX_SSH_CLIENT", filepath.Join(root, "bin", "aries-codex-ssh"))
	versions, err := config.LoadVersions(filepath.Join(root, "configs", "versions.json"))
	if err != nil {
		t.Fatal(err)
	}
	specs, err := fdbv3.Images(filepath.Join(root, ".cache", "fdbv3"), benchmarkwiring.FDBv3Pins(versions.FDBv3))
	if err != nil {
		t.Fatalf("FDB-v3 tool image needs a prepared root (run aries setup on an fdbv3 profile): %v", err)
	}
	tools := specs[0]
	buildCtx, buildCancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer buildCancel()
	if err := dockerdeployment.PullImages(buildCtx, "", []string{versions.Codex.Image}); err != nil {
		t.Fatal(err)
	}
	if err := dockerdeployment.BuildImage(buildCtx, "", tools.Image, tools.Dockerfile, tools.Files, tools.BuildArgs); err != nil {
		t.Fatal(err)
	}
	pins := codexharness.VoiceFrontendPins{
		Node: versions.Codex.Node, NodeSHA256: map[string]string{"amd64": versions.Codex.NodeSHA256.AMD64, "arm64": versions.Codex.NodeSHA256.ARM64},
		CodexACP: versions.Codex.CodexACP, QwenAudioAgent: versions.QwenAudioAgent,
	}
	image, err := codexharness.VoiceFrontendImage(versions.Codex.Image, pins, runtime.GOARCH)
	if err != nil {
		t.Fatal(err)
	}
	args, err := codexharness.VoiceFrontendBuildArgs(versions.Codex.Image, pins, runtime.GOARCH)
	if err != nil {
		t.Fatal(err)
	}
	if err := dockerdeployment.BuildImage(buildCtx, "", image, codexharness.VoiceFrontendDockerfile, nil, args); err != nil {
		t.Fatal(err)
	}
	t.Logf("voice-frontend image %s", image)

	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	api, err := client.New(client.FromEnv)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = api.Close() })
	output := t.TempDir()
	logger := logrus.New()
	logger.SetOutput(io.Discard)
	runID := fmt.Sprintf("codex-voicefrontend-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		cleanup, done := context.WithTimeout(context.Background(), 30*time.Second)
		defer done()
		filters := client.Filters{}.Add("label", "aries.run="+runID)
		remaining, err := api.ContainerList(cleanup, client.ContainerListOptions{All: true, Filters: filters})
		if err != nil || len(remaining.Items) != 0 {
			t.Errorf("owned container leak count=%d err=%v", len(remaining.Items), err)
		}
	})
	environment := dockerroute.Environment(t, runID)
	provider, err := dockerdeployment.New(dockerdeployment.Options{Logger: logger})
	if err != nil {
		t.Fatal(err)
	}
	sandboxes, err := tasksandbox.New(tasksandbox.Options{Deployment: provider, NewEnvironment: environment.NewTaskEnvironment, OutputDir: output, Logger: logger})
	if err != nil {
		_ = provider.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sandboxes.Close() })
	const taskID = "voice-frontend"
	live, err := sandboxes.Start(ctx, core.SandboxRequest{RunID: runID, TaskID: taskID, Environment: core.Environment{
		Image: tools.Image, Workdir: "/workspace", MemoryMB: 1024, AllowNetwork: true,
		Services: core.TaskServices{MCP: []core.TaskMCPService{fdbv3.ToolService()}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	sandbox := live.(*tasksandbox.Sandbox)
	t.Cleanup(func() {
		cleanup, done := context.WithTimeout(context.Background(), 30*time.Second)
		defer done()
		if err := sandboxes.Stop(cleanup, live); err != nil {
			t.Errorf("sandbox cleanup: %v", err)
		}
	})
	// Start the tool server as FDB-v3's preparation does.
	started, err := sandbox.Exec(ctx, core.Command{Path: "/bin/sh", Args: []string{"-c", `mkdir -p -m 700 /var/lib/aries-fdbv3 && nohup python3 -I /opt/fdbv3/tool_server.py --host 0.0.0.0 --port 8400 --log /var/lib/aries-fdbv3/tool_calls.jsonl >/var/lib/aries-fdbv3/tool_server.log 2>&1 &`}})
	if err != nil || started.ExitCode != 0 {
		t.Fatalf("start FDB-v3 tool server: %#v, %v", started, err)
	}
	for attempt := 0; ; attempt++ {
		probed, err := sandbox.Exec(ctx, core.Command{Path: "/usr/local/bin/python3", Args: []string{"-I", "-c", "import urllib.request; urllib.request.urlopen('http://127.0.0.1:8400/health', timeout=2).read()"}})
		if err == nil && probed.ExitCode == 0 {
			break
		}
		if attempt == 60 {
			t.Fatalf("FDB-v3 tool server did not become ready: %#v, %v", probed, err)
		}
		time.Sleep(500 * time.Millisecond)
	}
	connectivity := sandbox.Connectivity()
	if len(connectivity.MCPServers) != 1 || connectivity.MCPServers[0].Name != fdbv3.ToolServerName {
		t.Fatalf("sandbox MCP servers = %#v", connectivity.MCPServers)
	}

	bridgeRuntime, err := dockerdeployment.New(dockerdeployment.Options{})
	if err != nil {
		t.Fatal(err)
	}
	clientConfig, err := bridgewiring.ClientConfig("codex-ssh", filepath.Dir(helper))
	if err != nil {
		t.Fatal(err)
	}
	// Stage the selected helper itself, whatever its file name.
	clientConfig.SourcePath = helper
	staging, err := bridgecodex.NewStaging(binary)
	if err != nil {
		t.Fatal(err)
	}
	launch := bridgewiring.Launch(versions.Bridge.Image)
	launch.RuntimeBackend, launch.ResourceMetrics = "docker", "docker-stats"
	launch.Config.Backend = "docker"
	launch.Config.BackendEndpoint, launch.Request.Mounts = deploymentwiring.DockerExecutionAccess("")
	service, err := managedbridge.NewService(managedbridge.Options{RunID: runID, Placement: core.RuntimePlacement{AttachmentID: environment.NetworkName()}, Runtime: bridgeRuntime, Launch: launch, Client: clientConfig, Staging: staging, BridgeType: "codex-ssh", RetainRawLog: true, OutputDir: filepath.Join(output, "infrastructure", "bridge")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, done := context.WithTimeout(context.Background(), time.Minute)
		defer done()
		if err := service.Stop(cleanup); err != nil {
			t.Errorf("bridge service cleanup: %v", err)
		}
	})
	if err := service.Start(ctx); err != nil {
		t.Fatal(err)
	}
	bridge, err := service.NewSession(output)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, done := context.WithTimeout(context.Background(), 30*time.Second)
		defer done()
		if err := bridge.Stop(cleanup); err != nil {
			t.Errorf("bridge cleanup: %v", err)
		}
	})
	endpoint, err := bridge.Start(ctx, sandbox)
	if err != nil {
		t.Fatal(err)
	}
	network, err := api.NetworkInspect(ctx, environment.NetworkName(), client.NetworkInspectOptions{})
	if err != nil || len(network.Network.IPAM.Config) == 0 || !network.Network.IPAM.Config[0].Gateway.IsValid() {
		t.Fatalf("run network gateway: %v", err)
	}
	gateway := network.Network.IPAM.Config[0].Gateway.String()
	listener, err := net.Listen("tcp4", net.JoinHostPort(gateway, "0"))
	if err != nil {
		t.Fatal(err)
	}
	_, modelPort, _ := net.SplitHostPort(listener.Addr().String())
	model := &voiceResponsesFixture{mcp: mcp}
	server := &http.Server{Handler: model, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })

	harnessDeployment, err := dockerdeployment.New(dockerdeployment.Options{Logger: logger})
	if err != nil {
		t.Fatal(err)
	}
	harness, err := codexharness.New(codexharness.Options{
		CodexPath: binary, CodexVersion: versions.Codex.Version, Subagents: codexharness.Subagents{Enabled: false},
		Mode: codexharness.ModeVoiceFrontend,
		VoiceFrontend: qwenaudio.Options{
			Condition: qwenaudio.BackendDirect,
			Frontend:  qwenaudio.Frontend{Provider: "openai", URL: "ws://127.0.0.1:9/v1/realtime"},
			APIKeyEnv: "ARIES_TEST_FRONTEND_KEY", ListenAfter: 80 * time.Second, QuietDuration: 2 * time.Second,
		},
		Runtime: harnesscommon.RuntimeOptions{
			Deployment: harnessDeployment, Image: image, OutputDir: output, Logger: logger,
			StartTimeout: 90 * time.Second, AgentTimeout: 150 * time.Second, CleanupTimeout: 45 * time.Second,
			APIKeyLookup: func(name string) ([]byte, bool) {
				if name == "ARIES_TEST_FRONTEND_KEY" {
					return []byte(voiceFrontendFrontendKey), true
				}
				return []byte(integrationKey), true
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, done := context.WithTimeout(context.Background(), 45*time.Second)
		defer done()
		if err := harness.Stop(cleanup); err != nil {
			t.Errorf("harness cleanup: %v", err)
		}
		_ = harness.Close()
	})
	request := core.HarnessRequest{
		RunID: runID, TaskID: taskID, Endpoint: endpoint, Connectivity: connectivity, NoSandboxTools: mcp,
		Model: core.ModelConfig{Provider: "openai", BaseURL: "http://" + net.JoinHostPort(gateway, modelPort) + "/v1", Model: "aries-deterministic-codex", APIKeyEnv: "ARIES_CODEX_TEST_KEY", ReasoningEffort: "low"},
	}
	if err := harness.Start(ctx, request); err != nil {
		t.Fatal(err)
	}
	filters := client.Filters{}.Add("label", "aries.run="+runID).Add("label", "aries.kind=codex-harness")
	containers, err := api.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: filters})
	if err != nil || len(containers.Items) != 1 {
		t.Fatalf("harness container inventory: %v, count=%d", err, len(containers.Items))
	}
	harnessID := containers.Items[0].ID
	inspection, err := api.ContainerInspect(ctx, harnessID, client.ContainerInspectOptions{})
	if err != nil {
		t.Fatal(err)
	}
	metadata, _ := json.Marshal(inspection)
	for _, secret := range []string{integrationKey, voiceFrontendFrontendKey} {
		if bytes.Contains(metadata, []byte(secret)) {
			t.Fatal("a credential entered Docker metadata")
		}
	}
	instruction := "Use the terminal to complete the task in /workspace, then report completion."
	if mcp {
		instruction = "Find flights to London on 2026-08-20 with the flight search tool, then report them."
	}
	result, runErr := harness.Run(ctx, instruction)
	// The App Server is the staged, pinned CLI, and nothing in the runtime
	// runs as root; the inspector and its children are left out of the list.
	processes := harnessProcesses(t, ctx, api, harnessID)
	t.Logf("harness processes (uid cmdline):\n%s", processes)
	appServer := false
	for _, line := range strings.Split(strings.TrimSpace(processes), "\n") {
		uid, cmdline, _ := strings.Cut(line, " ")
		if strings.HasPrefix(cmdline, "/run/aries/codex/codex app-server") {
			appServer = uid == "65532"
		}
		if uid == "0" {
			t.Errorf("runtime process runs as root: %s", cmdline)
		}
	}
	if !appServer {
		t.Error("the staged Codex App Server is not running as the unprivileged user")
	}
	if err := harness.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if err := bridge.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	want := "codex voice shell complete"
	if mcp {
		want = "codex voice mcp complete"
	}
	if runErr != nil || result.Status != core.StatusSucceeded || !strings.Contains(result.FinalResponse, want) {
		for _, filename := range result.LogPaths {
			if strings.HasSuffix(filename, "frontend-result.json") || strings.HasSuffix(filename, "frontend-events.jsonl") || strings.Contains(filename, "rollout-") {
				content, _ := os.ReadFile(filename)
				t.Logf("%s:\n%.6000s", filepath.Base(filename), content)
			}
		}
		model.mu.Lock()
		t.Logf("model requests: %d, tool calls %d, outputs %d, error: %v", model.calls, model.toolCalls, model.toolOutputs, model.err)
		model.mu.Unlock()
		t.Fatalf("Codex voice-frontend run: status=%s final=%q error=%v", result.Status, result.FinalResponse, runErr)
	}
	model.mu.Lock()
	toolCalls, toolOutputs, modelErr := model.toolCalls, model.toolOutputs, model.err
	t.Logf("model requests %d; tools offered with the tool call: %s\n%s", model.calls, model.offered, strings.Join(model.requests, "\n"))
	model.mu.Unlock()
	if modelErr != nil || toolCalls != 1 || toolOutputs != 1 {
		t.Fatalf("Responses exchange: tool calls=%d outputs=%d error=%v", toolCalls, toolOutputs, modelErr)
	}
	if _, err := api.ContainerInspect(ctx, harnessID, client.ContainerInspectOptions{}); !errdefs.IsNotFound(err) {
		t.Fatalf("harness absence was not confirmed: %v", err)
	}
	if connection, err := net.DialTimeout("tcp", endpoint.Address, 200*time.Millisecond); err == nil {
		connection.Close()
		t.Fatal("revoked bridge still accepts connections")
	}
	// The sandbox's own state, read after both isolation gates as an
	// evaluator would.
	check := `set -eu; for entry in /.aries-codex-*; do if [ -e "$entry" ] || [ -L "$entry" ]; then echo "staged executor entry left: $entry" >&2; exit 1; fi; done; `
	if mcp {
		check += `grep -q '"function": "search_flights"' /var/lib/aries-fdbv3/tool_calls.jsonl; test ! -e /workspace/voice-native-state`
	} else {
		check += `test "$(cat /workspace/voice-native-state)" = voice-exec-state`
	}
	verified, err := sandbox.Exec(ctx, core.Command{Path: "/bin/sh", Args: []string{"-c", check}, User: "0:0"})
	calls, _ := sandbox.Exec(ctx, core.Command{Path: "/bin/sh", Args: []string{"-c", "cat /var/lib/aries-fdbv3/tool_calls.jsonl 2>/dev/null || true"}, User: "0:0"})
	t.Logf("sandbox FDB-v3 tool_calls.jsonl: %s", strings.TrimSpace(calls.Stdout))
	if err != nil || verified.ExitCode != 0 {
		t.Fatalf("sandbox state: %#v, %v", verified, err)
	}
	if mcp {
		// The mock answers FL123 for any route, so the forwarded arguments
		// are checked in the tool server's own log.
		forwarded := false
		for _, line := range strings.Split(strings.TrimSpace(calls.Stdout), "\n") {
			var call struct {
				Function string            `json:"function"`
				Args     map[string]string `json:"args"`
			}
			if json.Unmarshal([]byte(line), &call) == nil && call.Function == "search_flights" &&
				call.Args["destination"] == "London" && call.Args["date"] == "2026-08-20" {
				forwarded = true
			}
		}
		if !forwarded {
			t.Fatalf("search_flights was not logged with the model's arguments (London, 2026-08-20): %s", calls.Stdout)
		}
	}
	// Every executor call is a bridge record; without sandbox tools Codex
	// has no environment, so it starts no process through the bridge.
	evidence, err := os.ReadFile(filepath.Join(output, taskID, "bridge", "tool-calls.jsonl"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	processCalls := bytes.Count(evidence, []byte(`process/start`))
	t.Logf("bridge records %d, process calls %d", bytes.Count(evidence, []byte("\n")), processCalls)
	if !mcp && processCalls != 1 || mcp && processCalls != 0 {
		t.Fatalf("bridge process calls = %d (mcp=%t):\n%s", processCalls, mcp, evidence)
	}
	harnessDir := filepath.Join(output, taskID, "harness")
	rollouts, err := filepath.Glob(filepath.Join(harnessDir, "sessions", "rollout-*.jsonl"))
	if err != nil || len(rollouts) == 0 {
		t.Fatalf("App Server rollout was not retained: %v %v", rollouts, err)
	}
	rollout, err := os.ReadFile(rollouts[0])
	if err != nil || !bytes.Contains(rollout, []byte(`"type":"session_meta"`)) || !bytes.Contains(rollout, []byte(`"cwd":"/workspace"`)) {
		t.Fatalf("rollout lacks session evidence: %v\n%.2000s", err, rollout)
	}
	for _, filename := range result.LogPaths {
		content, err := os.ReadFile(filename)
		if err != nil {
			t.Fatal(err)
		}
		for _, secret := range []string{integrationKey, voiceFrontendFrontendKey} {
			if bytes.Contains(content, []byte(secret)) {
				t.Fatalf("credential in artifact %s", filename)
			}
		}
	}
	if err := sandboxes.Stop(ctx, live); err != nil {
		t.Fatal(err)
	}
}

// voiceResponsesFixture is a deterministic Responses endpoint for the App
// Server: the first request that offers the scenario's tool gets one call to
// it, the request carrying its output gets the final answer, and any other
// request (a Gateway-side turn, for one) gets a plain reply.
type voiceResponsesFixture struct {
	mcp bool

	mu          sync.Mutex
	calls       int
	toolCalls   int
	toolOutputs int
	offered     []string
	requests    []string
	err         error
}

func (fixture *voiceResponsesFixture) fail(err error) {
	if fixture.err == nil {
		fixture.err = err
	}
}

func (fixture *voiceResponsesFixture) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	if request.Method != http.MethodPost || request.URL.Path != "/v1/responses" {
		http.NotFound(writer, request)
		return
	}
	if request.Header.Get("Authorization") != "Bearer "+integrationKey {
		fixture.fail(errors.New("Responses credential header is missing"))
		http.Error(writer, "missing credentials", http.StatusUnauthorized)
		return
	}
	content, err := io.ReadAll(io.LimitReader(request.Body, 8<<20))
	if err != nil {
		fixture.fail(err)
		http.Error(writer, "invalid request", http.StatusBadRequest)
		return
	}
	if bytes.Contains(content, []byte(voiceFrontendFrontendKey)) {
		fixture.fail(errors.New("frontend credential entered Responses JSON"))
	}
	fixture.calls++
	var body struct {
		Instructions string `json:"instructions"`
		Reasoning    *struct {
			Effort string `json:"effort"`
		} `json:"reasoning"`
		Tools []struct {
			Type  string `json:"type"`
			Name  string `json:"name"`
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"tools"`
		Input []struct {
			Type    string          `json:"type"`
			Role    string          `json:"role"`
			CallID  string          `json:"call_id"`
			Output  json.RawMessage `json:"output"`
			Content json.RawMessage `json:"content"`
		} `json:"input"`
	}
	if err := json.Unmarshal(content, &body); err != nil {
		fixture.fail(err)
		http.Error(writer, "invalid request", http.StatusBadRequest)
		return
	}
	offered := map[string]bool{}
	var names []string
	for _, tool := range body.Tools {
		offered[tool.Name] = true
		names = append(names, tool.Name)
		for _, nested := range tool.Tools {
			offered[tool.Name+"/"+nested.Name] = true
		}
	}
	effort, lastUser := "", ""
	if body.Reasoning != nil {
		effort = body.Reasoning.Effort
	}
	for _, input := range body.Input {
		if input.Role == "user" {
			lastUser = string(input.Content)
		}
	}
	if len(lastUser) > 160 {
		lastUser = lastUser[len(lastUser)-160:]
	}
	instructions := body.Instructions
	if len(instructions) > 120 {
		instructions = instructions[:120]
	}
	// codex-acp starts each turn with an explicit effort; it must be the
	// profile's, from config.toml, not the adapter's own default.
	if len(body.Tools) != 0 && effort != "low" {
		fixture.fail(fmt.Errorf("Codex sent reasoning effort %q, want the profile's low", effort))
	}
	fixture.requests = append(fixture.requests, fmt.Sprintf("#%d effort=%q tools=%d inputs=%d instructions=%q last user=%s", fixture.calls, effort, len(body.Tools), len(body.Input), instructions, lastUser))
	var output json.RawMessage
	for _, input := range body.Input {
		if input.Type == "function_call_output" && input.CallID == "call-voice-tool" {
			output = input.Output
		}
	}
	item := map[string]any{"type": "message", "role": "assistant", "id": fmt.Sprintf("message-%d", fixture.calls), "content": []any{map[string]any{"type": "output_text", "text": "acknowledged"}}}
	switch {
	case output != nil:
		fixture.toolOutputs++
		marker, final := "VOICE_REMOTE_CODEX_OK", "codex voice shell complete"
		if fixture.mcp {
			marker, final = "FL123", "codex voice mcp complete"
		}
		if !bytes.Contains(output, []byte(marker)) {
			fixture.fail(fmt.Errorf("tool output lacks %s: %s", marker, output))
		}
		item["content"] = []any{map[string]any{"type": "output_text", "text": final}}
	case fixture.mcp && offered["mcp__fdbv3/search_flights"] && fixture.toolCalls == 0:
		for _, sandboxTool := range []string{"exec_command", "write_stdin", "apply_patch", "view_image"} {
			if offered[sandboxTool] {
				fixture.fail(fmt.Errorf("Codex offered sandbox tool %s to a task without sandbox tools", sandboxTool))
			}
		}
		fixture.toolCalls++
		fixture.offered = names
		arguments, _ := json.Marshal(map[string]any{"destination": "London", "date": "2026-08-20"})
		item = map[string]any{"type": "function_call", "call_id": "call-voice-tool", "namespace": "mcp__fdbv3", "name": "search_flights", "arguments": string(arguments)}
	case !fixture.mcp && offered["exec_command"] && fixture.toolCalls == 0:
		fixture.toolCalls++
		fixture.offered = names
		// The command must run in the sandbox (only the FDB-v3 tool image has
		// the tool server), in the task workdir, without the model key.
		command := `set -eu; test -z "${ARIES_CODEX_TEST_KEY+x}"; test ! -e /run/aries/codex/home/.env; test "$PWD" = /workspace; test -e /opt/fdbv3/tool_server.py; printf voice-exec-state > /workspace/voice-native-state; printf VOICE_REMOTE_CODEX_OK`
		arguments, _ := json.Marshal(map[string]any{"cmd": command, "workdir": "/workspace", "yield_time_ms": 10000, "max_output_tokens": 1000})
		item = map[string]any{"type": "function_call", "call_id": "call-voice-tool", "name": "exec_command", "arguments": string(arguments)}
	}
	writer.Header().Set("Content-Type", "text/event-stream")
	id := fmt.Sprintf("response-%d", fixture.calls)
	events := []map[string]any{{"type": "response.created", "response": map[string]any{"id": id}}}
	// A message streams its text as a served model does: codex-acp relays
	// the App Server's text deltas, not the completed item, to ACP.
	if item["type"] == "message" {
		text := item["content"].([]any)[0].(map[string]any)["text"]
		events = append(events,
			map[string]any{"type": "response.output_item.added", "output_index": 0, "item": map[string]any{"type": "message", "role": "assistant", "id": item["id"], "content": []any{}}},
			map[string]any{"type": "response.output_text.delta", "output_index": 0, "content_index": 0, "item_id": item["id"], "delta": text},
		)
	}
	events = append(events,
		map[string]any{"type": "response.output_item.done", "output_index": 0, "item": item},
		map[string]any{"type": "response.completed", "response": map[string]any{"id": id, "usage": map[string]any{"input_tokens": 1, "output_tokens": 1, "total_tokens": 2}}},
	)
	for _, event := range events {
		encoded, _ := json.Marshal(event)
		_, _ = fmt.Fprintf(writer, "event: %s\ndata: %s\n\n", event["type"], encoded)
	}
}

// harnessProcesses lists "uid cmdline" for each process in the runtime,
// through the Docker API rather than the harness's own path. The inspector
// runs as root, so it and its children are identified by process ID and left
// out; nothing is exempted by its command line.
func harnessProcesses(t *testing.T, ctx context.Context, api *client.Client, id string) string {
	t.Helper()
	script := `echo "inspector $$"; for p in /proc/[0-9]*; do [ -r "$p/status" ] || continue; printf '%s %s %s %s\n' "${p#/proc/}" "$(sed -n 's/^PPid:[[:space:]]*\([0-9]*\).*/\1/p' "$p/status")" "$(sed -n 's/^Uid:[[:space:]]*\([0-9]*\).*/\1/p' "$p/status")" "$(tr '\000' ' ' < "$p/cmdline")"; done`
	created, err := api.ExecCreate(ctx, id, client.ExecCreateOptions{Cmd: []string{"/bin/sh", "-c", script}, User: "0:0", AttachStdout: true, AttachStderr: true})
	if err != nil {
		t.Fatal(err)
	}
	attached, err := api.ExecAttach(ctx, created.ID, client.ExecAttachOptions{})
	if err != nil {
		t.Fatal(err)
	}
	defer attached.Close()
	var stdout, stderr bytes.Buffer
	if _, err := stdcopy.StdCopy(&stdout, &stderr, attached.Reader); err != nil {
		t.Fatal(err)
	}
	inspector, rows := "", [][4]string{}
	for _, line := range strings.Split(strings.TrimSpace(stdout.String()), "\n") {
		if pid, ok := strings.CutPrefix(line, "inspector "); ok {
			inspector = pid
			continue
		}
		fields := strings.SplitN(line, " ", 4)
		if len(fields) < 3 {
			continue
		}
		rows = append(rows, [4]string{fields[0], fields[1], fields[2], strings.TrimSpace(strings.Join(fields[3:], ""))})
	}
	if inspector == "" {
		t.Fatalf("process inspector did not report its PID: %s", stdout.String())
	}
	ours := map[string]bool{inspector: true}
	for changed := true; changed; {
		changed = false
		for _, row := range rows {
			if !ours[row[0]] && ours[row[1]] {
				ours[row[0]], changed = true, true
			}
		}
	}
	var listed strings.Builder
	for _, row := range rows {
		if !ours[row[0]] {
			fmt.Fprintf(&listed, "%s %s\n", row[2], row[3])
		}
	}
	return listed.String()
}
