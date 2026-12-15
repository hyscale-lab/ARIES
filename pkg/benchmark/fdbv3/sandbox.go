package fdbv3

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/runner"
)

// Package-level vars so tests can shrink the readiness bound.
var (
	toolServerReadyAttempts = 60
	toolServerReadyDelay    = 500 * time.Millisecond
)

// toolServerStartScript clears the private directory, then backgrounds the
// tool server, reparented to the sandbox's PID 1 when the shell exits. Its
// values arrive positionally: $1 directory, $2 port, $3 call log, $4 server
// log.
const toolServerStartScript = `rm -rf -- "$1" && mkdir -p -m 700 -- "$1" && ` +
	`nohup python3 -I /opt/fdbv3/tool_server.py --host 0.0.0.0 --port "$2" --log "$3" >"$4" 2>&1 &`

// toolServerHealthProgram exits 0 once the server answers its health route.
const toolServerHealthProgram = `import sys, urllib.request
urllib.request.urlopen(sys.argv[1], timeout=2).read()`

// startToolServer starts the MCP tool server and proves its call log absent
// before any harness can reach the server: every line Evaluate reads was
// written after preparation.
func startToolServer(ctx context.Context, sandbox runner.Sandbox) error {
	port := strconv.Itoa(ToolServerPort)
	started, err := sandbox.Exec(ctx, core.Command{
		Path: "/bin/sh",
		Args: []string{"-c", toolServerStartScript, "aries-fdbv3-tools", privateRoot, port, callLogPath, serverLogPath},
	})
	if err != nil {
		return fmt.Errorf("start fdbv3 tool server: %w", err)
	}
	if started.ExitCode != 0 {
		return fmt.Errorf("start fdbv3 tool server: exit code %d: %s", started.ExitCode, strings.TrimSpace(started.Stderr))
	}
	healthURL := "http://127.0.0.1:" + port + "/health"
	ready := false
	for attempt := 0; attempt < toolServerReadyAttempts; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return fmt.Errorf("await fdbv3 tool server: %w", ctx.Err())
			case <-time.After(toolServerReadyDelay):
			}
		}
		probed, err := sandbox.Exec(ctx, core.Command{
			Path: "/usr/local/bin/python3", Args: []string{"-I", "-c", toolServerHealthProgram, healthURL},
		})
		if err == nil && probed.ExitCode == 0 {
			ready = true
			break
		}
	}
	if !ready {
		return errors.New("fdbv3 tool server did not become ready before the bound (see " + serverLogPath + " in the sandbox)")
	}
	const absencePredicate = `[ ! -e "$1" ] && [ ! -L "$1" ]`
	probed, err := sandbox.Exec(ctx, core.Command{Path: "/bin/sh", Args: []string{"-c", absencePredicate, "aries-fdbv3-log-absence", callLogPath}})
	if err != nil {
		return fmt.Errorf("confirm fdbv3 call log absent before harness: %w", err)
	}
	if probed.ExitCode != 0 {
		return errors.New("fdbv3 call log exists before the harness started")
	}
	return nil
}
