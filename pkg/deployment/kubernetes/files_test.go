package kubernetes

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// hostFiles runs each exec's remote argv on the host, so the real script meets
// a real filesystem under t.TempDir().
func hostFiles(t *testing.T) *Manager {
	t.Helper()
	manager, fake := newTestManager(t, Options{})
	fake.respond = func(ctx context.Context, args []string, stdin []byte, stdout, stderr io.Writer) error {
		remote := args[slices.Index(args, "--")+1:]
		command := exec.CommandContext(ctx, remote[0], remote[1:]...)
		command.Stdin, command.Stdout, command.Stderr = strings.NewReader(string(stdin)), stdout, stderr
		err := command.Run()
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exitError(exit.ExitCode())
		}
		return err
	}
	return manager
}

func writeHostFile(t *testing.T, name, content string, mode fs.FileMode) {
	t.Helper()
	if err := os.WriteFile(name, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(name, mode); err != nil {
		t.Fatal(err)
	}
}

// A file, a link to it and a directory are present. A missing path, a dangling
// link and a path under a file are absent. A relative path is refused. A path
// below a directory without search permission is a refusal, not an absence.
func TestStatFileFollowsSymlinksAndMapsAbsence(t *testing.T) {
	manager := hostFiles(t)
	root := t.TempDir()
	writeHostFile(t, filepath.Join(root, "file"), "hello", 0o640)
	for _, link := range [][2]string{{"file", "link"}, {"none", "dangling"}} {
		if err := os.Symlink(filepath.Join(root, link[0]), filepath.Join(root, link[1])); err != nil {
			t.Fatal(err)
		}
	}

	for _, name := range []string{filepath.Join(root, "file"), filepath.Join(root, "link"), root, "/"} {
		if err := manager.StatFile(context.Background(), testPod, name); err != nil {
			t.Fatalf("StatFile(%s) = %v, want no error", name, err)
		}
	}
	for _, name := range []string{"none", "dangling", "file/child"} {
		if err := manager.StatFile(context.Background(), testPod, filepath.Join(root, name)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("StatFile(%s) = %v, want fs.ErrNotExist", name, err)
		}
	}
	if err := manager.StatFile(context.Background(), testPod, "relative"); err == nil {
		t.Fatal("relative path accepted")
	}
	t.Run("path below a directory without search permission", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root bypasses directory permissions")
		}
		const noSearch = 0o600
		secret := filepath.Join(root, "secret")
		if err := os.Mkdir(secret, noSearch); err != nil {
			t.Fatal(err)
		}
		if err := manager.StatFile(context.Background(), testPod, filepath.Join(secret, "file")); !errors.Is(err, fs.ErrPermission) {
			t.Fatalf("StatFile(secret/file) = %v, want fs.ErrPermission", err)
		}
	})
}

// A lost pod makes kubectl fail with its own exit status, which is a
// failure, not an absence.
func TestStatFileOfALostPodIsAFailure(t *testing.T) {
	manager, fake := newTestManager(t, Options{})
	fake.respond = func(_ context.Context, _ []string, _ []byte, _, stderr io.Writer) error {
		_, _ = io.WriteString(stderr, "Error from server (NotFound): pods \"aries-sandbox-abc123\" not found\n")
		return exitError(1)
	}
	if err := manager.StatFile(context.Background(), testPod, "/app/f"); err == nil || errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("lost pod = %v, want a non-absence failure", err)
	}
}
