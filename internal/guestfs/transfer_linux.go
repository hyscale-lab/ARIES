package guestfs

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
	"google.golang.org/grpc/codes"
)

func validMetadata(values map[string]string) bool {
	const maxKey = 246
	const budget = 4096
	const first, last = ' ', '~'
	total := 0
	for key, value := range values {
		total += len(prefix) + len(key) + len(value)
		if len(key) == 0 || len(key) > maxKey || total > budget {
			return false
		}
		for _, c := range key + value {
			if c < first || c > last {
				return false
			}
		}
	}
	return true
}

type stage struct {
	file         *os.File
	owned, entry os.FileInfo
	target       string
	original     os.FileInfo
	published    os.FileInfo
	seen         []os.FileInfo
}

func (s *stage) ownsName() bool {
	info, err := os.Lstat(s.file.Name())
	return err == nil && s.owned != nil && os.SameFile(info, s.owned)
}

func (s *stage) alias(info os.FileInfo) bool {
	for _, previous := range s.seen {
		if os.SameFile(info, previous) {
			return true
		}
	}
	return false
}

func (s *stage) finish(reply *Reply) {
	if s.file != nil {
		closeErr := s.file.Close()
		if !s.ownsName() {
			*reply = Reply{Code: codes.Aborted, Message: "transfer stage changed; disposal not confirmed"}
			return
		}
		if err := os.Remove(s.file.Name()); err != nil {
			*reply = Reply{Code: codes.Unavailable, Message: "cannot remove transfer stage"}
			return
		}
		if closeErr != nil && !errors.Is(closeErr, os.ErrClosed) {
			*reply = transferFailure(closeErr)
		}
	}
	reply.Disposed = true
}

func (s *stage) prepare(req Request, seen []os.FileInfo) Reply {
	if !filepath.IsAbs(req.Path) || !validMetadata(req.Metadata) {
		return Reply{Code: codes.InvalidArgument, Message: "invalid destination or metadata"}
	}
	s.target = req.Path
	s.seen = seen
	info, err := os.Stat(req.Path)
	if errors.Is(err, os.ErrNotExist) {
		if strings.HasSuffix(req.Path, "/") {
			return Reply{Code: codes.InvalidArgument, Message: "expected a file name"}
		}
		if _, err := os.Lstat(req.Path); err == nil {
			return Reply{Code: codes.FailedPrecondition, Message: "dangling destination link"}
		}
	} else if err != nil {
		return transferFailure(err)
	} else {
		if !info.Mode().IsRegular() {
			return Reply{Code: codes.FailedPrecondition, Message: "expected a regular destination"}
		}
		var mount unix.Statfs_t
		if err := unix.Statfs(req.Path, &mount); err != nil {
			return transferFailure(err)
		}
		if virtual(mount) {
			return Reply{Code: codes.Unimplemented, Message: "virtual-file"}
		}
		if s.alias(info) {
			return Reply{Code: codes.InvalidArgument, Message: "destination alias"}
		}
		s.original = info
		s.entry, err = os.Lstat(req.Path)
		if err != nil {
			return transferFailure(err)
		}
		if req.Operation != "Compose" {
			s.target, err = filepath.EvalSymlinks(req.Path)
			if err != nil {
				return transferFailure(err)
			}
		}
	}
	parent, _ := filepath.Split(s.target)
	if err := os.MkdirAll(parent, directoryMode); err != nil {
		return transferFailure(err)
	}
	parent, err = filepath.EvalSymlinks(parent)
	if err != nil {
		return transferFailure(err)
	}
	s.file, err = os.CreateTemp(parent, ".aries-transfer-*")
	if err != nil {
		return transferFailure(err)
	}
	s.owned, err = s.file.Stat()
	if err != nil {
		return transferFailure(err)
	}
	for key, value := range req.Metadata {
		if err := unix.Fsetxattr(int(s.file.Fd()), prefix+key, []byte(value), 0); err != nil {
			if errors.Is(err, unix.ENOTSUP) {
				return Reply{Code: codes.Unimplemented, Message: "metadata"}
			}
			return transferFailure(err)
		}
	}
	return Reply{}
}

