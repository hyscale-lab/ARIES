package hermes

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.yaml.in/yaml/v3"

	audioinput "github.com/hyscale-lab/aries/pkg/audio"
	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/harness"
	"github.com/hyscale-lab/aries/pkg/harness/internal/privatefiles"
	"github.com/hyscale-lab/aries/pkg/harness/qwenaudio"
	frontendgateway "github.com/hyscale-lab/aries/pkg/harness/qwenaudio/gateway"
	"github.com/hyscale-lab/aries/pkg/harness/qwenaudio/user"
)

// ModeVoiceFrontend puts qwen-audio-agent's realtime voice frontend in front
// of Hermes, which the frontend starts over ACP (`hermes acp`) with the
// config ARIES renders, so tool calls still reach the sandbox through the
// bridge. ARIES's simulated user speaks the task to the frontend and records
// what the frontend says.
const ModeVoiceFrontend = "voice-frontend"

// Voice-frontend conditions; they mirror pkg/config.
const (
	FrontendDelegated     = "delegated"
	FrontendDirect        = "frontend-direct"
	FrontendBackendDirect = "backend-direct"
)

const (
	frontendKeyPath       = stateContainerPath + "/frontend.key"
	frontendRoot          = stagedRoot + "/frontend"
	frontendConfigDir     = frontendRoot + "/qwaudio"
	frontendAssistantPath = frontendRoot + "/ASSISTANT.md"
	frontendForwarderPath = frontendRoot + "/forward.js"
	frontendMCPScriptPath = frontendRoot + "/frontend-mcp.js"
	frontendMCPConfigPath = frontendConfigDir + "/frontend-mcp.json"
	// hermesBinary is absolute: the Gateway starts its ACP child with its
	// own PATH, which does not include the image's /opt/hermes/bin.
	hermesBinary = "/opt/hermes/bin/hermes"
	// hermesDotenvPath is Hermes's own .env, which it loads at start. The
	// Gateway passes its ACP child only system and HERMES_* variables, so
	// every other setting and secret Hermes needs reaches it through this
	// file: the launcher copies hermesDotenvBasePath (rendered, non-secret)
	// and appends the staged secrets.
	hermesDotenvPath     = stateContainerPath + "/.env"
	hermesDotenvBasePath = stateContainerPath + "/aries.env"
	setuidgid            = "/command/s6-setuidgid"

	frontendToolTimeoutSeconds = 60
	frontendClientVersion      = "aries-1"
	defaultFrontendOutputRate  = 24000
	maxEventLogLine            = 1 << 20
)

// VoiceFrontendOptions configure ModeVoiceFrontend.
type VoiceFrontendOptions struct {
	Condition string
	Frontend  qwenaudio.Frontend
	// APIKeyEnv names the variable holding the frontend provider's key.
	APIKeyEnv string
	// Instructions, when set, replace the frontend persona's instructions.
	Instructions  string
	TTS           harness.TTSOptions
	ListenAfter   time.Duration
	QuietDuration time.Duration
}

func validateVoiceFrontend(options *VoiceFrontendOptions) error {
	switch options.Condition {
	case "":
		options.Condition = FrontendDelegated
	case FrontendDelegated, FrontendDirect, FrontendBackendDirect:
	default:
		return fmt.Errorf("Hermes voice-frontend condition %q is unknown", options.Condition)
	}
	if options.Frontend.Provider != "openai" && options.Frontend.Provider != "dashscope" {
		return errors.New("Hermes voice-frontend provider must be openai or dashscope")
	}
	if options.APIKeyEnv == "" {
		return errors.New("Hermes voice-frontend API-key environment is required")
	}
	if strings.ContainsRune(options.Instructions, 0) {
		return errors.New("Hermes voice-frontend instructions contain a NUL byte")
	}
	if options.TTS.Provider == "" {
		options.TTS.Provider = "openai"
	}
	if options.TTS.Provider != "openai" {
		return errors.New("Hermes voice-frontend TTS provider must be openai")
	}
	if options.TTS.APIKeyEnv == "" {
		options.TTS.APIKeyEnv = "OPENAI_API_KEY"
	}
	return nil
}

