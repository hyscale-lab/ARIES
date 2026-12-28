package grpc

import (
	"context"
	"errors"
	"io"
	"maps"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/hyscale-lab/aries/internal/guestprocess"
	pb "github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/process"
	"github.com/hyscale-lab/aries/pkg/bridge/internal/bridgekit"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type child struct {
	pty                      bool
	send                     *io.PipeWriter
	input, commands          chan chan error
	info                     *pb.ProcessInfo
	stdoutBytes, stderrBytes int64
	observers                map[chan *pb.ProcessEvent]context.Context
	done                     chan struct{}
	end                      *pb.ProcessEvent
	err                      error
	expiry                   *time.Timer
	until                    time.Time
	reusedPID, reusedTag     bool
}

func (s *e2bService) List(ctx context.Context, _ *pb.ListRequest) (*pb.ListResponse, error) {
	list := &pb.ListResponse{}
	err := s.call(ctx, "", nil, func(_ context.Context, _ *toolCallRecord) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		for p := range s.processes {
			if p.end == nil {
				list.Processes = append(list.Processes, p.info)
			}
		}
		return nil
	})
	return list, err
}

func (s *e2bService) Connect(req *pb.ConnectRequest, stream pb.Process_ConnectServer) error {
	return s.call(stream.Context(), "", nil, func(ctx context.Context, r *toolCallRecord) error {
		if req.Process.GetSelector() == nil {
			return status.Error(codes.Unimplemented, "missing process selector")
		}
		events := make(chan *pb.ProcessEvent)
		s.mu.Lock()
		found := s.lookup(req.Process, true)
		if found != nil {
			found.observers[events] = ctx
			r.PID = found.info.Pid
		}
		s.mu.Unlock()
		if found == nil {
			return status.Error(codes.NotFound, "process not found")
		}
		r.Status = "failed"
		return s.observe(ctx, found, events, startEvent(r.PID), func(e *pb.ProcessEvent) error { return stream.Send(&pb.ConnectResponse{Event: e}) })
	})
}

// The caller holds s.mu. Only Connect can select a retained exit.
func (s *e2bService) lookup(sel *pb.ProcessSelector, retained bool) *child {
	var found *child
	for p := range s.processes {
		if p.end != nil && (!retained || !time.Now().Before(p.until)) {
			continue
		}
		switch selector := sel.Selector.(type) {
		case *pb.ProcessSelector_Pid:
			if selector.Pid != p.info.Pid || p.reusedPID {
				continue
			}
		case *pb.ProcessSelector_Tag:
			if p.info.Tag == nil || selector.Tag != *p.info.Tag || p.end != nil && p.reusedTag {
				continue
			}
		}
		found = p
		if p.end == nil {
			break
		}
	}
	return found
}

func (s *e2bService) Start(req *pb.StartRequest, stream pb.Process_StartServer) error {
	mode := "pipes"
	if req.Pty != nil {
		mode = "pty"
	}
	var paths []string
	if dir := req.Process.GetCwd(); dir != "" {
		paths = []string{dir}
	}
	return s.call(stream.Context(), mode, paths, func(ctx context.Context, r *toolCallRecord) error {
		if req.Process.GetCmd() == "" || strings.ContainsRune(req.Process.Cmd, 0) {
			return status.Error(codes.InvalidArgument, "missing executable")
		}
		launch := guestprocess.Launch{Cmd: req.Process.Cmd, Args: req.Process.Args, Env: req.Process.Envs, Dir: s.grant.Workdir(), Stdin: req.Stdin == nil || *req.Stdin}
		if req.Pty != nil {
			launch.PTY = terminalSize(req.Pty)
		}
		if dir := req.Process.GetCwd(); dir != "" {
			var ok bool
			if launch.Dir, ok = s.user.ResolvePath(dir); !ok {
				return status.Error(codes.InvalidArgument, "invalid guest workdir")
			}
		}
		const (
			maxTimeoutDigits = 10
			decimal          = 10
			timeoutBits      = 64
		)
		if values := metadata.ValueFromIncomingContext(ctx, "connect-timeout-ms"); len(values) > 0 {
			ms, err := strconv.ParseUint(values[0], decimal, timeoutBits)
			if len(values) != 1 || err != nil || len(values[0]) > maxTimeoutDigits {
				return status.Error(codes.InvalidArgument, "invalid connect-timeout-ms")
			}
			launch.Timeout = time.Duration(ms) * time.Millisecond
		}
		if _, err := s.prepareGuest(ctx); err != nil {
			return guestStatus(err)
		}
		events := make(chan *pb.ProcessEvent)
		p := &child{info: &pb.ProcessInfo{Config: req.Process, Tag: req.Tag}, done: make(chan struct{}), observers: map[chan *pb.ProcessEvent]context.Context{events: ctx}}
		id := r.ToolCallID
		r.Status = "failed"
		s.workers.Go(func() { s.launch(p, launch, id) })
		return s.observe(ctx, p, events, nil, func(e *pb.ProcessEvent) error {
			if e.GetStart() != nil {
				r.PID = e.GetStart().Pid
			}
			return stream.Send(&pb.StartResponse{Event: e})
		})
	})
}

