package kubernetes

// The file capability a borrowed bridge target asserts on a pod: stat, read a
// file as a stream, and write one atomically. kubectl exec is the bridge's only
// data path, so each operation is a short POSIX script. The scripts test their
// conditions and choose their own exit codes; stderr text is only a fallback.
//
// Default reads use the container user. Task-user reads and writes use the
// configured exec user, or the container user when none is set.

import (
	"context"
	"io"
	"io/fs"
	"path"

	"github.com/hyscale-lab/aries/pkg/deployment/internal/taskfile"
)

func (manager *Manager) StatFile(ctx context.Context, id, name string) (fs.FileInfo, error) {
	return manager.StatFileAs(ctx, id, path.Clean(name), "")
}

func (manager *Manager) OpenFile(ctx context.Context, id, name string) (io.ReadCloser, fs.FileInfo, error) {
	return manager.OpenFileAs(ctx, id, path.Clean(name), "")
}

// StatFileAs follows a path inside the runtime as the task user.
func (manager *Manager) StatFileAs(ctx context.Context, id, name, user string) (fs.FileInfo, error) {
	return taskfile.Stat(ctx, manager.runTaskFile, id, name, user)
}

// OpenFileAs streams a path inside the runtime as the task user.
func (manager *Manager) OpenFileAs(ctx context.Context, id, name, user string) (io.ReadCloser, fs.FileInfo, error) {
	return taskfile.Open(ctx, manager.runTaskFile, id, name, user)
}

// WriteFile retains the default cleaned-path contract.
func (manager *Manager) WriteFile(ctx context.Context, id, name string, content io.Reader, size int64, user string) (bool, error) {
	return manager.WriteFileAs(ctx, id, path.Clean(name), content, size, user)
}

func (manager *Manager) WriteFileAs(ctx context.Context, id, name string, content io.Reader, size int64, user string) (bool, error) {
	return taskfile.Write(ctx, manager.ExecStream, manager.options.CleanupTimeout, id, name, content, size, user)
}
