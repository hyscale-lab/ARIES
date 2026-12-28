//go:build integration

package bridge_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	fs "github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/filesystem"
	p "github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/process"
	tr "github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/transfer"
	"github.com/hyscale-lab/aries/pkg/bridge/internal/bridgekit"
	"github.com/hyscale-lab/aries/pkg/config"
	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/moby/moby/client"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

const (
	alignment  = "/work/alignment"
	probeWait  = 5 * time.Second
	pipeScript = `printf 'ready:%s:%s:%s\n' "$PWD" "$ALIGNMENT" "$1"; cat; printf 'EOF\n'; while ! test -f release; do sleep .05; done; printf 'diagnostic\n' >&2; exit 23`
)

func probeFixture(t *testing.T) *managedFixture {
	t.Helper()
	versions, err := config.LoadVersions(filepath.Join(managedRoot(t), "configs", "versions.json"))
	if err != nil {
		t.Fatal(err)
	}
	api, err := client.New(client.WithHost("unix:///var/run/docker.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer api.Close()
	ctx, cancel := context.WithTimeout(t.Context(), probeWait)
	defer cancel()
	for _, image := range []string{managedFixtureImage, versions.Bridge.Image} {
		if _, err := api.ImageInspect(ctx, image); err != nil {
			t.Skipf("local Docker or fixture unavailable: %v", err)
		}
	}
	return newManagedFixture(t, "hermes-grpc")
}

func probeConn(t *testing.T, s *managedSession) *grpc.ClientConn {
	t.Helper()
	c, err := grpc.NewClient(s.endpoint.Address, grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithNoProxy())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func fixture(t *testing.T, s *managedSession, script string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), probeWait)
	defer cancel()
	r, err := s.sandbox.Exec(ctx, core.Command{Path: "/bin/bash", Args: []string{"-ec", script}})
	if err != nil || r.ExitCode != 0 {
		t.Fatal(r, err)
	}
	return r.Stdout
}

func probeStatus(t *testing.T, err error, want codes.Code) {
	t.Helper()
	if status.Code(err) != want {
		t.Fatalf("want %s, got %v", want, err)
	}
}

func probeID(ctx context.Context, id string) context.Context {
	return metadata.AppendToOutgoingContext(ctx, "aries-tool-call-id", id)
}

func conflictingUser(ctx context.Context) context.Context {
	return metadata.AppendToOutgoingContext(ctx, "authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("daemon:")))
}

func attachPipe(t *testing.T, ctx context.Context, s *managedSession, peer p.ProcessClient) (p.Process_ConnectClient, *p.ProcessSelector, *p.ProcessSelector) {
	t.Helper()
	fixture(t, s, `mkdir /work/alignment`)
	conn := probeConn(t, s)
	client := p.NewProcessClient(conn)
	req := &p.StartRequest{Tag: proto.String("pipe"), Process: &p.ProcessConfig{Cmd: "/bin/bash", Args: []string{"-c", pipeScript, "--", "a b"}, Envs: map[string]string{"ALIGNMENT": "one"}, Cwd: proto.String(alignment)}}
	first, cancel := context.WithCancel(probeID(ctx, "start"))
	defer cancel()
	stream, err := client.Start(first, req)
	probeStatus(t, err, codes.OK)
	start, err := stream.Recv()
	id := start.GetEvent().GetStart().GetPid()
	if err != nil || id == 0 {
		t.Fatal(start, err)
	}
	const ready = "ready:" + alignment + ":one:a b\n"
	var got string
	for len(got) < len(ready) {
		e, err := stream.Recv()
		if err != nil || len(e.GetEvent().GetData().GetStdout()) == 0 {
			t.Fatal(e, err)
		}
		got += string(e.Event.GetData().GetStdout())
	}
	if got != ready {
		t.Fatalf("P1: %q", got)
	}
	list := func(client p.ProcessClient, name string) {
		r, err := client.List(probeID(ctx, name), &p.ListRequest{})
		if err != nil || len(r.Processes) != 1 || !proto.Equal(r.Processes[0], &p.ProcessInfo{Pid: id, Tag: req.Tag, Config: req.Process}) {
			t.Fatal(r, err)
		}
	}
	list(client, "before")
	cancel()
	_, err = stream.Recv()
	probeStatus(t, err, codes.Canceled)
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	list(peer, "after")
	pid := &p.ProcessSelector{Selector: &p.ProcessSelector_Pid{Pid: id}}
	tag := &p.ProcessSelector{Selector: &p.ProcessSelector_Tag{Tag: req.GetTag()}}
	live, err := peer.Connect(probeID(ctx, "attach"), &p.ConnectRequest{Process: tag})
	probeStatus(t, err, codes.OK)
	e, err := live.Recv()
	if err != nil || e.GetEvent().GetStart().GetPid() != id {
		t.Fatal(e, err)
	}
	return live, pid, tag
}

const lostGuest = "guest release not confirmed"

func guardProbe(t *testing.T, s *managedSession, expectedFailure string) {
	t.Helper()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if err := s.session.Stop(ctx); err != nil && (expectedFailure == "" || !strings.Contains(err.Error(), expectedFailure)) {
			t.Error(err)
		}
	})
}

