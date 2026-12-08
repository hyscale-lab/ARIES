package codex

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	audioinput "github.com/hyscale-lab/aries/pkg/audio"
	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/harness"
	"github.com/hyscale-lab/aries/pkg/harness/internal/privatefiles"
	"github.com/hyscale-lab/aries/pkg/harness/qwenaudio"
)

// ModeVoiceFrontend puts qwen-audio-agent's realtime voice frontend in front
// of Codex. The Gateway starts codex-acp as its ACP backend, which runs the
// staged, pinned CLI as `codex app-server` with ARIES's CODEX_HOME, so the
// same config.toml and environments.toml route Codex's tools through the
// bridge. ARIES's simulated user speaks the task to the frontend and records
// what the frontend says.
const ModeVoiceFrontend = qwenaudio.ModeVoiceFrontend

const (
	frontendRoot          = stagedRoot + "/frontend"
	frontendConfigDir     = frontendRoot + "/qwaudio"
	frontendKeyPath       = frontendRoot + "/frontend.key"
	gatewayKeyPath        = frontendRoot + "/gateway.key"
	frontendLauncherPath  = frontendRoot + "/launch"
	frontendAssistantPath = frontendRoot + "/ASSISTANT.md"
	frontendForwarderPath = frontendRoot + "/forward.js"
	frontendMCPScriptPath = frontendRoot + "/frontend-mcp.js"
	frontendMCPConfigPath = frontendConfigDir + "/frontend-mcp.json"
	// codexDotenvPath is Codex's own .env, which it loads at start. The
	// Gateway passes its ACP child only system, CODEX_* and a few provider
	// variables, so the model key reaches Codex through this staged 0600
	// file instead of the Gateway's environment. Codex ignores CODEX_*
	// names in it.
	codexDotenvPath = codexHome + "/.env"
	// codexACPPath is absolute: the Gateway starts its ACP child with its
	// own PATH.
	codexACPPath = nodeRoot + "/bin/codex-acp"
	// frontendUID owns the staged runtime; the Gateway, codex-acp and Codex
	// run as it, never as root.
	frontendUID = 65532
)

// runtimePath is the runtime's PATH; Node is first in voice-frontend mode.
const runtimePath = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

// frontend is the voice-frontend state of one occurrence.
type frontend struct {
	launch    *qwenaudio.Launch
	address   string
	inputRate int
}

// frontendLaunch renders the Gateway's launch for one request.
func (manager *Manager) frontendLaunch(request core.HarnessRequest) (*qwenaudio.Launch, error) {
	options := manager.voice
	launch := &qwenaudio.Launch{
		Frontend: options.Frontend,
		Backend:  "codex",
		// codex-acp runs CODEX_PATH as its App Server; the Gateway starts it
		// in CODEX_WORKSPACE, which ACP names as the session cwd that the
		// remote environment uses in the sandbox.
		BackendEnv: []string{"CODEX_ACP_BIN=" + codexACPPath, "CODEX_PATH=" + codexPath, "CODEX_WORKSPACE=" + request.Endpoint.Workdir},
		// "full" selects codex-acp's agent-full-access mode: approval never
		// and danger-full-access, the policy config.toml gives `codex exec`.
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
			return nil, fmt.Errorf("Codex voice-frontend: %w", err)
		}
		if len(forwards) == 0 {
			return nil, errors.New("Codex voice-frontend condition frontend-direct needs the task's MCP servers")
		}
		launch.Backend = "none"
		launch.Forwards = forwards
		launch.ForwarderPath, launch.MCPScriptPath, launch.MCPConfigPath = frontendForwarderPath, frontendMCPScriptPath, frontendMCPConfigPath
	}
	return launch, nil
}

// frontendCommand drops to frontendUID before starting the launcher.
func frontendCommand() []string {
	id := strconv.Itoa(frontendUID)
	return []string{"-c", "exec setpriv --reuid=" + id + " --regid=" + id + " --clear-groups " + frontendLauncherPath}
}

// frontendFiles adds the voice-frontend files to the runtime archive's file
// set: the launcher, the staged secrets, and the frontend-direct relays.
func (manager *Manager) frontendFiles(active *harness.Occurrence, launch *qwenaudio.Launch, files map[string]harness.ArchiveFile) error {
	tail, err := launch.LauncherTail()
	if err != nil {
		return err
	}
	launcher := append([]byte("#!/bin/sh\nset -eu\numask 077\n"), tail...)
	files[frontendLauncherPath] = harness.ArchiveFile{Content: launcher, Mode: 0o500}
	files[frontendKeyPath] = harness.ArchiveFile{Content: active.Credentials.Get("frontend"), Mode: 0o600}
	files[gatewayKeyPath] = harness.ArchiveFile{Content: active.Credentials.Get("gateway"), Mode: 0o600}
	if launch.AssistantPath != "" {
		files[frontendAssistantPath] = harness.ArchiveFile{Content: []byte(manager.voice.Instructions), Mode: 0o600}
	}
	if len(launch.Forwards) != 0 {
		files[frontendForwarderPath] = harness.ArchiveFile{Content: []byte(qwenaudio.ForwarderScript), Mode: 0o500}
		files[frontendMCPScriptPath] = harness.ArchiveFile{Content: []byte(qwenaudio.FrontendMCPScript), Mode: 0o500}
	}
	return nil
}

