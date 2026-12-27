//go:build integration

package grpc

// The typed file calls of the Hermes plugin moved from the legacy Sandbox
// service to the grant services. On Docker, the legacy stat and read act as
// root through the daemon, and the grant calls act as the execution user in
// the sandbox. This test runs both on the same files with a non-root grant,
// so each difference is a measured fact with a check.

import (
	"context"
	"io"
	"strings"
	"testing"

	fs "github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/filesystem"
	pb "github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/transfer"
	sandboxv1 "github.com/hyscale-lab/aries/pkg/bridge/grpc/v1"
	"github.com/hyscale-lab/aries/pkg/bridge/target"
	"github.com/hyscale-lab/aries/pkg/core"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestDockerLegacyAndGrantFileCalls(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), defaultBridgeCleanup)
	defer cancel()
	backend, d := processSandbox(t)
	// The grant user is www-data (33:33). Fixtures run as root.
	g, err := target.New(ctx, d, guestDocker{backend})
	if err != nil {
		t.Fatal(err)
	}
	m := newTestManager(t, Options{})
	ep, err := m.StartTarget(ctx, g)
	if err != nil {
		t.Fatal(err)
	}
	defer stop(t, m)
	legacy := dial(t, ep)
	connection := dialConnection(t, ep)
	entries := fs.NewFilesystemClient(connection)
	transfer := pb.NewFileTransferClient(connection)
	exec := func(user, script string) string {
		t.Helper()
		result, err := backend.Exec(ctx, d.RuntimeID, core.Command{Path: "/bin/sh", Args: []string{"-ec", script}, User: user})
		if err != nil || result.ExitCode != 0 {
			t.Fatalf("fixture %q: %v (exit %d): %s", script, err, result.ExitCode, result.Stdout+result.Stderr)
		}
		return strings.TrimSpace(result.Stdout)
	}
	legacyRead := func(path string) (string, error) {
		content, _, err := readFile(legacy, &sandboxv1.ReadFileRequest{Path: path})
		return string(content), err
	}
	grantRead := func(path string) (string, error) {
		stream, err := transfer.ReadFile(ctx, &pb.RangeReadRequest{Path: path})
		if err != nil {
			return "", err
		}
		content := []byte{}
		for {
			message, err := stream.Recv()
			if err == io.EOF {
				return string(content), nil
			}
			if err != nil {
				return "", err
			}
			content = append(content, message.GetChunk()...)
		}
	}
	legacyExists := func(path string) bool {
		t.Helper()
		reply, err := legacy.Stat(ctx, &sandboxv1.StatRequest{Path: path})
		if err != nil {
			t.Fatalf("legacy stat %s: %v", path, err)
		}
		return reply.GetExists()
	}
	grantEntry := func(path string) (*fs.EntryInfo, error) {
		reply, err := entries.Stat(ctx, &fs.StatRequest{Path: path})
		if err != nil {
			return nil, err
		}
		return reply.GetEntry(), nil
	}
	exec("0:0", `set -e
mkdir -p /work/c2
printf 'root only\n' > /work/c2/root-only.txt && chmod 600 /work/c2/root-only.txt
mkdir /work/c2/root-dir && printf 'hidden\n' > /work/c2/root-dir/hidden.txt && chmod 700 /work/c2/root-dir
printf 'target\n' > /work/c2/target.txt && chmod 640 /work/c2/target.txt
ln -s target.txt /work/c2/link
ln -s absent /work/c2/dead
mkfifo /work/c2/pipe
printf 'tmpfs\n' > /dev/shm/c2.txt
ln -s absent /dev/shm/dead
printf 'keep\n' > /work/c2/old.txt
chown 33:33 /work/c2 /work/c2/target.txt`)

	// A file that only root can read: the legacy read acts as root, the
	// grant read as the grant user. Both stats see the entry.
	if !legacyExists("/work/c2/root-only.txt") {
		t.Fatal("the legacy stat does not see a root-only file")
	}
	if content, err := legacyRead("/work/c2/root-only.txt"); err != nil || content != "root only\n" {
		t.Fatalf("the legacy read does not act as root: %q %v", content, err)
	}
	if entry, err := grantEntry("/work/c2/root-only.txt"); err != nil || entry.GetSize() != int64(len("root only\n")) || entry.GetMode() != 0o600 {
		t.Fatalf("the grant stat of a root-only file: %v %v", entry, err)
	}
	if _, err := grantRead("/work/c2/root-only.txt"); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("the grant read does not act as the grant user: %v", err)
	}
	// A path below a directory that only root can search: the legacy stat
	// sees through, the grant stat fails with an internal error.
	if !legacyExists("/work/c2/root-dir/hidden.txt") {
		t.Fatal("the legacy stat does not see a file below a root-only directory")
	}
	if entry, err := grantEntry("/work/c2/root-dir/hidden.txt"); err == nil || status.Code(err) != codes.Internal {
		t.Fatalf("the grant stat below a root-only directory: %v %v", entry, err)
	}

	// procfs: the daemon cannot see it, the helper sees it and refuses it.
	if legacyExists("/proc/version") {
		t.Fatal("the legacy stat sees a procfs file")
	}
	if _, err := legacyRead("/proc/version"); status.Code(err) != codes.NotFound {
		t.Fatalf("the legacy read of a procfs file: %v", err)
	}
	if entry, err := grantEntry("/proc/version"); err != nil || entry.GetType() != fs.FileType_FILE_TYPE_FILE || entry.GetSize() != 0 {
		t.Fatalf("the grant stat of a procfs file: %v %v", entry, err)
	}
	if _, err := grantRead("/proc/version"); status.Code(err) != codes.Unimplemented || !strings.Contains(status.Convert(err).Message(), "mode virtual-file") {
		t.Fatalf("the grant read of a procfs file: %v", err)
	}
	// tmpfs: the daemon cannot see it, the helper reads and writes it.
	if legacyExists("/dev/shm/c2.txt") {
		t.Fatal("the legacy stat sees a tmpfs file")
	}
	if _, err := legacyRead("/dev/shm/c2.txt"); status.Code(err) != codes.NotFound {
		t.Fatalf("the legacy read of a tmpfs file: %v", err)
	}
	if _, err := writeFile(legacy, "/dev/shm/c2-legacy.txt", 1, []byte("x")); status.Code(err) != codes.Internal {
		t.Fatalf("the legacy write to a tmpfs path: %v", err)
	}
	if content, err := grantRead("/dev/shm/c2.txt"); err != nil || content != "tmpfs\n" {
		t.Fatalf("the grant read of a tmpfs file: %q %v", content, err)
	}
	sendBatch(t, ctx, transfer, codes.OK, header("/dev/shm/c2-grant.txt", 1), chunk("y"), endFile())
	if content, err := grantRead("/dev/shm/c2-grant.txt"); err != nil || content != "y" {
		t.Fatalf("the grant write to a tmpfs path: %q %v", content, err)
	}

	// A link: the legacy stat reports its target, the grant entry is the
	// link itself, with its target's type and mode and its own length. A
	// dangling link does not exist for the legacy stat and has no type for
	// the grant stat.
	if reply, err := legacy.Stat(ctx, &sandboxv1.StatRequest{Path: "/work/c2/link"}); err != nil || !reply.GetExists() || reply.GetSize() != int64(len("target\n")) || reply.GetMode() != 0o640 {
		t.Fatalf("the legacy stat of a link: %v %v", reply, err)
	}
	entry, err := grantEntry("/work/c2/link")
	if err != nil || !entry.GetIsSymlink() || entry.GetType() != fs.FileType_FILE_TYPE_FILE || entry.GetSize() != int64(len("target.txt")) || entry.GetMode() != 0o640 || entry.GetSymlinkTarget() != "/work/c2/target.txt" {
		t.Fatalf("the grant stat of a link: %v %v", entry, err)
	}
	if legacyExists("/work/c2/dead") {
		t.Fatal("the legacy stat sees a dangling link")
	}
	if entry, err := grantEntry("/work/c2/dead"); err != nil || !entry.GetIsSymlink() || entry.GetType() != fs.FileType_FILE_TYPE_UNSPECIFIED || entry.GetMode() != 0 {
		t.Fatalf("the grant stat of a dangling link: %v %v", entry, err)
	}
	// A write through the link replaces the target and keeps the mode, on
	// both paths. A dangling link as destination gets a new file below the
	// legacy write, and FAILED_PRECONDITION below the grant write.
	if reply, err := writeFile(legacy, "/work/c2/link", 4, []byte("one\n")); err != nil || reply.GetCreated() {
		t.Fatalf("the legacy write through a link: %v %v", reply, err)
	}
	if exec("0:0", "cat /work/c2/target.txt; stat -c %a /work/c2/target.txt; test -L /work/c2/link") != "one\n640" {
		t.Fatal("the legacy write through a link changed the link or the mode")
	}
	sendBatch(t, ctx, transfer, codes.OK, header("/work/c2/link", 4), chunk("two\n"), endFile())
	if exec("0:0", "cat /work/c2/target.txt; stat -c %a /work/c2/target.txt; test -L /work/c2/link") != "two\n640" {
		t.Fatal("the grant write through a link changed the link or the mode")
	}
	if reply, err := writeFile(legacy, "/work/c2/dead", 7, []byte("legacy\n")); err != nil || !reply.GetCreated() {
		t.Fatalf("the legacy write to a dangling link: %v %v", reply, err)
	}
	if exec("0:0", "test ! -L /work/c2/absent && cat /work/c2/absent") != "legacy" {
		t.Fatal("the legacy write to a dangling link did not create the target")
	}
	sendBatch(t, ctx, transfer, codes.FailedPrecondition, header("/dev/shm/dead", 1), chunk("x"), endFile())
	if exec("0:0", "test -L /dev/shm/dead && test ! -e /dev/shm/absent") != "" {
		t.Fatal("the grant write to a dangling link changed the sandbox")
	}

	// A FIFO and a directory: both stats see the directory. The legacy stat
	// reports a FIFO as other; the grant entry reports it as a file, with
	// the mode text of a FIFO.
	if reply, err := legacy.Stat(ctx, &sandboxv1.StatRequest{Path: "/work/c2"}); err != nil || reply.GetType() != sandboxv1.FileType_FILE_TYPE_DIRECTORY {
		t.Fatalf("the legacy stat of a directory: %v %v", reply, err)
	}
	if entry, err := grantEntry("/work/c2"); err != nil || entry.GetType() != fs.FileType_FILE_TYPE_DIRECTORY {
		t.Fatalf("the grant stat of a directory: %v %v", entry, err)
	}
	if _, err := legacyRead("/work/c2"); status.Code(err) != codes.FailedPrecondition {
		t.Fatalf("the legacy read of a directory: %v", err)
	}
	if _, err := grantRead("/work/c2"); status.Code(err) != codes.FailedPrecondition {
		t.Fatalf("the grant read of a directory: %v", err)
	}
	if reply, err := legacy.Stat(ctx, &sandboxv1.StatRequest{Path: "/work/c2/pipe"}); err != nil || reply.GetType() != sandboxv1.FileType_FILE_TYPE_OTHER {
		t.Fatalf("the legacy stat of a FIFO: %v %v", reply, err)
	}
	if entry, err := grantEntry("/work/c2/pipe"); err != nil || entry.GetType() != fs.FileType_FILE_TYPE_FILE || !strings.HasPrefix(entry.GetPermissions(), "p") {
		t.Fatalf("the grant stat of a FIFO: %v %v", entry, err)
	}
	// Both reads refuse a FIFO before they open it, so neither call blocks.
	if _, err := legacyRead("/work/c2/pipe"); status.Code(err) != codes.FailedPrecondition {
		t.Fatalf("the legacy read of a FIFO: %v", err)
	}
	if _, err := grantRead("/work/c2/pipe"); status.Code(err) != codes.FailedPrecondition {
		t.Fatalf("the grant read of a FIFO: %v", err)
	}
	// A path below a file does not exist for the legacy stat. The grant stat
	// fails with an internal error.
	if legacyExists("/work/c2/target.txt/x") {
		t.Fatal("the legacy stat sees a path below a file")
	}
	if _, err := grantEntry("/work/c2/target.txt/x"); err == nil || status.Code(err) != codes.Internal {
		t.Fatalf("the grant stat of a path below a file: %v", err)
	}
	// A write into a directory that the grant user cannot write gives
	// PERMISSION_DENIED on both paths. The legacy text is "permission
	// denied". The grant text is the text of the helper.
	if reply, err := writeFile(legacy, "/work/c2/root-dir/new.txt", 1, []byte("x")); status.Code(err) != codes.PermissionDenied || status.Convert(err).Message() != "permission denied" {
		t.Fatalf("the legacy write into a root-only directory: %v %v", reply, err)
	}
	w, err := transfer.WriteFiles(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// The server can refuse the write before it reads the stream. After
	// io.EOF from Send, CloseAndRecv holds the status.
	for _, frame := range []*pb.WriteFilesRequest{header("/work/c2/root-dir/new.txt", 1), chunk("x"), endFile()} {
		if err := w.Send(frame); err == io.EOF {
			break
		} else if err != nil {
			break
		}
	}
	if _, err := w.CloseAndRecv(); status.Code(err) != codes.PermissionDenied || !strings.Contains(status.Convert(err).Message(), "permission denied") {
		t.Fatalf("the grant write into a root-only directory: %v", err)
	}

	// A new file gets 0644 from both writes. A file with its setuid bit
	// keeps its mode from both writes.
	if _, err := writeFile(legacy, "/work/c2/new-legacy.txt", 1, []byte("a")); err != nil {
		t.Fatal(err)
	}
	sendBatch(t, ctx, transfer, codes.OK, header("/work/c2/new-grant.txt", 1), chunk("b"), endFile())
	if modes := exec("0:0", "stat -c %a /work/c2/new-legacy.txt /work/c2/new-grant.txt"); modes != "644\n644" {
		t.Fatalf("the mode of a new file: %q", modes)
	}
	exec("0:0", "chmod 4640 /work/c2/target.txt")
	if reply, err := writeFile(legacy, "/work/c2/link", 4, []byte("one\n")); err != nil || reply.GetCreated() {
		t.Fatalf("the legacy write through a link: %v %v", reply, err)
	}
	if mode := exec("0:0", "stat -c %a /work/c2/target.txt"); mode != "4640" {
		t.Fatalf("the legacy write lost the setuid bit: %q", mode)
	}
	sendBatch(t, ctx, transfer, codes.OK, header("/work/c2/link", 4), chunk("two\n"), endFile())
	if mode := exec("0:0", "stat -c %a /work/c2/target.txt"); mode != "4640" {
		t.Fatalf("the grant write lost the setuid bit: %q", mode)
	}
	// A grant write that ends before its declared size changes nothing.
	sendBatch(t, ctx, transfer, codes.InvalidArgument, header("/work/c2/old.txt", 9), chunk("bad"), endFile())
	if content, err := grantRead("/work/c2/old.txt"); err != nil || content != "keep\n" {
		t.Fatalf("a failed grant write changed the file: %q %v", content, err)
	}
}
