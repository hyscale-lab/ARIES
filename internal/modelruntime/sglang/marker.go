package sglang

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/hyscale-lab/aries/internal/procstat"
)

// The managed server's environment carries these markers, as a run's Docker
// containers carry the aries.managed and aries.run labels. The server runs in a
// process group of its own and outlives an ARIES that is killed; `aries
// cleanup` finds it by its markers in /proc, so it needs nothing from the
// run's directory.
const (
	managedEnv = "ARIES_MANAGED"
	runEnv     = "ARIES_RUN"
)

// markerEnvironment marks a server that the run runID starts.
func markerEnvironment(runID string) []string {
	return []string{managedEnv + "=true", runEnv + "=" + runID}
}

// MarkedServer is a process group whose members carry the managed server's
// markers, and the run named in them.
type MarkedServer struct {
	Group int
	Run   string
}

// MarkedServers lists the process groups whose members carry the managed
// server's markers: those of runID, or of every run if runID is empty. Linux
// shows a process's environment only to its own user, so only this user's
// servers are found. This process's own group is never listed.
func MarkedServers(runID string) ([]MarkedServer, error) {
	pids, err := procstat.PIDs()
	if err != nil {
		return nil, err
	}
	own := syscall.Getpgrp()
	runs := make(map[int]string)
	for _, pid := range pids {
		run, marked := markedRun(pid)
		if !marked || (runID != "" && run != runID) {
			continue
		}
		// A process that exits between the two reads is no longer a server.
		group, alive, err := procstat.ProcessGroup(pid)
		if err != nil || !alive || group <= 1 || group == own {
			continue
		}
		runs[group] = run
	}
	servers := make([]MarkedServer, 0, len(runs))
	for group, run := range runs {
		servers = append(servers, MarkedServer{Group: group, Run: run})
	}
	sort.Slice(servers, func(i, j int) bool { return servers[i].Group < servers[j].Group })
	return servers, nil
}

// StopMarkedServer ends a marked process group as Stop ends the server:
// SIGTERM, SIGKILL once grace has passed, and confirmation that no member
// carrying the server's markers remains. A group without such a member is not
// signaled, so it is safe to repeat, and a group ID that a later process
// reuses is left alone.
func StopMarkedServer(ctx context.Context, server MarkedServer, grace time.Duration) error {
	if server.Group <= 1 || server.Group == syscall.Getpgrp() {
		return fmt.Errorf("process group %d is not a managed SGLang server", server.Group)
	}
	for _, step := range []struct {
		signal syscall.Signal
		wait   time.Duration
	}{{syscall.SIGTERM, grace}, {syscall.SIGKILL, forcedProcessWait}} {
		if marked, err := groupMarked(server); err != nil || !marked {
			return err
		}
		if err := syscall.Kill(-server.Group, step.signal); err != nil && !errors.Is(err, syscall.ESRCH) {
			return fmt.Errorf("signal managed SGLang process group %d: %w", server.Group, err)
		}
		deadline := time.Now().Add(step.wait)
		for time.Now().Before(deadline) {
			if marked, err := groupMarked(server); err != nil || !marked {
				return err
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(50 * time.Millisecond):
			}
		}
	}
	return fmt.Errorf("managed SGLang process group %d remains after SIGKILL", server.Group)
}

// groupMarked reports whether a live member of the server's process group
// carries its markers.
func groupMarked(server MarkedServer) (bool, error) {
	pids, err := procstat.PIDs()
	if err != nil {
		return false, err
	}
	for _, pid := range pids {
		group, alive, err := procstat.ProcessGroup(pid)
		if err != nil || !alive || group != server.Group {
			continue
		}
		if run, marked := markedRun(pid); marked && run == server.Run {
			return true, nil
		}
	}
	return false, nil
}

// markedRun reports the run named in a process's markers. A process whose
// environment cannot be read, because it has exited or belongs to another
// user, carries none.
func markedRun(pid int) (string, bool) {
	environment, err := procstat.Environment(pid)
	if err != nil {
		return "", false
	}
	managed, run := false, ""
	for _, entry := range environment {
		name, value, _ := strings.Cut(entry, "=")
		switch name {
		case managedEnv:
			managed = value == "true"
		case runEnv:
			run = value
		}
	}
	return run, managed && run != ""
}
