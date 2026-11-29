package bridge

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync/atomic"
	"time"

	"github.com/hyscale-lab/aries/pkg/bridge/internal/bridgekit"
	"github.com/hyscale-lab/aries/pkg/bridge/internal/codexreplay"
	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/replay"
	"github.com/hyscale-lab/aries/pkg/runner"
)

const (
	wrapperReadyTimeout = 10 * time.Second
	wrapperJoinTimeout  = 5 * time.Second
	wrapperOwnerOutput  = 1 << 10
	wrapperReadyFrame   = "{\"ready\":true}\n"
	wrapperJoinedFrame  = "{\"joined\":true}\n"
)

var errWrapperReadiness = errors.New("wrapper owner sent invalid readiness")

// Only the owner command writes the join frame, after Node exits and stdin is at EOF.
const wrapperOwnerScript = `
[[ "$("$2" --version)" == "$6" && -r "$3" && -r "$7" && -x "$5" ]] || exit 1
/bin/mkdir -m 700 -- "$1" || exit 1
trap '/bin/rm -rf -- "$1"' EXIT
"$2" "$3" "$4" "$5" || exit 1
eof_probe_seconds=0.1
if IFS= read -r -t "$eof_probe_seconds" unexpected; then
    exit 1
else
    [[ "$?" == 1 && -z "$unexpected" ]] || exit 1
fi
/bin/rm -rf -- "$1" || exit 1
trap - EXIT
printf '%s\n' '{"joined":true}'
`

// PrepareReplay selects staging from the revalidated plan before Start.
func (s *Session) PrepareReplay(plan replay.Plan) error {
	if !plan.HasWrapper() {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started || s.stopped || s.wrapperOwner != nil || s.service.options.Staging != nil {
		return errors.New("bridge session cannot select wrapper staging")
	}
	if !plan.SkipResponseCheck || plan.ATIF == nil || s.service.transport != "grpc" || s.service.options.Launch.Config.Backend != "docker" {
		return errors.New("Harbor wrapper replay requires unchecked replay and a Docker gRPC bridge")
	}
	s.wrapperOwner = &replayWrapperOwner{}
	return nil
}

type replayWrapperOwner struct {
	stdin          *io.PipeWriter
	cancel         context.CancelFunc
	done           chan struct{}
	closing        atomic.Bool
	invalidControl atomic.Bool
	exitErr        error
}

func (o *replayWrapperOwner) Stage(ctx context.Context, sandbox runner.Sandbox, target core.BridgeTarget) error {
	executor, ok := sandbox.(runner.StreamExecutor)
	if !ok || target.Backend != "docker" {
		return errors.New("Harbor wrapper replay requires Docker streaming sandbox execution")
	}
	stdin, owner := io.Pipe()
	lifetime, cancel := context.WithCancel(context.WithoutCancel(ctx))
	o.stdin, o.cancel, o.done = owner, cancel, make(chan struct{})
	control := &wrapperControl{ready: make(chan struct{}), closing: &o.closing, invalid: &o.invalidControl}
	cmd := core.Command{
		Path: bridgekit.RemoteShellPath,
		Args: []string{"-c", wrapperOwnerScript, "--", codexreplay.SocketDir, codexreplay.Node, codexreplay.Supervisor,
			codexreplay.Socket, codexreplay.Codex, codexreplay.NodeVersion, codexreplay.Runner},
		Dir: target.Workdir, User: target.ExecUser, OutputLimitBytes: wrapperOwnerOutput,
	}
	go func() {
		defer close(o.done)
		defer stdin.Close()
		defer cancel()
		result, err := executor.ExecStream(lifetime, cmd, stdin, control, io.Discard)
		switch {
		case err != nil:
			o.exitErr = fmt.Errorf("wrapper owner attachment failed: %w", err)
		case result.ExitCode != 0:
			o.exitErr = fmt.Errorf("wrapper owner exited with status %d", result.ExitCode)
		case !control.joined:
			o.exitErr = errors.New("wrapper owner join is unconfirmed")
		}
	}()
	readyCtx, stop := context.WithTimeout(ctx, wrapperReadyTimeout)
	defer stop()
	select {
	case <-control.ready:
		if o.invalidControl.Load() {
			return errWrapperReadiness
		}
		select {
		case <-o.done:
			return errors.Join(errors.New("wrapper owner exited during readiness"), o.exitErr)
		default:
			return readyCtx.Err()
		}
	case <-o.done:
		return errors.Join(errors.New("wrapper owner exited before readiness"), o.exitErr)
	case <-readyCtx.Done():
		return fmt.Errorf("wait for wrapper owner readiness: %w", readyCtx.Err())
	}
}

func (o *replayWrapperOwner) Remove(ctx context.Context, _ runner.Sandbox, _ core.BridgeTarget) error {
	if o.stdin == nil {
		return nil
	}
	if !o.closing.Swap(true) {
		_ = o.stdin.Close()
	}
	wait, cancel := context.WithTimeout(ctx, wrapperJoinTimeout)
	defer cancel()
	select {
	case <-o.done:
		return o.exitErr
	case <-wait.Done():
		o.cancel()
		return fmt.Errorf("wrapper owner join is unconfirmed: %w", wait.Err())
	}
}

type wrapperControl struct {
	ready      chan struct{}
	closing    *atomic.Bool
	transcript string
	sent       bool
	invalid    *atomic.Bool
	joined     bool
}

func (c *wrapperControl) Write(p []byte) (int, error) {
	if c.invalid.Load() {
		return len(p), nil
	}
	const full = wrapperReadyFrame + wrapperJoinedFrame
	invalid := true
	if len(p) <= len(full)-len(c.transcript) {
		c.transcript += string(p)
		if c.closing.Load() {
			invalid = !strings.HasPrefix(full, c.transcript) && !strings.HasPrefix(wrapperJoinedFrame, c.transcript)
		} else {
			invalid = !strings.HasPrefix(wrapperReadyFrame, c.transcript)
		}
	}
	if invalid {
		c.invalid.Store(true)
	}
	if !c.sent && (invalid || strings.HasPrefix(c.transcript, wrapperReadyFrame)) {
		close(c.ready)
		c.sent = true
	}
	c.joined = !invalid && (c.transcript == full || c.transcript == wrapperJoinedFrame)
	return len(p), nil
}
