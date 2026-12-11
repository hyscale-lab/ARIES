package hermes

import (
	"bytes"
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
	"time"

	"go.yaml.in/yaml/v3"

	audioinput "github.com/hyscale-lab/aries/pkg/audio"
	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/harness"
	"github.com/hyscale-lab/aries/pkg/harness/internal/privatefiles"
	"github.com/hyscale-lab/aries/pkg/harness/qwenaudio"
)

// ModeVoiceFrontend puts qwen-audio-agent's realtime voice frontend in front
// of Hermes, which the frontend starts over ACP (`hermes acp`) with the
// config ARIES renders, so tool calls still reach the sandbox through the
// bridge. ARIES's simulated user speaks the task to the frontend and records
// what the frontend says.
const ModeVoiceFrontend = qwenaudio.ModeVoiceFrontend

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
)

// frontendLaunch renders the Gateway's launch for one request.
func (manager *Manager) frontendLaunch(request core.HarnessRequest) (*qwenaudio.Launch, error) {
	options := manager.options.VoiceFrontend
	launch := &qwenaudio.Launch{
		Frontend:   options.Frontend,
		Backend:    "hermes",
		BackendEnv: []string{"HERMES_BIN=" + hermesBinary, "HERMES_WORKSPACE=" + request.Endpoint.Workdir},
		// The backend runs unattended in a disposable sandbox; ARIES already
		// gives Hermes full permissions there.
		PermissionMode:  "full",
		DataDir:         frontendConfigDir,
		Home:            frontendRoot,
		FrontendKeyPath: frontendKeyPath,
		AccessTokenPath: gatewayKeyPath,
	}
	if options.Instructions != "" {
		launch.AssistantPath = frontendAssistantPath
	}
	if options.Condition == qwenaudio.FrontendDirect {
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
		if !dotenvLiteral([]byte(value)) {
			return nil, fmt.Errorf("Hermes setting %s cannot be written to its .env", name)
		}
		out.WriteString(name + "='" + value + "'\n")
	}
	return []byte(out.String()), nil
}

