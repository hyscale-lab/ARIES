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
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	g.finish(ctx, 2, nil)
	done := make(chan error, 1)
	go func() { done <- g.admit(ctx, 3) }()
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
