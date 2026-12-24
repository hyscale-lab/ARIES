//go:build integration

package grpc

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	pb "github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/process"
	"github.com/hyscale-lab/aries/pkg/core"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func startControlled(t *testing.T, ctx context.Context, client pb.ProcessClient, req *pb.StartRequest) (pb.Process_StartClient, *pb.ProcessSelector) {
	t.Helper()
	stream, err := client.Start(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	first, err := stream.Recv()
	if err != nil || first.GetEvent().GetStart().GetPid() == 0 {
		t.Fatal(first, err)
	}
	return stream, &pb.ProcessSelector{Selector: &pb.ProcessSelector_Pid{Pid: first.Event.GetStart().Pid}}
}

func pipeInput(text string) *pb.ProcessInput {
	return &pb.ProcessInput{Input: &pb.ProcessInput_Stdin{Stdin: []byte(text)}}
}

func TestDockerProcessPTYTail(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), defaultBridgeCleanup)
	defer cancel()
	backend, d, _, _, client := dockerProcessClient(t, ctx)
	const burst = 1 << 20
	const script = `
if test "$2" = held; then
  trap '' HUP
  (while ! test -f /tmp/gate; do sleep .05; done
   head -c "$1" /dev/zero && touch /tmp/progress) &
fi
printf '%*sfinal' "$1" ''`
	for _, mode := range []string{"closed", "held"} {
		stream, _ := startControlled(t, ctx, client, &pb.StartRequest{Pty: &pb.PTY{}, Process: &pb.ProcessConfig{Cmd: "/bin/sh", Args: []string{"-c", script, "task", fmt.Sprint(burst), mode}}})
		var got bytes.Buffer
		for {
			e, err := stream.Recv()
			if err != nil {
				t.Fatal(mode, err)
			}
			if end := e.Event.GetEnd(); end != nil {
				if !end.Exited || end.Error != nil {
					t.Fatal(mode, end)
				}
				break
			}
			got.Write(e.Event.GetData().GetPty())
		}
		if got.String() != strings.Repeat(" ", burst)+"final" {
			t.Errorf("%s: received %d bytes, final tail: %t", mode, got.Len(), bytes.HasSuffix(got.Bytes(), []byte("final")))
		}
	}
	const check = `touch /tmp/gate; while ! test -f /tmp/progress; do sleep .05; done`
	if result, err := backend.Exec(ctx, d.RuntimeID, core.Command{Path: "/bin/sh", Args: []string{"-c", check}, User: d.ExecUser}); err != nil || result.ExitCode != 0 {
		t.Fatal(result, err)
	}
}

