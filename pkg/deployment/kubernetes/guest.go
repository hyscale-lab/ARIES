package kubernetes

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/deployment"
)

const (
	// guestPrefix names each guest helper file, as the Docker backend does.
	guestPrefix = ".aries-guest-"
	// guestExecutable names the helper beside the bridge executable, where
	// the bridge image ships it.
	guestExecutable = "aries-guest"
	// cantCreateExit is the exit of guestUploadScript when it cannot create
	// the file. The script exits with this value.
	cantCreateExit = 73 // sysexits' EX_CANTCREAT
	// guestUsageExit is how aries-guest answers a wrong argument count. The
	// marker shows that the shell wrapper ran past its first command.
	guestUsageExit = 1
	// kubectlFailureExit is the exit of kubectl when kubectl itself fails. The
	// upload script also ends with it, so that exit alone proves no refusal.
	kubectlFailureExit = 1
	// homeDirectory marks the candidate that podHome replaces.
	homeDirectory = "$HOME"
)

// guestUploadScript creates the file at $1 with mode 0555 from stdin, byte for
// byte, and refuses an existing entry. cantCreateExit means that nothing of
// the script exists. Any other nonzero exit can leave its file behind, so the
// caller removes it then.
const guestUploadScript = `set -C
umask 077
( : >"$1" ) || exit 73
cat >>"$1" && chmod 555 "$1" && exit 0
rm -f -- "$1"
exit 1`

// guestWritableScript runs `[ -w ]` and `[ -x ]` on the directory at $1. It
// reads no stdin and creates nothing. It is an early guard only: BusyBox
// answers yes for root on a read-only filesystem, and the script does not see
// a full filesystem. guestUploadScript stays the real guard.
const guestWritableScript = `[ -w "$1" ] && [ -x "$1" ] || exit 77`

// guestMarker ends the output of guestProbeScript after the file exited.
const guestMarker = "aries-guest"

// guestProbeScript runs the file at $1 with no arguments, prints the marker,
// and exits with the exit of the file. kubectl also exits 1 when kubectl
// itself fails before it runs the file. Then there is no marker.
const guestProbeScript = `"$1"; code=$?; printf aries-guest; exit "$code"`

// podHomeScript prints $HOME of the pod user, without a final newline.
const podHomeScript = `printf %s "$HOME"`

// guestDirectories lists where StageGuest tries the file, in order. The
// container root is read-only for most non-root pods. /tmp is world-writable
// and often mounted noexec, so it comes last.
var guestDirectories = []string{"/", homeDirectory, "/tmp"}

// guestCandidateTimeout bounds the check, the upload and the self-check of
// one candidate, so that a kubectl that does not return leaves the rest of
// the caller's bound to the next directories. The candidates together must
// end inside the staging bound of the bridge, which is 20 seconds.
var guestCandidateTimeout = 5 * time.Second

// PrepareGuest places in the pod the guest executable that sits beside the
// running bridge. It returns the path of the file.
func (manager *Manager) PrepareGuest(ctx context.Context, id string) (string, error) {
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	binary, err := os.ReadFile(filepath.Join(filepath.Dir(self), guestExecutable))
	if err != nil {
		return "", fmt.Errorf("read guest executable beside the bridge: %w", err)
	}
	return manager.StageGuest(ctx, id, binary)
}

// StageGuest places binary in the first directory of guestDirectories that
// takes it and runs it. It returns the path of the file. Each directory gets
// one check and one upload: the bridge keeps the path or the error of this
// call. The error wraps deployment.ErrGuestPlacement only when the sandbox
// alone answered each directory.
func (manager *Manager) StageGuest(ctx context.Context, id string, binary []byte) (string, error) {
	name := guestPrefix + rand.Text()
	var failures []error
	// sandboxAnswered stays true while the sandbox alone answered each candidate.
	// A transport failure, an unconfirmed discard or the exit of kubectl ends
	// that, and the error stays a plain failure.
	sandboxAnswered := true
	for _, directory := range guestDirectories {
		if directory == homeDirectory {
			home, err := manager.podHome(ctx, id)
			if err != nil {
				failures = append(failures, err)
				sandboxAnswered = false
				break
			}
			if directory = guestHomeDirectory(home); directory == "" {
				continue
			}
		}
		target, tried, next, answered := manager.stageGuestCandidate(ctx, id, directory, name, binary)
		failures = append(failures, tried...)
		sandboxAnswered = sandboxAnswered && answered
		if target != "" {
			return target, nil
		}
		if !next {
			break
		}
	}
	if sandboxAnswered {
		return "", fmt.Errorf("%w: place guest executable: %w", deployment.ErrGuestPlacement, errors.Join(failures...))
	}
	return "", fmt.Errorf("place guest executable: %w", errors.Join(failures...))
}

