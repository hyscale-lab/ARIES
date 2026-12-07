package harness

import (
	"context"
	"errors"
	"fmt"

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
	manager, err := codexharness.New(codexharness.Options{
		Runtime: harnesscommon.RuntimeOptions{
			Deployment:   transport,
			Image:        cfg.Versions.Codex.Image,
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
	})
	if err != nil {
		return app.HarnessInstance{}, errors.Join(fmt.Errorf("construct Codex harness: %w", err), transport.Close())
	}
	return app.HarnessInstance{Harness: manager, Close: manager.Close}, nil
}

// PrepareCodexImage builds the image Codex derives for voice-frontend
// mode. Other modes run the pinned image as is, so it builds nothing.
func PrepareCodexImage(_ context.Context, cfg config.Config, _ func(ctx context.Context, image, dockerfile string, files map[string][]byte, buildArgs map[string]string) error) error {
	if cfg.Harness.Mode != qwenaudio.ModeVoiceFrontend {
		return nil
	}
	return errors.New("Codex voice-frontend mode is not implemented yet")
}