func TestDockerProcessPTY(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), defaultBridgeCleanup)
	defer cancel()
	_, _, _, _, client := dockerProcessClient(t, ctx)
	const rows, cols, newRows, newCols = 24, 80, 40, 100
	initial := &pb.PTY{Size: &pb.PTY_Size{Rows: rows, Cols: cols}}
	resized := &pb.PTY{Size: &pb.PTY_Size{Rows: newRows, Cols: newCols}}
	sibling, pipe := startControlled(t, ctx, client, &pb.StartRequest{Process: &pb.ProcessConfig{Cmd: "/bin/cat"}})
	if _, err := client.Update(ctx, &pb.UpdateRequest{Process: pipe}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Update(ctx, &pb.UpdateRequest{Process: pipe, Pty: initial}); status.Code(err) != codes.Internal {
		t.Fatal(err)
	}
	input := &pb.ProcessInput{Input: &pb.ProcessInput_Pty{Pty: []byte("ping\n")}}
	if _, err := client.SendInput(ctx, &pb.SendInputRequest{Process: pipe, Input: input}); status.Code(err) != codes.FailedPrecondition {
		t.Fatal(err)
	}
	const script = `stty -echo; stty size; read line; echo "got:$line" >&2; stty size; exec /bin/cat`
	stream, pid := startControlled(t, ctx, client, &pb.StartRequest{Process: &pb.ProcessConfig{Cmd: "/bin/sh", Args: []string{"-c", script}}, Pty: initial})
	read := func(want string) {
		t.Helper()
		var got string
		for len(got) < len(want) {
			e, err := stream.Recv()
			b := e.GetEvent().GetData().GetPty()
			if err != nil || len(b) == 0 {
				t.Fatal(e, err)
			}
			got += string(b)
		}
		if got != want {
			t.Fatalf("pty output %q, want %q", got, want)
		}
	}
	read("24 80\r\n")
	if _, err := client.CloseStdin(ctx, &pb.CloseStdinRequest{Process: pid}); status.Code(err) != codes.FailedPrecondition {
		t.Fatal(err)
	}
	if _, err := client.SendInput(ctx, &pb.SendInputRequest{Process: pid, Input: pipeInput("wrong\n")}); status.Code(err) != codes.FailedPrecondition {
		t.Fatal(err)
	}
	if _, err := client.Update(ctx, &pb.UpdateRequest{Process: pid, Pty: resized}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.SendInput(ctx, &pb.SendInputRequest{Process: pid, Input: input}); err != nil {
		t.Fatal(err)
	}
	read("got:ping\r\n40 100\r\n")

	// P7 signals the same terminal that P6 resized.
	send := func(sel *pb.ProcessSelector, sig pb.Signal, want codes.Code) {
		t.Helper()
		if _, err := client.SendSignal(ctx, &pb.SendSignalRequest{Process: sel, Signal: sig}); status.Code(err) != want {
			t.Fatal(sig, err)
		}
	}
	wait := func(stream pb.Process_StartClient, name string) {
		t.Helper()
		e, err := stream.Recv()
		end := e.GetEvent().GetEnd()
		if err != nil || end == nil || end.Exited || end.ExitCode != refusedExitCode || end.Status != "signal: "+name || end.GetError() != end.Status {
			t.Fatal(e, err)
		}
		if _, err := stream.Recv(); err != io.EOF {
			t.Fatal(err)
		}
	}
	send(pid, pb.Signal_SIGNAL_UNSPECIFIED, codes.Unimplemented)
	send(pid, pb.Signal_SIGNAL_SIGKILL, codes.OK)
	wait(stream, "killed")
	send(pid, pb.Signal_SIGNAL_SIGTERM, codes.NotFound)
	const line = "still alive\n"
	if _, err := client.SendInput(ctx, &pb.SendInputRequest{Process: pipe, Input: pipeInput(line)}); err != nil {
		t.Fatal(err)
	}
	if e, err := sibling.Recv(); err != nil || string(e.GetEvent().GetData().GetStdout()) != line {
		t.Fatal(e, err)
	}
	send(pipe, pb.Signal_SIGNAL_SIGTERM, codes.OK)
	wait(sibling, "terminated")
}

func TestDockerProcessBlockedInput(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), defaultBridgeCleanup)
	defer cancel()
	_, _, grant, m, client := dockerProcessClient(t, ctx)
	for _, release := range []bool{false, true} {
		stream, pid := startControlled(t, ctx, client, &pb.StartRequest{Process: &pb.ProcessConfig{Cmd: "/bin/sh", Args: []string{"-c", `dd bs=1 count=1 status=none; exec sleep infinity`}}})
		const burst = 1 << 20
		result := make(chan error, 1)
		go func() {
			_, err := client.SendInput(ctx, &pb.SendInputRequest{Process: pid, Input: pipeInput(strings.Repeat("x", burst))})
			result <- err
		}()
		if e, err := stream.Recv(); err != nil || string(e.GetEvent().GetData().GetStdout()) != "x" {
			t.Fatal(e, err)
		}
		if release {
			grant.Revoke()
			if err := m.Stop(ctx); err != nil {
				t.Fatal(err)
			}
		} else {
			if _, err := client.SendSignal(ctx, &pb.SendSignalRequest{Process: pid, Signal: pb.Signal_SIGNAL_SIGKILL}); err != nil {
				t.Fatal(err)
			}
			if e, err := stream.Recv(); err != nil || e.GetEvent().GetEnd().GetStatus() != "signal: killed" {
				t.Fatal(e, err)
			}
		}
		if err := <-result; err == nil {
			t.Fatal("blocked write reported success")
		}
	}
}

