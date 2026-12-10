// Package taskfile reads file metadata and bytes inside a task runtime.
package taskfile

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/deployment"
)

// statScript prints a path's size and raw mode, following a symlink. A path
// under a file or a dangling symlink does not exist, as to `[ -e ]`.
const statScript = `export LC_ALL=C
stat -L -c '%s %f' -- "$1" && exit 0
[ -e "$1" ] && exit 1
exit 66`

// openScript prints the stat line, then the content of a regular file. A
// directory or another non-regular path gives only the stat line.
const openScript = `export LC_ALL=C
regular() { [ $((0x${1#* } & 0170000)) -eq 32768 ]; }
if [ ! -f "$1" ]; then
  i=$(stat -L -c '%s %f' -- "$1") || exit 66
  if ! regular "$i"; then printf '%s\n' "$i"; exit; fi
fi
read_open_file() {
  i=$(stat -L -c '%s %f' /proc/self/fd/0) || exit 1
  printf '%s\n' "$i" || exit 1
  regular "$i" || exit 0
  exec cat
}
read_open_file <"$1" || exit 66`

// ParseStat reads `stat -c '%s %f'`: a decimal size and the raw mode in hex.
func ParseStat(output string) (deployment.FileInfo, error) {
	fields := strings.Fields(output)
	if len(fields) != 2 {
		return deployment.FileInfo{}, fmt.Errorf("unexpected stat output %q", output)
	}
	size, err := strconv.ParseInt(fields[0], 10, 64)
	if err != nil {
		return deployment.FileInfo{}, fmt.Errorf("parse stat size: %w", err)
	}
	raw, err := strconv.ParseUint(fields[1], 16, 32)
	if err != nil {
		return deployment.FileInfo{}, fmt.Errorf("parse stat mode: %w", err)
	}
	mode := fs.FileMode(raw & 0o777)
	switch raw & 0o170000 {
	case 0o100000:
	case 0o040000:
		mode |= fs.ModeDir
	case 0o120000:
		mode |= fs.ModeSymlink
	default:
		mode |= fs.ModeIrregular
	}
	return deployment.FileInfo{Size: size, Mode: mode}, nil
}

// fileInfo adapts runtime metadata to fs.FileInfo.
type fileInfo struct {
	name string
	stat deployment.FileInfo
}

func (f fileInfo) Name() string       { return f.name }
func (f fileInfo) Size() int64        { return f.stat.Size }
func (f fileInfo) Mode() fs.FileMode  { return f.stat.Mode }
func (f fileInfo) ModTime() time.Time { return time.Time{} }
func (f fileInfo) IsDir() bool        { return f.stat.Mode.IsDir() }
func (f fileInfo) Sys() any           { return nil }

// Run streams a fixed file command in the runtime as the specified user.
type Run func(context.Context, string, core.Command, io.Reader, io.Writer, io.Writer) (core.CommandResult, error)

// Keep only small status messages in memory. File bytes go directly to the pipe.
type statusBuffer struct{ bytes.Buffer }

func (b *statusBuffer) Write(p []byte) (int, error) {
	if len(p) > (64<<10)-b.Len() {
		return 0, errors.New("file command status exceeds 64 KiB")
	}
	return b.Buffer.Write(p)
}

func run(ctx context.Context, exec Run, id, name, user, script, label string, stdout io.Writer) error {
	if !path.IsAbs(name) || strings.ContainsRune(name, 0) {
		return errors.New("path must be absolute and NUL-free")
	}
	var stderr statusBuffer
	// Let the runtime resolve symlinks and check directory access at every component, including "..".
	result, err := exec(ctx, id, core.Command{Path: "/bin/sh", Args: []string{"-c", script, label, name}, User: user}, nil, stdout, &stderr)
	if err != nil {
		return err
	}
	if result.ExitCode == 0 {
		return nil
	}
	return fileFailure(label, result.ExitCode, stderr.String())
}

func Stat(ctx context.Context, exec Run, id, name, user string) (fs.FileInfo, error) {
	var output statusBuffer
	if err := run(ctx, exec, id, name, user, statScript, "aries-stat", &output); err != nil {
		return nil, err
	}
	stat, err := ParseStat(output.String())
	if err != nil {
		return nil, err
	}
	return fileInfo{name: path.Base(name), stat: stat}, nil
}

func Open(ctx context.Context, exec Run, id, name, user string) (io.ReadCloser, fs.FileInfo, error) {
	ctx, cancel := context.WithCancel(ctx)
	r, w := io.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = w.CloseWithError(run(ctx, exec, id, name, user, openScript, "aries-read", w))
	}()
	stream := &readStream{Reader: bufio.NewReader(r), pipe: r, cancel: cancel, done: done}
	line, err := stream.ReadSlice('\n')
	if err != nil {
		_ = stream.Close()
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return nil, nil, err
	}
	stat, err := ParseStat(string(line))
	if err != nil {
		_ = stream.Close()
		return nil, nil, err
	}
	return stream, fileInfo{name: path.Base(name), stat: stat}, nil
}

type readStream struct {
	*bufio.Reader
	pipe   *io.PipeReader
	cancel context.CancelFunc
	done   <-chan struct{}
}

func (s *readStream) Close() error {
	s.cancel()
	err := s.pipe.Close()
	<-s.done
	return err
}
