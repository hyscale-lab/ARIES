package grpc

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"time"

	"github.com/hyscale-lab/aries/internal/guestfs"
	fs "github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/filesystem"
	"github.com/hyscale-lab/aries/pkg/bridge/target"
	"github.com/hyscale-lab/aries/pkg/deployment"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type watcher struct {
	stop        context.CancelFunc
	ready, done chan struct{}
	stream      chan *fs.FilesystemEvent
	queue       []*fs.FilesystemEvent
	terminal    error
	err         error
	confirmed   bool
}

func (s *e2bService) startWatch(ctx context.Context, req guestfs.Request, r *toolCallRecord) (*watcher, error) {
	var ok bool
	if req.Path, ok = s.filePath(req.Path); !ok {
		return nil, status.Error(codes.InvalidArgument, "invalid guest path")
	}
	if _, err := s.prepareGuest(ctx); err != nil {
		return nil, guestStatus(err)
	}
	lifetime, stop := context.WithCancel(s.session.serveCtx)
	w := &watcher{stop: stop, ready: make(chan struct{}), done: make(chan struct{})}
	if req.Operation == "WatchDir" {
		w.stream = make(chan *fs.FilesystemEvent)
	}
	r.Status = "failed"
	s.workers.Go(func() {
		defer close(w.done)
		defer stop()
		w.err = s.grant.WithAdmission(lifetime, func(admitted context.Context) error { return s.runWatch(admitted, w, req) })
		if errors.Is(w.err, target.ErrRevoked) {
			w.err = status.Error(codes.Unavailable, "session revoked")
		}
	})
	select {
	case <-ctx.Done():
		stop()
		return nil, guestStatus(ctx.Err())
	case <-w.done:
		if w.err == nil {
			return nil, status.Error(codes.Unavailable, "watch ended during setup")
		}
		return nil, w.err
	case <-w.ready:
		return w, nil
	}
}

func (s *e2bService) runWatch(admitted context.Context, w *watcher, req guestfs.Request) error {
	ctx, disconnect := context.WithCancel(context.WithoutCancel(admitted))
	in, send := io.Pipe()
	receive, out := io.Pipe()
	exited := make(chan struct{})
	var exitErr error
	go func() {
		defer close(exited)
		exitErr = s.runGuest(ctx, filesystemMode, in, out)
		in.Close()
		out.Close()
	}()
	// Bound cleanup even if the attachment has not started reading the request.
	cancelCleanup := context.AfterFunc(admitted, func() {
		timer := time.NewTimer(defaultBridgeCleanup)
		defer timer.Stop()
		select {
		case <-timer.C:
			send.Close()
			receive.Close()
			disconnect()
		case <-exited:
		}
	})
	defer func() {
		cancelCleanup()
		send.Close()
		receive.Close()
		disconnect()
		<-exited
	}()
	_ = json.NewEncoder(send).Encode(req)
	// An orderly half-close must follow the complete request, even on early cancellation.
	stopInput := context.AfterFunc(admitted, func() { send.Close() })
	defer stopInput()
	decoder := json.NewDecoder(receive)
	var ready, terminal bool
	var outcome error
	for {
		var reply guestfs.Reply
		err := decoder.Decode(&reply)
		if err != nil {
			if err != io.EOF {
				break
			}
			<-exited
			if exitErr == nil && terminal {
				w.confirmed = true
				return outcome
			}
			// A revoked grant or a helper that did not start leaves nothing to dispose.
			if !ready && (errors.Is(exitErr, target.ErrRevoked) || errors.Is(exitErr, deployment.ErrGuestPlacement)) {
				return exitErr
			}
			break
		}
		switch {
		case terminal:
			goto lost
		case !ready && reply.Ready:
			ready = true
			close(w.ready)
		case (!ready && reply.Code != codes.OK) || (ready && reply.Disposed):
			terminal = true
			outcome = status.Error(reply.Code, reply.Message)
			if outcome == nil && admitted.Err() == nil {
				outcome = status.Error(codes.Internal, "guest watcher stopped unexpectedly")
			}
			// A terminal polling error takes priority even while we wait for guest exit.
			if outcome != nil && w.stream == nil {
				s.watchMu.Lock()
				w.terminal = outcome
				w.queue = nil
				s.watchMu.Unlock()
			}
			w.stop()
		case ready && reply.Event != nil:
			if w.stream != nil {
				select {
				case w.stream <- reply.Event:
				case <-admitted.Done():
				}
			} else if admitted.Err() == nil {
				s.watchMu.Lock()
				w.queue = append(w.queue, reply.Event)
				s.watchMu.Unlock()
			}
		default:
			goto lost
		}
	}
lost:
	s.unconfirmedRelease()
	return status.Error(codes.Unavailable, "watch disposal not confirmed")
}

