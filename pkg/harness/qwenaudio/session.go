package qwenaudio

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	audioinput "github.com/hyscale-lab/aries/pkg/audio"
	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/harness"
	"github.com/hyscale-lab/aries/pkg/harness/internal/privatefiles"
	frontendgateway "github.com/hyscale-lab/aries/pkg/harness/qwenaudio/gateway"
	"github.com/hyscale-lab/aries/pkg/harness/qwenaudio/user"
)

// ModeVoiceFrontend is the harness mode that puts the Gateway in front of the
// harness's agent; each harness that supports it starts its agent as the
// Gateway's ACP backend.
const ModeVoiceFrontend = "voice-frontend"

// Conditions: where the task's tools are called.
const (
	// Delegated: the frontend hears the task and delegates to the agent.
	Delegated = "delegated"
	// FrontendDirect: the frontend calls the task's MCP tools; no agent runs.
	FrontendDirect = "frontend-direct"
	// BackendDirect: the text instruction goes to the agent as a Gateway Task,
	// bypassing the frontend; a control condition.
	BackendDirect = "backend-direct"
)

const (
	clientVersion     = "aries-1"
	defaultOutputRate = 24000
	maxEventLogLine   = 1 << 20
)

// Options configure a harness's voice-frontend mode.
type Options struct {
	Condition string
	Frontend  Frontend
	// APIKeyEnv names the variable holding the frontend provider's key.
	APIKeyEnv string
	// Instructions, when set, replace the frontend persona's instructions.
	Instructions  string
	TTS           harness.TTSOptions
	ListenAfter   time.Duration
	QuietDuration time.Duration
}

// Validate fills defaults and rejects what no harness can run; label names
// the harness in errors.
func (options *Options) Validate(label string) error {
	switch options.Condition {
	case "":
		options.Condition = Delegated
	case Delegated, FrontendDirect, BackendDirect:
	default:
		return fmt.Errorf("%s voice-frontend condition %q is unknown", label, options.Condition)
	}
	if options.Frontend.Provider != "openai" && options.Frontend.Provider != "dashscope" {
		return fmt.Errorf("%s voice-frontend provider must be openai or dashscope", label)
	}
	if options.APIKeyEnv == "" {
		return fmt.Errorf("%s voice-frontend API-key environment is required", label)
	}
	if strings.ContainsRune(options.Instructions, 0) {
		return fmt.Errorf("%s voice-frontend instructions contain a NUL byte", label)
	}
	if options.TTS.Provider == "" {
		options.TTS.Provider = "openai"
	}
	if options.TTS.Provider != "openai" {
		return fmt.Errorf("%s voice-frontend TTS provider must be openai", label)
	}
	if options.TTS.APIKeyEnv == "" {
		options.TTS.APIKeyEnv = "OPENAI_API_KEY"
	}
	return nil
}

// RejectAudio refuses a recording for backend-direct, which submits the text
// instruction and plays nothing.
func (options Options) RejectAudio(label string, request core.HarnessRequest) error {
	if request.Audio != nil && options.Condition == BackendDirect {
		return fmt.Errorf("%s voice-frontend condition %q does not accept audio task input", label, BackendDirect)
	}
	return nil
}

// NeedsSpeech reports whether the instruction is synthesized: a task without
// audio in a condition where the frontend listens.
func (options Options) NeedsSpeech(request core.HarnessRequest) bool {
	return request.Audio == nil && options.Condition != BackendDirect
}

// BackendReady reports whether the Gateway's backend is ready: health answers
// ready even when the backend failed, so its backend entry decides.
func BackendReady(health frontendgateway.HealthStatus, backend string) (bool, string) {
	if backend == "none" {
		return true, ""
	}
	var payload struct {
		Backend *struct {
			OK      bool   `json:"ok"`
			Code    string `json:"code"`
			Message string `json:"message"`
			Error   string `json:"error"`
		} `json:"backend"`
	}
	if json.Unmarshal(health.Raw, &payload) != nil || payload.Backend == nil {
		return false, "health has no backend entry"
	}
	if payload.Backend.OK && payload.Backend.Code == "READY" {
		return true, ""
	}
	return false, strings.TrimSpace(payload.Backend.Code + " " + payload.Backend.Message + " " + payload.Backend.Error)
}

