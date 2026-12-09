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
	"github.com/moby/moby/api/types/events"
	"github.com/moby/moby/client"
)

type exitedExecClient struct{ fakeClient }

func (*exitedExecClient) ExecInspect(context.Context, string, client.ExecInspectOptions) (client.ExecInspectResult, error) {
	return client.ExecInspectResult{PID: 123, ExitCode: 0}, nil
}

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
		_, err := manager.StartCommand(ctx, "runtime", core.Command{Path: "/bin/true"}, false)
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
	api := &exitedExecClient{}
	api.attach = func(conn net.Conn) {
		// Docker declared two bytes, but only one arrived before disconnect.
		_, _ = conn.Write([]byte{1, 0, 0, 0, 0, 0, 0, 2, 'x'})
	}
	manager := Manager{client: api}
	h, err := manager.StartCommand(t.Context(), "runtime", core.Command{Path: "/bin/true"}, false)
	if err != nil {
		t.Fatal(err)
	}
	result, err := h.Wait(nil, nil)
	if !errors.Is(err, io.ErrUnexpectedEOF) || result.ExitCode != -1 {
		t.Fatalf("partial output frame: %+v, %v", result, err)
	}
}

type queuedOutput struct {
	ctx   context.Context
	queue chan []byte
}

func (w queuedOutput) Write(p []byte) (int, error) {
	select {
	case w.queue <- append([]byte(nil), p...):
		return len(p), nil
	case <-w.ctx.Done():
		return 0, w.ctx.Err()
	}
}

func TestCommandTimeoutWithFullOutputQueue(t *testing.T) {
	api := &exitedExecClient{}
	api.attach = func(conn net.Conn) { _, _ = conn.Write([]byte{1, 0, 0, 0, 0, 0, 0, 1, 'x'}) }
	manager := Manager{client: api}
	parent, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	h, err := manager.StartCommand(parent, "runtime", core.Command{Path: "/bin/true", Timeout: 100 * time.Millisecond}, false)
	if err != nil {
		t.Fatal(err)
	}
	queue := make(chan []byte, 1)
	queue <- []byte("full")
	result, err := h.Wait(queuedOutput{h.Context(), queue}, nil)
	if !errors.Is(err, context.DeadlineExceeded) || result.ExitCode != -1 || parent.Err() != nil {
		t.Fatalf("command timeout: %+v, %v; parent: %v", result, err, parent.Err())
	}
}

type ambiguousExitClient struct {
	fakeClient
	messages []events.Message
}

func (*ambiguousExitClient) ExecInspect(context.Context, string, client.ExecInspectOptions) (client.ExecInspectResult, error) {
	return client.ExecInspectResult{PID: 123, ContainerID: "runtime", ExitCode: 126}, nil
}

func (api *ambiguousExitClient) Events(ctx context.Context, _ client.EventsListOptions) client.EventsResult {
	messages := make(chan events.Message)
	errs := make(chan error, 1)
	go func() {
		defer close(errs)
		for _, message := range api.messages {
			select {
			case messages <- message:
			case <-ctx.Done():
				return
			}
		}
		errs <- io.EOF
	}()
	return client.EventsResult{Messages: messages, Err: errs}
}

func TestCommandRequiresExitEvidenceFor126(t *testing.T) {
	event := func(id, code string) events.Message {
		return events.Message{Type: events.ContainerEventType, Action: events.ActionExecDie,
			Actor: events.Actor{ID: "runtime", Attributes: map[string]string{"execID": id, "exitCode": code}}}
	}
	for _, test := range []struct {
		name     string
		evidence []events.Message
		want     int
	}{
		{"missing", nil, -1},
		{"sibling", []events.Message{event("other", "126")}, -1},
		{"conflict", []events.Message{event("exec-id", "127")}, -1},
		{"confirmed", []events.Message{event("exec-id", "126")}, 126},
	} {
		t.Run(test.name, func(t *testing.T) {
			api := &ambiguousExitClient{messages: test.evidence}
			manager := Manager{client: api}
			h, err := manager.StartCommand(t.Context(), "runtime", core.Command{Path: "/bin/true"}, false)
			if err != nil {
				t.Fatal(err)
			}
			result, err := h.Wait(nil, nil)
			if result.ExitCode != test.want || (err != nil) != (test.want < 0) {
				t.Fatalf("exit evidence: %+v, %v", result, err)
			}
		})
	}
}
