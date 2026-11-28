package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"github.com/hyscale-lab/aries/pkg/core"
	"io"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// One descriptor supplies the read size and bytes. Do not open a FIFO for reading.
const fileProgram = `import os,sys,stat,tempfile,shutil
op,p=sys.argv[1:3]
try:
 if op=="write":
  p=os.path.realpath(p)
  try:
   s=os.stat(p)
   if stat.S_ISDIR(s.st_mode): sys.exit(21)
   if not stat.S_ISREG(s.st_mode): sys.exit(95)
   if not os.access(p,os.W_OK): sys.exit(13)
   mode=stat.S_IMODE(s.st_mode); created=0
  except FileNotFoundError: mode=0o644; created=1
  d=os.path.dirname(p); os.makedirs(d,mode=0o755,exist_ok=True)
  fd,tmp=tempfile.mkstemp(dir=d)
  try:
   with os.fdopen(fd,"wb") as f:
    shutil.copyfileobj(sys.stdin.buffer,f)
    if f.tell()!=int(sys.argv[3]): sys.exit(22)
    os.fchmod(f.fileno(),mode)
   os.replace(tmp,p)
  finally:
   if os.path.exists(tmp): os.unlink(tmp)
  print(created)
 else:
  s=os.stat(p)
  if op=="open" and stat.S_ISREG(s.st_mode):
   with open(p,"rb",opener=lambda p,f: os.open(p,f|os.O_NONBLOCK)) as f:
    s=os.fstat(f.fileno()); print(s.st_mode,s.st_size,flush=True)
    if stat.S_ISREG(s.st_mode): shutil.copyfileobj(f,sys.stdout.buffer)
  else: print(s.st_mode,s.st_size)
except OSError as e: sys.exit(e.errno if 0<e.errno<126 else 125)
`

type info struct {
	name string
	size int64
	mode fs.FileMode
}

func (i info) Name() string       { return i.name }
func (i info) Size() int64        { return i.size }
func (i info) Mode() fs.FileMode  { return i.mode }
func (i info) ModTime() time.Time { return time.Time{} }
func (i info) IsDir() bool        { return i.mode.IsDir() }
func (i info) Sys() any           { return nil }
func (g *guest) file(ctx context.Context, op, path string, in io.Reader, out io.Writer) error {
	if !filepath.IsAbs(path) || strings.ContainsRune(path, 0) {
		return fs.ErrInvalid
	}
	args := []string{"-c", fileProgram, op, path}
	if b, ok := in.(*bytes.Reader); ok {
		args = append(args, strconv.Itoa(b.Len()))
	}
	res, err := g.exec(ctx, op, core.Command{Path: "python3", Args: args, Dir: g.Workdir()}, in, out, io.Discard)
	if err != nil {
		return err
	}
	if res.ExitCode != 0 {
		return syscall.Errno(res.ExitCode)
	}
	return nil
}
func header(path, line string) (fs.FileInfo, error) {
	parts := strings.Fields(line)
	if len(parts) != 2 {
		return nil, errors.New("invalid guest file header")
	}
	m, e := strconv.ParseUint(parts[0], 10, 32)
	n, f := strconv.ParseInt(parts[1], 10, 64)
	if e != nil || f != nil || n < 0 {
		return nil, errors.New("invalid guest stat")
	}
	mode := fs.FileMode(m & 0777)
	switch m & syscall.S_IFMT {
	case syscall.S_IFREG:
	case syscall.S_IFDIR:
		mode |= fs.ModeDir
	case syscall.S_IFIFO:
		mode |= fs.ModeNamedPipe
	case syscall.S_IFSOCK:
		mode |= fs.ModeSocket
	default:
		mode |= fs.ModeDevice
	}
	return info{filepath.Base(path), n, mode}, nil
}
func (g *guest) StatFile(ctx context.Context, path string) (fs.FileInfo, error) {
	var b bytes.Buffer
	if err := g.file(ctx, "stat", path, nil, &b); err != nil {
		return nil, err
	}
	return header(path, b.String())
}

type readHandle struct {
	*bufio.Reader
	close func() error
}

func (r readHandle) Close() error { return r.close() }
func (g *guest) OpenFile(ctx context.Context, path string) (io.ReadCloser, fs.FileInfo, error) {
	r, w := io.Pipe()
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); w.CloseWithError(g.file(ctx, "open", path, nil, w)) }()
	reader := bufio.NewReader(r)
	rd := readHandle{reader, func() error {
		// A bounded gRPC read can finish before envd reports process exit.
		// The parent context still cancels a blocked transfer during the drain.
		_, err := io.Copy(io.Discard, reader)
		cancel()
		r.Close()
		<-done
		return err
	}}
	line, err := rd.ReadString('\n')
	if err != nil {
		rd.Close()
		return nil, nil, err
	}
	i, err := header(path, line)
	if err != nil {
		rd.Close()
		return nil, nil, err
	}
	return rd, i, nil
}
func (g *guest) WriteFile(ctx context.Context, path string, in io.Reader, size int64) (bool, error) {
	if size < 0 || size > 64<<20 {
		return false, errors.New("unsupported guest write size")
	}
	data, err := io.ReadAll(io.LimitReader(in, size+1))
	if err != nil {
		return false, err
	}
	if int64(len(data)) != size {
		return false, fmt.Errorf("write length differs from %d", size)
	}
	var b bytes.Buffer
	if err := g.file(ctx, "write", path, bytes.NewReader(data), &b); err != nil {
		return false, err
	}
	switch b.String() {
	case "1\n":
		return true, nil
	case "0\n":
		return false, nil
	}
	return false, errors.New("missing write acknowledgement")
}