// WaitReady polls the Gateway at address until it and its backend are ready,
// returning the frontend's default input sample rate. running reports
// whether the runtime is still up; a failed backend fails at once.
func WaitReady(ctx context.Context, label, address string, token []byte, backend string, running func(context.Context) (bool, error)) (int, error) {
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	var last error
	for {
		probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		health, err := frontendgateway.Health(probeCtx, "http://"+address, token)
		cancel()
		if err == nil && health.OK {
			ready, detail := BackendReady(health, backend)
			if ready {
				return health.RealtimeInputSampleRate, nil
			}
			if strings.Contains(detail, "FAILED") {
				return 0, fmt.Errorf("voice frontend backend failed to start: %s", detail)
			}
			err = errors.New("voice frontend backend is not ready: " + detail)
		}
		last = err
		if ctx.Err() != nil {
			return 0, fmt.Errorf("await %s voice-frontend readiness: %w (last probe: %v)", label, ctx.Err(), last)
		}
		up, inspectErr := running(ctx)
		if inspectErr != nil {
			return 0, fmt.Errorf("inspect %s voice-frontend readiness: %w", label, inspectErr)
		}
		if !up {
			return 0, fmt.Errorf("%s voice-frontend container exited before readiness", label)
		}
		select {
		case <-ctx.Done():
			return 0, fmt.Errorf("await %s voice-frontend readiness: %w (last probe: %v)", label, ctx.Err(), last)
		case <-ticker.C:
		}
	}
}

// Session is one harness run's session inputs.
type Session struct {
	Label       string
	Options     Options
	Address     string // the Gateway's host:port
	Token       []byte
	InstanceID  string
	Instruction string
	Audio       *core.AudioInput
	// Synthesize turns the text instruction into a WAV and returns its path,
	// for a task without audio; it records its own artifacts.
	Synthesize        func(context.Context, string) (string, error)
	ArtifactDir       string
	Artifacts         *harness.Artifacts
	Redact            func([]byte) []byte
	FallbackInputRate int
	CleanupTimeout    time.Duration
}

// Outcome is what a session left for the harness to report.
type Outcome struct {
	Result   user.Result
	Response *core.Response
	// FinalText is the completed Tasks' results, else the frontend's last
	// words, redacted.
	FinalText []byte
	// Errs are the session's failures, including the verdict, in order.
	Errs []error
}

// Status is the harness outcome status Outcome implies.
func (o Outcome) Status() string {
	if len(o.Errs) != 0 {
		return string(core.StatusFailed)
	}
	return string(core.StatusSucceeded)
}