func (req Request) compose(in *bufio.Reader, out *json.Encoder) (reply Reply) {
	var s stage
	defer s.finish(&reply)
	// Input EOF cancels copying. The bridge sends End only after Ready.
	commit := make(chan bool, 1)
	go func() {
		var frame Request
		commit <- ReadFrame(in, &frame) == nil && frame.Operation == "End"
	}()
	canceled := Reply{Code: codes.Canceled, Message: "compose canceled"}
	// Check virtual inputs before creating a directory or a stage.
	sources := make([]os.FileInfo, len(req.Sources))
	entries := make([]os.FileInfo, len(req.Sources))
	for i, path := range req.Sources {
		select {
		case <-commit:
			return canceled
		default:
		}
		entry, err := os.Lstat(path)
		if err != nil {
			return transferFailure(err)
		}
		entries[i] = entry
		f, info, reply := regular(path)
		if f == nil {
			return reply
		}
		f.Close()
		sources[i] = info
	}
	if reply := s.prepare(req, sources); reply.Code != codes.OK {
		return reply
	}
	digest := sha256.New()
	buf := make([]byte, transferChunk)
	for i, path := range req.Sources {
		select {
		case <-commit:
			return canceled
		default:
		}
		f, info, reply := regular(path)
		if f == nil {
			return reply
		}
		if !os.SameFile(info, sources[i]) {
			f.Close()
			return Reply{Code: codes.Aborted, Message: "source changed"}
		}
		var err error
		for remaining := info.Size(); remaining > 0; {
			select {
			case <-commit:
				f.Close()
				return canceled
			default:
			}
			n := min(remaining, int64(len(buf)))
			if _, err = io.ReadFull(f, buf[:n]); err != nil {
				break
			}
			if _, err = s.file.Write(buf[:n]); err != nil {
				break
			}
			digest.Write(buf[:n])
			remaining -= n
		}
		f.Close()
		if err != nil {
			return transferFailure(err)
		}
	}
	if err := out.Encode(Reply{Ready: true}); err != nil {
		return transferFailure(err)
	}
	if !<-commit {
		return canceled
	}
	reply = s.publish(req.Path)
	if reply.Code == codes.OK {
		reply.Sha256 = hex.EncodeToString(digest.Sum(nil))
		for i, path := range req.Sources {
			if now, err := os.Lstat(path); err == nil && os.SameFile(now, entries[i]) {
				_ = os.Remove(path)
			}
		}
	}
	return reply
}

func (s *stage) checkDestination(display string) Reply {
	changed := Reply{Code: codes.Aborted, Message: "destination changed"}
	entry, err := os.Lstat(display)
	if errors.Is(err, os.ErrNotExist) {
		if s.entry == nil {
			return Reply{}
		}
		return changed
	}
	if err != nil {
		return transferFailure(err)
	}
	current, err := os.Stat(display)
	if errors.Is(err, os.ErrNotExist) || err == nil && !current.Mode().IsRegular() {
		return Reply{Code: codes.FailedPrecondition, Message: "expected a regular destination"}
	}
	if err != nil {
		return transferFailure(err)
	}
	if s.alias(current) {
		return Reply{Code: codes.InvalidArgument, Message: "destination alias"}
	}
	if s.entry == nil || !os.SameFile(s.entry, entry) || !os.SameFile(s.original, current) {
		return changed
	}
	if s.target != display {
		target, err := os.Lstat(s.target)
		if err != nil || !os.SameFile(s.original, target) {
			return changed
		}
		resolved, err := filepath.EvalSymlinks(display)
		if err != nil || resolved != s.target {
			return changed
		}
	}
	return Reply{}
}

func (s *stage) publish(display string) Reply {
	// A destination that exists gives its full mode to the new file, the
	// setuid, setgid and sticky bits included. A new destination gets 0644.
	// The temporary file has 0600.
	mode := os.FileMode(newFileMode)
	if s.original != nil {
		mode = s.original.Mode() & (os.ModePerm | os.ModeSetuid | os.ModeSetgid | os.ModeSticky)
	}
	if err := s.file.Chmod(mode); err != nil {
		return transferFailure(err)
	}
	info, err := s.file.Stat()
	if err != nil {
		return transferFailure(err)
	}
	entry := entryInfo(s.file.Name(), info)
	entry.Path, entry.Name = display, filepath.Base(display)
	if err := s.file.Close(); err != nil {
		return transferFailure(err)
	}
	// These checks detect observed changes. They cannot lock the namespace.
	if reply := s.checkDestination(display); reply.Code != codes.OK {
		return reply
	}
	if !s.ownsName() {
		return Reply{Code: codes.Aborted, Message: "transfer stage changed"}
	}
	if s.entry == nil {
		err = unix.Renameat2(unix.AT_FDCWD, s.file.Name(), unix.AT_FDCWD, s.target, unix.RENAME_NOREPLACE)
		if errors.Is(err, os.ErrExist) {
			return Reply{Code: codes.Aborted, Message: "destination appeared"}
		}
	} else {
		err = os.Rename(s.file.Name(), s.target)
	}
	if err != nil {
		return transferFailure(err)
	}
	s.file = nil
	s.published = info
	return Reply{Entry: entry}
}

