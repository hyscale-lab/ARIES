package kubernetes

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/hyscale-lab/aries/pkg/core"
)

// streamTestTimeout fails a stalled stream test in place of a hang.
const streamTestTimeout = 5 * time.Second

// stalledLifetime is longer than a test run, so only the kill can end the
// command.
const stalledLifetime = time.Minute

// A protocol stream passes the command cap on stdout and on stderr. A command
// without the flag stops at that cap on both.
func TestExecStreamProtocolRemovesTheOutputCap(t *testing.T) {
	output := bytes.Repeat([]byte("x"), maxExecOutput+1)
	for _, test := range []struct {
		name     string
		protocol bool
		stream   string
	}{
		{name: "protocol stdout", protocol: true, stream: "stdout"},
		{name: "protocol stderr", protocol: true, stream: "stderr"},
		{name: "command stdout", stream: "stdout"},
		{name: "command stderr", stream: "stderr"},
	} {
		t.Run(test.name, func(t *testing.T) {
			manager, fake := newTestManager(t, Options{})
			fake.respond = func(ctx context.Context, _ []string, _ []byte, stdout, stderr io.Writer) error {
				target := stdout
				if test.stream == "stderr" {
					target = stderr
				}
				if _, err := target.Write(output); err != nil {
					<-ctx.Done()
					return ctx.Err()
				}
				return nil
			}
			var stdout, stderr bytes.Buffer
			result, err := manager.ExecStream(t.Context(), "aries-sandbox-abc123", core.Command{Path: "/guest", StreamProtocol: test.protocol}, nil, &stdout, &stderr)
			if test.protocol {
				got := stdout.Bytes()
				if test.stream == "stderr" {
					got = stderr.Bytes()
				}
				if err != nil || result.ExitCode != 0 || !bytes.Equal(got, output) {
					t.Fatalf("ExecStream = %+v, %v", result, err)
				}
				return
			}
			if result.ExitCode != -1 || err == nil || !strings.Contains(err.Error(), fmt.Sprintf("output exceeds %d bytes", maxExecOutput)) {
				t.Fatalf("capped ExecStream = %+v, %v", result, err)
			}
		})
	}
}

