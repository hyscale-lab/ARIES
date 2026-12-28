//go:build integration

package docker

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/deployment"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
	"github.com/sirupsen/logrus"
)

const (
	fixtureImage = "docker.io/library/busybox:1.37.0-musl@sha256:222ad6d973c0d198014546a65cd02c5fdedcc172123c5b4c2bf0af636550bd94"
	agentUser    = "65532:65532"
)

// fileContainer starts a sleeping container from image, or skips when Docker
// or the fixture image is unavailable.
func fileContainer(t *testing.T, ctx context.Context, image string) (*Manager, string) {
	t.Helper()
	if err := PullImages(ctx, "", []string{fixtureImage}); err != nil {
		t.Skipf("Docker daemon and fixture image are required for integration tests: %v", err)
	}
	logger := logrus.New()
	logger.SetOutput(io.Discard)
	manager, err := New(Options{CleanupTimeout: 20 * time.Second, Logger: logger})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = manager.Close() })
	id, err := manager.Create(ctx, deployment.Request{
		Image: image, Workdir: "/work", Args: []string{"sleep", "3600"}, Init: true,
		Placement: core.RuntimePlacement{AttachmentID: "none"},
	})
	t.Cleanup(func() { _ = manager.Stop(context.Background(), id) })
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.Start(ctx, id); err != nil {
		t.Fatal(err)
	}
	return manager, id
}

// An exec that cannot start gives its exit code and no transport error: 127
// when the file is absent, 126 when the sandbox cannot execute it. The daemon
// writes the text of its runtime to stdout. The gRPC bridge reads these codes
// as a helper that did not start.
func TestDockerExecThatCannotStart(t *testing.T) {
	const (
		notExecutable = 126
		absent        = 127
		usageExit     = 1
	)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	if err := PullImages(ctx, "", []string{fixtureImage}); err != nil {
		t.Skipf("Docker daemon and fixture image are required for integration tests: %v", err)
	}
	logger := logrus.New()
	logger.SetOutput(io.Discard)
	manager, err := New(Options{CleanupTimeout: 20 * time.Second, Logger: logger})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = manager.Close() })
	// The helper also sits on a mount that cannot execute a file.
	created, err := manager.client.(attachClient).ContainerCreate(ctx, client.ContainerCreateOptions{
		Name: "aries-test-exec-that-cannot-start",
		Config: &container.Config{
			Image: fixtureImage, Cmd: []string{"sleep", "3600"}, WorkingDir: "/work",
			Labels: map[string]string{"aries.managed": "true", "aries.kind": "test"},
		},
		HostConfig: &container.HostConfig{NetworkMode: "none", Tmpfs: map[string]string{"/mnt/noexec": "rw,noexec,size=1m"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	id := created.ID
	t.Cleanup(func() { _ = manager.Stop(context.Background(), id) })
	if err := manager.Start(ctx, id); err != nil {
		t.Fatal(err)
	}
	const helperScript = "#!/bin/sh\\nexit 1\\n"
	script := "printf '" + helperScript + "' > \"$f\""
	setup, err := manager.Exec(ctx, id, core.Command{Path: "/bin/sh", Args: []string{"-c", "for f in /.aries-guest-noexec /.aries-guest-ok /mnt/noexec/.aries-guest-nox; do " + script + "; done; chmod 644 /.aries-guest-noexec; chmod 555 /.aries-guest-ok /mnt/noexec/.aries-guest-nox"}})
	if err != nil || setup.ExitCode != 0 {
		t.Fatalf("setup: %+v, %v", setup, err)
	}
	for name, test := range map[string]struct {
		path string
		user string
		exit int
	}{
		"absent":         {"/.aries-guest-absent", "", absent},
		"absent as user": {"/.aries-guest-absent", agentUser, absent},
		"not executable": {"/.aries-guest-noexec", "", notExecutable},
		"noexec mount":   {"/mnt/noexec/.aries-guest-nox", "", notExecutable},
		"control":        {"/.aries-guest-ok", "", usageExit},
	} {
		t.Run(name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			command := core.Command{Path: test.path, Args: []string{"process"}, Dir: "/work", StreamProtocol: true, User: test.user}
			result, err := manager.ExecStream(ctx, id, command, strings.NewReader(""), &stdout, &stderr)
			if err != nil || result.ExitCode != test.exit {
				t.Fatalf("ExecStream = %+v, %v", result, err)
			}
			t.Logf("stdout %q, stderr %q", stdout.String(), stderr.String())
		})
	}
}

func TestTerminalStream(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	manager, id := fileContainer(t, ctx, fixtureImage)
	var out, stderr bytes.Buffer
	result, err := manager.ExecStream(ctx, id, core.Command{PTY: true, Path: "sh", Args: []string{"-c", `test -t 0 && test -t 1 && test -t 2 || exit 1; read value; echo "got:$value" >&2`}}, strings.NewReader("input\n"), &out, &stderr)
	if err != nil || result.ExitCode != 0 || !strings.Contains(out.String(), "got:input") || stderr.Len() != 0 {
		t.Fatal(result, out.String(), stderr.String(), err)
	}
}
