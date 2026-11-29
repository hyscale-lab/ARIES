package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"testing"
)

// Control only. The worker always calls the stock publisher.
func TestSessionLatestGeneration(t *testing.T) {
	ctx := context.Background()
	contents := map[string]string{"S0": "old"}
	live := ""
	s := session{latest: "S0", branch: "fixture", caller: "root", restore: func(_ context.Context, id string) error {
		live = contents[id]
		return nil
	}, publish: func(_ context.Context, parent string, step int) (string, error) {
		id := map[int]string{2: "S2", 4: "S4"}[step]
		if id == "" || (step == 2 && parent != "S0") || (step == 4 && parent != "S2") {
			return "", errors.New("wrong parent or step")
		}
		contents[id] = live
		return id, nil
	}}
	for i, want := range []string{"S0", "S2", "S2", "S4"} {
		step := i + 1
		read := step%2 == 1
		var v *immutableFile
		if read {
			data := []byte(contents[s.latest])
			var err error
			v, err = validatedFile(viewKey{"fixture", s.latest, "root", "/file"}, 0444, data, sha256.Sum256(data), true)
			if err != nil {
				t.Fatal(err)
			}
		}
		gen, immutable, err := s.begin(ctx, "/file", v)
		if err != nil || read != (immutable != nil) {
			t.Fatalf("step %d admission: %v %v", step, immutable, err)
		}
		if read {
			r, _, _ := immutable.open(viewKey{"fixture", gen, "root", "/file"})
			b, err := io.ReadAll(r)
			if err != nil || string(b) != map[int]string{1: "old", 3: "new"}[step] {
				t.Fatal("stale read", step, gen)
			}
		} else {
			if live != map[int]string{2: "old", 4: "new"}[step] {
				t.Fatal("stale restore", step, gen)
			}
			live = "new"
		}
		s.end()
		r, err := s.boundary(ctx, step, true)
		if err != nil || r.Latest != want || r.Action != map[bool]string{true: "reuse", false: "publish"}[read] {
			t.Fatalf("step %d: %+v %v", step, r, err)
		}
	}
}

func TestPublishFence(t *testing.T) {
	ctx := context.Background()
	staged, release := make(chan struct{}), make(chan struct{})
	s := session{latest: "S0", live: true, dirty: true,
		publish: func(context.Context, string, int) (string, error) { close(staged); <-release; return "S2", nil },
		restore: func(_ context.Context, id string) error {
			if id != "S2" {
				return errors.New("restored partial generation")
			}
			return nil
		}}
	done := make(chan error)
	go func() { _, err := s.boundary(ctx, 2, true); done <- err }()
	<-staged
	started := make(chan struct{})
	go func() {
		close(started)
		id, _, err := s.begin(ctx, "", nil)
		if id != "S2" {
			err = errors.New("wrong admission parent")
		}
		done <- err
	}()
	<-started
	close(release)
	for range 2 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	s.end()
}

func TestPreservedFailureReadsLive(t *testing.T) {
	s := session{latest: "S0", live: true, dirty: true, publish: func(context.Context, string, int) (string, error) { return "", errLivePreserved }}
	r, err := s.boundary(context.Background(), 2, true)
	if err == nil || r.Action != "publish-failed-live" || r.Latest != "S0" {
		t.Fatal(r, err)
	}
	_, v, err := s.begin(context.Background(), "/file", &immutableFile{key: viewKey{"", "S0", "", "/file"}})
	if err != nil || v != nil {
		t.Fatal("failed publish rolled back live state")
	}
	s.end()
}

func TestImmutableControlBinding(t *testing.T) {
	data := []byte("one\ntwo\n")
	key := viewKey{"arm-a", "S2", "root", "/app/file"}
	v, err := validatedFile(key, 0444, data, sha256.Sum256(data), true)
	if err != nil {
		t.Fatal(err)
	}
	data[0] = 'X'
	for _, k := range []viewKey{key, {"arm-b", "S2", "root", "/app/file"}, {"arm-a", "S0", "root", "/app/file"}, {"arm-a", "S2", "other", "/app/file"}, {"arm-a", "S2", "root", "/app/../app/file"}} {
		r, stat, ok := v.open(k)
		if ok != (k == key) {
			t.Fatal(k, ok)
		}
		if ok {
			b, err := io.ReadAll(r)
			if err != nil || string(b) != "one\ntwo\n" || stat.Size() != 8 || stat.Mode() != 0444 {
				t.Fatal("changed view")
			}
		}
	}
	if _, err := validatedFile(key, 0444, data, sha256.Sum256(data), false); err == nil {
		t.Fatal("accepted observer-dependent read")
	}
	if _, err := validatedFile(key, 0444, data, sha256.Sum256(nil), true); err == nil {
		t.Fatal("accepted wrong snapshot bytes")
	}
}

func TestSessionFailureAndProgress(t *testing.T) {
	ctx := context.Background()
	pubs := 0
	s := session{latest: "S0", restore: func(context.Context, string) error { return nil }, publish: func(context.Context, string, int) (string, error) {
		pubs++
		return "", errors.New("publication uncertain")
	}}
	if _, _, err := s.begin(ctx, "", nil); err != nil {
		t.Fatal(err)
	}
	r, err := s.boundary(ctx, 1, true)
	if err != nil || r.Action != "stay-live" || r.Pending != 1 {
		t.Fatal(r, err)
	}
	s.end()
	r, err = s.boundary(ctx, 1, false)
	if err != nil || r.Action != "stay-live" || pubs != 0 {
		t.Fatal(r, err)
	}
	if _, used, err := s.begin(ctx, "", nil); err != nil || used != nil {
		t.Fatal("read cleared live changes")
	}
	s.end()
	r, err = s.boundary(ctx, 2, true)
	if err == nil || r.Latest != "S0" || r.Action != "recovery-failed" {
		t.Fatal(r, err)
	}
	if _, _, err := s.begin(ctx, "", nil); err == nil {
		t.Fatal("admitted stale read")
	}

	woke := false
	s2 := session{latest: "S0", restore: func(context.Context, string) error { woke = true; return nil }}
	r, err = s2.boundary(ctx, 1, false)
	if err != nil || !woke || r.Action != "stay-live" {
		t.Fatal("unknown progress needs a live VM", r, err)
	}
}