// The helper stream keeps the kubectl flags, its stdin bytes, its stderr
// stream, and the helper exit code.
func TestExecStreamProtocolKeepsFlagsInputAndExitCode(t *testing.T) {
	manager, fake := newTestManager(t, Options{})
	fake.respond = func(_ context.Context, _ []string, stdin []byte, stdout, stderr io.Writer) error {
		_, _ = stdout.Write(append([]byte("event:"), stdin...))
		_, _ = io.WriteString(stderr, "warning\ncommand terminated with exit code 1\n")
		return exitError(1)
	}
	var stdout, stderr bytes.Buffer
	command := core.Command{Path: "/guest", Args: []string{"process"}, StreamProtocol: true}
	result, err := manager.ExecStream(t.Context(), "aries-sandbox-abc123", command, strings.NewReader("launch\n"), &stdout, &stderr)
	if err != nil || result.ExitCode != 1 || stdout.String() != "event:launch\n" || stderr.String() != "warning\ncommand terminated with exit code 1\n" {
		t.Fatalf("ExecStream = %+v, %v", result, err)
	}
	want := []string{"exec", "-n", "aries", "aries-sandbox-abc123", "-c", containerName, "-i", "--", "/guest", "process"}
	if !slices.Equal(fake.calls[0], want) {
		t.Fatalf("kubectl args = %q, want %q", fake.calls[0], want)
	}
	// The bridge runs the helper as the execution user in the task workdir.
	// kubectl gets no -t: the helper opens a terminal in the sandbox, and a
	// command that asks the transport for one is refused before kubectl runs.
	asUser := core.Command{Path: "/guest", Args: []string{"process"}, Dir: "/work", User: "33:33", StreamProtocol: true}
	fake.calls = nil
	// The bridge always supplies the stdin of the helper, also when it is empty.
	if _, err := manager.ExecStream(t.Context(), "aries-sandbox-abc123", asUser, strings.NewReader(""), io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	want = []string{"exec", "-n", "aries", "aries-sandbox-abc123", "-c", containerName, "-i", "--",
		"/bin/sh", "-c", `cd "$1" || exit 126; shift; exec "$@"`, "aries-exec", "/work",
		"env", "HOME=/", "setpriv", "--reuid=33", "--regid=33", "--clear-groups", "--", "/guest", "process"}
	if !slices.Equal(fake.calls[0], want) {
		t.Fatalf("kubectl args as user = %q, want %q", fake.calls[0], want)
	}
	asUser.PTY = true
	fake.calls = nil
	if result, err := manager.ExecStream(t.Context(), "aries-sandbox-abc123", asUser, nil, io.Discard, io.Discard); !errors.Is(err, errors.ErrUnsupported) || result.ExitCode != -1 || len(fake.calls) != 0 {
		t.Fatalf("transport PTY = %+v, %v, calls %q", result, err, fake.calls)
	}

	failure := errors.New("unable to connect to the cluster")
	fake.respond = func(_ context.Context, _ []string, _ []byte, _, _ io.Writer) error {
		return failure
	}
	if result, err := manager.ExecStream(t.Context(), "aries-sandbox-abc123", command, nil, io.Discard, io.Discard); !errors.Is(err, failure) || result.ExitCode != -1 {
		t.Fatalf("transport failure = %+v, %v", result, err)
	}
}

// An exec that cannot start in the pod gives its exit code and no transport
// error, as on Docker: 127 when the file is absent, 126 when the file is not
// executable or the workdir is absent. The stand-in kubectl runs the remote
// argv on this host, so the codes are those of the host sh. The gRPC bridge
// reads them as a helper that did not start.
func TestKubectlReportsAnExecThatCannotStart(t *testing.T) {
	const (
		notExecutable             = 126
		absent                    = 127
		usageExit                 = 1
		notExecutableMode, staged = 0o644, 0o555
	)
	if os.Geteuid() == 0 {
		t.Skip("root executes a file without the executable bit")
	}
	manager := localKubectl(t)
	dir := t.TempDir()
	helper := filepath.Join(dir, guestPrefix+"helper")
	noexec := filepath.Join(dir, guestPrefix+"noexec")
	for file, mode := range map[string]fs.FileMode{helper: staged, noexec: notExecutableMode} {
		if err := os.WriteFile(file, []byte("#!/bin/sh\nexit 1\n"), mode); err != nil {
			t.Fatal(err)
		}
	}
	for name, test := range map[string]struct {
		file, workdir string
		exit          int
	}{
		"absent":         {filepath.Join(dir, guestPrefix+"absent"), dir, absent},
		"not executable": {noexec, dir, notExecutable},
		"workdir absent": {helper, filepath.Join(dir, "no-such-dir"), notExecutable},
		"control":        {helper, dir, usageExit},
	} {
		t.Run(name, func(t *testing.T) {
			command := core.Command{Path: test.file, Args: []string{"process"}, Dir: test.workdir, StreamProtocol: true}
			result, err := manager.ExecStream(t.Context(), testPod, command, strings.NewReader(""), io.Discard, io.Discard)
			if err != nil || result.ExitCode != test.exit {
				t.Fatalf("ExecStream = %+v, %v, want exit %d", result, err, test.exit)
			}
		})
	}
}

// localKubectl returns a manager whose kubectl runs the remote argv on this
// host in place of the pod.
func localKubectl(t *testing.T) *Manager {
	t.Helper()
	path := filepath.Join(t.TempDir(), "kubectl")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nwhile [ \"$1\" != -- ]; do shift; done\nshift\nexec \"$@\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	manager, err := New(Options{KubectlPath: path})
	if err != nil {
		t.Fatal(err)
	}
	return manager
}

type streamOutcome struct {
	result core.CommandResult
	err    error
}

// startHelper runs remote as the guest helper in the background, with stdin
// and stdout as pipes. It returns the stdout reader, the stdin writer, and
// the channel that reports the end of the call.
func startHelper(t *testing.T, ctx context.Context, manager *Manager, remote string) (*bufio.Reader, *os.File, <-chan streamOutcome) {
	t.Helper()
	// An OS pipe takes a small write with no reader. A broken stdin path then
	// fails at the next line, not in a blocked write.
	in, send, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	receive, out := io.Pipe()
	t.Cleanup(func() { send.Close(); in.Close(); out.Close(); receive.Close() })
	done := make(chan streamOutcome, 1)
	go func() {
		result, err := manager.ExecStream(ctx, "pod", core.Command{Path: "/bin/sh", Args: []string{"-c", remote}, StreamProtocol: true}, in, out, io.Discard)
		out.Close()
		done <- streamOutcome{result, err}
	}()
	return bufio.NewReader(receive), send, done
}

// A kubectl process carries more than the command cap to the caller.
func TestKubectlStreamCarriesOutputBeyondTheCap(t *testing.T) {
	manager := localKubectl(t)
	size := maxExecOutput + 1
	var stdout bytes.Buffer
	result, err := manager.ExecStream(t.Context(), "pod", core.Command{
		Path: "/bin/sh", Args: []string{"-c", fmt.Sprintf("head -c %d /dev/zero", size)}, StreamProtocol: true,
	}, nil, &stdout, io.Discard)
	// /dev/zero yields NUL bytes, so an untouched stream is all zero.
	if err != nil || result.ExitCode != 0 || !bytes.Equal(stdout.Bytes(), make([]byte, size)) {
		t.Fatalf("ExecStream = %+v, %v, got %d of %d bytes", result, err, stdout.Len(), size)
	}
}

// The caller writes to stdin while output streams. Stdin stays open until the
// caller ends it, and the remote side reads each write and then the EOF.
func TestKubectlStreamTakesInputAfterStartUntilEOF(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), streamTestTimeout)
	defer cancel()
	remote := `printf 'started\n'; IFS= read -r first; printf 'got:%s\n' "$first"; IFS= read -r second; printf 'got:%s\n' "$second"; if IFS= read -r third; then printf 'open\n'; else printf 'eof\n'; fi`
	lines, send, done := startHelper(t, ctx, localKubectl(t), remote)
	read := func(want string) {
		t.Helper()
		if line, err := lines.ReadString('\n'); err != nil || line != want {
			t.Fatalf("stream line = %q, %v; want %q", line, err, want)
		}
	}
	write := func(text string) {
		t.Helper()
		if _, err := io.WriteString(send, text); err != nil {
			t.Fatal(err)
		}
	}
	// Output comes between the two writes, so stdin must stay open until EOF.
	read("started\n")
	write("one\n")
	read("got:one\n")
	write("two\n")
	read("got:two\n")
	// EOF on stdin is the release signal of the helper.
	if err := send.Close(); err != nil {
		t.Fatal(err)
	}
	read("eof\n")
	outcome := <-done
	if outcome.err != nil || outcome.result.ExitCode != 0 {
		t.Fatalf("ExecStream = %+v, %v", outcome.result, outcome.err)
	}
}

