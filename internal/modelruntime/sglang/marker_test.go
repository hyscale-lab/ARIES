package sglang

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/hyscale-lab/aries/internal/procstat"
)

// testRunID names the run in the servers these tests start. It holds the test
// process's ID, so two test processes on one host do not find each other's
// servers. Tests that look for marked servers add a suffix of their own, since
// another ARIES on this host may have marked servers of its own.
var testRunID = fmt.Sprintf("20261208T000000.000000000Z-sglang-test-%d", os.Getpid())

func TestStartMarksTheServerWithItsRun(t *testing.T) {
	t.Setenv("ARIES_RUN", "inherited")
	t.Setenv("ARIES_MANAGED", "false")
	output := t.TempDir()
	runtime, err := New(Options{RunID: testRunID, Executable: helper(t, "env"), ConfigPath: "config", OutputDir: output, BaseURL: "http://127.0.0.1:30000/v1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := runtime.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	<-runtime.Done()
	raw, err := os.ReadFile(filepath.Join(output, "sglang", "stdout.log"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(raw), "\n")
	if !slices.Contains(lines, "ARIES_MANAGED=true") || !slices.Contains(lines, "ARIES_RUN="+testRunID) {
		t.Fatalf("the server's environment lacks its markers: %q", raw)
	}
	if slices.Contains(lines, "ARIES_RUN=inherited") || slices.Contains(lines, "ARIES_MANAGED=false") {
		t.Fatalf("inherited markers survived: %q", raw)
	}
	if entries, err := os.ReadDir(filepath.Join(output, "sglang")); err != nil || len(entries) != 2 {
		t.Fatalf("the run directory holds more than the server's logs: %v %v", entries, err)
	}
}

func TestNewNeedsTheRunID(t *testing.T) {
	for _, runID := range []string{"", "a\x00b"} {
		if _, err := New(Options{RunID: runID, Executable: helper(t, "exit 0"), ConfigPath: "config", OutputDir: t.TempDir(), BaseURL: "http://127.0.0.1:30000/v1"}); err == nil {
			t.Fatalf("run ID %q was accepted", runID)
		}
	}
}

func TestStopMarkedServerEndsTheGroupARunLeft(t *testing.T) {
	runID := testRunID + "-left"
	runtime, err := New(Options{RunID: runID, Executable: helper(t, "sleep 60 & wait"), ConfigPath: "config", OutputDir: t.TempDir(), BaseURL: "http://127.0.0.1:30000/v1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := runtime.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	pid := runtime.command.Process.Pid
	servers := waitForMarkedServers(t, runID, 1)
	if want := []MarkedServer{{Group: pid, Run: runID}}; !slices.Equal(servers, want) {
		t.Fatalf("servers=%+v want=%+v", servers, want)
	}
	if every, err := MarkedServers(""); err != nil || !slices.Contains(every, servers[0]) {
		t.Fatalf("every run's servers=%+v err=%v", every, err)
	}
	if other, err := MarkedServers(runID + "-other"); err != nil || len(other) != 0 {
		t.Fatalf("another run's servers=%+v err=%v", other, err)
	}
	// Only the markers are used, as by a cleanup after ARIES was killed.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := StopMarkedServer(ctx, servers[0], time.Second); err != nil {
		t.Fatal(err)
	}
	select {
	case <-runtime.Done():
	case <-time.After(forcedProcessWait):
		t.Fatal("the runtime did not observe the exit")
	}
	waitForGroupToEnd(t, pid)
	if left, err := MarkedServers(runID); err != nil || len(left) != 0 {
		t.Fatalf("after the stop: servers=%+v err=%v", left, err)
	}
	if err := StopMarkedServer(ctx, servers[0], time.Second); err != nil {
		t.Fatalf("a repeated stop: %v", err)
	}
}

func TestStopMarkedServerForcesAServerThatIgnoresSIGTERM(t *testing.T) {
	runID := testRunID + "-stubborn"
	runtime, err := New(Options{RunID: runID, Executable: helper(t, "trap '' TERM; while :; do sleep 1; done"), ConfigPath: "config", OutputDir: t.TempDir(), BaseURL: "http://127.0.0.1:30000/v1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := runtime.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	servers := waitForMarkedServers(t, runID, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := StopMarkedServer(ctx, servers[0], 200*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	<-runtime.Done()
	waitForGroupToEnd(t, servers[0].Group)
}

func TestMarkedServersIgnoreUnmarkedProcesses(t *testing.T) {
	runID := testRunID + "-unmarked"
	start := func(environment ...string) *exec.Cmd {
		command := exec.Command("sleep", "60")
		command.Env = append([]string{"PATH=/usr/bin:/bin"}, environment...)
		command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		if err := command.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = command.Process.Kill(); _ = command.Wait() })
		// Until it has executed, a process shows no environment and would pass
		// for unmarked whatever it carries.
		waitForEnvironment(t, command.Process.Pid)
		return command
	}
	start()
	start("ARIES_RUN=" + runID)
	start("ARIES_MANAGED=false", "ARIES_RUN="+runID)
	start("ARIES_MANAGED=true")
	marked := start("ARIES_MANAGED=true", "ARIES_RUN="+runID)
	servers, err := MarkedServers(runID)
	if err != nil || len(servers) != 1 || servers[0].Group != marked.Process.Pid {
		t.Fatalf("servers=%+v err=%v; only %d carries both markers", servers, err, marked.Process.Pid)
	}
}

func TestStopMarkedServerLeavesAnUnmarkedGroupAlone(t *testing.T) {
	// cat exits 0 once its input closes, so its exit status shows whether it
	// was signaled. Signal 0 cannot: a signaled child stays a zombie until it is
	// waited for, and signal 0 still reaches a zombie.
	other := exec.Command("cat")
	other.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	input, err := other.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = other.Process.Kill(); _ = other.Wait() })
	// As if the server's group ID had been reused by a process ARIES did not start.
	if err := StopMarkedServer(context.Background(), MarkedServer{Group: other.Process.Pid, Run: testRunID}, time.Second); err != nil {
		t.Fatal(err)
	}
	if err := input.Close(); err != nil {
		t.Fatal(err)
	}
	if err := other.Wait(); err != nil {
		t.Fatalf("an unmarked group was signaled: %v", err)
	}
	if err := StopMarkedServer(context.Background(), MarkedServer{Group: syscall.Getpgrp(), Run: testRunID}, time.Second); err == nil {
		t.Fatal("cleanup would signal its own process group")
	}
}

// waitForEnvironment waits until a started process shows its environment,
// which it does only once it has executed.
func waitForEnvironment(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		environment, err := procstat.Environment(pid)
		if err == nil && len(environment) != 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("process %d shows no environment: %v", pid, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// waitForMarkedServers waits until run's markers name want process groups: a
// started process shows its environment only once it has executed.
func waitForMarkedServers(t *testing.T, run string, want int) []MarkedServer {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		servers, err := MarkedServers(run)
		if err != nil {
			t.Fatal(err)
		}
		if len(servers) == want {
			return servers
		}
		if time.Now().After(deadline) {
			t.Fatalf("marked servers of %s: %+v, want %d", run, servers, want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// waitForGroupToEnd waits for the last live process of a group to exit. It
// counts live processes through procstat, as the cleanup itself does: signal
// zero also succeeds for a process that has exited and waits to be reaped, and
// StopMarkedServer does not promise that such a process is gone. A grandchild
// the shell left behind is reparented and reaped a moment after the stop.
func waitForGroupToEnd(t *testing.T, group int) {
	t.Helper()
	deadline := time.Now().Add(forcedProcessWait)
	for {
		live, err := liveGroupMembers(group)
		if err != nil {
			t.Fatal(err)
		}
		if len(live) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the server's group still runs %v", live)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// liveGroupMembers lists the processes of a group that have not exited.
func liveGroupMembers(group int) ([]int, error) {
	pids, err := procstat.PIDs()
	if err != nil {
		return nil, err
	}
	var live []int
	for _, pid := range pids {
		if pgid, alive, err := procstat.ProcessGroup(pid); err == nil && alive && pgid == group {
			live = append(live, pid)
		}
	}
	return live, nil
}
