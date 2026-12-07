package harness

import (
	"context"
	"errors"
	"fmt"

	"github.com/hyscale-lab/aries/internal/app"
	"github.com/hyscale-lab/aries/pkg/config"
	"github.com/hyscale-lab/aries/pkg/deployment"
	harnesscommon "github.com/hyscale-lab/aries/pkg/harness"
	hermesharness "github.com/hyscale-lab/aries/pkg/harness/hermes"
	"github.com/hyscale-lab/aries/pkg/harness/qwenaudio"
	"github.com/sirupsen/logrus"
)

// NewHermes takes ownership of transport, including closing it on construction failure.
func NewHermes(cfg config.Config, outputRoot string, lookup func(string) ([]byte, bool), logger *logrus.Logger, transport deployment.Deployment) (app.HarnessInstance, error) {
	if err := ValidateMCPServers(cfg.Harness); err != nil {
		return app.HarnessInstance{}, errors.Join(err, transport.Close())
	}
	image, err := hermesImage(cfg)
	if err != nil {
		return app.HarnessInstance{}, errors.Join(err, transport.Close())
	}
	options := hermesharness.Options{
		Runtime: harnesscommon.RuntimeOptions{
			Deployment:   transport,
			Image:        image,
			OutputDir:    outputRoot,
			APIKeyLookup: lookup,
			Logger:       logger,
		},
		Common:     commonOptions(cfg),
		Compaction: hermesCompaction(cfg.Harness.Compaction),
		ExtraBody:  hermesExtraBody(cfg.Harness.Hermes),
		// Apptainer without subordinate IDs cannot switch users.
		KeepRoot: cfg.Harness.Deployment.Backend == "apptainer",
	}
	if err := pluginOptions(cfg, &options.Common); err != nil {
		return app.HarnessInstance{}, errors.Join(err, transport.Close())
	}
	reportIgnored(logger, options.Common.Plugins)

	if cfg.Harness.Mode == hermesharness.ModeVoiceTranscribe {
		options.VoiceTranscribe = hermesVoiceOptions(cfg.Harness.VoiceTranscribe)
	}
	if cfg.Harness.Mode == hermesharness.ModeVoiceFrontend && cfg.Harness.VoiceFrontend != nil {
		options.VoiceFrontend = hermesVoiceFrontendOptions(*cfg.Harness.VoiceFrontend)
	}
	manager, err := hermesharness.New(options)
	if err != nil {
		return app.HarnessInstance{}, errors.Join(fmt.Errorf("construct Hermes harness: %w", err), transport.Close())
	}
	return app.HarnessInstance{Harness: manager, Close: manager.Close}, nil
}

// PrepareHermesImage builds the image Hermes runs, the ARIES Hermes image,
// through the deployment's build-if-missing operation. Voice-frontend mode
// then derives its image, which adds the qwen-audio Gateway, from it.
func PrepareHermesImage(ctx context.Context, cfg config.Config, build func(ctx context.Context, image, dockerfile string, files map[string][]byte, buildArgs map[string]string) error) error {
	plugin := hermesOTelPlugin(cfg)
	image, err := hermesharness.LocalImage(cfg.Versions.Hermes.Image, plugin, cfg.Versions.Hermes.GRPCIO)
	if err != nil {
		return err
	}
	args, err := hermesharness.ImageBuildArgs(cfg.Versions.Hermes.Image, plugin, cfg.Versions.Hermes.GRPCIO)
	if err != nil {
		return err
	}
	if err := build(ctx, image, hermesharness.ImageDockerfile, hermesharness.ImageContext(), args); err != nil {
		return err
	}
	if cfg.Harness.Mode != hermesharness.ModeVoiceFrontend {
		return nil
	}
	frontendImage, err := hermesharness.VoiceFrontendImage(image, cfg.Versions.Hermes.QwenAudioAgent)
	if err != nil {
		return err
	}
	frontendArgs, err := hermesharness.VoiceFrontendBuildArgs(image, cfg.Versions.Hermes.QwenAudioAgent)
	if err != nil {
		return err
	}
	return build(ctx, frontendImage, hermesharness.VoiceFrontendDockerfile, hermesharness.VoiceFrontendContext(), frontendArgs)
}

// hermesImage is the image the configured mode runs.
func hermesImage(cfg config.Config) (string, error) {
	image, err := hermesharness.LocalImage(cfg.Versions.Hermes.Image, hermesOTelPlugin(cfg), cfg.Versions.Hermes.GRPCIO)
	if err != nil || cfg.Harness.Mode != hermesharness.ModeVoiceFrontend {
		return image, err
	}
	return hermesharness.VoiceFrontendImage(image, cfg.Versions.Hermes.QwenAudioAgent)
}

func hermesVoiceFrontendOptions(voice config.HarnessVoiceFrontendConfig) hermesharness.VoiceFrontendOptions {
	return hermesharness.VoiceFrontendOptions{
		Condition: voice.Condition,
		Frontend: qwenaudio.Frontend{
			Provider: voice.Frontend.Provider, Model: voice.Frontend.Model,
			URL: voice.Frontend.BaseURL, Voice: voice.Frontend.Voice,
		},
		APIKeyEnv:    voice.Frontend.APIKeyEnv,
		Instructions: voice.Frontend.Instructions,
		TTS: harnesscommon.TTSOptions{
			Provider: voice.TTS.Provider, BaseURL: voice.TTS.BaseURL,
			APIKeyEnv: voice.TTS.APIKeyEnv, Model: voice.TTS.Model,
			Voice: voice.TTS.Voice, Instructions: voice.TTS.Instructions,
			Speed: voice.TTS.Speed, Timeout: voice.TTS.Timeout,
		},
		ListenAfter:   voice.ListenAfter,
		QuietDuration: voice.QuietDuration,
	}
}

func hermesOTelPlugin(cfg config.Config) hermesharness.OTelPlugin {
	pin := cfg.Versions.Hermes.OTelPlugin
	return hermesharness.OTelPlugin{RepositoryURL: pin.RepositoryURL, Version: pin.Version, Revision: pin.Revision}
}

func hermesVoiceOptions(voice config.HarnessVoiceTranscribeConfig) hermesharness.VoiceTranscribeOptions {
	return hermesharness.VoiceTranscribeOptions{
		TTS: harnesscommon.TTSOptions{
			Provider: voice.TTS.Provider, BaseURL: voice.TTS.BaseURL,
			APIKeyEnv: voice.TTS.APIKeyEnv, Model: voice.TTS.Model,
			Voice: voice.TTS.Voice, Instructions: voice.TTS.Instructions,
			Speed: voice.TTS.Speed, Timeout: voice.TTS.Timeout,
		},
		STT: hermesharness.VoiceSTTOptions{
			Provider: voice.STT.Provider, Model: voice.STT.Model,
			Language: voice.STT.Language, Timeout: voice.STT.Timeout,
		},
	}
}

func hermesExtraBody(block *config.HarnessHermesConfig) []byte {
	if block == nil {
		return nil
	}
	return []byte(block.ExtraBody)
}

func hermesCompaction(block *config.HarnessCompactionConfig) *hermesharness.CompactionSettings {
	if block == nil {
		return nil
	}
	return &hermesharness.CompactionSettings{Enabled: block.Enabled, ThresholdTokens: block.ThresholdTokens}
}
