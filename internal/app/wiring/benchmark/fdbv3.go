package benchmark

import (
	"context"
	"fmt"

	"github.com/hyscale-lab/aries/pkg/benchmark/fdbv3"
	"github.com/hyscale-lab/aries/pkg/config"
	"github.com/hyscale-lab/aries/pkg/core"
)

// NewFDBv3 constructs the benchmark for preparation or execution.
func NewFDBv3(cfg config.Config, outputRoot string, taskIDs, executionIDs []string, lookup func(string) ([]byte, bool)) (*fdbv3.Benchmark, error) {
	if lookup == nil {
		lookup = environmentAPIKeyLookup
	}
	judge, disabled := fdbv3Judge(cfg)
	return fdbv3.New(fdbv3.Options{
		Root:             cfg.Benchmark.Root,
		TaskIDs:          taskIDs,
		ExecutionTaskIDs: executionIDs,
		OutputDir:        outputRoot,
		Pins:             FDBv3Pins(cfg.Versions.FDBv3),
		Judge:            judge,
		JudgeDisabled:    disabled,
		APIKeyLookup:     lookup,
	})
}

// SetupFDBv3 prepares the pinned code and data, then builds the tool-server
// and evaluation images through the deployment's build-if-missing operation,
// after pulling their base image.
func SetupFDBv3(ctx context.Context, cfg config.Config, pull func(context.Context, []string) error, build func(ctx context.Context, image, dockerfile string, files map[string][]byte, buildArgs map[string]string) error) error {
	pins := FDBv3Pins(cfg.Versions.FDBv3)
	if err := fdbv3.Setup(ctx, cfg.Benchmark.Root, pins); err != nil {
		return err
	}
	specs, err := fdbv3.Images(cfg.Benchmark.Root, pins)
	if err != nil {
		return err
	}
	for _, spec := range specs {
		if err := pull(ctx, []string{spec.Base}); err != nil {
			return fmt.Errorf("pull fdbv3 base image %q: %w", spec.Base, err)
		}
		if err := build(ctx, spec.Image, spec.Dockerfile, spec.Files, spec.BuildArgs); err != nil {
			return fmt.Errorf("prepare fdbv3 image %q: %w", spec.Image, err)
		}
	}
	return nil
}

// ValidateFDBv3 checks the components an FDB-v3 profile needs beyond what
// pkg/config checks (harness.mode voice-frontend, the judge): its images are
// built on the local Docker daemon, and the tool server's MCP name is the
// adapter's.
func ValidateFDBv3(cfg config.Config) error {
	if cfg.Sandbox.Deployment.Backend != "docker" {
		return fmt.Errorf("benchmark type \"fdbv3\" builds its tool-server and evaluation images on the local Docker daemon; sandbox.deployment.backend %q is unsupported", cfg.Sandbox.Deployment.Backend)
	}
	for _, server := range cfg.Harness.MCPServers {
		if server.Name == fdbv3.ToolServerName {
			return fmt.Errorf("harness.mcp_servers may not name %q: the adapter adds FDB-v3's tool server to the harness itself", fdbv3.ToolServerName)
		}
	}
	return nil
}

func fdbv3Judge(cfg config.Config) (core.ModelConfig, bool) {
	judge := cfg.Benchmark.Judge
	if judge == nil || judge.Enabled != nil && !*judge.Enabled {
		return core.ModelConfig{}, true
	}
	return judge.CoreModel(), false
}

// FDBv3Pins maps the version catalog's fdbv3 entry to the adapter's pins.
func FDBv3Pins(pins config.FDBv3Versions) fdbv3.Pins {
	return fdbv3.Pins{
		CodeURL: pins.CodeURL, CodeRevision: pins.CodeRevision, CodeSHA256: pins.CodeSHA256,
		DataURL: pins.DataURL, DataSHA256: pins.DataSHA256,
		BaseImage: pins.BaseImage, MCP: pins.MCP, Torch: pins.Torch, NeMoToolkit: pins.NeMoToolkit,
		OpenAI: pins.OpenAI, Pydub: pins.Pydub, PythonDotenv: pins.PythonDotenv,
		ASRModel: pins.ASRModel, ASRModelRevision: pins.ASRModelRevision, ASRModelSHA256: pins.ASRModelSHA256,
	}
}
