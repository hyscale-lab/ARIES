package grpc

import (
	"context"
	"encoding/json"
	"io"

	"github.com/hyscale-lab/aries/internal/guestprocess"
	pb "github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/process"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func (s *e2bService) live(sel *pb.ProcessSelector, r *toolCallRecord) (*child, error) {
	if sel.GetSelector() == nil {
		return nil, status.Error(codes.Unimplemented, "missing process selector")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.lookup(sel, false)
	if p == nil {
		return nil, status.Error(codes.NotFound, "process not found")
	}
	r.PID = p.info.Pid
	return p, nil
}

// One write may block while a signal or close proceeds on the same attachment.
// After dispatch, cancellation leaves the slot until the guest sends its reply.
func (p *child) control(ctx context.Context, c guestprocess.Control) error {
	pending := p.commands
	if c.Signal == 0 && !c.Close && c.Resize == nil {
		pending = p.input
	}
	reply := make(chan error, 1)
	select {
	case <-ctx.Done():
		return status.FromContextError(ctx.Err()).Err()
	case <-p.done:
		return status.Error(codes.NotFound, "process not found")
	case pending <- reply:
	}
	// The slot can become available at the same time as cancellation or exit.
	var stopped error
	select {
	case <-ctx.Done():
		stopped = status.FromContextError(ctx.Err()).Err()
	case <-p.done:
		stopped = status.Error(codes.NotFound, "process not found")
	default:
	}
	if stopped != nil {
		select {
		case <-pending:
		default:
		}
		return stopped
	}
	if err := json.NewEncoder(p.send).Encode(c); err != nil {
		return status.Error(codes.Unavailable, "guest control lost")
	}
	select {
	case <-ctx.Done():
		return status.FromContextError(ctx.Err()).Err()
	case <-p.done:
		select {
		case err := <-reply:
			return err
		default:
			return status.Error(codes.Unavailable, "guest control ended without acknowledgement")
		}
	case err := <-reply:
		return err
	}
}

func (p *child) ack(a *guestprocess.Ack) bool {
	pending := p.commands
	if a.Input {
		pending = p.input
	}
	var err error
	if a.Closed {
		err = status.Error(codes.FailedPrecondition, "input channel unavailable")
	} else if a.Failed {
		err = status.Error(codes.Internal, "guest control failed")
	}
	select {
	case reply := <-pending:
		reply <- err
		return true
	default:
		return false
	}
}

func (s *e2bService) SendSignal(ctx context.Context, req *pb.SendSignalRequest) (*pb.SendSignalResponse, error) {
	err := s.call(ctx, "", nil, func(ctx context.Context, r *toolCallRecord) error {
		p, err := s.live(req.Process, r)
		if err != nil {
			return err
		}
		switch req.Signal {
		case pb.Signal_SIGNAL_SIGTERM, pb.Signal_SIGNAL_SIGKILL:
			return p.control(ctx, guestprocess.Control{Signal: int(req.Signal)})
		default:
			return status.Error(codes.Unimplemented, "unsupported signal")
		}
	})
	return &pb.SendSignalResponse{}, err
}

func (p *child) writeInput(ctx context.Context, input *pb.ProcessInput, r *toolCallRecord) error {
	var content []byte
	var terminal bool
	switch data := input.GetInput().(type) {
	case *pb.ProcessInput_Stdin:
		content = data.Stdin
	case *pb.ProcessInput_Pty:
		terminal, content = true, data.Pty
	default:
		return status.Error(codes.Unimplemented, "missing input")
	}
	if terminal != p.pty {
		return status.Error(codes.FailedPrecondition, "wrong input channel")
	}
	r.Status = "failed"
	r.StdinEncoding = "omitted"
	r.StdinBytes += int64(len(content))
	return p.control(ctx, guestprocess.Control{Data: content})
}

func terminalSize(pty *pb.PTY) *guestprocess.Size {
	return &guestprocess.Size{Rows: uint16(pty.Size.GetRows()), Cols: uint16(pty.Size.GetCols())}
}

func (s *e2bService) Update(ctx context.Context, req *pb.UpdateRequest) (*pb.UpdateResponse, error) {
	mode := "noop"
	if req.Pty != nil {
		mode = "pty"
	}
	err := s.call(ctx, mode, nil, func(ctx context.Context, r *toolCallRecord) error {
		p, err := s.live(req.Process, r)
		if err != nil || req.Pty == nil {
			return err
		}
		if !p.pty {
			return status.Error(codes.Internal, "cannot resize a pipe")
		}
		return p.control(ctx, guestprocess.Control{Resize: terminalSize(req.Pty)})
	})
	return &pb.UpdateResponse{}, err
}

func (s *e2bService) SendInput(ctx context.Context, req *pb.SendInputRequest) (*pb.SendInputResponse, error) {
	var mode string
	switch req.GetInput().GetInput().(type) {
	case *pb.ProcessInput_Pty:
		mode = "pty"
	case *pb.ProcessInput_Stdin:
		mode = "pipes"
	}
	err := s.call(ctx, mode, nil, func(ctx context.Context, r *toolCallRecord) error {
		p, err := s.live(req.Process, r)
		if err != nil {
			return err
		}
		return p.writeInput(ctx, req.Input, r)
	})
	return &pb.SendInputResponse{}, err
}

func (s *e2bService) CloseStdin(ctx context.Context, req *pb.CloseStdinRequest) (*pb.CloseStdinResponse, error) {
	err := s.call(ctx, "", nil, func(ctx context.Context, r *toolCallRecord) error {
		p, err := s.live(req.Process, r)
		if err != nil {
			return err
		}
		if p.pty {
			return status.Error(codes.FailedPrecondition, "cannot close terminal input")
		}
		return p.control(ctx, guestprocess.Control{Close: true})
	})
	return &pb.CloseStdinResponse{}, err
}

func (s *e2bService) StreamInput(stream pb.Process_StreamInputServer) error {
	return s.call(stream.Context(), "", nil, func(ctx context.Context, r *toolCallRecord) error {
		var p *child
		for {
			frame, err := stream.Recv()
			if err == io.EOF {
				return stream.SendAndClose(&pb.StreamInputResponse{})
			}
			if err != nil {
				return status.Error(codes.Unknown, "input stream failed")
			}
			switch event := frame.Event.(type) {
			case *pb.StreamInputRequest_Start:
				p, err = s.live(event.Start.GetProcess(), r)
				if err != nil {
					return err
				}
			case *pb.StreamInputRequest_Data:
				if p == nil {
					return status.Error(codes.Unimplemented, "missing process selector")
				}
				if err := p.writeInput(ctx, event.Data.GetInput(), r); err != nil {
					return err
				}
			case *pb.StreamInputRequest_Keepalive:
			default:
				return status.Error(codes.Unimplemented, "missing input event")
			}
		}
	})
}
