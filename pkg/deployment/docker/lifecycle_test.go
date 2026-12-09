package docker

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hyscale-lab/aries/pkg/core"
)

func TestCommandCancelDuringAttach(t *testing.T) {
	pending := make(chan struct{})
	released := make(chan error, 1)
	releaseTest := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/_ping"):
			w.Header().Set("API-Version", "1.55")
		case strings.HasSuffix(r.URL.Path, "/runtime/exec"):
			_, _ = io.WriteString(w, `{"Id":"exec-id"}`)
		case strings.HasSuffix(r.URL.Path, "/exec-id/start"):
			_, _ = io.Copy(io.Discard, r.Body)
			conn, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			defer conn.Close()
			close(pending)
			go func() { <-releaseTest; conn.Close() }()
			var b [1]byte
			_, err = conn.Read(b[:])
			released <- err
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	defer close(releaseTest)
	manager, err := New(Options{Socket: "tcp://" + server.Listener.Addr().String()})
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := manager.ExecStream(ctx, "runtime", core.Command{Path: "/bin/true"}, nil, nil, nil)
		done <- err
	}()
	select {
	case <-pending:
	case err := <-done:
		t.Fatalf("start failed before the handshake: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("start did not reach attach")
	}
	cancel()
	select {
	case err := <-released:
		if !errors.Is(err, io.EOF) {
			t.Fatalf("peer did not observe a clean socket close: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("cancellation left the handshake connection open")
	}
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("attach cancellation: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("start did not return after cancellation")
	}
}

func TestCommandRejectsIncompleteOutput(t *testing.T) {
	api := &fakeClient{}
	api.attach = func(conn net.Conn) {
		// Docker declared two bytes, but only one arrived before disconnect.
		_, _ = conn.Write([]byte{1, 0, 0, 0, 0, 0, 0, 2, 'x'})
	}
	manager := Manager{client: api}
	result, err := manager.ExecStream(t.Context(), "runtime", core.Command{Path: "/bin/true"}, nil, nil, nil)
	if !errors.Is(err, io.ErrUnexpectedEOF) || result.ExitCode != -1 {
		t.Fatalf("partial output frame: %+v, %v", result, err)
	}
}

type blockedOutput struct{}

func (blockedOutput) Write([]byte) (int, error) {
	return 0, errors.New("writer cannot observe the command deadline")
}
func (blockedOutput) WriteContext(ctx context.Context, _ []byte) (int, error) {
	<-ctx.Done()
	return 0, ctx.Err()
}

func TestExecStreamDeadlineWhileOutputBlocked(t *testing.T) {
	api := &fakeClient{}
	api.attach = func(conn net.Conn) { _, _ = conn.Write([]byte{1, 0, 0, 0, 0, 0, 0, 1, 'x'}) }
	manager := Manager{client: api}
	result, err := manager.ExecStream(t.Context(), "runtime", core.Command{Path: "/bin/true", Timeout: 50 * time.Millisecond}, nil, blockedOutput{}, nil)
	if !errors.Is(err, context.DeadlineExceeded) || result.ExitCode != -1 || t.Context().Err() != nil {
		t.Fatal(result, err)
	}
}

func TestExecStreamCannotSilentlyDropPipeEOF(t *testing.T) {
	// The test transport uses net.Pipe, which has no native CloseWrite.
	api := &fakeClient{}
	api.attach = func(conn net.Conn) { _, _ = io.Copy(io.Discard, conn) }
	manager := Manager{client: api}
	reader, writer := io.Pipe()
	writer.Close()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	result, err := manager.ExecStream(ctx, "runtime", core.Command{Path: "cat"}, reader, nil, nil)
	if !errors.Is(err, errors.ErrUnsupported) || result.ExitCode != -1 {
		t.Fatal(result, err)
	}
}
