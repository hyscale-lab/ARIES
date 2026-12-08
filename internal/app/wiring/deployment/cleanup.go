package deployment

import (
	"context"
	"errors"

	"github.com/hyscale-lab/aries/internal/app"
	"github.com/hyscale-lab/aries/pkg/config"
	"github.com/hyscale-lab/aries/pkg/deployment/apptainer"
	"github.com/sirupsen/logrus"
)

// DockerLeftovers lists what a run, or every run if runID is empty, left on
// the Docker daemon, containers before the networks they joined, each removed
// as the run itself would remove it.
func DockerLeftovers(ctx context.Context, cfg config.DeploymentConfig, runID string, logger *logrus.Logger) ([]app.Leftover, func() error, error) {
	manager, err := NewDocker(cfg, logger)
	if err != nil {
		return nil, nil, err
	}
	containers, networks, err := manager.RunLeftovers(ctx, runID)
	if err != nil {
		return nil, nil, errors.Join(err, manager.Close())
	}
	var leftovers []app.Leftover
	for _, container := range containers {
		id := container.ID
		leftovers = append(leftovers, app.Leftover{Kind: "container", Name: container.Name, Run: container.Run, Remove: func(ctx context.Context) error { return manager.Stop(ctx, id) }})
	}
	for _, network := range networks {
		id := network.ID
		leftovers = append(leftovers, app.Leftover{Kind: "network", Name: network.Name, Run: network.Run, Remove: func(ctx context.Context) error { return manager.StopNetwork(ctx, id) }})
	}
	return leftovers, manager.Close, nil
}

// ApptainerLeftovers lists what a run, or every run if runID is empty, left
// behind: the instances and the bridge whose records in the state directory
// carry the run's labels, the bridge last, since its exit ends the run's
// network namespace. For every run it also lists the instances Apptainer
// reports under an ARIES name with no record of their own, which carry no run
// for cleanup to check.
func ApptainerLeftovers(ctx context.Context, cfg config.DeploymentConfig, runID string, logger *logrus.Logger) ([]app.Leftover, func() error, error) {
	manager, err := NewApptainer(cfg, logger)
	if err != nil {
		return nil, nil, err
	}
	instances, err := apptainer.RunInstances(cfg.Apptainer.StateDir, runID)
	if err != nil {
		return nil, nil, errors.Join(err, manager.Close())
	}
	processes, err := apptainer.RunProcesses(cfg.Apptainer.StateDir, runID)
	if err != nil {
		return nil, nil, errors.Join(err, manager.Close())
	}
	// A bridge is stopped from its record, so no program needs mapping.
	bridges, err := apptainer.NewProcessRuntime(cfg.Apptainer.StateDir, nil)
	if err != nil {
		return nil, nil, errors.Join(err, manager.Close())
	}
	var leftovers []app.Leftover
	for _, instance := range instances {
		name := instance.Name
		leftovers = append(leftovers, app.Leftover{Kind: "instance", Name: name, Run: instance.Run, Remove: func(ctx context.Context) error { return manager.Stop(ctx, name) }})
	}
	if runID == "" {
		unrecorded, err := manager.UnrecordedInstances(ctx)
		if err != nil {
			return nil, nil, errors.Join(err, manager.Close(), bridges.Close())
		}
		for _, instance := range unrecorded {
			name := instance.Name
			leftovers = append(leftovers, app.Leftover{Kind: "instance", Name: name, Remove: func(ctx context.Context) error { return manager.StopUnrecorded(ctx, name) }})
		}
	}
	for _, process := range processes {
		name := process.Name
		leftovers = append(leftovers, app.Leftover{Kind: "bridge process", Name: name, Run: process.Run, Remove: func(ctx context.Context) error { return bridges.Stop(ctx, name) }})
	}
	return leftovers, func() error { return errors.Join(manager.Close(), bridges.Close()) }, nil
}
