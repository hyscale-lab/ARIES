package harness

import (
	"context"
	"errors"
	"fmt"

	"github.com/hyscale-lab/aries/internal/app"
	"github.com/hyscale-lab/aries/pkg/config"
	"github.com/hyscale-lab/aries/pkg/deployment"
	harnesscommon "github.com/hyscale-lab/aries/pkg/harness"
	openclawharness "github.com/hyscale-lab/aries/pkg/harness/openclaw"
	"github.com/sirupsen/logrus"
)

// NewOpenClaw takes ownership of transport, including closing it on construction failure.
func NewOpenClaw(cfg config.Config, outputRoot string, lookup func(string) ([]byte, bool), logger *logrus.Logger, transport deployment.Deployment) (app.HarnessInstance, error) {
	if err := ValidateMCPServers(cfg.Harness); err != nil {
		return app.HarnessInstance{}, errors.Join(err, transport.Close())
	}
	image, err := openClawImage(cfg)
	if err != nil {
		return app.HarnessInstance{}, errors.Join(err, transport.Close())
	}
	options := openclawharness.Options{
		Runtime: harnesscommon.RuntimeOptions{
			Deployment:   transport,
			Image:        image,
			OutputDir:    outputRoot,
			APIKeyLookup: lookup,
			Logger:       logger,
		},
		Common: commonOptions(cfg),
	}
	if err := pluginOptions(cfg, &options.Common); err != nil {
		return app.HarnessInstance{}, errors.Join(err, transport.Close())
	}
	reportIgnored(logger, options.Common.Plugins)

	if cfg.Harness.Mode == openclawharness.ModeRealtime || cfg.Harness.Mode == openclawharness.ModeVoiceTranscribe {
		options.Realtime = openClawVoiceOptions(cfg.Harness)
	}
	if cfg.Harness.Mode == openclawharness.ModeVoiceFrontend && cfg.Harness.VoiceFrontend != nil {
		options.VoiceFrontend = voiceFrontendOptions(*cfg.Harness.VoiceFrontend)
	}
	manager, err := openclawharness.New(options)
	if err != nil {
		return app.HarnessInstance{}, errors.Join(fmt.Errorf("construct OpenClaw harness: %w", err), transport.Close())
	}
	return app.HarnessInstance{Harness: manager, Close: manager.Close}, nil
}

func openClawVoiceOptions(harness config.HarnessConfig) openclawharness.RealtimeOptions {
	realtime := harness.Realtime
	if harness.Mode == openclawharness.ModeVoiceTranscribe {
		realtime = harness.VoiceTranscribe.HarnessRealtimeConfig
	}
	return openclawharness.RealtimeOptions{
		AgentQuestionTemplate: realtime.AgentQuestionTemplate,
		TTS: harnesscommon.TTSOptions{
			Provider: realtime.TTS.Provider, BaseURL: realtime.TTS.BaseURL,
			APIKeyEnv: realtime.TTS.APIKeyEnv, Model: realtime.TTS.Model,
			Voice: realtime.TTS.Voice, Instructions: realtime.TTS.Instructions,
			Speed: realtime.TTS.Speed, Timeout: realtime.TTS.Timeout,
		},
		ChunkDuration:         realtime.ChunkDuration,
		ListenDuration:        realtime.ListenDuration,
		QuietDuration:         realtime.QuietDuration,
		AgentWaitDuration:     realtime.AgentWaitDuration,
		ToolCallTimeout:       realtime.ToolCallTimeout,
		TrailingSilenceMillis: realtime.TrailingSilenceMillis,
		Provider:              realtime.Provider,
		Model:                 realtime.Model,
		Voice:                 realtime.Voice,
		ReasoningEffort:       realtime.ReasoningEffort,
		IncludeEvents:         realtime.IncludeEvents,
	}
}

// PrepareOpenClawImage builds the image OpenClaw derives for voice-frontend
// mode, the pinned image plus the qwen-audio Gateway, through the
// deployment's build-if-missing operation. Other modes run the pinned image
// as is, so it builds nothing.
func PrepareOpenClawImage(ctx context.Context, cfg config.Config, build func(ctx context.Context, image, dockerfile string, files map[string][]byte, buildArgs map[string]string) error) error {
	if cfg.Harness.Mode != openclawharness.ModeVoiceFrontend {
		return nil
	}
	image, err := openClawImage(cfg)
	if err != nil {
		return err
	}
	args, err := openclawharness.VoiceFrontendBuildArgs(cfg.Versions.OpenClaw.Image, cfg.Versions.QwenAudioAgent)
	if err != nil {
		return err
	}
	return build(ctx, image, openclawharness.VoiceFrontendDockerfile, nil, args)
}

// openClawImage is the image the configured mode runs.
func openClawImage(cfg config.Config) (string, error) {
	if cfg.Harness.Mode != openclawharness.ModeVoiceFrontend {
		return cfg.Versions.OpenClaw.Image, nil
	}
	return openclawharness.VoiceFrontendImage(cfg.Versions.OpenClaw.Image, cfg.Versions.QwenAudioAgent)
}
