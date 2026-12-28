// Package codex runs the pinned upstream Codex CLI in a private runtime.
// Task tools use the bridge's native remote exec-server environment over SSH.
package codex

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	audioinput "github.com/hyscale-lab/aries/pkg/audio"
	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/deployment"
	"github.com/hyscale-lab/aries/pkg/harness"
	"github.com/hyscale-lab/aries/pkg/harness/internal/privatefiles"
	"github.com/hyscale-lab/aries/pkg/harness/qwenaudio"
	"github.com/hyscale-lab/aries/pkg/runner"
	"github.com/sirupsen/logrus"
)

const maxOutputBytes = 16 << 20

var (
	runtimeEntrypoint = []string{"/bin/sh"}
	runtimeCommand    = []string{"-c", "exec sleep infinity"}
)

type Options struct {
	Runtime      harness.RuntimeOptions
	CodexPath    string
	CodexVersion string
	// CABundlePath overrides the host system trust bundle for HTTPS endpoints.
	// HTTP endpoints never read it. An empty path uses fixed Linux system paths.
	CABundlePath string
	Subagents    Subagents
	// Mode is "agent" (the default) or voice-frontend, which requires
	// Runtime.Image to be the image VoiceFrontendImage names.
	Mode          string
	VoiceFrontend qwenaudio.Options
}

type Manager struct {
	runtime                     *harness.Runtime
	codexSource, caBundleSource string
	subagents                   Subagents
	mode                        string
	voice                       qwenaudio.Options
	newID                       func() (string, error)
	newSpeech                   audioinput.NewSpeechSynthesizer

	mu       sync.Mutex
	active   *harness.Occurrence
	frontend frontend
}

var _ runner.AgentHarness = (*Manager)(nil)

// New validates host-local options without contacting the deployment.
func New(options Options) (*Manager, error) {
	if options.CodexVersion != supportedVersion {
		return nil, fmt.Errorf("Codex native SSH integration requires version %s", supportedVersion)
	}
	if strings.TrimSpace(options.CodexPath) == "" {
		return nil, errors.New("Codex executable is required")
	}
	source, err := filepath.Abs(options.CodexPath)
	if err != nil {
		return nil, err
	}
	caBundleSource := ""
	if options.CABundlePath != "" {
		if strings.TrimSpace(options.CABundlePath) == "" {
			return nil, errors.New("Codex CA bundle path must not be blank")
		}
		caBundleSource, err = filepath.Abs(options.CABundlePath)
		if err != nil {
			return nil, err
		}
	}
	runtime, err := harness.NewRuntime("Codex", options.Runtime)
	if err != nil {
		return nil, err
	}
	if options.Subagents.MaxConcurrent < 0 {
		return nil, errors.New("Codex sub-agent concurrency must not be negative")
	}
	switch options.Mode {
	case "", "agent":
		options.Mode = "agent"
		if options.VoiceFrontend != (qwenaudio.Options{}) {
			return nil, errors.New("Codex voice-frontend options require voice-frontend mode")
		}
	case ModeVoiceFrontend:
		if err := options.VoiceFrontend.Validate("Codex"); err != nil {
			return nil, err
		}
	default:
		return nil, errors.New("Codex mode must be agent or voice-frontend")
	}
	return &Manager{
		runtime: runtime, codexSource: source, caBundleSource: caBundleSource, subagents: options.Subagents,
		mode: options.Mode, voice: options.VoiceFrontend, newID: privatefiles.RandomID,
		newSpeech: func(options audioinput.SpeechClientOptions) (audioinput.SpeechSynthesizer, error) {
			return audioinput.NewSpeechClient(options)
		},
	}, nil
}

// Close releases the deployment transport after lifecycle cleanup.
func (manager *Manager) Close() error {
	if manager == nil {
		return nil
	}
	return manager.runtime.Close()
}

