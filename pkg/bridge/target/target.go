// Package target binds native bridge execution to one already-owned runtime.
package target

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"regexp"
	"strings"
	"sync"

	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/runner"
	"github.com/hyscale-lab/aries/pkg/sandbox"
)

// Executor grants file stat, read and write in the bound runtime. It still
// grants no creation, deletion or network ownership of runtimes. File errors use
// fs.ErrNotExist, fs.ErrPermission, syscall.EISDIR and syscall.ENOTDIR, so a
// bridge never imports backend types.
type Executor interface {
	ContainerID() string
	ContainerName() string
	RunID() string
	TaskID() string
	Workdir() string
	ExecStream(context.Context, core.Command, io.Reader, io.Writer, io.Writer) (core.CommandResult, error)
	// StatFile follows a symlink.
	StatFile(ctx context.Context, path string) (fs.FileInfo, error)
	// OpenFile follows a symlink. Closing the stream early stops the transfer;
	// a non-regular path gives its info and an empty stream.
	OpenFile(ctx context.Context, path string) (io.ReadCloser, fs.FileInfo, error)
	// WriteFile lands the write only if content gives exactly size bytes and
	// then io.EOF.
	WriteFile(ctx context.Context, path string, content io.Reader, size int64) (created bool, err error)
}

type Backend interface {
	ValidateBridgeTarget(context.Context, core.BridgeTarget) error
	ExecStream(context.Context, string, core.Command, io.Reader, io.Writer, io.Writer) (core.CommandResult, error)
	StatFile(ctx context.Context, id, path string) (fs.FileInfo, error)
	OpenFile(ctx context.Context, id, path string) (io.ReadCloser, fs.FileInfo, error)
	// WriteFile acts as user, a numeric uid:gid, or as the image USER when it
	// is empty: new files and parents belong to that user, and a path it could
	// not write gives fs.ErrPermission.
	WriteFile(ctx context.Context, id, path string, content io.Reader, size int64, user string) (created bool, err error)
}

type Borrowed struct {
	mu         sync.Mutex
	closed     bool
	streams    map[context.Context]context.CancelFunc
	descriptor core.BridgeTarget
	backend    Backend
	guestMu    sync.Mutex
	guestPath  string
	guestErr   error
}

type guestBackend interface {
	PrepareGuest(context.Context, string) (string, error)
	RemoveGuest(context.Context, string, string) error
}

func (b *Borrowed) SupportsGuest() bool {
	_, ok := b.backend.(guestBackend)
	return ok && b.Backend() == "docker"
}

// PrepareGuest is called under grant admission. Never repeat an ambiguous upload.
func (b *Borrowed) PrepareGuest(ctx context.Context) (string, error) {
	b.guestMu.Lock()
	defer b.guestMu.Unlock()
	if b.admissionClosed() {
		return "", ErrRevoked
	}
	if !b.SupportsGuest() {
		return "", errors.ErrUnsupported
	}
	if b.guestPath == "" && b.guestErr == nil {
		b.guestPath, b.guestErr = b.backend.(guestBackend).PrepareGuest(ctx, b.ContainerID())
	}
	return b.guestPath, b.guestErr
}

func (b *Borrowed) RemoveGuest(ctx context.Context) error {
	b.guestMu.Lock()
	defer b.guestMu.Unlock()
	if b.guestPath == "" {
		return nil
	}
	if err := b.backend.(guestBackend).RemoveGuest(ctx, b.ContainerID(), b.guestPath); err != nil {
		return err
	}
	b.guestPath = ""
	return nil
}

// ErrRevoked means the grant refused a new operation.
var ErrRevoked = errors.New("bridge target admission closed")

var backendIdentifier = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)

// Validate checks the shared grant contract. The selected backend must verify
// support and the actual resource's immutable identity and ownership.
func Validate(d core.BridgeTarget) error {
	for _, v := range []string{d.RunID, d.TaskID, d.SandboxID} {
		if v == "" || len(v) > 256 || strings.ContainsAny(v, "/\\\x00\r\n") || v == "." || v == ".." {
			return errors.New("invalid bridge target identity")
		}
	}
	if d.RuntimeID == "" || len(d.RuntimeID) > 1024 || strings.ContainsAny(d.RuntimeID, "\x00\r\n") {
		return errors.New("invalid immutable runtime identity")
	}
	if !backendIdentifier.MatchString(d.Backend) {
		return errors.New("invalid bridge target backend identifier")
	}
	_, err := sandbox.PrepareCommand(core.Command{Path: "/bin/true"}, d.Workdir, d.ExecUser)
	if err != nil {
		return fmt.Errorf("invalid bridge target defaults: %w", err)
	}
	return nil
}

