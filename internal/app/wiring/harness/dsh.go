package harness

import (
	"context"
	"errors"

	"github.com/hyscale-lab/aries/internal/app"
	"github.com/hyscale-lab/aries/pkg/config"
	"github.com/hyscale-lab/aries/pkg/deployment"
	harnesscommon "github.com/hyscale-lab/aries/pkg/harness"
	"github.com/hyscale-lab/aries/pkg/harness/dsh"
	"github.com/hyscale-lab/aries/pkg/harness/qwenaudio"
	"github.com/sirupsen/logrus"
)

// NewDSH takes ownership of transport, including closing it on construction failure.
func NewDSH(cfg config.Config, outputRoot string, lookup func(string) ([]byte, bool), logger *logrus.Logger, transport deployment.Deployment) (app.HarnessInstance, error) {
	image, err := dshRuntimeImage(cfg)
	if err != nil {
		return app.HarnessInstance{}, errors.Join(err, transport.Close())
	}
	var voice qwenaudio.Options
	if cfg.Harness.Mode == dsh.ModeVoiceFrontend && cfg.Harness.VoiceFrontend != nil {
		voice = voiceFrontendOptions(*cfg.Harness.VoiceFrontend)
	}
	manager, err := dsh.New(dsh.Options{
		Runtime: harnesscommon.RuntimeOptions{
			Deployment:   transport,
			Image:        image,
			OutputDir:    outputRoot,
			APIKeyLookup: lookup,
			Logger:       logger,
		},
		Common:        commonOptions(cfg),
		VoiceFrontend: voice,
	})
	if err != nil {
		return app.HarnessInstance{}, errors.Join(err, transport.Close())
	}
	return app.HarnessInstance{Harness: manager, Close: manager.Close}, nil
}

// PrepareDSHImage builds the local DSH image and, in voice-frontend mode, the
// image derived from it with the pinned qwen-audio-agent release.
func PrepareDSHImage(ctx context.Context, cfg config.Config, build func(context.Context, string, string, map[string][]byte, map[string]string) error) error {
	image, err := dsh.LocalImage(cfg.Versions.DSH.Image, cfg.Versions.DSH.Version)
	if err != nil {
		return err
	}
	if err := build(ctx, image, dsh.Dockerfile, dsh.ImageFiles(), map[string]string{"BASE": cfg.Versions.DSH.Image, "DSH_VERSION": cfg.Versions.DSH.Version}); err != nil {
		return err
	}
	if cfg.Harness.Mode != dsh.ModeVoiceFrontend {
		return nil
	}
	voiceImage, err := dsh.VoiceFrontendImage(cfg.Versions.DSH.Image, cfg.Versions.DSH.Version, cfg.Versions.QwenAudioAgent)
	if err != nil {
		return err
	}
	args, err := dsh.VoiceFrontendBuildArgs(image, cfg.Versions.QwenAudioAgent)
	if err != nil {
		return err
	}
	return build(ctx, voiceImage, dsh.VoiceFrontendDockerfile, nil, args)
}

// dshRuntimeImage is the image a DSH harness runs: the local DSH image, or
// in voice-frontend mode the one derived from it.
func dshRuntimeImage(cfg config.Config) (string, error) {
	if cfg.Harness.Mode == dsh.ModeVoiceFrontend {
		return dsh.VoiceFrontendImage(cfg.Versions.DSH.Image, cfg.Versions.DSH.Version, cfg.Versions.QwenAudioAgent)
	}
	return dsh.LocalImage(cfg.Versions.DSH.Image, cfg.Versions.DSH.Version)
}

// DSHBridgeImages supplies the native helper base and its separate bridge tag.
func DSHBridgeImages(cfg config.Config) (base, image string, err error) {
	base, err = dsh.LocalImage(cfg.Versions.DSH.Image, cfg.Versions.DSH.Version)
	if err != nil {
		return "", "", err
	}
	image, err = dsh.BridgeImage(cfg.Versions.DSH.Image, cfg.Versions.DSH.Version)
	return
}