// needsSpeech reports whether the instruction is synthesized: a task without
// audio in a condition where the frontend listens.
func (options VoiceFrontendOptions) needsSpeech(request core.HarnessRequest) bool {
	return request.Audio == nil && options.Condition != FrontendBackendDirect
}

// frontendLaunch renders the Gateway's launch for one request.
func (manager *Manager) frontendLaunch(request core.HarnessRequest) (*qwenaudio.Launch, error) {
	options := manager.options.VoiceFrontend
	launch := &qwenaudio.Launch{
		Frontend:        options.Frontend,
		Backend:         "hermes",
		HermesBin:       hermesBinary,
		Workspace:       request.Endpoint.Workdir,
		DataDir:         frontendConfigDir,
		Home:            frontendRoot,
		FrontendKeyPath: frontendKeyPath,
		AccessTokenPath: gatewayKeyPath,
	}
	if options.Instructions != "" {
		launch.AssistantPath = frontendAssistantPath
	}
	if options.Condition == FrontendDirect {
		forwards, err := qwenaudio.Forwards(request.Connectivity.MCPServers)
		if err != nil {
			return nil, fmt.Errorf("Hermes voice-frontend: %w", err)
		}
		if len(forwards) == 0 {
			return nil, errors.New("Hermes voice-frontend condition frontend-direct needs the task's MCP servers")
		}
		launch.Backend = "none"
		launch.Forwards = forwards
		launch.ForwarderPath, launch.MCPScriptPath, launch.MCPConfigPath = frontendForwarderPath, frontendMCPScriptPath, frontendMCPConfigPath
		launch.ToolTimeoutSecs = frontendToolTimeoutSeconds
	}
	return launch, nil
}

// frontendArchive adds the voice-frontend files to the runtime archive.
func (manager *Manager) frontendArchive(active *session, files map[string]harness.ArchiveFile, launcherHead []byte, secretVars map[string]string) ([]harness.ArchiveDirectory, error) {
	tail, err := active.frontend.LauncherTail()
	if err != nil {
		return nil, err
	}
	launcher := append(append([]byte(nil), launcherHead...), dotenvLauncherLines(secretVars)...)
	files[strings.TrimPrefix(gatewayLauncherPath, "/")] = harness.ArchiveFile{Content: append(launcher, tail...), Mode: 0o555}
	files[strings.TrimPrefix(hermesDotenvBasePath, "/")] = harness.ArchiveFile{Content: active.frontendDotenv, Mode: 0o600}
	files[strings.TrimPrefix(frontendKeyPath, "/")] = harness.ArchiveFile{Content: active.Credentials.Get("frontend"), Mode: 0o600}
	if active.frontend.AssistantPath != "" {
		files[strings.TrimPrefix(frontendAssistantPath, "/")] = harness.ArchiveFile{Content: []byte(manager.options.VoiceFrontend.Instructions), Mode: 0o600}
	}
	if len(active.frontend.Forwards) != 0 {
		files[strings.TrimPrefix(frontendForwarderPath, "/")] = harness.ArchiveFile{Content: []byte(qwenaudio.ForwarderScript), Mode: 0o500}
		files[strings.TrimPrefix(frontendMCPScriptPath, "/")] = harness.ArchiveFile{Content: []byte(qwenaudio.FrontendMCPScript), Mode: 0o500}
	}
	return []harness.ArchiveDirectory{
		{Name: strings.TrimPrefix(frontendRoot, "/"), Mode: 0o700, UID: runtimeUID, GID: runtimeGID},
		{Name: strings.TrimPrefix(frontendConfigDir, "/"), Mode: 0o700, UID: runtimeUID, GID: runtimeGID},
	}, nil
}

