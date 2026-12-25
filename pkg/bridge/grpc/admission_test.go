package grpc

import (
	"context"
	"errors"
	"io"
	"sync/atomic"
	"testing"
	"time"

	pb "github.com/hyscale-lab/aries/pkg/bridge/grpc/v1"
	"github.com/hyscale-lab/aries/pkg/bridge/target"
	"github.com/hyscale-lab/aries/pkg/core"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type admissionBackend struct {
	target.Backend
	dispatch func(context.Context, io.Reader) (core.CommandResult, error)
}

func (*admissionBackend) ValidateBridgeTarget(context.Context, core.BridgeTarget) error { return nil }
func (b *admissionBackend) ExecStream(ctx context.Context, _ string, command core.Command, input io.Reader, _, _ io.Writer) (core.CommandResult, error) {
	if command.Path == "/usr/bin/id" {
		return core.CommandResult{}, errors.ErrUnsupported
	}
	return b.dispatch(ctx, input)
}

func admissionBridge(t *testing.T, b target.Backend) (*Manager, *target.Borrowed, core.ToolEndpoint) {
	t.Helper()
	return namedBridge(t, "test", b)
}

// namedBridge is admissionBridge for a grant whose backend reports name.
func namedBridge(t *testing.T, name string, b target.Backend) (*Manager, *target.Borrowed, core.ToolEndpoint) {
	t.Helper()
	grant, err := target.New(t.Context(), core.BridgeTarget{RunID: "run", TaskID: "task", SandboxID: "sandbox", Backend: name, RuntimeID: "one", Workdir: "/work"}, b)
	if err != nil {
		t.Fatal(err)
	}
	manager := newTestManager(t, Options{OmitRawLog: true})
	ep, err := manager.StartTarget(t.Context(), grant)
	if err != nil {
		t.Fatal(err)
	}
	return manager, grant, ep
}

// Block the actual server Send call so the test observes dispatch, rather than
// inferring dispatch order from the order of two received messages.
type blockedAcceptance struct {
	pb.Sandbox_ExecServer
	ctx              context.Context
	entered, release chan struct{}
	delivered        atomic.Bool
	first            bool
}

func (s *blockedAcceptance) Context() context.Context { return s.ctx }
func (s *blockedAcceptance) Recv() (*pb.ExecInput, error) {
	if !s.first {
		s.first = true
		return &pb.ExecInput{Part: &pb.ExecInput_Start{Start: &pb.Start{Script: "true"}}}, nil
	}
	return nil, io.EOF
}
func (s *blockedAcceptance) Send(e *pb.ExecEvent) error {
	if e.GetAccepted() == nil {
		return errors.New("unexpected event")
	}
	close(s.entered)
	select {
	case <-s.release:
		s.delivered.Store(true)
		return nil
	case <-s.ctx.Done():
		return s.ctx.Err()
	}
}

func TestAcceptanceBeforeBackendFailure(t *testing.T) {
	for _, revoke := range []bool{false, true} {
		name := "dispatch fails"
		if revoke {
			name = "revoke during Send"
		}
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			s := &blockedAcceptance{ctx: ctx, entered: make(chan struct{}), release: make(chan struct{})}
			var called atomic.Bool
			manager, grant, _ := admissionBridge(t, &admissionBackend{dispatch: func(context.Context, io.Reader) (core.CommandResult, error) {
				called.Store(true)
				if !s.delivered.Load() {
					t.Error("backend entered before Accepted send completed")
				}
				return core.CommandResult{ExitCode: -1}, errors.New("dispatch failed")
			}})
			done := make(chan error, 1)
			go func() { done <- (&service{session: manager.active}).Exec(s) }()
			select {
			case <-s.entered:
			case <-ctx.Done():
				t.Fatal("no Accepted send")
			}
			if called.Load() {
				t.Fatal("dispatched during blocked Send")
			}
			if revoke {
				grant.Revoke()
				select {
				case err := <-done:
					if status.Code(err) != codes.Canceled || called.Load() {
						t.Fatal(err, called.Load())
					}
				case <-ctx.Done():
					t.Fatal("revocation failed to cancel admission")
				}
				close(s.release)
			} else {
				close(s.release)
				if err := <-done; status.Code(err) != codes.Internal || !called.Load() {
					t.Fatal(err, called.Load())
				}
			}
		})
	}
}

