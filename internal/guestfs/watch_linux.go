package guestfs

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	fs "github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/filesystem"
	"golang.org/x/sys/unix"
	"google.golang.org/grpc/codes"
)

type watch struct {
	Request
	file  *os.File
	dirs  map[int32]string
	moves map[uint32]string
}

var errNetworkMount = errors.New("network mounts require allow_network_mounts")

func (req Request) watch(in io.Reader, out *json.Encoder) error {
	info, err := os.Stat(req.Path)
	if err != nil {
		return out.Encode(failure(err))
	}
	if !info.IsDir() {
		return out.Encode(Reply{Code: codes.InvalidArgument, Message: "path is not a directory"})
	}
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		return out.Encode(failure(err))
	}
	w := watch{Request: req, file: os.NewFile(uintptr(fd), "inotify"), dirs: make(map[int32]string), moves: make(map[uint32]string)}
	closeWatch := sync.OnceValue(w.file.Close)
	if err := w.add(""); err != nil {
		if closeErr := closeWatch(); closeErr != nil {
			return closeErr
		}
		if errors.Is(err, errNetworkMount) {
			return out.Encode(Reply{Code: codes.InvalidArgument, Message: err.Error()})
		}
		return out.Encode(failure(err))
	}
	if err := out.Encode(Reply{Ready: true}); err != nil {
		return errors.Join(err, closeWatch())
	}
	// Input EOF interrupts even an idle read. Only a successful close permits acknowledgement.
	go func() {
		_, _ = io.Copy(io.Discard, in)
		closeWatch()
	}()
	err = w.read(out)
	if closeErr := closeWatch(); closeErr != nil {
		return closeErr
	}
	reply := Reply{Disposed: true}
	if err != nil && !errors.Is(err, os.ErrClosed) {
		reply.Code = codes.Internal
		reply.Message = err.Error()
	}
	return out.Encode(reply)
}