// stageGuestCandidate checks one directory, uploads the file there, and runs
// the self-check, all under a bound of its own. So a kubectl that does not
// return leaves the rest of the bound of the caller to the next directories.
// It returns the target when the pod accepts the file, the failures to
// record, whether the next directory may be tried, and whether the sandbox
// alone answered. The last is false after a transport failure, the exit of
// kubectl, or a discard that is not confirmed.
func (manager *Manager) stageGuestCandidate(caller context.Context, id, directory, name string, binary []byte) (string, []error, bool, bool) {
	ctx, cancel := context.WithTimeout(caller, guestCandidateTimeout)
	defer cancel()
	result, err := manager.Exec(ctx, id, core.Command{Path: "/bin/sh", Args: []string{"-c", guestWritableScript, "sh", directory}})
	if err != nil {
		// A failed call ends the attempt, as a failed $HOME lookup does.
		return "", []error{fmt.Errorf("%s: directory check: %w", directory, err)}, false, false
	}
	if result.ExitCode != 0 {
		// Nothing was sent, so nothing stays.
		return "", []error{fmt.Errorf("%s: directory check: exit %d: %s", directory, result.ExitCode, strings.TrimSpace(result.Stderr))}, true, result.ExitCode != kubectlFailureExit
	}
	target := path.Join(directory, name)
	var stderr bytes.Buffer
	result, err = manager.ExecStream(ctx, id, core.Command{Path: "/bin/sh", Args: []string{"-c", guestUploadScript, "sh", target}}, bytes.NewReader(binary), io.Discard, &stderr)
	if err == nil && result.ExitCode == cantCreateExit {
		// The entry exists or the directory refuses it. Nothing of the
		// script stays.
		return "", []error{fmt.Errorf("%s: upload: exit %d: %s", target, result.ExitCode, strings.TrimSpace(stderr.String()))}, true, true
	}
	if err == nil && result.ExitCode != 0 {
		// The script failed after it created the file, or kubectl gave its
		// own status.
		err = fmt.Errorf("%s: upload: exit %d: %s", target, result.ExitCode, strings.TrimSpace(stderr.String()))
		if removal := manager.discardGuest(caller, id, target); removal != nil {
			return "", []error{err, removal}, false, false
		}
		return "", []error{err}, true, result.ExitCode != kubectlFailureExit
	}
	if err != nil {
		// kubectl can fail or hang after the pod received bytes. The next
		// directory is tried only after a confirmed discard, and only while
		// the caller is alive.
		removal := manager.discardGuest(caller, id, target)
		return "", []error{fmt.Errorf("%s: upload: %w", target, err), removal}, removal == nil && caller.Err() == nil, false
	}
	var probe bytes.Buffer
	result, err = manager.ExecStream(ctx, id, core.Command{Path: "/bin/sh", Args: []string{"-c", guestProbeScript, "sh", target}}, nil, &probe, nil)
	markerPrinted := err == nil && strings.HasSuffix(probe.String(), guestMarker)
	if markerPrinted && result.ExitCode == guestUsageExit {
		return target, nil, false, true
	}
	rejection := fmt.Errorf("%s: self-check exit %d", target, result.ExitCode)
	switch {
	case err != nil:
		rejection = fmt.Errorf("%s: run: %w", target, err)
	case !markerPrinted:
		rejection = fmt.Errorf("%s: self-check exit %d without the marker", target, result.ExitCode)
	}
	// Remove the rejected file before the next directory is tried.
	removal := manager.discardGuest(caller, id, target)
	next := err == nil && removal == nil
	return "", []error{rejection, removal}, next, next && markerPrinted
}

// guestHomeDirectory cleans $HOME of the pod user into a guest directory. It
// returns "" when $HOME is not absolute or repeats another candidate.
func guestHomeDirectory(home string) string {
	home = path.Clean(home)
	if !path.IsAbs(home) || slices.Contains(guestDirectories, home) {
		return ""
	}
	return home
}

// podHome returns $HOME of the pod user.
func (manager *Manager) podHome(ctx context.Context, id string) (string, error) {
	result, err := manager.Exec(ctx, id, core.Command{Path: "/bin/sh", Args: []string{"-c", podHomeScript}})
	if err != nil {
		return "", fmt.Errorf("read pod home directory: %w", err)
	}
	if result.ExitCode != 0 {
		return "", fmt.Errorf("read pod home directory: exit %d: %s", result.ExitCode, strings.TrimSpace(result.Stderr))
	}
	return result.Stdout, nil
}

// RemoveGuest removes only the single staging file, not a task tree. A file
// that is already absent is a success. An unconfirmed removal is an error.
func (manager *Manager) RemoveGuest(ctx context.Context, id, name string) error {
	if !guestFile(name) {
		return errors.New("invalid guest executable path")
	}
	return manager.removeGuest(ctx, id, name)
}

// guestFile reports whether name is one guest staging file: an absolute, clean
// path whose last element has the guest prefix and a suffix.
func guestFile(name string) bool {
	base := path.Base(name)
	return path.IsAbs(name) && path.Clean(name) == name && len(base) > len(guestPrefix) &&
		strings.HasPrefix(base, guestPrefix) && !strings.ContainsRune(name, 0)
}

// removeGuest deletes one guest file and confirms its absence.
func (manager *Manager) removeGuest(ctx context.Context, id, name string) error {
	result, err := manager.Exec(ctx, id, core.Command{Path: "rm", Args: []string{"-f", "--", name}})
	if err != nil {
		return fmt.Errorf("remove guest executable %s: %w", name, err)
	}
	if result.ExitCode != 0 {
		return fmt.Errorf("remove guest executable %s: exit %d: %s", name, result.ExitCode, strings.TrimSpace(result.Stderr))
	}
	_, err = manager.StatFile(ctx, id, name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("confirm removal of guest executable %s: %w", name, err)
	}
	return fmt.Errorf("removal of guest executable %s is not confirmed", name)
}

// discardGuest removes a rejected guest file on a fresh bounded context, since
// the caller's may already be cancelled.
func (manager *Manager) discardGuest(ctx context.Context, id, name string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), manager.options.CleanupTimeout)
	defer cancel()
	return manager.removeGuest(ctx, id, name)
}
