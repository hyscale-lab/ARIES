package grpc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"time"

	"github.com/hyscale-lab/aries/internal/guestprocess"
	pb "github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/process"
	"github.com/hyscale-lab/aries/pkg/bridge/internal/bridgekit"
	"github.com/hyscale-lab/aries/pkg/bridge/target"
	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/deployment"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// A shell or a runtime exits with these codes when it cannot run a program:
// 126 when the file is not executable, 127 when the file is absent. The helper
// itself exits with 0 or 1.
const (
	notExecutableExit = 126
	notFoundExit      = 127

	// chunkBytes is the content carried by one stream message.
	chunkBytes = 64 << 10
)

var newlineByte = []byte{'\n'}

// The first upload belongs to the grant, not the observer that requested it.
func (s *e2bService) prepareGuest(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	stage, cancel := context.WithTimeout(s.session.serveCtx, defaultBridgeCleanup)
	defer cancel()
	var path string
	err := s.grant.WithAdmission(stage, func(admitted context.Context) error {
		var err error
		path, err = s.grant.PrepareGuest(admitted)
		return err
	})
	if err != nil {
		return "", err
	}
	return path, ctx.Err()
}

// The caller owns the admitted lifetime and the input half-close. Cancellation
// of ctx closes the attachment, not the command that runs in the sandbox.
// A helper that did not start is a placement refusal.
func (s *e2bService) runGuest(ctx context.Context, mode string, in io.Reader, out io.Writer) error {
	path, err := s.prepareGuest(ctx)
	if err != nil {
		return err
	}
	stream := &helperOutput{dst: out}
	result, runErr := s.grant.ExecStream(ctx, core.Command{Path: path, Args: []string{mode}, StreamProtocol: true}, in, stream, io.Discard)
	if runErr == nil && (result.ExitCode == notExecutableExit || result.ExitCode == notFoundExit) {
		// The text that the stream holds is that of the runtime. It stays dropped.
		return fmt.Errorf("%w: guest executable did not start: exit %d", deployment.ErrGuestPlacement, result.ExitCode)
	}
	if err := errors.Join(runErr, stream.flush()); err != nil {
		return err
	}
	if result.ExitCode != 0 {
		return errors.New("guest executable failed")
	}
	return nil
}

func guestStatus(err error) error {
	// A placement refusal keeps its cause. call turns it into UNSUPPORTED.
	if errors.Is(err, deployment.ErrGuestPlacement) {
		return err
	}
	if _, ok := status.FromError(err); ok {
		return err
	}
	if bridgekit.HasCancellationCause(err) {
		return status.FromContextError(err).Err()
	}
	return status.Error(codes.Internal, "sandbox execution failed")
}

// helperOutput withholds each complete line that is not a record, until the
// first record. Docker writes the text of a start failure to stdout before it
// reports the exit. That text must not read as a lost attachment.
type helperOutput struct {
	dst  io.Writer
	held []byte
	open bool
}

func (o *helperOutput) Write(p []byte) (int, error) {
	if o.open {
		return o.dst.Write(p)
	}
	o.held = append(o.held, p...)
	for !o.open {
		line, rest, found := bytes.Cut(o.held, newlineByte)
		if !found {
			break
		}
		o.open = json.Valid(line)
		if !o.open {
			o.held = rest
		}
	}
	// A first line with no end can be a record that is still on its way. Past
	// one message chunk, it is not.
	if !o.open && len(o.held) <= chunkBytes {
		return len(p), nil
	}
	o.open = true
	return len(p), o.flush()
}

// flush gives the held bytes to the destination. It writes nothing when it
// holds nothing: an empty write on a pipe waits for a reader.
func (o *helperOutput) flush() error {
	if len(o.held) == 0 {
		return nil
	}
	held := o.held
	o.held = nil
	_, err := o.dst.Write(held)
	return err
}