// Run drives one session with the simulated user and writes its evidence:
// frontend-events.jsonl, response.wav (the spoken response, kept even when
// the run fails; absent when nothing was heard), and frontend-result.json.
func Run(ctx context.Context, session Session) Outcome {
	var outcome Outcome
	input, err := session.input(ctx)
	if err != nil {
		outcome.Errs = append(outcome.Errs, err)
		return outcome
	}
	client, _, err := frontendgateway.Dial(ctx, "ws://"+session.Address+"/api/realtime", session.Token, frontendgateway.Hello{
		ClientType: "aries", ClientVersion: clientVersion, InstanceID: session.InstanceID, Label: "ARIES simulated user",
	})
	if err != nil {
		outcome.Errs = append(outcome.Errs, fmt.Errorf("connect to the voice frontend: %w", err))
		return outcome
	}
	closeClient := func() {
		closeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), session.CleanupTimeout)
		_ = client.Close(closeCtx)
		cancel()
	}
	eventsPath := filepath.Join(session.ArtifactDir, "frontend-events.jsonl")
	events, err := newEventLog(eventsPath, session.Redact)
	if err != nil {
		closeClient()
		outcome.Errs = append(outcome.Errs, fmt.Errorf("open frontend event log: %w", err))
		return outcome
	}
	result, runErr := user.Run(ctx, client, input, user.Options{
		ListenAfter: session.Options.ListenAfter, QuietDuration: session.Options.QuietDuration,
		FallbackInputSampleRate: session.FallbackInputRate,
	}, events.write)
	closeClient()
	outcome.Result = result
	if runErr != nil {
		outcome.Errs = append(outcome.Errs, runErr)
	}
	if err := events.close(); err != nil {
		outcome.Errs = append(outcome.Errs, fmt.Errorf("write frontend event log: %w", err))
		eventsPath = "" // a partial log is not the session's events
	} else {
		session.Artifacts.Add(eventsPath)
	}
	// Response is nil when nothing was heard: a text session, or an audio
	// session whose frontend audio never played. A partial reply is kept.
	if result.InputKind == "audio" && !result.StreamStart.IsZero() && result.HeardSamples > 0 {
		rate := result.OutputSampleRate
		if rate == 0 {
			rate = defaultOutputRate
		}
		path := filepath.Join(session.ArtifactDir, "response.wav")
		wav, err := audioinput.EncodeWAVPCM16Mono(result.Recording, rate)
		if err == nil {
			err = privatefiles.WriteArtifact(path, wav)
		}
		if err != nil {
			outcome.Errs = append(outcome.Errs, fmt.Errorf("write recorded response: %w", err))
		} else {
			session.Artifacts.Add(path)
			outcome.Response = &core.Response{AudioPath: path, StreamStart: result.StreamStart, EventsPath: eventsPath}
		}
	}
	if err := session.writeResult(result); err != nil {
		outcome.Errs = append(outcome.Errs, err)
	}
	if verdict := Verdict(session.Options.Condition, result); verdict != nil && runErr == nil {
		outcome.Errs = append(outcome.Errs, verdict)
	}
	finalText := result.CompletedText()
	if finalText == "" && len(result.AgentTranscripts) != 0 {
		finalText = result.AgentTranscripts[len(result.AgentTranscripts)-1].Text
	}
	outcome.FinalText = session.Redact([]byte(finalText))
	return outcome
}

// Verdict is the harness outcome of a session that ran to its end: with a
// backend, the run succeeded only if a Task the frontend delegated (or the
// control submitted) completed; frontend-direct succeeds when the session
// ended normally, since only the benchmark can judge what was said.
func Verdict(condition string, result user.Result) error {
	if condition == FrontendDirect {
		return nil
	}
	if result.CompletedTasks() == 0 {
		return fmt.Errorf("no backend Task completed (%d delegations, end reason %s)", len(result.Delegations), result.EndReason)
	}
	return nil
}

// input is what the simulated user says: the task's recording, the
// synthesized instruction, or, for backend-direct, the text itself.
func (session Session) input(ctx context.Context) (user.Input, error) {
	if session.Options.Condition == BackendDirect {
		if strings.TrimSpace(session.Instruction) == "" {
			return user.Input{}, fmt.Errorf("%s voice-frontend backend-direct needs a text instruction", session.Label)
		}
		return user.Input{Text: session.Instruction}, nil
	}
	path := ""
	if session.Audio != nil {
		path = session.Audio.Path
	} else {
		if session.Synthesize == nil {
			return user.Input{}, fmt.Errorf("%s voice-frontend has no audio and no speech synthesis", session.Label)
		}
		synthesized, err := session.Synthesize(ctx, session.Instruction)
		if err != nil {
			return user.Input{}, err
		}
		path = synthesized
	}
	// Benchmark recordings may be multi-channel or 24/32-bit; they reach the
	// frontend as PCM16 mono, as upstream's ffmpeg step converts them.
	pcm, rate, err := audioinput.ReadWAVFileAsPCM16Mono(path)
	if err != nil {
		return user.Input{}, fmt.Errorf("read instruction audio: %w", err)
	}
	if len(pcm) == 0 {
		return user.Input{}, errors.New("instruction audio is empty")
	}
	return user.Input{PCM: pcm, SampleRate: rate}, nil
}

