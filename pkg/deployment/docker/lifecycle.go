package docker

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/runner"
	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/events"
	"github.com/moby/moby/client"
)

type commandHandle struct {
	ctx         context.Context
	cancel      context.CancelFunc
	stopClose   func() bool
	client      dockerClient
	id          string
	attached    client.ExecAttachResult
	started     time.Time
	outputLimit int
	pty         bool
	inputClosed bool
	inputBytes  int
}

func (manager *Manager) StartCommand(ctx context.Context, id string, command core.Command, pty bool) (runner.CommandHandle, error) {
	if err := validateCommand(command); err != nil {
		return nil, err
	}
	if len(command.Stdin) != 0 {
		return nil, errors.New("supply streaming stdin through the command handle")
	}
	var cancel context.CancelFunc
	if command.Timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, command.Timeout)
	} else {
		ctx, cancel = context.WithCancel(ctx)
	}
	h := &commandHandle{client: manager.client, ctx: ctx, cancel: cancel, pty: pty, started: time.Now(), outputLimit: command.OutputLimitBytes}
	if h.outputLimit == 0 {
		h.outputLimit = maxExecOutput
	}
	var err error
	h.id, h.attached, err = (&execution{manager.client, id}).attach(ctx, command, true, pty)
	if err != nil {
		cancel()
		return nil, err
	}
	h.stopClose = context.AfterFunc(ctx, h.attached.Close)
	if err := h.confirmLaunch(); err != nil {
		h.close()
		return nil, err
	}
	return h, nil
}

func (h *commandHandle) close() {
	h.stopClose()
	h.attached.Close()
	h.cancel()
}

func (h *commandHandle) confirmLaunch() error {
	// The daemon sets Running before it starts the executable. Inspect reports
	// a positive PID only after the runtime starts it, even for fast exits.
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		state, err := h.client.ExecInspect(h.ctx, h.id, client.ExecInspectOptions{})
		if err != nil {
			return fmt.Errorf("inspect Docker exec launch: %w", err)
		}
		if state.PID > 0 {
			return h.ctx.Err()
		}
		if !state.Running && state.ExitCode != 0 {
			return fmt.Errorf("Docker exec failed before launch (status %d)", state.ExitCode)
		}
		select {
		case <-h.ctx.Done():
			return h.ctx.Err()
		case <-ticker.C:
		}
	}
}

func (h *commandHandle) Write(p []byte) (int, error) {
	if h.inputClosed {
		return 0, io.ErrClosedPipe
	}
	if len(p) > maxExecInput-h.inputBytes {
		return 0, fmt.Errorf("Docker exec stdin exceeds %d bytes", maxExecInput)
	}
	n, err := h.attached.Conn.Write(p)
	h.inputBytes += n
	return n, err
}

func (h *commandHandle) CloseStdin() error {
	if h.pty {
		return errors.ErrUnsupported
	}
	if h.inputClosed {
		return nil
	}
	conn, ok := h.attached.Conn.(client.CloseWriter)
	if !ok {
		return errors.ErrUnsupported
	}
	if err := conn.CloseWrite(); err != nil {
		return err
	}
	h.inputClosed = true
	return nil
}

func (*commandHandle) SupportsInterrupt() bool    { return false }
func (*commandHandle) Interrupt() error           { return errors.ErrUnsupported }
func (h *commandHandle) Context() context.Context { return h.ctx }

func (h *commandHandle) Wait(stdout, stderr io.Writer) (core.CommandResult, error) {
	defer h.close()
	if stdout == nil {
		stdout = io.Discard
	}
	if stderr == nil {
		stderr = io.Discard
	}
	out := &limitedWriter{writer: stdout, limit: h.outputLimit}
	var err error
	if h.pty {
		_, err = io.Copy(out, h.attached.Reader)
	} else {
		err = copyCommandOutput(out, &limitedWriter{writer: stderr, limit: h.outputLimit}, h.attached.Reader)
	}
	result := core.CommandResult{Duration: time.Since(h.started), ExitCode: -1}
	if cause := context.Cause(h.ctx); cause != nil {
		return result, cause
	}
	if err != nil {
		return result, err
	}
	state, err := h.client.ExecInspect(h.ctx, h.id, client.ExecInspectOptions{})
	if err != nil {
		return result, fmt.Errorf("inspect Docker exec exit: %w", err)
	}
	if cause := context.Cause(h.ctx); cause != nil {
		return result, cause
	}
	if state.Running || state.PID <= 0 {
		return result, errors.New("Docker attachment closed without confirmed command exit")
	}
	if state.ExitCode == 126 {
		if err := h.confirmExit126(state.ContainerID); err != nil {
			return result, err
		}
	}
	result.ExitCode = state.ExitCode
	return result, nil
}

// The daemon also sets status 126 for an attachment failure after launch.
// Only its containerd exit event distinguishes that status from a real 126.
func (h *commandHandle) confirmExit126(containerID string) error {
	ctx, cancel := context.WithTimeout(h.ctx, 2*time.Second)
	stream := h.client.Events(ctx, client.EventsListOptions{
		Since:   "1", // Search retained events without a client/daemon clock assumption.
		Filters: make(client.Filters).Add("container", containerID).Add("event", string(events.ActionExecDie)),
	})
	defer func() {
		cancel()
		for range stream.Err {
		}
	}()
	for {
		select {
		case event := <-stream.Messages:
			if event.Action != events.ActionExecDie || event.Type != events.ContainerEventType ||
				event.Actor.ID != containerID || event.Actor.Attributes["execID"] != h.id {
				continue
			}
			if event.Actor.Attributes["exitCode"] != "126" {
				return errors.New("Docker exec exit event conflicts with inspected status 126")
			}
			return context.Cause(h.ctx)
		case err := <-stream.Err:
			if cause := context.Cause(h.ctx); cause != nil {
				return cause
			}
			return fmt.Errorf("Docker exec status 126 lacks a confirming exit event: %v", err)
		}
	}
}

// StdCopy treats EOF inside a frame as normal completion. A command handle
// must report transport failure when the daemon's declared output is missing.
func copyCommandOutput(stdout, stderr io.Writer, src io.Reader) error {
	var header [8]byte
	for {
		_, err := io.ReadFull(src, header[:])
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		var dst io.Writer
		switch stdcopy.StdType(header[0]) {
		case stdcopy.Stdout, stdcopy.Stdin:
			dst = stdout
		case stdcopy.Stderr:
			dst = stderr
		case stdcopy.Systemerr:
			return errors.New("Docker daemon reported an exec stream error")
		default:
			return fmt.Errorf("invalid Docker exec stream type %d", header[0])
		}
		if _, err := io.CopyN(dst, src, int64(binary.BigEndian.Uint32(header[4:]))); err != nil {
			if err == io.EOF {
				return io.ErrUnexpectedEOF
			}
			return err
		}
	}
}
