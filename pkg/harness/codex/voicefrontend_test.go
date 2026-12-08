package codex

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	audioinput "github.com/hyscale-lab/aries/pkg/audio"
	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/harness"
	"github.com/hyscale-lab/aries/pkg/harness/qwenaudio"
)

// frontendDeployment serves a fake qwen-audio Gateway at the runtime address.
type frontendDeployment struct {
	*fakeDeployment
	t            *testing.T
	server       *httptest.Server
	token        string
	backendCode  string
	completeTask bool

	mu       sync.Mutex
	received []string
	appended int
}

func newFrontendDeployment(t *testing.T, fake *fakeDeployment) *frontendDeployment {
	f := &frontendDeployment{fakeDeployment: fake, t: t, backendCode: "READY", completeTask: true}
	t.Cleanup(func() {
		if f.server != nil {
			f.server.Close()
		}
	})
	return f
}

func (f *frontendDeployment) Address(_ context.Context, _ string, port int) (string, error) {
	if port != qwenaudio.GatewayPort {
		return "", io.ErrUnexpectedEOF
	}
	if f.server == nil {
		f.token = string(runtimeArchiveEntries(f.t, f.archive)[strings.TrimPrefix(gatewayKeyPath, "/")].content)
		f.server = httptest.NewServer(http.HandlerFunc(f.serve))
	}
	return strings.TrimPrefix(f.server.URL, "http://"), nil
}

func (f *frontendDeployment) serve(w http.ResponseWriter, r *http.Request) {
	if f.token == "" || r.Header.Get("Authorization") != "Bearer "+f.token {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	switch r.URL.Path {
	case "/api/health":
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "status": "ready", "realtimeInputSampleRate": 16000,
			"backend": map[string]any{"ok": f.backendCode == "READY", "code": f.backendCode, "message": "backend message"}})
	case "/api/realtime":
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		f.session(conn)
	default:
		http.NotFound(w, r)
	}
}

func (f *frontendDeployment) session(conn *websocket.Conn) {
	var hello map[string]any
	if conn.ReadJSON(&hello) != nil {
		return
	}
	send := func(message map[string]any) { _ = conn.WriteJSON(message) }
	send(map[string]any{"type": "session.ready", "event_id": "g1", "request_event_id": hello["event_id"], "protocol_version": "7.0.0", "session_id": "main", "capabilities": hello["capabilities"]})
	send(map[string]any{"type": "voice.ready", "event_id": "g2", "inputSampleRate": 16000})
	for {
		var message map[string]any
		if conn.ReadJSON(&message) != nil {
			return
		}
		typ, _ := message["type"].(string)
		f.mu.Lock()
		f.received = append(f.received, typ)
		if typ == "input_audio_buffer.append" {
			f.appended++
		}
		first := typ == "input_audio_buffer.append" && f.appended == 1
		f.mu.Unlock()
		if !first {
			continue
		}
		send(map[string]any{"type": "response.started", "responseId": "r1"})
		send(map[string]any{"type": "audio.delta", "responseId": "r1", "sampleRate": 24000, "audio": base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{1, 0}, 2400))})
		send(map[string]any{"type": "audio.done", "responseId": "r1"})
		send(map[string]any{"type": "tool.call", "callId": "c1", "name": "spawn_thinking", "surface": "backend", "status": "received", "arguments": map[string]any{"objective": "track order CAT"}})
		send(map[string]any{"type": "task.accepted", "sequence": 1, "task": map[string]any{"id": "t1", "workState": "submitted", "status": "scheduled"}})
		if f.completeTask {
			send(map[string]any{"type": "task.completed", "sequence": 2, "task": map[string]any{"id": "t1", "workState": "completed", "status": "completed", "result": "Order CAT is out for delivery"}})
		}
	}
}

func (f *frontendDeployment) receivedTypes() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.received)
}

// voiceFrontendManager is testManager in voice-frontend mode, with a frontend
// key distinct from the model key.
func voiceFrontendManager(t *testing.T) (*Manager, *frontendDeployment, core.HarnessRequest) {
	t.Helper()
	manager, fake, request, _ := testManager(t, Options{Mode: ModeVoiceFrontend, VoiceFrontend: qwenaudio.Options{
		Condition: qwenaudio.Delegated, Frontend: qwenaudio.Frontend{Provider: "openai", Model: "gpt-realtime-2.1"},
		APIKeyEnv: "OPENAI_API_KEY", Instructions: "Always use the tools.",
		ListenAfter: 2 * time.Second, QuietDuration: 300 * time.Millisecond,
	}})
	frontend := newFrontendDeployment(t, fake)
	manager.runtime.Options.Deployment = frontend
	manager.runtime.Options.AgentTimeout = 10 * time.Second
	manager.runtime.Options.StartTimeout = 3 * time.Second
	manager.runtime.Options.APIKeyLookup = func(name string) ([]byte, bool) {
		if name == "OPENAI_API_KEY" {
			return []byte("frontend-secret"), true
		}
		return []byte("test-model-secret"), true
	}
	request.Audio = taskAudio(t)
	return manager, frontend, request
}

