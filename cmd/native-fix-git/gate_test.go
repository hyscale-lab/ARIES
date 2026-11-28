package main

import (
	"context"
	"testing"
	"time"
)

func TestCheckpointHoldsAdmission(t *testing.T) {
	entered := make(chan struct{})
	resume := make(chan struct{})
	g := newGate(func(context.Context) error { close(entered); <-resume; return nil })
	g.due = time.Now().Add(time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	g.finish(ctx, 2, nil)
	done := make(chan error, 1)
	select {
	case <-entered:
		t.Fatal("checkpoint before call 1 finished")
	default:
	}
	g.finish(ctx, 1, nil)
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	go func() { done <- g.admit(ctx, 3) }()
	select {
	case <-done:
		t.Fatal("admitted before validation")
	default:
	}
	close(resume)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestMissedCheckpointLeavesScheduleOpen(t *testing.T) {
	for _, alreadySubmitted := range []bool{true, false} {
		g := newGate(func(context.Context) error { t.Error("checkpoint outside idle gap"); return nil })
		g.due = time.Now().Add(-time.Second)
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		if alreadySubmitted {
			g.due = time.Now().Add(time.Second)
			if err := g.admit(ctx, 3); err != nil {
				t.Fatal(err)
			}
		}
		g.finish(ctx, 1, nil)
		g.finish(ctx, 2, nil)
		if err := g.admit(ctx, 4); err != nil {
			t.Fatal(err)
		}
		if g.state != "missed" {
			t.Fatal(g.state)
		}
		cancel()
	}
}