func TestDockerProcessStalledTimeout(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), defaultBridgeCleanup)
	defer cancel()
	backend, d, _, _, client := dockerProcessClient(t, ctx)
	const deadline = 3 * time.Second
	timed := metadata.AppendToOutgoingContext(ctx, "connect-timeout-ms", fmt.Sprint(deadline.Milliseconds()))
	const script = `yes & read -r line || touch /tmp/closed; exec sleep infinity`
	stream, pid := startControlled(t, timed, client, &pb.StartRequest{Process: &pb.ProcessConfig{Cmd: "/bin/sh", Args: []string{"-c", script}}})
	if e, err := stream.Recv(); err != nil || len(e.GetEvent().GetData().GetStdout()) == 0 {
		t.Fatal(e, err)
	}
	// Stop reading until the output path fills. The child confirms the close
	// through a separate exec even though the acknowledgement cannot pass.
	const stall = time.Second
	time.Sleep(stall)
	closed := make(chan error, 1)
	go func() {
		_, err := client.CloseStdin(ctx, &pb.CloseStdinRequest{Process: pid})
		closed <- err
	}()
	check := func(script string) bool {
		t.Helper()
		result, err := backend.Exec(ctx, d.RuntimeID, core.Command{Path: "/bin/sh", Args: []string{"-c", script, "check", fmt.Sprint(pid.GetPid())}, User: d.ExecUser})
		if err != nil {
			t.Fatal(err)
		}
		return result.ExitCode == 0
	}
	if !check(`while ! test -f /tmp/closed; do sleep .05; done; test -d "/proc/$1"`) {
		t.Fatal("child did not observe close before timeout")
	}
	select {
	case err := <-closed:
		t.Fatal("control did not stall", err)
	case <-time.After(deadline):
	}
	if !check(`test ! -d "/proc/$1"`) {
		t.Fatal("child survived timeout while acknowledgement stalled")
	}
	for {
		e, err := stream.Recv()
		if err != nil {
			t.Fatal(err)
		}
		if end := e.Event.GetEnd(); end != nil {
			if end.Status != "signal: killed" {
				t.Fatal(end)
			}
			break
		}
	}
	if err := <-closed; err != nil {
		t.Fatal(err)
	}
}

func TestDockerProcessPTYRelease(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), defaultBridgeCleanup)
	defer cancel()
	backend, d, grant, m, client := dockerProcessClient(t, ctx)
	const script = `stty raw -echo; printf ready; dd bs=1 count=1 status=none; while ! test -f /tmp/gate; do sleep .05; done; head -c 1048576 /dev/zero && touch /tmp/progress`
	const deadline = 3 * time.Second
	timed := metadata.AppendToOutgoingContext(ctx, "connect-timeout-ms", fmt.Sprint(deadline.Milliseconds()))
	stream, pid := startControlled(t, timed, client, &pb.StartRequest{Pty: &pb.PTY{}, Process: &pb.ProcessConfig{Cmd: "/bin/sh", Args: []string{"-c", script}}})
	if e, err := stream.Recv(); err != nil || string(e.GetEvent().GetData().GetPty()) != "ready" {
		t.Fatal(e, err)
	}
	const burst = 1 << 20
	done := make(chan error, 1)
	go func() {
		input := &pb.ProcessInput{Input: &pb.ProcessInput_Pty{Pty: []byte(strings.Repeat("x", burst))}}
		_, err := client.SendInput(ctx, &pb.SendInputRequest{Process: pid, Input: input})
		done <- err
	}()
	if e, err := stream.Recv(); err != nil || string(e.GetEvent().GetData().GetPty()) != "x" {
		t.Fatal(e, err)
	}
	grant.Revoke()
	if err := m.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err == nil {
		t.Fatal("blocked terminal write reported success")
	}
	// Release must disarm the timer before it confirms loss of control.
	time.Sleep(deadline)
	const check = `touch /tmp/gate; while ! test -f /tmp/progress; do sleep .05; done`
	if result, err := backend.Exec(ctx, d.RuntimeID, core.Command{Path: "/bin/sh", Args: []string{"-c", check}, User: d.ExecUser}); err != nil || result.ExitCode != 0 {
		t.Fatal(result, err)
	}
}