func (s *e2bService) WatchDir(req *fs.WatchDirRequest, stream fs.Filesystem_WatchDirServer) error {
	return s.call(stream.Context(), watchMode(req.Recursive), []string{req.Path}, func(ctx context.Context, r *toolCallRecord) error {
		w, err := s.startWatch(ctx, guestfs.Request{Operation: "WatchDir", Path: req.Path, Recursive: req.Recursive, IncludeEntry: req.IncludeEntry, AllowNetworkMounts: req.AllowNetworkMounts}, r)
		if err != nil {
			return err
		}
		defer w.stop()
		if err := stream.Send(&fs.WatchDirResponse{Event: &fs.WatchDirResponse_Start{Start: &fs.WatchDirResponse_StartEvent{}}}); err != nil {
			return err
		}
		interval := keepaliveInterval(ctx)
		timer := time.NewTimer(interval)
		defer timer.Stop()
		for {
			var response fs.WatchDirResponse
			select {
			case <-ctx.Done():
				return guestStatus(ctx.Err())
			case <-w.done:
				if w.err == nil {
					return status.Error(codes.Unavailable, "watch revoked")
				}
				return w.err
			case event := <-w.stream:
				response.Event = &fs.WatchDirResponse_Filesystem{Filesystem: event}
			case <-timer.C:
				response.Event = &fs.WatchDirResponse_Keepalive{Keepalive: &fs.WatchDirResponse_KeepAlive{}}
			}
			if err := stream.Send(&response); err != nil {
				return err
			}
			timer.Reset(interval)
		}
	})
}

func (s *e2bService) CreateWatcher(ctx context.Context, req *fs.CreateWatcherRequest) (*fs.CreateWatcherResponse, error) {
	resp := &fs.CreateWatcherResponse{}
	err := s.call(ctx, watchMode(req.Recursive), []string{req.Path}, func(ctx context.Context, r *toolCallRecord) error {
		w, err := s.startWatch(ctx, guestfs.Request{Operation: "CreateWatcher", Path: req.Path, Recursive: req.Recursive, IncludeEntry: req.IncludeEntry, AllowNetworkMounts: req.AllowNetworkMounts}, r)
		if err != nil {
			return err
		}
		resp.WatcherId = rand.Text()
		s.watchMu.Lock()
		s.watchers[resp.WatcherId] = w
		s.watchMu.Unlock()
		return nil
	})
	return resp, err
}

func (s *e2bService) GetWatcherEvents(ctx context.Context, req *fs.GetWatcherEventsRequest) (*fs.GetWatcherEventsResponse, error) {
	resp := &fs.GetWatcherEventsResponse{}
	err := s.call(ctx, "", nil, func(_ context.Context, _ *toolCallRecord) error {
		s.watchMu.Lock()
		defer s.watchMu.Unlock()
		w := s.watchers[req.WatcherId]
		if w == nil {
			return status.Error(codes.NotFound, "watcher not found")
		}
		if w.terminal != nil {
			return w.terminal
		}
		select {
		case <-w.done:
			return w.err
		default:
		}
		resp.Events, w.queue = w.queue, nil
		return nil
	})
	return resp, err
}

func (s *e2bService) RemoveWatcher(ctx context.Context, req *fs.RemoveWatcherRequest) (*fs.RemoveWatcherResponse, error) {
	err := s.call(ctx, "", nil, func(ctx context.Context, r *toolCallRecord) error {
		s.watchMu.Lock()
		w := s.watchers[req.WatcherId]
		delete(s.watchers, req.WatcherId)
		s.watchMu.Unlock()
		if w == nil {
			return status.Error(codes.NotFound, "watcher not found")
		}
		r.Status = "failed"
		w.stop()
		select {
		case <-ctx.Done():
			return guestStatus(ctx.Err())
		case <-w.done:
			if !w.confirmed {
				return w.err
			}
			return nil
		}
	})
	return &fs.RemoveWatcherResponse{}, err
}