func (req Request) writeFiles(in *bufio.Reader, out *json.Encoder) error {
	var seen []os.FileInfo
	for {
		var s stage
		reply := s.prepare(req, seen)
		if reply.Code == codes.OK {
			reply = s.receive(req.Path, in, out)
		}
		s.finish(&reply)
		if err := out.Encode(reply); err != nil || reply.Code != codes.OK {
			return err
		}
		if s.original != nil {
			seen = append(seen, s.original)
		}
		seen = append(seen, s.published)
		req = Request{}
		if err := ReadFrame(in, &req); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

func (s *stage) receive(path string, in *bufio.Reader, out *json.Encoder) Reply {
	for {
		if err := out.Encode(Reply{Ready: true}); err != nil {
			return transferFailure(err)
		}
		var frame Request
		if err := ReadFrame(in, &frame); err != nil {
			return transferFailure(err)
		}
		if frame.Operation == "End" {
			return s.publish(path)
		}
		if _, err := s.file.Write(frame.Chunk); err != nil {
			return transferFailure(err)
		}
	}
}

const transferChunk = 64 << 10

func transferFailure(err error) Reply {
	switch {
	case errors.Is(err, unix.ENOSPC), errors.Is(err, unix.EDQUOT):
		return Reply{Code: codes.ResourceExhausted, Message: err.Error()}
	case errors.Is(err, os.ErrPermission):
		return Reply{Code: codes.PermissionDenied, Message: err.Error()}
	}
	return failure(err)
}

func regular(path string) (*os.File, os.FileInfo, Reply) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, nil, transferFailure(err)
	}
	if !info.Mode().IsRegular() {
		return nil, nil, Reply{Code: codes.FailedPrecondition, Message: "expected a regular file"}
	}
	f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, transferFailure(err)
	}
	info, err = f.Stat()
	var mount unix.Statfs_t
	if err == nil {
		err = unix.Fstatfs(int(f.Fd()), &mount)
	}
	switch {
	case err != nil:
		f.Close()
		return nil, nil, transferFailure(err)
	case !info.Mode().IsRegular():
		f.Close()
		return nil, nil, Reply{Code: codes.FailedPrecondition, Message: "expected a regular file"}
	case virtual(mount):
		f.Close()
		return nil, nil, Reply{Code: codes.Unimplemented, Message: "virtual-file"}
	}
	return f, info, Reply{}
}

func virtual(mount unix.Statfs_t) bool {
	switch mount.Type {
	case unix.PROC_SUPER_MAGIC, unix.SYSFS_MAGIC, unix.CGROUP_SUPER_MAGIC, unix.CGROUP2_SUPER_MAGIC:
		return true
	}
	return false
}

func (req Request) readFile(out *json.Encoder) error {
	f, info, reply := regular(req.Path)
	if f == nil {
		return out.Encode(reply)
	}
	defer f.Close()
	remaining := info.Size() - req.Offset
	if remaining < 0 || remaining == 0 && req.Length != nil && *req.Length > 0 {
		return out.Encode(Reply{Code: codes.OutOfRange, Message: "range outside file"})
	}
	if req.Length != nil {
		remaining = min(remaining, *req.Length)
	}
	if err := out.Encode(Reply{Entry: entryInfo(req.Path, info)}); err != nil {
		return err
	}
	buf := make([]byte, transferChunk)
	reader := io.NewSectionReader(f, req.Offset, remaining)
	for remaining > 0 {
		n, err := io.ReadFull(reader, buf[:min(int64(len(buf)), remaining)])
		if err != nil {
			return out.Encode(transferFailure(err))
		}
		if err := out.Encode(Reply{Chunk: buf[:n]}); err != nil {
			return err
		}
		remaining -= int64(n)
	}
	return out.Encode(Reply{Disposed: true})
}