func keepaliveInterval(ctx context.Context) time.Duration {
	const defaultInterval = 90 * time.Second
	values := metadata.ValueFromIncomingContext(ctx, "keepalive-ping-interval")
	if len(values) == 1 {
		seconds, err := strconv.Atoi(values[0])
		if err == nil && seconds > 0 && int64(seconds) <= math.MaxInt64/int64(time.Second) {
			return time.Duration(seconds) * time.Second
		}
	}
	return defaultInterval
}

func startEvent(pid uint32) *pb.ProcessEvent {
	return &pb.ProcessEvent{Event: &pb.ProcessEvent_Start{Start: &pb.ProcessEvent_StartEvent{Pid: pid}}}
}

func (s *e2bService) observe(ctx context.Context, p *child, events chan *pb.ProcessEvent, initial *pb.ProcessEvent, send func(*pb.ProcessEvent) error) error {
	defer func() {
		s.mu.Lock()
		delete(p.observers, events)
		s.mu.Unlock()
	}()
	if initial != nil {
		if err := send(initial); err != nil {
			return err
		}
	}
	interval := keepaliveInterval(ctx)
	timer := time.NewTimer(interval)
	defer timer.Stop()
	if initial == nil {
		timer.Stop()
	}
	for {
		select {
		case <-ctx.Done():
			return guestStatus(ctx.Err())
		case <-p.done:
			if p.err != nil {
				return p.err
			}
			return send(p.end)
		case event := <-events:
			if err := send(event); err != nil {
				return err
			}
		case <-timer.C:
			if err := send(&pb.ProcessEvent{Event: &pb.ProcessEvent_Keepalive{Keepalive: &pb.ProcessEvent_KeepAlive{}}}); err != nil {
				return err
			}
		}
		timer.Reset(interval)
	}
}

// Snapshot subscribers before any blocking send. A new observer cannot receive
// a record that was already drained for an earlier set of subscribers.
func (s *e2bService) publish(p *child, event *pb.ProcessEvent) {
	s.mu.Lock()
	observers := maps.Clone(p.observers)
	if start := event.GetStart(); start != nil {
		p.info.Pid = start.Pid
		// Invalidate the two selectors independently. A live tag can still
		// identify several processes, but only its new owner retains an exit.
		for old := range s.processes {
			if old.info.Pid == p.info.Pid {
				old.reusedPID = true
			}
			if old.info.Tag != nil && p.info.Tag != nil && *old.info.Tag == *p.info.Tag {
				old.reusedTag = true
			}
		}
		s.processes[p] = true
	}
	s.mu.Unlock()
	for ch, ctx := range observers {
		select {
		case ch <- event:
		case <-ctx.Done():
		}
	}
}

func (s *e2bService) finish(p *child, end *pb.ProcessEvent, err error, id string, started time.Time) {
	s.mu.Lock()
	p.err, p.end = err, end
	if end == nil {
		delete(s.processes, p)
	} else {
		const retention = 30 * time.Second
		p.info = &pb.ProcessInfo{Pid: p.info.Pid, Tag: p.info.Tag}
		p.until = time.Now().Add(retention)
		p.expiry = time.AfterFunc(retention, func() {
			s.mu.Lock()
			delete(s.processes, p)
			s.mu.Unlock()
		})
	}
	close(p.done)
	s.mu.Unlock()
	if end != nil {
		const operation = "ProcessExit"
		s.session.writeRecord(toolCallRecord{PID: p.info.Pid, ToolCallRecord: bridgekit.ToolCallRecord{
			OperationClass: operation, ToolCallID: id, Status: "completed", ExitCode: int(end.GetEnd().ExitCode),
			StdoutBytes: p.stdoutBytes, StderrBytes: p.stderrBytes,
			StartedAt: bridgekit.FormatTime(started), DurationMS: time.Since(started).Milliseconds(),
		}}, rawGRPCRecord{OperationClass: operation})
	}
}

func (s *e2bService) cleanup(ctx context.Context) error {
	s.mu.Lock()
	for p := range s.processes {
		p.expiry.Stop()
	}
	clear(s.processes)
	s.mu.Unlock()
	err := s.grant.RemoveGuest(ctx)
	if s.unconfirmed {
		return errors.Join(err, errors.New("guest release not confirmed"))
	}
	return err
}
