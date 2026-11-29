package main

import (
	"cmp"
	"context"
	"errors"
	"github.com/hyscale-lab/aries/pkg/replay"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/stats"
	"slices"
	"strconv"
	"sync"
	"time"
)

type gate struct {
	mu          sync.Mutex
	before      [3]bool
	action      func(context.Context) error
	opened      chan struct{}
	err         error
	due         time.Time
	state       string
	rank        map[int]int
	waiting     map[int]chan struct{}
	dispatching int
}

func (g *gate) schedule(calls []replay.Call) {
	ordered := slices.Clone(calls)
	slices.SortStableFunc(ordered, func(a, b replay.Call) int { return cmp.Compare(a.StartOffset, b.StartOffset) })
	g.rank = make(map[int]int, len(calls))
	for i, c := range ordered {
		g.rank[int(c.Sequence)] = i
	}
}

// Release one admission. Outgoing headers release the next one before completion.
func (g *gate) next() {
	if g.dispatching != 0 || g.state != "restored" {
		return
	}
	next := 0
	for n := range g.waiting {
		if next == 0 || g.rank[n] < g.rank[next] {
			next = n
		}
	}
	if next != 0 {
		g.dispatching = next
		close(g.waiting[next])
	}
}
func (g *gate) dispatched(n int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	delete(g.waiting, n)
	if g.dispatching == n {
		g.dispatching = 0
		g.next()
	}
}
func newGate(action func(context.Context) error) *gate {
	g := &gate{action: action, opened: make(chan struct{}), state: "pending", waiting: make(map[int]chan struct{})}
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
	var turn chan struct{}
	if g.state == "running" || len(g.waiting) > 0 && g.state == "restored" {
		turn = make(chan struct{})
		g.waiting[n] = turn
	}
	g.mu.Unlock()
	select {
	case <-ctx.Done():
		g.dispatched(n)
		return ctx.Err()
	case <-g.opened:
		if g.err != nil || turn == nil {
			return g.err
		}
	}
	select {
	case <-turn:
		if ctx.Err() == nil {
			return nil
		}
	case <-ctx.Done():
	}
	g.dispatched(n)
	return ctx.Err()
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
			g.next()
			close(g.opened)
		}()
	}
}

type timing struct {
	DependencyWaitNS                                                int64
	Sequence                                                        int
	RequestUnixNS, DispatchUnixNS, FirstReplyUnixNS, CompleteUnixNS int64
}
type observer struct {
	campaign *campaign
	write12  chan struct{}
	writeOK  bool
	ctx      context.Context
	g        *gate
	mu       sync.Mutex
	calls    [18]timing
}

// This is the successful WriteFile response for the bound occurrence, including
// its byte count, creation flag and terminal OK status. It is not a file digest.
const write12Ack = "1f5cb67f1b305c0096c552aa02bbe4c762cc0be4d960da8191ba7458f882b76f"

func (o *observer) writeReceipt(h string) {
	o.writeOK = h == write12Ack
	close(o.write12)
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
	if n == 13 && o.write12 != nil {
		select {
		case <-o.write12:
		default:
			start := time.Now()
			select {
			case <-ctx.Done():
			case <-o.write12:
			}
			wait := time.Since(start)
			o.mu.Lock()
			o.calls[n].DependencyWaitNS = wait.Nanoseconds()
			o.mu.Unlock()
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if !o.writeOK {
			return errors.New("source dependency: write 12 acknowledgement differs")
		}
	}
	if err := o.g.admit(ctx, n); err != nil {
		return err
	}
	o.mu.Lock()
	if o.campaign != nil {
		if err := o.campaign.admit(ctx, n); err != nil {
			o.mu.Unlock()
			return err
		}
	}
	o.calls[n].DispatchUnixNS = time.Now().UnixNano()
	o.mu.Unlock()
	return nil
}
func (o *observer) unary(ctx context.Context, m string, req, reply any, cc *grpc.ClientConn, invoke grpc.UnaryInvoker, opts ...grpc.CallOption) error {
	if err := o.admit(ctx); err != nil {
		return err
	}
	defer o.g.dispatched(seq(ctx))
	return invoke(ctx, m, req, reply, cc, opts...)
}
func (o *observer) stream(ctx context.Context, d *grpc.StreamDesc, cc *grpc.ClientConn, m string, stream grpc.Streamer, opts ...grpc.CallOption) (grpc.ClientStream, error) {
	if err := o.admit(ctx); err != nil {
		return nil, err
	}
	s, err := stream(ctx, d, cc, m, opts...)
	if err != nil {
		o.g.dispatched(seq(ctx))
	}
	return s, err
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
	case *stats.OutHeader:
		o.g.dispatched(n)
	case *stats.InPayload:
		if o.calls[n].FirstReplyUnixNS == 0 {
			o.calls[n].FirstReplyUnixNS = time.Now().UnixNano()
		}
	case *stats.End:
		o.g.dispatched(n)
		o.calls[n].CompleteUnixNS = time.Now().UnixNano()
		o.g.finish(o.ctx, n, e.Error)
	}
}