func TestDockerProcessInput(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), defaultBridgeCleanup)
	defer cancel()
	backend, d, _, _, client := dockerProcessClient(t, ctx)
	for _, disabled := range []bool{false, true} {
		tag := "pipe"
		const script = `cat; echo EOF; while ! test -f "/tmp/$1"; do sleep .05; done; echo diagnostic >&2; exit 23`
		if disabled {
			tag = "disabled"
		}
		req := &pb.StartRequest{Tag: &tag, Process: &pb.ProcessConfig{Cmd: "/bin/sh", Args: []string{"-c", script, "task", tag}}}
		if disabled {
			off := false
			req.Stdin = &off
		}
		stream, pid := startControlled(t, ctx, client, req)
		byTag := &pb.ProcessSelector{Selector: &pb.ProcessSelector_Tag{Tag: tag}}
		const data = "one\x00\xff\n"
		input := &pb.SendInputRequest{Process: byTag, Input: pipeInput(data)}
		if !disabled {
			if _, err := client.SendInput(ctx, input); err != nil {
				t.Fatal(err)
			}
			if e, err := stream.Recv(); err != nil || string(e.GetEvent().GetData().GetStdout()) != data {
				t.Fatal(e, err)
			}
		}
		if disabled {
			if e, err := stream.Recv(); err != nil || string(e.GetEvent().GetData().GetStdout()) != "EOF\n" {
				t.Fatal(e, err)
			}
		}
		for range 2 {
			if _, err := client.CloseStdin(ctx, &pb.CloseStdinRequest{Process: pid}); err != nil {
				t.Fatal(err)
			}
		}
		if !disabled {
			if e, err := stream.Recv(); err != nil || string(e.GetEvent().GetData().GetStdout()) != "EOF\n" {
				t.Fatal(e, err)
			}
		}
		if _, err := client.SendInput(ctx, input); status.Code(err) != codes.FailedPrecondition {
			t.Fatal(err)
		}
		if _, err := client.SendInput(ctx, &pb.SendInputRequest{Process: pid}); status.Code(err) != codes.Unimplemented {
			t.Fatal(err)
		}
		if _, err := client.CloseStdin(ctx, &pb.CloseStdinRequest{}); status.Code(err) != codes.Unimplemented {
			t.Fatal(err)
		}
		if _, err := client.CloseStdin(ctx, &pb.CloseStdinRequest{Process: &pb.ProcessSelector{Selector: &pb.ProcessSelector_Tag{Tag: "missing"}}}); status.Code(err) != codes.NotFound {
			t.Fatal(err)
		}
		if result, err := backend.Exec(ctx, d.RuntimeID, core.Command{Path: "/usr/bin/touch", Args: []string{"/tmp/" + tag}, User: d.ExecUser}); err != nil || result.ExitCode != 0 {
			t.Fatal(result, err)
		}
		if e, err := stream.Recv(); err != nil || string(e.GetEvent().GetData().GetStderr()) != "diagnostic\n" {
			t.Fatal(e, err)
		}
		const code = 23
		if e, err := stream.Recv(); err != nil || e.GetEvent().GetEnd().GetExitCode() != code {
			t.Fatal(e, err)
		}
		if _, err := stream.Recv(); err != io.EOF {
			t.Fatal(err)
		}
		if _, err := client.SendInput(ctx, input); status.Code(err) != codes.NotFound {
			t.Fatal(err)
		}
	}
}

