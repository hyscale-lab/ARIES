package openclaw

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	audioinput "github.com/hyscale-lab/aries/pkg/audio"
	"github.com/hyscale-lab/aries/pkg/core"
	harnesscommon "github.com/hyscale-lab/aries/pkg/harness"
	"github.com/hyscale-lab/aries/pkg/harness/qwenaudio"
)

// frontendDeployment serves a fake qwen-audio Gateway at the runtime's
// frontend port.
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

func newFrontendDeployment(t *testing.T) *frontendDeployment {
	f := &frontendDeployment{fakeDeployment: newFakeDeployment(), t: t, backendCode: "READY", completeTask: true}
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
		f.token = string(readArchive(f.t, f.archive)[strings.TrimPrefix(gatewayKeyPath, "/")].content)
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

func voiceFrontendManager(t *testing.T, fake *frontendDeployment, condition string) *Manager {
	t.Helper()
	manager, err := New(Options{
		Runtime: harnesscommon.RuntimeOptions{
			Deployment: fake, Image: testOpenClawImage, OutputDir: t.TempDir(),
			StartTimeout: 3 * time.Second, AgentTimeout: 10 * time.Second,
			APIKeyLookup: func(name string) ([]byte, bool) {
				if name == "OPENAI_API_KEY" {
					return []byte("frontend-secret"), true
				}
				return []byte("model-secret"), true
			},
		},
		Common: harnesscommon.Options{Mode: ModeVoiceFrontend},
		VoiceFrontend: qwenaudio.Options{
			Condition: condition, Frontend: qwenaudio.Frontend{Provider: "openai", Model: "gpt-realtime-2.1"},
			APIKeyEnv: "OPENAI_API_KEY", Instructions: "Always use the tools.",
			ListenAfter: 2 * time.Second, QuietDuration: 300 * time.Millisecond,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	manager.newID = func() (string, error) { return "attempt", nil }
	return manager
}

func voiceFrontendRequest(t *testing.T) core.HarnessRequest {
	t.Helper()
	wav, err := audioinput.EncodeWAVPCM16Mono(bytes.Repeat([]byte{0x10, 0x01}, 4800), 48000) // 100 ms
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "input.wav")
	if err := os.WriteFile(path, wav, 0o600); err != nil {
		t.Fatal(err)
	}
	return core.HarnessRequest{
		RunID: "run-1", TaskID: "order-cat", Endpoint: endpointFiles(t), Model: testModel(), NoSandboxTools: true,
		Connectivity: core.HarnessConnectivity{
			Placement:  core.RuntimePlacement{AttachmentID: "aries-net-test"},
			MCPServers: []core.MCPServerConfig{{Name: "fdbv3", URL: "http://sandbox:8400/mcp", Transport: "streamable-http", TimeoutSeconds: 60}},
		},
		Audio: &core.AudioInput{Path: path},
	}
}

func TestVoiceFrontendPlaysTaskAudioAndReturnsTheRecordedResponse(t *testing.T) {
	fake := newFrontendDeployment(t)
	manager := voiceFrontendManager(t, fake, qwenaudio.Delegated)
	request := voiceFrontendRequest(t)
	if err := manager.Start(context.Background(), request); err != nil {
		t.Fatal(err)
	}

	// The runtime serves the frontend; the container environment and the
	// OpenClaw config are the text route's, so OpenClaw's tools, MCP servers
	// and sandbox routing do not change.
	if fake.created.ServicePort != qwenaudio.GatewayPort || !slices.Equal(fake.created.Args, []string{frontendLauncherPath}) {
		t.Fatalf("runtime request = port %d args %v", fake.created.ServicePort, fake.created.Args)
	}
	if !slices.Equal(fake.created.Env, []string{"OPENCLAW_CONFIG_PATH=" + configContainerPath}) {
		t.Fatalf("runtime env = %v", fake.created.Env)
	}
	files := readArchive(t, fake.archive)
	want, err := renderConfig(request.Model, request.Endpoint, ModeAgent, "", false, false, false, 0, MCPOptions{Servers: request.Connectivity.MCPServers, NoSandboxTools: true})
	if err != nil {
		t.Fatal(err)
	}
	if config := files["run/aries/openclaw.json"].content; !bytes.Equal(config, want) || !bytes.Contains(config, []byte(`"exec"`)) || !bytes.Contains(config, []byte(`"fdbv3"`)) {
		t.Fatalf("voice-frontend config differs from the text route's:\n%s", config)
	}
	launcher := string(files[strings.TrimPrefix(frontendLauncherPath, "/")].content)
	for _, want := range []string{
		launcherPath + " openclaw gateway run --port " + upstreamGatewayPort + " --auth token --bind loopback &",
		"until node -e '" + gatewayReadyProbe + "' " + upstreamGatewayPort + "; do",
		"export AGENT_PROTOCOL='openclaw'", "export QWEN_AUDIO_AGENT_BACKEND_PERMISSION_MODE='native'",
		"export QWEN_AUDIO_AGENT_BACKEND_OWNERSHIP='external'", "export OPENCLAW_BASE_URL='http://127.0.0.1:" + upstreamGatewayPort + "'",
		"export OPENCLAW_ACP_BIN='" + acpBridgePath + "'", "export OPENCLAW_GATEWAY_TOKEN_FILE='" + acpTokenFilePath + "'",
		"export QWEN_AUDIO_AGENT_OPENCLAW_WORKSPACE='" + frontendWorkspace + "'", "export QWEN_AUDIO_AGENT_COMPUTER_USE='false'",
		"export HOME='" + frontendRoot + "'", "exec qwenaudio gateway --lan",
	} {
		if !strings.Contains(launcher, want) {
			t.Errorf("launcher lacks %q:\n%s", want, launcher)
		}
	}
	// OpenClaw's Gateway starts before the frontend's settings are exported.
	if strings.Index(launcher, "openclaw gateway run") > strings.Index(launcher, "export ") {
		t.Errorf("OpenClaw would inherit the frontend's settings:\n%s", launcher)
	}
	if bridge := string(files[strings.TrimPrefix(acpBridgePath, "/")].content); !strings.Contains(bridge, `exec /usr/local/bin/node /app/openclaw.mjs "$@" --no-prefix-cwd`) {
		t.Fatalf("ACP bridge = %q", bridge)
	}
	gatewayKey := files["run/aries/gateway.key"].content
	for path, content := range map[string]string{frontendKeyPath: "frontend-secret", acpTokenFilePath: string(gatewayKey), frontendAssistantPath: "Always use the tools."} {
		file := files[strings.TrimPrefix(path, "/")]
		if string(file.content) != content || file.mode != 0o600 || file.uid != 1000 {
			t.Fatalf("staged %s = %#v", path, file)
		}
	}
	if _, staged := files["run/aries/realtime.key"]; staged {
		t.Fatal("the host-side TTS key was staged in the runtime")
	}
	for _, secret := range []string{"frontend-secret", "model-secret", string(gatewayKey)} {
		if strings.Contains(strings.Join(fake.created.Env, "\n"), secret) || strings.Contains(launcher, secret) || bytes.Contains(want, []byte(secret)) {
			t.Fatalf("secret %q rendered outside its staged file", secret)
		}
	}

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
	if result.Response.StreamStart.IsZero() || result.Response.EventsPath == "" {
		t.Fatalf("response = %#v", result.Response)
	}
	received := fake.receivedTypes()
	if !slices.Contains(received, "playback.started") || !slices.Contains(received, "playback.ended") {
		t.Fatalf("Gateway received %v, want playback receipts", received)
	}
	harnessDir := filepath.Dir(result.Response.AudioPath)
	content, err := os.ReadFile(filepath.Join(harnessDir, "frontend-result.json"))
	if err != nil || !strings.Contains(string(content), `"track order CAT"`) || !strings.Contains(string(content), `"condition": "delegated"`) {
		t.Fatalf("frontend result: %s, %v", content, err)
	}
	for _, name := range []string{"gateway.log", "telemetry.index.json", "openclaw.json", "frontend-events.jsonl"} {
		if !slices.Contains(result.LogPaths, filepath.Join(harnessDir, name)) {
			t.Errorf("artifacts %v lack %s", result.LogPaths, name)
		}
	}
	if err := manager.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestVoiceFrontendReportsAnUncompletedTaskAsAFailureButKeepsTheResponse(t *testing.T) {
	fake := newFrontendDeployment(t)
	fake.completeTask = false
	manager := voiceFrontendManager(t, fake, qwenaudio.Delegated)
	if err := manager.Start(context.Background(), voiceFrontendRequest(t)); err != nil {
		t.Fatal(err)
	}
	result, err := manager.Run(context.Background(), "")
	if err == nil || result.Status != core.StatusFailed || !strings.Contains(err.Error(), "no backend Task completed") {
		t.Fatalf("result %#v, err %v", result, err)
	}
	if result.Response == nil {
		t.Fatal("a failed run dropped the recorded response")
	}
	_ = manager.Stop(context.Background())
}

func TestVoiceFrontendFailsStartWhenTheBackendCannotStart(t *testing.T) {
	fake := newFrontendDeployment(t)
	fake.backendCode = "START_FAILED"
	manager := voiceFrontendManager(t, fake, qwenaudio.Delegated)
	err := manager.Start(context.Background(), voiceFrontendRequest(t))
	if err == nil || !strings.Contains(err.Error(), "START_FAILED") {
		t.Fatalf("Start error = %v", err)
	}
	if !fake.removed {
		t.Fatal("a failed start left the runtime")
	}
}

// frontend-direct runs no agent: the launcher relays the task's MCP servers
// to the frontend and starts no OpenClaw Gateway.
func TestVoiceFrontendDirectStartsNoOpenClawGateway(t *testing.T) {
	fake := newFrontendDeployment(t)
	manager := voiceFrontendManager(t, fake, qwenaudio.FrontendDirect)
	if err := manager.Start(context.Background(), voiceFrontendRequest(t)); err != nil {
		t.Fatal(err)
	}
	files := readArchive(t, fake.archive)
	launcher := string(files[strings.TrimPrefix(frontendLauncherPath, "/")].content)
	if strings.Contains(launcher, "openclaw gateway run") || !strings.Contains(launcher, "export AGENT_PROTOCOL='none'") || !strings.Contains(launcher, "node '"+frontendForwarderPath+"' '18100=sandbox:8400'") {
		t.Fatalf("frontend-direct launcher:\n%s", launcher)
	}
	if _, ok := files[strings.TrimPrefix(frontendMCPScriptPath, "/")]; !ok {
		t.Fatal("frontend MCP discovery script was not staged")
	}
	if err := manager.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestOtherOpenClawModesRefuseTaskAudioAndVoiceFrontendOptions(t *testing.T) {
	fake := newFakeDeployment()
	manager := newTestManager(t, fake, []byte("model-secret"))
	request := voiceFrontendRequest(t)
	if err := manager.Start(context.Background(), request); err == nil || !strings.Contains(err.Error(), "does not accept audio") {
		t.Fatalf("agent-mode Start error = %v", err)
	}
	if fake.createCalls != 0 {
		t.Fatal("a refused request created a runtime")
	}
	_, err := New(Options{
		Runtime:       harnesscommon.RuntimeOptions{Deployment: fake, Image: testOpenClawImage, OutputDir: t.TempDir()},
		VoiceFrontend: qwenaudio.Options{Condition: qwenaudio.Delegated},
	})
	if err == nil || !strings.Contains(err.Error(), "require voice-frontend mode") {
		t.Fatalf("New error = %v", err)
	}
}

func TestFrontendLauncherKeepsQuotedValuesLiteral(t *testing.T) {
	launch := &qwenaudio.Launch{
		Frontend: qwenaudio.Frontend{Provider: "openai", Model: "gpt-realtime-2.1"}, Backend: "openclaw",
		BackendEnv: []string{"OPENCLAW_WORKSPACE=/tmp/o'neil $(id)"}, PermissionMode: "full",
		DataDir: "/run/aries/qwaudio", Home: "/run/aries/frontend",
		FrontendKeyPath: "/run/aries/frontend.key", AccessTokenPath: "/run/aries/gateway.key",
	}
	script, err := frontendLauncherScript(launch)
	if err != nil {
		t.Fatal(err)
	}
	var exports []string
	for _, line := range strings.Split(string(script), "\n") {
		if strings.HasPrefix(line, "export ") {
			exports = append(exports, line)
		}
	}
	out, err := exec.Command("/bin/sh", "-c", strings.Join(exports, "\n")+"\nprintf %s \"$OPENCLAW_WORKSPACE\"").Output()
	if err != nil || string(out) != "/tmp/o'neil $(id)" {
		t.Fatalf("workspace = %q, %v", out, err)
	}
}