// releaseAndReadAudit stops the session, then returns the audit of the
// session by tool call id. It fails on a duplicate id.
func releaseAndReadAudit(t *testing.T, ctx context.Context, session *managedSession) map[string]bridgekit.ToolCallRecord {
	t.Helper()
	release, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	start := time.Now()
	if err := session.session.Stop(release); err != nil {
		t.Fatal(err)
	}
	if err := release.Err(); err != nil {
		t.Fatalf("release exceeded five seconds: %v", err)
	}
	t.Logf("managed release: %s", time.Since(start))
	data, err := os.ReadFile(session.endpoint.LogPaths[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(t.ArtifactDir(), "tool-calls.jsonl"), data, 0600); err != nil {
		t.Fatal(err)
	}
	records := make(map[string]bridgekit.ToolCallRecord)
	for _, line := range bytes.Split(bytes.TrimSpace(data), []byte("\n")) {
		var record bridgekit.ToolCallRecord
		if err := json.Unmarshal(line, &record); err != nil {
			t.Fatal(err)
		}
		if _, exists := records[record.ToolCallID]; exists {
			t.Fatalf("duplicate audit for %q", record.ToolCallID)
		}
		records[record.ToolCallID] = record
	}
	return records
}

func TestManagedE2BEarlyReturn(t *testing.T) {
	f := probeFixture(t)
	s := f.newSession(t, "early")
	// This check runs after the grant cleanup but before sandbox removal.
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), probeWait)
		defer cancel()
		result, err := s.sandbox.Exec(ctx, core.Command{Path: "/bin/bash", Args: []string{"-c", `! compgen -G '/.aries-guest-*' >/dev/null`}})
		if err != nil || result.ExitCode != 0 {
			t.Errorf("expected a live sandbox without the guest executable: exit=%d, error=%v", result.ExitCode, err)
		}
		if _, err := os.Stat(s.endpoint.LogPaths[0]); err != nil {
			t.Error(err)
		}
	})
	guardProbe(t, s, "")
	// Leave the polling watcher active. Only the cleanup callback can release it.
	conn := probeConn(t, s)
	_, err := fs.NewFilesystemClient(conn).CreateWatcher(f.ctx, &fs.CreateWatcherRequest{Path: "/work"})
	probeStatus(t, err, codes.OK)
}

func TestManagedE2BRelease(t *testing.T) {
	f := probeFixture(t)
	s := f.newSession(t, "release")
	guardProbe(t, s, "")
	conn := probeConn(t, s)
	client := p.NewProcessClient(conn)
	live, pid, tag := attachPipe(t, f.ctx, s, client)
	files := fs.NewFilesystemClient(conn)
	stream, err := files.WatchDir(probeID(f.ctx, "stream"), &fs.WatchDirRequest{Path: alignment, Recursive: true, IncludeEntry: true})
	probeStatus(t, err, codes.OK)
	if e, err := stream.Recv(); err != nil || e.GetStart() == nil {
		t.Fatal(e, err)
	}
	watcher, err := files.CreateWatcher(probeID(f.ctx, "poll"), &fs.CreateWatcherRequest{Path: alignment, Recursive: true, IncludeEntry: true})
	if err != nil || watcher.WatcherId == "" {
		t.Fatal(watcher, err)
	}
	const descriptors = `for fd in /proc/[0-9]*/fd/*; do if [[ $(readlink "$fd") == anon_inode:inotify ]]; then echo watch; fi; done`
	if got := fixture(t, s, descriptors); got != "watch\nwatch\n" {
		t.Fatalf("before: %q", got)
	}
	records := releaseAndReadAudit(t, context.Background(), s)
	names := []string{"start", "attach", "stream", "poll", "before", "after"}
	if len(records) != len(names) {
		t.Fatalf("unexpected record count: %d", len(records))
	}
	for _, name := range names {
		want := "completed"
		if name == "start" || name == "attach" || name == "stream" {
			want = "canceled"
		}
		if r := records[name]; r.Status != want {
			t.Fatalf("%s: %s", name, r.Status)
		}
	}
	interrupted := func(err error) {
		t.Helper()
		if status.Code(err) != codes.Unavailable && status.Code(err) != codes.Canceled {
			t.Fatal(err)
		}
	}
	_, err = live.Recv()
	interrupted(err)
	_, err = stream.Recv()
	interrupted(err)
	if got := fixture(t, s, descriptors+`; if compgen -G '/.aries-guest-*'; then exit 1; fi; touch /work/alignment/release`); got != "" {
		t.Fatalf("after: %q", got)
	}
	if c, err := net.DialTimeout("tcp", s.endpoint.Address, probeWait); err == nil {
		_ = c.Close()
		t.Fatal("listener still open")
	} else if !errors.Is(err, syscall.ECONNREFUSED) {
		t.Fatal(err)
	}
	next := f.newSession(t, "next")
	guardProbe(t, next, "")
	other := probeConn(t, next)
	for _, sel := range []*p.ProcessSelector{pid, tag} {
		stream, err := p.NewProcessClient(other).Connect(f.ctx, &p.ConnectRequest{Process: sel})
		if err == nil {
			_, err = stream.Recv()
		}
		probeStatus(t, err, codes.NotFound)
	}
	_, err = fs.NewFilesystemClient(other).GetWatcherEvents(f.ctx, &fs.GetWatcherEventsRequest{WatcherId: watcher.WatcherId})
	probeStatus(t, err, codes.NotFound)
	cleanup, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := next.session.Stop(cleanup); err != nil {
		t.Fatal(err)
	}
}

