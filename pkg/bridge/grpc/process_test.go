package grpc

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hyscale-lab/aries/internal/guestprocess"
	pb "github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/process"
	"github.com/hyscale-lab/aries/pkg/bridge/target"
	"github.com/hyscale-lab/aries/pkg/core"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

const fixturePID = 314

type processBackend struct {
	admissionBackend
	run func(context.Context, guestprocess.Launch, io.Reader, *json.Encoder) error
}

type stagingBackend struct {
	processBackend
	entered                     chan context.Context
	allow                       chan struct{}
	uploadErr                   error
	uploads, removals, commands atomic.Int32
}

func (b *stagingBackend) PrepareGuest(ctx context.Context, _ string) (string, error) {
	b.uploads.Add(1)
	select {
	case b.entered <- ctx:
	case <-ctx.Done():
		return "/guest", ctx.Err()
	}
	select {
	case <-ctx.Done():
		return "/guest", ctx.Err()
	case <-b.allow:
		return "/guest", b.uploadErr
	}
}

func TestProcessStagingLoss(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), defaultBridgeCleanup)
	defer cancel()
	b := &stagingBackend{entered: make(chan context.Context, 1), allow: make(chan struct{}), uploadErr: io.ErrUnexpectedEOF}
	close(b.allow)
	m, _, client, _ := processBridge(t, b)
	defer stop(t, m)
	for range 2 {
		stream, err := client.Start(ctx, &pb.StartRequest{Process: &pb.ProcessConfig{Cmd: "task"}})
		if err == nil {
			_, err = stream.Recv()
		}
		if status.Code(err) != codes.Internal {
			t.Fatal(err)
		}
	}
	stop(t, m)
	if b.uploads.Load() != 1 || b.removals.Load() != 1 {
		t.Fatal(b.uploads.Load(), b.removals.Load())
	}
}

func (b *stagingBackend) RemoveGuest(context.Context, string, string) error {
	b.removals.Add(1)
	return nil
}

type stagingStream struct {
	pb.Process_StartServer
	ctx context.Context
}

func (s stagingStream) Context() context.Context     { return s.ctx }
func (s stagingStream) Send(*pb.StartResponse) error { return errors.New("unexpected dispatch") }

func TestProcessStaging(t *testing.T) {
	for _, mode := range []string{"detach", "revoke"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), defaultBridgeCleanup)
			defer cancel()
			b := &stagingBackend{entered: make(chan context.Context, 1), allow: make(chan struct{})}
			b.run = func(_ context.Context, l guestprocess.Launch, _ io.Reader, out *json.Encoder) error {
				b.commands.Add(1)
				if err := out.Encode(guestprocess.Event{PID: fixturePID}); err != nil {
					return err
				}
				return out.Encode(guestprocess.Event{End: &guestprocess.Exit{Exited: true}})
			}
			m, grant, client, _ := processBridge(t, b)
			defer stop(t, m)
			observer, detach := context.WithCancel(ctx)
			defer detach()
			first := make(chan error, 1)
			req := &pb.StartRequest{Process: &pb.ProcessConfig{Cmd: "task"}}
			go func() { first <- m.active.e2b.Start(req, stagingStream{ctx: observer}) }()
			var staging context.Context
			select {
			case staging = <-b.entered:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			if _, ok := staging.Deadline(); !ok {
				t.Error("unbounded staging")
			}
			if mode == "detach" {
				second, err := client.Start(ctx, req)
				if err != nil {
					t.Fatal(err)
				}
				detach()
				if staging.Err() != nil {
					t.Error("observer canceled staging")
				}
				close(b.allow)
				if e, err := second.Recv(); err != nil || e.GetEvent().GetStart() == nil {
					t.Fatal(e, err)
				}
				if e, err := second.Recv(); err != nil || e.GetEvent().GetEnd() == nil {
					t.Fatal(e, err)
				}
				if b.commands.Load() != 1 {
					t.Fatal("wrong dispatch count", b.commands.Load())
				}
			} else {
				grant.Revoke()
				select {
				case <-staging.Done():
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
				if b.commands.Load() != 0 {
					t.Fatal("dispatch after revoke")
				}
			}
			if err := <-first; status.Code(err) != codes.Canceled {
				t.Fatal(err)
			}
			stop(t, m)
			if b.uploads.Load() != 1 || b.removals.Load() != 1 {
				t.Fatal(b.uploads.Load(), b.removals.Load())
			}
		})
	}
}