func (s *e2bService) launch(p *child, launch guestprocess.Launch, id string) {
	started := time.Now()
	var end *pb.ProcessEvent
	err := s.grant.WithAdmission(s.session.serveCtx, func(admitted context.Context) error {
		var err error
		end, err = s.attach(admitted, p, launch)
		return err
	})
	if errors.Is(err, target.ErrRevoked) {
		err = status.Error(codes.Unavailable, "session revoked")
	}
	s.finish(p, end, err, id, started)
}

func (s *e2bService) attach(admitted context.Context, p *child, launch guestprocess.Launch) (*pb.ProcessEvent, error) {
	ctx, disconnect := context.WithCancel(context.WithoutCancel(admitted))
	defer disconnect()
	in, send := io.Pipe()
	p.send, p.input = send, make(chan chan error, 1)
	p.commands = make(chan chan error, 1)
	p.pty = launch.PTY != nil
	receive, out := io.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		err := s.runGuest(ctx, "process", in, out)
		in.Close()
		out.CloseWithError(err)
	}()
	defer func() {
		disconnect()
		send.Close()
		receive.Close()
		<-done
	}()
	// On release, wait for the guest to close child input before disconnecting.
	stop := context.AfterFunc(admitted, func() {
		send.Close()
		timer := time.NewTimer(defaultBridgeCleanup)
		defer timer.Stop()
		select {
		case <-timer.C:
			disconnect()
		case <-done:
		}
	})
	defer stop()
	_ = json.NewEncoder(send).Encode(launch)
	scanner := bufio.NewScanner(receive)
	for scanner.Scan() {
		var event guestprocess.Event
		if json.Unmarshal(scanner.Bytes(), &event) != nil {
			break
		}
		switch {
		case event.Failure && p.info.Pid == 0:
			return nil, status.Error(codes.InvalidArgument, "guest launch failed")
		case event.PID > 0 && event.PID <= math.MaxInt32 && p.info.Pid == 0:
			s.publish(p, startEvent(uint32(event.PID)))
		case p.info.Pid == 0:
			goto lost
		case event.Ack != nil:
			if !p.ack(event.Ack) {
				goto lost
			}
		case event.Released && admitted.Err() != nil:
			return nil, status.Error(codes.Unavailable, "session revoked")
		case event.End != nil:
			end := event.End
			return &pb.ProcessEvent{Event: &pb.ProcessEvent_End{End: &pb.ProcessEvent_EndEvent{ExitCode: int32(end.Code), Exited: end.Exited, Status: end.Status, Error: end.Error}}}, nil
		case event.Stdout != nil || event.Stderr != nil || event.PTY != nil:
			p.stdoutBytes += int64(len(event.Stdout))
			p.stderrBytes += int64(len(event.Stderr))
			data := &pb.ProcessEvent_DataEvent{}
			if event.PTY != nil {
				p.stdoutBytes += int64(len(event.PTY))
				data.Output = &pb.ProcessEvent_DataEvent_Pty{Pty: event.PTY}
			} else if event.Stdout != nil {
				data.Output = &pb.ProcessEvent_DataEvent_Stdout{Stdout: event.Stdout}
			} else {
				data.Output = &pb.ProcessEvent_DataEvent_Stderr{Stderr: event.Stderr}
			}
			s.publish(p, &pb.ProcessEvent{Event: &pb.ProcessEvent_Data{Data: data}})
		default:
			goto lost
		}
	}
lost:
	if refusal := scanner.Err(); errors.Is(refusal, deployment.ErrGuestPlacement) {
		// The helper did not start, so there is no attachment to lose.
		return nil, refusal
	}
	if !errors.Is(scanner.Err(), target.ErrRevoked) {
		s.unconfirmedRelease()
	}
	return nil, status.Error(codes.Unavailable, "guest attachment lost")
}

func (s *e2bService) unconfirmedRelease() {
	s.mu.Lock()
	s.unconfirmed = true
	s.mu.Unlock()
}
