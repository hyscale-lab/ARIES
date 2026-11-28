package main

import (
	"context"
	"github.com/hyscale-lab/aries/pkg/replay"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/stats"
	"strconv"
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

func TestRestoreBacklogOrdersAdmissionsWithoutWaitingForCompletion(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	entered, resume := make(chan struct{}), make(chan struct{})
	g := newGate(func(context.Context) error { close(entered); <-resume; return nil })
	// The audit is in completion order. The two tied starts retain source order.
	g.schedule([]replay.Call{{Sequence: 3, StartOffset: 20}, {Sequence: 4, StartOffset: 10}, {Sequence: 5, StartOffset: 10}})
	g.due = time.Now().Add(time.Second)
	g.finish(ctx, 1, nil)
	g.finish(ctx, 2, nil)
	<-entered
	o := observer{ctx: ctx, g: g}
	arrivals := make(chan int, 3)
	call := func(n int) context.Context {
		return metadata.AppendToOutgoingContext(ctx, "aries-replay-source-sequence", strconv.Itoa(n))
	}
	for _, n := range []int{3, 5, 4} {
		go func() {
			if o.admit(call(n)) == nil {
				arrivals <- n
			}
		}()
	}
	for {
		g.mu.Lock()
		queued := len(g.waiting)
		g.mu.Unlock()
		if queued == 3 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(time.Millisecond):
		}
	}
	released := time.Now().UnixNano()
	close(resume)
	for _, want := range []int{4, 5, 3} {
		select {
		case n := <-arrivals:
			if n != want {
				t.Fatal("admission order", n, want)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		// Open the next dispatch when this RPC enters the transport, not on RPC end.
		o.HandleRPC(call(want), &stats.OutHeader{})
	}
	for _, n := range []int{3, 4, 5} {
		r := o.calls[n]
		if r.RequestUnixNS >= released || r.DispatchUnixNS < released || r.CompleteUnixNS != 0 {
			t.Fatal(r)
		}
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