func TestProcessLaunchSettings(t *testing.T) {
	const timeout = 5 * time.Second
	ctx, cancel := context.WithTimeout(t.Context(), timeout)
	defer cancel()
	var attempts atomic.Int32
	b := &processBackend{run: func(ctx context.Context, launch guestprocess.Launch, in io.Reader, out *json.Encoder) error {
		attempts.Add(1)
		if launch.Dir != "/tmp" || launch.Stdin || launch.Timeout != timeout {
			return out.Encode(guestprocess.Event{Failure: true})
		}
		if err := out.Encode(guestprocess.Event{PID: fixturePID}); err != nil {
			return err
		}
		if _, err := io.Copy(io.Discard, in); err != nil {
			return err
		}
		return out.Encode(guestprocess.Event{Released: true})
	}}
	m, grant, client, _ := processBridge(t, b)
	defer stop(t, m)
	dir, stdin := "/tmp", false
	req := &pb.StartRequest{Process: &pb.ProcessConfig{Cmd: "/bin/true", Cwd: &dir}, Stdin: &stdin}
	for _, bad := range []string{"-1", "10000000000", "bad"} {
		s, err := client.Start(metadata.AppendToOutgoingContext(ctx, "connect-timeout-ms", bad), req)
		if err == nil {
			_, err = s.Recv()
		}
		if status.Code(err) != codes.InvalidArgument {
			t.Fatal(err)
		}
	}
	if attempts.Load() != 0 {
		t.Fatal("invalid timeout dispatched")
	}
	s, err := client.Start(metadata.AppendToOutgoingContext(ctx, "connect-timeout-ms", "5000", "keepalive-ping-interval", "1"), req)
	if err != nil {
		t.Fatal(err)
	}
	if e, err := s.Recv(); err != nil || e.GetEvent().GetStart() == nil {
		t.Fatal(e, err)
	}
	if e, err := s.Recv(); err != nil || e.GetEvent().GetKeepalive() == nil {
		t.Fatal(e, err)
	}
	grant.Revoke()
	if _, err := s.Recv(); err == nil {
		t.Fatal("reported child exit on release")
	}
}

func (*processBackend) PrepareGuest(context.Context, string) (string, error) { return "/guest", nil }
func (*processBackend) RemoveGuest(context.Context, string, string) error    { return nil }
func (b *processBackend) ExecStream(ctx context.Context, id string, c core.Command, in io.Reader, out, _ io.Writer) (core.CommandResult, error) {
	// The helper opens a terminal itself; the transport never gets a PTY request.
	if c.Path != "/guest" || c.User != "33:33" || c.Dir != "/work" || id != "one" || !c.StreamProtocol || c.PTY {
		return core.CommandResult{}, errors.ErrUnsupported
	}
	var launch guestprocess.Launch
	if err := json.NewDecoder(in).Decode(&launch); err != nil {
		return core.CommandResult{}, err
	}
	return core.CommandResult{}, b.run(ctx, launch, in, json.NewEncoder(out))
}

func processBridge(t *testing.T, b target.Backend) (*Manager, *target.Borrowed, pb.ProcessClient, core.ToolEndpoint) {
	t.Helper()
	return processBridgeOn(t, "docker", b)
}

// processBridgeOn is processBridge for a grant whose backend reports name.
func processBridgeOn(t *testing.T, name string, b target.Backend) (*Manager, *target.Borrowed, pb.ProcessClient, core.ToolEndpoint) {
	t.Helper()
	g, err := target.New(t.Context(), core.BridgeTarget{RunID: "run", TaskID: "task", SandboxID: "one", RuntimeID: "one", Backend: name, Workdir: "/work", ExecUser: "33:33"}, b)
	if err != nil {
		t.Fatal(err)
	}
	m := newTestManager(t, Options{})
	ep, err := m.StartTarget(t.Context(), g)
	if err != nil {
		t.Fatal(err)
	}
	return m, g, pb.NewProcessClient(dialConnection(t, ep)), ep
}

