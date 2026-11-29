package main

import (
	"context"
	"errors"
	"sync"
)

// One controller per arm. Hold the admission lock through publication and restore.
type session struct {
	mu                 sync.Mutex
	latest             string
	branch, caller     string
	live, dirty, stock bool
	pending            int
	failed             error
	restore            func(context.Context, string) error
	publish            func(context.Context, string, int) (string, error)
}

type boundaryReceipt struct {
	Step                   int
	Parent, Latest, Action string
	Pending                int
}

// Use only when no provider operation started and the live VM is still owned.
var errLivePreserved = errors.New("publication did not start; live guest retained")

func (s *session) begin(ctx context.Context, path string, view *immutableFile) (string, *immutableFile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := errors.Join(s.failed, ctx.Err()); err != nil {
		return "", nil, err
	}
	if s.stock || s.dirty || s.live || view == nil || view.key != (viewKey{s.branch, s.latest, s.caller, path}) {
		view = nil
		if !s.live {
			if err := s.restore(ctx, s.latest); err != nil {
				s.failed = err
				return "", nil, err
			}
			s.live = true
		}
		s.dirty = true
	}
	s.pending++
	return s.latest, view, nil
}
func (s *session) end() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pending--
}
func (s *session) boundary(ctx context.Context, step int, pause bool) (boundaryReceipt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := boundaryReceipt{Step: step, Parent: s.latest, Latest: s.latest, Pending: s.pending, Action: "stay-live"}
	if s.failed != nil {
		r.Action = "recovery-failed"
		return r, s.failed
	}
	if !pause || s.pending != 0 {
		if !pause && !s.live {
			if err := s.restore(ctx, s.latest); err != nil {
				s.failed = err
				r.Action = "recovery-failed"
				return r, err
			}
			s.live = true
		}
		if s.live {
			s.dirty = true
		}
		return r, nil
	}
	if !s.stock && !s.dirty && !s.live {
		r.Action = "reuse"
		return r, nil
	}
	id, err := s.publish(ctx, s.latest, step)
	if err == nil && (id == "" || id == s.latest) {
		err = errors.New("invalid child generation")
	}
	if err != nil {
		if errors.Is(err, errLivePreserved) && s.live {
			s.dirty = true
			r.Action = "publish-failed-live"
			return r, err
		}
		s.failed = err
		r.Action = "recovery-failed"
		return r, err
	}
	s.latest, s.live, s.dirty = id, false, false
	r.Latest, r.Action = id, "publish"
	return r, nil
}
