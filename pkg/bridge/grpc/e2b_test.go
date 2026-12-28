package grpc

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hyscale-lab/aries/internal/guestprocess"
	"github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/filesystem"
	"github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/process"
	"github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/transfer"
	"github.com/hyscale-lab/aries/pkg/bridge/target"
	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/deployment"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func TestE2BReleaseJoinsActiveCall(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), defaultBridgeCleanup)
	defer cancel()
	release := make(chan struct{})
	// The helper of the active Start stays attached until the test lets it
	// read the end of its input, as a child that waits for input does.
	b := &processBackend{run: func(ctx context.Context, _ guestprocess.Launch, _ io.Reader, out *json.Encoder) error {
		if err := out.Encode(guestprocess.Event{PID: fixturePID}); err != nil {
			return err
		}
		select {
		case <-release:
		case <-ctx.Done():
			return ctx.Err()
		}
		return out.Encode(guestprocess.Event{Released: true})
	}}
	m, grant, _, ep := processBridge(t, b)
	client := process.NewProcessClient(dialConnection(t, ep))
	started, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		stream, err := client.Start(ctx, &process.StartRequest{Process: &process.ProcessConfig{Cmd: "/bin/true"}})
		if err != nil {
			return
		}
		if e, err := stream.Recv(); err != nil || e.GetEvent().GetStart() == nil {
			return
		}
		close(started)
		for {
			if _, err := stream.Recv(); err != nil {
				return
			}
		}
	}()
	// The start event comes after the bridge registered the process.
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	// The grant is live: the list holds the process of the active Start.
	if list, err := client.List(ctx, &process.ListRequest{}); err != nil || len(list.Processes) != 1 {
		t.Fatal(list, err)
	}
	// Revocation ends the call of the client. The helper of the child stays
	// attached, so Stop cannot confirm the release until the helper ends.
	grant.Revoke()
	<-done
	_, err := client.List(ctx, &process.ListRequest{})
	if status.Code(err) != codes.Unavailable {
		t.Fatal(err)
	}
	expired, stopWait := context.WithDeadline(ctx, time.Now())
	defer stopWait()
	if err := m.Stop(expired); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("unconfirmed stop: %v", err)
	}
	close(release)
	if err := m.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if err := m.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	var statuses []string
	for _, record := range readToolCalls(t, ep.LogPaths[0]) {
		statuses = append(statuses, record["status"].(string))
		if record["exit_code"] != float64(refusedExitCode) {
			t.Fatal(record)
		}
	}
	if !slices.Equal(statuses, []string{"completed", "canceled", "rejected"}) {
		t.Fatal(statuses)
	}
}

func TestE2BPartialRegistration(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	b := &admissionBackend{dispatch: func(context.Context, io.Reader) (core.CommandResult, error) {
		cancel()
		return core.CommandResult{}, context.Canceled
	}}
	d := core.BridgeTarget{RunID: "run", TaskID: "task", SandboxID: "sandbox", Backend: "test", RuntimeID: "id", Workdir: "/work", ExecUser: "26001:26001"}
	grant, err := target.New(ctx, d, b)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	m := newTestManager(t, Options{OutputDir: root})
	if ep, err := m.StartTarget(ctx, grant); !errors.Is(err, context.Canceled) || ep.Address != "" {
		t.Fatal(ep, err)
	}
	stop(t, m)
	stop(t, m)
	if _, err := os.Stat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("partial evidence remains: %v", err)
	}
}

func TestE2BAdmissionFailures(t *testing.T) {
	m, _, ep := admissionBridge(t, &admissionBackend{})
	client := process.NewProcessClient(dialConnection(t, ep))
	ctx := t.Context()
	for _, user := range []string{"root", "0"} {
		if _, err := client.List(selectUser(ctx, user), &process.ListRequest{}); status.Code(err) != codes.PermissionDenied {
			t.Fatal(err)
		}
	}
	malformed := metadata.AppendToOutgoingContext(ctx, toolCallIDKey, strings.Repeat("x", maxToolCallIDBytes+1))
	if _, err := client.List(malformed, &process.ListRequest{}); status.Code(err) != codes.InvalidArgument {
		t.Fatal(err)
	}
	failure := errors.New("audit unavailable")
	m.active.audit.Latch(failure)
	if _, err := client.List(ctx, &process.ListRequest{}); status.Code(err) != codes.Unavailable {
		t.Fatal(err)
	}
	if err := m.Stop(ctx); !errors.Is(err, failure) {
		t.Fatal(err)
	}
}

