package config

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const validConfig = `{
  "name":"test-run","versions_file":"../configs/versions.json",
  "benchmark":{"type":"terminalbench2","root":".cache/tb2","tasks":["fix-git"]},
  "harness":{"type":"openclaw"},"sandbox":{"type":"docker"},"bridge":{"type":"openclaw-ssh"},
  "runtime":{"backend":"deepseek","mode":"external"},
  "model":{"id":"fake","base_url":"http://127.0.0.1:8080","api_key_env":"DEEPSEEK_API_KEY"}
}`

const validVersions = `{"terminalbench2":{"repository_url":"https://example.invalid/terminal-bench-2.git","revision":"0123456789abcdef0123456789abcdef01234567"},"deepresearchbench":{"repository_url":"https://example.invalid/deep-research-bench.git","revision":"fedcba9876543210fedcba9876543210fedcba98"},"sweatlasqa":{"repository_url":"https://example.invalid/swe-atlas.git","revision":"1111111111111111111111111111111111111111"},"swebenchpro":{"dataset_repository_url":"https://example.invalid/swe-bench-pro-data.git","dataset_revision":"1111111111111111111111111111111111111111","evaluator_repository_url":"https://example.invalid/swe-bench-pro-evaluator.git","evaluator_revision":"2222222222222222222222222222222222222222"},"openclaw":{"image":"ghcr.io/openclaw/openclaw:2026.7.1"},"hermes":{"image":"docker.io/nousresearch/hermes-agent:v2026.8.31"}}`

func validReplayConfig() string {
	profile := strings.Replace(validConfig, `"harness":{"type":"openclaw"},`, `"replay":{"source":"source-run/task-001","deployment":{"backend":"docker"}},`, 1)
	profile = strings.Replace(profile, `"bridge":{"type":"openclaw-ssh"}`, `"bridge":{"type":"hermes-grpc"}`, 1)
	return strings.Replace(profile, `,
  "runtime":{"backend":"deepseek","mode":"external"},
  "model":{"id":"fake","base_url":"http://127.0.0.1:8080","api_key_env":"DEEPSEEK_API_KEY"}`, "", 1)
}

func TestExecResponseFlagIsRejected(t *testing.T) {
	for _, profile := range []string{validConfig, validReplayConfig()} {
		withFlag := strings.Replace(profile, `"bridge":{`, `"bridge":{"debug_exec_response":true,`, 1)
		if _, err := Decode(strings.NewReader(withFlag)); err == nil || !strings.Contains(err.Error(), "debug_exec_response") {
			t.Fatalf("removed field accepted: %v", err)
		}
	}
}

func TestReplayProfileUsesOneSourceWithoutLiveFields(t *testing.T) {
	cfg, err := Decode(strings.NewReader(validReplayConfig()))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Replay == nil || cfg.Replay.Source != "source-run/task-001" {
		t.Fatalf("replay = %+v", cfg.Replay)
	}
}

func TestReplayProfileAcceptsCatalogSelectors(t *testing.T) {
	for _, tasks := range []string{`["fix-git","other"]`, `["fix-git","fix-git"]`, `[]`} {
		profile := strings.Replace(validReplayConfig(), `["fix-git"]`, tasks, 1)
		if _, err := Decode(strings.NewReader(profile)); err != nil {
			t.Fatalf("catalog selector %s rejected: %v", tasks, err)
		}
	}
}