func TestManagedE2BWatchLoss(t *testing.T) {
	f := probeFixture(t)
	s := f.newSession(t, "watch-loss")
	guardProbe(t, s, lostGuest)
	stream, err := fs.NewFilesystemClient(probeConn(t, s)).WatchDir(f.ctx, &fs.WatchDirRequest{Path: "/work"})
	probeStatus(t, err, codes.OK)
	if e, err := stream.Recv(); err != nil || e.GetStart() == nil {
		t.Fatal(e, err)
	}
	// This sandbox has only one guest helper. Stop it without a disposal reply.
	fixture(t, s, `for exe in /proc/[0-9]*/exe; do
  if [[ $(readlink "$exe") == /.aries-guest-* ]]; then
    pid=${exe%/exe}
    kill -KILL "${pid##*/}"
    exit
  fi
done
exit 1`)
	_, err = stream.Recv()
	probeStatus(t, err, codes.Unavailable)
	cleanup, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := s.session.Stop(cleanup); err == nil || !strings.Contains(err.Error(), lostGuest) {
		t.Fatalf("expected unconfirmed release, got %v", err)
	}
}

func TestManagedE2BAlignment(t *testing.T) {
	f := probeFixture(t)
	s := f.newSession(t, "alignment")
	guardProbe(t, s, "")
	conn := probeConn(t, s)
	const scenario = 30 * time.Second
	run := func(name string, check func(*testing.T, context.Context, *managedSession, *grpc.ClientConn)) {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(f.ctx, scenario)
			defer cancel()
			check(t, ctx, s, conn)
		})
	}
	run("P1-P8", probeProcesses)
	run("F1-F5", probeEntries)
	run("W1-W4", probeWatches)
	run("T1-T6", probeTransfers)
	cleanup, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := s.session.Stop(cleanup); err != nil {
		t.Fatal(err)
	}
}