type guestBackend struct {
	admissionBackend
	uid, entry string
	calls      atomic.Int32
}

func (b *guestBackend) ExecStream(_ context.Context, runtime string, cmd core.Command, _ io.Reader, stdout, _ io.Writer) (core.CommandResult, error) {
	b.calls.Add(1)
	if runtime != b.uid || cmd.Dir != "/work" || (cmd.User != "" && cmd.User != b.uid+":"+b.uid) {
		return core.CommandResult{}, errors.New("wrong execution settings")
	}
	switch {
	case cmd.Path == "/usr/bin/id" && slices.Equal(cmd.Args, []string{"-u"}) && cmd.User == "":
		_, _ = io.WriteString(stdout, b.uid+"\n")
	case cmd.Path == "/usr/bin/getent" && slices.Equal(cmd.Args, []string{"passwd", b.uid}) && b.entry != "":
		_, _ = io.WriteString(stdout, b.entry+"\n")
	default:
		return core.CommandResult{}, errors.New("guest lookup unavailable")
	}
	return core.CommandResult{}, nil
}

func guestBridge(t *testing.T, b *guestBackend, user string) (*Manager, *target.Borrowed, core.ToolEndpoint) {
	t.Helper()
	d := core.BridgeTarget{RunID: "run", TaskID: "task", SandboxID: b.uid, Backend: "docker", RuntimeID: b.uid, Workdir: "/work", ExecUser: user}
	grant, err := target.New(t.Context(), d, b)
	if err != nil {
		t.Fatal(err)
	}
	m := newTestManager(t, Options{SandboxID: d.SandboxID})
	ep, err := m.StartTarget(t.Context(), grant)
	if err != nil {
		t.Fatal(err)
	}
	return m, grant, ep
}