func TestReplayProfileResponseCheck(t *testing.T) {
	for _, tc := range []struct {
		value string
		check bool
		valid bool
	}{
		{"", true, true}, {"true", true, true}, {"false", false, true},
		{`"false"`, false, false}, {"0", false, false}, {"null", false, false},
	} {
		t.Run(tc.value, func(t *testing.T) {
			profile := validReplayConfig()
			if tc.value != "" {
				profile = strings.Replace(profile, `"replay":{`, `"replay":{"response_check":`+tc.value+`,`, 1)
			}
			cfg, err := Decode(strings.NewReader(profile))
			if !tc.valid {
				if err == nil || !strings.Contains(err.Error(), "replay.response_check must be a boolean") {
					t.Fatalf("invalid response check: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Replay.ResponseCheck != tc.check {
				t.Fatalf("response check = %t, want %t", cfg.Replay.ResponseCheck, tc.check)
			}
		})
	}
}

func TestReplayProfileRejectsOldResponseKey(t *testing.T) {
	profile := strings.Replace(validReplayConfig(), `"replay":{`, `"replay":{"must_check_response":false,`, 1)
	if _, err := Decode(strings.NewReader(profile)); err == nil || !strings.Contains(err.Error(), `unknown field "must_check_response"`) {
		t.Fatalf("expected unknown field error for the old response key, got %v", err)
	}
}

func TestReplayProfileRejectsDuplicateResponsePolicy(t *testing.T) {
	for _, tc := range []struct{ name, replacement, wantError string }{
		{"merged replay", `"replay":{"response_check":false},"replay":{`, `duplicate or noncanonical replay profile field "replay"`},
		{"merged replay alias", `"Replay":{"response_check":false},"replay":{`, `must use canonical name "replay"`},
		{"null then false", `"replay":{"response_check":null,"response_check":false,`, `duplicate or noncanonical replay profile field "response_check"`},
		{"folded policy alias", `"replay":{"reſponse_check":false,"response_check":true,`, `duplicate or noncanonical replay profile field "response_check"`},
		{"escaped duplicate", `"replay":{"response_check":true,"response_chec\u006b":false,`, `duplicate or noncanonical replay profile field "response_check"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			profile := strings.Replace(validReplayConfig(), `"replay":{`, tc.replacement, 1)
			if _, err := Decode(strings.NewReader(profile)); err == nil || !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("expected %q, got %v", tc.wantError, err)
			}
		})
	}
}

func TestReplayProfileRejectsLiveFieldsAndSchedules(t *testing.T) {
	base := validReplayConfig()
	for name, profile := range map[string]string{
		"model":                    strings.Replace(base, `"replay":`, `"model":{},"replay":`, 1),
		"harness":                  strings.Replace(base, `"replay":`, `"harness":{},"replay":`, 1),
		"runtime":                  strings.Replace(base, `"replay":`, `"runtime":{},"replay":`, 1),
		"missing model and replay": strings.Replace(base, `"replay":{"source":"source-run/task-001","deployment":{"backend":"docker"}},`, "", 1),
		"empty loop field":         strings.Replace(base, `"benchmark":`, `"execution":{"loop_duration":""},"benchmark":`, 1),
		"empty arrivals field":     strings.Replace(base, `"benchmark":`, `"execution":{"arrivals_file":""},"benchmark":`, 1),
		"zero arrival rate field":  strings.Replace(base, `"benchmark":`, `"execution":{"arrival_rate_per_min":0},"benchmark":`, 1),
		"missing deployment":       strings.Replace(base, `,"deployment":{"backend":"docker"}`, "", 1),
		"null replay":              strings.Replace(base, `"replay":{"source":"source-run/task-001","deployment":{"backend":"docker"}}`, `"replay":null`, 1),
		"loop":                     strings.Replace(base, `"benchmark":`, `"execution":{"loop_duration":"1m"},"benchmark":`, 1),
		"arrivals file":            strings.Replace(base, `"benchmark":`, `"execution":{"arrivals_file":"arrivals.json"},"benchmark":`, 1),
		"arrival rate":             strings.Replace(base, `"benchmark":`, `"execution":{"arrival_rate_per_min":1},"benchmark":`, 1),
		"other bridge":             strings.Replace(base, `"hermes-grpc"`, `"hermes-ssh"`, 1),
		"unknown replay field":     strings.Replace(base, `"source":"source-run/task-001"`, `"source":"source-run/task-001","unknown":true`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Decode(strings.NewReader(profile)); err == nil {
				t.Fatal("accepted invalid replay profile")
			}
		})
	}
	if _, err := Decode(strings.NewReader(strings.Replace(validConfig, `"model":`, `"replay":{},"model":`, 1))); err == nil {
		t.Fatal("accepted combined live and replay profile")
	}
}

func TestReplayProfileRejectsMixedCaseAliases(t *testing.T) {
	base := validReplayConfig()
	for name, profile := range map[string]string{
		"mixed-case model":             strings.Replace(base, `"replay":`, `"Model":{},"replay":`, 1),
		"mixed-case replay with model": strings.Replace(base, `"replay":`, `"model":{},"Replay":`, 1),
		"mixed-case harness":           strings.Replace(base, `"replay":`, `"Harness":{},"replay":`, 1),
		"mixed-case runtime":           strings.Replace(base, `"replay":`, `"Runtime":{},"replay":`, 1),
		"mixed-case execution":         strings.Replace(base, `"benchmark":`, `"Execution":{"loop_duration":""},"benchmark":`, 1),
		"mixed-case loop":              strings.Replace(base, `"benchmark":`, `"execution":{"LOOP_DURATION":""},"benchmark":`, 1),
		"mixed-case arrivals":          strings.Replace(base, `"benchmark":`, `"execution":{"ARRIVALS_FILE":""},"benchmark":`, 1),
		"mixed-case arrival rate":      strings.Replace(base, `"benchmark":`, `"execution":{"ARRIVAL_RATE_PER_MIN":0},"benchmark":`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Decode(strings.NewReader(profile)); err == nil {
				t.Fatal("accepted mixed-case alias in replay profile")
			}
		})
	}
	live := strings.Replace(validConfig, `"model":`, `"Model":`, 1)
	if _, err := Decode(strings.NewReader(live)); err != nil {
		t.Fatalf("existing live model alias rejected: %v", err)
	}
}

func TestLoadResolvesReplaySourceFromProfileDirectory(t *testing.T) {
	root := t.TempDir()
	profile := filepath.Join(root, "profiles", "replay.json")
	if err := os.MkdirAll(filepath.Dir(profile), 0o700); err != nil {
		t.Fatal(err)
	}
	input := strings.Replace(validReplayConfig(), `"versions_file":"../configs/versions.json"`, `"versions_file":"versions.json"`, 1)
	if err := os.WriteFile(profile, []byte(input), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(profile), "versions.json"), []byte(validVersions), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(profile)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(filepath.Dir(profile), "source-run", "task-001")
	if cfg.Replay.Source != want {
		t.Fatalf("source = %q, want %q", cfg.Replay.Source, want)
	}
}

func TestNormalizedRuntimeSchema(t *testing.T) {
	cfg, err := Decode(strings.NewReader(validConfig))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Runtime.Backend != "deepseek" || cfg.Runtime.Mode != "external" || cfg.Model.ID != "fake" || cfg.CoreModel().Provider != "deepseek" || cfg.Execution.Concurrency != 1 {
		t.Fatalf("config = %#v", cfg)
	}
	if cfg.Harness.Mode != "agent" {
		t.Fatalf("harness mode = %q, want agent", cfg.Harness.Mode)
	}
	managed := strings.Replace(validConfig, `"runtime":{"backend":"deepseek","mode":"external"}`, `"runtime":{"backend":"sglang","mode":"managed","config":{"file":"native.yaml","executable":"python3","startup_timeout":"15m","stop_timeout":"1m"}}`, 1)
	managed = strings.Replace(managed, `"id":"fake","base_url":"http://127.0.0.1:8080"`, `"id":"Qwen/Qwen3-8B","base_url":"http://host:30000/v1"`, 1)
	cfg, err = Decode(strings.NewReader(managed))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Runtime.Config.StartupTimeout != 15*time.Minute || cfg.Runtime.Config.StopTimeout != time.Minute {
		t.Fatalf("runtime = %#v", cfg.Runtime)
	}
	external := strings.Replace(managed, `"mode":"managed","config":{"file":"native.yaml","executable":"python3","startup_timeout":"15m","stop_timeout":"1m"}`, `"mode":"external","config":{"file":"native.yaml"}`, 1)
	if _, err := Decode(strings.NewReader(external)); err != nil {
		t.Fatal(err)
	}
	external = strings.Replace(external, `,"config":{"file":"native.yaml"}`, "", 1)
	if _, err := Decode(strings.NewReader(external)); err != nil {
		t.Fatalf("external SGLang without native config: %v", err)
	}
}

func TestRealtimeHarnessConfigValidationAndResolution(t *testing.T) {
	realtime := strings.Replace(validConfig, `"harness":{"type":"openclaw"}`, `"harness":{"type":"openclaw","mode":"realtime","realtime":{"tts":{"provider":"openai","model":"gpt-4o-mini-tts","voice":"alloy","timeout":"2s","speed":1.1},"chunk_duration":"25ms","listen_duration":"3s","quiet_duration":"250ms","agent_wait_duration":"2s","tool_call_timeout":"1s","trailing_silence_ms":300,"voice":"alloy","reasoning_effort":"low","include_events":true}}`, 1)
	cfg, err := Decode(strings.NewReader(realtime))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Harness.Mode != "realtime" || cfg.Harness.Realtime.ChunkDuration != 25*time.Millisecond || cfg.Harness.Realtime.ListenDuration != 3*time.Second || cfg.Harness.Realtime.TrailingSilenceMillis != 300 || !cfg.Harness.Realtime.IncludeEvents || cfg.Harness.Realtime.TTS.APIKeyEnv != "OPENAI_API_KEY" || cfg.Harness.Realtime.TTS.Timeout != 2*time.Second {
		t.Fatalf("harness realtime = %#v", cfg.Harness)
	}
	transcribe := strings.Replace(validConfig, `"harness":{"type":"openclaw"}`, `"harness":{"type":"openclaw","mode":"voice-transcribe","voice_transcribe":{"tts":{"provider":"openai","model":"gpt-4o-mini-tts","voice":"alloy","timeout":"2s","speed":1.1},"chunk_duration":"25ms","listen_duration":"3s","quiet_duration":"250ms","agent_wait_duration":"2s","tool_call_timeout":"1s","trailing_silence_ms":300,"voice":"alloy","reasoning_effort":"low","include_events":true}}`, 1)
	if cfg, err := Decode(strings.NewReader(transcribe)); err != nil || cfg.Harness.Mode != "voice-transcribe" || cfg.Harness.VoiceTranscribe.ChunkDuration != 25*time.Millisecond || cfg.Harness.VoiceTranscribe.TTS.Timeout != 2*time.Second {
		t.Fatalf("decode OpenClaw voice-transcribe = %#v, %v", cfg.Harness, err)
	}

	for name, input := range map[string]string{
		"bad mode":                  strings.Replace(validConfig, `"harness":{"type":"openclaw"}`, `"harness":{"type":"openclaw","mode":"other"}`, 1),
		"agent realtime":            strings.Replace(validConfig, `"harness":{"type":"openclaw"}`, `"harness":{"type":"openclaw","mode":"agent","realtime":{"audio_path":"audio.wav"}}`, 1),
		"audio path":                strings.Replace(realtime, `"tts":{"provider":"openai","model":"gpt-4o-mini-tts","voice":"alloy","timeout":"2s","speed":1.1}`, `"audio_path":"audio.wav","tts":{"provider":"openai","model":"gpt-4o-mini-tts","voice":"alloy","timeout":"2s","speed":1.1}`, 1),
		"bad duration":              strings.Replace(realtime, `"chunk_duration":"25ms"`, `"chunk_duration":"0s"`, 1),
		"bad silence":               strings.Replace(realtime, `"trailing_silence_ms":300`, `"trailing_silence_ms":-1`, 1),
		"bad tts":                   strings.Replace(realtime, `"provider":"openai"`, `"provider":"elevenlabs"`, 1),
		"transcribe realtime block": strings.Replace(realtime, `"mode":"realtime"`, `"mode":"voice-transcribe"`, 1),
		"openclaw transcribe stt":   strings.Replace(transcribe, `"include_events":true`, `"include_events":true,"stt":{"provider":"openai"}`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Decode(strings.NewReader(input)); err == nil {
				t.Fatal("expected rejection")
			}
		})
	}
}

func TestHermesVoiceTranscribeConfigValidationAndResolution(t *testing.T) {
	voice := strings.Replace(validConfig, `"harness":{"type":"openclaw"}`, `"harness":{"type":"hermes","mode":"voice-transcribe","voice_transcribe":{"tts":{"provider":"openai","model":"gpt-4o-mini-tts","voice":"alloy","timeout":"2s","speed":1.1},"stt":{"provider":"openai","model":"gpt-4o-mini-transcribe","language":"en","timeout":"3s"}}}`, 1)
	voice = strings.Replace(voice, `"bridge":{"type":"openclaw-ssh"}`, `"bridge":{"type":"hermes-ssh"}`, 1)
	cfg, err := Decode(strings.NewReader(voice))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Harness.Mode != "voice-transcribe" || cfg.Harness.VoiceTranscribe.TTS.APIKeyEnv != "OPENAI_API_KEY" || cfg.Harness.VoiceTranscribe.TTS.Timeout != 2*time.Second || cfg.Harness.VoiceTranscribe.STT.Timeout != 3*time.Second || cfg.Harness.VoiceTranscribe.STT.Language != "en" {
		t.Fatalf("harness voice_transcribe = %#v", cfg.Harness.VoiceTranscribe)
	}

	localSTT := strings.Replace(voice, `"provider":"openai","model":"gpt-4o-mini-transcribe","language":"en"`, `"provider":"local","language":"en"`, 1)
	cfg, err = Decode(strings.NewReader(localSTT))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Harness.VoiceTranscribe.STT.Model != "base" {
		t.Fatalf("local stt model = %q, want base", cfg.Harness.VoiceTranscribe.STT.Model)
	}

	for name, input := range map[string]string{
		"agent voice": func() string {
			input := strings.Replace(validConfig, `"harness":{"type":"openclaw"}`, `"harness":{"type":"hermes","mode":"agent","voice_transcribe":{"tts":{"provider":"openai","model":"gpt-4o-mini-tts","voice":"alloy"},"stt":{"provider":"openai"}}}`, 1)
			return strings.Replace(input, `"bridge":{"type":"openclaw-ssh"}`, `"bridge":{"type":"hermes-ssh"}`, 1)
		}(),
		"realtime voice": strings.Replace(voice, `"mode":"voice-transcribe","voice_transcribe"`, `"mode":"realtime","voice_transcribe"`, 1),
		"bad stt":        strings.Replace(voice, `"provider":"openai","model":"gpt-4o-mini-transcribe","language":"en"`, `"provider":"bad","model":"gpt-4o-mini-transcribe","language":"en"`, 1),
		"bad timeout":    strings.Replace(voice, `"timeout":"3s"`, `"timeout":"0s"`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Decode(strings.NewReader(input)); err == nil {
				t.Fatal("expected rejection")
			}
		})
	}
}

func TestWebSearchHarnessConfigValidation(t *testing.T) {
	enabled := strings.Replace(validConfig, `"harness":{"type":"openclaw"}`, `"harness":{"type":"openclaw","web_search":{"enabled":true}}`, 1)
	cfg, err := Decode(strings.NewReader(enabled))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Harness.WebSearch.Enabled {
		t.Fatalf("harness web_search = %#v, want enabled", cfg.Harness.WebSearch)
	}

	disabled := strings.Replace(validConfig, `"harness":{"type":"openclaw"}`, `"harness":{"type":"openclaw","web_search":{"enabled":false}}`, 1)
	cfg, err = Decode(strings.NewReader(disabled))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Harness.WebSearch.Enabled {
		t.Fatalf("harness web_search = %#v, want disabled", cfg.Harness.WebSearch)
	}

	nonOpenClaw := strings.Replace(validConfig, `"harness":{"type":"openclaw"}`, `"harness":{"type":"other","web_search":{"enabled":true}}`, 1)
	if _, err := Decode(strings.NewReader(nonOpenClaw)); err == nil {
		t.Fatal("expected rejection of harness.web_search under a non-OpenClaw/Hermes harness type")
	}

	hermes := strings.Replace(validConfig, `"harness":{"type":"openclaw"}`, `"harness":{"type":"hermes","web_search":{"enabled":true}}`, 1)
	hermes = strings.Replace(hermes, `"bridge":{"type":"openclaw-ssh"}`, `"bridge":{"type":"hermes-ssh"}`, 1)
	cfg, err = Decode(strings.NewReader(hermes))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Harness.WebSearch.Enabled {
		t.Fatalf("hermes harness web_search = %#v, want enabled", cfg.Harness.WebSearch)
	}
}

func TestExtractAPIKeyEnvValidation(t *testing.T) {
	hermesBase := strings.Replace(validConfig, `"harness":{"type":"openclaw"}`, `"harness":{"type":"hermes","web_search":{"enabled":true,"extract_api_key_env":"TAVILY_API_KEY"}}`, 1)
	hermesBase = strings.Replace(hermesBase, `"bridge":{"type":"openclaw-ssh"}`, `"bridge":{"type":"hermes-ssh"}`, 1)
	cfg, err := Decode(strings.NewReader(hermesBase))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Harness.WebSearch.ExtractAPIKeyEnv != "TAVILY_API_KEY" {
		t.Fatalf("harness web_search = %#v, want extract_api_key_env set", cfg.Harness.WebSearch)
	}

	notEnabled := strings.Replace(validConfig, `"harness":{"type":"openclaw"}`, `"harness":{"type":"hermes","web_search":{"enabled":false,"extract_api_key_env":"TAVILY_API_KEY"}}`, 1)
	notEnabled = strings.Replace(notEnabled, `"bridge":{"type":"openclaw-ssh"}`, `"bridge":{"type":"hermes-ssh"}`, 1)
	if _, err := Decode(strings.NewReader(notEnabled)); err == nil {
		t.Fatal("expected rejection of extract_api_key_env without web_search.enabled")
	}

	openclawExtract := strings.Replace(validConfig, `"harness":{"type":"openclaw"}`, `"harness":{"type":"openclaw","web_search":{"enabled":true,"extract_api_key_env":"TAVILY_API_KEY"}}`, 1)
	cfg, err = Decode(strings.NewReader(openclawExtract))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Harness.WebSearch.ExtractAPIKeyEnv != "TAVILY_API_KEY" {
		t.Fatalf("openclaw harness web_search = %#v, want extract_api_key_env set", cfg.Harness.WebSearch)
	}

	nonOpenClawNonHermes := strings.Replace(validConfig, `"harness":{"type":"openclaw"}`, `"harness":{"type":"other","web_search":{"enabled":true,"extract_api_key_env":"TAVILY_API_KEY"}}`, 1)
	if _, err := Decode(strings.NewReader(nonOpenClawNonHermes)); err == nil {
		t.Fatal("expected rejection of extract_api_key_env under a non-OpenClaw/Hermes harness type")
	}

	badName := strings.Replace(hermesBase, `"extract_api_key_env":"TAVILY_API_KEY"`, `"extract_api_key_env":"1BAD"`, 1)
	if _, err := Decode(strings.NewReader(badName)); err == nil {
		t.Fatal("expected rejection of an invalid extract_api_key_env name")
	}
}

func TestSubagentsHarnessConfigValidation(t *testing.T) {
	// validConfig's harness is already {"type":"openclaw"} with no subagents
	// block, so leaving it untouched exercises the default.
	cfg, err := Decode(strings.NewReader(validConfig))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Harness.Subagents.Enabled == nil || !*cfg.Harness.Subagents.Enabled {
		t.Fatalf("harness subagents = %#v, want defaulted to enabled", cfg.Harness.Subagents)
	}

	enabled := strings.Replace(validConfig, `"harness":{"type":"openclaw"}`, `"harness":{"type":"openclaw","subagents":{"enabled":true}}`, 1)
	cfg, err = Decode(strings.NewReader(enabled))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Harness.Subagents.Enabled == nil || !*cfg.Harness.Subagents.Enabled {
		t.Fatalf("harness subagents = %#v, want enabled", cfg.Harness.Subagents)
	}

	disabled := strings.Replace(validConfig, `"harness":{"type":"openclaw"}`, `"harness":{"type":"openclaw","subagents":{"enabled":false}}`, 1)
	cfg, err = Decode(strings.NewReader(disabled))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Harness.Subagents.Enabled == nil || *cfg.Harness.Subagents.Enabled {
		t.Fatalf("harness subagents = %#v, want disabled", cfg.Harness.Subagents)
	}

	nonOpenClaw := strings.Replace(validConfig, `"harness":{"type":"openclaw"}`, `"harness":{"type":"other","subagents":{"enabled":true}}`, 1)
	if _, err := Decode(strings.NewReader(nonOpenClaw)); err == nil {
		t.Fatal("expected rejection of harness.subagents under a non-OpenClaw harness type")
	}

	nonOpenClawDisabled := strings.Replace(validConfig, `"harness":{"type":"openclaw"}`, `"harness":{"type":"other","subagents":{"enabled":false}}`, 1)
	if _, err := Decode(strings.NewReader(nonOpenClawDisabled)); err == nil {
		t.Fatal("expected rejection of an explicit harness.subagents.enabled:false under a non-OpenClaw/Hermes harness type")
	}

	hermesDisabled := strings.Replace(validConfig, `"harness":{"type":"openclaw"}`, `"harness":{"type":"hermes","subagents":{"enabled":false}}`, 1)
	cfg, err = Decode(strings.NewReader(hermesDisabled))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Harness.Subagents.Enabled == nil || *cfg.Harness.Subagents.Enabled {
		t.Fatalf("harness subagents = %#v, want disabled", cfg.Harness.Subagents)
	}

	hermesDefault := strings.Replace(validConfig, `"harness":{"type":"openclaw"}`, `"harness":{"type":"hermes"}`, 1)
	cfg, err = Decode(strings.NewReader(hermesDefault))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Harness.Subagents.Enabled == nil || !*cfg.Harness.Subagents.Enabled {
		t.Fatalf("harness subagents = %#v, want defaulted to enabled under Hermes", cfg.Harness.Subagents)
	}
}

func TestSubagentsMaxConcurrentValidation(t *testing.T) {
	openclawLimited := strings.Replace(validConfig, `"harness":{"type":"openclaw"}`, `"harness":{"type":"openclaw","subagents":{"max_concurrent":2}}`, 1)
	cfg, err := Decode(strings.NewReader(openclawLimited))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Harness.Subagents.MaxConcurrent != 2 {
		t.Fatalf("harness.subagents.max_concurrent = %d, want 2", cfg.Harness.Subagents.MaxConcurrent)
	}

	hermesLimited := strings.Replace(validConfig, `"harness":{"type":"openclaw"}`, `"harness":{"type":"hermes","subagents":{"max_concurrent":4}}`, 1)
	cfg, err = Decode(strings.NewReader(hermesLimited))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Harness.Subagents.MaxConcurrent != 4 {
		t.Fatalf("harness.subagents.max_concurrent = %d, want 4", cfg.Harness.Subagents.MaxConcurrent)
	}

	nonOpenClawLimited := strings.Replace(validConfig, `"harness":{"type":"openclaw"}`, `"harness":{"type":"other","subagents":{"max_concurrent":2}}`, 1)
	if _, err := Decode(strings.NewReader(nonOpenClawLimited)); err == nil {
		t.Fatal("expected rejection of harness.subagents.max_concurrent under a non-OpenClaw/Hermes harness type")
	}

	negative := strings.Replace(validConfig, `"harness":{"type":"openclaw"}`, `"harness":{"type":"openclaw","subagents":{"max_concurrent":-1}}`, 1)
	if _, err := Decode(strings.NewReader(negative)); err == nil {
		t.Fatal("expected rejection of a negative harness.subagents.max_concurrent")
	}
}

func TestRejectsLegacyRuntimeFields(t *testing.T) {
	cases := map[string]string{
		"sglang_file":    strings.Replace(validConfig, `"versions_file":"../configs/versions.json",`, `"versions_file":"../configs/versions.json","sglang_file":"native.yaml",`, 1),
		"model_runtime":  strings.Replace(validConfig, `"runtime":`, `"model_runtime":{"mode":"external"},"runtime":`, 1),
		"model.provider": strings.Replace(validConfig, `"model":{"id":`, `"model":{"provider":"deepseek","id":`, 1),
		"model.model":    strings.Replace(validConfig, `"model":{"id":"fake",`, `"model":{"id":"fake","model":"fake",`, 1),
		"secret":         strings.Replace(validConfig, `"api_key_env":"DEEPSEEK_API_KEY"`, `"api_key_env":"DEEPSEEK_API_KEY","api_key":"secret"`, 1),
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Decode(strings.NewReader(input)); err == nil {
				t.Fatal("expected rejection")
			}
		})
	}
}

func TestRuntimeCombinationValidation(t *testing.T) {
	managed := strings.Replace(validConfig, `"runtime":{"backend":"deepseek","mode":"external"}`, `"runtime":{"backend":"sglang","mode":"managed","config":{"file":"native.yaml","executable":"python3","startup_timeout":"15m","stop_timeout":"1m"}}`, 1)
	managed = strings.Replace(managed, `"id":"fake","base_url":"http://127.0.0.1:8080"`, `"id":"Qwen/Qwen3-8B","base_url":"http://host:30000/v1"`, 1)
	invalid := []string{
		strings.Replace(validConfig, `"mode":"external"`, `"mode":"managed"`, 1),
		strings.Replace(validConfig, `"backend":"deepseek"`, `"backend":"other"`, 1),
		strings.Replace(validConfig, `"mode":"external"`, `"mode":"other"`, 1),
		strings.Replace(managed, `"executable":"python3"`, `"executable":""`, 1),
		strings.Replace(managed, `"file":"native.yaml"`, `"file":""`, 1),
		strings.Replace(managed, `"startup_timeout":"15m"`, `"startup_timeout":"0s"`, 1),
		strings.Replace(managed, `"stop_timeout":"1m"`, `"stop_timeout":"bad"`, 1),
	}
	for i, input := range invalid {
		if _, err := Decode(strings.NewReader(input)); err == nil {
			t.Fatalf("accepted invalid case %d", i)
		}
	}
}

func TestDecodeExecutionAndURLValidation(t *testing.T) {
	cfg, err := Decode(strings.NewReader(strings.Replace(validConfig, `"benchmark":`, `"execution":{"concurrency":5,"loop_duration":"250ms"},"benchmark":`, 1)))
	if err != nil || cfg.Execution.Concurrency != 5 || cfg.Execution.Loop != 250*time.Millisecond {
		t.Fatalf("execution=%#v err=%v", cfg.Execution, err)
	}
	sglang := strings.Replace(validConfig, `"runtime":{"backend":"deepseek","mode":"external"}`, `"runtime":{"backend":"sglang","mode":"external","config":{"file":"native.yaml"}}`, 1)
	sglang = strings.Replace(sglang, `http://127.0.0.1:8080`, `https://host:30000/v1/`, 1)
	cfg, err = Decode(strings.NewReader(sglang))
	if err != nil || cfg.Model.BaseURL != "https://host:30000/v1" {
		t.Fatalf("url=%q err=%v", cfg.Model.BaseURL, err)
	}
	for _, bad := range []string{"http://host/v1/v1", "http://host/v1?", "http://host/v%31"} {
		if _, err := Decode(strings.NewReader(strings.Replace(sglang, `https://host:30000/v1/`, bad, 1))); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}

const validDeepResearchBenchConfig = `{
  "name":"test-run","versions_file":"../configs/versions.json",
  "benchmark":{"type":"deepresearchbench","root":".cache/drb","tasks":["1"],"environment":{"image":"aries/drb:latest","workdir":"/workspace"},
    "judge":{"provider":"openai","base_url":"https://api.openai.com/v1","id":"gpt-4.1","api_key_env":"OPENAI_API_KEY"}},
  "harness":{"type":"openclaw"},"sandbox":{"type":"docker"},"bridge":{"type":"openclaw-ssh"},
  "runtime":{"backend":"deepseek","mode":"external"},
  "model":{"id":"fake","base_url":"http://127.0.0.1:8080","api_key_env":"DEEPSEEK_API_KEY"}
}`

const noJudgeDeepResearchBenchConfig = `{
  "name":"test-run","versions_file":"../configs/versions.json",
  "benchmark":{"type":"deepresearchbench","root":".cache/drb","tasks":["1"],"environment":{"image":"aries/drb:latest","workdir":"/workspace"}},
  "harness":{"type":"openclaw"},"sandbox":{"type":"docker"},"bridge":{"type":"openclaw-ssh"},
  "runtime":{"backend":"deepseek","mode":"external"},
  "model":{"id":"fake","base_url":"http://127.0.0.1:8080","api_key_env":"DEEPSEEK_API_KEY"}
}`

const validDeepResearchBenchWithFactConfig = `{
  "name":"test-run","versions_file":"../configs/versions.json",
  "benchmark":{"type":"deepresearchbench","root":".cache/drb","tasks":["1"],"environment":{"image":"aries/drb:latest","workdir":"/workspace"},
    "judge":{"provider":"openai","base_url":"https://api.openai.com/v1","id":"gpt-4.1","api_key_env":"OPENAI_API_KEY"},
    "fact":{"provider":"openai","base_url":"https://api.openai.com/v1","model":"gpt-4.1-mini","api_key_env":"OPENAI_API_KEY","jina_api_key_env":"JINA_API_KEY"}},
  "harness":{"type":"openclaw"},"sandbox":{"type":"docker"},"bridge":{"type":"openclaw-ssh"},
  "runtime":{"backend":"deepseek","mode":"external"},
  "model":{"id":"fake","base_url":"http://127.0.0.1:8080","api_key_env":"DEEPSEEK_API_KEY"}
}`

const factOnlyJinaKeyDeepResearchBenchConfig = `{
  "name":"test-run","versions_file":"../configs/versions.json",
  "benchmark":{"type":"deepresearchbench","root":".cache/drb","tasks":["1"],"environment":{"image":"aries/drb:latest","workdir":"/workspace"},
    "fact":{"jina_api_key_env":"JINA_API_KEY"}},
  "harness":{"type":"openclaw"},"sandbox":{"type":"docker"},"bridge":{"type":"openclaw-ssh"},
  "runtime":{"backend":"deepseek","mode":"external"},
  "model":{"id":"fake","base_url":"http://127.0.0.1:8080","api_key_env":"DEEPSEEK_API_KEY"}
}`

func TestDeepResearchBenchRequiresEnvironmentAndValidatesJudgeWhenPresent(t *testing.T) {
	if _, err := Decode(strings.NewReader(validDeepResearchBenchConfig)); err != nil {
		t.Fatal(err)
	}
	if _, err := Decode(strings.NewReader(noJudgeDeepResearchBenchConfig)); err != nil {
		t.Fatalf("config without judge (defaults to model) rejected: %v", err)
	}
	cases := map[string]string{
		"no environment":       strings.Replace(validDeepResearchBenchConfig, `,"environment":{"image":"aries/drb:latest","workdir":"/workspace"}`, ``, 1),
		"empty image":          strings.Replace(validDeepResearchBenchConfig, `"image":"aries/drb:latest"`, `"image":""`, 1),
		"empty judge provider": strings.Replace(validDeepResearchBenchConfig, `"provider":"openai"`, `"provider":""`, 1),
		"bad judge base_url":   strings.Replace(validDeepResearchBenchConfig, `"base_url":"https://api.openai.com/v1"`, `"base_url":"not-a-url"`, 1),
		"empty judge model":    strings.Replace(validDeepResearchBenchConfig, `"id":"gpt-4.1"`, `"id":""`, 1),
		"bad judge env name":   strings.Replace(validDeepResearchBenchConfig, `"api_key_env":"OPENAI_API_KEY"`, `"api_key_env":"lower-case"`, 1),
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Decode(strings.NewReader(input)); err == nil {
				t.Fatal("expected rejection")
			}
		})
	}
}

func TestJudgeDisabledValidation(t *testing.T) {
	judgeDisabled := strings.Replace(validDeepResearchBenchConfig, `"judge":{"provider":"openai","base_url":"https://api.openai.com/v1","id":"gpt-4.1","api_key_env":"OPENAI_API_KEY"}`, `"judge":{"enabled":false}`, 1)
	if _, err := Decode(strings.NewReader(judgeDisabled)); err != nil {
		t.Fatalf("judge.enabled:false alone rejected: %v", err)
	}

	judgeDisabledWithFields := strings.Replace(validDeepResearchBenchConfig, `"judge":{"provider":"openai"`, `"judge":{"enabled":false,"provider":"openai"`, 1)
	if _, err := Decode(strings.NewReader(judgeDisabledWithFields)); err == nil {
		t.Fatal("expected rejection of judge model fields set alongside judge.enabled:false")
	}

	// judge.enabled:false must not be rejected just because a fact block is
	// also configured: each block validates independently, and whether FACT
	// actually runs when the judge is disabled is a deepresearchbench.New
	// concern, not a config-validation one.
	judgeDisabledWithFact := strings.Replace(validDeepResearchBenchWithFactConfig, `"judge":{"provider":"openai","base_url":"https://api.openai.com/v1","id":"gpt-4.1","api_key_env":"OPENAI_API_KEY"}`, `"judge":{"enabled":false}`, 1)
	if _, err := Decode(strings.NewReader(judgeDisabledWithFact)); err != nil {
		t.Fatalf("judge.enabled:false alongside a fact block rejected: %v", err)
	}
}

const validSweatlasqaConfig = `{
  "name":"test-run","versions_file":"../configs/versions.json",
  "benchmark":{"type":"sweatlasqa","root":".cache/swe-atlas-qa","tasks":["task-1"],
    "judge":{"provider":"deepseek","base_url":"https://api.deepseek.com","id":"deepseek-v4-flash","api_key_env":"DEEPSEEK_API_KEY"}},
  "harness":{"type":"openclaw"},"sandbox":{"type":"docker"},"bridge":{"type":"openclaw-ssh"},
  "runtime":{"backend":"deepseek","mode":"external"},
  "model":{"id":"fake","base_url":"http://127.0.0.1:8080","api_key_env":"DEEPSEEK_API_KEY"}
}`

func TestSweatlasqaJudgeDisabledValidation(t *testing.T) {
	if _, err := Decode(strings.NewReader(validSweatlasqaConfig)); err != nil {
		t.Fatal(err)
	}

	judgeDisabled := strings.Replace(validSweatlasqaConfig, `"judge":{"provider":"deepseek","base_url":"https://api.deepseek.com","id":"deepseek-v4-flash","api_key_env":"DEEPSEEK_API_KEY"}`, `"judge":{"enabled":false}`, 1)
	if _, err := Decode(strings.NewReader(judgeDisabled)); err != nil {
		t.Fatalf("judge.enabled:false alone rejected: %v", err)
	}

	judgeDisabledWithFields := strings.Replace(validSweatlasqaConfig, `"judge":{"provider":"deepseek"`, `"judge":{"enabled":false,"provider":"deepseek"`, 1)
	if _, err := Decode(strings.NewReader(judgeDisabledWithFields)); err == nil {
		t.Fatal("expected rejection of judge model fields set alongside judge.enabled:false")
	}

	missingJudge := strings.Replace(validSweatlasqaConfig, ",\n    \"judge\":{\"provider\":\"deepseek\",\"base_url\":\"https://api.deepseek.com\",\"id\":\"deepseek-v4-flash\",\"api_key_env\":\"DEEPSEEK_API_KEY\"}", ``, 1)
	if _, err := Decode(strings.NewReader(missingJudge)); err == nil {
		t.Fatal("expected rejection of a missing judge block for sweatlasqa")
	}

	withEnvironment := strings.Replace(validSweatlasqaConfig, `"root":".cache/swe-atlas-qa","tasks":["task-1"],`, `"root":".cache/swe-atlas-qa","tasks":["task-1"],"environment":{"image":"x"},`, 1)
	if _, err := Decode(strings.NewReader(withEnvironment)); err == nil {
		t.Fatal("expected rejection of benchmark.environment for sweatlasqa")
	}

	withFact := strings.Replace(validSweatlasqaConfig, `"root":".cache/swe-atlas-qa","tasks":["task-1"],`, `"root":".cache/swe-atlas-qa","tasks":["task-1"],"fact":{},`, 1)
	if _, err := Decode(strings.NewReader(withFact)); err == nil {
		t.Fatal("expected rejection of benchmark.fact for sweatlasqa")
	}
}

func TestSweatlasqaVersionsRequireRepositoryPin(t *testing.T) {
	missingRepositoryURL := strings.Replace(validVersions, `"sweatlasqa":{"repository_url":"https://example.invalid/swe-atlas.git","revision":"1111111111111111111111111111111111111111"}`, `"sweatlasqa":{"revision":"1111111111111111111111111111111111111111"}`, 1)
	if _, err := DecodeVersions(strings.NewReader(missingRepositoryURL)); err == nil {
		t.Fatal("expected rejection of a missing sweatlasqa.repository_url")
	}

	missingRevision := strings.Replace(validVersions, `"sweatlasqa":{"repository_url":"https://example.invalid/swe-atlas.git","revision":"1111111111111111111111111111111111111111"}`, `"sweatlasqa":{"repository_url":"https://example.invalid/swe-atlas.git"}`, 1)
	if _, err := DecodeVersions(strings.NewReader(missingRevision)); err == nil {
		t.Fatal("expected rejection of a missing sweatlasqa.revision")
	}
}

func TestTerminalBench2RejectsEnvironmentAndJudge(t *testing.T) {
	cases := map[string]struct {
		input   string
		wantErr string
	}{
		"environment set": {
			input:   strings.Replace(validConfig, `"benchmark":{"type":"terminalbench2","root":".cache/tb2","tasks":["fix-git"]}`, `"benchmark":{"type":"terminalbench2","root":".cache/tb2","tasks":["fix-git"],"environment":{"image":"x"}}`, 1),
			wantErr: "environment",
		},
		"judge set": {
			input:   strings.Replace(validConfig, `"benchmark":{"type":"terminalbench2","root":".cache/tb2","tasks":["fix-git"]}`, `"benchmark":{"type":"terminalbench2","root":".cache/tb2","tasks":["fix-git"],"judge":{"provider":"openai","base_url":"https://api.openai.com/v1","id":"gpt-4.1","api_key_env":"OPENAI_API_KEY"}}`, 1),
			wantErr: "judge must not be set for terminalbench2",
		},
		"judge disabled": {
			input:   strings.Replace(validConfig, `"benchmark":{"type":"terminalbench2","root":".cache/tb2","tasks":["fix-git"]}`, `"benchmark":{"type":"terminalbench2","root":".cache/tb2","tasks":["fix-git"],"judge":{"enabled":false}}`, 1),
			wantErr: "judge must not be set for terminalbench2",
		},
		"fact set": {
			input:   strings.Replace(validConfig, `"benchmark":{"type":"terminalbench2","root":".cache/tb2","tasks":["fix-git"]}`, `"benchmark":{"type":"terminalbench2","root":".cache/tb2","tasks":["fix-git"],"fact":{"provider":"openai","base_url":"https://api.openai.com/v1","model":"gpt-4.1-mini","api_key_env":"OPENAI_API_KEY","jina_api_key_env":"JINA_API_KEY"}}`, 1),
			wantErr: "fact must not be set for terminalbench2",
		},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Decode(strings.NewReader(testCase.input))
			if err == nil {
				t.Fatal("expected rejection")
			}
			if !strings.Contains(err.Error(), testCase.wantErr) {
				t.Fatalf("error = %q, want it to contain %q", err.Error(), testCase.wantErr)
			}
		})
	}
}

func TestSWEbenchProRejectsUnrelatedBenchmarkBlocks(t *testing.T) {
	base := strings.Replace(validConfig, `"type":"terminalbench2"`, `"type":"swebenchpro"`, 1)
	for name, testCase := range map[string]struct {
		block   string
		wantErr string
	}{
		"environment": {block: `,"environment":{"image":"x"}`, wantErr: "benchmark.environment must not be set for swebenchpro"},
		"judge":       {block: `,"judge":{"enabled":false}`, wantErr: "judge must not be set for swebenchpro"},
		"fact":        {block: `,"fact":{"jina_api_key_env":"JINA_API_KEY"}`, wantErr: "fact must not be set for swebenchpro"},
	} {
		t.Run(name, func(t *testing.T) {
			input := strings.Replace(base, `"tasks":["fix-git"]}`, `"tasks":["fix-git"]`+testCase.block+`}`, 1)
			_, err := Decode(strings.NewReader(input))
			if err == nil || !strings.Contains(err.Error(), testCase.wantErr) {
				t.Fatalf("error = %v, want it to contain %q", err, testCase.wantErr)
			}
		})
	}
	if _, err := Decode(strings.NewReader(base)); err != nil {
		t.Fatalf("valid swebenchpro config rejected: %v", err)
	}
}

func TestDeepResearchBenchFactIsOptionalButValidatedWhenPresent(t *testing.T) {
	if _, err := Decode(strings.NewReader(validDeepResearchBenchWithFactConfig)); err != nil {
		t.Fatalf("valid fact config rejected: %v", err)
	}
	// Omitting fact entirely (validDeepResearchBenchConfig) must still decode.
	if _, err := Decode(strings.NewReader(validDeepResearchBenchConfig)); err != nil {
		t.Fatalf("config without fact rejected: %v", err)
	}
	// A fact block with only jina_api_key_env (model fields all omitted,
	// defaulting to the profile's main model) must also decode.
	if _, err := Decode(strings.NewReader(factOnlyJinaKeyDeepResearchBenchConfig)); err != nil {
		t.Fatalf("fact config with only jina key rejected: %v", err)
	}
	cases := map[string]string{
		"empty fact provider":                strings.Replace(validDeepResearchBenchWithFactConfig, `"fact":{"provider":"openai"`, `"fact":{"provider":""`, 1),
		"bad fact base_url":                  strings.Replace(validDeepResearchBenchWithFactConfig, `"fact":{"provider":"openai","base_url":"https://api.openai.com/v1"`, `"fact":{"provider":"openai","base_url":"not-a-url"`, 1),
		"empty fact model":                   strings.Replace(validDeepResearchBenchWithFactConfig, `"model":"gpt-4.1-mini"`, `"model":""`, 1),
		"bad fact env name":                  strings.Replace(validDeepResearchBenchWithFactConfig, `"api_key_env":"OPENAI_API_KEY","jina_api_key_env"`, `"api_key_env":"lower-case","jina_api_key_env"`, 1),
		"bad jina env name":                  strings.Replace(validDeepResearchBenchWithFactConfig, `"jina_api_key_env":"JINA_API_KEY"`, `"jina_api_key_env":"lower-case"`, 1),
		"partial fact model (provider only)": strings.Replace(factOnlyJinaKeyDeepResearchBenchConfig, `"fact":{"jina_api_key_env":"JINA_API_KEY"}`, `"fact":{"provider":"openai","jina_api_key_env":"JINA_API_KEY"}`, 1),
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Decode(strings.NewReader(input)); err == nil {
				t.Fatal("expected rejection")
			}
		})
	}
}

func TestLoadResolvesRuntimeConfigAndVersions(t *testing.T) {
	root := t.TempDir()
	profiles := filepath.Join(root, "profiles")
	configs := filepath.Join(root, "configs")
	if err := os.MkdirAll(profiles, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(configs, 0755); err != nil {
		t.Fatal(err)
	}
	profile := strings.Replace(validConfig, `"runtime":{"backend":"deepseek","mode":"external"}`, `"runtime":{"backend":"sglang","mode":"external","config":{"file":"../configs/native.yaml"}}`, 1)
	profile = strings.Replace(profile, `http://127.0.0.1:8080`, `http://host:30000/v1`, 1)
	if err := os.WriteFile(filepath.Join(profiles, "profile.json"), []byte(profile), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(configs, "versions.json"), []byte(validVersions), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(filepath.Join(profiles, "profile.json"))
	if err != nil {
		t.Fatal(err)
	}
	want, _ := filepath.Abs(filepath.Join(configs, "native.yaml"))
	if cfg.Runtime.Config.ResolvedFile != want || cfg.Versions.OpenClaw.Image == "" {
		t.Fatalf("cfg=%#v", cfg)
	}
}

func TestCheckedInProfilesLoad(t *testing.T) {
	root := filepath.Join("..", "..", "profiles")
	var paths []string
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() && filepath.Ext(path) == ".json" {
			paths = append(paths, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	if len(paths) == 0 {
		t.Fatalf("profiles=%v", paths)
	}
	for _, path := range paths {
		t.Run(strings.TrimPrefix(path, root+string(filepath.Separator)), func(t *testing.T) {
			// Resource override documents accompany the experiment profiles and
			// use their own schema rather than the experiment schema.
			if strings.HasSuffix(path, "-overrides.json") {
				if _, err := LoadRuntimeOverrides(path); err != nil {
					t.Fatal(err)
				}
				return
			}
			cfg, err := Load(path)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(path, "realtime") {
				if cfg.Harness.Mode != "realtime" || cfg.Harness.Realtime.TTS.APIKeyEnv != "OPENAI_API_KEY" || cfg.Harness.Realtime.ChunkDuration != 50*time.Millisecond {
					t.Fatalf("%s realtime harness: %#v", path, cfg.Harness)
				}
			}
			if strings.Contains(path, "openclaw") && strings.Contains(path, "voice-transcribe") {
				if cfg.Harness.Type != "openclaw" || cfg.Harness.Mode != "voice-transcribe" || cfg.Harness.VoiceTranscribe.TTS.APIKeyEnv != "OPENAI_API_KEY" || cfg.Harness.VoiceTranscribe.ChunkDuration != 50*time.Millisecond {
					t.Fatalf("%s OpenClaw voice harness: %#v", path, cfg.Harness)
				}
			}
			if strings.Contains(path, "hermes") && strings.Contains(path, "voice-transcribe") {
				if cfg.Harness.Type != "hermes" || cfg.Harness.Mode != "voice-transcribe" || cfg.Harness.VoiceTranscribe.TTS.APIKeyEnv != "OPENAI_API_KEY" || cfg.Harness.VoiceTranscribe.STT.Model != "gpt-4o-mini-transcribe" {
					t.Fatalf("%s voice harness: %#v", path, cfg.Harness)
				}
			}
		})
	}
}

func TestLoadRuntimeOverridesStrictSparseAndChecked(t *testing.T) {
	root := t.TempDir()
	write := func(name, content string) string {
		p := filepath.Join(root, name)
		if err := os.WriteFile(p, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	overrides, err := LoadRuntimeOverrides(write("valid.json", `{"harness_resources":{"cpu":1.25,"memory_mb":1024},"agent_sandbox_resources":{"cpu":2.5,"memory_mb":4096},"agent_timeout_seconds":12.5,"verifier_timeout_floor_seconds":900}`))
	if err != nil {
		t.Fatal(err)
	}
	if overrides.AgentTimeout == nil || *overrides.AgentTimeout != 12500*time.Millisecond {
		t.Fatalf("%#v", overrides)
	}
	if overrides.VerifierTimeoutFloor == nil || *overrides.VerifierTimeoutFloor != 15*time.Minute {
		t.Fatalf("%#v", overrides)
	}
	unlimited, err := LoadRuntimeOverrides(write("unlimited.json", `{"harness_resources":{"cpu":0,"memory_mb":0},"agent_sandbox_resources":{"cpu":0,"memory_mb":0}}`))
	if err != nil || unlimited.HarnessResources.CPU == nil || *unlimited.HarnessResources.CPU != 0 || unlimited.HarnessResources.MemoryMB == nil || *unlimited.HarnessResources.MemoryMB != 0 || unlimited.AgentSandboxResources.CPU == nil || *unlimited.AgentSandboxResources.CPU != 0 || unlimited.AgentSandboxResources.MemoryMB == nil || *unlimited.AgentSandboxResources.MemoryMB != 0 {
		t.Fatalf("unlimited sandbox = %#v, err = %v", unlimited, err)
	}
	sparse, err := LoadRuntimeOverrides(write("sparse.json", `{"agent_timeout_seconds":12.5}`))
	if err != nil || sparse.VerifierTimeoutFloor != nil {
		t.Fatalf("sparse = %#v, err = %v", sparse, err)
	}
	for name, content := range map[string]string{"unknown": `{"future":1}`, "nested": `{"harness_resources":{"future":1}}`, "trailing": `{} {}`, "harness negative": `{"harness_resources":{"cpu":-1}}`, "harness negative memory": `{"harness_resources":{"memory_mb":-1}}`, "sandbox negative": `{"agent_sandbox_resources":{"cpu":-1}}`, "sandbox negative memory": `{"agent_sandbox_resources":{"memory_mb":-1}}`, "overflow": `{"agent_timeout_seconds":1e999}`, "floor zero": `{"verifier_timeout_floor_seconds":0}`, "floor negative": `{"verifier_timeout_floor_seconds":-1}`} {
		if _, err := LoadRuntimeOverrides(write(name+".json", content)); err == nil {
			t.Fatalf("accepted %s", name)
		}
	}
	threshold := math.Exp2(63) / 1e9
	if _, err := LoadRuntimeOverrides(write("threshold.json", fmt.Sprintf(`{"harness_resources":{"cpu":%g}}`, threshold))); err == nil {
		t.Fatal("accepted overflow threshold")
	}
}

func TestLoadRuntimeOverridesNanosecondBoundary(t *testing.T) {
	for _, field := range []string{"agent_timeout_seconds", "verifier_timeout_floor_seconds"} {
		for _, tc := range []struct {
			name    string
			seconds string
			want    time.Duration
		}{
			{name: "sub-nanosecond", seconds: "0.0000000005"},
			{name: "one-nanosecond", seconds: "0.000000001", want: time.Nanosecond},
		} {
			t.Run(field+"/"+tc.name, func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "overrides.json")
				if err := os.WriteFile(path, []byte(fmt.Sprintf(`{"%s":%s}`, field, tc.seconds)), 0600); err != nil {
					t.Fatal(err)
				}
				overrides, err := LoadRuntimeOverrides(path)
				if tc.want == 0 {
					if err == nil || !strings.Contains(err.Error(), field) {
						t.Fatalf("expected %s validation error, got %v", field, err)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				got := overrides.AgentTimeout
				if field == "verifier_timeout_floor_seconds" {
					got = overrides.VerifierTimeoutFloor
				}
				if got == nil || *got != tc.want {
					t.Fatalf("%s = %v, want %v", field, got, tc.want)
				}
			})
		}
	}
}

func TestDecodeVersionsValidatesHermesOTelPluginPin(t *testing.T) {
	const pin = `"otel_plugin":{"repository_url":"https://github.com/briancaffey/hermes-otel","version":"1.19.0","revision":"9a0aed646611023c4d4aec5b7897a72511559956"}`
	withPin := func(block string) string {
		return strings.Replace(validVersions, `"hermes":{"image":"docker.io/nousresearch/hermes-agent:v2026.8.31"}`, `"hermes":{"image":"docker.io/nousresearch/hermes-agent:v2026.8.31",`+block+`}`, 1)
	}
	versions, err := DecodeVersions(strings.NewReader(withPin(pin)))
	if err != nil {
		t.Fatal(err)
	}
	if got := versions.Hermes.OTelPlugin; got.Version != "1.19.0" || got.Revision != "9a0aed646611023c4d4aec5b7897a72511559956" {
		t.Fatalf("otel_plugin = %#v", got)
	}
	for name, block := range map[string]string{
		"short revision":     strings.Replace(pin, "9a0aed646611023c4d4aec5b7897a72511559956", "9a0aed6", 1),
		"http repository":    strings.Replace(pin, "https://", "http://", 1),
		"missing version":    strings.Replace(pin, `"version":"1.19.0",`, ``, 1),
		"tag-unsafe version": strings.Replace(pin, `"1.19.0"`, `"1.19.0+local"`, 1),
	} {
		if _, err := DecodeVersions(strings.NewReader(withPin(block))); err == nil {
			t.Fatalf("%s: invalid otel_plugin pin was accepted", name)
		}
	}
}

// The grpcio pin is a release number, because the image recipe installs
// exactly that release.
func TestDecodeVersionsValidatesHermesGRPCIOPin(t *testing.T) {
	withPin := func(pin string) string {
		return strings.Replace(validVersions, `"hermes":{"image":"docker.io/nousresearch/hermes-agent:v2026.8.31"}`, `"hermes":{"image":"docker.io/nousresearch/hermes-agent:v2026.8.31","grpcio":"`+pin+`"}`, 1)
	}
	versions, err := DecodeVersions(strings.NewReader(withPin("1.81.1")))
	if err != nil {
		t.Fatal(err)
	}
	if versions.Hermes.GRPCIO != "1.81.1" {
		t.Fatalf("grpcio = %q", versions.Hermes.GRPCIO)
	}
	for _, pin := range []string{"1", "1.81.1+local", ">=1.81", "latest"} {
		if _, err := DecodeVersions(strings.NewReader(withPin(pin))); err == nil {
			t.Fatalf("invalid grpcio pin %q was accepted", pin)
		}
	}
}

func TestDecodeVersionsValidation(t *testing.T) {
	if _, err := DecodeVersions(strings.NewReader(validVersions)); err != nil {
		t.Fatal(err)
	}
	cases := []string{strings.Replace(validVersions, `"image":`, `"future":true,"image":`, 1), strings.Replace(validVersions, "2026.7.1", "latest", 1), validVersions + ` {}`}
	for _, input := range cases {
		if _, err := DecodeVersions(strings.NewReader(input)); err == nil {
			t.Fatal("expected rejection")
		}
	}
}

func TestSWEbenchProVersionPinsAreMandatory(t *testing.T) {
	for name, field := range map[string]string{
		"dataset URL":        `"dataset_repository_url":"https://example.invalid/swe-bench-pro-data.git"`,
		"dataset revision":   `"dataset_revision":"1111111111111111111111111111111111111111"`,
		"evaluator URL":      `"evaluator_repository_url":"https://example.invalid/swe-bench-pro-evaluator.git"`,
		"evaluator revision": `"evaluator_revision":"2222222222222222222222222222222222222222"`,
	} {
		t.Run(name, func(t *testing.T) {
			parts := strings.SplitN(field, ":", 2)
			input := strings.Replace(validVersions, field, parts[0]+`:""`, 1)
			if _, err := DecodeVersions(strings.NewReader(input)); err == nil || !strings.Contains(err.Error(), "swebenchpro") {
				t.Fatalf("missing %s: err=%v", field, err)
			}
		})
	}
}

// A catalog written before a harness existed must keep loading, so an absent
// image is only an error for the harness that actually needs it. An image that
// is present is still pin-validated.
func TestVersionsRequireOnlyTheSelectedHarnessImage(t *testing.T) {
	withoutHermes := `{"terminalbench2":{"repository_url":"https://example.invalid/terminal-bench-2.git","revision":"0123456789abcdef0123456789abcdef01234567"},"deepresearchbench":{"repository_url":"https://example.invalid/deep-research-bench.git","revision":"fedcba9876543210fedcba9876543210fedcba98"},"sweatlasqa":{"repository_url":"https://example.invalid/swe-atlas.git","revision":"1111111111111111111111111111111111111111"},"swebenchpro":{"dataset_repository_url":"https://example.invalid/swe-bench-pro-data.git","dataset_revision":"1111111111111111111111111111111111111111","evaluator_repository_url":"https://example.invalid/swe-bench-pro-evaluator.git","evaluator_revision":"2222222222222222222222222222222222222222"},"openclaw":{"image":"ghcr.io/openclaw/openclaw:2026.7.1"}}`
	versions, err := DecodeVersions(strings.NewReader(withoutHermes))
	if err != nil {
		t.Fatalf("catalog without hermes.image was rejected: %v", err)
	}
	if image, err := versions.HarnessImage("openclaw"); err != nil || image != "ghcr.io/openclaw/openclaw:2026.7.1" {
		t.Fatalf("openclaw image = %q, %v", image, err)
	}
	if _, err := versions.HarnessImage("hermes"); err == nil {
		t.Fatal("missing hermes.image was accepted for the hermes harness")
	}
	if _, err := versions.HarnessImage("nope"); err == nil {
		t.Fatal("unknown harness type was accepted")
	}

	full, err := DecodeVersions(strings.NewReader(validVersions))
	if err != nil {
		t.Fatal(err)
	}
	if image, err := full.HarnessImage("hermes"); err != nil || image != "docker.io/nousresearch/hermes-agent:v2026.8.31" {
		t.Fatalf("hermes image = %q, %v", image, err)
	}
	unpinned := strings.Replace(validVersions, "hermes-agent:v2026.8.31", "hermes-agent:latest", 1)
	if _, err := DecodeVersions(strings.NewReader(unpinned)); err == nil {
		t.Fatal("unpinned hermes.image was accepted")
	}
}

func TestDecodeRejectsInvalidGenericFields(t *testing.T) {
	cases := []string{
		strings.Replace(validConfig, `"type":"docker"`, `"type":"docker","future":true`, 1),
		strings.Replace(validConfig, `"benchmark":`, `"monitor":{"future":true},"benchmark":`, 1),
		strings.Replace(validConfig, `"tasks":["fix-git"]`, `"tasks":[]`, 1),
		strings.Replace(validConfig, `"name":"test-run"`, `"name":"../escape"`, 1),
		strings.Replace(validConfig, "DEEPSEEK_API_KEY", "not-valid", 1),
		validConfig + ` {}`,
	}
	for _, input := range cases {
		if _, err := Decode(strings.NewReader(input)); err == nil {
			t.Fatal("expected rejection")
		}
	}
}

// TestBridgeRawLogDefaultsToDropped keeps the forensic log opt-in rather than
// opt-out: a profile that never mentions it must not write ssh_raw.log.
func TestBridgeRawLogDefaultsToDropped(t *testing.T) {
	var absent BridgeConfig
	if err := json.Unmarshal([]byte(`{"type":"hermes-ssh"}`), &absent); err != nil {
		t.Fatal(err)
	}
	if absent.RetainBridgeRawLog() {
		t.Fatal("a profile without retain_raw_log must drop the raw log")
	}
	var disabled BridgeConfig
	if err := json.Unmarshal([]byte(`{"type":"hermes-ssh","retain_raw_log":false}`), &disabled); err != nil {
		t.Fatal(err)
	}
	if disabled.RetainBridgeRawLog() {
		t.Fatal("retain_raw_log:false must disable the raw log")
	}
	var enabled BridgeConfig
	if err := json.Unmarshal([]byte(`{"type":"hermes-ssh","retain_raw_log":true}`), &enabled); err != nil {
		t.Fatal(err)
	}
	if !enabled.RetainBridgeRawLog() {
		t.Fatal("retain_raw_log:true must retain the raw log")
	}
}

// The openai backend names any OpenAI-compatible server. It is external only,
// carries no native configuration, and shares the /v1 base URL rule.
func TestOpenAIBackendIsExternalOnly(t *testing.T) {
	openai := strings.Replace(validConfig, `"runtime":{"backend":"deepseek","mode":"external"}`, `"runtime":{"backend":"openai","mode":"external"}`, 1)
	openai = strings.Replace(openai, `http://127.0.0.1:8080`, `http://vllm.local:8000/v1/`, 1)
	cfg, err := Decode(strings.NewReader(openai))
	if err != nil || cfg.Model.BaseURL != "http://vllm.local:8000/v1" || cfg.CoreModel().Provider != "openai" {
		t.Fatalf("url=%q provider=%q err=%v", cfg.Model.BaseURL, cfg.CoreModel().Provider, err)
	}
	rejected := map[string]string{
		"managed mode":    strings.Replace(openai, `"mode":"external"`, `"mode":"managed"`, 1),
		"native file":     strings.Replace(openai, `"mode":"external"`, `"mode":"external","config":{"file":"native.yaml"}`, 1),
		"path without v1": strings.Replace(openai, `http://vllm.local:8000/v1/`, `http://vllm.local:8000`, 1),
	}
	for name, text := range rejected {
		if _, err := Decode(strings.NewReader(text)); err == nil {
			t.Fatalf("%s: expected rejection", name)
		}
	}
}

func TestReasoningEffortProfile(t *testing.T) {
	for _, backend := range []string{"deepseek", "openai", "sglang"} {
		for _, effort := range []string{"", "off", "none", "minimal", "low", "medium", "high", "xhigh", "max", "invalid"} {
			t.Run(backend+"/"+effort, func(t *testing.T) {
				profile := strings.Replace(validConfig, `"backend":"deepseek"`, `"backend":"`+backend+`"`, 1)
				profile = strings.Replace(profile, `http://127.0.0.1:8080`, `http://127.0.0.1:8080/v1`, 1)
				profile = strings.Replace(profile, `"api_key_env":"DEEPSEEK_API_KEY"`, `"api_key_env":"DEEPSEEK_API_KEY","reasoning_effort":"`+effort+`"`, 1)
				cfg, err := Decode(strings.NewReader(profile))
				reject := effort == "invalid" || backend == "deepseek" && (effort == "minimal" || effort == "medium" || effort == "xhigh")
				if reject {
					if err == nil || !strings.Contains(err.Error(), "reasoning_effort") {
						t.Fatalf("expected effort rejection, got %v", err)
					}
				} else if err != nil || cfg.CoreModel().ReasoningEffort != effort {
					t.Fatalf("effort lost: %#v, %v", cfg.CoreModel(), err)
				}
			})
		}
	}
	for _, key := range []string{"thinking", "reasoning", "reasoning_effort"} {
		profile := strings.Replace(hermesContextConfig(), `"temperature":1.0`, `"temperature":1.0,"reasoning_effort":"high"`, 1)
		profile = strings.Replace(profile, hermesExtraBody, `{"`+key+`":"high"}`, 1)
		if _, err := Decode(strings.NewReader(profile)); err == nil || !strings.Contains(err.Error(), "conflicts") {
			t.Fatalf("expected conflict for %s, got %v", key, err)
		}
	}
}

const hermesExtraBody = `{"user":"${ARIES_RUN_ID}-${ARIES_TASK_ID}","chat_template_kwargs":{"preserve_thinking":true},"metadata":{"trace":true}}`

func TestHermesOnlyBlocksAndGenerationSettings(t *testing.T) {
	hermes := hermesContextConfig()
	cfg, err := Decode(strings.NewReader(hermes))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Harness.Compaction == nil || cfg.Harness.Compaction.ThresholdTokens != 65536 {
		t.Fatalf("compaction = %#v", cfg.Harness.Compaction)
	}
	if cfg.Harness.Hermes == nil || string(cfg.Harness.Hermes.ExtraBody) != hermesExtraBody {
		t.Fatalf("hermes block = %#v", cfg.Harness.Hermes)
	}
	// Exact credential names are rejected, not substrings: sampling knobs that
	// happen to contain "token" or "key" are ordinary request fields.
	if _, err := Decode(strings.NewReader(strings.Replace(hermes, hermesExtraBody, `{"max_tokens":100,"top_k":5,"key_values":1,"tokens_to_keep":2}`, 1))); err != nil {
		t.Fatalf("sampling fields rejected: %v", err)
	}
	model := cfg.CoreModel()
	if model.ContextLength != 262144 || model.MaxTokens != 32768 || model.Temperature == nil || *model.Temperature != 1.0 {
		t.Fatalf("core model = %#v", model)
	}

	rejected := map[string]string{
		"compaction under openclaw":   strings.Replace(validConfig, `"harness":{"type":"openclaw"}`, `"harness":{"type":"openclaw","compaction":{"threshold_tokens":1000}}`, 1),
		"hermes block under openclaw": strings.Replace(validConfig, `"harness":{"type":"openclaw"}`, `"harness":{"type":"openclaw","hermes":{"extra_body":{"a":1}}}`, 1),
		"empty hermes block":          strings.Replace(hermes, `"hermes":{"extra_body":`+hermesExtraBody+`}`, `"hermes":{}`, 1),
		"null extra_body":             strings.Replace(hermes, hermesExtraBody, `null`, 1),
		"api key field":               strings.Replace(hermes, hermesExtraBody, `{"auth":{"api_key":"sk-live"}}`, 1),
		"authorization field":         strings.Replace(hermes, hermesExtraBody, `{"Authorization":"Bearer x"}`, 1),
		"token field in array":        strings.Replace(hermes, hermesExtraBody, `{"tools":[{"name":"a"},{"access-token":"x"}]}`, 1),
		"secret field nested":         strings.Replace(hermes, hermesExtraBody, `{"metadata":{"trace":{"client_secret":"x"}}}`, 1),
		"eviction demo removed":       strings.Replace(hermes, `"metadata":{"trace":true}`, `"metadata":{"trace":`, 1),
		"generation under openclaw":   strings.Replace(validConfig, `"api_key_env":"DEEPSEEK_API_KEY"}`, `"api_key_env":"DEEPSEEK_API_KEY","context_length":1000}`, 1),
		"empty compaction":            strings.Replace(hermes, `"compaction":{"threshold_tokens":65536}`, `"compaction":{}`, 1),
		"extra_body array":            strings.Replace(hermes, hermesExtraBody, `[1]`, 1),
		"extra_body empty object":     strings.Replace(hermes, hermesExtraBody, `{}`, 1),
		"extra_body scalar":           strings.Replace(hermes, hermesExtraBody, `"x"`, 1),
		"foreign placeholder":         strings.Replace(hermes, `${ARIES_TASK_ID}`, `${VLLM_API_KEY}`, 1),
		"env placeholder form":        strings.Replace(hermes, `${ARIES_TASK_ID}`, `${env:ARIES_TASK_ID}`, 1),
		"extra_body under deepseek":   strings.Replace(hermes, `"backend":"openai"`, `"backend":"deepseek"`, 1),
		"threshold fills window":      strings.Replace(hermes, `"threshold_tokens":65536`, `"threshold_tokens":262144`, 1),
		"max tokens fills window":     strings.Replace(hermes, `"max_tokens":32768`, `"max_tokens":262144`, 1),
		"temperature out of range":    strings.Replace(hermes, `"temperature":1.0`, `"temperature":3`, 1),
	}
	for name, text := range rejected {
		if _, err := Decode(strings.NewReader(text)); err == nil {
			t.Fatalf("%s: expected rejection", name)
		}
	}
}

// Profiles reject unsupported or ambiguous temperature settings before setup.
func TestHermesTemperatureRequestValidation(t *testing.T) {
	profile := hermesContextConfig()
	for _, backend := range []string{"openai", "sglang"} {
		candidate := strings.Replace(profile, `"backend":"openai"`, `"backend":"`+backend+`"`, 1)
		candidate = strings.Replace(candidate, `"temperature":1.0`, `"temperature":0.0`, 1)
		cfg, err := Decode(strings.NewReader(candidate))
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Model.Temperature == nil || *cfg.Model.Temperature != 0 {
			t.Fatal("explicit zero lost")
		}
	}
	for _, candidate := range []string{
		strings.Replace(profile, hermesExtraBody, `{"temperature":0.2}`, 1),
		strings.Replace(strings.Replace(profile, `"backend":"openai"`, `"backend":"deepseek"`, 1), `,"hermes":{"extra_body":`+hermesExtraBody+`}`, "", 1),
	} {
		if _, err := Decode(strings.NewReader(candidate)); err == nil || !strings.Contains(err.Error(), "temperature") {
			t.Fatalf("expected temperature error, got %v", err)
		}
	}
}

func hermesContextConfig() string {
	hermes := strings.Replace(validConfig, `"harness":{"type":"openclaw"},"sandbox":{"type":"docker"},"bridge":{"type":"openclaw-ssh"}`,
		`"harness":{"type":"hermes","compaction":{"threshold_tokens":65536},"hermes":{"extra_body":`+hermesExtraBody+`}},"sandbox":{"type":"docker"},"bridge":{"type":"hermes-ssh"}`, 1)
	hermes = strings.Replace(hermes, `"runtime":{"backend":"deepseek","mode":"external"}`, `"runtime":{"backend":"openai","mode":"external"}`, 1)
	hermes = strings.Replace(hermes, `"model":{"id":"fake","base_url":"http://127.0.0.1:8080","api_key_env":"DEEPSEEK_API_KEY"}`,
		`"model":{"id":"fake","base_url":"http://vllm.local:8000/v1","api_key_env":"VLLM_API_KEY","context_length":262144,"max_tokens":32768,"temperature":1.0}`, 1)
	return hermes
}

func TestHarnessMCPServerConfigValidation(t *testing.T) {
	validMCP := strings.Replace(validConfig, `"harness":{"type":"openclaw"}`,
		`"harness":{"type":"openclaw","mcp_servers":[{"name":"fetch","command":"uvx","args":["mcp-server-fetch"],"env":{"DEBUG":"1"},"secret_env":{"API_KEY":"HOST_API_KEY"}},{"name":"weather","url":"https://weather.example.com/sse"}]}`, 1)

	cfg, err := Decode(strings.NewReader(validMCP))
	if err != nil {
		t.Fatalf("decode valid mcp servers: %v", err)
	}
	if len(cfg.Harness.MCPServers) != 2 {
		t.Fatalf("expected 2 mcp servers, got %d", len(cfg.Harness.MCPServers))
	}
	if cfg.Harness.MCPServers[0].Name != "fetch" || cfg.Harness.MCPServers[0].Command != "uvx" {
		t.Fatalf("mcp server 0 mismatch: %#v", cfg.Harness.MCPServers[0])
	}
	if cfg.Harness.MCPServers[0].Env["DEBUG"] != "1" || cfg.Harness.MCPServers[0].SecretEnv["API_KEY"] != "HOST_API_KEY" {
		t.Fatalf("mcp server 0 env mismatch: %#v", cfg.Harness.MCPServers[0])
	}
	if cfg.Harness.MCPServers[1].Name != "weather" || cfg.Harness.MCPServers[1].URL != "https://weather.example.com/sse" {
		t.Fatalf("mcp server 1 mismatch: %#v", cfg.Harness.MCPServers[1])
	}

	invalidCases := map[string]string{
		"unsupported harness": strings.Replace(validConfig, `"harness":{"type":"openclaw"}`,
			`"harness":{"type":"noop","mcp_servers":[{"name":"s1","command":"c1"}]}`, 1),
		"duplicate names": strings.Replace(validConfig, `"harness":{"type":"openclaw"}`,
			`"harness":{"type":"openclaw","mcp_servers":[{"name":"dup","command":"c1"},{"name":"dup","url":"https://example.com"}]}`, 1),
		"empty name": strings.Replace(validConfig, `"harness":{"type":"openclaw"}`,
			`"harness":{"type":"openclaw","mcp_servers":[{"name":"","command":"c1"}]}`, 1),
		"whitespace in name": strings.Replace(validConfig, `"harness":{"type":"openclaw"}`,
			`"harness":{"type":"openclaw","mcp_servers":[{"name":"bad name","command":"c1"}]}`, 1),
		"both command and url": strings.Replace(validConfig, `"harness":{"type":"openclaw"}`,
			`"harness":{"type":"openclaw","mcp_servers":[{"name":"s1","command":"c1","url":"https://example.com"}]}`, 1),
		"relative url": strings.Replace(validConfig, `"harness":{"type":"openclaw"}`,
			`"harness":{"type":"openclaw","mcp_servers":[{"name":"s1","url":"/local/path"}]}`, 1),
		"invalid env key": strings.Replace(validConfig, `"harness":{"type":"openclaw"}`,
			`"harness":{"type":"openclaw","mcp_servers":[{"name":"s1","command":"c1","env":{"BAD-KEY":"val"}}]}`, 1),
		"invalid secret_env host var": strings.Replace(validConfig, `"harness":{"type":"openclaw"}`,
			`"harness":{"type":"openclaw","mcp_servers":[{"name":"s1","command":"c1","secret_env":{"KEY":"bad-var!"}}]}`, 1),
		"env on url server": strings.Replace(validConfig, `"harness":{"type":"openclaw"}`,
			`"harness":{"type":"openclaw","mcp_servers":[{"name":"s1","url":"https://example.com","env":{"DEBUG":"1"}}]}`, 1),
		"secret_env on url server": strings.Replace(validConfig, `"harness":{"type":"openclaw"}`,
			`"harness":{"type":"openclaw","mcp_servers":[{"name":"s1","url":"https://example.com","secret_env":{"KEY":"HOST_KEY"}}]}`, 1),
		"env and secret_env collision": strings.Replace(validConfig, `"harness":{"type":"openclaw"}`,
			`"harness":{"type":"openclaw","mcp_servers":[{"name":"s1","command":"c1","env":{"KEY":"val"},"secret_env":{"KEY":"HOST_KEY"}}]}`, 1),
	}

	for name, text := range invalidCases {
		if _, err := Decode(strings.NewReader(text)); err == nil {
			t.Fatalf("%s: expected rejection, but got nil error", name)
		}
	}
}

func TestJudgeSharedModelSettings(t *testing.T) {
	for name, input := range map[string]string{"deepresearchbench": validDeepResearchBenchConfig, "sweatlasqa": validSweatlasqaConfig} {
		t.Run(name, func(t *testing.T) {
			configured := strings.Replace(input, `"judge":{`, `"judge":{"reasoning_effort":"low","max_tokens":2048,"temperature":0.25,`, 1)
			cfg, err := Decode(strings.NewReader(configured))
			if err != nil {
				t.Fatal(err)
			}
			judge := cfg.Benchmark.Judge
			got := judge.CoreModel()
			if got.Model != judge.ID || got.Provider != judge.Provider || got.BaseURL != judge.BaseURL || got.APIKeyEnv != judge.APIKeyEnv || got.ReasoningEffort != "low" || got.MaxTokens != 2048 || got.Temperature == nil || *got.Temperature != 0.25 {
				t.Fatalf("judge settings not preserved: %+v", got)
			}
			if cfg.CoreModel().ReasoningEffort != "" || cfg.CoreModel().MaxTokens != 0 || cfg.CoreModel().Temperature != nil {
				t.Fatal("judge settings affected the harness model")
			}
			for _, fields := range []string{`"context_length":8192`, `"max_tokens":-1`, `"temperature":3`, `"reasoning_effort":"invalid"`, `"model":"old-id"`} {
				if _, err := Decode(strings.NewReader(strings.Replace(input, `"judge":{`, `"judge":{`+fields+`,`, 1))); err == nil {
					t.Errorf("accepted unsupported judge settings: %s", fields)
				}
			}
			for _, fields := range []string{`"reasoning_effort":"low"`, `"context_length":8192`, `"max_tokens":2048`, `"temperature":0`} {
				start := strings.Index(input, `"judge":{`)
				end := start + strings.Index(input[start:], `}`) + 1
				disabled := input[:start] + `"judge":{"enabled":false,` + fields + `}` + input[end:]
				if _, err := Decode(strings.NewReader(disabled)); err == nil {
					t.Errorf("accepted settings for disabled judge: %s", fields)
				}
			}
		})
	}
	custom := strings.Replace(validDeepResearchBenchConfig, `"provider":"openai"`, `"provider":"custom"`, 1)
	if _, err := Decode(strings.NewReader(custom)); err != nil {
		t.Fatalf("legacy custom provider rejected without reasoning settings: %v", err)
	}
	if _, err := Decode(strings.NewReader(strings.Replace(custom, `"judge":{`, `"judge":{"reasoning_effort":"low",`, 1))); err == nil {
		t.Fatal("accepted explicit reasoning for unsupported provider")
	}
}