// dotenvLiteral reports whether value survives Hermes's .env unchanged when
// written in single quotes. The pinned Hermes loads it with python-dotenv
// 1.2.2, which expands ${NAME} even inside single quotes and has no escape
// for it, so such a value, like a quote or line break, cannot be carried.
func dotenvLiteral(value []byte) bool {
	// Keep dotenvRule in step with these checks.
	// Inside single quotes python-dotenv also turns \\ into \, and a final
	// backslash escapes the closing quote.
	return !bytes.ContainsAny(value, "'\x00\r\n") && !bytes.Contains(value, []byte("${")) &&
		!bytes.Contains(value, []byte(`\\`)) && !bytes.HasSuffix(value, []byte(`\`))
}

// dotenvRule names what dotenvLiteral refuses, for error messages.
const dotenvRule = "must not contain quotes, NUL, line breaks, ${, a doubled backslash or a trailing backslash"

// dotenvLauncherLines installs Hermes's .env: the rendered settings, then each
// staged secret (name -> file). Values were checked with dotenvLiteral at
// Start, so single quotes keep them literal.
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

// frontendWorkdirReachable reports whether the Gateway, running as the
// unprivileged runtime user unless keepRoot, can start Hermes in workdir:
// that user cannot traverse /root.
func frontendWorkdirReachable(keepRoot bool, workdir string) bool {
	return keepRoot || (workdir != "/root" && !strings.HasPrefix(workdir, "/root/"))
}

// frontendCommand starts the launcher as the unprivileged hermes user, so the
// Gateway and the Hermes it starts never run as root; KeepRoot keeps root,
// as gatewayCommand does. The Gateway spawns Hermes in the task's workdir,
// which ACP then names as the session cwd the SSH terminal uses in the
// sandbox, so the path must also exist here; mkdir -p creates it without
// touching a directory the image already has.
func frontendCommand(keepRoot bool, workdir string) []string {
	if keepRoot {
		return []string{"-c", fmt.Sprintf("mkdir -p -- %s && exec %s", qwenaudio.ShellQuote(workdir), gatewayLauncherPath)}
	}
	return []string{"-c", fmt.Sprintf("chown -R %d:%d %s && mkdir -p -- %s && exec %s hermes %s", runtimeUID, runtimeGID, stagedRoot, qwenaudio.ShellQuote(workdir), setuidgid, gatewayLauncherPath)}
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

func (manager *Manager) runVoiceFrontend(ctx context.Context, active *session, instruction string, started time.Time) (core.HarnessResult, error) {
	options := manager.options.VoiceFrontend
	runCtx, cancel := context.WithTimeout(ctx, active.AgentTimeout)
	defer cancel()
	outcome := qwenaudio.Run(runCtx, qwenaudio.Session{
		Label: "Hermes", Options: options, Address: active.frontendAddress, Token: active.Credentials.Get("gateway"),
		InstanceID: "aries-" + active.AttemptID, Instruction: instruction, Audio: active.Audio,
		Synthesize: func(ctx context.Context, text string) (string, error) {
			path, paths, err := audioinput.SynthesizeVoiceInstruction(ctx, text, audioinput.VoiceInstructionOptions{
				ArtifactDir: active.ArtifactDir, ErrorLabel: "Hermes voice-frontend",
				Provider: options.TTS.Provider, BaseURL: options.TTS.BaseURL, APIKey: active.Credentials.Get("voice"),
				Model: options.TTS.Model, Voice: options.TTS.Voice, Instructions: options.TTS.Instructions,
				Speed: options.TTS.Speed, Timeout: options.TTS.Timeout,
				NewSpeech: func(clientOptions audioinput.SpeechClientOptions) (audioinput.SpeechSynthesizer, error) {
					return manager.newSpeech(clientOptions)
				},
				WriteArtifact: privatefiles.WriteArtifact,
			})
			active.Artifacts.Add(paths...)
			return path, err
		},
		ArtifactDir: active.ArtifactDir, Artifacts: active.Artifacts, Redact: active.Credentials.Redact,
		FallbackInputRate: active.frontendInputRate, CleanupTimeout: manager.runtime.Options.CleanupTimeout,
	})
	result := outcome.Result
	// A session that failed before input began has no stream start, and one
	// that failed before the user ran (speech synthesis, the connection) has
	// no end either: the attempt's start and Run's return bound it instead.
	sessionStart, sessionEnd := result.StreamStart, result.Ended
	if sessionStart.IsZero() {
		sessionStart = started
	}
	if sessionEnd.IsZero() {
		sessionEnd = time.Now()
	}
	runOutcome := runOutcome{Status: outcome.Status(), EndReason: result.EndReason,
		StartedAt: sessionStart.UTC().Format(time.RFC3339Nano), EndedAt: sessionEnd.UTC().Format(time.RFC3339Nano),
		DurationMS: sessionEnd.Sub(sessionStart).Milliseconds()}
	errs := outcome.Errs
	artifactCtx, artifactCancel := context.WithTimeout(context.WithoutCancel(ctx), manager.runtime.Options.CleanupTimeout)
	if err := manager.collectArtifacts(artifactCtx, active, outcome.FinalText, runOutcome); err != nil {
		errs = append(errs, err)
	}
	artifactCancel()
	// Link each Gateway Task to the ACP requests Hermes served for it, using
	// the OTel spans just retained.
	spans, _ := os.ReadFile(filepath.Join(active.ArtifactDir, "telemetry", "otel-spans.jsonl"))
	if path, err := qwenaudio.WriteTaskCorrelation(active.ArtifactDir, qwenaudio.CorrelateTasks(result.Tasks, acpTurns(spans)), active.Credentials.Redact); err != nil {
		errs = append(errs, err)
	} else {
		active.Artifacts.Add(path)
	}
	if len(errs) != 0 {
		err := active.Credentials.RedactErr(errors.Join(errs...))
		failed := active.FailedResult(started, err)
		failed.Response = outcome.Response
		return failed, err
	}
	return core.HarnessResult{
		Status: core.StatusSucceeded, FinalResponse: string(outcome.FinalText), Duration: time.Since(started),
		LogPaths: active.Artifacts.Paths(), Response: outcome.Response,
	}, nil
}

// acpTurns reads the ACP requests (acp.request spans) from Hermes's retained
// OTel spans. Each request's Hermes session ID comes from the spans that
// share its trace, which carry session.id.
func acpTurns(spans []byte) []qwenaudio.BackendTurn {
	type span struct {
		Name       string         `json:"name"`
		TraceID    string         `json:"trace_id"`
		SpanID     string         `json:"span_id"`
		Start      int64          `json:"start_time_unix_nano"`
		End        int64          `json:"end_time_unix_nano"`
		Attributes map[string]any `json:"attributes"`
	}
	var requests []span
	sessions := map[string]string{}
	for _, line := range bytes.Split(spans, []byte("\n")) {
		var value span
		if len(bytes.TrimSpace(line)) == 0 || json.Unmarshal(line, &value) != nil {
			continue
		}
		if id, ok := value.Attributes["session.id"].(string); ok && id != "" && value.TraceID != "" {
			sessions[value.TraceID] = id
		}
		if value.Name == "acp.request" {
			requests = append(requests, value)
		}
	}
	turns := make([]qwenaudio.BackendTurn, 0, len(requests))
	for _, request := range requests {
		method, _ := request.Attributes["method"].(string)
		turns = append(turns, qwenaudio.BackendTurn{
			Method: method, Start: time.Unix(0, request.Start).UTC(), End: time.Unix(0, request.End).UTC(),
			SessionID: sessions[request.TraceID], TraceID: request.TraceID, SpanID: request.SpanID,
		})
	}
	return turns
}
