package grpc

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hyscale-lab/aries/internal/testutil/grpcexec"
	"github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/filesystem"
	"github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/process"
	"github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/transfer"
	pb "github.com/hyscale-lab/aries/pkg/bridge/grpc/v1"
	"github.com/hyscale-lab/aries/pkg/bridge/target"
	"github.com/hyscale-lab/aries/pkg/core"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func TestE2BReleaseJoinsActiveCall(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), defaultBridgeCleanup)
	defer cancel()
	entered, release := make(chan struct{}), make(chan struct{})
	m, grant, ep := admissionBridge(t, &admissionBackend{dispatch: func(call context.Context, _ io.Reader) (core.CommandResult, error) {
		close(entered)
		<-call.Done()
		select {
		case <-release:
		case <-ctx.Done():
		}
		return core.CommandResult{ExitCode: refusedExitCode}, call.Err()
	}})
	conn := dialConnection(t, ep)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = grpcexec.Run(ctx, pb.NewSandboxClient(conn), &pb.Start{Script: "true"})
	}()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	client := process.NewProcessClient(conn)
	_, err := client.List(ctx, &process.ListRequest{})
	if status.Code(err) != codes.Unimplemented {
		t.Fatal(err)
	}
	grant.Revoke()
	_, err = client.List(ctx, &process.ListRequest{})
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
	<-done
	var statuses []string
	for _, record := range readToolCalls(t, ep.LogPaths[0]) {
		statuses = append(statuses, record["status"].(string))
		if record["exit_code"] != float64(refusedExitCode) {
			t.Fatal(record)
		}
	}
	if !slices.Equal(statuses, []string{"rejected", "rejected", "canceled"}) {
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

func TestE2BGrantRoutes(t *testing.T) {
	m, _, ep := admissionBridge(t, &admissionBackend{})
	conn := dialConnection(t, ep, withToolCallID(testToolCallID)...)
	p := process.NewProcessClient(conn)
	f := filesystem.NewFilesystemClient(conn)
	files := transfer.NewFileTransferClient(conn)
	ctx := t.Context()
	var calls []string
	check := func(operation, mode string, err error) {
		t.Helper()
		calls = append(calls, operation)
		st := status.Convert(err)
		if st == nil || st.Code() != codes.Unimplemented || len(st.Details()) != 1 {
			t.Errorf("%s: missing unsupported detail: %v", operation, err)
			return
		}
		d, ok := st.Details()[0].(*errdetails.ErrorInfo)
		if !ok || d.Reason != "UNSUPPORTED" {
			t.Errorf("%s: %v", operation, st.Details())
			return
		}
		for key, want := range map[string]string{"backend": "test", "operation": operation, "mode": mode} {
			if d.Metadata[key] != want || !strings.Contains(st.Message(), want) {
				t.Errorf("%s: want %s=%q, got %v %v", operation, key, want, st.Message(), d)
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
		start, err := p.Start(ctx, &process.StartRequest{Pty: pty})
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
	write, err := files.WriteFiles(ctx)
	if err == nil {
		_, err = write.CloseAndRecv()
	}
	check("WriteFiles", "", err)
	_, err = files.Compose(ctx, &transfer.ComposeRequest{Destination: "/file"})
	check("Compose", "", err)
	stop(t, m)
	records := readToolCalls(t, ep.LogPaths[0])
	if len(records) != len(calls) {
		t.Fatalf("got %d records for %d calls", len(records), len(calls))
	}
	for i, r := range records {
		if r["operation_class"] != calls[i] || r["status"] != "rejected" || r["tool_call_id"] != testToolCallID || r["container_id"] != "one" {
			t.Errorf("call %s: %v", calls[i], r)
		}
	}
}