func (session Session) writeResult(result user.Result) error {
	payload := struct {
		Condition string `json:"condition"`
		user.Result
	}{Condition: session.Options.Condition, Result: result}
	content, err := json.Marshal(payload)
	if err == nil {
		content, err = redactJSON(content, session.Redact, true)
	}
	if err != nil {
		return fmt.Errorf("encode frontend result: %w", err)
	}
	path := filepath.Join(session.ArtifactDir, "frontend-result.json")
	if err := privatefiles.WriteArtifact(path, append(content, '\n')); err != nil {
		return fmt.Errorf("write frontend result: %w", err)
	}
	session.Artifacts.Add(path)
	return nil
}

// eventLog writes each Gateway event as one JSON line, replacing audio
// payloads by their size; the recording keeps the audio itself.
type eventLog struct {
	mu     sync.Mutex
	file   *os.File
	writer *bufio.Writer
	redact func([]byte) []byte
	err    error
}

func newEventLog(path string, redact func([]byte) []byte) (*eventLog, error) {
	if err := privatefiles.EnsureDirectory(filepath.Dir(path)); err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, err
	}
	return &eventLog{file: file, writer: bufio.NewWriter(file), redact: redact}, nil
}

func (l *eventLog) write(event frontendgateway.Event) {
	entry := map[string]any{"type": event.Type, "received_at": event.ReceivedAt.UTC().Format(time.RFC3339Nano)}
	if event.Type == frontendgateway.EventAudioDelta {
		if delta, err := event.AudioDelta(); err == nil {
			entry["response_id"], entry["sample_rate"], entry["pcm_bytes"] = delta.ResponseID, delta.SampleRate, len(delta.PCM)
		}
	} else if len(event.Raw) <= maxEventLogLine {
		entry["event"] = event.Raw
	} else {
		entry["truncated_bytes"] = len(event.Raw)
	}
	line, err := json.Marshal(entry)
	if err == nil {
		line, err = redactJSON(line, l.redact, false)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if err == nil {
		_, err = l.writer.Write(append(line, '\n'))
	}
	if err != nil && l.err == nil {
		l.err = err
	}
}

func (l *eventLog) close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return errors.Join(l.err, l.writer.Flush(), l.file.Close())
}

// redactJSON redacts the strings, object keys and numbers of a JSON document
// and encodes it again, so the result stays valid JSON: byte substitution
// would leave an unquoted marker where a secret appeared as a number. A
// number that contained a secret becomes the redacted string.
func redactJSON(document []byte, redact func([]byte) []byte, indent bool) ([]byte, error) {
	decoder := json.NewDecoder(bytes.NewReader(document))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, fmt.Errorf("redact JSON: %w", err)
	}
	var walk func(any) any
	walk = func(node any) any {
		switch typed := node.(type) {
		case string:
			return string(redact([]byte(typed)))
		case json.Number:
			if redacted := redact([]byte(typed)); !bytes.Equal(redacted, []byte(typed)) {
				return string(redacted)
			}
			return typed
		case []any:
			for index, item := range typed {
				typed[index] = walk(item)
			}
			return typed
		case map[string]any:
			// Keys that need no redaction keep their names; a redacted key
			// that would collide takes a numbered name, in key order, so no
			// value is lost.
			out := make(map[string]any, len(typed))
			var redacted []string
			for key, item := range typed {
				if name := string(redact([]byte(key))); name != key {
					redacted = append(redacted, key)
				} else {
					out[key] = walk(item)
				}
			}
			slices.Sort(redacted)
			for _, key := range redacted {
				base := string(redact([]byte(key)))
				name := base
				for n := 2; ; n++ {
					if _, taken := out[name]; !taken {
						break
					}
					name = fmt.Sprintf("%s#%d", base, n)
				}
				out[name] = walk(typed[key])
			}
			return out
		}
		return node
	}
	value = walk(value)
	if indent {
		return json.MarshalIndent(value, "", "  ")
	}
	return json.Marshal(value)
}
