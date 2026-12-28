package guestfs

import (
	"encoding/binary"
	"encoding/json"
	"io"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	fs "github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/filesystem"
	"golang.org/x/sys/unix"
	"google.golang.org/grpc/codes"
)

const watchTimeout = 5 * time.Second

func TestWatchMoveSubtree(t *testing.T) {
	root := t.TempDir()
	old, next, outside := root+"/old", root+"/next", t.TempDir()+"/outside"
	check(t, os.MkdirAll(old+"/nested", directoryMode))
	check(t, os.WriteFile(old+"/nested/item", nil, fileMode))
	w := observe(t, Request{Operation: "WatchDir", Path: root, Recursive: true})
	// Hold output behind two events until both the rename and the write are queued.
	check(t, os.WriteFile(root+"/before", []byte("x"), fileMode))
	check(t, os.Rename(old, next))
	check(t, os.WriteFile(next+"/nested/item", []byte("queued"), fileMode))
	check(t, os.WriteFile(root+"/sentinel", nil, fileMode))
	w.event(t, "old", fs.EventType_EVENT_TYPE_RENAME)
	w.event(t, "next", fs.EventType_EVENT_TYPE_CREATE)
	if event := w.next(t).Event; event.Name != "next/nested/item" || event.Type != fs.EventType_EVENT_TYPE_WRITE {
		t.Fatal(event)
	}
	w.event(t, "sentinel", fs.EventType_EVENT_TYPE_CREATE)
	check(t, os.Rename(next, outside))
	check(t, os.WriteFile(outside+"/nested/item", []byte("outside"), fileMode))
	check(t, os.WriteFile(root+"/after", nil, fileMode))
	w.event(t, "next", fs.EventType_EVENT_TYPE_RENAME)
	if event := w.next(t).Event; event.Name != "after" {
		t.Fatal(event)
	}
	check(t, os.Rename(outside, old))
	w.event(t, "old", fs.EventType_EVENT_TYPE_CREATE)
	check(t, os.WriteFile(old+"/nested/item", []byte("inside"), fileMode))
	w.event(t, "old/nested/item", fs.EventType_EVENT_TYPE_WRITE)
	w.stop(t)
}

func TestWatchRootLost(t *testing.T) {
	// Exercise the kernel records without requiring permission to unmount a filesystem.
	const rootDescriptor = 1
	for _, mask := range []uint32{unix.IN_UNMOUNT, unix.IN_IGNORED} {
		in, out, err := os.Pipe()
		check(t, err)
		check(t, binary.Write(out, binary.NativeEndian, unix.InotifyEvent{Wd: rootDescriptor, Mask: mask}))
		check(t, out.Close())
		w := watch{file: in, dirs: map[int32]string{rootDescriptor: ""}}
		err = w.read(json.NewEncoder(io.Discard))
		check(t, in.Close())
		if err == nil || err == io.EOF {
			t.Errorf("mask %#x: %v", mask, err)
		}
	}
	root := t.TempDir()
	w := observe(t, Request{Operation: "WatchDir", Path: root})
	check(t, os.Remove(root))
	select {
	case reply := <-w.replies:
		if !reply.Disposed || reply.Code != codes.Internal {
			t.Fatal(reply)
		}
		check(t, <-w.done)
	case <-time.After(watchTimeout):
		t.Fatal("no terminal response")
	}
}

type observer struct {
	input   *io.PipeWriter
	replies chan Reply
	done    chan error
}

func observe(t *testing.T, req Request) *observer {
	t.Helper()
	in, input := io.Pipe()
	output, out := io.Pipe()
	w := &observer{input: input, replies: make(chan Reply), done: make(chan error, 1)}
	t.Cleanup(func() { input.Close(); output.Close() })
	go func() {
		err := Run(in, out)
		in.Close()
		out.Close()
		w.done <- err
	}()
	go func() {
		defer close(w.replies)
		decoder := json.NewDecoder(output)
		for {
			var reply Reply
			if decoder.Decode(&reply) != nil {
				return
			}
			select {
			case w.replies <- reply:
			case <-t.Context().Done():
				return
			}
		}
	}()
	check(t, json.NewEncoder(input).Encode(req))
	if reply := w.next(t); !reply.Ready {
		t.Fatalf("watch not ready: %+v", reply)
	}
	return w
}

func (w *observer) next(t *testing.T) Reply {
	t.Helper()
	select {
	case reply, ok := <-w.replies:
		if !ok || reply.Code != codes.OK {
			t.Fatalf("watch ended: %+v", reply)
		}
		return reply
	case <-time.After(watchTimeout):
		t.Fatal("no watch response")
	}
	return Reply{}
}

func (w *observer) stop(t *testing.T) {
	t.Helper()
	check(t, w.input.Close())
	for !w.next(t).Disposed {
	}
	select {
	case err := <-w.done:
		check(t, err)
	case <-time.After(watchTimeout):
		t.Fatal("watch did not stop")
	}
}

