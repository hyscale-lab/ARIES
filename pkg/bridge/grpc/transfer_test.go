package grpc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"

	"github.com/hyscale-lab/aries/internal/guestfs"
	fs "github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/filesystem"
	pb "github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/transfer"
	"github.com/hyscale-lab/aries/pkg/bridge/target"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func transferBridge(t *testing.T, home string) (pb.FileTransferClient, *target.Borrowed) {
	m, g, ep := fileEndpoint(t, &filesystemBackend{home: home, run: guestfs.Run})
	t.Cleanup(func() { stop(t, m) })
	return pb.NewFileTransferClient(dialConnection(t, ep)), g
}

func TestTransferUnavailableHome(t *testing.T) {
	var calls atomic.Int32
	m, _, ep := fileEndpoint(t, &filesystemBackend{run: func(in io.Reader, out io.Writer) error {
		calls.Add(1)
		return guestfs.Run(in, out)
	}})
	defer stop(t, m)
	c := pb.NewFileTransferClient(dialConnection(t, ep))
	sendBatch(t, t.Context(), c, codes.Unimplemented, header("relative", 0), endFile())
	if calls.Load() != 0 {
		t.Fatal("dispatched an unsupported request")
	}
}

func TestTransferLostReply(t *testing.T) {
	home := t.TempDir()
	m, _, ep := fileEndpoint(t, &filesystemBackend{home: home, run: func(in io.Reader, out io.Writer) error {
		if err := guestfs.Run(in, out); err != nil {
			return err
		}
		return io.ErrUnexpectedEOF
	}})
	defer expectTransferReleaseFailure(t, m)
	c := pb.NewFileTransferClient(dialConnection(t, ep))
	const value = "committed"
	w, err := c.WriteFiles(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, frame := range []*pb.WriteFilesRequest{header("data", int64(len(value))), chunk(value), endFile()} {
		if err := w.Send(frame); err != nil {
			t.Fatal(err)
		}
	}
	_, err = w.CloseAndRecv()
	if status.Code(err) != codes.Unavailable || status.Convert(err).Message() != "publication confirmed; guest exit not confirmed" {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(home + "/data"); err != nil || string(data) != value {
		t.Fatal(data, err)
	}
}

func expectTransferReleaseFailure(t *testing.T, m *Manager) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), defaultBridgeCleanup)
	defer cancel()
	if err := m.Stop(ctx); err == nil || !strings.Contains(err.Error(), "guest release not confirmed") {
		t.Fatalf("expected unconfirmed release, got %v", err)
	}
}