func taskAudio(t *testing.T) *core.AudioInput {
	t.Helper()
	wav, err := audioinput.EncodeWAVPCM16Mono(bytes.Repeat([]byte{0x10, 0x01}, 4800), 48000) // 100 ms
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "input.wav")
	if err := os.WriteFile(path, wav, 0o600); err != nil {
		t.Fatal(err)
	}
	return &core.AudioInput{Path: path}
}

func TestVoiceFrontendRunsCodexBehindTheGatewayAndReturnsTheRecordedResponse(t *testing.T) {
	manager, fake, request := voiceFrontendManager(t)
	if err := manager.Start(context.Background(), request); err != nil {
		t.Fatal(err)
	}

	// The runtime serves the Gateway, dropped to the unprivileged user, and
	// the Gateway starts codex-acp on the staged, pinned CLI.
	created := fake.request
	if created.ServicePort != qwenaudio.GatewayPort || !strings.Contains(strings.Join(created.Args, " "), "setpriv --reuid=65532 --regid=65532 --clear-groups "+frontendLauncherPath) {
		t.Fatalf("runtime request = port %d args %v", created.ServicePort, created.Args)
	}
	for _, want := range []string{"AGENT_PROTOCOL=codex", "CODEX_ACP_BIN=" + codexACPPath, "CODEX_PATH=" + codexPath, "CODEX_WORKSPACE=" + request.Endpoint.Workdir, "CODEX_HOME=" + codexHome, "HOME=" + frontendRoot, "QWEN_AUDIO_AGENT_BACKEND_PERMISSION_MODE=full", "QWEN_AUDIO_AGENT_COMPUTER_USE=false"} {
		if !slices.Contains(created.Env, want) {
			t.Errorf("runtime env lacks %q: %v", want, created.Env)
		}
	}
	if !slices.Contains(created.Env, "PATH="+nodeRoot+"/bin:"+runtimePath) {
		t.Errorf("runtime PATH lacks Node: %v", created.Env)
	}
	entries := runtimeArchiveEntries(t, fake.archive)
	dotenv := entries[strings.TrimPrefix(codexDotenvPath, "/")]
	if string(dotenv.content) != "ARIES_MODEL_KEY='test-model-secret'\n" || dotenv.header.Mode != 0o600 || dotenv.header.Uid != frontendUID {
		t.Fatalf("Codex .env = %q mode %o uid %d", dotenv.content, dotenv.header.Mode, dotenv.header.Uid)
	}
	for _, path := range []string{modelKeyPath, agentWrapperPath} {
		if _, ok := entries[strings.TrimPrefix(path, "/")]; ok {
			t.Errorf("voice-frontend runtime staged the exec route's %s", path)
		}
	}
	for _, path := range []string{"run/aries", "run/aries/codex/home", strings.TrimPrefix(codexPath, "/"), strings.TrimPrefix(configPath, "/"), strings.TrimPrefix(frontendConfigDir, "/")} {
		if entry, ok := entries[path]; !ok || entry.header.Uid != frontendUID {
			t.Errorf("%s is not staged for the unprivileged user", path)
		}
	}
	if string(entries[strings.TrimPrefix(frontendKeyPath, "/")].content) != "frontend-secret" {
		t.Fatal("frontend key was not staged")
	}
	launcher := entries[strings.TrimPrefix(frontendLauncherPath, "/")].content
	if !bytes.Contains(launcher, []byte("exec qwenaudio gateway --lan")) || !bytes.Contains(launcher, []byte("cat '"+frontendKeyPath+"'")) {
		t.Fatalf("launcher:\n%s", launcher)
	}
	if string(entries[strings.TrimPrefix(frontendAssistantPath, "/")].content) != "Always use the tools." {
		t.Fatal("persona was not staged")
	}
	config := entries[strings.TrimPrefix(configPath, "/")].content
	for _, secret := range []string{"frontend-secret", "test-model-secret", fake.token} {
		if strings.Contains(strings.Join(created.Env, "\n"), secret) || bytes.Contains(config, []byte(secret)) || bytes.Contains(launcher, []byte(secret)) {
			t.Fatalf("secret %q rendered outside its staged file", secret)
		}
	}

	fake.logs = []byte("INFO gateway task.completed {\"taskId\":\"task_1\"}\nkey test-model-secret\n")
	result, err := manager.Run(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != core.StatusSucceeded || result.FinalResponse != "Order CAT is out for delivery" || result.Response == nil {
		t.Fatalf("result = %#v", result)
	}
	pcm, rate, err := audioinput.ReadWAVFilePCM16Mono(result.Response.AudioPath)
	if err != nil || rate != 24000 || !bytes.Contains(pcm, []byte{1, 0, 1, 0}) {
		t.Fatalf("recorded response: %d bytes at %d Hz, %v", len(pcm), rate, err)
	}
	received := fake.receivedTypes()
	if !slices.Contains(received, "playback.started") || !slices.Contains(received, "playback.ended") {
		t.Fatalf("Gateway received %v, want playback receipts", received)
	}
	harnessDir := filepath.Dir(result.Response.AudioPath)
	if content, err := os.ReadFile(filepath.Join(harnessDir, "frontend-result.json")); err != nil || !strings.Contains(string(content), `"track order CAT"`) {
		t.Fatalf("frontend result: %s, %v", content, err)
	}
	// The App Server's native rollouts are the backend's evidence.
	if fake.downloadPath != codexHome+"/sessions" {
		t.Fatalf("rollouts read from %q", fake.downloadPath)
	}
	if _, err := os.Stat(filepath.Join(harnessDir, "sessions", filepath.Base(testRollout))); err != nil {
		t.Fatalf("rollout not retained: %v", err)
	}
	// The Gateway's own log is kept, with secrets filtered out.
	if gatewayLog, err := os.ReadFile(filepath.Join(harnessDir, "gateway.log")); err != nil || !bytes.Contains(gatewayLog, []byte("task.completed")) || bytes.Contains(gatewayLog, []byte("test-model-secret")) {
		t.Fatalf("Gateway log: %q, %v", gatewayLog, err)
	}
	if err := manager.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestVoiceFrontendKeepsTheResponseWhenNoTaskCompletes(t *testing.T) {
	manager, fake, request := voiceFrontendManager(t)
	fake.completeTask = false
	if err := manager.Start(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	defer manager.Stop(context.Background())
	result, err := manager.Run(context.Background(), "")
	if err == nil || result.Status != core.StatusFailed || !strings.Contains(err.Error(), "no backend Task completed") {
		t.Fatalf("result %#v, err %v", result, err)
	}
	if result.Response == nil {
		t.Fatal("a failed run dropped the recorded response")
	}
}

func TestVoiceFrontendRequiresARolloutFromACompletedTask(t *testing.T) {
	manager, fake, request := voiceFrontendManager(t)
	fake.rollouts = nil
	if err := manager.Start(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	defer manager.Stop(context.Background())
	result, err := manager.Run(context.Background(), "")
	if err == nil || !strings.Contains(err.Error(), "Codex wrote no rollout") || result.Response == nil {
		t.Fatalf("result %#v, err %v", result, err)
	}
}

func TestVoiceFrontendFailsStartWhenTheBackendCannotStart(t *testing.T) {
	manager, fake, request := voiceFrontendManager(t)
	fake.backendCode = "START_FAILED"
	err := manager.Start(context.Background(), request)
	if err == nil || !strings.Contains(err.Error(), "START_FAILED") {
		t.Fatalf("Start error = %v", err)
	}
	if !fake.removed {
		t.Fatal("a failed start left its runtime")
	}
}

func TestVoiceFrontendRefusesModelKeysItsDotenvCannotCarry(t *testing.T) {
	for name, edit := range map[string]func(*Manager, *core.HarnessRequest){
		"CODEX_ variable": func(_ *Manager, request *core.HarnessRequest) { request.Model.APIKeyEnv = "CODEX_API_KEY" },
		// Codex uppercases .env names before dropping CODEX_ ones.
		"lowercase codex_ variable":  func(_ *Manager, request *core.HarnessRequest) { request.Model.APIKeyEnv = "codex_api_key" },
		"mixed-case Codex_ variable": func(_ *Manager, request *core.HarnessRequest) { request.Model.APIKeyEnv = "Codex_Key" },
		"quoted key": func(manager *Manager, _ *core.HarnessRequest) {
			manager.runtime.Options.APIKeyLookup = func(string) ([]byte, bool) { return []byte("it's"), true }
		},
	} {
		t.Run(name, func(t *testing.T) {
			manager, fake, request := voiceFrontendManager(t)
			edit(manager, &request)
			if err := manager.Start(context.Background(), request); err == nil || !strings.Contains(err.Error(), "voice-frontend") {
				t.Fatalf("Start error = %v", err)
			}
			if len(fake.calls) != 0 {
				t.Fatalf("a refused request touched the deployment: %v", fake.calls)
			}
		})
	}
}

func TestCodexModeOptionsAreChecked(t *testing.T) {
	base := Options{CodexPath: "codex", CodexVersion: supportedVersion, Runtime: harness.RuntimeOptions{Deployment: &fakeDeployment{}, Image: testImage, OutputDir: t.TempDir()}}
	for name, options := range map[string]Options{
		"unknown mode":           {Mode: "realtime"},
		"voice options in agent": {VoiceFrontend: qwenaudio.Options{Condition: qwenaudio.Delegated}},
		"invalid voice options":  {Mode: ModeVoiceFrontend, VoiceFrontend: qwenaudio.Options{Frontend: qwenaudio.Frontend{Provider: "other"}}},
	} {
		t.Run(name, func(t *testing.T) {
			options.CodexPath, options.CodexVersion, options.Runtime = base.CodexPath, base.CodexVersion, base.Runtime
			if _, err := New(options); err == nil {
				t.Fatal("New accepted invalid mode options")
			}
		})
	}
}

func TestVoiceFrontendImageTagNamesThePins(t *testing.T) {
	pins := VoiceFrontendPins{Node: "24.22.3", NodeSHA256: map[string]string{"amd64": strings.Repeat("a", 64)}, CodexACP: "1.13.1", QwenAudioAgent: "2.2.0"}
	image, err := VoiceFrontendImage("docker.io/library/debian:12.12-slim", pins, "amd64")
	if err != nil || !strings.HasPrefix(image, voiceFrontendImageRepo+":qaa2.2.0-acp1.13.1-node24.22.3-") || !strings.HasSuffix(image, "-12.12-slim") {
		t.Fatalf("image = %q, %v", image, err)
	}
	args, err := VoiceFrontendBuildArgs("docker.io/library/debian:12.12-slim", pins, "amd64")
	if err != nil || args["NODE_URL"] != "https://nodejs.org/dist/v24.22.3/node-v24.22.3-linux-x64.tar.gz" || args["NODE_SHA256"] != strings.Repeat("a", 64) {
		t.Fatalf("args = %v, %v", args, err)
	}
	if _, err := VoiceFrontendImage("docker.io/library/debian:12.12-slim", pins, "arm64"); err == nil {
		t.Fatal("an architecture without a pinned checksum was accepted")
	}
	pins.CodexACP = "latest"
	if _, err := VoiceFrontendImage("docker.io/library/debian:12.12-slim", pins, "amd64"); err == nil {
		t.Fatal("an unpinned codex-acp was accepted")
	}
}

// In frontend-direct no Codex runs: the frontend calls the task's MCP servers
// through the staged loopback relays.
func TestVoiceFrontendDirectStagesRelaysWithoutABackend(t *testing.T) {
	manager, fake, request := voiceFrontendManager(t)
	manager.voice.Condition = qwenaudio.FrontendDirect
	request.Connectivity.MCPServers = []core.MCPServerConfig{{Name: "fdbv3", Transport: "streamable-http", URL: "http://sandbox:8400/mcp"}}
	if err := manager.Start(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	defer manager.Stop(context.Background())
	if !slices.Contains(fake.request.Env, "AGENT_PROTOCOL=none") || !slices.Contains(fake.request.Env, "QWEN_AUDIO_FRONTEND_MCP_CONFIG="+frontendMCPConfigPath) {
		t.Fatalf("runtime env = %v", fake.request.Env)
	}
	entries := runtimeArchiveEntries(t, fake.archive)
	for _, path := range []string{frontendForwarderPath, frontendMCPScriptPath} {
		if len(entries[strings.TrimPrefix(path, "/")].content) == 0 {
			t.Errorf("relay %s was not staged", path)
		}
	}
	fake.rollouts = nil
	result, err := manager.Run(context.Background(), "")
	if err != nil || result.Status != core.StatusSucceeded {
		t.Fatalf("frontend-direct without a rollout: %#v, %v", result, err)
	}
}
