// Package deployment constructs the selected deployment infrastructure.
package deployment

import (
	"context"
	"errors"
	"fmt"

	"github.com/hyscale-lab/aries/pkg/config"
	dockerdeployment "github.com/hyscale-lab/aries/pkg/deployment/docker"
	"github.com/hyscale-lab/aries/pkg/monitor"
	"github.com/sirupsen/logrus"
)

func NewDocker(cfg config.DeploymentConfig, logger *logrus.Logger) (*dockerdeployment.Manager, error) {
	return dockerdeployment.New(dockerdeployment.Options{Socket: cfg.Docker.Socket, Logger: logger})
}

// NewDockerSandbox constructs the transport and occurrence-scoped monitoring
// source. The caller owns both on success; partial construction closes transport.
func NewDockerSandbox(cfg config.DeploymentConfig, runID, occurrenceID string, logger *logrus.Logger) (*dockerdeployment.Manager, monitor.ResourceSource, error) {
	transport, err := NewDocker(cfg, logger)
	if err != nil {
		return nil, nil, fmt.Errorf("construct sandbox deployment: %w", err)
	}
	source, err := NewDockerTaskResources(cfg, runID, occurrenceID)
	if err != nil {
		return nil, nil, errors.Join(err, transport.Close())
	}
	return transport, source, nil
}

// NewDockerTaskResources observes one occurrence's containers on the run's
// Docker placement. With a sandbox elsewhere, that is the harness alone.
func NewDockerTaskResources(cfg config.DeploymentConfig, runID, occurrenceID string) (monitor.ResourceSource, error) {
	source, err := newDockerResources(cfg, dockerdeployment.ResourceOptions{DockerSocket: cfg.Docker.Socket, RunID: runID, TaskIDs: []string{occurrenceID}})
	if err != nil {
		return nil, fmt.Errorf("construct Docker resource source: %w", err)
	}
	return source, nil
}

// BuildDockerImage builds image from dockerfile unless the daemon already has it.
func BuildDockerImage(ctx context.Context, cfg config.DeploymentConfig, image, dockerfile string, buildArgs map[string]string) error {
	return dockerdeployment.BuildImage(ctx, cfg.Docker.Socket, image, dockerfile, buildArgs)
}

func PullDockerImages(ctx context.Context, cfg config.DeploymentConfig, images []string) error {
	return dockerdeployment.PullImages(ctx, cfg.Docker.Socket, images)
}

// NewDockerRunResources observes the bridge using its selected deployment.
// The sandbox placement chooses where measurements come from for the whole run.
func NewDockerRunResources(cfg, sandbox config.DeploymentConfig, runID string) (monitor.ResourceSource, error) {
	if cfg.Backend != "docker" {
		return nil, fmt.Errorf("unsupported bridge resource backend %q", cfg.Backend)
	}
	options := dockerdeployment.ResourceOptions{Scope: "run", DockerSocket: cfg.Docker.Socket, RunID: runID}
	return newDockerResources(sandbox, options)
}

// newDockerResources reads measurements from Prometheus when the sandbox
// placement names one, and from the Docker stats API otherwise.
func newDockerResources(sandbox config.DeploymentConfig, options dockerdeployment.ResourceOptions) (monitor.ResourceSource, error) {
	if sandbox.Docker != nil && sandbox.Docker.PrometheusURL != "" {
		return dockerdeployment.NewPrometheusResourceSource(options, sandbox.Docker.PrometheusURL)
	}
	return dockerdeployment.NewResourceSource(options)
}
