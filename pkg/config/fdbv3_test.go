package config

import (
	"path/filepath"
	"strings"
	"testing"
)

// fdbv3Profile is validConfig as an FDB-v3 profile in voice-frontend mode.
func fdbv3Profile(t *testing.T, harness, judge string) string {
	t.Helper()
	profile := strings.Replace(validConfig, `"benchmark":{"type":"terminalbench2","root":".cache/tb2","tasks":["fix-git"]}`,
		`"benchmark":{"type":"fdbv3","root":".cache/fdbv3","tasks":["travel_01_62a885d5b6af18b3d4579e1b"]`+judge+`}`, 1)
	profile = strings.Replace(profile, `"harness":{"type":"openclaw"}`, harness, 1)
	return strings.Replace(profile, `"bridge":{"type":"openclaw-ssh"}`, `"bridge":{"type":"hermes-ssh"}`, 1)
}

const (
	fdbv3VoiceHarness = `"harness":{"type":"hermes","mode":"voice-frontend","voice_frontend":{"frontend":{"provider":"openai"}}}`
	fdbv3Judge        = `,"judge":{"provider":"openai","base_url":"https://api.openai.com/v1","api_key_env":"OPENAI_API_KEY","id":"gpt-4o"}`
)

func TestFDBv3RequiresVoiceFrontendAndUpstreamJudge(t *testing.T) {
	for name, profile := range map[string]string{
		"judge":          fdbv3Profile(t, fdbv3VoiceHarness, fdbv3Judge),
		"judge disabled": fdbv3Profile(t, fdbv3VoiceHarness, `,"judge":{"enabled":false}`),
	} {
		if _, err := Decode(strings.NewReader(profile)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, testCase := range map[string]struct{ profile, want string }{
		"agent mode":                {fdbv3Profile(t, `"harness":{"type":"hermes"}`, fdbv3Judge), `requires harness.mode "voice-frontend", not "agent"`},
		"backend-direct":            {fdbv3Profile(t, strings.Replace(fdbv3VoiceHarness, `"voice_frontend":{`, `"voice_frontend":{"condition":"backend-direct",`, 1), fdbv3Judge), `"backend-direct" cannot run fdbv3`},
		"no judge":                  {fdbv3Profile(t, fdbv3VoiceHarness, ""), "benchmark.judge is required for fdbv3"},
		"other judge model":         {fdbv3Profile(t, fdbv3VoiceHarness, strings.Replace(fdbv3Judge, `"gpt-4o"`, `"gpt-5"`, 1)), `must be "gpt-4o"`},
		"judge temperature":         {fdbv3Profile(t, fdbv3VoiceHarness, strings.Replace(fdbv3Judge, `}`, `,"temperature":0.5}`, 1)), "upstream fixes them"},
		"disabled judge with model": {fdbv3Profile(t, fdbv3VoiceHarness, `,"judge":{"enabled":false,"id":"gpt-4o"}`), "must not be set"},
		"environment":               {fdbv3Profile(t, fdbv3VoiceHarness, fdbv3Judge+`,"environment":{"image":"x:1"}`), "benchmark.environment must not be set for fdbv3"},
	} {
		_, err := Decode(strings.NewReader(testCase.profile))
		if err == nil || !strings.Contains(err.Error(), testCase.want) {
			t.Errorf("%s: error = %v, want %q", name, err, testCase.want)
		}
	}
}

func TestFDBv3PinsAreValidated(t *testing.T) {
	versions, err := LoadVersions(filepath.Join("..", "..", "configs", "versions.json"))
	if err != nil {
		t.Fatal(err)
	}
	if versions.FDBv3.CodeRevision == "" || versions.FDBv3.validate() != nil {
		t.Fatalf("checked-in fdbv3 pins = %#v", versions.FDBv3)
	}
	for name, mutate := range map[string]func(*FDBv3Versions){
		"http data url":  func(v *FDBv3Versions) { v.DataURL = "http://drive.example/data" },
		"short sha":      func(v *FDBv3Versions) { v.DataSHA256 = "abc" },
		"upper revision": func(v *FDBv3Versions) { v.CodeRevision = strings.ToUpper(v.CodeRevision) },
		"latest base":    func(v *FDBv3Versions) { v.BaseImage = "python:latest" },
		"unpinned torch": func(v *FDBv3Versions) { v.Torch = "latest" },
		"bad model":      func(v *FDBv3Versions) { v.ASRModel = "parakeet" },
	} {
		pins := versions.FDBv3
		mutate(&pins)
		if pins.validate() == nil {
			t.Errorf("%s accepted", name)
		}
	}
}