func (w *watch) add(name string) error {
	path := guestPath(w.Path, name)
	if !w.AllowNetworkMounts {
		var st unix.Statfs_t
		if err := unix.Statfs(path, &st); err != nil {
			return err
		}
		switch uint32(st.Type) {
		case unix.NFS_SUPER_MAGIC, unix.CIFS_SUPER_MAGIC, unix.SMB_SUPER_MAGIC, unix.SMB2_SUPER_MAGIC, unix.FUSE_SUPER_MAGIC:
			return fmt.Errorf("%w: %s", errNetworkMount, path)
		}
	}
	const mask = unix.IN_ONLYDIR | unix.IN_CREATE | unix.IN_MOVED_TO | unix.IN_MOVED_FROM | unix.IN_ATTRIB | unix.IN_MODIFY | unix.IN_DELETE | unix.IN_DELETE_SELF | unix.IN_MOVE_SELF
	var wd int
	err := w.control(func(fd int) error {
		var err error
		wd, err = unix.InotifyAddWatch(fd, path, mask)
		return err
	})
	if err != nil {
		return err
	}
	if _, exists := w.dirs[int32(wd)]; exists {
		return nil
	}
	w.dirs[int32(wd)] = name
	if !w.Recursive {
		return nil
	}
	children, err := os.ReadDir(path)
	if err != nil {
		return err
	}
	for _, child := range children {
		if child.IsDir() {
			if err := w.add(filepath.Join(name, child.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}

// Keep the descriptor open while changing watches, even during cancellation.
func (w *watch) control(change func(int) error) error {
	raw, err := w.file.SyscallConn()
	if err != nil {
		return err
	}
	var result error
	if err := raw.Control(func(fd uintptr) { result = change(int(fd)) }); err != nil {
		return err
	}
	return result
}

func (w *watch) read(out *json.Encoder) error {
	const eventsPerRead = 64
	const batchSize = eventsPerRead * (unix.SizeofInotifyEvent + unix.NAME_MAX + 1)
	var buf [batchSize]byte
	for {
		n, err := w.file.Read(buf[:])
		if err != nil {
			return err
		}
		data := buf[:n]
		for len(data) > 0 {
			var event unix.InotifyEvent
			offset, err := binary.Decode(data, binary.NativeEndian, &event)
			if err != nil {
				return err
			}
			end := offset + int(event.Len)
			if end > len(data) {
				return io.ErrUnexpectedEOF
			}
			name := string(bytes.TrimRight(data[offset:end], "\x00"))
			if err := w.notify(out, event, name); err != nil {
				return err
			}
			data = data[end:]
		}
	}
}

func (w *watch) moveTree(old, next string) error {
	for wd, path := range w.dirs {
		if path != old && !strings.HasPrefix(path, old+"/") {
			continue
		}
		if next != "" {
			w.dirs[wd] = next + strings.TrimPrefix(path, old)
			continue
		}
		err := w.control(func(fd int) error { _, err := unix.InotifyRmWatch(fd, uint32(wd)); return err })
		if err != nil && !errors.Is(err, unix.EINVAL) {
			return err
		}
		delete(w.dirs, wd)
	}
	return nil
}

func (w *watch) notify(out *json.Encoder, event unix.InotifyEvent, base string) error {
	mask := event.Mask
	if mask&unix.IN_Q_OVERFLOW != 0 {
		return errors.New("inotify queue overflow")
	}
	dir, ok := w.dirs[event.Wd]
	if !ok {
		return nil
	}
	if mask&unix.IN_UNMOUNT != 0 || (dir == "" && mask&unix.IN_IGNORED != 0) {
		return errors.New("watch lost")
	}
	if mask&unix.IN_IGNORED != 0 {
		delete(w.dirs, event.Wd)
		return nil
	}
	if base == "" && mask&(unix.IN_DELETE_SELF|unix.IN_MOVE_SELF) != 0 {
		if dir == "" {
			return errors.New("watch root removed or moved")
		}
		// MOVE_SELF follows the parent events. An unmatched source left the tree.
		for cookie, old := range w.moves {
			if dir == old {
				delete(w.moves, cookie)
				return w.moveTree(old, "")
			}
		}
		return nil
	}
	name := filepath.Join(dir, base)
	if w.Recursive && mask&unix.IN_ISDIR != 0 {
		switch old := w.moves[event.Cookie]; {
		case mask&unix.IN_MOVED_FROM != 0:
			for _, path := range w.dirs {
				if path == name {
					w.moves[event.Cookie] = name
					break
				}
			}
		case mask&unix.IN_MOVED_TO != 0 && old != "":
			delete(w.moves, event.Cookie)
			if err := w.moveTree(old, name); err != nil {
				return err
			}
		case mask&(unix.IN_CREATE|unix.IN_MOVED_TO) != 0:
			if err := w.add(name); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	for _, kind := range []struct {
		mask uint32
		typ  fs.EventType
	}{
		{unix.IN_CREATE | unix.IN_MOVED_TO, fs.EventType_EVENT_TYPE_CREATE},
		{unix.IN_MOVED_FROM, fs.EventType_EVENT_TYPE_RENAME},
		{unix.IN_ATTRIB, fs.EventType_EVENT_TYPE_CHMOD},
		{unix.IN_MODIFY, fs.EventType_EVENT_TYPE_WRITE},
		{unix.IN_DELETE, fs.EventType_EVENT_TYPE_REMOVE},
	} {
		if mask&kind.mask == 0 {
			continue
		}
		change := &fs.FilesystemEvent{Name: name, Type: kind.typ}
		if w.IncludeEntry && kind.typ != fs.EventType_EVENT_TYPE_RENAME && kind.typ != fs.EventType_EVENT_TYPE_REMOVE {
			change.Entry, _ = stat(guestPath(w.Path, name))
		}
		if err := out.Encode(Reply{Event: change}); err != nil {
			return err
		}
	}
	return nil
}