func TestTransferLoss(t *testing.T) {
	for _, loss := range []string{"commit", "cancel", "missing disposal", "truncated disposal"} {
		t.Run(loss, func(t *testing.T) {
			ready := make(chan struct{})
			m, _, ep := fileEndpoint(t, &filesystemBackend{home: t.TempDir(), run: func(in io.Reader, out io.Writer) error {
				var req guestfs.Request
				reader := bufio.NewReader(iotest.OneByteReader(in))
				if err := guestfs.ReadFrame(reader, &req); err != nil {
					return err
				}
				if err := json.NewEncoder(out).Encode(guestfs.Reply{Ready: true}); err != nil {
					return err
				}
				close(ready)
				_ = guestfs.ReadFrame(reader, &req)
				if loss == "truncated disposal" {
					_, err := io.WriteString(out, `{"Disposed":true}`)
					return err
				}
				if loss == "missing disposal" {
					return nil
				}
				return io.ErrUnexpectedEOF
			}})
			defer expectTransferReleaseFailure(t, m)
			ctx, cancel := context.WithTimeout(t.Context(), defaultBridgeCleanup)
			defer cancel()
			w, err := pb.NewFileTransferClient(dialConnection(t, ep)).WriteFiles(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if err := w.Send(header("data", 0)); err != nil {
				t.Fatal(err)
			}
			select {
			case <-ready:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			code := codes.Unavailable
			if loss == "commit" {
				if err := w.Send(endFile()); err != nil {
					t.Fatal(err)
				}
			} else {
				cancel()
				code = codes.Canceled
			}
			if _, err := w.CloseAndRecv(); status.Code(err) != code {
				t.Fatal(err)
			}
		})
	}
}

func TestTransferPartialDelivery(t *testing.T) {
	for _, loss := range []string{"before input", "before newline", "cancel before newline", "pending stage"} {
		t.Run(loss, func(t *testing.T) {
			home := t.TempDir()
			headerBytes, err := json.Marshal(guestfs.Request{Operation: "WriteFiles", Path: home + "/data"})
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), defaultBridgeCleanup)
			defer cancel()
			decoded := make(chan guestfs.Request, 1)
			m, _, ep := fileEndpoint(t, &filesystemBackend{home: home, run: func(in io.Reader, out io.Writer) error {
				if loss == "before input" {
					return io.ErrUnexpectedEOF
				}
				if loss != "pending stage" {
					// Leave the encoder's newline in the pipe after decoding the full object.
					in = io.LimitReader(in, int64(len(headerBytes)))
				}
				var req guestfs.Request
				if err := json.NewDecoder(in).Decode(&req); err != nil {
					return err
				}
				decoded <- req
				switch loss {
				case "cancel before newline":
					<-ctx.Done()
				case "pending stage":
					// Acknowledge the header but read no bytes of the next frame.
					return json.NewEncoder(out).Encode(guestfs.Reply{Ready: true})
				}
				return io.ErrUnexpectedEOF
			}})
			if loss == "before input" {
				defer stop(t, m)
			} else {
				defer expectTransferReleaseFailure(t, m)
			}
			w, err := pb.NewFileTransferClient(dialConnection(t, ep)).WriteFiles(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if err := w.Send(header("data", 0)); err != nil {
				t.Fatal(err)
			}
			if loss != "before input" {
				select {
				case req := <-decoded:
					if req.Path != home+"/data" || req.Operation != "WriteFiles" {
						t.Fatal(req)
					}
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
			}
			code := codes.Unavailable
			switch loss {
			case "cancel before newline":
				cancel()
				code = codes.Canceled
			case "pending stage":
				if err := w.Send(endFile()); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := w.CloseAndRecv(); status.Code(err) != code {
				t.Fatalf("want %v, got %v", code, err)
			}
		})
	}
}

func TestTransferCancelAfterCommit(t *testing.T) {
	home := t.TempDir()
	c, _ := transferBridge(t, home)
	cancelAfterCommit(t, home, c)
}

type splitPublication struct{ io.Writer }

func (w splitPublication) Write(p []byte) (int, error) {
	if !bytes.Contains(p, []byte(`"Entry":`)) || !bytes.HasSuffix(p, []byte("\n")) {
		return w.Writer.Write(p)
	}
	n, err := w.Writer.Write(p[:len(p)-1])
	if err != nil {
		return n, err
	}
	m, err := w.Writer.Write(p[n:])
	return n + m, err
}

func TestTransferSplitFrame(t *testing.T) {
	for _, direction := range []string{"request", "reply"} {
		t.Run(direction, func(t *testing.T) {
			home := t.TempDir()
			m, _, ep := fileEndpoint(t, &filesystemBackend{home: home, run: func(in io.Reader, out io.Writer) error {
				if direction == "request" {
					in = iotest.OneByteReader(in)
				} else {
					out = splitPublication{out}
				}
				return guestfs.Run(in, out)
			}})
			defer stop(t, m)
			cancelAfterCommit(t, home, pb.NewFileTransferClient(dialConnection(t, ep)))
		})
	}
}

func TestTransferTruncatedDisposal(t *testing.T) {
	m, _, ep := fileEndpoint(t, &filesystemBackend{home: t.TempDir(), run: func(in io.Reader, out io.Writer) error {
		if _, err := bufio.NewReader(in).ReadBytes('\n'); err != nil {
			return err
		}
		_, err := io.WriteString(out, `{"Disposed":true}`)
		return err
	}})
	defer expectTransferReleaseFailure(t, m)
	c := pb.NewFileTransferClient(dialConnection(t, ep))
	sendBatch(t, t.Context(), c, codes.Unavailable, header("data", 0))
}

func cancelAfterCommit(t *testing.T, home string, c pb.FileTransferClient) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	w, err := c.WriteFiles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	const value = "committed"
	for _, f := range []*pb.WriteFilesRequest{header("data", int64(len(value))), chunk(value), endFile(), header("next", 0)} {
		if err := w.Send(f); err != nil {
			t.Fatal(err)
		}
	}
	const published = 1
	waitFiles(t, home, published+1)
	cancel()
	if _, err := w.CloseAndRecv(); status.Code(err) != codes.Canceled {
		t.Fatal(err)
	}
	waitFiles(t, home, published)
	checkRange(t, t.Context(), c, &pb.RangeReadRequest{Path: "data"}, int64(len(value)), value, codes.OK)
}

func TestTransferClientReplyLost(t *testing.T) {
	home := t.TempDir()
	exit := make(chan error, 1)
	m, _, ep := fileEndpoint(t, &filesystemBackend{home: home, run: func(in io.Reader, out io.Writer) error {
		err := guestfs.Run(in, out)
		exit <- err
		return err
	}})
	defer stop(t, m)
	ctx, cancel := context.WithTimeout(t.Context(), defaultBridgeCleanup)
	defer cancel()
	w, err := pb.NewFileTransferClient(dialConnection(t, ep)).WriteFiles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []*pb.WriteFilesRequest{header("out", 0), endFile()} {
		if err := w.Send(f); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.CloseSend(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-exit:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	// Discard the response after the helper exited. The publication still stands.
	cancel()
	if _, err := os.Stat(home + "/out"); err != nil {
		t.Fatal(err)
	}
}

func header(name string, size int64) *pb.WriteFilesRequest {
	return &pb.WriteFilesRequest{Part: &pb.WriteFilesRequest_Header{Header: &pb.WriteFilesHeader{Path: name, Size: size}}}
}

func chunk(data string) *pb.WriteFilesRequest {
	return &pb.WriteFilesRequest{Part: &pb.WriteFilesRequest_Chunk{Chunk: []byte(data)}}
}

func endFile() *pb.WriteFilesRequest {
	return &pb.WriteFilesRequest{Part: &pb.WriteFilesRequest_End{End: &pb.WriteFileEnd{}}}
}

func sendBatch(t *testing.T, ctx context.Context, c pb.FileTransferClient, code codes.Code, frames ...*pb.WriteFilesRequest) *pb.WriteFilesResponse {
	t.Helper()
	w, err := c.WriteFiles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range frames {
		if err := w.Send(f); err == io.EOF {
			break
		} else if err != nil {
			t.Fatal(err)
		}
	}
	reply, err := w.CloseAndRecv()
	if status.Code(err) != code {
		t.Fatalf("write: %v, want %v", err, code)
	}
	return reply
}

func TestTransferLargeFrames(t *testing.T) {
	c, _ := transferBridge(t, t.TempDir())
	data := strings.Repeat("x", chunkBytes) + "tail"
	size := int64(len(data))
	sendBatch(t, t.Context(), c, codes.OK, header("data", size), chunk(data), endFile())
	checkRange(t, t.Context(), c, &pb.RangeReadRequest{Path: "data"}, size, data, codes.OK)
}

func TestTransferWrite(t *testing.T) {
	home := t.TempDir()
	c, _ := transferBridge(t, home)
	ctx := t.Context()
	const data = "abcdef"
	const size = int64(len(data))
	const mode = 0o640
	first := header("tree/data", size)
	first.GetHeader().Metadata = map[string]string{"sample": "first"}
	reply := sendBatch(t, ctx, c, codes.OK, first, chunk("abc"), chunk("def"), endFile(), header("empty", 0), endFile())
	if len(reply.Entries) != 2 || reply.Entries[0].Metadata["sample"] != "first" || reply.Entries[1].Name != "empty" {
		t.Fatal(reply)
	}
	checkRange(t, ctx, c, &pb.RangeReadRequest{Path: "empty"}, 0, "", codes.OK)
	path := home + "/tree/data"
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(path, home+"/alias"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("tree/data", home+"/link"); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	old, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	const replacement = "XYZ"
	sendBatch(t, ctx, c, codes.InvalidArgument, header("link", int64(len(replacement))), chunk(replacement), endFile(), header("alias", 0), endFile())
	now, err := os.Stat(path)
	if err != nil || now.Mode().Perm() != mode || os.SameFile(old, now) {
		t.Fatal(now, err)
	}
	if got, err := os.Readlink(home + "/link"); err != nil || got != "tree/data" {
		t.Fatal(got, err)
	}
	if got, err := io.ReadAll(f); err != nil || string(got) != data {
		t.Fatal(string(got), err)
	}
	alias := checkRange(t, ctx, c, &pb.RangeReadRequest{Path: "alias"}, size, data, codes.OK)
	link := checkRange(t, ctx, c, &pb.RangeReadRequest{Path: "link"}, int64(len(replacement)), replacement, codes.OK)
	if alias.Entry.Metadata["sample"] != "first" || len(link.Entry.Metadata) != 0 {
		t.Fatal(alias, link)
	}
	sendBatch(t, ctx, c, codes.InvalidArgument, header("tree/data", 0), endFile(), header("link", 0), endFile())
	if err := os.Symlink("absent", home+"/bad"); err != nil {
		t.Fatal(err)
	}
	sendBatch(t, ctx, c, codes.FailedPrecondition, header("bad", 0), endFile())
	sendBatch(t, ctx, c, codes.FailedPrecondition, header("tree", 0), endFile())
	sendBatch(t, ctx, c, codes.Unimplemented, header("/proc/version", 0), endFile())
}

func TestTransferVirtual(t *testing.T) {
	home := t.TempDir()
	c, _ := transferBridge(t, home)
	if err := os.Symlink("/proc/version", home+"/version"); err != nil {
		t.Fatal(err)
	}
	_, err := c.Compose(t.Context(), &pb.ComposeRequest{SourcePaths: []string{"version"}, Destination: "new/data"})
	st := status.Convert(err)
	if st.Code() != codes.Unimplemented || len(st.Details()) != 1 {
		t.Fatal(err)
	}
	d, ok := st.Details()[0].(*errdetails.ErrorInfo)
	if !ok || d.Reason != "UNSUPPORTED" || d.Metadata["mode"] != "virtual-file" || d.Metadata["operation"] != "Compose" || d.Metadata["backend"] != "docker" {
		t.Fatal(d)
	}
	if _, err := os.Stat(home + "/new"); !os.IsNotExist(err) {
		t.Fatal("destination parent created:", err)
	}
}

func TestTransferCgroup(t *testing.T) {
	const file = "/sys/fs/cgroup/cgroup.procs"
	f, err := os.Open(file)
	if err != nil {
		t.Skip("no readable cgroup fixture:", err)
	}
	f.Close()
	home := t.TempDir()
	c, _ := transferBridge(t, home)
	ctx := t.Context()
	checkRange(t, ctx, c, &pb.RangeReadRequest{Path: file}, 0, "", codes.Unimplemented)
	_, err = c.Compose(ctx, &pb.ComposeRequest{SourcePaths: []string{file}, Destination: "sub/out"})
	if status.Code(err) != codes.Unimplemented {
		t.Fatal(err)
	}
	if _, err := os.Stat(home + "/sub"); !os.IsNotExist(err) {
		t.Fatal("created destination parent", err)
	}
}

func TestTransferMalformed(t *testing.T) {
	home := t.TempDir()
	c, _ := transferBridge(t, home)
	const name = "data"
	const size = int64(len("abcdef"))
	h := header(name, size)
	for _, frames := range [][]*pb.WriteFilesRequest{
		nil, {{}}, {chunk("bytes")}, {endFile()}, {header(name, -1)}, {h, chunk("XY")}, {h, chunk("XY"), endFile()}, {h, h}, {h, chunk("excess!")},
	} {
		sendBatch(t, t.Context(), c, codes.InvalidArgument, frames...)
	}
	const maxKey = 246
	const budget = 4096
	for _, m := range []map[string]string{{"": "value"}, {"x": "\n"}, {"é": "text"}, {strings.Repeat("x", maxKey+1): ""}, {"x": strings.Repeat("v", budget)}} {
		f := header(name, 0)
		f.GetHeader().Metadata = m
		sendBatch(t, t.Context(), c, codes.InvalidArgument, f, endFile())
	}
	if files, err := os.ReadDir(home); err != nil || len(files) != 0 {
		t.Fatal(files, err)
	}
}

func waitFiles(t *testing.T, home string, count int) {
	t.Helper()
	deadline := time.Now().Add(defaultBridgeCleanup)
	for {
		files, err := os.ReadDir(home)
		if err != nil || time.Now().After(deadline) {
			t.Fatal(files, err)
		}
		if len(files) == count {
			return
		}
		time.Sleep(time.Millisecond)
	}
}

func TestTransferCancel(t *testing.T) {
	home := t.TempDir()
	c, g := transferBridge(t, home)
	const old = "abcdef"
	const size = int64(len(old))
	sendBatch(t, t.Context(), c, codes.OK, header("data", size), chunk(old), endFile())
	for _, revoke := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		w, err := c.WriteFiles(ctx)
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		for _, f := range []*pb.WriteFilesRequest{header("data", size), chunk("XY")} {
			if err := w.Send(f); err != nil {
				cancel()
				t.Fatal(err)
			}
		}
		const published = 1
		waitFiles(t, home, published+1)
		checkRange(t, ctx, c, &pb.RangeReadRequest{Path: "data"}, size, old, codes.OK)
		if revoke {
			g.Revoke()
		} else {
			cancel()
		}
		waitFiles(t, home, published)
		_, err = w.CloseAndRecv()
		cancel()
		if status.Code(err) != codes.Canceled {
			t.Fatal(err)
		}
		if data, err := os.ReadFile(home + "/data"); err != nil || string(data) != old {
			t.Fatal(data, err)
		}
	}
}

func TestTransferCompose(t *testing.T) {
	home := t.TempDir()
	c, _ := transferBridge(t, home)
	ctx := t.Context()
	const mode = 0o640
	for name, value := range map[string]string{"c1": "A", "c2": "BC", "out": "old"} {
		if err := os.WriteFile(home+"/"+name, []byte(value), mode); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Link(home+"/out", home+"/alias"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("out", home+"/link"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		sources []string
		code    codes.Code
	}{
		{nil, codes.InvalidArgument}, {[]string{"c1", "missing"}, codes.NotFound}, {[]string{"alias"}, codes.InvalidArgument},
		{[]string{"link"}, codes.InvalidArgument}, {[]string{"~"}, codes.FailedPrecondition}, {[]string{"/proc/version"}, codes.Unimplemented},
	} {
		_, err := c.Compose(ctx, &pb.ComposeRequest{SourcePaths: tc.sources, Destination: "out"})
		if status.Code(err) != tc.code {
			t.Fatalf("%v: %v, want %v", tc.sources, err, tc.code)
		}
		for name, value := range map[string]string{"out": "old", "c1": "A"} {
			if data, err := os.ReadFile(home + "/" + name); err != nil || string(data) != value {
				t.Fatal(data, err)
			}
		}
	}
	reply, err := c.Compose(ctx, &pb.ComposeRequest{SourcePaths: []string{"c2", "c1"}, Destination: "out"})
	if err != nil || reply.Entry.Name != "out" || len(reply.Entry.Metadata) != 0 {
		t.Fatal(reply, err)
	}
	const result = "BCA"
	checkRange(t, ctx, c, &pb.RangeReadRequest{Path: "out"}, int64(len(result)), result, codes.OK)
	for _, name := range []string{"c1", "c2"} {
		checkRange(t, ctx, c, &pb.RangeReadRequest{Path: name}, 0, "", codes.NotFound)
	}
}

func TestTransferComposeLinks(t *testing.T) {
	home := t.TempDir()
	c, _ := transferBridge(t, home)
	ctx := t.Context()
	const data = "A"
	sendBatch(t, ctx, c, codes.OK, header("source", int64(len(data))), chunk(data), endFile())
	if err := os.Symlink("source", home+"/link"); err != nil {
		t.Fatal(err)
	}
	_, err := c.Compose(ctx, &pb.ComposeRequest{SourcePaths: []string{"source", "link", "source"}, Destination: "out"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(home + "/link"); !os.IsNotExist(err) {
		t.Fatal("source link remains:", err)
	}
	const want = data + data + data
	checkRange(t, ctx, c, &pb.RangeReadRequest{Path: "out"}, int64(len(want)), want, codes.OK)
}

func TestTransferLateAlias(t *testing.T) {
	home := t.TempDir()
	c, _ := transferBridge(t, home)
	w, err := c.WriteFiles(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []*pb.WriteFilesRequest{header("first", 0), endFile(), header("second", 0)} {
		if err := w.Send(f); err != nil {
			t.Fatal(err)
		}
	}
	const firstAndStage = 2
	waitFiles(t, home, firstAndStage)
	if err := os.Link(home+"/first", home+"/second"); err != nil {
		t.Fatal(err)
	}
	if err := w.Send(endFile()); err != nil {
		t.Fatal(err)
	}
	if _, err := w.CloseAndRecv(); status.Code(err) != codes.InvalidArgument {
		t.Fatal(err)
	}
}

func TestTransferReplacedStage(t *testing.T) {
	const mode = 0o600
	for _, action := range []string{"commit", "cancel"} {
		t.Run(action, func(t *testing.T) {
			home := t.TempDir()
			m, _, ep := fileEndpoint(t, &filesystemBackend{home: home, run: guestfs.Run})
			ctx, cancel := context.WithTimeout(t.Context(), defaultBridgeCleanup)
			defer cancel()
			w, err := pb.NewFileTransferClient(dialConnection(t, ep)).WriteFiles(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if err := w.Send(header("out", 0)); err != nil {
				t.Fatal(err)
			}
			const staged = 1
			waitFiles(t, home, staged)
			files, err := os.ReadDir(home)
			if err != nil {
				t.Fatal(err)
			}
			name := home + "/" + files[0].Name()
			if err := os.Rename(name, home+"/moved"); err != nil {
				t.Fatal(err)
			}
			const replacement = "unrelated"
			if err := os.WriteFile(name, []byte(replacement), mode); err != nil {
				t.Fatal(err)
			}
			code := codes.Aborted
			if action == "cancel" {
				cancel()
				code = codes.Canceled
			} else if err := w.Send(endFile()); err != nil {
				t.Fatal(err)
			}
			if _, err := w.CloseAndRecv(); status.Code(err) != code {
				t.Errorf("want %v, got %v", code, err)
			}
			expectTransferReleaseFailure(t, m)
			if got, err := os.ReadFile(name); err != nil || string(got) != replacement {
				t.Fatal("replacement lost", got, err)
			}
			if _, err := os.Lstat(home + "/out"); !os.IsNotExist(err) {
				t.Fatal("destination published", err)
			}
		})
	}
}

func TestTransferChangedDestination(t *testing.T) {
	const mode = 0o600
	for _, change := range []string{"late link", "dangling", "regular", "retarget", "replace target"} {
		t.Run(change, func(t *testing.T) {
			home := t.TempDir()
			c, _ := transferBridge(t, home)
			out := home + "/out"
			for _, name := range []string{"a", "b"} {
				if err := os.WriteFile(home+"/"+name, []byte(name), mode); err != nil {
					t.Fatal(err)
				}
			}
			if change == "retarget" || change == "replace target" {
				if err := os.Symlink("a", out); err != nil {
					t.Fatal(err)
				}
			}
			if change == "regular" {
				if err := os.Link(home+"/a", out); err != nil {
					t.Fatal(err)
				}
			}
			files, err := os.ReadDir(home)
			if err != nil {
				t.Fatal(err)
			}
			w, err := c.WriteFiles(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if err := w.Send(header("out", 0)); err != nil {
				t.Fatal(err)
			}
			waitFiles(t, home, len(files)+1)
			code := codes.Aborted
			wantLink := "b"
			switch change {
			case "retarget", "regular":
				if err := os.Rename(out, home+"/old"); err != nil {
					t.Fatal(err)
				}
			case "replace target":
				if err := os.Rename(home+"/a", home+"/old"); err != nil {
					t.Fatal(err)
				}
				wantLink = "a"
			case "dangling":
				code = codes.FailedPrecondition
				wantLink = "missing"
			}
			switch change {
			case "regular":
				err = os.Link(home+"/b", out)
			case "replace target":
				err = os.Link(home+"/b", home+"/a")
			default:
				err = os.Symlink(wantLink, out)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := w.Send(endFile()); err != nil {
				t.Fatal(err)
			}
			if _, err := w.CloseAndRecv(); status.Code(err) != code {
				t.Errorf("want %v, got %v", code, err)
			}
			if change != "regular" {
				if name, err := os.Readlink(out); err != nil || name != wantLink {
					t.Fatal(name, err)
				}
			}
			for _, name := range []string{"a", "b", "out"} {
				if name == "out" && change == "dangling" {
					continue
				}
				want := "b"
				if name == "a" && change != "replace target" {
					want = "a"
				}
				if got, err := os.ReadFile(home + "/" + name); err != nil || string(got) != want {
					t.Fatal(name, string(got), err)
				}
			}
		})
	}
}

func checkRange(t *testing.T, ctx context.Context, c pb.FileTransferClient, req *pb.RangeReadRequest, size int64, want string, code codes.Code) *pb.RangeReadHeader {
	t.Helper()
	stream, err := c.ReadFile(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	first, err := stream.Recv()
	if status.Code(err) != code {
		t.Fatalf("%v: %v, want %v", req, err, code)
	}
	if err != nil {
		return nil
	}
	if h := first.GetHeader(); h == nil || h.Size != size || h.Entry == nil {
		t.Fatal(first)
	}
	for {
		frame, err := stream.Recv()
		if err == io.EOF && want == "" {
			return first.GetHeader()
		}
		data := frame.GetChunk()
		if err != nil || len(data) == 0 || len(data) > chunkBytes || len(data) > len(want) || string(data) != want[:len(data)] {
			t.Fatalf("bad chunk: %d bytes, %v", len(data), err)
		}
		want = want[len(data):]
	}
}

func TestTransferRead(t *testing.T) {
	const data = "abcdef"
	const size = int64(len(data))
	const mode = 0o640
	home := t.TempDir()
	c, _ := transferBridge(t, home)
	if err := os.WriteFile(home+"/data", []byte(data), mode); err != nil {
		t.Fatal(err)
	}
	zero, negative, part, large := int64(0), int64(-1), int64(len("abc")), int64(math.MaxInt64)
	for _, tc := range []struct {
		path   string
		offset int64
		length *int64
		want   string
		code   codes.Code
	}{
		{"data", 0, nil, data, codes.OK}, {"data", 0, &part, "abc", codes.OK}, {"~/data", size - part - 1, &part, "cde", codes.OK},
		{"data", part, &large, "def", codes.OK}, {"data", 0, &zero, "", codes.OK}, {"data", size, nil, "", codes.OK},
		{"data", size, &zero, "", codes.OK}, {"data", size, &part, "", codes.OutOfRange}, {"data", large, nil, "", codes.OutOfRange},
		{"data", negative, nil, "", codes.InvalidArgument}, {"data", 0, &negative, "", codes.InvalidArgument},
		{"missing", 0, nil, "", codes.NotFound}, {"~", 0, nil, "", codes.FailedPrecondition}, {"/proc/version", 0, nil, "", codes.Unimplemented},
	} {
		checkRange(t, t.Context(), c, &pb.RangeReadRequest{Path: tc.path, Offset: tc.offset, Length: tc.length}, size, tc.want, tc.code)
	}
}

func TestTransferReadRecordsDigest(t *testing.T) {
	home := t.TempDir()
	const content = "read digest fixture"
	if err := os.WriteFile(home+"/data", []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	m, _, ep := fileEndpoint(t, &filesystemBackend{home: home, run: guestfs.Run})
	defer stop(t, m)
	c := pb.NewFileTransferClient(dialConnection(t, ep))
	checkRange(t, t.Context(), c, &pb.RangeReadRequest{Path: "data"}, int64(len(content)), content, codes.OK)
	stop(t, m)
	files := fileRecords(t, readToolCalls(t, ep.LogPaths[0]), "ReadFile")
	if len(files) != 1 {
		t.Fatal(files)
	}
	if files[0]["path"] != home+"/data" || files[0]["bytes"] != float64(len(content)) || files[0]["sha256"] != sha256Hex(t, []byte(content)) {
		t.Fatal(files[0])
	}
	rawBytes, err := os.ReadFile(ep.LogPaths[1])
	if err != nil {
		t.Fatal(err)
	}
	raw := decodeRawGRPCRecords(t, rawBytes)
	if len(raw) != 1 {
		t.Fatal(raw)
	}
	if raw[0]["path"] != home+"/data" || raw[0]["bytes"] != strconv.Itoa(len(content)) || raw[0]["sha256"] != sha256Hex(t, []byte(content)) {
		t.Fatal(raw[0])
	}
}

func TestTransferWriteRecordsFiles(t *testing.T) {
	home := t.TempDir()
	m, _, ep := fileEndpoint(t, &filesystemBackend{home: home, run: guestfs.Run})
	defer stop(t, m)
	c := pb.NewFileTransferClient(dialConnection(t, ep))
	const first, second = "first", "second"
	reply := sendBatch(t, t.Context(), c, codes.OK,
		header("a", int64(len(first))), chunk(first), endFile(),
		header("b", int64(len(second))), chunk(second), endFile())
	if len(reply.Entries) != 2 {
		t.Fatal(reply)
	}
	stop(t, m)
	files := fileRecords(t, readToolCalls(t, ep.LogPaths[0]), "WriteFiles")
	if len(files) != 2 {
		t.Fatal(files)
	}
	if files[0]["path"] != home+"/a" || files[0]["bytes"] != float64(len(first)) || files[0]["sha256"] != sha256Hex(t, []byte(first)) {
		t.Fatal(files[0])
	}
	if files[1]["path"] != home+"/b" || files[1]["bytes"] != float64(len(second)) || files[1]["sha256"] != sha256Hex(t, []byte(second)) {
		t.Fatal(files[1])
	}
	rawBytes, err := os.ReadFile(ep.LogPaths[1])
	if err != nil {
		t.Fatal(err)
	}
	raw := decodeRawGRPCRecords(t, rawBytes)
	if len(raw) != 1 {
		t.Fatal(raw)
	}
	entry := raw[0]
	if entry["files"] != "2" ||
		entry["files.0.path"] != home+"/a" || entry["files.0.bytes"] != strconv.Itoa(len(first)) || entry["files.0.sha256"] != sha256Hex(t, []byte(first)) ||
		entry["files.1.path"] != home+"/b" || entry["files.1.bytes"] != strconv.Itoa(len(second)) || entry["files.1.sha256"] != sha256Hex(t, []byte(second)) {
		t.Fatal(entry)
	}
}

func TestTransferComposeRecordsDestination(t *testing.T) {
	home := t.TempDir()
	const mode = 0o600
	for name, content := range map[string]string{"c1": "A", "c2": "BC"} {
		if err := os.WriteFile(home+"/"+name, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
	m, _, ep := fileEndpoint(t, &filesystemBackend{home: home, run: guestfs.Run})
	defer stop(t, m)
	c := pb.NewFileTransferClient(dialConnection(t, ep))
	if _, err := c.Compose(t.Context(), &pb.ComposeRequest{SourcePaths: []string{"c1", "c2"}, Destination: "out"}); err != nil {
		t.Fatal(err)
	}
	stop(t, m)
	files := fileRecords(t, readToolCalls(t, ep.LogPaths[0]), "Compose")
	if len(files) != 1 {
		t.Fatal(files)
	}
	const result = "ABC"
	if files[0]["path"] != home+"/out" || files[0]["bytes"] != float64(len(result)) || files[0]["sha256"] != sha256Hex(t, []byte(result)) {
		t.Fatal(files[0])
	}
}

func TestTransferReadCanceledRecordsBytes(t *testing.T) {
	home := t.TempDir()
	m, _, ep := fileEndpoint(t, &filesystemBackend{home: home, run: func(in io.Reader, out io.Writer) error {
		decoder := json.NewDecoder(in)
		var req guestfs.Request
		if err := decoder.Decode(&req); err != nil {
			return err
		}
		encoder := json.NewEncoder(out)
		if err := encoder.Encode(guestfs.Reply{Entry: &fs.EntryInfo{Name: "data", Path: home + "/data", Size: 1 << 20}}); err != nil {
			return err
		}
		if err := encoder.Encode(guestfs.Reply{Chunk: []byte("abcdef")}); err != nil {
			return err
		}
		_, _ = io.Copy(io.Discard, in)
		return nil
	}})
	defer stop(t, m)
	c := pb.NewFileTransferClient(dialConnection(t, ep))
	ctx, cancel := context.WithCancel(t.Context())
	stream, err := c.ReadFile(ctx, &pb.RangeReadRequest{Path: "data"})
	if err != nil {
		t.Fatal(err)
	}
	if first, err := stream.Recv(); err != nil || first.GetHeader() == nil {
		t.Fatal(first, err)
	}
	if frame, err := stream.Recv(); err != nil || string(frame.GetChunk()) != "abcdef" {
		t.Fatal(frame, err)
	}
	cancel()
	for {
		if _, err := stream.Recv(); err != nil {
			break
		}
	}
	stop(t, m)
	records := readToolCalls(t, ep.LogPaths[0])
	files := fileRecords(t, records, "ReadFile")
	if len(files) != 1 || files[0]["path"] != home+"/data" || files[0]["bytes"] != float64(len("abcdef")) {
		t.Fatal(files)
	}
	if _, ok := files[0]["sha256"]; ok {
		t.Fatal("a canceled read records a digest", files[0])
	}
	for _, record := range records {
		if record["operation_class"] == "ReadFile" && record["status"] != "canceled" {
			t.Fatal(record)
		}
	}
}

func TestTransferWriteCountsAcknowledgedBytes(t *testing.T) {
	home := t.TempDir()
	m, _, ep := fileEndpoint(t, &filesystemBackend{home: home, run: func(in io.Reader, out io.Writer) error {
		decoder := json.NewDecoder(in)
		encoder := json.NewEncoder(out)
		var req guestfs.Request
		if err := decoder.Decode(&req); err != nil { // header
			return err
		}
		if err := encoder.Encode(guestfs.Reply{Ready: true}); err != nil {
			return err
		}
		if err := decoder.Decode(&req); err != nil { // chunk 1
			return err
		}
		if err := encoder.Encode(guestfs.Reply{Ready: true}); err != nil {
			return err
		}
		return io.ErrUnexpectedEOF // the helper dies before chunk 2
	}})
	c := pb.NewFileTransferClient(dialConnection(t, ep))
	w, err := c.WriteFiles(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, frame := range []*pb.WriteFilesRequest{header("data", 6), chunk("abc"), chunk("def")} {
		if err := w.Send(frame); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := w.CloseAndRecv(); status.Code(err) != codes.Unavailable {
		t.Fatal(err)
	}
	expectTransferReleaseFailure(t, m)
	files := fileRecords(t, readToolCalls(t, ep.LogPaths[0]), "WriteFiles")
	if len(files) != 1 || files[0]["path"] != home+"/data" || files[0]["bytes"] != float64(len("abc")) {
		t.Fatal(files)
	}
	if _, ok := files[0]["sha256"]; ok {
		t.Fatal("a failed write records a digest", files[0])
	}
}

func TestTransferComposeFailureRecordsPath(t *testing.T) {
	home := t.TempDir()
	m, _, ep := fileEndpoint(t, &filesystemBackend{home: home, run: guestfs.Run})
	defer stop(t, m)
	c := pb.NewFileTransferClient(dialConnection(t, ep))
	if _, err := c.Compose(t.Context(), &pb.ComposeRequest{SourcePaths: []string{"missing"}, Destination: "out"}); status.Code(err) != codes.NotFound {
		t.Fatal(err)
	}
	stop(t, m)
	files := fileRecords(t, readToolCalls(t, ep.LogPaths[0]), "Compose")
	if len(files) != 1 || files[0]["path"] != home+"/out" {
		t.Fatal(files)
	}
	if b, ok := files[0]["bytes"].(float64); !ok || b != 0 {
		t.Fatal(files)
	}
	if _, ok := files[0]["sha256"]; ok {
		t.Fatal("a failed compose records a digest", files[0])
	}
}

func TestTransferReadRangeRecordsDigest(t *testing.T) {
	home := t.TempDir()
	const first, second = "abcdef", "ghijkl"
	if err := os.WriteFile(home+"/data", []byte(first+second), 0o600); err != nil {
		t.Fatal(err)
	}
	m, _, ep := fileEndpoint(t, &filesystemBackend{home: home, run: guestfs.Run})
	defer stop(t, m)
	c := pb.NewFileTransferClient(dialConnection(t, ep))
	length := int64(len(first))
	checkRange(t, t.Context(), c, &pb.RangeReadRequest{Path: "data", Offset: length, Length: &length}, int64(len(first)+len(second)), second, codes.OK)
	stop(t, m)
	files := fileRecords(t, readToolCalls(t, ep.LogPaths[0]), "ReadFile")
	if len(files) != 1 {
		t.Fatal(files)
	}
	if files[0]["bytes"] != float64(len(second)) || files[0]["sha256"] != sha256Hex(t, []byte(second)) {
		t.Fatal(files[0])
	}
}

func TestTransferMarkerNotInLogs(t *testing.T) {
	const marker = "UNIQUE-MARKER-7f3a"
	home := t.TempDir()
	m, _, ep := fileEndpoint(t, &filesystemBackend{home: home, run: guestfs.Run})
	defer stop(t, m)
	c := pb.NewFileTransferClient(dialConnection(t, ep))
	ctx := t.Context()
	content := "prefix " + marker + " suffix"
	sendBatch(t, ctx, c, codes.OK, header("data", int64(len(content))), chunk(content), endFile())
	checkRange(t, ctx, c, &pb.RangeReadRequest{Path: "data"}, int64(len(content)), content, codes.OK)
	stop(t, m)
	if len(ep.LogPaths) != 2 {
		t.Fatalf("want two logs, got %v", ep.LogPaths)
	}
	for _, path := range ep.LogPaths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(data, []byte(marker)) {
			t.Fatalf("marker leaked into %s", path)
		}
	}
	// The write records evidence, not content: the digest is present.
	files := fileRecords(t, readToolCalls(t, ep.LogPaths[0]), "WriteFiles")
	if len(files) != 1 || files[0]["sha256"] != sha256Hex(t, []byte(content)) {
		t.Fatal(files)
	}
}
