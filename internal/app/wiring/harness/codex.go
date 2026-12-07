package harness

import (
	"context"
	"errors"
	"fmt"
	"runtime"

	"github.com/hyscale-lab/aries/internal/app"
	"github.com/hyscale-lab/aries/pkg/config"
	"github.com/hyscale-lab/aries/pkg/deployment"
	harnesscommon "github.com/hyscale-lab/aries/pkg/harness"
	codexharness "github.com/hyscale-lab/aries/pkg/harness/codex"
	"github.com/hyscale-lab/aries/pkg/harness/qwenaudio"
	"github.com/sirupsen/logrus"
)

// NewCodex takes ownership of transport, including closing it on construction failure.
func NewCodex(cfg config.Config, outputRoot string, lookup func(string) ([]byte, bool), logger *logrus.Logger, transport deployment.Deployment) (app.HarnessInstance, error) {
	if cfg.Harness.Codex == nil {
		return app.HarnessInstance{}, errors.Join(errors.New("construct Codex harness: harness.codex is required"), transport.Close())
	}
	image, err := codexImage(cfg)
	if err != nil {
		return app.HarnessInstance{}, errors.Join(fmt.Errorf("construct Codex harness: %w", err), transport.Close())
	}
	options := codexharness.Options{
		Runtime: harnesscommon.RuntimeOptions{
			Deployment:   transport,
			Image:        image,
			OutputDir:    outputRoot,
			APIKeyLookup: lookup,
			Logger:       logger,
		},
		CodexPath:    cfg.Harness.Codex.ResolvedExecutable,
		CodexVersion: cfg.Versions.Codex.Version,
		Subagents: codexharness.Subagents{
			Enabled:       cfg.Harness.Subagents.Enabled != nil && *cfg.Harness.Subagents.Enabled,
			MaxConcurrent: cfg.Harness.Subagents.MaxConcurrent,
		},
		Mode: cfg.Harness.Mode,
	}
	if cfg.Harness.Mode == codexharness.ModeVoiceFrontend && cfg.Harness.VoiceFrontend != nil {
		options.VoiceFrontend = voiceFrontendOptions(*cfg.Harness.VoiceFrontend)
	}
	manager, err := codexharness.New(options)
	if err != nil {
		return app.HarnessInstance{}, errors.Join(fmt.Errorf("construct Codex harness: %w", err), transport.Close())
	}
	return app.HarnessInstance{Harness: manager, Close: manager.Close}, nil
}

// PrepareCodexImage builds the image Codex derives for voice-frontend
// mode. Other modes run the pinned image as is, so it builds nothing.
func PrepareCodexImage(ctx context.Context, cfg config.Config, build func(ctx context.Context, image, dockerfile string, files map[string][]byte, buildArgs map[string]string) error) error {
	if cfg.Harness.Mode != qwenaudio.ModeVoiceFrontend {
		return nil
	}
	image, err := codexImage(cfg)
	if err != nil {
		return err
	}
	args, err := codexharness.VoiceFrontendBuildArgs(cfg.Versions.Codex.Image, codexVoiceFrontendPins(cfg), runtime.GOARCH)
	if err != nil {
		return err
	}
	return build(ctx, image, codexharness.VoiceFrontendDockerfile, nil, args)
}

// codexImage is the image the configured mode runs. The voice-frontend image
// is built for this host's architecture, which the staged Codex CLI and the
// task images already share.
func codexImage(cfg config.Config) (string, error) {
	if cfg.Harness.Mode != qwenaudio.ModeVoiceFrontend {
		return cfg.Versions.Codex.Image, nil
	}
	return codexharness.VoiceFrontendImage(cfg.Versions.Codex.Image, codexVoiceFrontendPins(cfg), runtime.GOARCH)
}

func codexVoiceFrontendPins(cfg config.Config) codexharness.VoiceFrontendPins {
	pins := cfg.Versions.Codex
	return codexharness.VoiceFrontendPins{
		Node:           pins.Node,
		NodeSHA256:     map[string]string{"amd64": pins.NodeSHA256.AMD64, "arm64": pins.NodeSHA256.ARM64},
		CodexACP:       pins.CodexACP,
		QwenAudioAgent: cfg.Versions.QwenAudioAgent,
	}
}
