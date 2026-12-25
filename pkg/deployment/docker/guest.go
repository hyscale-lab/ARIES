package docker

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/containerd/errdefs"
	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/deployment"
)

const guestPrefix = ".aries-guest-"

func (manager *Manager) PrepareGuest(ctx context.Context, id string) (string, error) {
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	binary, err := bridgeExecutable(filepath.Join(filepath.Dir(self), "aries-guest"))
	if err != nil {
		return "", err
	}
	return manager.StageGuest(ctx, id, binary)
}

// StageGuest places a root-owned executable directly under the container root.
// Return the path even on an ambiguous upload so release can remove it. The
// error wraps deployment.ErrGuestPlacement when the daemon reports that the
// container refused the upload.
func (manager *Manager) StageGuest(ctx context.Context, id string, binary []byte) (string, error) {
	const executable = 0o555
	name := guestPrefix + rand.Text()
	archive, err := imageBuildArchive([]buildFile{{name: name, mode: executable, content: binary}})
	if err != nil {
		return "", err
	}
	path := "/" + name
	err = manager.UploadArchive(ctx, id, "/", bytes.NewReader(archive))
	if errdefs.IsInvalidArgument(err) {
		return path, fmt.Errorf("%w: upload guest executable %s: %w", deployment.ErrGuestPlacement, path, err)
	}
	return path, err
}

// RemoveGuest removes only the single root-owned staging file, not a task tree.
func (manager *Manager) RemoveGuest(ctx context.Context, id, name string) error {
	if !strings.HasPrefix(name, "/"+guestPrefix) || strings.Contains(name[1:], "/") {
		return errors.New("invalid guest executable path")
	}
	if _, err := manager.statPath(ctx, id, name); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	result, err := manager.Exec(ctx, id, core.Command{Path: "/bin/rm", Args: []string{"-f", "--", name}, Dir: "/", User: "0:0"})
	if err != nil {
		return err
	}
	if result.ExitCode != 0 {
		return errors.New("remove guest executable failed")
	}
	if _, err := manager.statPath(ctx, id, name); !errors.Is(err, fs.ErrNotExist) {
		return errors.New("guest executable removal not confirmed")
	}
	return nil
}
