package qwenaudio

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/hyscale-lab/aries/pkg/core"
)

func TestRedactJSONKeepsTheDocumentValid(t *testing.T) {
	redact := func(value []byte) []byte { return bytes.ReplaceAll(value, []byte("12345678"), []byte("[REDACTED]")) }
	out, err := redactJSON([]byte(`{"code":12345678,"other":7,"text":"key 12345678","12345678":{"n":[912345678,1.5]}}`), redact, false)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(out, &decoded); err != nil {
		t.Fatalf("redacted output is not JSON: %s", out)
	}
	if bytes.Contains(out, []byte("12345678")) || decoded["code"] != "[REDACTED]" || decoded["other"] != float64(7) || decoded["text"] != "key [REDACTED]" {
		t.Fatalf("redacted %s", out)
	}
	if _, ok := decoded["[REDACTED]"]; !ok {
		t.Fatalf("object key not redacted: %s", out)
	}
}

func TestRedactJSONKeepsEveryValueWhenRedactedKeysCollide(t *testing.T) {
	redact := func(value []byte) []byte { return bytes.ReplaceAll(value, []byte("secret-123"), []byte("[REDACTED]")) }
	for range 20 { // map order must not decide which value survives
		out, err := redactJSON([]byte(`{"secret-123":1,"[REDACTED]":2,"x-secret-123":3,"x-[REDACTED]":4}`), redact, false)
		if err != nil {
			t.Fatal(err)
		}
		var decoded map[string]any
		if err := json.Unmarshal(out, &decoded); err != nil {
			t.Fatal(err)
		}
		want := map[string]any{"[REDACTED]": float64(2), "[REDACTED]#2": float64(1), "x-[REDACTED]": float64(4), "x-[REDACTED]#2": float64(3)}
		if !reflect.DeepEqual(decoded, want) || bytes.Contains(out, []byte("secret-123")) {
			t.Fatalf("redacted %s, want %v", out, want)
		}
	}
}

func TestRejectAudioOnlyForBackendDirect(t *testing.T) {
	spoken := core.HarnessRequest{Audio: &core.AudioInput{Path: "/tmp/task.wav"}}
	if err := (Options{Condition: BackendDirect}).RejectAudio("Hermes", spoken); err == nil {
		t.Fatal("backend-direct accepted a recording it would not play")
	}
	for _, condition := range []string{"", Delegated, FrontendDirect} {
		if err := (Options{Condition: condition}).RejectAudio("Hermes", spoken); err != nil {
			t.Fatalf("%q refused audio: %v", condition, err)
		}
	}
	if err := (Options{Condition: BackendDirect}).RejectAudio("Hermes", core.HarnessRequest{}); err != nil {
		t.Fatalf("backend-direct refused a text request: %v", err)
	}
}