// hermesDotenv renders the Hermes settings the Gateway would otherwise strip:
// every variable of the Hermes runtime environment that is not HERMES_*
// (which the Gateway passes through) or the unused API_SERVER_*.
func hermesDotenv(environment []string) ([]byte, error) {
	var out strings.Builder
	for _, entry := range environment {
		name, value, ok := strings.Cut(entry, "=")
		if !ok || strings.HasPrefix(name, "HERMES_") || strings.HasPrefix(name, "API_SERVER_") {
			continue
		}
		if strings.ContainsAny(value, "'\x00\r\n") {
			return nil, fmt.Errorf("Hermes setting %s cannot be written to its .env", name)
		}
		out.WriteString(name + "='" + value + "'\n")
	}
	return []byte(out.String()), nil
}

// dotenvLauncherLines installs Hermes's .env: the rendered settings, then each
// staged secret (name -> file). Values were checked for quotes and line breaks
// at Start, so single quotes keep them literal.
func dotenvLauncherLines(secretVars map[string]string) []byte {
	script := `umask 077
cp ` + hermesDotenvBasePath + ` ` + hermesDotenvPath + `
`
	for _, name := range slices.Sorted(maps.Keys(secretVars)) {
		script += `printf "%s='%s'\n" ` + name + ` "$(cat ` + secretVars[name] + `)" >> ` + hermesDotenvPath + `
`
	}
	return []byte(script)
}

// frontendCommand starts the launcher as the unprivileged hermes user, so the
// Gateway and the Hermes it starts never run as root; KeepRoot keeps root,
// as gatewayCommand does. The Gateway spawns Hermes in the task's workdir,
// which ACP then names as the session cwd the SSH terminal uses in the
// sandbox, so the path must also exist here; mkdir -p creates it without
// touching a directory the image already has.
func frontendCommand(keepRoot bool, workdir string) []string {
	if keepRoot {
		return []string{"-c", fmt.Sprintf("mkdir -p %s && exec %s", workdir, gatewayLauncherPath)}
	}
	return []string{"-c", fmt.Sprintf("chown -R %d:%d %s && mkdir -p %s && exec %s hermes %s", runtimeUID, runtimeGID, stagedRoot, workdir, setuidgid, gatewayLauncherPath)}
}

// renderACPTerminal is renderTerminal plus the SSH target, which the ACP
// route must read from config because the Gateway strips TERMINAL_*.
func renderACPTerminal(endpoint core.ToolEndpoint, timeout int) ([]byte, error) {
	if _, err := renderTerminal("ssh", endpoint.Workdir, timeout); err != nil {
		return nil, err
	}
	host, port, err := net.SplitHostPort(endpoint.Address)
	if err != nil {
		return nil, fmt.Errorf("parse Hermes endpoint address: %w", err)
	}
	number, err := strconv.Atoi(port)
	if err != nil {
		return nil, errors.New("Hermes endpoint port is invalid")
	}
	rendered, err := yaml.Marshal(map[string]any{
		"terminal": map[string]any{"backend": "ssh", "cwd": endpoint.Workdir, "timeout": timeout, "ssh_host": host, "ssh_port": number, "ssh_user": endpoint.Username},
	})
	return append([]byte("\n"), rendered...), err
}