// The helper opens the terminal inside the sandbox. The transport needs none,
// so a terminal request on a guest backend is not refused in mode pty.
func TestProcessTerminalOnAGuestBackend(t *testing.T) {
	b := &processBackend{run: func(_ context.Context, launch guestprocess.Launch, _ io.Reader, out *json.Encoder) error {
		if launch.PTY == nil {
			return errors.New("the helper received no terminal request")
		}
		if err := out.Encode(guestprocess.Event{PID: fixturePID}); err != nil {
			return err
		}
		if err := out.Encode(guestprocess.Event{PTY: []byte("ready")}); err != nil {
			return err
		}
		return out.Encode(guestprocess.Event{End: &guestprocess.Exit{Exited: true}})
	}}
	m, _, client, _ := processBridgeOn(t, "kubernetes", b)
	defer stop(t, m)
	stream, err := client.Start(t.Context(), &pb.StartRequest{Pty: &pb.PTY{}, Process: &pb.ProcessConfig{Cmd: "task"}})
	if err != nil {
		t.Fatal(err)
	}
	want := []*pb.ProcessEvent{
		{Event: &pb.ProcessEvent_Start{Start: &pb.ProcessEvent_StartEvent{Pid: fixturePID}}},
		{Event: &pb.ProcessEvent_Data{Data: &pb.ProcessEvent_DataEvent{Output: &pb.ProcessEvent_DataEvent_Pty{Pty: []byte("ready")}}}},
		{Event: &pb.ProcessEvent_End{End: &pb.ProcessEvent_EndEvent{Exited: true}}},
	}
	for i := range want {
		event, err := stream.Recv()
		if status.Code(err) == codes.Unimplemented {
			t.Fatalf("terminal request refused: %v", err)
		}
		if err != nil || !proto.Equal(event.GetEvent(), want[i]) {
			t.Fatalf("event %d = %v, %v; want %v", i, event.GetEvent(), err, want[i])
		}
	}
	if _, err := stream.Recv(); err != io.EOF {
		t.Fatal(err)
	}
}

// The drop of a line that is not a record ends at the first record. A bad
// line after the first record is a lost attachment, as before.
func TestProcessBadRecordAfterStart(t *testing.T) {
	b := &guestRoutes{start: func(_ core.Command, stdout io.Writer) (core.CommandResult, error) {
		first, _ := json.Marshal(guestprocess.Event{PID: fixturePID})
		last, _ := json.Marshal(guestprocess.Event{End: &guestprocess.Exit{Exited: true}})
		_, err := io.WriteString(stdout, string(first)+"\nnot a record\n"+string(last)+"\n")
		return core.CommandResult{}, err
	}}
	m, _, client, _ := processBridgeOn(t, "docker", b)
	ctx, cancel := context.WithTimeout(t.Context(), defaultBridgeCleanup)
	defer cancel()
	stream, err := client.Start(ctx, &pb.StartRequest{Process: &pb.ProcessConfig{Cmd: "task"}})
	if err != nil {
		t.Fatal(err)
	}
	if e, err := stream.Recv(); err != nil || e.GetEvent().GetStart() == nil {
		t.Fatalf("start event = %v, %v", e, err)
	}
	if _, err := stream.Recv(); status.Code(err) != codes.Unavailable {
		t.Fatalf("bad record = %v, want a lost attachment", err)
	}
	if err := m.Stop(ctx); err == nil || !strings.Contains(err.Error(), "guest release not confirmed") {
		t.Fatalf("Stop() = %v, want an unconfirmed release", err)
	}
}

