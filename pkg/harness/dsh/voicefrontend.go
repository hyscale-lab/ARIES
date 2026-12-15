package dsh

import (
	"context"
	"errors"
	"fmt"
	"time"

	audioinput "github.com/hyscale-lab/aries/pkg/audio"
	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/harness"
	"github.com/hyscale-lab/aries/pkg/harness/internal/privatefiles"
	"github.com/hyscale-lab/aries/pkg/harness/qwenaudio"
)

// ModeVoiceFrontend puts qwen-audio-agent's realtime voice frontend in front
// of DSH. The Gateway starts DSH's own ACP profile (`dsh --profile acp`) as
// its backend; ARIES's rendered configuration is DSH's home-level patch layer,
// which applies to every profile, so the ACP agent keeps the native SSH
// providers, model and tools of the headless route. ARIES's simulated user
// speaks the task to the frontend and records what the frontend says.
const ModeVoiceFrontend = qwenaudio.ModeVoiceFrontend

const (
	frontendRoot          = privateRoot + "/frontend"
	frontendConfigDir     = frontendRoot + "/qwaudio"
	frontendKeyPath       = frontendRoot + "/frontend.key"
	gatewayKeyPath        = frontendRoot + "/gateway.key"
	frontendLauncherPath  = frontendRoot + "/launch"
	frontendAssistantPath = frontendRoot + "/ASSISTANT.md"
	frontendForwarderPath = frontendRoot + "/forward.js"
	frontendMCPScriptPath = frontendRoot + "/frontend-mcp.js"
	frontendMCPConfigPath = frontendConfigDir + "/frontend-mcp.json"
	// frontendReadyPath is staged last, after the patch layer and the
	// bridge's host key; the launcher starts the Gateway only then.
	frontendReadyPath = frontendRoot + "/ready"
	// homePatchPath is DSH's home-level patch layer ($DSH_HOME/cordis.patch.yml),
	// read by every profile; the ACP profile has no --patch the Gateway passes.
	homePatchPath = privateRoot + "/home/cordis.patch.yml"
	// dshPath is absolute: the Gateway starts its ACP child with its own PATH.
	dshPath = "/opt/dsh/node_modules/.bin/dsh"
)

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
		Backend:  "deepseek",
		// The Gateway starts DEEPSEEK_HARNESS_BIN --profile acp in
		// DEEPSEEK_HARNESS_WORKSPACE, which the launcher creates; DSH's SSH
		// providers map that workdir to the sandbox.
		BackendEnv:      []string{"DEEPSEEK_HARNESS_BIN=" + dshPath, "DEEPSEEK_HARNESS_WORKSPACE=" + request.Endpoint.Workdir},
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
			return nil, fmt.Errorf("DSH voice-frontend: %w", err)
		}
		if len(forwards) == 0 {
			return nil, errors.New("DSH voice-frontend condition frontend-direct needs the task's MCP servers")
		}
		launch.Backend = "none"
		launch.Forwards = forwards
		launch.ForwarderPath, launch.MCPScriptPath, launch.MCPConfigPath = frontendForwarderPath, frontendMCPScriptPath, frontendMCPConfigPath
	}
	return launch, nil
}

// frontendLauncher waits for Start to stage the patch layer and the bridge's
// host key, prepares the ACP profile and the workdir, exports the model key
// under its DSH_ name, and replaces itself with the Gateway.
func frontendLauncher(launch *qwenaudio.Launch, workdir string) ([]byte, error) {
	tail, err := launch.LauncherTail()
	if err != nil {
		return nil, err
	}
	script := `#!/bin/sh
set -eu
umask 077
until [ -f ` + frontendReadyPath + ` ]; do sleep 0.2; done
mkdir -p "$DSH_HOME/profiles/acp"
ln -sfn /opt/dsh/node_modules "$DSH_HOME/profiles/acp/node_modules"
mkdir -p -- ` + qwenaudio.ShellQuote(workdir) + `
` + frontendModelKeyEnv + `=$(cat ` + privateRoot + `/model.key)
export ` + frontendModelKeyEnv + `
`
	return append([]byte(script), tail...), nil
}

// frontendFiles adds the voice-frontend files to the runtime archive's file
// set: the launcher, the staged secrets, and the frontend-direct relays.
func (manager *Manager) frontendFiles(active *harness.Occurrence, launch *qwenaudio.Launch, workdir string, files map[string]harness.ArchiveFile) error {
	launcher, err := frontendLauncher(launch, workdir)
	if err != nil {
		return err
	}
	files[trimRoot(frontendLauncherPath)] = harness.ArchiveFile{Content: launcher, Mode: 0o500}
	files[trimRoot(frontendKeyPath)] = harness.ArchiveFile{Content: active.Credentials.Get("frontend"), Mode: 0o600}
	files[trimRoot(gatewayKeyPath)] = harness.ArchiveFile{Content: active.Credentials.Get("gateway"), Mode: 0o600}
	if launch.AssistantPath != "" {
		files[trimRoot(frontendAssistantPath)] = harness.ArchiveFile{Content: []byte(manager.voice.Instructions), Mode: 0o600}
	}
	if len(launch.Forwards) != 0 {
		files[trimRoot(frontendForwarderPath)] = harness.ArchiveFile{Content: []byte(qwenaudio.ForwarderScript), Mode: 0o500}
		files[trimRoot(frontendMCPScriptPath)] = harness.ArchiveFile{Content: []byte(qwenaudio.FrontendMCPScript), Mode: 0o500}
	}
	return nil
}

func trimRoot(path string) string { return path[1:] }

func (manager *Manager) runVoiceFrontend(ctx context.Context, active *harness.Occurrence, state frontend, instruction string, started time.Time) (core.HarnessResult, error) {
	options := manager.voice
	runCtx, cancel := context.WithTimeout(ctx, active.AgentTimeout)
	outcome := qwenaudio.Run(runCtx, qwenaudio.Session{
		Label: "DSH", Options: options, Address: state.address, Token: active.Credentials.Get("gateway"),
		InstanceID: "aries-" + active.AttemptID, Instruction: instruction, Audio: active.Audio,
		Synthesize: func(ctx context.Context, text string) (string, error) {
			path, paths, err := audioinput.SynthesizeVoiceInstruction(ctx, text, audioinput.VoiceInstructionOptions{
				ArtifactDir: active.ArtifactDir, ErrorLabel: "DSH voice-frontend",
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
	if logs, err := manager.runtime.Options.Deployment.Logs(logCtx, active.ID, maxEvidenceFileBytes); err != nil {
		errs = append(errs, fmt.Errorf("collect DSH voice-frontend Gateway log: %w", err))
	} else if err := active.Artifacts.Write("gateway.log", privatefiles.FilterLogs(logs, maxEvidenceFileBytes, active.Credentials.Secrets()...)); err != nil {
		errs = append(errs, fmt.Errorf("retain DSH voice-frontend Gateway log: %w", err))
	}
	cancelLogs()
	// DSH's ACP sessions persist like headless ones and are the backend's
	// evidence. DSH runs only for a Task: never in frontend-direct, and not
	// when the frontend answered without delegating.
	if state.launch.Backend != "none" && outcome.Result.CompletedTasks() > 0 {
		collectCtx, collectCancel := context.WithTimeout(context.WithoutCancel(ctx), manager.runtime.Options.CleanupTimeout)
		if err := manager.collectSessions(collectCtx, active); err != nil {
			errs = append(errs, err)
		}
		collectCancel()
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
