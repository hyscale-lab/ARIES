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
	checkRange(t, ctx, c, &pb.RangeReadRequest{Path: file}, size, data, codes.OK)
	checkRange(t, ctx, c, &pb.RangeReadRequest{Path: "/proc/version"}, 0, "", codes.Unimplemented)
	exec(`cd "$1"; chmod 640 data; ln data alias; ln -s data link`)
	const text = "XYZ"
	sendBatch(t, ctx, c, codes.InvalidArgument, header(root+"/link", int64(len(text))), chunk(text), endFile(), header(alias, 0), endFile())
	exec(`cd "$1"; test -L link; test "$(stat -c %a data)" = 640; test "$(cat data)" = XYZ`)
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
	exec(`cd "$1"; test ! -e alias; test ! -e empty`)
	exec(`cd "$1"; mkdir locked; printf content > locked/source; chmod a-w locked`)
	request.SourcePaths = []string{root + "/locked/source"}
	request.Destination = root + "/copy"
	if _, err := c.Compose(ctx, request); err != nil {
		t.Fatal(err)
	}
	exec(`cd "$1"; test "$(cat copy)" = content; test "$(cat locked/source)" = content`)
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
	if failCleanup {
		exec(`chmod a-w "$1"`)
	}
	g.Revoke()
	if err := w.RecvMsg(&pb.WriteFilesResponse{}); status.Code(err) != codes.Canceled {
		t.Fatal(err)
	}
	if failCleanup {
		exec(`cd "$1"; chmod u+w .; test -f .aries-transfer-*; test -s data`)
	} else {
		exec(`cd "$1"; test ! -e .aries-transfer-*; test -s data`)
	}
}