func TestWatchReady(t *testing.T) {
	root := t.TempDir()
	path := root + "/file"
	req := Request{Operation: "WatchDir", Path: path}
	call(t, req, codes.NotFound)
	check(t, os.WriteFile(path, nil, fileMode))
	call(t, req, codes.InvalidArgument)
	req.Path = root
	w := observe(t, req)
	w.stop(t)
}

func TestWatchRequestedPath(t *testing.T) {
	root := t.TempDir()
	check(t, os.MkdirAll(root+"/target/child", directoryMode))
	check(t, os.Symlink("target/child", root+"/link"))
	w := observe(t, Request{Operation: "CreateWatcher", Path: root + "/link/.."})
	check(t, os.WriteFile(root+"/target/file", nil, fileMode))
	check(t, os.WriteFile(root+"/sentinel", nil, fileMode))
	if event := w.next(t).Event; event.Name != "file" || event.Entry != nil {
		t.Fatal(event)
	}
	w.stop(t)
}

func TestWatchOverflow(t *testing.T) {
	const maxTestEvents = 1 << 16
	limit, err := os.ReadFile("/proc/sys/fs/inotify/max_queued_events")
	if err != nil {
		t.Skip(err)
	}
	count, err := strconv.Atoi(strings.TrimSpace(string(limit)))
	check(t, err)
	if count > maxTestEvents {
		t.Skip("inotify queue exceeds the test budget")
	}
	root := t.TempDir()
	old, next := root+"/old", root+"/next"
	check(t, os.WriteFile(old, nil, fileMode))
	w := observe(t, Request{Operation: "CreateWatcher", Path: root})
	// Stop reading after readiness. Each rename queues two different native events.
	for range count {
		check(t, os.Rename(old, next))
		old, next = next, old
	}
	timer := time.NewTimer(watchTimeout)
	defer timer.Stop()
	for {
		select {
		case reply, ok := <-w.replies:
			if !ok {
				t.Fatal("missing overflow status")
			}
			if reply.Code != codes.OK {
				if !reply.Disposed || reply.Code != codes.Internal || !strings.Contains(reply.Message, "overflow") {
					t.Fatal(reply)
				}
				check(t, <-w.done)
				return
			}
		case <-timer.C:
			t.Fatal("no overflow status")
		}
	}
}

func (w *observer) event(t *testing.T, name string, kind fs.EventType) *fs.EntryInfo {
	t.Helper()
	for {
		event := w.next(t).Event
		if event.Name == name && event.Type == kind {
			return event.Entry
		}
	}
}

func TestWatchExternalMutations(t *testing.T) {
	const privateMode = 0o600
	root := t.TempDir()
	check(t, os.Mkdir(root+"/nested", directoryMode))
	req := Request{Operation: "WatchDir", Path: root, Recursive: true, IncludeEntry: true}
	a, b := observe(t, req), observe(t, req)
	both := func(name string, kind fs.EventType, content string, mode uint32) {
		t.Helper()
		for _, w := range []*observer{a, b} {
			entry := w.event(t, name, kind)
			if mode == 0 {
				if entry != nil {
					t.Fatal(entry)
				}
			} else if entry == nil || entry.Path != root+"/"+name || entry.Mode != mode || (content != "" && entry.Size != int64(len(content))) {
				t.Fatal(entry)
			}
		}
	}
	const item = "nested/item"
	path := root + "/" + item
	check(t, os.WriteFile(path, []byte("A"), fileMode))
	mode := fixtureMode(t, path)
	both(item, fs.EventType_EVENT_TYPE_CREATE, "", mode)
	both(item, fs.EventType_EVENT_TYPE_WRITE, "A", mode)
	file, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	check(t, err)
	_, err = file.WriteString("B")
	check(t, err)
	check(t, file.Close())
	both(item, fs.EventType_EVENT_TYPE_WRITE, "AB", mode)
	check(t, os.Chmod(path, privateMode))
	both(item, fs.EventType_EVENT_TYPE_CHMOD, "AB", privateMode)
	const next = "nested/next"
	check(t, os.Rename(path, root+"/"+next))
	both(item, fs.EventType_EVENT_TYPE_RENAME, "", 0)
	check(t, os.Remove(root+"/"+next))
	both(next, fs.EventType_EVENT_TYPE_REMOVE, "", 0)
	a.stop(t)
	check(t, os.Mkdir(root+"/later", directoryMode))
	b.event(t, "later", fs.EventType_EVENT_TYPE_CREATE)
	check(t, os.WriteFile(root+"/later/after", nil, fileMode))
	b.event(t, "later/after", fs.EventType_EVENT_TYPE_CREATE)
	b.stop(t)
}
