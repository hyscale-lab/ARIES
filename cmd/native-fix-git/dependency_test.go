package main

import (
	"context"
	"errors"
	bridge "github.com/hyscale-lab/aries/pkg/bridge/grpc"
	v1 "github.com/hyscale-lab/aries/pkg/bridge/grpc/v1"
	"github.com/hyscale-lab/aries/pkg/replay"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"io"
	"net"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

func TestOnly13WaitsForConfirmedWrite(t *testing.T) {
	for _, receipt := range []string{write12Ack, "wrong", "timeout"} {
		o := observer{g: newGate(nil), write12: make(chan struct{})}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		call := func(n int) context.Context {
			return metadata.AppendToOutgoingContext(ctx, "aries-replay-source-sequence", strconv.Itoa(n))
		}
		readCtx, stop := context.WithCancel(call(13))
		done := make(chan error, 1)
		go func() { done <- o.admit(readCtx) }()
		for {
			o.mu.Lock()
			arrived := o.calls[13].RequestUnixNS != 0
			o.mu.Unlock()
			if arrived {
				break
			}
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-time.After(time.Millisecond):
			}
		}
		if err := o.admit(call(14)); err != nil {
			t.Fatal(err)
		}
		select {
		case <-done:
			t.Fatal("read passed before write")
		default:
		}
		before := time.Now().UnixNano()
		if receipt == "timeout" {
			stop()
		} else {
			o.writeReceipt(receipt)
		}
		err := <-done
		if receipt == write12Ack && (err != nil || o.calls[13].DispatchUnixNS < before) || receipt != write12Ack && (err == nil || o.calls[13].DispatchUnixNS != 0) {
			t.Fatal(receipt, err, o.calls[13])
		}
		if receipt == "timeout" && !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		if o.calls[13].DependencyWaitNS <= 0 || o.calls[14].DependencyWaitNS != 0 {
			t.Fatal(o.calls)
		}
		stop()
		cancel()
	}
}

type delayedWriteServer struct {
	v1.UnimplementedSandboxServer
	other   chan struct{}
	written atomic.Bool
}

func (s *delayedWriteServer) WriteFile(st v1.Sandbox_WriteFileServer) error {
	var size int
	for {
		m, err := st.Recv()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		size += len(m.GetChunk())
	}
	select {
	case <-st.Context().Done():
		return st.Context().Err()
	case <-s.other:
	}
	s.written.Store(true)
	return st.SendAndClose(&v1.WriteFileResponse{BytesWritten: int64(size)})
}
func (s *delayedWriteServer) Exec(ctx context.Context, _ *v1.ExecRequest) (*v1.ExecResponse, error) {
	md, _ := metadata.FromIncomingContext(ctx)
	if md.Get("aries-replay-source-sequence")[0] == "14" {
		close(s.other)
	} else if !s.written.Load() {
		return nil, errors.New("read dispatched before write")
	}
	return &v1.ExecResponse{Reason: v1.Reason_REASON_COMPLETED}, nil
}
func TestEvidenceCallerReleases13WithActualWriteReply(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := grpc.NewServer()
	v1.RegisterSandboxServer(s, &delayedWriteServer{other: make(chan struct{})})
	go s.Serve(l)
	defer s.Stop()
	o := observer{ctx: ctx, g: newGate(nil), write12: make(chan struct{})}
	c, err := grpc.NewClient(l.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithNoProxy(), grpc.WithUnaryInterceptor(o.unary), grpc.WithStreamInterceptor(o.stream), grpc.WithStatsHandler(&o))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	p := replay.Plan{OriginType: "aries", Calls: []replay.Call{
		{Sequence: 12, Operation: "WriteFile", Path: "/f", Body: make([]byte, 332), ResponseCode: "OK"},
		{Sequence: 13, Operation: "Exec", ResponseCode: "OK", StartOffset: time.Millisecond},
		{Sequence: 14, Operation: "Exec", ResponseCode: "OK", StartOffset: 30 * time.Millisecond},
	}}
	err = bridge.ReplayEvidence(ctx, time.Second, v1.NewSandboxClient(c), p, func(n uint64, h string) {
		if n == 12 {
			o.writeReceipt(h)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	a, b, x := o.calls[12], o.calls[13], o.calls[14]
	if b.DependencyWaitNS <= 0 || b.RequestUnixNS >= a.CompleteUnixNS || x.CompleteUnixNS == 0 || x.DispatchUnixNS >= a.CompleteUnixNS || b.DispatchUnixNS < a.CompleteUnixNS {
		t.Fatal(a, b, x)
	}
}

func TestDependencyRequiresRawPOST(t *testing.T) {
	const post = "4c2cccd8bcf630486fb1725030590effa9899c10ec1a3d91ba1fe9721e477d26"
	const pre = "09a3fbbcd1a214d7ccf33c2ffabf29b2d6929a3f4166c388725d71ee36428631"
	for _, hash := range []string{post, pre, ""} {
		row := replay.EvidenceRow{Sequence: 13, Operation: "Exec", Comparison: "matched", ActualSHA256: hash, CallerSHA256: hash, ExpectedSHA256: post}
		if got := confirmedPOST([]replay.EvidenceRow{row}); got != (hash == post) {
			t.Fatal(hash, got)
		}
	}
}