func TestProcessObservers(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), defaultBridgeCleanup)
	defer cancel()
	release := make(chan struct{})
	b := &processBackend{run: func(ctx context.Context, launch guestprocess.Launch, _ io.Reader, out *json.Encoder) error {
		if launch.Cmd != "/bin/tool" || launch.Dir != "/work" || !launch.Stdin {
			return errors.New("wrong launch")
		}
		if err := out.Encode(guestprocess.Event{PID: fixturePID}); err != nil {
			return err
		}
		if err := out.Encode(guestprocess.Event{Stdout: []byte("ready")}); err != nil {
			return err
		}
		select {
		case <-release:
		case <-ctx.Done():
			return ctx.Err()
		}
		return out.Encode(guestprocess.Event{End: &guestprocess.Exit{Exited: true, Status: "exit status 0"}})
	}}
	m, _, client, ep := processBridge(t, b)
	defer stop(t, m)
	tag := "job"
	req := &pb.StartRequest{Process: &pb.ProcessConfig{Cmd: "/bin/tool"}, Tag: &tag}
	first, detach := context.WithCancel(ctx)
	defer detach()
	stream, err := client.Start(first, req)
	if err != nil {
		t.Fatal(err)
	}
	if e, err := stream.Recv(); err != nil || e.GetEvent().GetStart().GetPid() != fixturePID {
		t.Fatal(e, err)
	}
	if e, err := stream.Recv(); err != nil || string(e.GetEvent().GetData().GetStdout()) != "ready" {
		t.Fatal(e, err)
	}
	detach()
	if _, err := stream.Recv(); status.Code(err) != codes.Canceled {
		t.Fatal(err)
	}
	list, err := client.List(ctx, &pb.ListRequest{})
	want := &pb.ProcessInfo{Config: req.Process, Pid: fixturePID, Tag: req.Tag}
	if err != nil || len(list.Processes) != 1 || !proto.Equal(want, list.Processes[0]) {
		t.Fatal(list, err)
	}
	other, _, peer, _ := processBridge(t, b)
	defer stop(t, other)
	byTag := &pb.ProcessSelector{Selector: &pb.ProcessSelector_Tag{Tag: tag}}
	byPID := &pb.ProcessSelector{Selector: &pb.ProcessSelector_Pid{Pid: fixturePID}}
	for _, selector := range []*pb.ProcessSelector{byPID, byTag, nil} {
		stream, err := peer.Connect(ctx, &pb.ConnectRequest{Process: selector})
		if err == nil {
			_, err = stream.Recv()
		}
		want := codes.NotFound
		if selector == nil {
			want = codes.Unimplemented
		}
		if status.Code(err) != want {
			t.Fatal(selector, err)
		}
	}
	for i, selector := range []*pb.ProcessSelector{byTag, byPID, byTag} {
		a, err := client.Connect(ctx, &pb.ConnectRequest{Process: selector})
		if err != nil {
			t.Fatal(err)
		}
		if e, err := a.Recv(); err != nil || e.GetEvent().GetStart().GetPid() != fixturePID {
			t.Fatal(e, err)
		}
		if i == 0 {
			close(release)
		}
		if e, err := a.Recv(); err != nil || !e.GetEvent().GetEnd().GetExited() {
			t.Fatal(e, err)
		}
		if _, err := a.Recv(); err != io.EOF {
			t.Fatal(err)
		}
	}
	if list, err := client.List(ctx, &pb.ListRequest{}); err != nil || len(list.Processes) != 0 {
		t.Fatal(list, err)
	}
	stop(t, m)
	counts := map[string]int{}
	for _, r := range readToolCalls(t, ep.LogPaths[0]) {
		counts[r["operation_class"].(string)]++
		if r["operation_class"] == "ProcessExit" && (r["stdout_bytes"] != float64(len("ready")) || r["pid"] != float64(fixturePID)) {
			t.Fatal("incomplete command evidence", r)
		}
	}
	const observers = 3
	if counts["Connect"] != observers || counts["Start"] != 1 || counts["ProcessExit"] != 1 {
		t.Fatal(counts)
	}
}

func TestProcessReusedSelectors(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), defaultBridgeCleanup)
	defer cancel()
	const oldCode, nextCode = 21, 22
	b := &processBackend{run: func(ctx context.Context, launch guestprocess.Launch, in io.Reader, out *json.Encoder) error {
		code, pid := oldCode, fixturePID
		if launch.Cmd == "second" {
			code = nextCode
			pid++
		}
		if launch.Cmd == "third" {
			code = nextCode
		}
		if err := out.Encode(guestprocess.Event{PID: pid}); err != nil {
			return err
		}
		return out.Encode(guestprocess.Event{End: &guestprocess.Exit{Code: code, Exited: true}})
	}}
	m, _, client, _ := processBridge(t, b)
	defer stop(t, m)
	run := func(cmd, tag string) {
		t.Helper()
		stream, err := client.Start(ctx, &pb.StartRequest{Process: &pb.ProcessConfig{Cmd: cmd}, Tag: &tag})
		if err != nil {
			t.Fatal(err)
		}
		for {
			e, err := stream.Recv()
			if err != nil {
				t.Fatal(err)
			}
			if e.GetEvent().GetEnd() != nil {
				return
			}
		}
	}
	run("first", "reused")
	run("second", "reused")
	byPID := &pb.ProcessSelector{Selector: &pb.ProcessSelector_Pid{Pid: fixturePID}}
	byTag := &pb.ProcessSelector{Selector: &pb.ProcessSelector_Tag{Tag: "reused"}}
	check := func(selector *pb.ProcessSelector, code int32) {
		t.Helper()
		stream, err := client.Connect(ctx, &pb.ConnectRequest{Process: selector})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := stream.Recv(); err != nil {
			t.Fatal(err)
		}
		if e, err := stream.Recv(); err != nil || e.GetEvent().GetEnd().GetExitCode() != code {
			t.Fatal(selector, e, err)
		}
	}
	check(byPID, oldCode)
	check(byTag, nextCode)
	run("third", "new")
	check(byPID, nextCode)
	check(byTag, nextCode)
}