// frontendBackendReady reports whether the Gateway's backend is ready: health
// answers ready even when the backend failed, so its backend entry decides.
func frontendBackendReady(health frontendgateway.HealthStatus, backend string) (bool, string) {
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

// waitFrontendReady polls the Gateway's health until it answers.
func (manager *Manager) waitFrontendReady(ctx context.Context, active *session) error {
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	var last error
	for {
		probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		health, err := frontendgateway.Health(probeCtx, "http://"+active.frontendAddress, active.Credentials.Get("gateway"))
		cancel()
		if err == nil && health.OK {
			ready, detail := frontendBackendReady(health, active.frontend.Backend)
			if ready {
				active.frontendInputRate = health.RealtimeInputSampleRate
				return nil
			}
			if strings.Contains(detail, "FAILED") {
				return fmt.Errorf("voice frontend backend failed to start: %s", detail)
			}
			err = errors.New("voice frontend backend is not ready: " + detail)
		}
		last = err
		if ctx.Err() != nil {
			return fmt.Errorf("await Hermes voice-frontend readiness: %w (last probe: %v)", ctx.Err(), last)
		}
		running, inspectErr := manager.runtime.Options.Deployment.Running(ctx, active.ID)
		if inspectErr != nil {
			return fmt.Errorf("inspect Hermes voice-frontend readiness: %w", inspectErr)
		}
		if !running {
			return errors.New("Hermes voice-frontend container exited before readiness")
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("await Hermes voice-frontend readiness: %w (last probe: %v)", ctx.Err(), last)
		case <-ticker.C:
		}
	}
}

// frontendInput is what the simulated user says: the task's recording, the
// synthesized instruction, or, for backend-direct, the text itself.
func (manager *Manager) frontendInput(ctx context.Context, active *session, instruction string) (user.Input, error) {
	options := manager.options.VoiceFrontend
	if options.Condition == FrontendBackendDirect {
		if strings.TrimSpace(instruction) == "" {
			return user.Input{}, errors.New("Hermes voice-frontend backend-direct needs a text instruction")
		}
		return user.Input{Text: instruction}, nil
	}
	path := ""
	if active.Audio != nil {
		path = active.Audio.Path
	} else {
		synthesized, paths, err := audioinput.SynthesizeVoiceInstruction(ctx, instruction, audioinput.VoiceInstructionOptions{
			ArtifactDir:  active.ArtifactDir,
			ErrorLabel:   "Hermes voice-frontend",
			Provider:     options.TTS.Provider,
			BaseURL:      options.TTS.BaseURL,
			APIKey:       active.Credentials.Get("voice"),
			Model:        options.TTS.Model,
			Voice:        options.TTS.Voice,
			Instructions: options.TTS.Instructions,
			Speed:        options.TTS.Speed,
			Timeout:      options.TTS.Timeout,
			NewSpeech: func(clientOptions audioinput.SpeechClientOptions) (audioinput.SpeechSynthesizer, error) {
				return manager.newSpeech(clientOptions)
			},
			WriteArtifact: privatefiles.WriteArtifact,
		})
		active.Artifacts.Add(paths...)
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
	l.mu.Lock()
	defer l.mu.Unlock()
	if err == nil {
		_, err = l.writer.Write(append(l.redact(line), '\n'))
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

func (manager *Manager) runVoiceFrontend(ctx context.Context, active *session, instruction string, started time.Time) (core.HarnessResult, error) {
	options := manager.options.VoiceFrontend
	runCtx, cancel := context.WithTimeout(ctx, active.AgentTimeout)
	defer cancel()
	fail := func(err error, response *core.Response) (core.HarnessResult, error) {
		err = active.Credentials.RedactErr(err)
		result := active.FailedResult(started, err)
		result.Response = response
		return result, err
	}
	input, err := manager.frontendInput(runCtx, active, instruction)
	if err != nil {
		return fail(err, nil)
	}
	client, _, err := frontendgateway.Dial(runCtx, "ws://"+active.frontendAddress+"/api/realtime", active.Credentials.Get("gateway"), frontendgateway.Hello{
		ClientType: "aries", ClientVersion: frontendClientVersion, InstanceID: "aries-" + active.AttemptID, Label: "ARIES simulated user",
	})
	if err != nil {
		return fail(fmt.Errorf("connect to the voice frontend: %w", err), nil)
	}
	eventsPath := filepath.Join(active.ArtifactDir, "frontend-events.jsonl")
	events, err := newEventLog(eventsPath, active.Credentials.Redact)
	if err != nil {
		closeCtx, closeCancel := context.WithTimeout(context.WithoutCancel(ctx), manager.runtime.Options.CleanupTimeout)
		_ = client.Close(closeCtx)
		closeCancel()
		return fail(fmt.Errorf("open frontend event log: %w", err), nil)
	}
	result, runErr := user.Run(runCtx, client, input, user.Options{
		ListenAfter: options.ListenAfter, QuietDuration: options.QuietDuration, FallbackInputSampleRate: active.frontendInputRate,
	}, events.write)
	closeCtx, closeCancel := context.WithTimeout(context.WithoutCancel(ctx), manager.runtime.Options.CleanupTimeout)
	closeErr := client.Close(closeCtx)
	closeCancel()
	var errs []error
	if runErr != nil {
		errs = append(errs, runErr)
	}
	if err := events.close(); err != nil {
		errs = append(errs, fmt.Errorf("write frontend event log: %w", err))
	} else {
		active.Artifacts.Add(eventsPath)
	}
	if closeErr != nil {
		manager.runtime.Options.Logger.WithContext(ctx).WithError(closeErr).Debug("voice frontend session close")
	}

	var response *core.Response
	if result.InputKind == "audio" && !result.StreamStart.IsZero() {
		rate := result.OutputSampleRate
		if rate == 0 {
			rate = defaultFrontendOutputRate
		}
		path := filepath.Join(active.ArtifactDir, "response.wav")
		wav, err := audioinput.EncodeWAVPCM16Mono(result.Recording, rate)
		if err == nil {
			err = privatefiles.WriteArtifact(path, wav)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("write recorded response: %w", err))
		} else {
			active.Artifacts.Add(path)
			response = &core.Response{AudioPath: path, StreamStart: result.StreamStart, EventsPath: eventsPath}
		}
	}
	if err := manager.writeFrontendResult(active, options.Condition, result); err != nil {
		errs = append(errs, err)
	}

	outcome := runOutcome{Status: string(core.StatusSucceeded), EndReason: result.EndReason,
		StartedAt: result.StreamStart.UTC().Format(time.RFC3339Nano), EndedAt: result.Ended.UTC().Format(time.RFC3339Nano),
		DurationMS: result.Ended.Sub(result.StreamStart).Milliseconds()}
	if verdict := frontendVerdict(options.Condition, result); verdict != nil && runErr == nil {
		errs = append(errs, verdict)
	}
	if len(errs) != 0 {
		outcome.Status = string(core.StatusFailed)
	}
	finalText := result.CompletedText()
	if finalText == "" && len(result.AgentTranscripts) != 0 {
		finalText = result.AgentTranscripts[len(result.AgentTranscripts)-1].Text
	}
	output := active.Credentials.Redact([]byte(finalText))
	artifactCtx, artifactCancel := context.WithTimeout(context.WithoutCancel(ctx), manager.runtime.Options.CleanupTimeout)
	if err := manager.collectArtifacts(artifactCtx, active, output, outcome); err != nil {
		errs = append(errs, err)
	}
	artifactCancel()
	if len(errs) != 0 {
		return fail(errors.Join(errs...), response)
	}
	return core.HarnessResult{
		Status: core.StatusSucceeded, FinalResponse: string(output), Duration: time.Since(started),
		LogPaths: active.Artifacts.Paths(), Response: response,
	}, nil
}

// frontendVerdict is the harness outcome of a session that ran to its end:
// with a backend, the run succeeded only if a Task the frontend delegated (or
// the control submitted) completed; frontend-direct succeeds when the session
// ended normally, since only the benchmark can judge what was said.
func frontendVerdict(condition string, result user.Result) error {
	if condition == FrontendDirect {
		return nil
	}
	if result.CompletedTasks() == 0 {
		return fmt.Errorf("no backend Task completed (%d delegations, end reason %s)", len(result.Delegations), result.EndReason)
	}
	return nil
}

func (manager *Manager) writeFrontendResult(active *session, condition string, result user.Result) error {
	payload := struct {
		Condition string `json:"condition"`
		user.Result
	}{Condition: condition, Result: result}
	content, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return fmt.Errorf("encode frontend result: %w", err)
	}
	path := filepath.Join(active.ArtifactDir, "frontend-result.json")
	if err := privatefiles.WriteArtifact(path, append(active.Credentials.Redact(content), '\n')); err != nil {
		return fmt.Errorf("write frontend result: %w", err)
	}
	active.Artifacts.Add(path)
	return nil
}