func (manager *Manager) Start(ctx context.Context, request core.HarnessRequest) error {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	if manager.runtime.InUse() {
		return errors.New("Codex harness is already active")
	}
	if err := harness.ValidateRunID("Codex", request.RunID); err != nil {
		return err
	}
	if err := harness.ValidateTaskID("Codex", request.TaskID); err != nil {
		return err
	}
	voiceFrontend := manager.mode == ModeVoiceFrontend
	if !voiceFrontend {
		if err := harness.RejectAudio("Codex", manager.mode, request); err != nil {
			return err
		}
	} else if err := manager.voice.RejectAudio("Codex", request); err != nil {
		return err
	}
	if request.Timeout < 0 {
		return errors.New("Codex task timeout must not be negative")
	}
	mcpServers, err := harness.MCPServers(request.Connectivity.MCPServers, nil)
	if err != nil {
		return fmt.Errorf("Codex %w", err)
	}
	mcpConfiguration, err := renderMCPServers(mcpServers)
	if err != nil {
		return err
	}
	configuration, err := renderConfig(request.Model, manager.subagents)
	if err != nil {
		return err
	}
	configuration = append(configuration, mcpConfiguration...)
	environments, err := renderEnvironments(request.Endpoint, request.NoSandboxTools)
	if err != nil {
		return err
	}
	environment := []string{"HOME=" + codexHome, "CODEX_HOME=" + codexHome, "PATH=" + runtimePath}
	entrypoint, command, servicePort := runtimeEntrypoint, runtimeCommand, 0
	var launch *qwenaudio.Launch
	if voiceFrontend {
		if launch, err = manager.frontendLaunch(request); err != nil {
			return err
		}
		frontendEnvironment, err := launch.Environment()
		if err != nil {
			return fmt.Errorf("Codex voice-frontend: %w", err)
		}
		// The launch sets HOME to the Gateway's own directory.
		environment = append([]string{"CODEX_HOME=" + codexHome, "PATH=" + nodeRoot + "/bin:" + runtimePath}, frontendEnvironment...)
		command, servicePort = frontendCommand(), qwenaudio.GatewayPort
	}
	credentials := harness.NewCredentials("Codex")
	defer func() {
		if credentials != nil {
			credentials.Clear()
		}
	}()
	if ok, err := credentials.Load("model", request.Model.APIKeyEnv, manager.runtime.Options.APIKeyLookup); err != nil || !ok {
		return errors.New("Codex model key is missing, oversized, or contains NUL or line breaks")
	}
	if voiceFrontend {
		if ok, err := credentials.Load("frontend", manager.voice.APIKeyEnv, manager.runtime.Options.APIKeyLookup); err != nil {
			return fmt.Errorf("Codex voice-frontend API key: %w", err)
		} else if !ok {
			return fmt.Errorf("Codex voice-frontend API-key environment %q is not set", manager.voice.APIKeyEnv)
		}
		if manager.voice.NeedsSpeech(request) {
			if ok, err := credentials.Load("voice", manager.voice.TTS.APIKeyEnv, manager.runtime.Options.APIKeyLookup); err != nil {
				return fmt.Errorf("Codex voice-frontend TTS API key: %w", err)
			} else if !ok {
				return fmt.Errorf("Codex voice-frontend TTS API-key environment %q is not set", manager.voice.TTS.APIKeyEnv)
			}
		}
		if err := checkFrontendCredentials(credentials, request.Model.APIKeyEnv, configuration, environments, []byte(strings.Join(environment, "\n"))); err != nil {
			return err
		}
		token, err := privatefiles.RandomSecret(32)
		if err != nil {
			return fmt.Errorf("generate Codex Gateway credential: %w", err)
		}
		credentials.Set("gateway", token)
		clear(token)
	}
	id, err := manager.newID()
	if err != nil {
		return fmt.Errorf("generate Codex harness ID: %w", err)
	}
	agentTimeout := request.Timeout
	if agentTimeout == 0 {
		agentTimeout = manager.runtime.Options.AgentTimeout
	}
	deploymentRequest := deployment.Request{
		Name: "aries-codex-" + id, Image: manager.runtime.Options.Image,
		Placement: request.Connectivity.Placement, CPU: request.CPU, MemoryMB: request.MemoryMB, ServicePort: servicePort,
		Env:        environment,
		Entrypoint: append([]string(nil), entrypoint...), Args: append([]string(nil), command...),
		NoNewPrivileges: true,
		Labels: map[string]string{
			"aries.managed": "true", "aries.kind": "codex-harness", "aries.component": "harness",
			"aries.run": request.RunID, "aries.task": request.TaskID, "aries.attempt": id,
		},
	}
	key := credentials.Get("model")
	if bytes.Contains(configuration, key) || bytes.Contains(environments, key) || strings.Contains(strings.Join(environment, "\n"), string(key)) {
		return errors.New("Codex credential overlaps its rendered configuration")
	}
	active := &harness.Occurrence{
		RunID: request.RunID, TaskID: request.TaskID, AttemptID: id, Name: deploymentRequest.Name, DeploymentRequest: deploymentRequest,
		ArtifactDir: filepath.Join(manager.runtime.Options.OutputDir, request.TaskID, "harness"), Endpoint: request.Endpoint, Model: request.Model, AgentTimeout: agentTimeout,
		Credentials: credentials,
	}
	if voiceFrontend {
		active.Audio = request.Audio
	}
	active.Artifacts = &harness.Artifacts{Directory: active.ArtifactDir}
	credentials = nil
	if err := manager.runtime.Own(active); err != nil {
		active.Credentials.Clear()
		return err
	}
	fail := func(primary error) error {
		err := manager.runtime.Rollback(ctx, active, active.Credentials.RedactErr(primary))
		if manager.runtime.InUse() {
			manager.active = active
		}
		return err
	}
	if err := privatefiles.EnsureDirectory(active.ArtifactDir); err != nil {
		return fail(fmt.Errorf("create Codex artifact directory: %w", err))
	}
	for _, artifact := range []namedFile{{"config.toml", configuration}, {"environments.toml", environments}} {
		if err := active.Artifacts.Write(artifact.name, artifact.data); err != nil {
			return fail(fmt.Errorf("retain Codex configuration: %w", err))
		}
	}
	archive, err := manager.runtimeArchive(active, configuration, environments, launch)
	if err != nil {
		return fail(err)
	}
	defer clear(archive)
	startCtx, cancel := context.WithTimeout(ctx, manager.runtime.Options.StartTimeout)
	defer cancel()
	if err := manager.runtime.Start(startCtx, active, deploymentRequest, archive, active.Credentials.Secrets()); err != nil {
		return fail(err)
	}
	version, err := manager.runtime.Options.Deployment.Exec(startCtx, active.ID, core.Command{Path: codexPath, Args: []string{"--version"}, Dir: "/", OutputLimitBytes: maxOutputBytes})
	if err != nil {
		return fail(fmt.Errorf("check staged Codex version: %w", err))
	}
	if version.ExitCode != 0 || strings.TrimSpace(version.Stdout) != "codex-cli "+supportedVersion {
		return fail(errors.New("staged Codex does not report the pinned version"))
	}
	state := frontend{launch: launch}
	if voiceFrontend {
		address, err := manager.runtime.Options.Deployment.Address(startCtx, active.ID, qwenaudio.GatewayPort)
		if err != nil {
			return fail(fmt.Errorf("resolve Codex voice frontend: %w", err))
		}
		readyCtx, readyCancel := context.WithTimeout(ctx, manager.runtime.Options.StartTimeout)
		state.address = address
		state.inputRate, err = qwenaudio.WaitReady(readyCtx, "Codex", address, active.Credentials.Get("gateway"), launch.Backend,
			func(ctx context.Context) (bool, error) {
				return manager.runtime.Options.Deployment.Running(ctx, active.ID)
			})
		readyCancel()
		if err != nil {
			return fail(err)
		}
	}
	manager.active = active
	manager.frontend = state
	manager.runtime.Ready()
	manager.runtime.Options.Logger.WithContext(ctx).WithFields(logrus.Fields{"task_id": active.TaskID, "container": active.Name}).Info("Codex harness started")
	return nil
}