func TestDockerProcessStream(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), defaultBridgeCleanup)
	defer cancel()
	_, _, _, _, client := dockerProcessClient(t, ctx)
	out, pid := startControlled(t, ctx, client, &pb.StartRequest{Process: &pb.ProcessConfig{Cmd: "/bin/cat"}})
	other, first := startControlled(t, ctx, client, &pb.StartRequest{Process: &pb.ProcessConfig{Cmd: "/bin/cat"}})
	empty, err := client.StreamInput(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := empty.Send(&pb.StreamInputRequest{}); err != nil {
		t.Fatal(err)
	}
	if _, err := empty.CloseAndRecv(); status.Code(err) != codes.Unimplemented {
		t.Fatal(err)
	}
	in, err := client.StreamInput(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, frame := range []*pb.StreamInputRequest{
		{Event: &pb.StreamInputRequest_Start{Start: &pb.StreamInputRequest_StartEvent{Process: first}}},
		{Event: &pb.StreamInputRequest_Data{Data: &pb.StreamInputRequest_DataEvent{Input: pipeInput("one\n")}}},
		{Event: &pb.StreamInputRequest_Start{Start: &pb.StreamInputRequest_StartEvent{Process: pid}}},
		{Event: &pb.StreamInputRequest_Data{Data: &pb.StreamInputRequest_DataEvent{Input: pipeInput("two\n")}}},
		{Event: &pb.StreamInputRequest_Keepalive{Keepalive: &pb.StreamInputRequest_KeepAlive{}}},
		{Event: &pb.StreamInputRequest_Data{Data: &pb.StreamInputRequest_DataEvent{Input: pipeInput("three\n")}}},
	} {
		if err := in.Send(frame); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := in.CloseAndRecv(); err != nil {
		t.Fatal(err)
	}
	if e, err := other.Recv(); err != nil || string(e.GetEvent().GetData().GetStdout()) != "one\n" {
		t.Fatal(e, err)
	}
	if _, err := client.SendInput(ctx, &pb.SendInputRequest{Process: pid, Input: pipeInput("four\n")}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.CloseStdin(ctx, &pb.CloseStdinRequest{Process: pid}); err != nil {
		t.Fatal(err)
	}
	var got string
	for {
		e, err := out.Recv()
		if err != nil {
			t.Fatal(err)
		}
		if end := e.Event.GetEnd(); end != nil {
			if !end.Exited || end.ExitCode != 0 || got != "two\nthree\nfour\n" {
				t.Fatal(end, got)
			}
			break
		}
		got += string(e.Event.GetData().GetStdout())
	}
	if _, err := out.Recv(); err != io.EOF {
		t.Fatal(err)
	}
	if _, err := client.CloseStdin(ctx, &pb.CloseStdinRequest{Process: pid}); status.Code(err) != codes.NotFound {
		t.Fatal(err)
	}
}

func TestDockerProcessStaleStream(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), defaultBridgeCleanup)
	defer cancel()
	_, _, _, _, client := dockerProcessClient(t, ctx)
	tag := "reused"
	req := &pb.StartRequest{Tag: &tag, Process: &pb.ProcessConfig{Cmd: "/bin/cat"}}
	stream, pid := startControlled(t, ctx, client, req)
	sel := &pb.ProcessSelector{Selector: &pb.ProcessSelector_Tag{Tag: tag}}
	const line = "selected\n"
	data := &pb.StreamInputRequest{Event: &pb.StreamInputRequest_Data{Data: &pb.StreamInputRequest_DataEvent{Input: pipeInput(line)}}}
	const streams = 8
	var pending []pb.Process_StreamInputClient
	for range streams {
		in, err := client.StreamInput(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := in.Send(&pb.StreamInputRequest{Event: &pb.StreamInputRequest_Start{Start: &pb.StreamInputRequest_StartEvent{Process: sel}}}); err != nil {
			t.Fatal(err)
		}
		if err := in.Send(data); err != nil {
			t.Fatal(err)
		}
		if e, err := stream.Recv(); err != nil || string(e.GetEvent().GetData().GetStdout()) != line {
			t.Fatal(e, err)
		}
		pending = append(pending, in)
	}
	if _, err := client.CloseStdin(ctx, &pb.CloseStdinRequest{Process: pid}); err != nil {
		t.Fatal(err)
	}
	if e, err := stream.Recv(); err != nil || !e.GetEvent().GetEnd().GetExited() {
		t.Fatal(e, err)
	}
	startControlled(t, ctx, client, req)
	for _, in := range pending {
		if err := in.Send(data); err != nil {
			t.Fatal(err)
		}
		if _, err := in.CloseAndRecv(); status.Code(err) != codes.NotFound {
			t.Fatal(err)
		}
	}
}
