//go:build integration

package grpc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"

	fs "github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/filesystem"
	pb "github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/process"
	tr "github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/transfer"
	"github.com/hyscale-lab/aries/pkg/bridge/target"
	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/deployment"
	"github.com/hyscale-lab/aries/pkg/deployment/docker"
	"github.com/moby/moby/client"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

type guestDocker struct{ *docker.Manager }

func (d guestDocker) PrepareGuest(ctx context.Context, id string) (string, error) {
	binary, err := os.ReadFile("../../../bin/aries-guest")
	if err != nil {
		return "", err
	}
	return d.StageGuest(ctx, id, binary)
}

func dockerProcessClient(t *testing.T, ctx context.Context) (*docker.Manager, core.BridgeTarget, *target.Borrowed, *Manager, pb.ProcessClient) {
	t.Helper()
	backend, d := processSandbox(t)
	g, err := target.New(ctx, d, guestDocker{backend})
	if err != nil {
		t.Fatal(err)
	}
	m := newTestManager(t, Options{})
	ep, err := m.StartTarget(ctx, g)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stop(t, m) })
	return backend, d, g, m, pb.NewProcessClient(dialConnection(t, ep))
}

// A helper that cannot start gives the exit of the runtime, 126 or 127, and
// the text of the runtime on stdout. The bridge refuses with mode
// guest-placement before any event, records each call as rejected and
// confirms the release.
func TestDockerHelperThatDoesNotStart(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), defaultBridgeCleanup)
	defer cancel()
	backend, d := processSandbox(t)
	g, err := target.New(ctx, d, guestDocker{backend})
	if err != nil {
		t.Fatal(err)
	}
	m := newTestManager(t, Options{})
	ep, err := m.StartTarget(ctx, g)
	if err != nil {
		t.Fatal(err)
	}
	conn := dialConnection(t, ep, withToolCallID(testToolCallID)...)
	p, f, files := pb.NewProcessClient(conn), fs.NewFilesystemClient(conn), tr.NewFileTransferClient(conn)
	path, err := g.PrepareGuest(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// The helper belongs to root, so only root can change it.
	const rootUser = "0:0"
	var calls []string
	check := func(operation, mode string, err error) {
		t.Helper()
		calls = append(calls, operation)
		detail := unsupportedDetail(err)
		if detail == nil {
			t.Errorf("%s: want a refusal, got %v", operation, err)
			return
		}
		for key, want := range map[string]string{"backend": "docker", "operation": operation, "mode": refusalMode(mode, "guest-placement")} {
			if detail.Metadata[key] != want {
				t.Errorf("%s: want %s=%q, got %v", operation, key, want, detail)
			}
		}
	}
	// The order matters: a file that is gone cannot lose its executable bit.
	for _, change := range []struct {
		name string
		argv []string
	}{
		{"not executable", []string{"/bin/chmod", "644", path}},
		{"absent", []string{"/bin/rm", "-f", "--", path}},
	} {
		result, err := backend.Exec(ctx, d.RuntimeID, core.Command{Path: change.argv[0], Args: change.argv[1:], User: rootUser})
		if err != nil || result.ExitCode != 0 {
			t.Fatalf("%s: %+v, %v", change.name, result, err)
		}
		callHelperStarters(ctx, p, f, files, check)
	}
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
}