func (manager *Manager) Run(ctx context.Context, instruction string) (core.HarnessResult, error) {
	started := time.Now()
	manager.mu.Lock()
	if manager.active != nil && bytes.Contains([]byte(instruction), manager.active.Credentials.Get("model")) {
		manager.mu.Unlock()
		return core.HarnessResult{Status: core.StatusFailed}, errors.New("Codex task instruction contains the model credential")
	}
	if err := manager.runtime.AdmitRun(instruction); err != nil {
		manager.mu.Unlock()
		return core.HarnessResult{Status: core.StatusFailed}, err
	}
	active := manager.active.Snapshot()
	state := manager.frontend
	manager.mu.Unlock()
	defer active.Credentials.Clear()
	if manager.mode == ModeVoiceFrontend {
		return manager.runVoiceFrontend(ctx, active, state, instruction, started)
	}
	runCtx, cancel := context.WithTimeout(ctx, active.AgentTimeout)
	output, runErr := manager.runtime.Options.Deployment.Exec(runCtx, active.ID, core.Command{
		Path: agentWrapperPath, Args: []string{"exec", "--json", "--skip-git-repo-check", "--ignore-rules", "--color", "never", "--cd", active.Endpoint.Workdir, "--", instruction},
		Dir: active.Endpoint.Workdir, OutputLimitBytes: maxOutputBytes,
	})
	cancel()
	stdout, stderr := active.Credentials.Redact([]byte(output.Stdout)), active.Credentials.Redact([]byte(output.Stderr))
	if runErr == nil && output.ExitCode != 0 {
		runErr = fmt.Errorf("Codex exec exited with status %d", output.ExitCode)
	}
	final, trajectoryErr := finalResponse(stdout)
	if runErr == nil {
		runErr = trajectoryErr
	}
	// Codex's native rollout records the session, including model inputs and
	// tool outputs that the --json event stream summarizes. A failed exec may
	// end before Codex creates one.
	copyCtx, cancelCopy := context.WithTimeout(context.WithoutCancel(ctx), manager.runtime.Options.CleanupTimeout)
	rollouts, rolloutErr := manager.copyRollouts(copyCtx, active.ID)
	cancelCopy()
	if rolloutErr == nil && len(rollouts) == 0 && runErr == nil {
		rolloutErr = errors.New("Codex wrote no rollout")
	}
	if rolloutErr != nil {
		runErr = errors.Join(runErr, fmt.Errorf("retain Codex rollout: %w", rolloutErr))
	}
	artifacts := []namedFile{{"trajectory.jsonl", stdout}, {"stderr.log", stderr}}
	for _, rollout := range rollouts {
		artifacts = append(artifacts, namedFile{filepath.Join("sessions", rollout.name), active.Credentials.Redact(rollout.data)})
	}
	for _, artifact := range artifacts {
		if err := active.Artifacts.Write(artifact.name, artifact.data); err != nil {
			runErr = errors.Join(runErr, fmt.Errorf("retain Codex output: %w", err))
		}
	}
	if runErr != nil {
		runErr = active.Credentials.RedactErr(runErr)
		result := active.FailedResult(started, runErr)
		result.FinalResponse = final
		return result, runErr
	}
	return core.HarnessResult{Status: core.StatusSucceeded, FinalResponse: final, Duration: time.Since(started), LogPaths: active.Artifacts.Paths()}, nil
}

func (manager *Manager) Stop(ctx context.Context) error {
	manager.mu.Lock()
	attempt, ownsCleanup := manager.runtime.BeginStop()
	if !ownsCleanup {
		manager.mu.Unlock()
		return attempt.Wait(ctx)
	}
	active := manager.active
	manager.mu.Unlock()
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), manager.runtime.Options.CleanupTimeout)
	err := manager.runtime.Remove(cleanupCtx, active)
	cancel()
	if err != nil && active != nil {
		err = active.Credentials.RedactErr(err)
	}
	manager.mu.Lock()
	if active == nil || active.ID == "" {
		manager.active = nil
		manager.frontend = frontend{}
	}
	manager.runtime.FinishStop(err)
	manager.mu.Unlock()
	return err
}
