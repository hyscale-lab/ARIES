//go:build offline

package driver

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	server "github.com/hyscale-lab/aries/pkg/bridge/grpc"
	"github.com/hyscale-lab/aries/pkg/bridge/target"
	"github.com/hyscale-lab/aries/pkg/bridge/testdata/b7/check"
	"github.com/hyscale-lab/aries/pkg/core"
)

const (
	// missingAccount is the exit of getent for a UID without an account entry.
	missingAccount = 2
	// tail is the number of trace lines that a failed script reports.
	tail = 6
	// executable is the mode of a placed helper. notExecutable makes it fail to start.
	executable    = 0o555
	notExecutable = 0o644
)

// host stands in for the backend of a cluster: the helper runs on this host.
// It answers the two account probes and runs each other command as the
// Kubernetes backend does, with setpriv for a user other than root.
type host struct {
	helper, home, user, broken, stage, placed string
}

var accounts = map[string]func(home string) string{
	"0":  func(home string) string { return "root:x:0:0:root:" + home + ":/bin/sh" },
	"33": func(string) string { return "www-data:x:33:33:www-data:/var/www:/usr/sbin/nologin" },
}

func (h *host) ValidateBridgeTarget(context.Context, core.BridgeTarget) error { return nil }

func (h *host) StatFile(_ context.Context, _, path string) (fs.FileInfo, error) { return os.Stat(path) }

func (h *host) OpenFile(_ context.Context, _, path string) (io.ReadCloser, fs.FileInfo, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		f.Close()
		if err == nil {
			err = syscall.EISDIR
		}
		return nil, info, err
	}
	return f, info, nil
}

// WriteFile lands the bytes by rename when the content has exactly size bytes.
func (h *host) WriteFile(_ context.Context, _, path string, content io.Reader, size int64, _ string) (bool, error) {
	data, err := io.ReadAll(content)
	if err != nil {
		return false, err
	}
	if int64(len(data)) != size {
		return false, errWriteStream
	}
	created := false
	if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		created = true
	}
	stage, err := os.CreateTemp(filepath.Dir(path), ".aries-tmp-*")
	if err != nil {
		return created, err
	}
	_, err = stage.Write(data)
	closeErr := stage.Close()
	if err == nil {
		err = os.Rename(stage.Name(), path)
	}
	if err != nil {
		os.Remove(stage.Name())
	}
	return created, errors.Join(err, closeErr)
}

var errWriteStream = errors.New("write stream does not match its header")

func (h *host) ExecStream(ctx context.Context, _ string, cmd core.Command, in io.Reader, out, errout io.Writer) (core.CommandResult, error) {
	started := time.Now()
	switch cmd.Path {
	case "/usr/bin/id":
		fmt.Fprintln(out, "0")
	case "/usr/bin/getent":
		line := accounts[cmd.Args[1]]
		if line == nil {
			return core.CommandResult{ExitCode: missingAccount}, nil
		}
		fmt.Fprintln(out, line(h.home))
	default:
		// The same remote argv as the Kubernetes backend builds.
		args := append([]string{cmd.Path}, cmd.Args...)
		if cmd.User != "" && cmd.User != "0:0" {
			uid, gid, _ := strings.Cut(cmd.User, ":")
			args = append([]string{"env", "HOME=/", "setpriv", "--reuid=" + uid, "--regid=" + gid, "--clear-groups", "--"}, args...)
		}
		if cmd.Dir != "" {
			args = append([]string{"/bin/sh", "-c", `cd "$1" || exit 126; shift; exec "$@"`, "aries-exec", cmd.Dir}, args...)
		}
		command := exec.CommandContext(ctx, args[0], args[1:]...)
		command.Dir, command.Stdout, command.Stderr = cmd.Dir, out, errout
		if in != nil {
			pipe, err := command.StdinPipe()
			if err != nil {
				return core.CommandResult{ExitCode: -1}, err
			}
			go func() {
				_, _ = io.Copy(pipe, in)
				_ = pipe.Close()
			}()
		}
		err := command.Run()
		if ctx.Err() != nil {
			return core.CommandResult{ExitCode: -1}, context.Cause(ctx)
		}
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return core.CommandResult{ExitCode: exit.ExitCode(), Duration: time.Since(started)}, nil
		}
		if err != nil {
			return core.CommandResult{ExitCode: -1}, err
		}
	}
	return core.CommandResult{}, nil
}

