package probe

import (
	"context"
	"fmt"
	pb "github.com/hyscale-lab/aries/pkg/bridge/grpc/v1"
	"github.com/hyscale-lab/aries/pkg/bridge/testdata/b7/check"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

const (
	peerExit    = 7
	pipeExit    = 23
	firstLine   = 2
	lineCount   = 3
	mode        = 0640
	original    = "abcdef"
	prefix      = "abc"
	replacement = "XYZ"
	lines       = "a\nb\nc\n"
	partialWait = 5 * time.Second
)

// kubectl adds its own status line to the stderr of a legacy command that
// exited with a code other than zero. The driver sets B7_KUBECTL on a cluster.
var kubectl = os.Getenv("B7_KUBECTL") == "1"

func legacyStderr(diag string, exit int32) string {
	if kubectl && exit != 0 {
		return diag + fmt.Sprintf("command terminated with exit code %d\n", exit)
	}
	return diag
}

func start(t *testing.T, ctx context.Context, c pb.SandboxClient, script, initial string) pb.Sandbox_ExecClient {
	s, err := c.Exec(ctx, grpc.WaitForReady(true))
	must(t, err)
	must(t, s.Send(&pb.ExecInput{Part: &pb.ExecInput_Start{Start: &pb.Start{Script: script, InitialStdin: []byte(initial)}}}))
	e, err := s.Recv()
	must(t, err)
	want(t, e.GetAccepted() != nil && !e.GetAccepted().SupportsInterrupt, "missing Accepted", e)
	return s
}
func output(t *testing.T, s pb.Sandbox_ExecClient, text string) {
	var got string
	for len(got) < len(text) {
		e, err := s.Recv()
		must(t, err)
		want(t, e.GetOutput().GetSource() == pb.OutputSource_OUTPUT_SOURCE_STDOUT, "expected stdout", e)
		got += string(e.GetOutput().GetData())
	}
	want(t, got == text, "stdout", got, "expected", text)
	t.Logf("stdout=%q", got)
}
func finish(t *testing.T, s pb.Sandbox_ExecClient, out, diag string, exit int32, strict bool) string {
	var stdout, stderr strings.Builder
	for {
		e, err := s.Recv()
		must(t, err)
		if f := e.GetFinished(); f != nil {
			want(t, f.ExitCode == exit && f.Reason == pb.Reason_REASON_COMPLETED && !f.Truncated, "unexpected Finished", f)
			_, err = s.Recv()
			want(t, err == io.EOF, "expected clean EOF", err)
			t.Logf("stdout=%q stderr=%q exit=%d EOF", stdout.String(), stderr.String(), exit)
			if strict && (stdout.String() != out || stderr.String() != diag) {
				t.Errorf("want stdout=%q stderr=%q", out, diag)
			}
			return stdout.String()
		}
		switch e.GetOutput().GetSource() {
		case pb.OutputSource_OUTPUT_SOURCE_STDOUT:
			stdout.Write(e.GetOutput().Data)
		case pb.OutputSource_OUTPUT_SOURCE_STDERR:
			stderr.Write(e.GetOutput().Data)
		default:
			t.Fatal("unexpected event", e)
		}
	}
}
func interrupted(t *testing.T, s pb.Sandbox_ExecClient) {
	for {
		e, err := s.Recv()
		if status.Code(err) == codes.Canceled || status.Code(err) == codes.Unavailable {
			t.Log("interrupted", err)
			return
		}
		must(t, err)
		want(t, e.GetOutput() != nil, "unexpected event", e)
	}
}
func shell(t *testing.T, ctx context.Context, c pb.SandboxClient, script string) string {
	s := start(t, ctx, c, script, "")
	must(t, s.CloseSend())
	return finish(t, s, "", "", 0, false)
}
func stdin(text string) *pb.ExecInput {
	return &pb.ExecInput{Part: &pb.ExecInput_Stdin{Stdin: &pb.Stdin{Data: []byte(text)}}}
}
func commands(t *testing.T, ctx context.Context, c pb.SandboxClient) {
	const payload = "\x00\x01\xffbin"
	s := start(t, call(ctx, "binary"), c, "cat", payload)
	must(t, s.CloseSend())
	finish(t, s, payload, "", 0, true)
	s = start(t, call(ctx, "stderr"), c, "cat; printf stderr >&2; exit 7", "managed")
	must(t, s.CloseSend())
	finish(t, s, "managed", legacyStderr("stderr", peerExit), peerExit, true)
	s = start(t, call(ctx, "pipe"), c, "cd "+check.Root+`; ALIGNMENT=one; set -- 'a b'; printf 'ready:%s:%s:%s\n' "$PWD" "$ALIGNMENT" "$1"; cat; echo EOF; while ! test -f release; do sleep .05; done; echo diagnostic >&2; exit 23`, "")
	output(t, s, "ready:"+check.Root+":one:a b\n")
	for _, line := range []string{"one\n", "two\n", "three\n", "four\n"} {
		must(t, s.Send(stdin(line)))
		output(t, s, line)
	}
	closeFrame := &pb.ExecInput{Part: &pb.ExecInput_CloseStdin{CloseStdin: &pb.CloseStdin{}}}
	must(t, s.Send(closeFrame))
	must(t, s.Send(closeFrame))
	output(t, s, "EOF\n")
	shell(t, call(ctx, "barrier"), c, "touch "+path("release"))
	finish(t, s, "", legacyStderr("diagnostic\n", pipeExit), pipeExit, true)
	for _, trial := range []string{"missing", "pty", "late", "duplicate", "interrupt"} {
		sub, cancel := context.WithCancel(call(ctx, trial))
		defer cancel()
		if trial == "missing" || trial == "pty" {
			a, err := c.Exec(sub)
			must(t, err)
			msg, expected := stdin("late"), codes.InvalidArgument
			if trial == "pty" {
				msg = &pb.ExecInput{Part: &pb.ExecInput_Start{Start: &pb.Start{Script: "touch " + path("pty"), Pty: true}}}
				expected = codes.FailedPrecondition
			}
			must(t, a.Send(msg))
			_, err = a.Recv()
			code(t, err, expected)
			t.Log(trial, err)
			continue
		}
		a := start(t, sub, c, "echo ready; cat; echo EOF; sleep 30", "")
		output(t, a, "ready\n")
		switch trial {
		case "late":
			must(t, a.Send(closeFrame))
			output(t, a, "EOF\n")
			must(t, a.Send(stdin("late\n")))
		case "duplicate":
			must(t, a.Send(&pb.ExecInput{Part: &pb.ExecInput_Start{Start: &pb.Start{Script: "true"}}}))
		case "interrupt":
			must(t, a.Send(&pb.ExecInput{Part: &pb.ExecInput_Interrupt{Interrupt: &pb.Interrupt{}}}))
			e, err := a.Recv()
			must(t, err)
			want(t, e.GetInterruptUnsupported() != nil, "missing interrupt refusal", e)
			must(t, a.Send(stdin("still-live\n")))
			output(t, a, "still-live\n")
			cancel()
			interrupted(t, a)
			continue
		}
		_, err := a.Recv()
		code(t, err, codes.InvalidArgument)
		t.Log(trial, err)
	}
	shell(t, call(ctx, "pty-check"), c, "test ! -e "+path("pty"))
}
func header(size int64) *pb.WriteFileRequest {
	return &pb.WriteFileRequest{Part: &pb.WriteFileRequest_Header{Header: &pb.WriteFileHeader{Path: path("data"), Size: size}}}
}
func chunk(text string) *pb.WriteFileRequest {
	return &pb.WriteFileRequest{Part: &pb.WriteFileRequest_Chunk{Chunk: []byte(text)}}
}
func files(t *testing.T, ctx context.Context, c pb.SandboxClient) {
	write := func(text string, created bool) {
		s, err := c.WriteFile(ctx)
		must(t, err)
		size := int64(len(text))
		must(t, s.Send(header(size)))
		must(t, s.Send(chunk(text[:len(prefix)])))
		if created {
			must(t, s.Send(chunk(text[len(prefix):])))
		}
		r, err := s.CloseAndRecv()
		must(t, err)
		want(t, r.BytesWritten == size && r.Created == created, r)
		t.Log(r)
	}
	write(original, true)
	for _, limit := range []int64{0, int64(len(prefix))} {
		r, err := c.ReadFile(ctx, &pb.ReadFileRequest{Path: path("data"), MaxBytes: limit})
		must(t, err)
		m, err := r.Recv()
		must(t, err)
		want(t, m.GetHeader().GetSize() == int64(len(original)) && m.GetHeader().Truncated == (limit != 0), "bad header", m)
		var body string
		for {
			part, err := r.Recv()
			if err == io.EOF {
				break
			}
			must(t, err)
			want(t, part.GetChunk() != nil, "missing chunk")
			body += string(part.GetChunk())
		}
		want(t, limit == 0 && body == original || limit != 0 && body == prefix, "read", body)
		t.Log(m, body)
	}
	for name, reason := range map[string]codes.Code{path("missing"): codes.NotFound, check.Root: codes.FailedPrecondition} {
		r, err := c.ReadFile(ctx, &pb.ReadFileRequest{Path: name})
		if err == nil {
			_, err = r.Recv()
		}
		code(t, err, reason)
		t.Log(name, err)
	}
	old := shell(t, ctx, c, "set -e; cd "+check.Root+`; chmod 0640 data; ln data alias; ln -s data link; ln -s absent dead; printf 'a\nb\nc\n' >lines; stat -c %i data`)
	fd := start(t, ctx, c, "exec 3<"+path("data")+"; echo ready; read -r line; cat <&3", "")
	output(t, fd, "ready\n")
	write(replacement, false)
	must(t, fd.Send(stdin("read\n")))
	must(t, fd.CloseSend())
	finish(t, fd, original, "", 0, true)
	now := shell(t, ctx, c, "set -e; cd "+check.Root+`; test "$(cat data)" = XYZ; test "$(cat alias)" = abcdef; test "$(stat -c %i data)" != "$(stat -c %i alias)"; stat -c %i data`)
	want(t, old != "" && now != "" && old != now, "inode unchanged")
	for _, name := range []string{"data", "link", "missing", "dead"} {
		r, err := c.Stat(ctx, &pb.StatRequest{Path: path(name)})
		must(t, err)
		if name == "data" || name == "link" {
			want(t, r.Exists && r.Type == pb.FileType_FILE_TYPE_REGULAR && r.Size == int64(len(replacement)) && r.Mode == mode, name, r)
		} else {
			want(t, !r.Exists, name, r)
		}
		t.Log(name, r)
	}
	_, err := c.Stat(ctx, &pb.StatRequest{Path: "identity-marker"})
	code(t, err, codes.InvalidArgument)
	reader, err := c.ReadLines(ctx, &pb.ReadLinesRequest{Path: path("lines"), FirstLine: firstLine, MaxLines: 1})
	must(t, err)
	var window string
	for {
		m, err := reader.Recv()
		must(t, err)
		if summary := m.GetSummary(); summary != nil {
			want(t, window == "b\n" && summary.TotalLines == lineCount && summary.Size == int64(len(lines)) && summary.EndsWithNewline && summary.More, window, summary)
			t.Log(window, summary)
			_, err = reader.Recv()
			want(t, err == io.EOF, "ReadLines EOF", err)
			break
		}
		window += string(m.GetChunk())
	}
	shell(t, ctx, c, "cd "+check.Root+" && rm data && ln alias data && stat -c %i data >original-inode")
	for _, trial := range []string{"short", "header", "excess", "cancel"} {
		t.Log("T3", trial)
		view := start(t, ctx, c, "cd "+check.Root+`; exec 3<data; echo ready; while read -r line; do
if test "$line" = before; then
  timeout 5 sh -c 'until test "$(cat .aries-tmp-* 2>/dev/null)" = XY; do sleep .05; done' || exit 1
else
  timeout 1m sh -ec '`+check.WaitForRemoval+`' || exit 1
fi
cat data alias /proc/self/fd/3; stat -c %i data alias; done`, "")
		output(t, view, "ready\n")
		sub, cancel := context.WithCancel(call(ctx, trial))
		defer cancel()
		w, err := c.WriteFile(sub)
		must(t, err)
		must(t, w.Send(header(int64(len(original)))))
		must(t, w.Send(chunk("XY")))
		before := time.Now()
		const views = 3
		observe := func(stage string) {
			must(t, view.Send(stdin(stage+"\n")))
			output(t, view, strings.Repeat(original, views)+old+old)
		}
		observe("before")
		want(t, time.Since(before) < partialWait, "partial pause exceeded")
		expected := codes.InvalidArgument
		switch trial {
		case "header":
			must(t, w.Send(header(int64(len(original)))))
		case "excess":
			must(t, w.Send(chunk(original)))
		case "cancel":
			cancel()
			expected = codes.Canceled
		}
		_, err = w.CloseAndRecv()
		code(t, err, expected)
		t.Log(fmt.Sprint(err))
		observe("after")
		must(t, view.CloseSend())
		finish(t, view, "", "", 0, true)
	}
}
