package harness

import (
	"context"
	"testing"
	"time"

	"github.com/hyscale-lab/aries/pkg/config"
	openclawharness "github.com/hyscale-lab/aries/pkg/harness/openclaw"
)

func TestOpenClawVoiceOptionsSelectModeConfig(t *testing.T) {
	harness := config.HarnessConfig{
		Mode: openclawharness.ModeRealtime,
		Realtime: config.HarnessRealtimeConfig{
			ChunkDuration: time.Second,
			TTS:           config.RealtimeTTSConfig{Model: "realtime-tts"},
		},
	}
	options := openClawVoiceOptions(harness)
	if options.ChunkDuration != time.Second || options.TTS.Model != "realtime-tts" {
		t.Fatalf("realtime options = %#v", options)
	}

	harness.Mode = openclawharness.ModeVoiceTranscribe
	harness.VoiceTranscribe.HarnessRealtimeConfig = config.HarnessRealtimeConfig{
		ChunkDuration: 2 * time.Second,
		TTS:           config.RealtimeTTSConfig{Model: "voice-tts"},
	}
	options = openClawVoiceOptions(harness)
	if options.ChunkDuration != 2*time.Second || options.TTS.Model != "voice-tts" {
		t.Fatalf("voice-transcribe options = %#v", options)
	}
}

// Voice-frontend preparation builds the derived tag the harness runs; other
// modes run the pinned image and build nothing.
func TestPrepareOpenClawImageBuildsTheVoiceFrontendTagItRuns(t *testing.T) {
	cfg := config.Config{}
	cfg.Versions.OpenClaw.Image = "ghcr.io/openclaw/openclaw:2026.7.1"
	cfg.Versions.QwenAudioAgent = "2.2.0"
	built := ""
	build := func(_ context.Context, image, dockerfile string, files map[string][]byte, buildArgs map[string]string) error {
		built = image
		if dockerfile != openclawharness.VoiceFrontendDockerfile || len(files) != 0 {
			t.Errorf("recipe = %q, context %v", dockerfile, files)
		}
		if buildArgs["BASE"] != cfg.Versions.OpenClaw.Image || buildArgs["QWEN_AUDIO_AGENT"] != "2.2.0" {
			t.Errorf("build args = %#v", buildArgs)
		}
		return nil
	}
	if err := PrepareOpenClawImage(context.Background(), cfg, build); err != nil || built != "" {
		t.Fatalf("agent mode built %q, %v", built, err)
	}
	if image, err := openClawImage(cfg); err != nil || image != cfg.Versions.OpenClaw.Image {
		t.Fatalf("agent-mode image = %q, %v", image, err)
	}
	cfg.Harness.Mode = openclawharness.ModeVoiceFrontend
	if err := PrepareOpenClawImage(context.Background(), cfg, build); err != nil {
		t.Fatal(err)
	}
	runs, err := openClawImage(cfg)
	if err != nil || built != runs || runs == cfg.Versions.OpenClaw.Image {
		t.Fatalf("built %q, OpenClaw runs %q, %v", built, runs, err)
	}
	cfg.Versions.QwenAudioAgent = ""
	if err := PrepareOpenClawImage(context.Background(), cfg, build); err == nil {
		t.Fatal("a missing qwen_audio_agent pin was accepted")
	}
}