func probeTransfers(t *testing.T, ctx context.Context, s *managedSession, conn *grpc.ClientConn) {
	const root = "/work/transfer"
	const file, alias, out = root + "/data", root + "/alias", root + "/out"
	const original = "abcdef"
	const prefix, offset = int64(len("abc")), int64(len("ab"))
	const virtual = "/proc/version"
	client := tr.NewFileTransferClient(conn)
	rejection := func(operation string, err error) {
		t.Helper()
		probeStatus(t, err, codes.Unimplemented)
		st := status.Convert(err)
		if len(st.Details()) != 1 {
			t.Fatal(err)
		}
		d, ok := st.Details()[0].(*errdetails.ErrorInfo)
		if !ok || d.Reason != "UNSUPPORTED" {
			t.Fatal(d)
		}
		for key, want := range map[string]string{"operation": operation, "backend": "docker", "mode": "virtual-file"} {
			if d.Metadata[key] != want || !strings.Contains(st.Message(), want) {
				t.Fatal(d, st.Message())
			}
		}
	}
	read := func(path string, start int64, length *int64, want string, code codes.Code) *tr.RangeReadHeader {
		t.Helper()
		stream, err := client.ReadFile(ctx, &tr.RangeReadRequest{Path: path, Offset: start, Length: length})
		probeStatus(t, err, codes.OK)
		first, err := stream.Recv()
		probeStatus(t, err, code)
		if code != codes.OK {
			if code == codes.Unimplemented {
				rejection("ReadFile", err)
			}
			return nil
		}
		h := first.GetHeader()
		if h.GetEntry().GetPath() != path {
			t.Fatal(first)
		}
		var got string
		for {
			e, err := stream.Recv()
			if err == io.EOF {
				break
			}
			if err != nil || e.GetHeader() != nil {
				t.Fatal(e, err)
			}
			got += string(e.GetChunk())
		}
		if got != want {
			t.Fatalf("%s: %q, want %q", path, got, want)
		}
		return h
	}
	type upload struct {
		path, text string
		metadata   map[string]string
	}
	send := func(stream tr.FileTransfer_WriteFilesClient, u upload, size int64) {
		t.Helper()
		header := &tr.WriteFilesHeader{Path: u.path, Size: size, Metadata: u.metadata}
		if err := stream.Send(&tr.WriteFilesRequest{Part: &tr.WriteFilesRequest_Header{Header: header}}); err != nil {
			t.Fatal(err)
		}
		if u.text != "" {
			if err := stream.Send(&tr.WriteFilesRequest{Part: &tr.WriteFilesRequest_Chunk{Chunk: []byte(u.text)}}); err != nil {
				t.Fatal(err)
			}
		}
	}
	write := func(code codes.Code, batch ...upload) {
		t.Helper()
		stream, err := client.WriteFiles(ctx)
		probeStatus(t, err, codes.OK)
		for _, u := range batch {
			send(stream, u, int64(len(u.text)))
			if err := stream.Send(&tr.WriteFilesRequest{Part: &tr.WriteFilesRequest_End{End: &tr.WriteFileEnd{}}}); err != nil && err != io.EOF {
				t.Fatal(err)
			}
		}
		r, err := stream.CloseAndRecv()
		probeStatus(t, err, code)
		if code == codes.Unimplemented {
			rejection("WriteFiles", err)
		}
		if code != codes.OK {
			return
		}
		if len(r.Entries) != len(batch) {
			t.Fatal(r)
		}
		for i, u := range batch {
			e := r.Entries[i]
			if e.Path != u.path || e.Type != fs.FileType_FILE_TYPE_FILE || e.Metadata["sample"] != u.metadata["sample"] {
				t.Fatal(e)
			}
		}
	}
	write(codes.OK, upload{file, original, map[string]string{"sample": "first"}})
	size := int64(len(original))
	for _, query := range []struct {
		start  int64
		length *int64
		want   string
	}{{0, nil, original}, {0, proto.Int64(prefix), "abc"}, {offset, proto.Int64(prefix), "cde"}} {
		h := read(file, query.start, query.length, query.want, codes.OK)
		if h.Size != size || h.Entry.Metadata["sample"] != "first" {
			t.Fatal(h)
		}
	}
	read(file, size, proto.Int64(prefix), "", codes.OutOfRange)
	read(root+"/absent", 0, nil, "", codes.NotFound)
	read(root, 0, nil, "", codes.FailedPrecondition)
	read(virtual, 0, nil, "", codes.Unimplemented)
	write(codes.Unimplemented, upload{virtual, "", nil})
	_, err := client.Compose(ctx, &tr.ComposeRequest{SourcePaths: []string{virtual}, Destination: root + "/unused/out"})
	rejection("Compose", err)
	fixture(t, s, `cd /work/transfer; test ! -e unused; chmod 0640 data; ln data alias`)
	// Hold an old descriptor across publication. The owner opens the gate after rename.
	// The holder copies the old descriptor after the end of its input.
	holder, err := p.NewProcessClient(conn).Start(probeID(ctx, "descriptor"), &p.StartRequest{Process: &p.ProcessConfig{Cmd: "/bin/bash", Args: []string{"-c", `cd /work/transfer; exec 3<data; echo ready; read line; cat <&3 >old`}}})
	probeStatus(t, err, codes.OK)
	start, err := holder.Recv()
	probeStatus(t, err, codes.OK)
	if start.GetEvent().GetStart() == nil {
		t.Fatal(start)
	}
	ready, err := holder.Recv()
	probeStatus(t, err, codes.OK)
	if string(ready.GetEvent().GetData().GetStdout()) != "ready\n" {
		t.Fatal(ready)
	}
	write(codes.OK, upload{file, "XYZ", nil})
	selector := &p.ProcessSelector{Selector: &p.ProcessSelector_Pid{Pid: start.GetEvent().GetStart().GetPid()}}
	_, err = p.NewProcessClient(conn).CloseStdin(probeID(ctx, "descriptor-close"), &p.CloseStdinRequest{Process: selector})
	probeStatus(t, err, codes.OK)
	end, err := holder.Recv()
	probeStatus(t, err, codes.OK)
	if end.GetEvent().GetEnd() == nil || end.GetEvent().GetEnd().ExitCode != 0 {
		t.Fatal(end)
	}
	if _, err := holder.Recv(); err != io.EOF {
		t.Fatal(err)
	}
	fixture(t, s, `cd /work/transfer; test ! data -ef alias; test "$(stat -c %a data)" = 640; test "$(cat old)" = abcdef`)
	if h := read(file, 0, nil, "XYZ", codes.OK); len(h.Entry.Metadata) != 0 {
		t.Fatal(h)
	}
	read(alias, 0, nil, original, codes.OK)
	fixture(t, s, `cd /work/transfer; rm data; ln alias data`)
	for _, abort := range []bool{false, true} {
		call, cancel := context.WithCancel(ctx)
		defer cancel()
		stream, err := client.WriteFiles(call)
		probeStatus(t, err, codes.OK)
		send(stream, upload{file, "XY", nil}, size)
		fixture(t, s, `cd /work/transfer; until [[ $(cat .aries-transfer-* 2>/dev/null) == XY ]]; do sleep .05; done; test data -ef alias; test "$(cat data)" = abcdef`)
		want := codes.InvalidArgument
		if abort {
			cancel()
			want = codes.Canceled
		}
		_, err = stream.CloseAndRecv()
		probeStatus(t, err, want)
		cancel()
		fixture(t, s, `cd /work/transfer; while compgen -G '.aries-transfer-*' >/dev/null; do sleep .05; done; test data -ef alias; test "$(cat data)" = abcdef`)
	}
	write(codes.InvalidArgument, upload{file, "ONE", nil}, upload{alias, "TWO", nil})
	read(file, 0, nil, "ONE", codes.OK)
	read(alias, 0, nil, original, codes.OK)
	write(codes.OK, upload{root + "/m1", "ONE", nil}, upload{root + "/m2", "TWO", nil})
	const c1, c2 = root + "/c1", root + "/c2"
	fixture(t, s, `cd /work/transfer; printf A >c1; printf BC >c2; printf old >out`)
	r, err := client.Compose(ctx, &tr.ComposeRequest{SourcePaths: []string{c2, c1}, Destination: out})
	if err != nil || r.Entry.Path != out || r.Entry.Name != "out" || r.Entry.Type != fs.FileType_FILE_TYPE_FILE {
		t.Fatal(r, err)
	}
	read(out, 0, nil, "BCA", codes.OK)
	read(c1, 0, nil, "", codes.NotFound)
	read(c2, 0, nil, "", codes.NotFound)
	fixture(t, s, `cd /work/transfer; printf A >c1; printf old >out; ln out out-alias; mkdir dir`)
	for _, tc := range []struct {
		sources []string
		code    codes.Code
	}{
		{[]string{c1, root + "/missing"}, codes.NotFound}, {[]string{root + "/out-alias"}, codes.InvalidArgument}, {[]string{root + "/dir"}, codes.FailedPrecondition}, {nil, codes.InvalidArgument},
	} {
		_, err := client.Compose(ctx, &tr.ComposeRequest{SourcePaths: tc.sources, Destination: out})
		probeStatus(t, err, tc.code)
		read(out, 0, nil, "old", codes.OK)
		read(c1, 0, nil, "A", codes.OK)
	}
}

