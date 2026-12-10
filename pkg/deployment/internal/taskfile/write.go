package taskfile

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/hyscale-lab/aries/pkg/core"
)

// Exit codes the scripts choose. kubectl itself exits 1 on its own failures.
const (
	notDirectoryExit = 20 // ENOTDIR
	isDirectoryExit  = 21 // EISDIR
	missingExit      = 66 // sysexits' EX_NOINPUT
	refusedExit      = 77 // sysexits' EX_NOPERM
)

// prepareScript resolves a symlinked target, refuses what the user could not
// write, creates the missing parents 0755, and prints NUL-separated: created
// (1 or 0), the mode to keep, the resolved target and its directory.
const prepareScript = `export LC_ALL=C
umask 022
t=$1
links=0
while [ -L "$t" ]; do
  links=$((links + 1))
  [ "$links" -le 40 ] || exit 1
  link=$(readlink -- "$t" && printf .) || exit 1
  link=${link%??}
  case "$link" in /*) t=$link;; *) t=${t%/*}/$link;; esac
done
[ -d "$t" ] && exit 21
case "$t" in */) exit 20;; esac
d=${t%/*}; d=${d:-/}; b=$d
while [ ! -e "$b" ]; do b=${b%/*}; b=${b:-/}; done
[ -d "$b" ] || exit 20
[ -w "$b" ] && [ -x "$b" ] || exit 77
mkdir -p -- "$d" || exit 1
c=1 m=644
if [ -e "$t" ]; then [ -w "$t" ] || exit 77; c=0; m=$(stat -L -c %a -- "$t") || exit 1; fi
printf '%s\0%s\0%s\0%s\0' "$c" "$m" "$t" "$d"`

// A private directory also protects the data when the parent has a default ACL.
const streamScript = `umask 077
mkdir -m 700 -- "$1" && { chmod 600 -- "$1/data" && cat; } >"$1/data"`

// renameScript moves the temporary into place only when it holds exactly the
// expected size, against a stream that kubectl cut short.
const renameScript = `n=$(wc -c <"$1/data") && [ "$n" -eq "$3" ] &&
chmod -- "$4" "$1/data" && mv -fT -- "$1/data" "$2"`

// Write replaces or creates a runtime file with exactly content, as Docker's
// WriteFile does: a symlink is followed, an existing file keeps its mode, a
// new one gets 0644, and parents are created 0755. The bytes land under a
// temporary name in the target's directory and one rename makes them visible.
// What the user could not write gives fs.ErrPermission. Parents created
// before a failed write remain.
func Write(ctx context.Context, exec Run, cleanupTimeout time.Duration, id, name string, content io.Reader, size int64, execUser string) (bool, error) {
	if !path.IsAbs(name) || strings.ContainsRune(name, 0) {
		return false, errors.New("path must be absolute and NUL-free")
	}
	if name == "/" {
		return false, syscall.EISDIR
	}
	var prepared, stderr statusBuffer
	result, err := exec(ctx, id, core.Command{Path: "/bin/sh", Args: []string{"-c", prepareScript, "aries-write", name}, User: execUser}, nil, &prepared, &stderr)
	// An exec error stands alone, so a cancel stays a pure cancellation.
	if err != nil {
		return false, fmt.Errorf("prepare runtime file: %w", err)
	}
	if result.ExitCode != 0 {
		return false, fileFailure("prepare runtime file", result.ExitCode, stderr.String())
	}
	fields := strings.Split(prepared.String(), "\x00")
	if len(fields) != 5 || fields[4] != "" {
		return false, fmt.Errorf("prepare runtime file: unexpected output %q", prepared.String())
	}
	created, mode, target, directory := fields[0] == "1", fields[1], fields[2], fields[3]

	// Do not clean the directory. A symlink before ".." changes its meaning.
	temporary := directory + "/.aries-tmp-" + rand.Text()
	removeTemporary := func() {
		cleanup, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
		defer cancel()
		_, _ = exec(cleanup, id, core.Command{Path: "/bin/sh", Args: []string{"-c", `rm -f -- "$1/data" && rmdir -- "$1"`, "aries-write-cleanup", temporary}, User: execUser}, nil, nil, nil)
	}
	defer removeTemporary()
	streamReader, streamWriter := io.Pipe()
	streamErr := make(chan error, 1)
	go func() {
		writeErr := CopyExact(streamWriter, content, size)
		_ = streamWriter.CloseWithError(writeErr)
		streamErr <- writeErr
	}()
	stderr.Reset()
	result, err = exec(ctx, id, core.Command{Path: "/bin/sh", Args: []string{"-c", streamScript, "aries-write-stream", temporary}, User: execUser}, streamReader, nil, &stderr)
	_ = streamReader.Close()
	copyErr := <-streamErr
	if ctxErr := ctx.Err(); ctxErr != nil {
		// Cancelled during the stream or before the rename, e.g. by
		// revocation: the write must not land.
		return false, ctxErr
	}
	if err == nil && result.ExitCode != 0 {
		err = fmt.Errorf("exit %d: %s", result.ExitCode, strings.TrimSpace(stderr.String()))
	}
	if err = errors.Join(err, copyErr); err != nil {
		return false, fmt.Errorf("write runtime file: %w", err)
	}
	// A rename that started runs to its end on its own bounded context, so
	// the call reports whether the file landed.
	renameCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer cancel()
	stderr.Reset()
	result, err = exec(renameCtx, id, core.Command{
		Path: "/bin/sh", User: execUser,
		Args: []string{"-c", renameScript, "aries-write-rename", temporary, target, strconv.FormatInt(size, 10), mode},
	}, nil, nil, &stderr)
	if err != nil {
		return false, fmt.Errorf("rename runtime file into place: %w", err)
	}
	if result.ExitCode != 0 {
		return false, fmt.Errorf("rename runtime file into place: exit %d: %s", result.ExitCode, strings.TrimSpace(stderr.String()))
	}
	return created, nil
}

// CopyExact requires size bytes and a clean EOF before a writer can publish.
func CopyExact(dst io.Writer, src io.Reader, size int64) error {
	// CopyN discards source errors that arrive with the last requested bytes.
	n, err := io.Copy(dst, io.LimitReader(src, size))
	if err != nil {
		return err
	}
	if n != size {
		return io.ErrUnexpectedEOF
	}
	var extra [1]byte
	_, err = io.ReadFull(src, extra[:])
	switch err {
	case io.EOF:
		return nil
	case nil:
		return errors.New("content is longer than its size")
	default:
		return err
	}
}

// fileFailure maps a script's exit code to the errors the target contract
// names. A missing path reports Permission denied only through stat's stderr.
func fileFailure(action string, code int, stderr string) error {
	switch code {
	case missingExit:
		message := strings.TrimSpace(stderr)
		message = strings.TrimSuffix(message, "\ncommand terminated with exit code 66")
		switch {
		case strings.HasSuffix(message, ": Permission denied"):
			return fmt.Errorf("%s: %w", action, fs.ErrPermission)
		case strings.HasSuffix(message, ": No such file or directory"), strings.HasSuffix(message, ": Not a directory"):
			return fmt.Errorf("%s: %w", action, fs.ErrNotExist)
		}
	case refusedExit:
		return fmt.Errorf("%s: %w", action, fs.ErrPermission)
	case isDirectoryExit:
		return fmt.Errorf("%s: %w", action, syscall.EISDIR)
	case notDirectoryExit:
		return fmt.Errorf("%s: %w", action, syscall.ENOTDIR)
	}
	return fmt.Errorf("%s: exit %d: %s", action, code, strings.TrimSpace(stderr))
}