func TestProcessLostAttachment(t *testing.T) {
	for _, phase := range []string{"dispatch", "running", "signal"} {
		t.Run(phase, func(t *testing.T) {
			var attempts atomic.Int32
			var signal atomic.Int32
			b := &processBackend{run: func(ctx context.Context, launch guestprocess.Launch, in io.Reader, out *json.Encoder) error {
				attempts.Add(1)
				if phase != "dispatch" {
					if err := out.Encode(guestprocess.Event{PID: fixturePID}); err != nil {
						return err
					}
				}
				if phase == "signal" {
					var c guestprocess.Control
					if err := json.NewDecoder(in).Decode(&c); err != nil {
						return err
					}
					signal.Store(int32(c.Signal))
				}
				return io.ErrUnexpectedEOF
			}}
			m, _, client, ep := processBridge(t, b)
			ctx, cancel := context.WithTimeout(t.Context(), defaultBridgeCleanup)
			defer cancel()
			a, err := client.Start(ctx, &pb.StartRequest{Process: &pb.ProcessConfig{Cmd: "task"}})
			if err != nil {
				t.Fatal(err)
			}
			if phase != "dispatch" {
				if e, err := a.Recv(); err != nil || e.GetEvent().GetStart() == nil {
					t.Fatal(e, err)
				}
			}
			if phase == "signal" {
				const sig = pb.Signal_SIGNAL_SIGTERM
				sel := &pb.ProcessSelector{Selector: &pb.ProcessSelector_Pid{Pid: fixturePID}}
				if _, err := client.SendSignal(ctx, &pb.SendSignalRequest{Process: sel, Signal: sig}); status.Code(err) != codes.Unavailable || signal.Load() != int32(sig) {
					t.Fatal(signal.Load(), err)
				}
			}
			if _, err := a.Recv(); status.Code(err) != codes.Unavailable {
				t.Fatal(err)
			}
			for range 2 {
				if err := m.Stop(ctx); err == nil || attempts.Load() != 1 {
					t.Fatal(err, attempts.Load())
				}
			}
			for _, r := range readToolCalls(t, ep.LogPaths[0]) {
				if r["operation_class"] == "ProcessExit" {
					t.Fatal("unobserved exit", r)
				}
			}
		})
	}
}

