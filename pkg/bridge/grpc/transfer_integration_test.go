//go:build integration

package grpc

import (
	"context"
	"strings"
	"testing"

	pb "github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/transfer"
	"github.com/hyscale-lab/aries/pkg/bridge/target"
	"github.com/hyscale-lab/aries/pkg/core"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestDockerTransfer(t *testing.T) {
	testDockerTransfer(t, false)
}

func TestDockerTransferCleanupFailure(t *testing.T) {
	testDockerTransfer(t, true)
}

func testDockerTransfer(t *testing.T, failCleanup bool) {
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
	defer func() {
		if failCleanup {
			expectTransferReleaseFailure(t, m)
		} else {
			stop(t, m)
		}
	}()
	c := pb.NewFileTransferClient(dialConnection(t, ep))
	const root = "/dev/shm/transfer"
	const file = root + "/data"
	const alias = root + "/alias"
	const empty = root + "/empty"
	exec := func(script string) {
		t.Helper()
		result, err := backend.Exec(ctx, d.RuntimeID, core.Command{Path: "/bin/sh", Args: []string{"-ec", script, "fixture", root}, User: d.ExecUser})
		if err != nil || result.ExitCode != 0 {
			t.Fatal(result, err)
		}
	}
	// mode returns the mode of a path as stat prints it, for example "644".
	mode := func(path string) string {
		t.Helper()
		result, err := backend.Exec(ctx, d.RuntimeID, core.Command{Path: "/usr/bin/stat", Args: []string{"-c", "%a", path}, User: d.ExecUser})
		if err != nil || result.ExitCode != 0 {
			t.Fatal(result, err)
		}
		return strings.TrimSpace(result.Stdout)
	}
	sendBatch(t, selectUser(ctx, "daemon"), c, codes.PermissionDenied, header(file, 0), endFile())
	exec(`test ! -e "$1"`)
	data := strings.Repeat("\x00\xff", chunkBytes)
	size := int64(len(data))
	first := header(file, size)
	first.GetHeader().Metadata = map[string]string{"sample": "first"}
	reply := sendBatch(t, selectUser(ctx, "www-data"), c, codes.OK, first, chunk(data[:chunkBytes]), chunk(data[chunkBytes:]), endFile(), header(empty, 0), endFile())
	if len(reply.Entries) != 2 || reply.Entries[0].Owner != "www-data" || reply.Entries[0].Metadata["sample"] != "first" || reply.Entries[1].Name != "empty" {
		t.Fatal(reply)
	}
	// A file that WriteFiles creates gets 0644.
	exec(`cd "$1"; test "$(stat -c %a data)" = 644; test "$(stat -c %a empty)" = 644`)
	checkRange(t, ctx, c, &pb.RangeReadRequest{Path: file}, size, data, codes.OK)
	checkRange(t, ctx, c, &pb.RangeReadRequest{Path: "/proc/version"}, 0, "", codes.Unimplemented)
	exec(`cd "$1"; chmod 640 data; ln data alias; ln -s data link`)
	const text = "XYZ"
	sendBatch(t, ctx, c, codes.InvalidArgument, header(root+"/link", int64(len(text))), chunk(text), endFile(), header(alias, 0), endFile())
	// A file that WriteFiles replaces keeps its mode, the setuid bit included.
	exec(`cd "$1"; test -L link; test "$(stat -c %a data)" = 640; test "$(cat data)" = XYZ`)
	exec(`cd "$1"; chmod 4640 data`)
	sendBatch(t, ctx, c, codes.OK, header(root+"/link", int64(len(text))), chunk(text), endFile())
	exec(`cd "$1"; test "$(stat -c %a data)" = 4640; test "$(cat data)" = XYZ`)
	checkRange(t, ctx, c, &pb.RangeReadRequest{Path: alias}, size, data, codes.OK)
	sendBatch(t, ctx, c, codes.InvalidArgument, header(file, size), chunk("XY"))
	request := &pb.ComposeRequest{SourcePaths: []string{alias, root + "/missing"}, Destination: file}
	if _, err := c.Compose(ctx, request); status.Code(err) != codes.NotFound {
		t.Fatal(err)
	}
	checkRange(t, ctx, c, &pb.RangeReadRequest{Path: file}, int64(len(text)), text, codes.OK)
	request.SourcePaths = []string{alias, empty, alias}
	result, err := c.Compose(ctx, request)
	if err != nil || result.Entry.Owner != "www-data" || len(result.Entry.Metadata) != 0 {
		t.Fatal(result, err)
	}
	checkRange(t, ctx, c, &pb.RangeReadRequest{Path: file}, size+size, data+data, codes.OK)
	// The destination of Compose follows the mode rule of WriteFiles: an
	// existing destination keeps its full mode.
	if mode := mode(file); mode != "4640" {
		t.Fatalf("the destination of Compose lost its mode: %q", mode)
	}
	exec(`cd "$1"; test ! -e alias; test ! -e empty`)
	exec(`cd "$1"; mkdir locked; printf content > locked/source; chmod a-w locked`)
	request.SourcePaths = []string{root + "/locked/source"}
	request.Destination = root + "/copy"
	if _, err := c.Compose(ctx, request); err != nil {
		t.Fatal(err)
	}
	exec(`cd "$1"; test "$(cat copy)" = content; test "$(cat locked/source)" = content`)
	// A new destination of Compose gets 0644.
	if mode := mode(root + "/copy"); mode != "644" {
		t.Fatalf("a new destination of Compose has the mode %q", mode)
	}
	w, err := c.WriteFiles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []*pb.WriteFilesRequest{header(file, size), chunk("XY")} {
		if err := w.Send(f); err != nil {
			t.Fatal(err)
		}
	}
	exec(`cd "$1"; until test "$(cat .aries-transfer-* 2>/dev/null)" = XY; do sleep .01; done`)
	checkRange(t, ctx, c, &pb.RangeReadRequest{Path: file}, size+size, data+data, codes.OK)
	// A final write, read and compose whose digests must match sha256sum in
	// the sandbox, made while the grant is live.
	const digestContent = "digest-check"
	sendBatch(t, ctx, c, codes.OK, header(root+"/digest.txt", int64(len(digestContent))), chunk(digestContent), endFile())
	checkRange(t, ctx, c, &pb.RangeReadRequest{Path: root + "/digest.txt"}, int64(len(digestContent)), digestContent, codes.OK)
	if _, err := c.Compose(ctx, &pb.ComposeRequest{SourcePaths: []string{root + "/digest.txt"}, Destination: root + "/digest-copy"}); err != nil {
		t.Fatal(err)
	}
	if failCleanup {
		exec(`chmod a-w "$1"`)
	}
	g.Revoke()
	if err := w.RecvMsg(&pb.WriteFilesResponse{}); status.Code(err) != codes.Canceled {
		t.Fatal(err)
	}
	if failCleanup {
		exec(`cd "$1"; chmod u+w .; test -f .aries-transfer-*; test -s data`)
		return
	}
	exec(`cd "$1"; test ! -e .aries-transfer-*; test -s data`)
	stop(t, m)
	records := readToolCalls(t, ep.LogPaths[0])
	sandboxSHA := func(path string) string {
		result, err := backend.Exec(ctx, d.RuntimeID, core.Command{Path: "/usr/bin/sha256sum", Args: []string{path}, User: d.ExecUser})
		if err != nil || result.ExitCode != 0 {
			t.Fatal(result, err)
		}
		return strings.Fields(strings.TrimSpace(result.Stdout))[0]
	}
	for _, file := range []struct{ op, path string }{
		{"WriteFiles", root + "/digest.txt"},
		{"ReadFile", root + "/digest.txt"},
		{"Compose", root + "/digest-copy"},
	} {
		got := lastFileDigest(t, records, file.op, file.path)
		if want := sandboxSHA(root + "/digest-copy"); got != want {
			t.Fatalf("%s digest for %s: record %s, sandbox %s", file.op, file.path, got, want)
		}
	}
}
