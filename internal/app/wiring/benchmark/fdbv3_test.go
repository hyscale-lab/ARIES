package benchmark

import (
	"strings"
	"testing"

	"github.com/hyscale-lab/aries/pkg/config"
	"github.com/hyscale-lab/aries/pkg/core"
)

func fdbv3Config(t *testing.T) config.Config {
	t.Helper()
	versions, err := config.LoadVersions("../../../../configs/versions.json")
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{Versions: versions}
	cfg.Benchmark = config.BenchmarkConfig{Type: "fdbv3", Root: t.TempDir()}
	cfg.Harness = config.HarnessConfig{Type: "hermes", Mode: "voice-frontend"}
	cfg.Sandbox.Deployment.Backend = "docker"
	return cfg
}

func TestValidateFDBv3(t *testing.T) {
	cfg := fdbv3Config(t)
	if err := ValidateFDBv3(cfg); err != nil {
		t.Fatal(err)
	}
	kubernetes := fdbv3Config(t)
	kubernetes.Sandbox.Deployment.Backend = "kubernetes"
	if err := ValidateFDBv3(kubernetes); err == nil || !strings.Contains(err.Error(), "local Docker daemon") {
		t.Fatalf("kubernetes error = %v", err)
	}
	taken := fdbv3Config(t)
	taken.Harness.MCPServers = []core.MCPServerConfig{{Name: "fdbv3", URL: "http://elsewhere:1/mcp"}}
	if err := ValidateFDBv3(taken); err == nil || !strings.Contains(err.Error(), `may not name "fdbv3"`) {
		t.Fatalf("name collision error = %v", err)
	}
}

func TestNewFDBv3JudgeCredentials(t *testing.T) {
	disabled := false
	cfg := fdbv3Config(t)
	cfg.Benchmark.Judge = &config.JudgeConfig{Enabled: &disabled}
	if _, err := NewFDBv3(cfg, t.TempDir(), []string{"travel_01_62a885d5b6af18b3d4579e1b"}, nil, func(string) ([]byte, bool) {
		t.Fatal("disabled judge looked up credentials")
		return nil, false
	}); err != nil {
		t.Fatal(err)
	}
	cfg.Benchmark.Judge = &config.JudgeConfig{Provider: "openai", ProfileModel: config.ProfileModel{ID: "gpt-4o", BaseURL: "https://api.openai.com/v1", APIKeyEnv: "FDBV3_TEST_JUDGE_KEY"}}
	if _, err := NewFDBv3(cfg, t.TempDir(), []string{"travel_01_62a885d5b6af18b3d4579e1b"}, nil, func(string) ([]byte, bool) { return nil, false }); err == nil || !strings.Contains(err.Error(), "FDBV3_TEST_JUDGE_KEY") {
		t.Fatalf("missing judge key error = %v", err)
	}
	if _, err := NewFDBv3(cfg, t.TempDir(), []string{"travel_01_62a885d5b6af18b3d4579e1b"}, nil, func(string) ([]byte, bool) { return []byte("k"), true }); err != nil {
		t.Fatal(err)
	}
}
