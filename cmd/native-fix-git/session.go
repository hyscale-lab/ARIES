package main

import (
	"bytes"
	"context"
	"crypto/sha256"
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
	artifact           *snapshotArtifact
	artifactPause      bool
	failed             error
	restore            func(context.Context, string) error
	publish            func(context.Context, string, int) (string, error)
}

type snapshotArtifact struct {
	key    viewKey
	data   []byte
	digest [32]byte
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
	if s.artifact != nil && s.pending != 0 {
		return "", nil, errors.New("fixture owner busy")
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

// The request names a published generation. This host operation has no guest
// fallback and takes no paths. Offset and length are exact byte counts.
func (s *session) readArtifact(ctx context.Context, key viewKey, offset, length int) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := errors.Join(ctx.Err(), s.failed); err != nil {
		return nil, err
	}
	if !s.artifactPause || s.pending != 0 || s.live || s.dirty || s.artifact == nil || key != (viewKey{s.branch, s.latest, s.caller, artifactName}) || key != s.artifact.key {
		return nil, errors.New("snapshot artifact unavailable")
	}
	data := s.artifact.data
	if sha256.Sum256(data) != s.artifact.digest {
		return nil, errors.New("snapshot artifact digest differs")
	}
	if offset < 0 || length < 0 || offset > len(data) || length > len(data)-offset {
		return nil, errors.New("invalid artifact range")
	}
	return bytes.Clone(data[offset : offset+length]), nil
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
