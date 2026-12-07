package openclaw

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	audioinput "github.com/hyscale-lab/aries/pkg/audio"
	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/harness"
	"github.com/hyscale-lab/aries/pkg/harness/internal/privatefiles"
	"github.com/hyscale-lab/aries/pkg/harness/qwenaudio"
)

// ModeVoiceFrontend puts qwen-audio-agent's realtime voice frontend in front
// of OpenClaw. ARIES starts its own OpenClaw Gateway with the config the text
// route renders; the frontend's OpenClaw backend reaches it as an external
// Gateway through OpenClaw's official ACP bridge (`openclaw acp`), so the
// agent runs inside that Gateway with the text route's tools, MCP servers
// and sandbox routing. ARIES's simulated user speaks the task to the
// frontend and records what the frontend says.
const ModeVoiceFrontend = qwenaudio.ModeVoiceFrontend

const (
	frontendLauncherPath  = "/run/aries/frontend-launcher"
	frontendKeyPath       = "/run/aries/frontend.key"
	frontendRoot          = "/run/aries/frontend"
	frontendConfigDir     = frontendRoot + "/qwaudio"
	frontendAssistantPath = frontendRoot + "/ASSISTANT.md"
	frontendForwarderPath = frontendRoot + "/forward.js"
	frontendMCPScriptPath = frontendRoot + "/frontend-mcp.js"
	frontendMCPConfigPath = frontendConfigDir + "/frontend-mcp.json"
	// frontendWorkspace is the ACP bridge's working directory. The bridge
	// would name it to the agent; acpBridgePath turns that off, so it only
	// has to exist in the runtime, outside any task path.
	frontendWorkspace = frontendRoot + "/workspace"
	// acpStateDir holds the bridge's Gateway token file; the frontend also
	// makes it the bridge's OPENCLAW_STATE_DIR, keeping the bridge's device
	// identity apart from the Gateway's state.
	acpStateDir      = frontendRoot + "/acp"
	acpTokenFilePath = acpStateDir + "/gateway.key"
	// acpBridgePath runs OpenClaw's ACP bridge with absolute paths, since the
	// frontend spawns it with its own PATH, and with --no-prefix-cwd, so the
	// text OpenClaw receives is the frontend's, as on the text route,
	// without a "[Working directory: ...]" line naming a runtime path.
	acpBridgePath = frontendRoot + "/openclaw-acp"

	frontendToolTimeoutSeconds = 60
)

// frontendLaunch renders the Gateway's launch for one request.
func (manager *Manager) frontendLaunch(request core.HarnessRequest) (*qwenaudio.Launch, error) {
	options := manager.options.VoiceFrontend
	launch := &qwenaudio.Launch{
		Frontend: options.Frontend,
		Backend:  "openclaw",
		BackendEnv: []string{
			"OPENCLAW_BASE_URL=http://127.0.0.1:" + upstreamGatewayPort,
			"QWEN_AUDIO_AGENT_BACKEND_OWNERSHIP=external",
			"OPENCLAW_ACP_BIN=" + acpBridgePath,
			"OPENCLAW_GATEWAY_TOKEN_FILE=" + acpTokenFilePath,
			"QWEN_AUDIO_AGENT_OPENCLAW_WORKSPACE=" + frontendWorkspace,
		},
		// The frontend refuses full permissions for OpenClaw; OpenClaw's own
		// policy applies, as on the text route, and the simulated user grants
		// a request that still reaches it for the Task.
		PermissionMode:  "native",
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
			return nil, fmt.Errorf("OpenClaw voice-frontend: %w", err)
		}
		if len(forwards) == 0 {
			return nil, errors.New("OpenClaw voice-frontend condition frontend-direct needs the task's MCP servers")
		}
		launch.Backend = "none"
		launch.Forwards = forwards
		launch.ForwarderPath, launch.MCPScriptPath, launch.MCPConfigPath = frontendForwarderPath, frontendMCPScriptPath, frontendMCPConfigPath
		launch.ToolTimeoutSecs = frontendToolTimeoutSeconds
	}
	return launch, nil
}

