package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	bridge "github.com/hyscale-lab/aries/pkg/bridge/grpc"
	v1 "github.com/hyscale-lab/aries/pkg/bridge/grpc/v1"
	"github.com/hyscale-lab/aries/pkg/core"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
)

func TestNativeBridgeReportsRPCBoundaries(t *testing.T) {
	var entered atomic.Int32
	second := make(chan struct{})
	first := make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		switch entered.Add(1) {
		case 1:
			close(first)
			select {
			case <-second:
			case <-time.After(time.Second):
				t.Error("second read blocked behind slow first read")
			}
		case 2:
			close(second)
		}
		w.Header().Set("Content-Type", "application/connect+json")
		payload := append([]byte("33188 65536\n"), bytes.Repeat([]byte{'z'}, 65536)...)
		for _, msg := range []string{`{"event":{"start":{"pid":1}}}`, `{"event":{"data":{"stdout":"` + base64.StdEncoding.EncodeToString(payload) + `"}}}`, `{"event":{"end":{"exited":true}}}`} {
			var h [5]byte
			binary.BigEndian.PutUint32(h[1:], uint32(len(msg)))
			w.Write(h[:])
			io.WriteString(w, msg)
		}
	}))
	defer s.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	g := &guest{url: s.URL, sandbox: "one", client: s.Client()}
	m, err := bridge.New(bridge.Options{SandboxID: "one", OutputDir: t.TempDir(), ResolveListen: func(context.Context) (core.BridgeListen, error) { return core.BridgeListen{BindHost: "127.0.0.1"}, nil }})
	if err != nil {
		t.Fatal(err)
	}
	ep, err := m.StartTarget(ctx, g)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Stop(ctx)
	count := 0
	o := observer{ctx: ctx, g: newGate(func(context.Context) error { count++; return nil })}
	o.g.due = time.Now().Add(3 * time.Second)
	cc, err := grpc.NewClient(ep.Address, grpc.WithNoProxy(), grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithUnaryInterceptor(o.unary), grpc.WithStreamInterceptor(o.stream), grpc.WithStatsHandler(&o))
	if err != nil {
		t.Fatal(err)
	}
	defer cc.Close()
	client := v1.NewSandboxClient(cc)
	read := func(n int) error {
		c := metadata.AppendToOutgoingContext(ctx, "aries-replay-source-sequence", strconv.Itoa(n))
		stream, err := client.ReadFile(c, &v1.ReadFileRequest{Path: "/file", MaxBytes: 3})
		if err != nil {
			return err
		}
		var data []byte
		for {
			msg, err := stream.Recv()
			if err == io.EOF {
				break
			}
			if err != nil {
				return err
			}
			data = append(data, msg.GetChunk()...)
		}
		if !bytes.Equal(data, []byte("zzz")) {
			t.Errorf("bad data: %v", data)
		}
		return nil
	}
	done := make(chan error, 1)
	go func() { done <- read(1) }()
	select {
	case <-first:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := read(2); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	select {
	case <-o.g.opened:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := read(3); err != nil {
		t.Fatal(err)
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if count != 1 {
		t.Fatal("checkpoint count", count)
	}
	for _, r := range o.calls[1:4] {
		if r.RequestUnixNS == 0 || r.DispatchUnixNS < r.RequestUnixNS || r.FirstReplyUnixNS < r.DispatchUnixNS || r.CompleteUnixNS < r.FirstReplyUnixNS {
			t.Fatal(r)
		}
	}
}