func TestDockerProcessDescendant(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), defaultBridgeCleanup)
	defer cancel()
	backend, d, g, m, client := dockerProcessClient(t, ctx)
	const burst = 1 << 20
	const code = 23
	const script = `
echo "$PPID" > /tmp/parent
(
  while ! test -f /tmp/gate; do sleep .05; done
  head -c "$1" /dev/zero && head -c "$1" /dev/zero >&2 && touch /tmp/progress
) &
head -c "$1" /dev/zero
head -c "$1" /dev/zero >&2
printf final
printf diagnostic >&2
exit "$2"`
	stream, err := client.Start(ctx, &pb.StartRequest{Process: &pb.ProcessConfig{Cmd: "/bin/sh", Args: []string{"-c", script, "task", fmt.Sprint(burst), fmt.Sprint(code)}}})
	if err != nil {
		t.Fatal(err)
	}
	first, err := stream.Recv()
	if err != nil || first.GetEvent().GetStart() == nil {
		t.Fatal(first, err)
	}
	pid := first.Event.GetStart().Pid
	var stdout, stderr bytes.Buffer
	for {
		e, err := stream.Recv()
		if err != nil {
			t.Fatal("waiting for direct exit", err)
		}
		if end := e.Event.GetEnd(); end != nil {
			if end.ExitCode != code {
				t.Fatal(end)
			}
			break
		}
		stdout.Write(e.Event.GetData().GetStdout())
		stderr.Write(e.Event.GetData().GetStderr())
	}
	for output, tail := range map[*bytes.Buffer]string{&stdout: "final", &stderr: "diagnostic"} {
		if !bytes.Equal(output.Bytes(), append(make([]byte, burst), tail...)) {
			t.Fatalf("expected burst and %q, got %d bytes", tail, output.Len())
		}
	}
	if list, err := client.List(ctx, &pb.ListRequest{}); err != nil || len(list.Processes) != 0 {
		t.Fatal(list, err)
	}
	late, err := client.Connect(ctx, &pb.ConnectRequest{Process: &pb.ProcessSelector{Selector: &pb.ProcessSelector_Pid{Pid: pid}}})
	if err != nil {
		t.Fatal(err)
	}
	if e, err := late.Recv(); err != nil || e.GetEvent().GetStart().GetPid() != pid {
		t.Fatal(e, err)
	}
	if e, err := late.Recv(); err != nil || e.GetEvent().GetEnd().GetExitCode() != code {
		t.Fatal(e, err)
	}
	g.Revoke()
	if err := m.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	const check = `kill -0 "$(cat /tmp/parent)" || exit 1; touch /tmp/gate; while ! test -f /tmp/progress; do sleep .05; done`
	if result, err := backend.Exec(ctx, d.RuntimeID, core.Command{Path: "/bin/sh", Args: []string{"-c", check}, User: d.ExecUser}); err != nil || result.ExitCode != 0 {
		t.Fatal(result, err)
	}
}

func TestDockerProcessLongName(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), defaultBridgeCleanup)
	defer cancel()
	_, _, _, _, client := dockerProcessClient(t, ctx)
	longName := "/" + strings.Repeat("x", bufio.MaxScanTokenSize)
	stream, err := client.Start(ctx, &pb.StartRequest{Process: &pb.ProcessConfig{Cmd: longName}})
	if err == nil {
		_, err = stream.Recv()
	}
	if status.Code(err) != codes.InvalidArgument {
		t.Fatal(err)
	}
	if list, err := client.List(ctx, &pb.ListRequest{}); err != nil || len(list.Processes) != 0 {
		t.Fatal(list, err)
	}
	stream, err = client.Start(ctx, &pb.StartRequest{Process: &pb.ProcessConfig{Cmd: "/bin/true"}})
	if err != nil {
		t.Fatal(err)
	}
	if e, err := stream.Recv(); err != nil || e.GetEvent().GetStart() == nil {
		t.Fatal(e, err)
	}
	if e, err := stream.Recv(); err != nil || !e.GetEvent().GetEnd().GetExited() {
		t.Fatal(e, err)
	}
}

func TestDockerProcessPWD(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), defaultBridgeCleanup)
	defer cancel()
	_, _, _, _, client := dockerProcessClient(t, ctx)
	dir := "/tmp"
	const requested = "requested"
	for _, test := range []struct {
		cmd  string
		args []string
		env  map[string]string
		want string
	}{
		{"/usr/bin/printenv", []string{"PWD"}, map[string]string{"PWD": requested}, requested},
		{"/bin/pwd", []string{"-P"}, map[string]string{"PWD": requested}, dir},
		{"/usr/bin/printenv", []string{"PWD"}, nil, dir},
	} {
		stream, err := client.Start(ctx, &pb.StartRequest{Process: &pb.ProcessConfig{Cmd: test.cmd, Args: test.args, Cwd: &dir, Envs: test.env}})
		if err != nil {
			t.Fatal(err)
		}
		if e, err := stream.Recv(); err != nil || e.GetEvent().GetStart() == nil {
			t.Fatal(e, err)
		}
		if e, err := stream.Recv(); err != nil || string(e.GetEvent().GetData().GetStdout()) != test.want+"\n" {
			t.Errorf("%s: want %q, got %v, %v", test.cmd, test.want, e, err)
		}
		if e, err := stream.Recv(); err != nil || e.GetEvent().GetEnd() == nil || e.Event.GetEnd().ExitCode != 0 {
			t.Fatal(e, err)
		}
	}
}

