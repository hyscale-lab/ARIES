package deployment

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/hyscale-lab/aries/pkg/config"
	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/deployment"
	cubedeployment "github.com/hyscale-lab/aries/pkg/deployment/cube"
	"github.com/hyscale-lab/aries/pkg/monitor"
	"github.com/sirupsen/logrus"
)

// NewCube constructs the Cube sandbox transport.
func NewCube(cfg config.DeploymentConfig, logger *logrus.Logger) (*cubedeployment.Manager, error) {
	ca, err := CubeCA(cfg)
	if err != nil {
		return nil, err
	}
	return cubedeployment.New(cubedeployment.Options{
		APIURL: cfg.Cube.APIURL, ProxyAddress: cfg.Cube.ProxyAddress, CA: ca,
		Templates: cfg.Cube.Templates, TimeoutSeconds: cfg.Cube.TimeoutSeconds, Logger: logger,
	})
}

// NewCubeTaskResources observes one occurrence's Cube sandboxes through the
// Cube node's exporter, or returns nil when sandbox.deployment.cube names
// none.
func NewCubeTaskResources(cfg config.DeploymentConfig, runID, occurrenceID string) (monitor.ResourceSource, error) {
	if cfg.Cube.MetricsURL == "" {
		return nil, nil
	}
	source, err := cubedeployment.NewResourceSource(cubedeployment.ResourceOptions{
		APIURL: cfg.Cube.APIURL, MetricsURL: cfg.Cube.MetricsURL, RunID: runID, TaskIDs: []string{occurrenceID},
	})
	if err != nil {
		return nil, fmt.Errorf("construct Cube resource source: %w", err)
	}
	return source, nil
}

// CubeCA reads the root CA CubeProxy's certificate chains to, which the
// bridge also needs to reach envd.
func CubeCA(cfg config.DeploymentConfig) ([]byte, error) {
	path := cfg.Cube.CAFile
	if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(path, "~/") {
		path = filepath.Join(home, path[2:])
	}
	ca, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read sandbox.deployment.cube.ca_file: %w", err)
	}
	return ca, nil
}

// CubeTaskEnvironment attaches a Cube sandbox's task to the run's own
// placement, so its harness still reaches the bridge. A Cube sandbox serves no
// task services there, so a task that declares them is refused before
// anything is created, instead of handing the harness addresses that lead
// nowhere.
func CubeTaskEnvironment(newEnvironment func() deployment.TaskEnvironment) func() deployment.TaskEnvironment {
	return func() deployment.TaskEnvironment {
		return cubeTaskEnvironment{newEnvironment()}
	}
}

type cubeTaskEnvironment struct{ deployment.TaskEnvironment }

func (e cubeTaskEnvironment) Start(ctx context.Context, request deployment.TaskEnvironmentRequest) (core.HarnessConnectivity, error) {
	if services := request.Environment.Services; services.SearchPort != 0 || len(services.MCP) != 0 {
		return core.HarnessConnectivity{}, errors.New("Cube sandboxes do not serve task services (search or MCP); run this task on Docker or Kubernetes")
	}
	return e.TaskEnvironment.Start(ctx, request)
}
