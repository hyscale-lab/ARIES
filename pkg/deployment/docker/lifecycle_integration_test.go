//go:build integration

package docker

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/runner"
)

func TestCommandLaunchEvidence(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	manager, id := fileContainer(t, ctx, fixtureImage)
	if _, err := manager.StartCommand(ctx, id, core.Command{Path: "/no-such-e1-program"}, false); err == nil {
		t.Fatal("confirmed a missing executable")
	}
	handle, err := manager.StartCommand(ctx, id, core.Command{Path: "sh", Args: []string{"-c", "exit 127"}}, false)
	if err != nil {
		t.Fatal(err)
	}
	result, err := handle.Wait(io.Discard, io.Discard)
	if err != nil || result.ExitCode != 127 {
		t.Fatalf("fast exit with input open: %+v, %v", result, err)
	}
	handle, err = manager.StartCommand(ctx, id, core.Command{Path: "sh", Args: []string{"-c", "exit 126"}}, false)
	if err != nil {
		t.Fatal(err)
	}
	result, err = handle.Wait(nil, nil)
	if err != nil || result.ExitCode != 126 {
		t.Fatalf("genuine exit 126: %+v, %v", result, err)
	}
}

func TestCommandLifecycle(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	manager, id := fileContainer(t, ctx, fixtureImage)
	start := func(ctx context.Context, script string, pty bool) runner.CommandHandle {
		t.Helper()
		h, err := manager.StartCommand(ctx, id, core.Command{Path: "sh", Args: []string{"-c", script}}, pty)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}

	a := start(ctx, `echo ready; cat; echo EOF; while ! test -f /tmp/release; do sleep .1; done; echo diagnostic >&2; exit 23`, false)
	reader, writer := io.Pipe()
	defer reader.Close()
	lines := bufio.NewReader(reader)
	var stderr bytes.Buffer
	done := make(chan error, 1)
	go func() {
		result, err := a.Wait(writer, &stderr)
		if err == nil && result.ExitCode != 23 {
			err = errors.New("expected exit 23")
		}
		_ = writer.CloseWithError(err)
		done <- err
	}()
	line := func(want string) {
		t.Helper()
		got, err := lines.ReadString('\n')
		if err != nil || got != want+"\n" {
			t.Fatalf("want %q, got %q: %v", want, got, err)
		}
	}
	line("ready")
	b := start(ctx, `echo B; exit 7`, false)
	var stdout bytes.Buffer
	result, err := b.Wait(&stdout, nil)
	if err != nil || result.ExitCode != 7 || stdout.String() != "B\n" {
		t.Fatalf("sibling exited with input open: %+v, %q, %v", result, stdout.Bytes(), err)
	}
	if _, err := io.WriteString(a, "live\n"); err != nil {
		t.Fatal(err)
	}
	line("live")
	if err := a.CloseStdin(); err != nil {
		t.Fatal(err)
	}
	line("EOF")
	if err := a.CloseStdin(); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Write([]byte("late")); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("write after EOF: %v", err)
	}
	sibling := start(ctx, `read -r value; echo "$value"; touch /tmp/release`, false)
	if a.SupportsInterrupt() || !errors.Is(a.Interrupt(), errors.ErrUnsupported) {
		t.Fatal("Docker advertised or accepted an interrupt")
	}
	if _, err := io.WriteString(sibling, "sibling\n"); err != nil {
		t.Fatal(err)
	}
	stdout.Reset()
	result, err = sibling.Wait(&stdout, nil)
	if err != nil || result.ExitCode != 0 || stdout.String() != "sibling\n" {
		t.Fatalf("sibling: %+v, %q, %v", result, stdout.Bytes(), err)
	}
	if err := <-done; err != nil || stderr.String() != "diagnostic\n" {
		t.Fatalf("pipe finish: %q, %v", stderr.Bytes(), err)
	}

	terminal := start(ctx, `test -t 0 && test -t 1 && test -t 2 || exit 1; echo out; echo err >&2`, true)
	if err := terminal.CloseStdin(); !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("terminal pipe EOF: %v", err)
	}
	stdout.Reset()
	stderr.Reset()
	result, err = terminal.Wait(&stdout, &stderr)
	if err != nil || result.ExitCode != 0 || strings.ReplaceAll(stdout.String(), "\r\n", "\n") != "out\nerr\n" || stderr.Len() != 0 {
		t.Fatalf("terminal: %+v, %q, %q, %v", result, stdout.Bytes(), stderr.Bytes(), err)
	}

	childCtx, stop := context.WithCancel(ctx)
	live := start(childCtx, `sleep 10`, false)
	stop()
	result, err = live.Wait(nil, nil)
	if !errors.Is(err, context.Canceled) || result.ExitCode != -1 {
		t.Fatalf("cancel returned an exit: %+v, %v", result, err)
	}
}