func (h *host) PrepareGuest(context.Context, string) (string, error) {
	h.placed = filepath.Join(h.stage, ".aries-guest-"+rand.Text())
	if h.broken == "absent" {
		return h.placed, nil
	}
	binary, err := os.ReadFile(h.helper)
	if err != nil {
		return "", err
	}
	mode := fs.FileMode(executable)
	if h.broken == "noexec" {
		mode = notExecutable
	}
	return h.placed, os.WriteFile(h.placed, binary, mode)
}

func (h *host) RemoveGuest(_ context.Context, _, name string) error {
	if err := os.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if _, err := os.Lstat(name); !errors.Is(err, fs.ErrNotExist) {
		return errors.New("helper file remains")
	}
	return nil
}

// broken lists the helper files that cannot start for a phase.
func broken(phase string) []string {
	if phase == "refused" {
		return []string{"absent", "noexec"}
	}
	return []string{""}
}

// TestOffline runs each probe phase against the candidate bridge on loopback,
// with the helper on this host. It shows the Kubernetes column of the
// compatibility map without a cluster, except for the kubelet itself.
func TestOffline(t *testing.T) {
	helper, binary := os.Getenv("LOCAL_GUEST"), os.Getenv("LOCAL_PROBE")
	if helper == "" || binary == "" {
		t.Skip("requires LOCAL_GUEST and LOCAL_PROBE")
	}
	// The legacy files phase needs the staging of the real backend, so it runs on the cluster only.
	for _, phase := range []string{"routes", "api", "exec", "loss", "release", "guest", "place", "refused", "nonroot", "relative"} {
		for _, state := range broken(phase) {
			t.Run(phase+state, func(t *testing.T) {
				offline(t, phase, state, helper, binary)
			})
		}
	}
}

func offline(t *testing.T, phase, state, helper, binary string) {
	const id = "sandbox"
	ctx, cancel := context.WithTimeout(t.Context(), probeWait)
	defer cancel()
	check.Root = t.TempDir()
	run := func(script string) string {
		t.Helper()
		// -x prints each line, so a failure shows the line that failed.
		cmd := exec.CommandContext(ctx, "/bin/sh", "-xec", script)
		cmd.Dir = check.Root
		var out, trace bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &trace
		if err := cmd.Run(); err != nil {
			lines := strings.Split(trace.String(), "\n")
			t.Fatalf("script failed: %v after: %s", err, strings.Join(lines[max(len(lines)-tail, 0):], " | "))
		}
		return strings.TrimSpace(out.String())
	}
	if seeded(phase) {
		run(check.Seed)
	}
	b := &host{helper: helper, home: filepath.Join(check.Root, "home"), stage: t.TempDir(), user: check.ExecUser(phase), broken: state}
	grant, err := target.New(ctx, core.BridgeTarget{RunID: "offline", TaskID: phase, SandboxID: id, RuntimeID: id, Backend: backend, Workdir: check.Root, ExecUser: b.user}, b)
	must(t, err)
	m, err := server.New(server.Options{SandboxID: id, OutputDir: t.TempDir(), ResolveListen: func(context.Context) (core.BridgeListen, error) { return core.BridgeListen{BindHost: "127.0.0.1"}, nil }})
	must(t, err)
	own(t, m.Stop)
	ep, err := m.StartTarget(ctx, grant)
	must(t, err)
	cmd := exec.CommandContext(ctx, binary, "-test.v", "-test.run=^TestProbe$")
	cmd.Env = append(os.Environ(), "B7_PHASE="+phase, "B7_ADDR="+ep.Address, "B7_ROOT="+check.Root, "B7_HOME="+b.home)
	cmd.Stderr = os.Stderr
	var release func()
	if phase == "release" {
		// The cluster stops the harness pod first. Here the bridge ends the grant.
		release = func() { must(t, stop(m.Stop)) }
	}
	if err := runProbe(t, cmd, cancel, phase, release); err != nil {
		t.Errorf("%s probe failed: %v", phase, err)
	}
	must(t, stop(m.Stop))
	switch phase {
	case "api":
		run(check.AfterAPI)
	case "guest":
		run(check.AfterGuest)
	case "loss":
		// One launch: the lost connection did not start the command again.
		if got := run("cat " + check.Root + "/invocations"); got != "start" {
			t.Fatal("launch count", got)
		}
	}
	if b.placed != "" {
		if _, err := os.Lstat(b.placed); !errors.Is(err, fs.ErrNotExist) {
			t.Fatal("helper file remains after release", b.placed)
		}
		t.Log("helper file absent after release", b.placed)
	}
	sealed(t, ep.LogPaths[0], phase, id)
}