func TestDockerProcessClient(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	backend, d, g, m, client := dockerProcessClient(t, ctx)
	start := func(ctx context.Context, req *pb.StartRequest) (pb.Process_StartClient, uint32) {
		t.Helper()
		stream, err := client.Start(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		e, err := stream.Recv()
		if err != nil || e.GetEvent().GetStart().GetPid() == 0 {
			t.Fatal(e, err)
		}
		return stream, e.Event.GetStart().Pid
	}
	failed, err := client.Start(ctx, &pb.StartRequest{Process: &pb.ProcessConfig{Cmd: "/no/such/tool"}})
	if err == nil {
		_, err = failed.Recv()
	}
	if status.Code(err) != codes.InvalidArgument {
		t.Fatal("missing executable", err)
	}
	dir, tag := "/tmp", "job"
	const literal = `$(true) "two words"`
	req := &pb.StartRequest{Tag: &tag, Process: &pb.ProcessConfig{Cmd: "/bin/sh", Args: []string{"-c", `printf '%s|%s|%s|%s|%s' "$$" "$PWD" "$K" "$1" "$(id -u)"; while ! test -e /tmp/gate; do sleep .05; done; printf '\000\377' >&2; exit 23`, "job", literal}, Cwd: &dir, Envs: map[string]string{"K": "v"}}}
	first, detach := context.WithCancel(ctx)
	defer detach()
	stream, pid := start(first, req)
	if e, err := stream.Recv(); err != nil || string(e.GetEvent().GetData().GetStdout()) != fmt.Sprintf("%d|/tmp|v|%s|33", pid, literal) {
		t.Fatal(e, err)
	}
	detach()
	if _, err := stream.Recv(); status.Code(err) != codes.Canceled {
		t.Fatal(err)
	}
	list, err := client.List(ctx, &pb.ListRequest{})
	if err != nil || len(list.Processes) != 1 || !proto.Equal(list.Processes[0], &pb.ProcessInfo{Config: req.Process, Pid: pid, Tag: &tag}) {
		t.Fatal(list, err)
	}
	attached, err := client.Connect(ctx, &pb.ConnectRequest{Process: &pb.ProcessSelector{Selector: &pb.ProcessSelector_Tag{Tag: tag}}})
	if err != nil {
		t.Fatal(err)
	}
	if e, err := attached.Recv(); err != nil || e.GetEvent().GetStart().GetPid() != pid {
		t.Fatal(e, err)
	}
	parallel, second := start(metadata.AppendToOutgoingContext(ctx, "connect-timeout-ms", "250"), &pb.StartRequest{Process: &pb.ProcessConfig{Cmd: "/bin/sleep", Args: []string{"infinity"}}})
	if second == pid {
		t.Fatal("duplicate live PID")
	}
	if e, err := parallel.Recv(); err != nil || e.GetEvent().GetEnd().GetExitCode() != refusedExitCode || e.Event.GetEnd().Exited {
		t.Fatal(e, err)
	}
	result, err := backend.Exec(ctx, d.RuntimeID, core.Command{Path: "/usr/bin/touch", Args: []string{"/tmp/gate"}, User: d.ExecUser})
	if err != nil || result.ExitCode != 0 {
		t.Fatal(result, err)
	}
	if e, err := attached.Recv(); err != nil || string(e.GetEvent().GetData().GetStderr()) != "\x00\xff" {
		t.Fatal(e, err)
	}
	const exitCode = 23
	if e, err := attached.Recv(); err != nil || e.GetEvent().GetEnd().GetExitCode() != exitCode {
		t.Fatal(e, err)
	}
	if _, err := attached.Recv(); err != io.EOF {
		t.Fatal(err)
	}
	late := func() (pb.Process_ConnectClient, error) {
		return client.Connect(ctx, &pb.ConnectRequest{Process: &pb.ProcessSelector{Selector: &pb.ProcessSelector_Pid{Pid: pid}}})
	}
	a, err := late()
	if err != nil {
		t.Fatal(err)
	}
	if e, err := a.Recv(); err != nil || e.GetEvent().GetStart().GetPid() != pid {
		t.Fatal(e, err)
	}
	if e, err := a.Recv(); err != nil || e.GetEvent().GetEnd().GetExitCode() != exitCode {
		t.Fatal(e, err)
	}
	const retention = 30 * time.Second
	time.Sleep(retention)
	expired, err := late()
	if err == nil {
		_, err = expired.Recv()
	}
	if status.Code(err) != codes.NotFound {
		t.Fatal("retained expired process", err)
	}
	_, live := start(ctx, &pb.StartRequest{Process: &pb.ProcessConfig{Cmd: "/bin/sleep", Args: []string{"infinity"}}})
	path, err := g.PrepareGuest(ctx)
	if err != nil {
		t.Fatal(err)
	}
	g.Revoke()
	stop(t, m)
	result, err = backend.Exec(ctx, d.RuntimeID, core.Command{Path: "/bin/sh", Args: []string{"-c", `test ! -e "$1" && kill -0 "$2"`, "eval", path, fmt.Sprint(live)}, User: d.ExecUser})
	if err != nil || result.ExitCode != 0 {
		t.Fatal(result, err)
	}
}

func processSandbox(t *testing.T) (*docker.Manager, core.BridgeTarget) {
	t.Helper()
	const image = "docker.io/library/debian:12-slim@sha256:abd67ffcfa541b485a3dff59865ab629aa048a6c613e639d36e7456b0b229241"
	ctx, cancel := context.WithTimeout(t.Context(), defaultBridgeCleanup)
	defer cancel()
	api, err := client.New(client.WithHost("unix:///var/run/docker.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer api.Close()
	if _, err := api.ImageInspect(ctx, image); err != nil {
		t.Skipf("local Docker or fixture unavailable: %v", err)
	}
	backend, err := docker.New(docker.Options{})
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("aries-process-%d", time.Now().UnixNano())
	d := core.BridgeTarget{RunID: "process", TaskID: "guest", SandboxID: name, Workdir: "/work", Backend: "docker", ExecUser: "33:33"}
	d.RuntimeID, err = backend.Create(ctx, deployment.Request{
		Name: name, Image: image, Init: true, Entrypoint: []string{"sleep"}, Args: []string{"infinity"}, Workdir: d.Workdir,
		Placement: core.RuntimePlacement{AttachmentID: "none"},
		Labels:    map[string]string{"aries.managed": "true", "aries.kind": "task-container", "aries.component": "sandbox", "aries.run": d.RunID, "aries.task": d.TaskID},
	})
	t.Cleanup(func() {
		defer backend.Close()
		cleanup, cancel := context.WithTimeout(context.Background(), defaultBridgeCleanup)
		defer cancel()
		if d.RuntimeID != "" {
			if err := backend.Stop(cleanup, d.RuntimeID); err != nil {
				t.Error(err)
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := backend.Start(ctx, d.RuntimeID); err != nil {
		t.Fatal(err)
	}
	return backend, d
}

func TestDockerGuestRelease(t *testing.T) {
	for _, mode := range []string{"orderly", "loss"} {
		t.Run(mode, func(t *testing.T) {
			backend, d := processSandbox(t)
			ctx, cancel := context.WithTimeout(t.Context(), defaultBridgeCleanup)
			defer cancel()
			binary, err := os.ReadFile("../../../bin/aries-guest")
			if err != nil {
				t.Fatal(err)
			}
			path, err := backend.StageGuest(ctx, d.RuntimeID, binary)
			if err != nil {
				t.Fatal(err)
			}
			attachment, disconnect := context.WithCancel(ctx)
			defer disconnect()
			in, send := io.Pipe()
			receive, out := io.Pipe()
			defer receive.Close()
			defer send.Close()
			done := make(chan struct{})
			go func() {
				defer close(done)
				_, err := backend.ExecStream(attachment, d.RuntimeID, core.Command{Path: path, Args: []string{"process"}, User: d.ExecUser, StreamProtocol: true}, in, out, io.Discard)
				out.CloseWithError(err)
			}()
			// Only release of the parent's write end can unblock this read.
			const launch = `{"cmd":"/bin/sh","args":["-c","read -r line || { while ! test -f /tmp/gate; do sleep .05; done; head -c 1048576 /dev/zero; touch /tmp/drained; sleep infinity; }"],"stdin":true}`
			if _, err := io.WriteString(send, launch+"\n"); err != nil {
				t.Fatal(err)
			}
			events := json.NewDecoder(receive)
			var start struct{ PID int }
			if err := events.Decode(&start); err != nil || start.PID <= 0 {
				t.Fatal(start, err)
			}
			if mode == "orderly" {
				send.Close()
				var ack struct{ Released bool }
				if err := events.Decode(&ack); err != nil || !ack.Released {
					t.Fatal(ack, err)
				}
			}
			disconnect()
			<-done
			check := fmt.Sprintf(`touch /tmp/gate; while ! test -f /tmp/drained; do sleep .05; done; kill -0 %d`, start.PID)
			result, err := backend.Exec(ctx, d.RuntimeID, core.Command{Path: "/bin/sh", Args: []string{"-c", check}, User: d.ExecUser})
			if err != nil || result.ExitCode != 0 {
				t.Fatal(result, err)
			}
		})
	}
}
