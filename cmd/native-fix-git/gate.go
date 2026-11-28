package main

import (
	"context"
	"errors"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/stats"
	"strconv"
	"sync"
	"time"
)

type gate struct {
	mu     sync.Mutex
	before [3]bool
	action func(context.Context) error
	opened chan struct{}
	err    error
	due    time.Time
	state  string
}

func newGate(action func(context.Context) error) *gate {
	g := &gate{action: action, opened: make(chan struct{}), state: "pending"}
	if action == nil {
		g.state = "disabled"
		close(g.opened)
	}
	return g
}
func (g *gate) admit(ctx context.Context, n int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if n < 1 || n > 17 {
		return errors.New("unknown source sequence")
	}
	if n <= 2 {
		return nil
	}
	g.mu.Lock()
	if g.state == "pending" {
		g.state = "missed"
		close(g.opened)
	}
	g.mu.Unlock()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-g.opened:
		return g.err
	}
}
func (g *gate) finish(ctx context.Context, n int, err error) {
	if n < 1 || n > 2 || g.action == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.before[n] {
		return
	}
	g.before[n] = true
	if g.state != "pending" {
		return
	}
	if err != nil {
		g.err = err
	}
	if g.before[1] && g.before[2] {
		if g.err != nil {
			g.state = "failed"
			close(g.opened)
			return
		}
		if !time.Now().Before(g.due) {
			g.state = "missed"
			close(g.opened)
			return
		}
		go func() {
			g.mu.Lock()
			if g.state != "pending" {
				g.mu.Unlock()
				return
			}
			if !time.Now().Before(g.due) {
				g.state = "missed"
				close(g.opened)
				g.mu.Unlock()
				return
			}
			g.state = "running"
			g.mu.Unlock()
			err := g.action(ctx)
			g.mu.Lock()
			defer g.mu.Unlock()
			g.err = err
			g.state = "restored"
			if err != nil {
				g.state = "failed"
			}
			close(g.opened)
		}()
	}
}

type timing struct {
	Sequence                                                        int
	RequestUnixNS, DispatchUnixNS, FirstReplyUnixNS, CompleteUnixNS int64
}
type observer struct {
	ctx   context.Context
	g     *gate
	mu    sync.Mutex
	calls [18]timing
}

func seq(ctx context.Context) int {
	md, _ := metadata.FromOutgoingContext(ctx)
	v := md.Get("aries-replay-source-sequence")
	if len(v) != 1 {
		return 0
	}
	n, _ := strconv.Atoi(v[0])
	return n
}
func (o *observer) admit(ctx context.Context) error {
	n := seq(ctx)
	if n < 1 || n > 17 {
		return errors.New("invalid replay metadata")
	}
	o.mu.Lock()
	if o.calls[n].Sequence != 0 {
		o.mu.Unlock()
		return errors.New("duplicate submission")
	}
	o.calls[n] = timing{Sequence: n, RequestUnixNS: time.Now().UnixNano()}
	o.mu.Unlock()
	if err := o.g.admit(ctx, n); err != nil {
		return err
	}
	o.mu.Lock()
	o.calls[n].DispatchUnixNS = time.Now().UnixNano()
	o.mu.Unlock()
	return nil
}
func (o *observer) unary(ctx context.Context, m string, req, reply any, cc *grpc.ClientConn, invoke grpc.UnaryInvoker, opts ...grpc.CallOption) error {
	if err := o.admit(ctx); err != nil {
		return err
	}
	return invoke(ctx, m, req, reply, cc, opts...)
}
func (o *observer) stream(ctx context.Context, d *grpc.StreamDesc, cc *grpc.ClientConn, m string, stream grpc.Streamer, opts ...grpc.CallOption) (grpc.ClientStream, error) {
	if err := o.admit(ctx); err != nil {
		return nil, err
	}
	return stream(ctx, d, cc, m, opts...)
}
func (o *observer) TagRPC(ctx context.Context, _ *stats.RPCTagInfo) context.Context   { return ctx }
func (o *observer) TagConn(ctx context.Context, _ *stats.ConnTagInfo) context.Context { return ctx }
func (o *observer) HandleConn(context.Context, stats.ConnStats)                       {}
func (o *observer) HandleRPC(ctx context.Context, s stats.RPCStats) {
	n := seq(ctx)
	if n < 1 || n > 17 {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	switch e := s.(type) {
	case *stats.InPayload:
		if o.calls[n].FirstReplyUnixNS == 0 {
			o.calls[n].FirstReplyUnixNS = time.Now().UnixNano()
		}
	case *stats.End:
		o.calls[n].CompleteUnixNS = time.Now().UnixNano()
		o.g.finish(o.ctx, n, e.Error)
	}
}
