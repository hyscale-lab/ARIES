//go:build integration

package openclaw

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/client"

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
	"github.com/hyscale-lab/aries/pkg/harness/qwenaudio"
	"github.com/hyscale-lab/aries/pkg/runner"
	tasksandbox "github.com/hyscale-lab/aries/pkg/sandbox"
)

const (
	voiceProof       = "ARIES_OPENCLAW_VOICE_OK"
	voiceProofPath   = "/tmp/aries-openclaw-voice-proof"
	voiceFinalText   = "Completed the voice-frontend task."
	fdbv3CallLogPath = "/var/lib/aries-fdbv3/tool_calls.jsonl"
	// fdbv3StartScript is FDB-v3's own tool-server start (fdbv3's
	// toolServerStartScript): $1 private directory, $2 port, $3 call log,
	// $4 server log.
	fdbv3StartScript = `rm -rf -- "$1" && mkdir -p -m 700 -- "$1" && ` +
		`nohup python3 -I /opt/fdbv3/tool_server.py --host 0.0.0.0 --port "$2" --log "$3" >"$4" 2>&1 &`
)

// voiceOpenClaw points the model at the deterministic host endpoint
// reachable through the task's Docker gateway and records the runtime.
type voiceOpenClaw struct {
	*Manager
	modelPort string
	id        string
	endpoint  string
}

func (h *voiceOpenClaw) Start(ctx context.Context, request core.HarnessRequest) error {
	gateway, err := dockerroute.Listen(ctx, request.Connectivity.Placement.AttachmentID)
	if err != nil {
		return err
	}
	request.Model.BaseURL = "http://" + net.JoinHostPort(gateway.AdvertiseHost, h.modelPort) + "/v1"
	h.endpoint = request.Endpoint.Address
	if err := h.Manager.Start(ctx, request); err != nil {
		return err
	}
	h.id = h.active.ID
	return nil
}

// fdbv3ToolBenchmark is one FDB-v3-shaped task: the tool server runs in the
// sandbox and is declared as the task's MCP service; Evaluate reads the
// call log (or the exec proof) after both isolation gates.
type fdbv3ToolBenchmark struct {
	task      core.Task
	api       *client.Client
	harness   *voiceOpenClaw
	live      runner.Sandbox
	evaluated bool
}

func (b *fdbv3ToolBenchmark) Tasks(context.Context) ([]core.Task, error) {
	return []core.Task{b.task}, nil
}

