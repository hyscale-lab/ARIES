package probe

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	fs "github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/filesystem"
	pb "github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/process"
	tr "github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/transfer"
	"github.com/hyscale-lab/aries/pkg/bridge/testdata/b7/check"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	refused = -1
	// The terminal of the PTY check, before and after the resize.
	rows, cols, newRows, newCols = 24, 80, 40, 100
	// eof is the character that ends a read on a terminal in the canonical mode.
	eof = "\x04"
	// partialWait bounds a wait on a poll of the helper of a watcher.
	partialWait = 5 * time.Second
	// original and replacement are the content of data before and after T2.
	original    = "abcdef"
	replacement = "XYZ"
)

// changeOrder is the change that both watch models report, in its order. The
// first two entries are one change. The third comes after the first poll.
// streamCreates is the number of its entries that one directory watch reports.
// pollPause is the time between two polls of the queue of a watcher.
var (
	changeOrder   = []string{"hi", "sub", "sub/f"}
	streamCreates = 2
	pollPause     = 20 * time.Millisecond
	// streamWait bounds a watch stream. Each watcher starts its own helper on
	// the node, and the change comes in steps.
	streamWait = timeout / 6
)

const (
	// rangeOffset and rangeLength are the T1 range read of the matrix.
	rangeOffset, rangeLength = 2, 3
	// composed is the content of T5: source c2, then source c1, as the seed writes them.
	composed = "BCA"
)

func path(name string) string { return check.Root + "/" + name }

func input(text string) *pb.ProcessInput {
	return &pb.ProcessInput{Input: &pb.ProcessInput_Stdin{Stdin: []byte(text)}}
}

type guest struct {
	proc pb.ProcessClient
	dir  fs.FilesystemClient
	file tr.FileTransferClient
}

// begin starts a process and returns its stream after the start event, with a selector for its PID.
func (g guest) begin(t *testing.T, ctx context.Context, id, cmd string, args []string, pty *pb.PTY) (pb.Process_StartClient, *pb.ProcessSelector) {
	t.Helper()
	stream, err := g.proc.Start(call(ctx, id), &pb.StartRequest{Process: &pb.ProcessConfig{Cmd: cmd, Args: args}, Pty: pty})
	must(t, err)
	first, err := stream.Recv()
	must(t, err)
	pid := first.GetEvent().GetStart().Pid
	want(t, pid != 0, "missing start event", first)
	return stream, &pb.ProcessSelector{Selector: &pb.ProcessSelector_Pid{Pid: pid}}
}

// collect reads a pipe stream to its end and returns stdout, stderr and the end event.
func collect(t *testing.T, s pb.Process_StartClient) (string, string, *pb.ProcessEvent_EndEvent) {
	t.Helper()
	var stdout, stderr strings.Builder
	for {
		e, err := s.Recv()
		must(t, err)
		event := e.GetEvent()
		if end := event.GetEnd(); end != nil {
			_, err = s.Recv()
			want(t, err == io.EOF, "expected clean EOF", err)
			t.Logf("stdout=%q stderr=%q exit=%d status=%s", stdout.String(), stderr.String(), end.ExitCode, end.Status)
			return stdout.String(), stderr.String(), end
		}
		switch event.GetData().GetOutput().(type) {
		case *pb.ProcessEvent_DataEvent_Stdout:
			stdout.Write(event.GetData().GetStdout())
		case *pb.ProcessEvent_DataEvent_Stderr:
			stderr.Write(event.GetData().GetStderr())
		default:
			t.Fatal("unexpected data on a pipe stream", e)
		}
	}
}

// data reads stdout of a pipe stream until it holds text.
func data(t *testing.T, s pb.Process_StartClient, text string) {
	t.Helper()
	var got string
	for len(got) < len(text) {
		e, err := s.Recv()
		must(t, err)
		want(t, e.GetEvent().GetData().GetStdout() != nil, "expected stdout", e)
		got += string(e.GetEvent().GetData().GetStdout())
	}
	want(t, got == text, "stdout", got, "expected", text)
	t.Logf("stdout=%q", got)
}

