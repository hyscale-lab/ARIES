//go:build integration

package grpc

// The grant file calls act as the execution user in the sandbox, through the
// guest helper. This test runs them with a non-root grant on files that show
// each rule of the guide: the user, the mount type, a link, a FIFO and the
// mode of a written file.

import (
	"context"
	"io"
	"strings"
	"testing"

	fs "github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/filesystem"
	pb "github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/transfer"
	"github.com/hyscale-lab/aries/pkg/bridge/target"
	"github.com/hyscale-lab/aries/pkg/core"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestDockerGrantFileCalls(t *testing.T) {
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

	// A file that only root can read: the stat sees the entry, and the read
	// acts as the grant user.
	if entry, err := grantEntry("/work/c2/root-only.txt"); err != nil || entry.GetSize() != int64(len("root only\n")) || entry.GetMode() != 0o600 {
		t.Fatalf("the grant stat of a root-only file: %v %v", entry, err)
	}
	if _, err := grantRead("/work/c2/root-only.txt"); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("the grant read does not act as the grant user: %v", err)
	}
	// A path below a directory that only root can search: the stat fails
	// with an internal error.
	if entry, err := grantEntry("/work/c2/root-dir/hidden.txt"); err == nil || status.Code(err) != codes.Internal {
		t.Fatalf("the grant stat below a root-only directory: %v %v", entry, err)
	}
	// procfs: the helper sees the entry and refuses to read a virtual file.
	if entry, err := grantEntry("/proc/version"); err != nil || entry.GetType() != fs.FileType_FILE_TYPE_FILE || entry.GetSize() != 0 {
		t.Fatalf("the grant stat of a procfs file: %v %v", entry, err)
	}
	if _, err := grantRead("/proc/version"); status.Code(err) != codes.Unimplemented || !strings.Contains(status.Convert(err).Message(), "mode virtual-file") {
		t.Fatalf("the grant read of a procfs file: %v", err)
	}
	// tmpfs: the helper reads and writes it.
	if content, err := grantRead("/dev/shm/c2.txt"); err != nil || content != "tmpfs\n" {
		t.Fatalf("the grant read of a tmpfs file: %q %v", content, err)
	}
	sendBatch(t, ctx, transfer, codes.OK, header("/dev/shm/c2-grant.txt", 1), chunk("y"), endFile())
	if content, err := grantRead("/dev/shm/c2-grant.txt"); err != nil || content != "y" {
		t.Fatalf("the grant write to a tmpfs path: %q %v", content, err)
	}
	// A link: the entry is the link itself, with the type and mode of its
	// target and its own length. A dangling link has no type.
	if entry, err := grantEntry("/work/c2/link"); err != nil || !entry.GetIsSymlink() || entry.GetType() != fs.FileType_FILE_TYPE_FILE || entry.GetSize() != int64(len("target.txt")) || entry.GetMode() != 0o640 || entry.GetSymlinkTarget() != "/work/c2/target.txt" {
		t.Fatalf("the grant stat of a link: %v %v", entry, err)
	}
	if entry, err := grantEntry("/work/c2/dead"); err != nil || !entry.GetIsSymlink() || entry.GetType() != fs.FileType_FILE_TYPE_UNSPECIFIED || entry.GetMode() != 0 {
		t.Fatalf("the grant stat of a dangling link: %v %v", entry, err)
	}
	// A write through the link replaces the target and keeps the mode. A
	// dangling link as destination gives FAILED_PRECONDITION.
	sendBatch(t, ctx, transfer, codes.OK, header("/work/c2/link", 4), chunk("two\n"), endFile())
	if exec("0:0", "cat /work/c2/target.txt; stat -c %a /work/c2/target.txt; test -L /work/c2/link") != "two\n640" {
		t.Fatal("the grant write through a link changed the link or the mode")
	}
	sendBatch(t, ctx, transfer, codes.FailedPrecondition, header("/dev/shm/dead", 1), chunk("x"), endFile())
	if exec("0:0", "test -L /dev/shm/dead && test ! -e /dev/shm/absent") != "" {
		t.Fatal("the grant write to a dangling link changed the sandbox")
	}
	// A FIFO and a directory: the stat of the directory is a directory. The
	// entry of a FIFO is a file, with the mode text of a FIFO.
	if entry, err := grantEntry("/work/c2"); err != nil || entry.GetType() != fs.FileType_FILE_TYPE_DIRECTORY {
		t.Fatalf("the grant stat of a directory: %v %v", entry, err)
	}
	if _, err := grantRead("/work/c2"); status.Code(err) != codes.FailedPrecondition {
		t.Fatalf("the grant read of a directory: %v", err)
	}
	if entry, err := grantEntry("/work/c2/pipe"); err != nil || entry.GetType() != fs.FileType_FILE_TYPE_FILE || !strings.HasPrefix(entry.GetPermissions(), "p") {
		t.Fatalf("the grant stat of a FIFO: %v %v", entry, err)
	}
	// The read refuses a FIFO before it opens it, so the call does not block.
	if _, err := grantRead("/work/c2/pipe"); status.Code(err) != codes.FailedPrecondition {
		t.Fatalf("the grant read of a FIFO: %v", err)
	}
	// A path below a file fails with an internal error.
	if _, err := grantEntry("/work/c2/target.txt/x"); err == nil || status.Code(err) != codes.Internal {
		t.Fatalf("the grant stat of a path below a file: %v", err)
	}
	// A write into a directory that the grant user cannot write gives
	// PERMISSION_DENIED with the text of the helper.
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
	// A new file gets 0644. A file with its setuid bit keeps its mode.
	sendBatch(t, ctx, transfer, codes.OK, header("/work/c2/new-grant.txt", 1), chunk("b"), endFile())
	if mode := exec("0:0", "stat -c %a /work/c2/new-grant.txt"); mode != "644" {
		t.Fatalf("the mode of a new file: %q", mode)
	}
	exec("0:0", "chmod 4640 /work/c2/target.txt")
	sendBatch(t, ctx, transfer, codes.OK, header("/work/c2/link", 4), chunk("two\n"), endFile())
	if mode := exec("0:0", "stat -c %a /work/c2/target.txt"); mode != "4640" {
		t.Fatalf("the grant write lost the setuid bit: %q", mode)
	}
	// A write that ends before its declared size changes nothing.
	sendBatch(t, ctx, transfer, codes.InvalidArgument, header("/work/c2/old.txt", 9), chunk("bad"), endFile())
	if content, err := grantRead("/work/c2/old.txt"); err != nil || content != "keep\n" {
		t.Fatalf("a failed grant write changed the file: %q %v", content, err)
	}
	// A final write and read whose digests must match sha256sum in the sandbox.
	const digestContent = "digest-check"
	sendBatch(t, ctx, transfer, codes.OK, header("/work/c2/digest.txt", int64(len(digestContent))), chunk(digestContent), endFile())
	if content, err := grantRead("/work/c2/digest.txt"); err != nil || content != digestContent {
		t.Fatalf("digest fixture: %q %v", content, err)
	}
	stop(t, m)
	records := readToolCalls(t, ep.LogPaths[0])
	sandboxSHA := func(path string) string {
		fields := strings.Fields(exec("0:0", "sha256sum "+path))
		if len(fields) != 2 {
			t.Fatalf("sha256sum %s: %v", path, fields)
		}
		return fields[0]
	}
	for _, file := range []struct{ op, path string }{
		{"WriteFiles", "/work/c2/digest.txt"},
		{"ReadFile", "/work/c2/digest.txt"},
	} {
		got := lastFileDigest(t, records, file.op, file.path)
		if want := sandboxSHA(file.path); got != want {
			t.Fatalf("%s digest for %s: record %s, sandbox %s", file.op, file.path, got, want)
		}
	}
}
