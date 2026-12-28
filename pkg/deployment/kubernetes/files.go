package kubernetes

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"

	"github.com/hyscale-lab/aries/pkg/core"
)

// missingExit is the exit of statScript for a path that does not exist. kubectl
// itself exits 1 on its own failures.
const missingExit = 66 // sysexits' EX_NOINPUT

// statScript prints a path's size and raw mode, following a symlink. A path
// under a file or a dangling symlink does not exist, as to `[ -e ]`.
const statScript = `export LC_ALL=C
stat -L -c '%s %f' -- "$1" && exit 0
[ -e "$1" ] && exit 1
exit 66`

// StatFile follows a symlink and gives fs.ErrNotExist when nothing is at the
// path. The container root is a present path here.
func (manager *Manager) StatFile(ctx context.Context, id, name string) error {
	clean, err := filePath(name)
	if err != nil {
		return err
	}
	result, err := manager.Exec(ctx, id, core.Command{Path: "/bin/sh", Args: []string{"-c", statScript, "aries-stat", clean}})
	if err != nil {
		return fmt.Errorf("stat Kubernetes path: %w", err)
	}
	if result.ExitCode != 0 {
		return fileFailure("stat Kubernetes path", result.ExitCode, result.Stderr)
	}
	// The pod must answer one stat line, or its answer is not a presence.
	_, err = parseStat(result.Stdout)
	return err
}

// filePath cleans a target path. Unlike cleanContainerPath, it accepts the
// container root.
func filePath(name string) (string, error) {
	clean := path.Clean(name)
	if !strings.HasPrefix(clean, "/") || strings.ContainsRune(clean, 0) {
		return "", errors.New("path must be absolute and NUL-free")
	}
	return clean, nil
}

// fileFailure maps the exit of statScript to an absence. A path that stat
// cannot search reports Permission denied on stderr and gives fs.ErrPermission,
// so removeGuest does not confirm its absence.
func fileFailure(action string, code int, stderr string) error {
	if code == missingExit {
		if strings.Contains(stderr, "Permission denied") {
			return fmt.Errorf("%s: %w", action, fs.ErrPermission)
		}
		return fmt.Errorf("%s: %w", action, fs.ErrNotExist)
	}
	return fmt.Errorf("%s: exit %d: %s", action, code, strings.TrimSpace(stderr))
}
