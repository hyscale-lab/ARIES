package harness

import (
	"github.com/hyscale-lab/aries/pkg/config"
	harnesscommon "github.com/hyscale-lab/aries/pkg/harness"
	"github.com/hyscale-lab/aries/pkg/harness/qwenaudio"
)

// voiceFrontendOptions maps harness.voice_frontend to the options every
// harness's voice-frontend mode takes.
func voiceFrontendOptions(voice config.HarnessVoiceFrontendConfig) qwenaudio.Options {
	return qwenaudio.Options{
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