func (b *fdbv3ToolBenchmark) PrepareSandbox(ctx context.Context, _ core.Task, s runner.Sandbox) error {
	b.live = s
	started, err := s.Exec(ctx, core.Command{Path: "/bin/sh", Args: []string{"-c", fdbv3StartScript, "aries-fdbv3-tools", filepath.Dir(fdbv3CallLogPath), fmt.Sprint(fdbv3.ToolServerPort), fdbv3CallLogPath, filepath.Dir(fdbv3CallLogPath) + "/tool_server.log"}})
	if err != nil || started.ExitCode != 0 {
		return fmt.Errorf("start the FDB-v3 tool server: %#v, %v", started, err)
	}
	health := fmt.Sprintf("http://127.0.0.1:%d/health", fdbv3.ToolServerPort)
	for attempt := 0; attempt < 60; attempt++ {
		probed, err := s.Exec(ctx, core.Command{Path: "/usr/local/bin/python3", Args: []string{"-I", "-c", "import sys, urllib.request; urllib.request.urlopen(sys.argv[1], timeout=2).read()", health}})
		if err == nil && probed.ExitCode == 0 {
			absent, err := s.Exec(ctx, core.Command{Path: "/bin/sh", Args: []string{"-c", `[ ! -e "$1" ] && [ ! -e "$2" ]`, "aries-absence", fdbv3CallLogPath, voiceProofPath}})
			if err != nil || absent.ExitCode != 0 {
				return errors.New("task fixture is not clean")
			}
			return nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	return errors.New("FDB-v3 tool server did not become ready")
}

func (b *fdbv3ToolBenchmark) Evaluate(ctx context.Context, _ core.Task, s runner.Sandbox, _ runner.EvaluationSandboxes) (core.Evaluation, error) {
	if s != b.live {
		return core.Evaluation{}, errors.New("evaluation received a different sandbox")
	}
	if _, err := b.api.ContainerInspect(ctx, b.harness.id, client.ContainerInspectOptions{}); !errdefs.IsNotFound(err) {
		return core.Evaluation{}, fmt.Errorf("harness not positively absent: %v", err)
	}
	if conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "tcp", b.harness.endpoint); err == nil {
		_ = conn.Close()
		return core.Evaluation{}, errors.New("bridge listener survived revocation")
	}
	if b.task.NoSandboxTools {
		calls, err := s.Exec(ctx, core.Command{Path: "/bin/cat", Args: []string{fdbv3CallLogPath}})
		if err != nil || calls.ExitCode != 0 {
			return core.Evaluation{}, fmt.Errorf("read the FDB-v3 call log: %#v, %v", calls, err)
		}
		var call struct {
			Function string            `json:"function"`
			Args     map[string]string `json:"args"`
		}
		lines := strings.Split(strings.TrimSpace(calls.Stdout), "\n")
		if len(lines) != 1 || json.Unmarshal([]byte(lines[0]), &call) != nil || call.Function != "track_order" || call.Args["order_id"] != "CAT" {
			return core.Evaluation{}, fmt.Errorf("FDB-v3 call log = %q", calls.Stdout)
		}
	} else {
		proof, err := s.Exec(ctx, core.Command{Path: "/bin/cat", Args: []string{voiceProofPath}})
		if err != nil || proof.ExitCode != 0 || proof.Stdout != voiceProof+"\n" {
			return core.Evaluation{}, fmt.Errorf("sandbox proof = %#v, %v", proof, err)
		}
	}
	b.evaluated = true
	return core.Evaluation{Status: core.StatusSucceeded, Score: 1, Reward: 1}, nil
}

// The voice-frontend route through real containers: the derived image runs
// ARIES's OpenClaw Gateway with the text route's config and qwen-audio's
// Gateway in front of it, whose OpenClaw backend reaches it through OpenClaw's
// ACP bridge. The control condition submits the instruction as a Task. The
// sandbox is FDB-v3's tool image with its tool server running and declared
// as the task's MCP service, which needs a prepared FDB-v3 root (`aries
// setup` on an fdbv3 profile). With no sandbox tools, as FDB-v3 tasks run,
// the agent sees no exec and its FDB-v3 tool call reaches the sandbox's call
// log; with sandbox tools, its exec reaches the sandbox through the real
// openclaw-ssh bridge without an approval stopping it. The frontend's
// realtime endpoint is a refused loopback port, so nothing leaves the host.
func TestRunnerThroughRealOpenClawVoiceFrontendBackendDirect(t *testing.T) {
	root := repositoryRoot(t)
	versions, err := config.LoadVersions(filepath.Join(root, "configs", "versions.json"))
	if err != nil {
		t.Fatal(err)
	}
	specs, err := fdbv3.Images(filepath.Join(root, ".cache", "fdbv3"), benchmarkwiring.FDBv3Pins(versions.FDBv3))
	if err != nil {
		t.Fatalf("FDB-v3 tool image needs a prepared root (run aries setup on an fdbv3 profile): %v", err)
	}
	tools := specs[0]
	buildCtx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	if err := dockerdeployment.BuildImage(buildCtx, "", tools.Image, tools.Dockerfile, tools.Files, tools.BuildArgs); err != nil {
		t.Fatal(err)
	}
	api, err := client.New(client.FromEnv)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = api.Close() })
	ensureSDKImage(t, buildCtx, api, versions.OpenClaw.Image)
	image, err := VoiceFrontendImage(versions.OpenClaw.Image, versions.QwenAudioAgent)
	if err != nil {
		t.Fatal(err)
	}
	args, err := VoiceFrontendBuildArgs(versions.OpenClaw.Image, versions.QwenAudioAgent)
	if err != nil {
		t.Fatal(err)
	}
	if err := dockerdeployment.BuildImage(buildCtx, "", image, VoiceFrontendDockerfile, nil, args); err != nil {
		t.Fatal(err)
	}
	// Each route runs the same task; the agent must be offered the same tools.
	offered := map[string][]string{}
	for _, route := range []struct {
		name           string
		voice, noTools bool
	}{
		{"mcp-without-sandbox-tools", true, true},
		{"text-route-mcp-without-sandbox-tools", false, true},
		{"exec-through-ssh-bridge", true, false},
		{"text-route-exec-through-ssh-bridge", false, false},
	} {
		t.Run(route.name, func(t *testing.T) {
			offered[route.name] = runOpenClawVoiceFrontend(t, api, versions, image, tools.Image, route.noTools, route.voice)
		})
	}
	for _, name := range []string{"mcp-without-sandbox-tools", "exec-through-ssh-bridge"} {
		if voice, text := offered[name], offered["text-route-"+name]; len(voice) == 0 || !slices.Equal(voice, text) {
			t.Errorf("%s: voice-frontend tools %v, text-route tools %v", name, voice, text)
		}
	}
}

