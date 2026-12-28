package docker

import (
	"context"
	"fmt"
	"io/fs"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/client"
)

func (manager *Manager) statPath(ctx context.Context, id, name string) error {
	_, err := manager.client.ContainerStatPath(ctx, id, client.ContainerStatPathOptions{Path: name})
	if err != nil {
		return manager.pathError(ctx, id, "stat Docker path", err)
	}
	return nil
}

// pathError maps a daemon 404 to fs.ErrNotExist only when the container is
// still alive: the archive API's 404 is ambiguous between a missing path and
// a missing container, and a lost container is a failure, not an absence.
func (manager *Manager) pathError(ctx context.Context, id, action string, err error) error {
	if manager.missingPath(ctx, id, err) {
		return fmt.Errorf("%s: %w: %w", action, fs.ErrNotExist, err)
	}
	return fmt.Errorf("%s: %w", action, err)
}

func (manager *Manager) missingPath(ctx context.Context, id string, err error) bool {
	if !errdefs.IsNotFound(err) {
		return false
	}
	_, inspectErr := manager.client.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	return inspectErr == nil
}