// The exit code of the helper is a result. kubectl stderr stays off stdout.
// A kubectl that cannot run or dies is a transport failure.
func TestKubectlStreamPropagatesExitCodes(t *testing.T) {
	manager := localKubectl(t)
	var stdout, stderr bytes.Buffer
	result, err := manager.ExecStream(t.Context(), "pod", core.Command{
		Path: "/bin/sh", Args: []string{"-c", `printf 'event\n'; printf 'helper warning\n' >&2; exit 1`}, StreamProtocol: true,
	}, nil, &stdout, &stderr)
	if err != nil || result.ExitCode != 1 || stdout.String() != "event\n" || stderr.String() != "helper warning\n" {
		t.Fatalf("ExecStream = %+v, %v", result, err)
	}

	killed := core.Command{Path: "/bin/sh", Args: []string{"-c", "kill -9 $$"}, StreamProtocol: true}
	if result, err := manager.ExecStream(t.Context(), "pod", killed, nil, io.Discard, io.Discard); err == nil || result.ExitCode != -1 {
		t.Fatalf("killed kubectl = %+v, %v", result, err)
	}
	missing, err := New(Options{KubectlPath: filepath.Join(t.TempDir(), "missing-kubectl")})
	if err != nil {
		t.Fatal(err)
	}
	if result, err := missing.ExecStream(t.Context(), "pod", core.Command{Path: "/bin/true", StreamProtocol: true}, nil, io.Discard, io.Discard); err == nil || result.ExitCode != -1 {
		t.Fatalf("missing kubectl = %+v, %v", result, err)
	}
}

// Cancellation ends the kubectl process and returns long before the remote
// command would end.
func TestKubectlStreamEndsPromptlyOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	// The stub execs the remote command, so the PID that it prints is the kubectl process.
	remote := fmt.Sprintf("printf '%%s\\n' \"$$\"; exec sleep %d", int(stalledLifetime/time.Second))
	lines, _, done := startHelper(t, ctx, localKubectl(t), remote)
	line, err := lines.ReadString('\n')
	pid, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		t.Fatalf("stream start = %q, %v", line, err)
	}
	cancel()
	select {
	case outcome := <-done:
		if !errors.Is(outcome.err, context.Canceled) || outcome.result.ExitCode != -1 {
			t.Fatalf("ExecStream = %+v, %v", outcome.result, outcome.err)
		}
	case <-time.After(streamTestTimeout):
		t.Fatal("ExecStream did not return after cancellation")
	}
	// os/exec reaps the process before ExecStream returns.
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("kubectl process %d is still present: %v", pid, err)
	}
}