func probeEntries(t *testing.T, ctx context.Context, s *managedSession, conn *grpc.ClientConn) {
	client := fs.NewFilesystemClient(conn)
	const tree = "/work/tree"
	const reg = tree + "/reg"
	const dirMode, fileMode, depth = 0o755, 0o640, 2
	stat := func(ctx context.Context, name string, want codes.Code) *fs.EntryInfo {
		t.Helper()
		r, err := client.Stat(ctx, &fs.StatRequest{Path: name})
		probeStatus(t, err, want)
		return r.GetEntry()
	}
	dir := &fs.MakeDirRequest{Path: tree + "/deep"}
	r, err := client.MakeDir(ctx, dir)
	probeStatus(t, err, codes.OK)
	if e := r.Entry; e.Name != "deep" || e.Path != dir.Path || e.Mode != dirMode || e.Owner != "root" || e.Group != "root" || e.Type != fs.FileType_FILE_TYPE_DIRECTORY {
		t.Fatal(e)
	}
	stat(ctx, tree, codes.OK)
	_, err = client.MakeDir(ctx, dir)
	probeStatus(t, err, codes.AlreadyExists)
	mtime := fixture(t, s, `cd /work/tree; printf abc >reg; chmod 0640 reg; ln -s reg link; ln -s absent dead; printf x >deep/leaf; ln -s deep dirlink; ln -s tree ../rootlink; ln -s loop ../loop; stat -c %Y reg`)
	_, err = client.MakeDir(ctx, &fs.MakeDirRequest{Path: reg})
	probeStatus(t, err, codes.InvalidArgument)
	e := stat(ctx, reg, codes.OK)
	const decimal = 10
	if e.Name != "reg" || e.Type != fs.FileType_FILE_TYPE_FILE || e.Size != int64(len("abc")) || e.Mode != fileMode || e.Permissions != "-rw-r-----" || e.Owner != "root" || e.Group != "root" || e.IsSymlink || strconv.FormatInt(e.ModifiedTime.Seconds, decimal) != strings.TrimSpace(mtime) {
		t.Fatal(e)
	}
	e = stat(ctx, tree+"/link", codes.OK)
	if !e.IsSymlink || e.GetSymlinkTarget() != reg || e.Type != fs.FileType_FILE_TYPE_FILE || e.Size != int64(len("reg")) || e.Mode != fileMode {
		t.Fatal(e)
	}
	e = stat(ctx, tree+"/dead", codes.OK)
	if !e.IsSymlink || e.GetSymlinkTarget() != e.Path || e.Type != fs.FileType_FILE_TYPE_UNSPECIFIED {
		t.Fatal(e)
	}
	stat(ctx, tree+"/absent", codes.NotFound)
	stat(ctx, "~other/x", codes.InvalidArgument)
	for _, root := range []string{tree, "/work/rootlink"} {
		for _, d := range []uint32{0, depth} {
			list, err := client.ListDir(ctx, &fs.ListDirRequest{Path: root, Depth: d})
			probeStatus(t, err, codes.OK)
			var paths []string
			for _, entry := range list.Entries {
				paths = append(paths, strings.TrimPrefix(entry.Path, root+"/"))
			}
			slices.Sort(paths)
			want := []string{"dead", "deep", "dirlink", "link", "reg"}
			if d == depth {
				want = append(want, "deep/leaf")
				slices.Sort(want)
			}
			if !slices.Equal(paths, want) {
				t.Fatal(paths)
			}
		}
	}
	for path, code := range map[string]codes.Code{reg: codes.InvalidArgument, "/work/missing": codes.NotFound, "/work/loop": codes.FailedPrecondition} {
		_, err := client.ListDir(ctx, &fs.ListDirRequest{Path: path})
		probeStatus(t, err, code)
	}
	const dest = tree + "/new/sub/moved"
	move, err := client.Move(ctx, &fs.MoveRequest{Source: reg, Destination: dest})
	probeStatus(t, err, codes.OK)
	if e := move.Entry; e.Path != dest || e.Name != "moved" || e.Size != int64(len("abc")) || e.Type != fs.FileType_FILE_TYPE_FILE || e.Mode != fileMode {
		t.Fatal(e)
	}
	stat(ctx, reg, codes.NotFound)
	stat(ctx, dest, codes.OK)
	_, err = client.Move(ctx, &fs.MoveRequest{Source: tree + "/missing", Destination: tree + "/side/unused"})
	probeStatus(t, err, codes.NotFound)
	stat(ctx, tree+"/side", codes.OK)
	const twice = 2
	for range twice {
		_, err := client.Remove(ctx, &fs.RemoveRequest{Path: tree})
		probeStatus(t, err, codes.OK)
		stat(ctx, tree, codes.NotFound)
	}
	fixture(t, s, `touch /root/identity-marker`)
	if e := stat(ctx, "identity-marker", codes.OK); e.Path != "/root/identity-marker" {
		t.Fatal(e)
	}
	other := conflictingUser(ctx)
	stat(other, "identity-marker", codes.PermissionDenied)
	process := p.NewProcessClient(conn)
	start, err := process.Start(other, &p.StartRequest{Process: &p.ProcessConfig{Cmd: "/usr/bin/touch", Args: []string{"/tmp/forbidden"}}})
	if err == nil {
		_, err = start.Recv()
	}
	probeStatus(t, err, codes.PermissionDenied)
	if list, err := process.List(ctx, &p.ListRequest{}); err != nil || len(list.Processes) != 0 {
		t.Fatal(list, err)
	}
	fixture(t, s, `test ! -e /tmp/forbidden`)
}