// codexDotenv is the .env line carrying the model key. Values were checked
// for quotes and line breaks at Start, so single quotes keep it literal.
func codexDotenv(name string, key []byte) []byte {
	return append(append([]byte(name+"='"), key...), "'\n"...)
}

func (manager *Manager) runVoiceFrontend(ctx context.Context, active *harness.Occurrence, state frontend, instruction string, started time.Time) (core.HarnessResult, error) {
	options := manager.voice
	runCtx, cancel := context.WithTimeout(ctx, active.AgentTimeout)
	outcome := qwenaudio.Run(runCtx, qwenaudio.Session{
		Label: "Codex", Options: options, Address: state.address, Token: active.Credentials.Get("gateway"),
		InstanceID: "aries-" + active.AttemptID, Instruction: instruction, Audio: active.Audio,
		Synthesize: func(ctx context.Context, text string) (string, error) {
			path, paths, err := audioinput.SynthesizeVoiceInstruction(ctx, text, audioinput.VoiceInstructionOptions{
				ArtifactDir: active.ArtifactDir, ErrorLabel: "Codex voice-frontend",
				Provider: options.TTS.Provider, BaseURL: options.TTS.BaseURL, APIKey: active.Credentials.Get("voice"),
				Model: options.TTS.Model, Voice: options.TTS.Voice, Instructions: options.TTS.Instructions,
				Speed: options.TTS.Speed, Timeout: options.TTS.Timeout,
				NewSpeech:     manager.newSpeech,
				WriteArtifact: privatefiles.WriteArtifact,
			})
			active.Artifacts.Add(paths...)
			return path, err
		},
		ArtifactDir: active.ArtifactDir, Artifacts: active.Artifacts, Redact: active.Credentials.Redact,
		FallbackInputRate: state.inputRate, CleanupTimeout: manager.runtime.Options.CleanupTimeout,
	})
	cancel()
	errs := outcome.Errs
	// The Gateway is the runtime's main process; its log has the Gateway's
	// own timeline (Task lifecycle, realtime responses, tool calls).
	logCtx, cancelLogs := context.WithTimeout(context.WithoutCancel(ctx), manager.runtime.Options.CleanupTimeout)
	if logs, err := manager.runtime.Options.Deployment.Logs(logCtx, active.ID, maxOutputBytes); err != nil {
		errs = append(errs, fmt.Errorf("collect Codex voice-frontend Gateway log: %w", err))
	} else if err := active.Artifacts.Write("gateway.log", privatefiles.FilterLogs(logs, maxOutputBytes, active.Credentials.Secrets()...)); err != nil {
		errs = append(errs, fmt.Errorf("retain Codex voice-frontend Gateway log: %w", err))
	}
	cancelLogs()
	// Codex's App Server writes the same native rollouts as `codex exec`
	// under CODEX_HOME; they are the backend's evidence. Codex runs only for
	// a Task: never in frontend-direct, and not when the frontend answered
	// without delegating.
	copyCtx, cancelCopy := context.WithTimeout(context.WithoutCancel(ctx), manager.runtime.Options.CleanupTimeout)
	rollouts, rolloutErr := manager.copyRollouts(copyCtx, active.ID)
	cancelCopy()
	if rolloutErr == nil && len(rollouts) == 0 && len(errs) == 0 && state.launch.Backend != "none" && outcome.Result.CompletedTasks() > 0 {
		rolloutErr = errors.New("Codex wrote no rollout")
	}
	if rolloutErr != nil {
		errs = append(errs, fmt.Errorf("retain Codex rollout: %w", rolloutErr))
	}
	for _, rollout := range rollouts {
		if err := active.Artifacts.Write(filepath.Join("sessions", rollout.name), active.Credentials.Redact(rollout.data)); err != nil {
			errs = append(errs, fmt.Errorf("retain Codex output: %w", err))
		}
	}
	if len(errs) != 0 {
		err := active.Credentials.RedactErr(errors.Join(errs...))
		failed := active.FailedResult(started, err)
		failed.FinalResponse = string(outcome.FinalText)
		failed.Response = outcome.Response
		return failed, err
	}
	return core.HarnessResult{
		Status: core.StatusSucceeded, FinalResponse: string(outcome.FinalText), Duration: time.Since(started),
		LogPaths: active.Artifacts.Paths(), Response: outcome.Response,
	}, nil
}

// checkFrontendCredentials refuses credentials the voice-frontend route
// cannot carry: the model key goes into Codex's .env in single quotes, and
// Codex ignores names there whose ASCII uppercase starts with CODEX_.
func checkFrontendCredentials(credentials *harness.Credentials, apiKeyEnv string, rendered ...[]byte) error {
	if strings.HasPrefix(strings.ToUpper(apiKeyEnv), "CODEX_") {
		return errors.New("Codex voice-frontend cannot pass a CODEX_* model key variable through Codex's .env")
	}
	if bytes.ContainsAny(credentials.Get("model"), "'\x00\r\n") {
		return errors.New("Codex voice-frontend model key must not contain quotes or line breaks")
	}
	for _, name := range []string{"frontend", "voice"} {
		value := credentials.Get(name)
		if len(value) == 0 {
			continue
		}
		for _, content := range rendered {
			if bytes.Contains(content, value) {
				return fmt.Errorf("rendered Codex configuration contains the voice-frontend %s key", name)
			}
		}
	}
	return nil
}
