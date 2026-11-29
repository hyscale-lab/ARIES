package main

import (
	"context"
	"crypto/sha256"
	"testing"
)

func TestArtifactReadNeverDispatchesToGuest(t *testing.T) {
	k := viewKey{"branch", "S2", "single-owner", artifactName}
	b := []byte("new")
	v := &snapshotArtifact{k, b, sha256.Sum256(b)}
	s := session{latest: "S2", branch: k.branch, caller: k.caller, artifact: v, artifactPause: true, restore: func(context.Context, string) error { t.Fatal("artifact API woke guest"); return nil }}
	for _, bad := range []viewKey{{"other", "S2", k.caller, artifactName}, {"branch", "S0", k.caller, artifactName}, {"branch", "S2", "another", artifactName}, {"branch", "S2", k.caller, fixturePath}} {
		if _, err := s.readArtifact(context.Background(), bad, 0, 3); err == nil {
			t.Fatal("returned unowned artifact", bad)
		}
	}
	got, err := s.readArtifact(context.Background(), k, 1, 2)
	if err != nil || string(got) != "ew" {
		t.Fatal(string(got), err)
	}
	got[0] = 'x'
	again, err := s.readArtifact(context.Background(), k, 0, 3)
	if err != nil || string(again) != "new" {
		t.Fatal("mutable reply")
	}
	s.pending = 1
	if _, err := s.readArtifact(context.Background(), k, 0, 3); err == nil {
		t.Fatal("concurrent admission allowed")
	}
	s.pending = 0
	for _, r := range [][2]int{{-1, 1}, {0, -1}, {0, 4}, {4, 0}} {
		if _, err := s.readArtifact(context.Background(), k, r[0], r[1]); err == nil {
			t.Fatal("invalid range", r)
		}
	}
	s.artifactPause = false
	if _, err := s.readArtifact(context.Background(), k, 0, 3); err == nil {
		t.Fatal("missing pause grant")
	}
	s.artifactPause = true
	b[0] = 'x'
	if _, err := s.readArtifact(context.Background(), k, 0, 3); err == nil {
		t.Fatal("corrupt artifact admitted")
	}
	b[0] = 'n'
	s.live, s.dirty = true, true
	if _, err := s.readArtifact(context.Background(), k, 0, 3); err == nil {
		t.Fatal("dirty branch returned stale artifact")
	}
}

func TestArtifactPublicationFencesStaleReader(t *testing.T) {
	ctx := context.Background()
	key := viewKey{"b", "S0", artifactOwner, artifactName}
	s := session{branch: "b", caller: artifactOwner, latest: "S0", live: true, dirty: true, artifactPause: true, artifact: &snapshotArtifact{key, []byte("old"), sha256.Sum256([]byte("old"))}}
	staged, release, ready := make(chan struct{}), make(chan struct{}), make(chan struct{})
	s.publish = func(context.Context, string, int) (string, error) {
		close(staged)
		<-release
		next := key
		next.generation = "S2"
		s.artifact = &snapshotArtifact{next, []byte("new"), sha256.Sum256([]byte("new"))}
		return "S2", nil
	}
	done := make(chan error, 1)
	go func() { _, err := s.boundary(ctx, 2, true); done <- err }()
	<-staged
	result := make(chan error, 1)
	go func() { close(ready); _, err := s.readArtifact(ctx, key, 0, 3); result <- err }()
	<-ready
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := <-result; err == nil {
		t.Fatal("admitted stale artifact")
	}
	key.generation = "S2"
	b, err := s.readArtifact(ctx, key, 0, 3)
	if err != nil || string(b) != "new" {
		t.Fatal("generation and bytes not coherent", b, err)
	}
}