// terminal reads pty events of a stream until they hold text.
func terminal(t *testing.T, s pb.Process_StartClient, text string) {
	t.Helper()
	var got string
	for len(got) < len(text) {
		e, err := s.Recv()
		must(t, err)
		want(t, e.GetEvent().GetData().GetPty() != nil, "expected terminal data", e)
		got += string(e.GetEvent().GetData().GetPty())
	}
	want(t, got == text, "terminal", got, "expected", text)
	t.Logf("pty=%q", got)
}

// ended reads the end event of a stream and checks a clean close after it.
func ended(t *testing.T, s pb.Process_StartClient) *pb.ProcessEvent_EndEvent {
	t.Helper()
	for {
		e, err := s.Recv()
		must(t, err)
		if end := e.GetEvent().GetEnd(); end != nil {
			_, err = s.Recv()
			want(t, err == io.EOF, "expected clean EOF", err)
			t.Logf("exit=%d status=%s", end.ExitCode, end.Status)
			return end
		}
	}
}

// guestChecks runs the process, watch and transfer behavior of the grant services.
// The sibling and the watcher stay attached until the grant is released.
func guestChecks(t *testing.T, ctx context.Context, conn *grpc.ClientConn) {
	g := guest{pb.NewProcessClient(conn), fs.NewFilesystemClient(conn), tr.NewFileTransferClient(conn)}
	// The helper carries the exact bytes of the child. kubectl adds no status text.
	for _, c := range []struct {
		id, script, in, out, diag string
		exit                      int32
	}{
		{"stderr", "cat; printf stderr >&2; exit 7", check.Managed, check.Managed, check.StderrText, check.PeerExit},
		{"diag", "cat; printf 'diagnostic\\n' >&2; exit 23", "", "", check.DiagText, check.PipeExit},
	} {
		s, sel := g.begin(t, ctx, c.id, "/bin/sh", []string{"-c", c.script}, nil)
		if c.in != "" {
			_, err := g.proc.SendInput(call(ctx, c.id+"-in"), &pb.SendInputRequest{Process: sel, Input: input(c.in)})
			must(t, err)
		}
		_, err := g.proc.CloseStdin(call(ctx, c.id+"-close"), &pb.CloseStdinRequest{Process: sel})
		must(t, err)
		out, diag, end := collect(t, s)
		// A nonzero exit reports "exit status N" as status and as error.
		want(t, out == c.out && diag == c.diag && end.ExitCode == c.exit && end.Exited && end.GetError() == end.Status, "exact streams", out, diag, end)
	}
	// A pipe refuses a resize and terminal input.
	initial := &pb.PTY{Size: &pb.PTY_Size{Rows: rows, Cols: cols}}
	resized := &pb.PTY{Size: &pb.PTY_Size{Rows: newRows, Cols: newCols}}
	keys := &pb.ProcessInput{Input: &pb.ProcessInput_Pty{Pty: []byte("ping\n")}}
	sibling, pipe := g.begin(t, ctx, "pipe", "/bin/cat", nil, nil)
	if _, err := g.proc.Update(call(ctx, "pipe-resize"), &pb.UpdateRequest{Process: pipe, Pty: initial}); status.Code(err) != codes.Internal {
		t.Fatal("resize of a pipe", err)
	}
	if _, err := g.proc.SendInput(call(ctx, "pipe-terminal"), &pb.SendInputRequest{Process: pipe, Input: keys}); status.Code(err) != codes.FailedPrecondition {
		t.Fatal("terminal input on a pipe", err)
	}
	// A terminal starts with its size, refuses pipe input and takes a resize.
	pty, term := g.begin(t, ctx, "pty", "/bin/sh", []string{"-c", `stty -echo; stty size; read line; echo "got:$line" >&2; stty size; exec /bin/cat`}, initial)
	terminal(t, pty, fmt.Sprintf("%d %d\r\n", rows, cols))
	if _, err := g.proc.CloseStdin(call(ctx, "pty-close"), &pb.CloseStdinRequest{Process: term}); status.Code(err) != codes.FailedPrecondition {
		t.Fatal("close of terminal input", err)
	}
	if _, err := g.proc.SendInput(call(ctx, "pty-stdin"), &pb.SendInputRequest{Process: term, Input: input("wrong\n")}); status.Code(err) != codes.FailedPrecondition {
		t.Fatal("pipe input on a terminal", err)
	}
	if _, err := g.proc.Update(call(ctx, "pty-resize"), &pb.UpdateRequest{Process: term, Pty: resized}); err != nil {
		t.Fatal(err)
	}
	if _, err := g.proc.SendInput(call(ctx, "pty-keys"), &pb.SendInputRequest{Process: term, Input: keys}); err != nil {
		t.Fatal(err)
	}
	terminal(t, pty, fmt.Sprintf("got:ping\r\n%d %d\r\n", newRows, newCols))
	// The end-of-file character ends the terminal child, so no child of the terminal stays.
	if _, err := g.proc.SendInput(call(ctx, "pty-eof"), &pb.SendInputRequest{Process: term, Input: &pb.ProcessInput{Input: &pb.ProcessInput_Pty{Pty: []byte(eof)}}}); err != nil {
		t.Fatal(err)
	}
	want(t, ended(t, pty).ExitCode == 0, "terminal child", pty)
	// Signals reach one process. A live sibling is not affected.
	victim, target := g.begin(t, ctx, "victim", "/bin/sh", []string{"-c", "echo ready; exec sleep 30"}, nil)
	data(t, victim, "ready\n")
	signal := func(id string, sig pb.Signal, want codes.Code) {
		t.Helper()
		if _, err := g.proc.SendSignal(call(ctx, id), &pb.SendSignalRequest{Process: target, Signal: sig}); status.Code(err) != want {
			t.Fatalf("SendSignal %s: want %s, got %v", sig, want, err)
		}
	}
	signal("signal-none", pb.Signal_SIGNAL_UNSPECIFIED, codes.Unimplemented)
	signal("signal-kill", pb.Signal_SIGNAL_SIGKILL, codes.OK)
	end := ended(t, victim)
	want(t, !end.Exited && end.ExitCode == refused && end.Status == "signal: killed" && end.GetError() == end.Status, "signaled end", end)
	signal("signal-gone", pb.Signal_SIGNAL_SIGTERM, codes.NotFound)
	if _, err := g.proc.SendInput(call(ctx, "pipe-input"), &pb.SendInputRequest{Process: pipe, Input: input("still alive\n")}); err != nil {
		t.Fatal(err)
	}
	data(t, sibling, "still alive\n")
	// A child that waits for input ends only when release closes its input.
	reader, _ := g.begin(t, ctx, "reader", "/bin/sh", []string{"-c", fmt.Sprintf("echo ready; read -r line; echo done >'%s'", path("reader.done"))}, nil)
	data(t, reader, "ready\n")
	// Three watchers see one change: a stream of one directory, a recursive
	// stream, and a recursive watcher that the probe polls. Each stream ends
	// with its deadline.
	watch, cancelWatch := context.WithTimeout(ctx, streamWait)
	defer cancelWatch()
	stream, err := g.dir.WatchDir(call(watch, "watch-stream"), &fs.WatchDirRequest{Path: check.Root, IncludeEntry: true})
	must(t, err)
	deep, err := g.dir.WatchDir(call(watch, "watch-deep"), &fs.WatchDirRequest{Path: check.Root, Recursive: true, IncludeEntry: true})
	must(t, err)
	watcher, err := g.dir.CreateWatcher(call(ctx, "watcher"), &fs.CreateWatcherRequest{Path: check.Root, Recursive: true, IncludeEntry: true})
	must(t, err)
	want(t, watcher.WatcherId != "", "missing watcher id", watcher)
	// The live watcher has no client stream, so it stays until release.
	live, err := g.dir.CreateWatcher(call(ctx, "watcher-live"), &fs.CreateWatcherRequest{Path: check.Root})
	must(t, err)
	want(t, live.WatcherId != "" && live.WatcherId != watcher.WatcherId, "second watcher", live)
	for name, s := range map[string]fs.Filesystem_WatchDirClient{"stream": stream, "deep": deep} {
		e, err := s.Recv()
		must(t, err)
		want(t, e.GetStart() != nil, "missing watch start", name, e)
	}
	change, _ := g.begin(t, ctx, "changes", "/bin/sh", []string{"-c", fmt.Sprintf("echo hi >'%s'; mkdir '%s'", path(changeOrder[0]), path(changeOrder[1]))}, nil)
	end = ended(t, change)
	want(t, end.Exited && end.ExitCode == 0, "change", end)
	// streamOrder reads a stream until its create events are want, in that
	// order. A write to a new file also reports a write on the directory
	// watch, and an idle stream sends keepalives: the other events do not count.
	streamOrder := func(name string, s fs.Filesystem_WatchDirClient, expected ...string) {
		t.Helper()
		var order []string
		for !slices.Equal(order, expected) {
			e, err := s.Recv()
			must(t, err)
			event := e.GetFilesystem()
			if event.GetType() != fs.EventType_EVENT_TYPE_CREATE {
				continue
			}
			if len(order) == len(expected) || event.GetName() != expected[len(order)] {
				t.Fatalf("%s: create %q, want %v after %v", name, event.GetName(), expected, order)
			}
			want(t, event.GetEntry().GetPath() == path(event.GetName()), "stream entry", event)
			order = append(order, event.GetName())
			t.Log(name, "create", event.GetName())
		}
	}
	// The stream of one directory reports the two entries of the root.
	streamOrder("stream", stream, changeOrder[:streamCreates]...)
	// creates drains the queue of the watcher until its create events are
	// expected, in that order. The helper of this watcher is its own process,
	// so its events come with a delay of their own.
	creates := func(prefix string, expected ...string) {
		t.Helper()
		deadline := time.Now().Add(partialWait)
		var order []string
		for n := 0; !slices.Equal(order, expected); n++ {
			if time.Now().After(deadline) {
				t.Fatalf("polled creates %v, want %v", order, expected)
			}
			polled, err := g.dir.GetWatcherEvents(call(ctx, fmt.Sprintf("%s-%d", prefix, n)), &fs.GetWatcherEventsRequest{WatcherId: watcher.WatcherId})
			must(t, err)
			for _, event := range polled.Events {
				t.Log("poll", event.GetName(), event.GetType())
				if event.GetType() == fs.EventType_EVENT_TYPE_CREATE {
					order = append(order, event.GetName())
				}
			}
			time.Sleep(pollPause)
		}
	}
	creates("events", changeOrder[:streamCreates]...)
	// Each recursive helper adds a watch for the new directory before it
	// reports that directory. The change in the directory comes after each one
	// reported it, so that none can miss the change.
	streamOrder("deep", deep, changeOrder[:streamCreates]...)
	nested, _ := g.begin(t, ctx, "nested", "/bin/sh", []string{"-c", fmt.Sprintf("echo x >'%s'", path(changeOrder[2]))}, nil)
	end = ended(t, nested)
	want(t, end.Exited && end.ExitCode == 0, "nested change", end)
	// The recursive stream and the poll report the entry of the new directory.
	streamOrder("deep", deep, changeOrder[streamCreates:]...)
	creates("nested-events", changeOrder[2])
	if _, err = g.dir.RemoveWatcher(call(ctx, "remove"), &fs.RemoveWatcherRequest{WatcherId: watcher.WatcherId}); err != nil {
		t.Fatal(err)
	}
	if _, err = g.dir.GetWatcherEvents(call(ctx, "removed"), &fs.GetWatcherEventsRequest{WatcherId: watcher.WatcherId}); status.Code(err) != codes.NotFound {
		t.Fatal(err)
	}
	// Transfers T1 to T6. T6 writes to a new destination, so data keeps the bytes of T2.
	read := func(id, name string, offset, length int64) (int64, string) {
		t.Helper()
		request := &tr.RangeReadRequest{Path: path(name), Offset: offset}
		if length > 0 {
			request.Length = &length
		}
		r, err := g.file.ReadFile(call(ctx, id), request)
		must(t, err)
		h, err := r.Recv()
		must(t, err)
		want(t, h.GetHeader() != nil, "missing file header", h)
		var body []byte
		for {
			part, err := r.Recv()
			if err == io.EOF {
				break
			}
			must(t, err)
			want(t, part.GetChunk() != nil, "missing chunk", part)
			body = append(body, part.GetChunk()...)
		}
		t.Logf("read %s size=%d body=%q", id, h.GetHeader().Size, body)
		return h.GetHeader().Size, string(body)
	}
	header := func(name string) *tr.WriteFilesRequest {
		return &tr.WriteFilesRequest{Part: &tr.WriteFilesRequest_Header{Header: &tr.WriteFilesHeader{Path: path(name), Size: int64(len(replacement))}}}
	}
	chunk := func(text string) *tr.WriteFilesRequest {
		return &tr.WriteFilesRequest{Part: &tr.WriteFilesRequest_Chunk{Chunk: []byte(text)}}
	}
	stop := &tr.WriteFilesRequest{Part: &tr.WriteFilesRequest_End{End: &tr.WriteFileEnd{}}}
	batch := func(id string, frames ...*tr.WriteFilesRequest) error {
		t.Helper()
		w, err := g.file.WriteFiles(call(ctx, id))
		must(t, err)
		for _, f := range frames {
			must(t, w.Send(f))
		}
		_, err = w.CloseAndRecv()
		t.Log("write", id, err)
		return err
	}
	size, body := read("t1", "data", 0, 0)
	want(t, size == int64(len(original)) && body == original, "whole read", size, body)
	size, body = read("t1r", "data", rangeOffset, rangeLength)
	want(t, size == int64(len(original)) && body == "cde", "range read", size, body)
	want(t, batch("t2", header("data"), chunk(replacement), stop) == nil, "write")
	size, body = read("t2r", "data", 0, 0)
	want(t, size == int64(len(replacement)) && body == replacement, "read after write", size, body)
	code(t, batch("t3", header("data"), chunk("XY")), codes.InvalidArgument)
	size, body = read("t3r", "data", 0, 0)
	want(t, size == int64(len(replacement)) && body == replacement, "read after partial write", size, body)
	code(t, batch("t4", header("t4a"), chunk(replacement), stop, header("t4b"), chunk(replacement), stop), codes.InvalidArgument)
	compose := func(id, destination string, sources ...string) error {
		t.Helper()
		reply, err := g.file.Compose(call(ctx, id), &tr.ComposeRequest{SourcePaths: sources, Destination: destination})
		t.Log("compose", id, err, reply)
		return err
	}
	if err := compose("t5", path("new"), path("c2"), path("c1")); err != nil {
		t.Fatal(err)
	}
	size, body = read("t5r", "new", 0, 0)
	want(t, size == int64(len(composed)) && body == composed, "composed content", size, body)
	code(t, compose("t6a", path("data"), path("c1"), path("missing")), codes.NotFound)
	if err := compose("t6b", path("joined"), path("alias")); err != nil {
		t.Fatal(err)
	}
	code(t, compose("t6c", path("data"), path("dir")), codes.FailedPrecondition)
	code(t, compose("t6d", path("data")), codes.InvalidArgument)
	size, body = read("t6r", "joined", 0, 0)
	want(t, size == int64(len(original)) && body == original, "composed link", size, body)
}