func selectUser(ctx context.Context, user string) context.Context {
	return metadata.AppendToOutgoingContext(ctx, "authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(user+":unused")))
}

func TestE2BGuestIdentity(t *testing.T) {
	t.Setenv("HOME", "/host")
	a := &guestBackend{uid: "26001", entry: "alice:x:26001:26001::/guest/a:/bin/sh"}
	b := &guestBackend{uid: "26002", entry: "bob:x:26002:26002::/guest/b:/bin/sh"}
	ma, ga, ea := guestBridge(t, a, "26001:26001")
	mb, _, eb := guestBridge(t, b, "")
	ca, cb := dialConnection(t, ea), dialConnection(t, eb)
	fa, fb := filesystem.NewFilesystemClient(ca), filesystem.NewFilesystemClient(cb)
	beforeA, beforeB := a.calls.Load(), b.calls.Load()
	stat := func(client filesystem.FilesystemClient, ctx context.Context, want codes.Code) {
		t.Helper()
		_, err := client.Stat(ctx, &filesystem.StatRequest{Path: "identity-marker"})
		if status.Code(err) != want {
			t.Errorf("Stat: %v, want %s", err, want)
		}
	}
	ctx := t.Context()
	stat(fa, ctx, codes.Unimplemented)
	stat(fa, selectUser(ctx, "alice"), codes.Unimplemented)
	stat(fa, selectUser(ctx, a.uid), codes.Unimplemented)
	stat(fa, selectUser(ctx, "bob"), codes.PermissionDenied)
	stat(fb, selectUser(ctx, "alice"), codes.PermissionDenied)
	stat(fb, selectUser(ctx, b.uid), codes.Unimplemented)
	stat(fb, selectUser(ctx, "root"), codes.PermissionDenied)
	stat(fb, selectUser(selectUser(ctx, "bob"), "alice"), codes.PermissionDenied)
	start, err := process.NewProcessClient(ca).Start(selectUser(ctx, "bob"), &process.StartRequest{Process: &process.ProcessConfig{Cmd: "touch", Args: []string{"marker"}}})
	if err == nil {
		_, err = start.Recv()
	}
	if status.Code(err) != codes.PermissionDenied {
		t.Errorf("Start: %v", err)
	}
	ga.Revoke()
	stat(fa, ctx, codes.Unavailable)
	stop(t, ma)
	stop(t, ma)
	stat(fb, selectUser(ctx, "bob"), codes.Unimplemented)
	stop(t, mb)
	if a.calls.Load() != beforeA || b.calls.Load() != beforeB {
		t.Fatal("tool request dispatched after registration")
	}
	for _, ep := range []core.ToolEndpoint{ea, eb} {
		for _, record := range readToolCalls(t, ep.LogPaths[0]) {
			if record["sandbox_id"] != record["container_id"] {
				t.Fatal(record)
			}
		}
	}
}

func TestE2BMissingHome(t *testing.T) {
	b := &guestBackend{uid: "26001", entry: "other:x:26002:26002::/guest/b:/bin/sh"}
	_, _, ep := guestBridge(t, b, "26001:26001")
	client := filesystem.NewFilesystemClient(dialConnection(t, ep))
	for _, ctx := range []context.Context{t.Context(), selectUser(t.Context(), b.uid)} {
		_, err := client.Stat(ctx, &filesystem.StatRequest{Path: "marker"})
		if status.Code(err) != codes.Unimplemented || !strings.Contains(status.Convert(err).Message(), "relative-home") {
			t.Error(err)
		}
	}
	_, err := client.Stat(selectUser(t.Context(), "other"), &filesystem.StatRequest{Path: "marker"})
	if status.Code(err) != codes.PermissionDenied {
		t.Error(err)
	}
}

type rootBackend struct {
	admissionBackend
	effectiveUID string
	calls        atomic.Int32
}

func (b *rootBackend) ExecStream(_ context.Context, _ string, cmd core.Command, _ io.Reader, stdout, _ io.Writer) (core.CommandResult, error) {
	b.calls.Add(1)
	if cmd.User != "0:0" || cmd.Dir != "/work" {
		return core.CommandResult{}, errors.New("wrong execution settings")
	}
	switch {
	case cmd.Path == "/usr/bin/id" && slices.Equal(cmd.Args, []string{"-u"}) && b.effectiveUID != "":
		_, _ = io.WriteString(stdout, b.effectiveUID+"\n")
	case cmd.Path == "/usr/bin/getent" && slices.Equal(cmd.Args, []string{"passwd", "0"}):
		_, _ = io.WriteString(stdout, "root:x:0:0::/root:/bin/sh\n")
	default:
		return core.CommandResult{}, errors.ErrUnsupported
	}
	return core.CommandResult{}, nil
}

func TestE2BRootIdentity(t *testing.T) {
	for name, uid := range map[string]string{"mismatch": "26001", "unavailable": "", "verified": "0"} {
		t.Run(name, func(t *testing.T) {
			b := &rootBackend{effectiveUID: uid}
			d := core.BridgeTarget{RunID: "run", TaskID: "task", SandboxID: "pod", RuntimeID: "pod", Backend: "kubernetes", Workdir: "/work", ExecUser: "0:0"}
			grant, err := target.New(t.Context(), d, b)
			if err != nil {
				t.Fatal(err)
			}
			m := newTestManager(t, Options{SandboxID: d.SandboxID})
			ep, err := m.StartTarget(t.Context(), grant)
			if err != nil {
				t.Fatal(err)
			}
			before := b.calls.Load()
			client := filesystem.NewFilesystemClient(dialConnection(t, ep))
			req := &filesystem.StatRequest{Path: "marker"}
			_, err = client.Stat(t.Context(), req)
			if status.Code(err) != codes.Unimplemented || strings.Contains(status.Convert(err).Message(), "relative-home") != (uid != "0") {
				t.Errorf("omitted selection: %v", err)
			}
			for _, user := range []string{"0", "root", "26001"} {
				want := codes.PermissionDenied
				if uid == "0" && user != "26001" {
					want = codes.Unimplemented
				}
				if _, err := client.Stat(selectUser(t.Context(), user), req); status.Code(err) != want {
					t.Errorf("selected %s: %v, want %s", user, err, want)
				}
			}
			if b.calls.Load() != before {
				t.Fatal("request dispatched a tool")
			}
		})
	}
}

// guestPrepares lists the procedures that start the guest helper. The other
// procedures select or poll a process or watcher that the grant holds.
var guestPrepares = map[string]bool{
	"Start": true, "Stat": true, "MakeDir": true, "Move": true, "ListDir": true, "Remove": true,
	"WatchDir": true, "CreateWatcher": true, "ReadFile": true, "WriteFiles": true, "Compose": true,
}

// guestRoutes implements the guest seam and refuses on demand. placement is
// the error of the placement; nil places the helper at /guest. start answers
// the run of the helper; nil lets it fail. streams counts each command that
// the grant ran, staged each placement.
type guestRoutes struct {
	admissionBackend
	placement error
	start     func(core.Command, io.Writer) (core.CommandResult, error)
	streams   atomic.Int32
	staged    atomic.Int32
}

func (b *guestRoutes) PrepareGuest(context.Context, string) (string, error) {
	b.staged.Add(1)
	return "/guest", b.placement
}
func (*guestRoutes) RemoveGuest(context.Context, string, string) error { return nil }
func (b *guestRoutes) ExecStream(_ context.Context, _ string, c core.Command, stdin io.Reader, stdout, _ io.Writer) (core.CommandResult, error) {
	b.streams.Add(1)
	if c.Path == "/guest" && b.start != nil {
		// A backend copies stdin while its command runs, also when it did not start.
		go func() { _, _ = io.Copy(io.Discard, stdin) }()
		return b.start(c, stdout)
	}
	return core.CommandResult{}, errors.ErrUnsupported
}

// unsupportedDetail returns the UNSUPPORTED detail of err, or nil when err is
// not that refusal.
func unsupportedDetail(err error) *errdetails.ErrorInfo {
	st := status.Convert(err)
	if st.Code() != codes.Unimplemented || len(st.Details()) != 1 {
		return nil
	}
	d, _ := st.Details()[0].(*errdetails.ErrorInfo)
	if d == nil || d.Reason != "UNSUPPORTED" {
		return nil
	}
	return d
}

// Each backend refuses the procedures that it cannot serve, with the backend,
// the operation and the mode in one detail. A refusal starts no helper and
// runs no command.
// refusalMode puts the refusal mode after the mode of the operation.
func refusalMode(mode, refusal string) string {
	if mode != "" {
		return mode + "," + refusal
	}
	return refusal
}

func TestE2BGrantRoutes(t *testing.T) {
	refusal := fmt.Errorf("place guest executable: %w", deployment.ErrGuestPlacement)
	for name, test := range map[string]struct {
		// reported is the backend name of the grant.
		reported string
		backend  target.Backend
		// want gives the mode of the refusal of one operation, and whether
		// the backend refuses that operation.
		want func(operation, mode string) (string, bool)
		// placements is the number of placements that the grant attempts.
		placements int32
	}{
		"backend without the seam": {
			"test", &admissionBackend{},
			func(_, mode string) (string, bool) { return mode, true }, 0,
		},
		"guest placement refused": {
			"kubernetes", &guestRoutes{placement: refusal},
			func(operation, mode string) (string, bool) {
				return refusalMode(mode, "guest-placement"), guestPrepares[operation]
			}, 1,
		},
	} {
		t.Run(name, func(t *testing.T) {
			m, _, ep := namedBridge(t, test.reported, test.backend)
			guest, _ := test.backend.(*guestRoutes)
			// Registration already ran the identity lookup.
			streams := int32(0)
			if guest != nil {
				streams = guest.streams.Load()
			}
			conn := dialConnection(t, ep, withToolCallID(testToolCallID)...)
			p := process.NewProcessClient(conn)
			f := filesystem.NewFilesystemClient(conn)
			files := transfer.NewFileTransferClient(conn)
			ctx := t.Context()
			var calls []string
			check := func(operation, mode string, err error) {
				t.Helper()
				calls = append(calls, operation)
				wantMode, refused := test.want(operation, mode)
				// A relative path without a home is refused before the backend.
				if strings.Contains(mode, "relative-home") {
					wantMode, refused = mode, true
				}
				d := unsupportedDetail(err)
				if (d != nil) != refused {
					t.Errorf("%s: unsupported %v, want %v: %v", operation, d != nil, refused, err)
					return
				}
				if !refused {
					return
				}
				for key, want := range map[string]string{"backend": test.reported, "operation": operation, "mode": wantMode} {
					if d.Metadata[key] != want || !strings.Contains(status.Convert(err).Message(), want) {
						t.Errorf("%s: want %s=%q, got %v %v", operation, key, want, status.Convert(err).Message(), d)
					}
				}
			}
			_, err := p.List(ctx, &process.ListRequest{})
			check("List", "", err)
			connect, err := p.Connect(ctx, &process.ConnectRequest{})
			if err == nil {
				_, err = connect.Recv()
			}
			check("Connect", "", err)
			for mode, pty := range map[string]*process.PTY{"pipes": nil, "pty": {}} {
				start, err := p.Start(ctx, &process.StartRequest{Pty: pty, Process: &process.ProcessConfig{Cmd: "true"}})
				if err == nil {
					_, err = start.Recv()
				}
				check("Start", mode, err)
			}
			_, err = p.Update(ctx, &process.UpdateRequest{Pty: &process.PTY{}})
			check("Update", "pty", err)
			_, err = p.Update(ctx, &process.UpdateRequest{})
			check("Update", "noop", err)
			input, err := p.StreamInput(ctx)
			if err == nil {
				_, err = input.CloseAndRecv()
			}
			check("StreamInput", "", err)
			_, err = p.SendInput(ctx, &process.SendInputRequest{Input: &process.ProcessInput{Input: &process.ProcessInput_Pty{}}})
			check("SendInput", "pty", err)
			_, err = p.SendInput(ctx, &process.SendInputRequest{Input: &process.ProcessInput{Input: &process.ProcessInput_Stdin{}}})
			check("SendInput", "pipes", err)
			_, err = p.SendSignal(ctx, &process.SendSignalRequest{})
			check("SendSignal", "", err)
			_, err = p.CloseStdin(ctx, &process.CloseStdinRequest{})
			check("CloseStdin", "", err)
			_, err = f.Stat(ctx, &filesystem.StatRequest{Path: "/file"})
			check("Stat", "", err)
			_, err = f.MakeDir(ctx, &filesystem.MakeDirRequest{Path: "/dir"})
			check("MakeDir", "", err)
			_, err = f.Move(ctx, &filesystem.MoveRequest{Source: "/file", Destination: "/new"})
			check("Move", "", err)
			_, err = f.ListDir(ctx, &filesystem.ListDirRequest{Path: "/dir"})
			check("ListDir", "", err)
			_, err = f.Remove(ctx, &filesystem.RemoveRequest{Path: "/file"})
			check("Remove", "", err)
			watch, err := f.WatchDir(ctx, &filesystem.WatchDirRequest{Path: "/dir"})
			if err == nil {
				_, err = watch.Recv()
			}
			check("WatchDir", "", err)
			_, err = f.CreateWatcher(ctx, &filesystem.CreateWatcherRequest{Path: "/dir"})
			check("CreateWatcher", "", err)
			for dir, mode := range map[string]string{"/dir": "recursive", "dir": "recursive,relative-home"} {
				watch, err := f.WatchDir(ctx, &filesystem.WatchDirRequest{Path: dir, Recursive: true})
				if err == nil {
					_, err = watch.Recv()
				}
				check("WatchDir", mode, err)
				_, err = f.CreateWatcher(ctx, &filesystem.CreateWatcherRequest{Path: dir, Recursive: true})
				check("CreateWatcher", mode, err)
			}
			_, err = f.GetWatcherEvents(ctx, &filesystem.GetWatcherEventsRequest{})
			check("GetWatcherEvents", "", err)
			_, err = f.RemoveWatcher(ctx, &filesystem.RemoveWatcherRequest{})
			check("RemoveWatcher", "", err)
			var zero int64
			read, err := files.ReadFile(ctx, &transfer.RangeReadRequest{Path: "/file", Length: &zero})
			if err == nil {
				_, err = read.Recv()
			}
			check("ReadFile", "range", err)
			// A valid header brings the write past the validation of the handler.
			// The server refuses the write before it reads the stream. Its
			// refusal can reach the client before Send, which then returns
			// io.EOF. CloseAndRecv holds the status, as in sendBatch.
			write, err := files.WriteFiles(ctx)
			if err == nil {
				if err = write.Send(&transfer.WriteFilesRequest{Part: &transfer.WriteFilesRequest_Header{Header: &transfer.WriteFilesHeader{Path: "/file"}}}); err == io.EOF {
					err = nil
				}
			}
			if err == nil {
				_, err = write.CloseAndRecv()
			}
			check("WriteFiles", "", err)
			_, err = files.Compose(ctx, &transfer.ComposeRequest{SourcePaths: []string{"/file"}, Destination: "/new"})
			check("Compose", "", err)
			stop(t, m)
			records := readToolCalls(t, ep.LogPaths[0])
			if len(records) != len(calls) {
				t.Fatalf("got %d records for %d calls", len(records), len(calls))
			}
			for i, r := range records {
				if _, refused := test.want(r["operation_class"].(string), ""); !refused {
					continue
				}
				if r["operation_class"] != calls[i] || r["status"] != "rejected" || r["tool_call_id"] != testToolCallID || r["container_id"] != "one" {
					t.Errorf("call %s: %v", calls[i], r)
				}
			}
			if guest != nil {
				if guest.streams.Load() != streams {
					t.Error("a refusal ran a command")
				}
				if guest.staged.Load() != test.placements {
					t.Errorf("placements = %d, want %d", guest.staged.Load(), test.placements)
				}
			}
		})
	}
}

// callHelperStarters calls each procedure that starts the helper. It gives
// each result to check with the operation and the mode of the operation.
func callHelperStarters(ctx context.Context, p process.ProcessClient, f filesystem.FilesystemClient, files transfer.FileTransferClient, check func(operation, mode string, err error)) {
	for mode, pty := range map[string]*process.PTY{"pipes": nil, "pty": {}} {
		start, err := p.Start(ctx, &process.StartRequest{Pty: pty, Process: &process.ProcessConfig{Cmd: "true"}})
		if err == nil {
			// No start event comes before a refusal.
			_, err = start.Recv()
		}
		check("Start", mode, err)
	}
	_, err := f.Stat(ctx, &filesystem.StatRequest{Path: "/file"})
	check("Stat", "", err)
	for recursive, mode := range map[bool]string{false: "", true: "recursive"} {
		watch, err := f.WatchDir(ctx, &filesystem.WatchDirRequest{Path: "/dir", Recursive: recursive})
		if err == nil {
			_, err = watch.Recv()
		}
		check("WatchDir", mode, err)
	}
	_, err = f.CreateWatcher(ctx, &filesystem.CreateWatcherRequest{Path: "/dir"})
	check("CreateWatcher", "", err)
	read, err := files.ReadFile(ctx, &transfer.RangeReadRequest{Path: "/file"})
	if err == nil {
		_, err = read.Recv()
	}
	check("ReadFile", "", err)
	var zero int64
	read, err = files.ReadFile(ctx, &transfer.RangeReadRequest{Path: "/file", Length: &zero})
	if err == nil {
		_, err = read.Recv()
	}
	check("ReadFile", "range", err)
	write, err := files.WriteFiles(ctx)
	if err == nil {
		err = write.Send(&transfer.WriteFilesRequest{Part: &transfer.WriteFilesRequest_Header{Header: &transfer.WriteFilesHeader{Path: "/file"}}})
	}
	if err == nil {
		_, err = write.CloseAndRecv()
	}
	check("WriteFiles", "", err)
	_, err = files.Compose(ctx, &transfer.ComposeRequest{SourcePaths: []string{"/file"}, Destination: "/new"})
	check("Compose", "", err)
}

// A helper that did not start exits with 126 or 127 and gives no transport
// error. The helper itself exits with 0 or 1. Docker first writes the text of
// its runtime to stdout. kubectl writes to stderr, which the bridge discards.
// The bridge answers with mode guest-placement, records the call as rejected
// and confirms the release.
func TestE2BGuestDidNotStart(t *testing.T) {
	const (
		notExecutable = 126
		absent        = 127
		runtimeText   = "OCI runtime exec failed: exec failed: unable to start container process: exec: \"/guest\": permission denied\r\n"
	)
	for name, launch := range map[string]struct {
		reported string
		code     int
		text     string
	}{
		"docker, not executable":     {"docker", notExecutable, runtimeText},
		"docker, absent":             {"docker", absent, runtimeText},
		"kubernetes, not executable": {"kubernetes", notExecutable, ""},
		"kubernetes, absent":         {"kubernetes", absent, ""},
	} {
		t.Run(name, func(t *testing.T) {
			b := &guestRoutes{start: func(_ core.Command, stdout io.Writer) (core.CommandResult, error) {
				_, _ = io.WriteString(stdout, launch.text)
				return core.CommandResult{ExitCode: launch.code}, nil
			}}
			m, _, ep := namedBridge(t, launch.reported, b)
			conn := dialConnection(t, ep, withToolCallID(testToolCallID)...)
			p, f, files := process.NewProcessClient(conn), filesystem.NewFilesystemClient(conn), transfer.NewFileTransferClient(conn)
			ctx := t.Context()
			var calls []string
			check := func(operation, mode string, err error) {
				t.Helper()
				calls = append(calls, operation)
				d := unsupportedDetail(err)
				if d == nil {
					t.Errorf("%s: want a refusal, got %v", operation, err)
					return
				}
				for key, want := range map[string]string{"backend": launch.reported, "operation": operation, "mode": refusalMode(mode, "guest-placement")} {
					if d.Metadata[key] != want || !strings.Contains(status.Convert(err).Message(), want) {
						t.Errorf("%s: want %s=%q, got %v %v", operation, key, want, status.Convert(err).Message(), d)
					}
				}
			}
			callHelperStarters(ctx, p, f, files, check)
			// No attachment stayed open, so the release is confirmed.
			stop(t, m)
			records := readToolCalls(t, ep.LogPaths[0])
			if len(records) != len(calls) {
				t.Fatalf("got %d records for %d calls", len(records), len(calls))
			}
			for i, r := range records {
				if r["operation_class"] != calls[i] || r["status"] != "rejected" {
					t.Errorf("call %s: %v", calls[i], r)
				}
			}
		})
	}
}

// A launch that is not provably dead keeps its old result. Exit 1 with no
// transport error is how kubectl reports its own failure, and the helper gives
// it for a wrong argument count. Exit 127 with a transport error proves
// nothing. Each case leaves the release unconfirmed.
func TestE2BGuestLaunchLost(t *testing.T) {
	const (
		usageExit = 1
		absent    = 127
	)
	transport := errors.New("connection reset")
	for name, launch := range map[string]struct {
		result core.CommandResult
		err    error
	}{
		"exit 1, no error":          {core.CommandResult{ExitCode: usageExit}, nil},
		"exit 127, transport error": {core.CommandResult{ExitCode: absent}, transport},
	} {
		t.Run(name, func(t *testing.T) {
			b := &guestRoutes{start: func(core.Command, io.Writer) (core.CommandResult, error) {
				return launch.result, launch.err
			}}
			m, _, ep := namedBridge(t, "kubernetes", b)
			conn := dialConnection(t, ep, withToolCallID(testToolCallID)...)
			p, f, files := process.NewProcessClient(conn), filesystem.NewFilesystemClient(conn), transfer.NewFileTransferClient(conn)
			ctx := t.Context()
			var calls []string
			check := func(operation, mode string, err error) {
				t.Helper()
				calls = append(calls, operation)
				want := codes.Unavailable
				if operation == "Stat" {
					want = codes.Internal
				}
				if status.Code(err) != want || unsupportedDetail(err) != nil {
					t.Errorf("%s: got %v, want %s with no UNSUPPORTED detail", operation, err, want)
				}
			}
			callHelperStarters(ctx, p, f, files, check)
			if err := m.Stop(context.Background()); err == nil || !strings.Contains(err.Error(), "guest release not confirmed") {
				t.Errorf("Stop() = %v, want an unconfirmed release", err)
			}
			records := readToolCalls(t, ep.LogPaths[0])
			if len(records) != len(calls) {
				t.Fatalf("got %d records for %d calls", len(records), len(calls))
			}
			for i, r := range records {
				if r["operation_class"] != calls[i] || r["status"] != "failed" {
					t.Errorf("call %s: %v", calls[i], r)
				}
			}
		})
	}
}