// deterministicVoiceModel answers OpenClaw's chat completions: one tool call,
// then the final text. It records what the agent was offered and told.
type deterministicVoiceModel struct {
	t              *testing.T
	key            string
	noSandboxTools bool

	mu        sync.Mutex
	toolCalls int
	tools     []string
	prompts   []string
	errs      []string
}

func (m *deterministicVoiceModel) fail(w http.ResponseWriter, format string, args ...any) {
	m.mu.Lock()
	m.errs = append(m.errs, fmt.Sprintf(format, args...))
	m.mu.Unlock()
	http.Error(w, fmt.Sprintf(format, args...), http.StatusBadRequest)
}

func (m *deterministicVoiceModel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer "+m.key {
		m.fail(w, "unexpected route or credentials: %s", r.URL.Path)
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
		m.fail(w, "decode: %v", err)
		return
	}
	var names []string
	for _, tool := range body.Tools {
		names = append(names, tool.Function.Name)
	}
	answered := false
	for _, message := range body.Messages {
		if message.Role == "tool" && (strings.Contains(string(message.Content), voiceProof) || strings.Contains(string(message.Content), "CAT")) {
			answered = true
		}
		if message.Role == "user" {
			m.mu.Lock()
			m.prompts = append(m.prompts, string(message.Content))
			m.mu.Unlock()
		}
	}
	message := map[string]any{"role": "assistant", "content": voiceFinalText}
	finish := "stop"
	m.mu.Lock()
	called := m.toolCalls > 0
	m.mu.Unlock()
	if called && !answered {
		// After its call, the fixture answers only from the tool result, so
		// a passing test proves OpenClaw returned it.
		m.fail(w, "continuation after the tool call lacks the tool result (tools offered: %v)", names)
		return
	}
	if len(names) != 0 && !answered {
		m.mu.Lock()
		m.tools = names
		m.toolCalls++
		m.mu.Unlock()
		name, arguments := "exec", map[string]any{"command": "test ! -e /run/aries/model.key && printf '" + voiceProof + "\\n' > " + voiceProofPath + " && cat " + voiceProofPath}
		if m.noSandboxTools {
			name = ""
			for _, candidate := range names {
				if strings.HasSuffix(candidate, "track_order") {
					name = candidate
				}
			}
			if name == "" {
				m.fail(w, "no FDB-v3 track_order tool among %v", names)
				return
			}
			arguments = map[string]any{"order_id": "CAT"}
		}
		encoded, _ := json.Marshal(arguments)
		message = map[string]any{"role": "assistant", "content": nil, "tool_calls": []any{map[string]any{"index": 0, "id": "aries-voice-call", "type": "function", "function": map[string]any{"name": name, "arguments": string(encoded)}}}}
		finish = "tool_calls"
	}
	if !body.Stream {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "aries-voice", "object": "chat.completion", "created": 1, "model": "aries-deterministic", "choices": []any{map[string]any{"index": 0, "message": message, "finish_reason": finish}}, "usage": map[string]int{"prompt_tokens": 10, "completion_tokens": 10, "total_tokens": 20}})
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	for _, chunk := range []map[string]any{{"index": 0, "delta": message, "finish_reason": nil}, {"index": 0, "delta": map[string]any{}, "finish_reason": finish}} {
		data, _ := json.Marshal(map[string]any{"id": "aries-voice", "object": "chat.completion.chunk", "created": 1, "model": "aries-deterministic", "choices": []any{chunk}})
		_, _ = fmt.Fprintf(w, "data: %s\n\n", data)
	}
	_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
}

