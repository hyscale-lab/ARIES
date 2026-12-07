package harness

import (
	"context"
	"strings"
	"testing"

	"github.com/hyscale-lab/aries/pkg/config"
	codexharness "github.com/hyscale-lab/aries/pkg/harness/codex"
)

func codexVoiceConfig() config.Config {
	cfg := config.Config{}
	cfg.Harness.Mode = codexharness.ModeVoiceFrontend
	cfg.Versions.Codex = config.CodexVersions{
		Image: "docker.io/library/debian:12.12-slim", Version: "0.157.1", Node: "24.22.3", CodexACP: "1.13.1",
		NodeSHA256: config.CodexNodeChecksums{AMD64: strings.Repeat("a", 64), ARM64: strings.Repeat("b", 64)},
	}
	cfg.Versions.QwenAudioAgent = "2.2.0"
	return cfg
}

// Voice-frontend preparation builds the image NewCodex runs; other modes run
// the pinned image as is.
func TestPrepareCodexImageBuildsTheTagCodexRuns(t *testing.T) {
	cfg := codexVoiceConfig()
	var built string
	err := PrepareCodexImage(context.Background(), cfg, func(_ context.Context, image, dockerfile string, files map[string][]byte, buildArgs map[string]string) error {
		built = image
		if dockerfile != codexharness.VoiceFrontendDockerfile || len(files) != 0 {
			t.Errorf("recipe = %q with %d files", dockerfile, len(files))
		}
		if buildArgs["BASE"] != cfg.Versions.Codex.Image || buildArgs["CODEX_ACP"] != "1.13.1" || buildArgs["QWEN_AUDIO_AGENT"] != "2.2.0" {
			t.Errorf("build args = %#v", buildArgs)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	want, err := codexImage(cfg)
	if err != nil || built != want || !strings.HasPrefix(want, "aries-local/codex-voicefrontend:") {
		t.Fatalf("built %q, Codex runs %q (%v)", built, want, err)
	}
	cfg.Harness.Mode = "agent"
	if err := PrepareCodexImage(context.Background(), cfg, func(context.Context, string, string, map[string][]byte, map[string]string) error {
		t.Error("agent mode built an image")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if image, err := codexImage(cfg); err != nil || image != cfg.Versions.Codex.Image {
		t.Fatalf("agent mode runs %q (%v)", image, err)
	}
}

func TestPrepareCodexImageRequiresVoicePinsBeforeBuild(t *testing.T) {
	cfg := codexVoiceConfig()
	cfg.Versions.Codex.CodexACP = ""
	called := false
	err := PrepareCodexImage(context.Background(), cfg, func(context.Context, string, string, map[string][]byte, map[string]string) error {
		called = true
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), "codex_acp") || called {
		t.Fatalf("prepare error = %v, builder called = %t", err, called)
	}
}