func TestPreRevokedGrantRefusesStart(t *testing.T) {
	m, g, ep := admissionBridge(t, &admissionBackend{dispatch: func(context.Context, io.Reader) (core.CommandResult, error) {
		t.Error("revoked command dispatched")
		return core.CommandResult{}, nil
	}})
	g.Revoke()
	s, err := dial(t, ep).Exec(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Send(&pb.ExecInput{Part: &pb.ExecInput_Start{Start: &pb.Start{Script: "true"}}}); err != nil {
		t.Fatal(err)
	}
	e, err := s.Recv()
	if e != nil || status.Code(err) != codes.Unavailable {
		t.Fatal(e, err)
	}
	stop(t, m)
	records := readToolCalls(t, ep.LogPaths[0])
	if len(records) != 1 || records[0]["status"] != "rejected" {
		t.Fatal(records)
	}
}

func TestUnreadInputDoesNotBlockControl(t *testing.T) {
	_, _, ep := admissionBridge(t, &admissionBackend{dispatch: func(ctx context.Context, _ io.Reader) (core.CommandResult, error) {
		<-ctx.Done()
		return core.CommandResult{ExitCode: -1}, ctx.Err()
	}})
	client := dial(t, ep)
	for _, tc := range []struct {
		name    string
		initial []byte
		bad     *pb.ExecInput
		want    codes.Code
	}{{"duplicate Start", []byte("unread"), &pb.ExecInput{Part: &pb.ExecInput_Start{Start: &pb.Start{}}}, codes.InvalidArgument}, {"full input", make([]byte, 16<<20), &pb.ExecInput{Part: &pb.ExecInput_Stdin{Stdin: &pb.Stdin{Data: []byte("x")}}}, codes.ResourceExhausted}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			s, err := client.Exec(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if err = s.Send(&pb.ExecInput{Part: &pb.ExecInput_Start{Start: &pb.Start{InitialStdin: tc.initial}}}); err != nil {
				t.Fatal(err)
			}
			if e, err := s.Recv(); err != nil || e.GetAccepted() == nil {
				t.Fatal(e, err)
			}
			if err = s.Send(&pb.ExecInput{Part: &pb.ExecInput_Interrupt{Interrupt: &pb.Interrupt{}}}); err != nil {
				t.Fatal(err)
			}
			if e, err := s.Recv(); err != nil || e.GetInterruptUnsupported() == nil {
				t.Fatal(e, err)
			}
			if err = s.Send(tc.bad); err != nil {
				t.Fatal(err)
			}
			if e, err := s.Recv(); status.Code(err) != tc.want {
				t.Fatal(e, err)
			}
		})
	}
}

func TestBufferedInputAndEOFPreserveOrder(t *testing.T) {
	read := make(chan struct{})
	observed := make(chan string, 1)
	_, _, ep := admissionBridge(t, &admissionBackend{dispatch: func(ctx context.Context, in io.Reader) (core.CommandResult, error) {
		select {
		case <-read:
		case <-ctx.Done():
			return core.CommandResult{}, ctx.Err()
		}
		data, err := io.ReadAll(in)
		observed <- string(data)
		return core.CommandResult{ExitCode: 7}, err
	}})
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	s, err := dial(t, ep).Exec(ctx)
	if err != nil {
		t.Fatal(err)
	}
	send := func(msg *pb.ExecInput) {
		t.Helper()
		if err := s.Send(msg); err != nil {
			t.Fatal(err)
		}
	}
	send(&pb.ExecInput{Part: &pb.ExecInput_Start{Start: &pb.Start{InitialStdin: []byte("first")}}})
	if e, err := s.Recv(); err != nil || e.GetAccepted() == nil {
		t.Fatal(e, err)
	}
	for _, text := range []string{"-", "second", "-", "third"} {
		send(&pb.ExecInput{Part: &pb.ExecInput_Stdin{Stdin: &pb.Stdin{Data: []byte(text)}}})
	}
	for range 2 {
		send(&pb.ExecInput{Part: &pb.ExecInput_CloseStdin{CloseStdin: &pb.CloseStdin{}}})
	}
	send(&pb.ExecInput{Part: &pb.ExecInput_Interrupt{Interrupt: &pb.Interrupt{}}})
	if e, err := s.Recv(); err != nil || e.GetInterruptUnsupported() == nil {
		t.Fatal(e, err)
	}
	close(read)
	if e, err := s.Recv(); err != nil || e.GetFinished().GetExitCode() != 7 {
		t.Fatal(e, err)
	}
	if got := <-observed; got != "first-second-third" {
		t.Fatal(got)
	}
	if _, err := s.Recv(); err != io.EOF {
		t.Fatal(err)
	}
}