func probeWatches(t *testing.T, ctx context.Context, s *managedSession, conn *grpc.ClientConn) {
	const root = "/work/watch"
	const pollInterval = 50 * time.Millisecond
	const mode = 0o600
	fixture(t, s, `mkdir -p /work/watch/nested`)
	client := fs.NewFilesystemClient(conn)
	first, cancel := context.WithCancel(metadata.AppendToOutgoingContext(ctx, "keepalive-ping-interval", "1"))
	defer cancel()
	stream, err := client.WatchDir(first, &fs.WatchDirRequest{Path: root, Recursive: true, IncludeEntry: true})
	probeStatus(t, err, codes.OK)
	if e, err := stream.Recv(); err != nil || e.GetStart() == nil {
		t.Fatal(e, err)
	}
	if e, err := stream.Recv(); err != nil || e.GetKeepalive() == nil {
		t.Fatal(e, err)
	}
	w, err := client.CreateWatcher(ctx, &fs.CreateWatcherRequest{Path: root, Recursive: true, IncludeEntry: true})
	if err != nil || w.WatcherId == "" {
		t.Fatal(w, err)
	}
	req := &fs.GetWatcherEventsRequest{WatcherId: w.WatcherId}
	poll := func() []*fs.FilesystemEvent {
		r, err := client.GetWatcherEvents(ctx, req)
		probeStatus(t, err, codes.OK)
		return r.Events
	}
	if events := poll(); len(events) != 0 {
		t.Fatal(events)
	}
	for _, change := range []struct {
		script, name string
		kind         fs.EventType
	}{
		{"printf A >item", "item", fs.EventType_EVENT_TYPE_CREATE},
		{"printf B >>item", "item", fs.EventType_EVENT_TYPE_WRITE},
		{"chmod 0600 item", "item", fs.EventType_EVENT_TYPE_CHMOD},
		{"mv item next", "item", fs.EventType_EVENT_TYPE_RENAME},
		{"rm next", "next", fs.EventType_EVENT_TYPE_REMOVE},
		{"touch after", "after", fs.EventType_EVENT_TYPE_CREATE},
	} {
		if change.name == "after" {
			cancel()
			for {
				_, err := stream.Recv()
				if err != nil {
					probeStatus(t, err, codes.Canceled)
					break
				}
			}
		}
		fixture(t, s, `cd /work/watch/nested; `+change.script)
		match := func(e *fs.FilesystemEvent) bool {
			if e.GetName() != "nested/"+change.name || e.Type != change.kind {
				return false
			}
			if entry := e.Entry; entry != nil {
				if entry.Path != root+"/"+e.Name || e.Type == fs.EventType_EVENT_TYPE_RENAME || e.Type == fs.EventType_EVENT_TYPE_REMOVE {
					t.Fatal(e)
				}
				if e.Type == fs.EventType_EVENT_TYPE_WRITE && entry.Size != int64(len("AB")) {
					return false
				}
				if e.Type == fs.EventType_EVENT_TYPE_CHMOD && entry.Mode != mode {
					t.Fatal(e)
				}
			}
			return true
		}
		if first.Err() == nil {
			for {
				e, err := stream.Recv()
				if err != nil {
					t.Fatal(change.name, err)
				}
				if match(e.GetFilesystem()) {
					break
				}
			}
		}
		until := time.Now().Add(probeWait)
		for !slices.ContainsFunc(poll(), match) {
			if time.Now().After(until) {
				t.Fatalf("missing %s %s", change.kind, change.name)
			}
			time.Sleep(pollInterval)
		}
		if change.kind == fs.EventType_EVENT_TYPE_REMOVE && slices.ContainsFunc(poll(), match) {
			t.Fatal("poll replayed an event")
		}
	}
	remove := &fs.RemoveWatcherRequest{WatcherId: w.WatcherId}
	_, err = client.RemoveWatcher(ctx, remove)
	probeStatus(t, err, codes.OK)
	_, err = client.GetWatcherEvents(ctx, req)
	probeStatus(t, err, codes.NotFound)
	_, err = client.RemoveWatcher(ctx, remove)
	probeStatus(t, err, codes.NotFound)
	for name, want := range map[string]codes.Code{root + "/missing": codes.NotFound, root + "/nested/after": codes.InvalidArgument} {
		_, err := client.CreateWatcher(ctx, &fs.CreateWatcherRequest{Path: name})
		probeStatus(t, err, want)
		stream, err := client.WatchDir(ctx, &fs.WatchDirRequest{Path: name})
		if err == nil {
			_, err = stream.Recv()
		}
		probeStatus(t, err, want)
	}
}

