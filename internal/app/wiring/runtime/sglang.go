// Package runtime constructs the model services selected by the command layer.
package runtime

import (
	"context"
	"fmt"
	"path/filepath"
	"time"

	"github.com/hyscale-lab/aries/internal/app"
	runtimesglang "github.com/hyscale-lab/aries/internal/modelruntime/sglang"
	"github.com/hyscale-lab/aries/pkg/config"
)

// leftoverServerGrace is how long a managed SGLang server that cleanup finds
// gets to stop before SIGKILL when the profile has no stop_timeout, as one
// without managed SGLang has none.
const leftoverServerGrace = 30 * time.Second

// ManagedSGLangLeftovers lists the managed SGLang servers that the run runID,
// or every run if runID is empty, left running on this host, found by the
// markers in their environment. Each is stopped as a normal run stops it,
// with the profile's stop_timeout before SIGKILL.
func ManagedSGLangLeftovers(cfg config.Config, runID string) ([]app.Leftover, error) {
	servers, err := runtimesglang.MarkedServers(runID)
	if err != nil {
		return nil, fmt.Errorf("find managed SGLang servers: %w", err)
	}
	grace := cfg.Runtime.Config.StopTimeout
	if grace <= 0 {
		grace = leftoverServerGrace
	}
	leftovers := make([]app.Leftover, 0, len(servers))
	for _, server := range servers {
		leftovers = append(leftovers, app.Leftover{
			Kind: "model server", Name: fmt.Sprintf("SGLang process group %d", server.Group), Run: server.Run,
			Remove: func(ctx context.Context) error { return runtimesglang.StopMarkedServer(ctx, server, grace) },
		})
	}
	return leftovers, nil
}

// NewSGLang validates native configuration and prepares a managed runtime.
// Construction starts no process and creates no output artifacts. A run's
// output directory is named after its ID, which marks the server.
func NewSGLang(cfg config.Config, outputDir string) (app.PreparedBackend, error) {
	native, err := runtimesglang.LoadNativeConfig(cfg.Runtime.Config.ResolvedFile, cfg.Model.ID, cfg.Model.BaseURL)
	if err != nil {
		return app.PreparedBackend{}, err
	}
	gpuIndices, err := native.ResolveGPUIndices(cfg.Runtime.Config.GPUIndices)
	if err != nil {
		return app.PreparedBackend{}, fmt.Errorf("resolve managed SGLang GPUs: %w", err)
	}
	runtime, err := runtimesglang.New(runtimesglang.Options{Executable: cfg.Runtime.Config.Executable, ConfigPath: cfg.Runtime.Config.ResolvedFile, RunID: filepath.Base(outputDir), OutputDir: outputDir, BaseURL: cfg.Model.BaseURL, CredentialEnv: cfg.Model.APIKeyEnv, GPUIndices: append([]int(nil), gpuIndices...)})
	if err != nil {
		return app.PreparedBackend{}, err
	}
	return app.PreparedBackend{Model: cfg.CoreModel(), Runtime: runtime, EffectiveGPUIndices: append([]int(nil), gpuIndices...)}, nil
}
