package hermes

import (
	"archive/tar"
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

// frontendDeployment serves a fake qwen-audio Gateway at the runtime address.
type frontendDeployment struct {
	*fakeDeployment
	server       *httptest.Server
	token        string
	backendCode  string
	completeTask bool

	mu       sync.Mutex
	received []string
	appended int
}

func newFrontendDeployment(t *testing.T) *frontendDeployment {
	f := &frontendDeployment{fakeDeployment: newFakeDeployment(t), backendCode: "READY", completeTask: true}
	t.Cleanup(func() {
		if f.server != nil {
			f.server.Close()
		}
	})
	return f
}

func archiveFile(archive []byte, name string) ([]byte, bool) {
	reader := tar.NewReader(bytes.NewReader(archive))
	for {
		header, err := reader.Next()
		if err != nil {
			return nil, false
		}
		if header.Name == strings.TrimPrefix(name, "/") {
			content, _ := io.ReadAll(reader)
			return content, true
		}
	}
}

func (f *frontendDeployment) Address(_ context.Context, _ string, port int) (string, error) {
	if port != qwenaudio.GatewayPort {
		return "", io.ErrUnexpectedEOF
	}
	if f.server == nil {
		token, _ := archiveFile(f.archive, gatewayKeyPath)
		f.token = string(token)
		f.server = httptest.NewServer(http.HandlerFunc(f.serve))
	}
	return strings.TrimPrefix(f.server.URL, "http://"), nil
}

func (f *frontendDeployment) serve(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != "Bearer "+f.token {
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
			Deployment: fake, Image: testHermesImage, OutputDir: t.TempDir(),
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

func TestVoiceFrontendPlaysTaskAudioAndReturnsTheRecordedResponse(t *testing.T) {
	fake := newFrontendDeployment(t)
	manager := voiceFrontendManager(t, fake, qwenaudio.Delegated)
	request := testRequest(t)
	request.Audio = taskAudio(t)
	if err := manager.Start(context.Background(), request); err != nil {
		t.Fatal(err)
	}

	// The runtime starts the Gateway as the hermes user on its own port, and
	// Hermes gets its settings and secrets through its .env, not the
	// Gateway's stripped environment.
	if fake.created.ServicePort != qwenaudio.GatewayPort || !strings.Contains(strings.Join(fake.created.Args, " "), setuidgid+" hermes") {
		t.Fatalf("runtime request = port %d args %v", fake.created.ServicePort, fake.created.Args)
	}
	for _, want := range []string{"AGENT_PROTOCOL=hermes", "HERMES_WORKSPACE=" + request.Endpoint.Workdir, "QWEN_AUDIO_AGENT_COMPUTER_USE=false"} {
		if !slices.Contains(fake.created.Env, want) {
			t.Errorf("runtime env lacks %q", want)
		}
	}
	dotenv, ok := archiveFile(fake.archive, hermesDotenvBasePath)
	if !ok || !strings.Contains(string(dotenv), "TERMINAL_ENV='ssh'") || !strings.Contains(string(dotenv), "TERMINAL_SSH_HOST=") || strings.Contains(string(dotenv), "HERMES_HOME") {
		t.Fatalf("Hermes .env base:\n%s", dotenv)
	}
	launcher, _ := archiveFile(fake.archive, gatewayLauncherPath)
	for _, want := range []string{"cp " + hermesDotenvBasePath + " " + hermesDotenvPath, `printf "%s='%s'\n" DEEPSEEK_API_KEY`, "exec qwenaudio gateway --lan"} {
		if !strings.Contains(string(launcher), want) {
			t.Errorf("launcher lacks %q:\n%s", want, launcher)
		}
	}
	config, _ := archiveFile(fake.archive, configContainerPath)
	if !strings.Contains(string(config), "ssh_host:") || !strings.Contains(string(config), "ssh_user: aries") {
		t.Fatalf("config.yaml lacks the SSH target:\n%s", config)
	}
	if key, _ := archiveFile(fake.archive, frontendKeyPath); string(key) != "frontend-secret" {
		t.Fatalf("staged frontend key = %q", key)
	}
	for _, secret := range []string{"frontend-secret", "model-secret"} {
		if strings.Contains(strings.Join(fake.created.Env, "\n"), secret) || bytes.Contains(config, []byte(secret)) || bytes.Contains(launcher, []byte(secret)) {
			t.Fatalf("secret %q rendered outside its staged file", secret)
		}
	}
	if persona, _ := archiveFile(fake.archive, frontendAssistantPath); string(persona) != "Always use the tools." {
		t.Fatalf("persona = %q", persona)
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
	content, err := os.ReadFile(filepath.Join(filepath.Dir(result.Response.AudioPath), "frontend-result.json"))
	if err != nil || !strings.Contains(string(content), `"track order CAT"`) || !strings.Contains(string(content), `"condition": "delegated"`) {
		t.Fatalf("frontend result: %s, %v", content, err)
	}
	if tasks, err := os.ReadFile(filepath.Join(filepath.Dir(result.Response.AudioPath), qwenaudio.TaskCorrelationFile)); err != nil || !strings.Contains(string(tasks), `"task_id"`) {
		t.Fatalf("Task correlation: %s, %v", tasks, err)
	}
	if err := manager.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestVoiceFrontendReportsAnUncompletedTaskAsAFailureButKeepsTheResponse(t *testing.T) {
	fake := newFrontendDeployment(t)
	fake.completeTask = false
	manager := voiceFrontendManager(t, fake, qwenaudio.Delegated)
	request := testRequest(t)
	request.Audio = taskAudio(t)
	if err := manager.Start(context.Background(), request); err != nil {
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

func TestVoiceFrontendRecordsTheAttemptTimesWhenTheSessionNeverStarted(t *testing.T) {
	fake := newFrontendDeployment(t)
	manager := voiceFrontendManager(t, fake, qwenaudio.Delegated)
	request := testRequest(t)
	request.Audio = &core.AudioInput{Path: filepath.Join(t.TempDir(), "missing.wav")}
	if err := manager.Start(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	if _, err := manager.Run(context.Background(), ""); err == nil {
		t.Fatal("a session without its recording succeeded")
	}
	_ = manager.Stop(context.Background())
	content, err := os.ReadFile(filepath.Join(manager.runtime.Options.OutputDir, request.TaskID, "harness", "session-outcome.json"))
	if err != nil {
		t.Fatal(err)
	}
	var outcome struct {
		StartedAt  time.Time `json:"started_at"`
		EndedAt    time.Time `json:"ended_at"`
		DurationMS int64     `json:"duration_ms"`
	}
	if err := json.Unmarshal(content, &outcome); err != nil {
		t.Fatal(err)
	}
	if outcome.StartedAt.Year() < 2000 || outcome.EndedAt.Year() < 2000 || outcome.DurationMS < 0 {
		t.Fatalf("outcome times %s", content)
	}
}

func TestVoiceFrontendFailsStartWhenTheBackendCannotStart(t *testing.T) {
	fake := newFrontendDeployment(t)
	fake.backendCode = "START_FAILED"
	manager := voiceFrontendManager(t, fake, qwenaudio.Delegated)
	request := testRequest(t)
	request.Audio = taskAudio(t)
	err := manager.Start(context.Background(), request)
	if err == nil || !strings.Contains(err.Error(), "START_FAILED") {
		t.Fatalf("Start error = %v", err)
	}
}

func TestOtherHermesModesRefuseTaskAudio(t *testing.T) {
	fake := newFakeDeployment(t)
	manager, err := New(Options{Runtime: harnesscommon.RuntimeOptions{Deployment: fake, Image: testHermesImage, OutputDir: t.TempDir()}})
	if err != nil {
		t.Fatal(err)
	}
	request := testRequest(t)
	request.Audio = &core.AudioInput{Path: "input.wav"}
	if err := manager.Start(context.Background(), request); err == nil || !strings.Contains(err.Error(), "does not accept audio") {
		t.Fatalf("agent-mode Start error = %v", err)
	}
	if fake.createCalls != 0 {
		t.Fatal("a refused request created a runtime")
	}
}

func TestHermesDotenvKeepsOnlyStrippedSettings(t *testing.T) {
	dotenv, err := hermesDotenv([]string{"HERMES_HOME=/run/aries/hermes", "API_SERVER_PORT=8642", "TERMINAL_ENV=ssh", "ARIES_TASK_ID=t1"})
	if err != nil || string(dotenv) != "TERMINAL_ENV='ssh'\nARIES_TASK_ID='t1'\n" {
		t.Fatalf("dotenv = %q, %v", dotenv, err)
	}
	if _, err := hermesDotenv([]string{"X=it's"}); err == nil {
		t.Fatal("a quote in a .env value was accepted")
	}
	// python-dotenv expands ${NAME} even in single quotes, with no escape.
	if _, err := hermesDotenv([]string{"X=abc${ARIES_UNSET}xyz"}); err == nil {
		t.Fatal("a ${...} reference in a .env value was accepted")
	}
}

func TestDotenvLiteralRefusesValuesHermesWouldChange(t *testing.T) {
	for value, want := range map[string]bool{
		"sk-abc123":        true,
		"a$b":              true,
		"price $5 {x}":     true,
		`back\slash`:       true,
		"abc${UNSET}xyz":   false,
		"a${b":             false,
		"it's":             false,
		"line\nbreak":      false,
		"carriage\rreturn": false,
		"nul\x00byte":      false,
		`double\\slash`:    false,
		`trailing\`:        false,
	} {
		if got := dotenvLiteral([]byte(value)); got != want {
			t.Errorf("dotenvLiteral(%q) = %v, want %v", value, got, want)
		}
	}
}

func TestFrontendWorkdirReachableRefusesRootForTheRuntimeUser(t *testing.T) {
	for _, workdir := range []string{"/root", "/root/app"} {
		if frontendWorkdirReachable(false, workdir) || !frontendWorkdirReachable(true, workdir) {
			t.Errorf("workdir %s: reachable as runtime user %v, as root %v", workdir, frontendWorkdirReachable(false, workdir), frontendWorkdirReachable(true, workdir))
		}
	}
	for _, workdir := range []string{"/workspace", "/app", "/rootless", "/"} {
		if !frontendWorkdirReachable(false, workdir) {
			t.Errorf("workdir %s refused", workdir)
		}
	}
}

func TestACPTurnsReadsRequestSpansWithTheirSession(t *testing.T) {
	spans := []byte(`{"name":"MCP send initialize","trace_id":"t0","span_id":"s0","start_time_unix_nano":1000000000,"end_time_unix_nano":1100000000,"attributes":{}}
{"name":"acp.request","trace_id":"t1","span_id":"s1","start_time_unix_nano":2000000000,"end_time_unix_nano":7000000000,"attributes":{"method":"session/new"}}
{"name":"acp.request","trace_id":"t2","span_id":"s2","start_time_unix_nano":8000000000,"end_time_unix_nano":9000000000,"attributes":{"method":"session/prompt"}}
{"name":"agent","trace_id":"t2","span_id":"s3","start_time_unix_nano":8100000000,"end_time_unix_nano":8900000000,"attributes":{"session.id":"hermes-session"}}
not json
`)
	turns := acpTurns(spans)
	if len(turns) != 2 || turns[0].Method != "session/new" || turns[1].Method != "session/prompt" {
		t.Fatalf("turns = %#v", turns)
	}
	prompt := turns[1]
	if prompt.SessionID != "hermes-session" || prompt.TraceID != "t2" || prompt.SpanID != "s2" || !prompt.Start.Equal(time.Unix(8, 0)) || !prompt.End.Equal(time.Unix(9, 0)) {
		t.Fatalf("prompt turn = %#v", prompt)
	}
	if turns[0].SessionID != "" {
		t.Fatalf("session/new took a session from another trace: %#v", turns[0])
	}
}

func TestFrontendCommandQuotesTheWorkdir(t *testing.T) {
	workdir := filepath.Join(t.TempDir(), "o'neil $(touch pwned)")
	command := frontendCommand(true, workdir)
	cmd := exec.Command("/bin/sh", command...)
	cmd.Dir = t.TempDir()
	_ = cmd.Run() // the launcher itself is absent here
	if info, err := os.Stat(workdir); err != nil || !info.IsDir() {
		t.Fatalf("workdir %q was not created: %v", workdir, err)
	}
	if _, err := os.Stat(filepath.Join(cmd.Dir, "pwned")); err == nil {
		t.Fatal("the workdir was run as shell code")
	}
}