func probeProcesses(t *testing.T, ctx context.Context, s *managedSession, conn *grpc.ClientConn) {
	client := p.NewProcessClient(conn)
	live, pid, tag := attachPipe(t, ctx, s, client)
	const rows, cols, newRows, newCols, exitCode = 24, 80, 40, 100, 23
	size := &p.PTY{Size: &p.PTY_Size{Rows: rows, Cols: cols}}
	_, err := client.Update(ctx, &p.UpdateRequest{Process: pid})
	probeStatus(t, err, codes.OK)
	_, err = client.Update(ctx, &p.UpdateRequest{Process: pid, Pty: size})
	probeStatus(t, err, codes.Internal)
	input := func(text string) *p.ProcessInput {
		return &p.ProcessInput{Input: &p.ProcessInput_Stdin{Stdin: []byte(text)}}
	}
	send := func(sel *p.ProcessSelector, data *p.ProcessInput, want codes.Code) {
		t.Helper()
		_, err := client.SendInput(ctx, &p.SendInputRequest{Process: sel, Input: data})
		probeStatus(t, err, want)
	}
	read := func(next func() (*p.ProcessEvent, error), want string, channel func(*p.ProcessEvent_DataEvent) []byte) {
		t.Helper()
		var got string
		for len(got) < len(want) {
			e, err := next()
			if err != nil || len(channel(e.GetData())) == 0 {
				t.Fatal(e, err)
			}
			got += string(channel(e.GetData()))
		}
		if got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	}
	attach := func(stream p.Process_ConnectClient) func() (*p.ProcessEvent, error) {
		return func() (*p.ProcessEvent, error) { e, err := stream.Recv(); return e.GetEvent(), err }
	}
	next := attach(live)
	stdout := (*p.ProcessEvent_DataEvent).GetStdout
	send(pid, input("one\n"), codes.OK)
	read(next, "one\n", stdout)
	in, err := client.StreamInput(ctx)
	probeStatus(t, err, codes.OK)
	for _, frame := range []*p.StreamInputRequest{
		{Event: &p.StreamInputRequest_Start{Start: &p.StreamInputRequest_StartEvent{Process: tag}}},
		{Event: &p.StreamInputRequest_Data{Data: &p.StreamInputRequest_DataEvent{Input: input("two\n")}}},
		{Event: &p.StreamInputRequest_Keepalive{Keepalive: &p.StreamInputRequest_KeepAlive{}}},
		{Event: &p.StreamInputRequest_Data{Data: &p.StreamInputRequest_DataEvent{Input: input("three\n")}}},
	} {
		if err := in.Send(frame); err != nil {
			t.Fatal(err)
		}
	}
	_, err = in.CloseAndRecv()
	probeStatus(t, err, codes.OK)
	send(pid, input("four\n"), codes.OK)
	read(next, "two\nthree\nfour\n", stdout)
	const twice = 2
	for range twice {
		_, err = client.CloseStdin(ctx, &p.CloseStdinRequest{Process: pid})
		probeStatus(t, err, codes.OK)
	}
	read(next, "EOF\n", stdout)
	send(pid, input("late\n"), codes.FailedPrecondition)
	fixture(t, s, `touch /work/alignment/release`)
	read(next, "diagnostic\n", (*p.ProcessEvent_DataEvent).GetStderr)
	end := func(next func() (*p.ProcessEvent, error), code int32, msg string) {
		t.Helper()
		e, err := next()
		if err != nil || !proto.Equal(e.GetEnd(), &p.ProcessEvent_EndEvent{ExitCode: code, Exited: code >= 0, Status: msg, Error: &msg}) {
			t.Fatal(e, err)
		}
		if _, err := next(); err != io.EOF {
			t.Fatal(err)
		}
	}
	end(next, exitCode, "exit status 23")
	if r, err := client.List(ctx, &p.ListRequest{}); err != nil || len(r.Processes) != 0 {
		t.Fatal(r, err)
	}
	late, err := client.Connect(ctx, &p.ConnectRequest{Process: pid})
	probeStatus(t, err, codes.OK)
	if e, err := late.Recv(); err != nil || e.GetEvent().GetStart().GetPid() != pid.GetPid() {
		t.Fatal(e, err)
	}
	end(attach(late), exitCode, "exit status 23")
	missing := &p.ProcessSelector{Selector: &p.ProcessSelector_Tag{Tag: "missing"}}
	miss, err := client.Connect(ctx, &p.ConnectRequest{Process: missing})
	if err == nil {
		_, err = miss.Recv()
	}
	probeStatus(t, err, codes.NotFound)
	send(missing, input("x"), codes.NotFound)
	send(nil, input("x"), codes.Unimplemented)

	start := func(req *p.StartRequest) *p.ProcessSelector {
		stream, err := client.Start(ctx, req)
		probeStatus(t, err, codes.OK)
		next = func() (*p.ProcessEvent, error) { e, err := stream.Recv(); return e.GetEvent(), err }
		e, err := next()
		if err != nil || e.GetStart().GetPid() == 0 {
			t.Fatal(e, err)
		}
		return &p.ProcessSelector{Selector: &p.ProcessSelector_Pid{Pid: e.GetStart().Pid}}
	}
	const script = `stty -echo; stty size; IFS= read -r line; printf 'got:%s\n' "$line"; stty size; exec /bin/cat`
	pid = start(&p.StartRequest{Pty: size, Process: &p.ProcessConfig{Cmd: "/bin/bash", Args: []string{"-c", script}, Cwd: proto.String(alignment)}})
	read(next, "24 80\r\n", (*p.ProcessEvent_DataEvent).GetPty)
	_, err = client.CloseStdin(ctx, &p.CloseStdinRequest{Process: pid})
	probeStatus(t, err, codes.FailedPrecondition)
	send(pid, input("x"), codes.FailedPrecondition)
	_, err = client.Update(ctx, &p.UpdateRequest{Process: pid, Pty: &p.PTY{Size: &p.PTY_Size{Rows: newRows, Cols: newCols}}})
	probeStatus(t, err, codes.OK)
	send(pid, &p.ProcessInput{Input: &p.ProcessInput_Pty{Pty: []byte("ping\n")}}, codes.OK)
	read(next, "got:ping\r\n40 100\r\n", (*p.ProcessEvent_DataEvent).GetPty)
	const signaled = -1
	_, err = client.SendSignal(ctx, &p.SendSignalRequest{Process: pid})
	probeStatus(t, err, codes.Unimplemented)
	_, err = client.SendSignal(ctx, &p.SendSignalRequest{Process: pid, Signal: p.Signal_SIGNAL_SIGKILL})
	probeStatus(t, err, codes.OK)
	end(next, signaled, "signal: killed")
	pid = start(&p.StartRequest{Process: &p.ProcessConfig{Cmd: "/bin/bash", Args: []string{"-c", "echo ready; exec /bin/cat"}}})
	read(next, "ready\n", stdout)
	_, err = client.SendSignal(ctx, &p.SendSignalRequest{Process: pid, Signal: p.Signal_SIGNAL_SIGTERM})
	probeStatus(t, err, codes.OK)
	end(next, signaled, "signal: terminated")
	fixture(t, s, `rm /work/alignment/release`)
	pid = start(&p.StartRequest{Tag: proto.String("disabled"), Stdin: proto.Bool(false), Process: &p.ProcessConfig{Cmd: "/bin/bash", Args: []string{"-c", pipeScript, "--", "a b"}, Envs: map[string]string{"ALIGNMENT": "one"}, Cwd: proto.String(alignment)}})
	read(next, "ready:"+alignment+":one:a b\nEOF\n", stdout)
	send(pid, input("x"), codes.FailedPrecondition)
	_, err = client.CloseStdin(ctx, &p.CloseStdinRequest{Process: pid})
	probeStatus(t, err, codes.OK)
	send(pid, nil, codes.Unimplemented)
	fixture(t, s, `touch /work/alignment/release`)
	read(next, "diagnostic\n", (*p.ProcessEvent_DataEvent).GetStderr)
	end(next, exitCode, "exit status 23")
	in, err = client.StreamInput(ctx)
	probeStatus(t, err, codes.OK)
	if err := in.Send(&p.StreamInputRequest{}); err != nil {
		t.Fatal(err)
	}
	_, err = in.CloseAndRecv()
	probeStatus(t, err, codes.Unimplemented)
}