// runOpenClawVoiceFrontend runs the task through the voice-frontend route,
// or through the text route on the pinned image when voice is false, and
// returns the tools the agent was offered.
func runOpenClawVoiceFrontend(t *testing.T, api *client.Client, versions config.Versions, image, toolsImage string, noSandboxTools, voice bool) []string {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	const key = "aries-openclaw-voice-fake-key-0123456789"
	model := &deterministicVoiceModel{t: t, key: key, noSandboxTools: noSandboxTools}
	listener, err := net.Listen("tcp4", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: model, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	_, port, _ := net.SplitHostPort(listener.Addr().String())

	runID := "openclaw-voice-mcp"
	if !noSandboxTools {
		runID = "openclaw-voice-exec"
	}
	if !voice {
		runID = strings.Replace(runID, "voice", "text", 1)
	}
	output := t.TempDir()
	runEnvironment := dockerroute.Environment(t, runID)
	sandbox, err := tasksandbox.New(tasksandbox.Options{Deployment: integrationDeployment(t), NewEnvironment: runEnvironment.NewTaskEnvironment, OutputDir: output, CleanupTimeout: 30 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := sandbox.Close(); err != nil {
			t.Error(err)
		}
	})
	bridgeRuntime, err := dockerdeployment.New(dockerdeployment.Options{})
	if err != nil {
		t.Fatal(err)
	}
	clientConfig, err := bridgewiring.ClientConfig("openclaw-ssh", filepath.Dir(requiredIntegrationFile(t, "ARIES_SSH_CLIENT")))
	if err != nil {
		t.Fatal(err)
	}
	launch := bridgewiring.Launch(versions.Bridge.Image)
	launch.RuntimeBackend, launch.ResourceMetrics = "docker", "docker-stats"
	launch.Config.Backend = "docker"
	launch.Config.BackendEndpoint, launch.Request.Mounts = deploymentwiring.DockerExecutionAccess("")
	service, err := managedbridge.NewService(managedbridge.Options{RunID: runID, Placement: core.RuntimePlacement{AttachmentID: runEnvironment.NetworkName()}, Runtime: bridgeRuntime, Launch: launch, Client: clientConfig, BridgeType: "openclaw-ssh", RetainRawLog: true, OutputDir: filepath.Join(output, "infrastructure", "bridge")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if err := service.Stop(cleanup); err != nil {
			t.Error(err)
		}
	})
	if err := service.Start(ctx); err != nil {
		t.Fatal(err)
	}
	bridge, err := service.NewSession(output)
	if err != nil {
		t.Fatal(err)
	}
	options := Options{
		Runtime: harnesscommon.RuntimeOptions{
			Deployment: integrationDeployment(t), Image: versions.OpenClaw.Image, OutputDir: output,
			StartTimeout: 90 * time.Second, AgentTimeout: 3 * time.Minute, CleanupTimeout: 45 * time.Second,
			APIKeyLookup: func(string) ([]byte, bool) { return []byte(key), true },
		},
	}
	if voice {
		options.Runtime.Image = image
		options.Common.Mode = ModeVoiceFrontend
		options.VoiceFrontend = qwenaudio.Options{
			Condition: qwenaudio.BackendDirect,
			Frontend:  qwenaudio.Frontend{Provider: "openai", URL: "ws://127.0.0.1:9/v1/realtime"},
			APIKeyEnv: "ARIES_TEST_FRONTEND_KEY", ListenAfter: 150 * time.Second, QuietDuration: 2 * time.Second,
		}
	}
	manager, err := New(options)
	if err != nil {
		t.Fatal(err)
	}
	harness := &voiceOpenClaw{Manager: manager, modelPort: port}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if err := harness.Stop(cleanup); err != nil {
			t.Error(err)
		}
		if err := manager.Close(); err != nil {
			t.Error(err)
		}
	})
	instruction := "Use the shell to write " + voiceProof + " to " + voiceProofPath + ", then report completion."
	if noSandboxTools {
		instruction = "Track order CAT with the order-tracking tool, then report its status."
	}
	benchmark := &fdbv3ToolBenchmark{api: api, harness: harness, task: core.Task{
		ID: "voice-frontend", Instruction: instruction, Timeout: 3 * time.Minute, NoSandboxTools: noSandboxTools,
		Environment: core.Environment{Image: toolsImage, Workdir: "/workspace", Services: core.TaskServices{MCP: []core.TaskMCPService{fdbv3.ToolService()}}},
	}}
	run, err := runner.New(benchmark, harness, sandbox, bridge, runner.Options{
		RunID: runID, OutputDir: output, CleanupTimeout: 60 * time.Second,
		Model: core.ModelConfig{Provider: "openai", BaseURL: "http://127.0.0.1/v1", Model: "aries-deterministic", APIKeyEnv: "ARIES_TEST_MODEL_KEY"},
	})
	if err != nil {
		t.Fatal(err)
	}
	result, err := run.Run(ctx)
	harnessDir := filepath.Join(output, benchmark.task.ID, "harness")
	if err != nil || len(result.Tasks) != 1 {
		logVoiceArtifacts(t, harnessDir)
		t.Fatalf("real OpenClaw voice-frontend Runner: %v; %#v", err, result)
	}
	task := result.Tasks[0]
	model.mu.Lock()
	tools, prompts, toolCalls, modelErrs := slices.Clone(model.tools), slices.Clone(model.prompts), model.toolCalls, slices.Clone(model.errs)
	model.mu.Unlock()
	if task.Harness.Status != core.StatusSucceeded || task.Evaluation.Reward != 1 || !benchmark.evaluated || task.Isolation.Status != core.StatusConfirmed || task.Cleanup.Status != core.StatusSucceeded || toolCalls != 1 || len(modelErrs) != 0 {
		logVoiceArtifacts(t, harnessDir)
		t.Fatalf("Runner task: %#v; tool calls %d; model errors %v", task, toolCalls, modelErrs)
	}
	t.Logf("tools offered to the agent: %v", tools)
	// The tool set is the text route's: no exec or process without sandbox
	// tools, the task's FDB-v3 server's tools in both cases.
	if slices.Contains(tools, "exec") == noSandboxTools || slices.Contains(tools, "process") == noSandboxTools || !slices.ContainsFunc(tools, func(name string) bool { return strings.HasSuffix(name, "track_order") }) {
		t.Fatalf("tools offered = %v (no sandbox tools: %t)", tools, noSandboxTools)
	}
	joined := strings.Join(prompts, "\n")
	if !strings.Contains(joined, instruction) || strings.Contains(joined, "[Working directory:") {
		t.Fatalf("prompts the agent received: %s", joined)
	}
	if !strings.Contains(task.Harness.FinalResponse, voiceFinalText) {
		t.Fatalf("final response = %q", task.Harness.FinalResponse)
	}
	if voice {
		frontendResult, err := os.ReadFile(filepath.Join(harnessDir, "frontend-result.json"))
		if err != nil || !strings.Contains(string(frontendResult), `"condition": "backend-direct"`) {
			t.Fatalf("frontend result = %s, %v", frontendResult, err)
		}
	}
	// The ACP session ran in ARIES's OpenClaw Gateway, whose session
	// archive holds the tool call.
	telemetry, _ := filepath.Glob(filepath.Join(harnessDir, "telemetry", "*.jsonl"))
	found := false
	for _, path := range telemetry {
		content, _ := os.ReadFile(path)
		found = found || strings.Contains(string(content), "aries-voice-call")
	}
	if !found {
		logVoiceArtifacts(t, harnessDir)
		t.Fatalf("no OpenClaw session telemetry records the tool call: %v", telemetry)
	}
	t.Logf("telemetry: %v", telemetry)
	if testing.Verbose() && voice {
		logVoiceArtifacts(t, harnessDir)
		t.Logf("first prompt: %.600s", prompts[0])
	}
	if !noSandboxTools {
		calls, err := os.ReadFile(filepath.Join(output, benchmark.task.ID, "bridge", "tool-calls.jsonl"))
		if err != nil || !strings.Contains(string(calls), `"operation_class":"exec"`) || !strings.Contains(string(calls), voiceProofPath) {
			t.Fatalf("bridge tool calls = %s, %v", calls, err)
		}
	}
	if err := service.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if err := runEnvironment.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	assertNoRunResources(t, ctx, api, runID)
	assertSecretAbsent(t, output, key)
	slices.Sort(tools)
	return tools
}

func logVoiceArtifacts(t *testing.T, harnessDir string) {
	t.Helper()
	for _, name := range []string{"frontend-result.json", "gateway.log"} {
		content, err := os.ReadFile(filepath.Join(harnessDir, name))
		if len(content) > 24<<10 {
			content = content[len(content)-24<<10:]
		}
		t.Logf("%s (%v):\n%s", name, err, content)
	}
}