func New(ctx context.Context, d core.BridgeTarget, backend Backend) (*Borrowed, error) {
	if err := Validate(d); err != nil {
		return nil, err
	}
	if backend == nil {
		return nil, errors.New("bridge execution backend is required")
	}
	if err := backend.ValidateBridgeTarget(ctx, d); err != nil {
		return nil, err
	}
	return &Borrowed{descriptor: d, backend: backend, streams: make(map[context.Context]context.CancelFunc)}, nil
}
func (b *Borrowed) ContainerID() string   { return b.descriptor.RuntimeID }
func (b *Borrowed) ContainerName() string { return b.descriptor.SandboxID }
func (b *Borrowed) RunID() string         { return b.descriptor.RunID }
func (b *Borrowed) TaskID() string        { return b.descriptor.TaskID }
func (b *Borrowed) Workdir() string       { return b.descriptor.Workdir }
func (b *Borrowed) Backend() string       { return b.descriptor.Backend }
func (b *Borrowed) admissionClosed() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.closed
}

func (b *Borrowed) prepareCommand(c core.Command) (core.Command, error) {
	if b.admissionClosed() {
		return core.Command{}, ErrRevoked
	}
	return sandbox.PrepareCommand(c, b.descriptor.Workdir, b.descriptor.ExecUser)
}

func (b *Borrowed) ExecStream(ctx context.Context, c core.Command, in io.Reader, out, errout io.Writer) (core.CommandResult, error) {
	c, err := b.prepareCommand(c)
	if err != nil {
		return core.CommandResult{ExitCode: -1}, err
	}
	return b.backend.ExecStream(ctx, b.descriptor.RuntimeID, c, in, out, errout)
}

// CommandExec dispatches the prepared command for one admitted stream.
type CommandExec func(context.Context, io.Reader, io.Writer, io.Writer) (core.CommandResult, error)

// CommandAdmission is an executor whose grant can be revoked independently
// of the stream. Admission registers cancellation before dispatch is possible.
type CommandAdmission interface {
	WithAdmittedExec(context.Context, core.Command, func(context.Context, CommandExec) error) error
}

// WithAdmittedExec binds admission and cancellation to the same grant. Register
// each stream under the revocation lock. Revocation either refuses the request
// or cancels the registered stream. Never hold the lock across I/O.
func (b *Borrowed) WithAdmittedExec(ctx context.Context, command core.Command, serve func(context.Context, CommandExec) error) error {
	return b.WithAdmission(ctx, func(admitted context.Context) error {
		prepared, err := sandbox.PrepareCommand(command, b.descriptor.Workdir, b.descriptor.ExecUser)
		if err != nil {
			return err
		}
		return serve(admitted, func(ctx context.Context, in io.Reader, out, stderr io.Writer) (core.CommandResult, error) {
			if err := admitted.Err(); err != nil {
				return core.CommandResult{ExitCode: -1}, err
			}
			if err := ctx.Err(); err != nil {
				return core.CommandResult{ExitCode: -1}, err
			}
			return b.backend.ExecStream(ctx, b.descriptor.RuntimeID, prepared, in, out, stderr)
		})
	})
}

// WithAdmission registers a call for cancellation before it can use the grant.
func (b *Borrowed) WithAdmission(ctx context.Context, serve func(context.Context) error) error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return ErrRevoked
	}
	admitted, cancel := context.WithCancel(ctx)
	b.streams[admitted] = cancel
	b.mu.Unlock()
	defer func() { cancel(); b.mu.Lock(); delete(b.streams, admitted); b.mu.Unlock() }()
	return serve(admitted)
}

func (b *Borrowed) SupportsPTY() bool {
	support, ok := b.backend.(runner.PTYSupport)
	return ok && support.SupportsPTY()
}

func (b *Borrowed) StatFile(ctx context.Context, path string) (fs.FileInfo, error) {
	if b.admissionClosed() {
		return nil, ErrRevoked
	}
	return b.backend.StatFile(ctx, b.descriptor.RuntimeID, path)
}

func (b *Borrowed) OpenFile(ctx context.Context, path string) (io.ReadCloser, fs.FileInfo, error) {
	if b.admissionClosed() {
		return nil, nil, ErrRevoked
	}
	return b.backend.OpenFile(ctx, b.descriptor.RuntimeID, path)
}

func (b *Borrowed) WriteFile(ctx context.Context, path string, content io.Reader, size int64) (bool, error) {
	if b.admissionClosed() {
		return false, ErrRevoked
	}
	return b.backend.WriteFile(ctx, b.descriptor.RuntimeID, path, content, size, b.descriptor.ExecUser)
}

// Revoke closes admission without changing the independently owned sandbox.
// It also cancels streams registered for revocation. The native bridge joins them.
func (b *Borrowed) Revoke() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	for _, cancel := range b.streams {
		cancel()
	}
}