func TestProcessCanceledInput(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), defaultBridgeCleanup)
	defer cancel()
	writing, interrupt := context.WithCancel(ctx)
	defer interrupt()
	const first, second = "private first", "private second"
	canceled := make(chan struct{})
	b := &processBackend{run: func(ctx context.Context, _ guestprocess.Launch, in io.Reader, out *json.Encoder) error {
		if err := out.Encode(guestprocess.Event{PID: fixturePID}); err != nil {
			return err
		}
		decoder := json.NewDecoder(in)
		for _, text := range []string{first, second} {
			var c guestprocess.Control
			if err := decoder.Decode(&c); err != nil {
				return err
			}
			if string(c.Data) != text {
				return errors.New("unexpected control")
			}
			if text == first {
				interrupt()
				select {
				case <-canceled:
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			if err := out.Encode(guestprocess.Event{Ack: &guestprocess.Ack{Input: true, Failed: text == first}}); err != nil {
				return err
			}
		}
		return out.Encode(guestprocess.Event{End: &guestprocess.Exit{Exited: true}})
	}}
	m, _, client, ep := processBridge(t, b)
	defer stop(t, m)
	stream, err := client.Start(ctx, &pb.StartRequest{Process: &pb.ProcessConfig{Cmd: "task"}})
	if err != nil {
		t.Fatal(err)
	}
	if e, err := stream.Recv(); err != nil || e.GetEvent().GetStart().GetPid() != fixturePID {
		t.Fatal(e, err)
	}
	send := func(ctx context.Context, text string) error {
		sel := &pb.ProcessSelector{Selector: &pb.ProcessSelector_Pid{Pid: fixturePID}}
		_, err := client.SendInput(ctx, &pb.SendInputRequest{Process: sel, Input: &pb.ProcessInput{Input: &pb.ProcessInput_Stdin{Stdin: []byte(text)}}})
		return err
	}
	err = send(writing, first)
	close(canceled)
	if status.Code(err) != codes.Canceled {
		t.Fatal(err)
	}
	if err := send(ctx, second); err != nil {
		t.Fatal(err)
	}
	if e, err := stream.Recv(); err != nil || !e.GetEvent().GetEnd().GetExited() {
		t.Fatal(e, err)
	}
	stop(t, m)
	var count int
	for _, r := range readToolCalls(t, ep.LogPaths[0]) {
		if r["operation_class"] == "SendInput" {
			count += int(r["stdin_bytes"].(float64))
			if r["stdin"] != "" || r["stdin_encoding"] != "omitted" {
				t.Fatal(r)
			}
		}
	}
	if count != len(first)+len(second) {
		t.Fatal(count)
	}
}

func TestProcessSlowObserver(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), defaultBridgeCleanup)
	defer cancel()
	drained := make(chan struct{})
	attached := make(chan struct{})
	b := &processBackend{run: func(ctx context.Context, launch guestprocess.Launch, in io.Reader, out *json.Encoder) error {
		if err := out.Encode(guestprocess.Event{PID: fixturePID}); err != nil {
			return err
		}
		const chunk = 32 << 10
		event := guestprocess.Event{Stdout: make([]byte, chunk)}
		for range defaultOutputLimit / chunk {
			if err := out.Encode(event); err != nil {
				return err
			}
		}
		// Reading this separate record proves the bridge processed the last
		// stdout chunk. The record itself can still be in flight on attach.
		if err := out.Encode(guestprocess.Event{Stderr: []byte("barrier")}); err != nil {
			return err
		}
		close(drained)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-attached:
		}
		if err := out.Encode(guestprocess.Event{Stdout: []byte("fresh")}); err != nil {
			return err
		}
		return out.Encode(guestprocess.Event{End: &guestprocess.Exit{Exited: true}})
	}}
	m, _, client, _ := processBridge(t, b)
	defer stop(t, m)
	resume := sync.OnceFunc(func() { close(attached) })
	defer resume()
	first, detach := context.WithCancel(ctx)
	defer detach()
	stream, err := client.Start(first, &pb.StartRequest{Process: &pb.ProcessConfig{Cmd: "burst"}})
	if err != nil {
		t.Fatal(err)
	}
	if e, err := stream.Recv(); err != nil || e.GetEvent().GetStart() == nil {
		t.Fatal(e, err)
	}
	const stall = time.Second
	select {
	case <-drained:
		t.Fatal("slow subscriber lost backpressure")
	case <-time.After(stall):
	}
	detach()
	select {
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	case <-drained:
	}
	a, err := client.Connect(ctx, &pb.ConnectRequest{Process: &pb.ProcessSelector{Selector: &pb.ProcessSelector_Pid{Pid: fixturePID}}})
	if err != nil {
		t.Fatal(err)
	}
	if e, err := a.Recv(); err != nil || e.GetEvent().GetStart() == nil {
		t.Fatal(e, err)
	}
	resume()
	e, err := a.Recv()
	if err == nil && string(e.GetEvent().GetData().GetStderr()) == "barrier" {
		e, err = a.Recv()
	}
	if err != nil || string(e.GetEvent().GetData().GetStdout()) != "fresh" {
		t.Fatalf("expected fresh output, got %d bytes: %v", len(e.GetEvent().GetData().GetStdout()), err)
	}
	if e, err := a.Recv(); err != nil || e.GetEvent().GetEnd() == nil {
		t.Fatal(e, err)
	}
}