// setprivChecks proves that the helper runs as the execution user.
func setprivChecks(t *testing.T, ctx context.Context, conn *grpc.ClientConn) {
	g := guest{pb.NewProcessClient(conn), fs.NewFilesystemClient(conn), tr.NewFileTransferClient(conn)}
	who, _ := g.begin(t, ctx, "whoami", "/usr/bin/id", []string{"-u"}, nil)
	out, _, end := collect(t, who)
	want(t, end.ExitCode == 0 && end.Exited && out == strings.TrimSuffix(check.User("setpriv"), ":")+"\n", "helper user", out, end)
}

// lossChecks waits until the driver cuts the transport, then reads the loss.
func lossChecks(t *testing.T, ctx context.Context, conn *grpc.ClientConn) {
	g := guest{pb.NewProcessClient(conn), fs.NewFilesystemClient(conn), tr.NewFileTransferClient(conn)}
	live, _ := g.begin(t, ctx, "reader", "/bin/sh", []string{"-c", fmt.Sprintf("echo ready; read -r line; echo done >'%s'", path("reader.done"))}, nil)
	data(t, live, "ready\n")
	wait(t)
	_, err := live.Recv()
	want(t, status.Code(err) == codes.Unavailable && status.Convert(err).Message() == "guest attachment lost", "attachment", err)
	t.Log("attachment lost", err)
}