// frontendLauncherScript starts ARIES's OpenClaw Gateway exactly as the text
// route does (same launch script, config and environment, without the
// external proxy, since only the frontend talks to it), waits until it is
// ready because the frontend's bridge fails at once against a Gateway that
// is not listening, then exports the frontend's settings and replaces itself
// with the frontend. frontend-direct runs no agent, so no Gateway.
func frontendLauncherScript(launch *qwenaudio.Launch) ([]byte, error) {
	environment, err := launch.Environment()
	if err != nil {
		return nil, err
	}
	tail, err := launch.LauncherTail()
	if err != nil {
		return nil, err
	}
	script := "#!/bin/sh\nset -eu\n"
	if launch.Backend != "none" {
		script += launcherPath + ` openclaw gateway run --port ` + upstreamGatewayPort + ` --auth token --bind loopback &
openclaw_pid=$!
until node -e '` + gatewayReadyProbe + `' ` + upstreamGatewayPort + `; do
  kill -0 "$openclaw_pid" 2>/dev/null || { echo "OpenClaw gateway exited before readiness" >&2; exit 1; }
  sleep 0.2
done
`
	}
	// Environment rejects quotes and line breaks, so single quotes keep each
	// value literal.
	for _, entry := range environment {
		name, value, _ := strings.Cut(entry, "=")
		script += "export " + name + "='" + value + "'\n"
	}
	return append([]byte(script), tail...), nil
}

// frontendArchive adds the voice-frontend files to the runtime archive.
func (manager *Manager) frontendArchive(active *session, files map[string]harness.ArchiveFile) ([]harness.ArchiveDirectory, error) {
	launcher, err := frontendLauncherScript(active.frontend)
	if err != nil {
		return nil, fmt.Errorf("OpenClaw voice-frontend: %w", err)
	}
	files[strings.TrimPrefix(frontendLauncherPath, "/")] = harness.ArchiveFile{Content: launcher, Mode: 0o555}
	files[strings.TrimPrefix(frontendKeyPath, "/")] = harness.ArchiveFile{Content: active.Credentials.Get("frontend"), Mode: 0o600}
	files[strings.TrimPrefix(acpTokenFilePath, "/")] = harness.ArchiveFile{Content: active.Credentials.Get("gateway"), Mode: 0o600}
	files[strings.TrimPrefix(acpBridgePath, "/")] = harness.ArchiveFile{Content: []byte("#!/bin/sh\nexec /usr/local/bin/node /app/openclaw.mjs \"$@\" --no-prefix-cwd\n"), Mode: 0o555}
	if active.frontend.AssistantPath != "" {
		files[strings.TrimPrefix(frontendAssistantPath, "/")] = harness.ArchiveFile{Content: []byte(manager.options.VoiceFrontend.Instructions), Mode: 0o600}
	}
	if len(active.frontend.Forwards) != 0 {
		files[strings.TrimPrefix(frontendForwarderPath, "/")] = harness.ArchiveFile{Content: []byte(qwenaudio.ForwarderScript), Mode: 0o500}
		files[strings.TrimPrefix(frontendMCPScriptPath, "/")] = harness.ArchiveFile{Content: []byte(qwenaudio.FrontendMCPScript), Mode: 0o500}
	}
	directories := make([]harness.ArchiveDirectory, 0, 4)
	for _, name := range []string{frontendRoot, frontendConfigDir, acpStateDir, frontendWorkspace} {
		directories = append(directories, harness.ArchiveDirectory{Name: strings.TrimPrefix(name, "/"), Mode: 0o700, UID: 1000, GID: 1000})
	}
	return directories, nil
}

func (manager *Manager) runVoiceFrontend(ctx context.Context, active *session, instruction string, started time.Time) (core.HarnessResult, error) {
	options := manager.options.VoiceFrontend
	runCtx, cancel := context.WithTimeout(ctx, active.AgentTimeout)
	defer cancel()
	outcome := qwenaudio.Run(runCtx, qwenaudio.Session{
		Label: "OpenClaw", Options: options, Address: active.frontendAddress, Token: active.Credentials.Get("gateway"),
		InstanceID: "aries-" + active.AttemptID, Instruction: instruction, Audio: active.Audio,
		Synthesize: func(ctx context.Context, text string) (string, error) {
			path, paths, err := audioinput.SynthesizeVoiceInstruction(ctx, text, audioinput.VoiceInstructionOptions{
				ArtifactDir: active.ArtifactDir, ErrorLabel: "OpenClaw voice-frontend",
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
	errs := outcome.Errs
	artifactCtx, artifactCancel := context.WithTimeout(context.WithoutCancel(ctx), manager.runtime.Options.CleanupTimeout)
	if err := manager.collectArtifacts(artifactCtx, active); err != nil {
		errs = append(errs, err)
	}
	artifactCancel()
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
