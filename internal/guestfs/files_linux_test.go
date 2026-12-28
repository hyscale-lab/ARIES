package guestfs

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/user"
	"slices"
	"strings"
	"testing"
	"time"

	fs "github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/filesystem"
	"golang.org/x/sys/unix"
	"google.golang.org/grpc/codes"
)

const fileMode = 0o640

func TestWriteFilesTruncatedEnd(t *testing.T) {
	root := t.TempDir()
	var in, out bytes.Buffer
	check(t, json.NewEncoder(&in).Encode(Request{Operation: "WriteFiles", Path: root + "/data"}))
	in.WriteString(`{"Operation":"End"}`)
	check(t, Run(&in, &out))
	dec := json.NewDecoder(&out)
	var ready, reply Reply
	check(t, dec.Decode(&ready))
	check(t, dec.Decode(&reply))
	if !ready.Ready || reply.Code == codes.OK || !reply.Disposed {
		t.Fatal(ready, reply)
	}
	files, err := os.ReadDir(root)
	check(t, err)
	if len(files) != 0 {
		t.Fatal(files)
	}
}

// publish gives a new file 0644 and a replaced file its full mode, the
// setuid, setgid and sticky bits included. A failed transfer leaves the
// original mode and bytes.
func TestWriteFilesModes(t *testing.T) {
	path := t.TempDir() + "/file"
	const created, setuidFile = os.FileMode(0o644), os.ModeSetuid | fileMode
	write := func(content string, end bool) Reply {
		t.Helper()
		var in, out bytes.Buffer
		encoder := json.NewEncoder(&in)
		check(t, encoder.Encode(Request{Operation: "WriteFiles", Path: path}))
		check(t, encoder.Encode(Request{Chunk: []byte(content)}))
		if end {
			check(t, encoder.Encode(Request{Operation: "End"}))
		}
		check(t, Run(&in, &out))
		// One Ready reply comes for each frame of the body; the last reply
		// reports the publication or the discard.
		decoder, reply, ready := json.NewDecoder(&out), Reply{}, false
		for {
			var frame Reply
			err := decoder.Decode(&frame)
			if errors.Is(err, io.EOF) {
				break
			}
			check(t, err)
			ready, reply = ready || frame.Ready, frame
		}
		if !ready || !reply.Disposed || (reply.Code == codes.OK) != end {
			t.Fatalf("end %t: %+v", end, reply)
		}
		return reply
	}
	hasMode := func(mode os.FileMode) bool {
		info, err := os.Stat(path)
		check(t, err)
		return info.Mode() == mode
	}
	write("one", true)
	if !hasMode(created) {
		t.Fatal("a new file does not have 0644")
	}
	check(t, os.Chmod(path, fileMode))
	write("two", true)
	if !hasMode(fileMode) {
		t.Fatal("a replaced file lost its mode")
	}
	check(t, os.Chmod(path, setuidFile))
	write("three", true)
	if !hasMode(setuidFile) {
		t.Fatal("a replaced file lost its setuid bit")
	}
	write("bad", false)
	if !hasMode(setuidFile) {
		t.Fatal("a failed transfer changed the mode")
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "three" {
		t.Fatal("a failed transfer changed the bytes", string(data), err)
	}
}

func TestVirtualCgroup(t *testing.T) {
	for _, mount := range []unix.Statfs_t{{Type: unix.CGROUP_SUPER_MAGIC}, {Type: unix.CGROUP2_SUPER_MAGIC}} {
		if !virtual(mount) {
			t.Errorf("accepted virtual mount %x", mount.Type)
		}
	}
}

func TestComposeCancel(t *testing.T) {
	const sourceBytes = 1 << 20
	const copies = 128
	const timeout = 10 * time.Second
	root := t.TempDir()
	src, dest := root+"/source", root+"/out"
	check(t, os.WriteFile(src, make([]byte, sourceBytes), fileMode))
	check(t, os.WriteFile(dest, []byte("old"), fileMode))
	in, send := io.Pipe()
	defer send.Close()
	done := make(chan error, 1)
	var out bytes.Buffer
	go func() { done <- Run(in, &out) }()
	req := Request{Operation: "Compose", Path: dest, Sources: slices.Repeat([]string{src}, copies)}
	check(t, json.NewEncoder(send).Encode(req))
	deadline := time.Now().Add(timeout)
	var stage *os.File
	for time.Now().Before(deadline) {
		files, err := os.ReadDir(root)
		check(t, err)
		for _, file := range files {
			if file.Name() == "source" || file.Name() == "out" {
				continue
			}
			info, err := file.Info()
			check(t, err)
			if info.Size() > 0 {
				stage, err = os.Open(root + "/" + file.Name())
				check(t, err)
				break
			}
		}
		if stage != nil {
			break
		}
	}
	if stage == nil {
		t.Fatal("no active stage")
	}
	defer stage.Close()
	check(t, send.Close())
	select {
	case err := <-done:
		check(t, err)
	case <-time.After(timeout):
		t.Fatal("compose did not stop")
	}
	info, err := stage.Stat()
	check(t, err)
	if info.Size() >= sourceBytes*copies {
		t.Fatal("copied all bytes after cancellation", info.Size())
	}
	if _, err := os.Stat(stage.Name()); !os.IsNotExist(err) {
		t.Fatal("stage remains", err)
	}
	if data, err := os.ReadFile(dest); err != nil || string(data) != "old" {
		t.Fatal(data, err)
	}
	if info, err := os.Stat(src); err != nil || info.Size() != sourceBytes {
		t.Fatal(info, err)
	}
	var reply Reply
	check(t, json.NewDecoder(&out).Decode(&reply))
	if reply.Code != codes.Canceled || !reply.Disposed {
		t.Fatal(reply)
	}
}

func TestMoveTrailingSlash(t *testing.T) {
	root := t.TempDir()
	check(t, os.MkdirAll(root+"/target/child", directoryMode))
	check(t, os.Symlink("target/child", root+"/link"))
	check(t, os.Mkdir(root+"/old", directoryMode))
	req := Request{Operation: "Move", Path: root + "/old", Destination: root + "/link/../new/"}
	call(t, req, codes.OK)
	call(t, Request{Operation: "Stat", Path: root + "/target/new"}, codes.OK)
	req.Destination = root + "/link/../parent/unused//"
	call(t, req, codes.NotFound)
	call(t, Request{Operation: "Stat", Path: root + "/target/parent"}, codes.OK)
	call(t, Request{Operation: "Stat", Path: req.Destination}, codes.NotFound)
}

func fixtureMode(t *testing.T, path string) uint32 {
	t.Helper()
	info, err := os.Stat(path)
	check(t, err)
	return uint32(info.Mode().Perm())
}

func TestListDir(t *testing.T) {
	const nestedDepth = 2
	root := t.TempDir()
	tree := root + "/tree"
	call(t, Request{Operation: "MakeDir", Path: tree + "/deep"}, codes.OK)
	check(t, os.WriteFile(tree+"/deep/leaf", nil, fileMode))
	check(t, os.WriteFile(tree+"/reg", nil, fileMode))
	check(t, os.Symlink("deep", tree+"/dirlink"))
	check(t, os.Symlink("missing", tree+"/dead"))
	check(t, os.Symlink("tree", root+"/rootlink"))
	check(t, os.Symlink("loop", root+"/loop"))
	for _, path := range []string{tree, root + "/rootlink"} {
		for _, depth := range []uint32{0, nestedDepth} {
			reply := call(t, Request{Operation: "ListDir", Path: path, Depth: depth}, codes.OK)
			var got []string
			for _, entry := range reply.Entries {
				got = append(got, strings.TrimPrefix(entry.Path, path+"/"))
			}
			slices.Sort(got)
			want := []string{"dead", "deep", "dirlink", "reg"}
			if depth == nestedDepth {
				want = []string{"dead", "deep", "deep/leaf", "dirlink", "reg"}
			}
			if !slices.Equal(got, want) {
				t.Fatalf("depth %d: %v", depth, got)
			}
		}
	}
	for path, code := range map[string]codes.Code{tree + "/reg": codes.InvalidArgument, root + "/missing": codes.NotFound, root + "/loop": codes.FailedPrecondition} {
		call(t, Request{Operation: "ListDir", Path: path}, code)
	}
}

func TestMoveRemove(t *testing.T) {
	tree := t.TempDir() + "/tree"
	call(t, Request{Operation: "MakeDir", Path: tree}, codes.OK)
	path := tree + "/reg"
	const content = "abc"
	check(t, os.WriteFile(path, []byte(content), fileMode))
	mode := fixtureMode(t, path)
	move := Request{Operation: "Move", Path: path, Destination: tree + "/new/sub/moved"}
	entry := call(t, move, codes.OK).Entry
	if entry.Path != move.Destination || entry.Name != "moved" || entry.Size != int64(len(content)) || entry.Mode != mode {
		t.Fatal(entry)
	}
	call(t, Request{Operation: "Stat", Path: path}, codes.NotFound)
	move.Destination = tree + "/side/unused"
	call(t, move, codes.NotFound)
	call(t, Request{Operation: "Stat", Path: tree + "/side"}, codes.OK)
	remove := Request{Operation: "Remove", Path: tree}
	call(t, remove, codes.OK)
	call(t, Request{Operation: "Stat", Path: tree}, codes.NotFound)
	call(t, remove, codes.OK)
}

func TestStatLinks(t *testing.T) {
	root := t.TempDir()
	path := root + "/reg"
	const content = "abc"
	check(t, os.WriteFile(path, []byte(content), fileMode))
	check(t, os.Chmod(path, fileMode))
	info, err := os.Lstat(path)
	check(t, err)
	stat := func(path string) *fs.EntryInfo {
		return call(t, Request{Operation: "Stat", Path: path}, codes.OK).Entry
	}
	entry := stat(path)
	if entry.Type != fs.FileType_FILE_TYPE_FILE || entry.Name != "reg" || entry.Path != path || entry.IsSymlink ||
		entry.Mode != fileMode || entry.Permissions != "-rw-r-----" || entry.Size != int64(len(content)) ||
		!entry.ModifiedTime.AsTime().Equal(info.ModTime()) {
		t.Fatal(entry)
	}
	link := root + "/link"
	check(t, os.Symlink("reg", link))
	entry = stat(link)
	if entry.Type != fs.FileType_FILE_TYPE_FILE || !entry.IsSymlink || entry.GetSymlinkTarget() != path ||
		entry.Mode != fileMode || entry.Permissions != "Lrwxrwxrwx" || entry.Size != int64(len("reg")) {
		t.Fatal(entry)
	}
	check(t, os.Remove(path))
	entry = stat(link)
	if entry.Type != fs.FileType_FILE_TYPE_UNSPECIFIED || !entry.IsSymlink || entry.GetSymlinkTarget() != link || entry.Mode != 0 {
		t.Fatal(entry)
	}
	call(t, Request{Operation: "Stat", Path: path}, codes.NotFound)
	call(t, Request{Operation: "Stat", Path: "~other/x"}, codes.InvalidArgument)
}

func TestMetadata(t *testing.T) {
	path := t.TempDir() + "/file"
	check(t, os.WriteFile(path, nil, fileMode))
	if err := unix.Setxattr(path, "user.e2b.sample", []byte("first"), 0); err == unix.ENOTSUP {
		t.Skip(err)
	} else {
		check(t, err)
	}
	check(t, unix.Setxattr(path, "user.other", []byte("other"), 0))
	entry := call(t, Request{Operation: "Stat", Path: path}, codes.OK).Entry
	if len(entry.Metadata) != 1 || entry.Metadata["sample"] != "first" {
		t.Fatal(entry)
	}
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func call(t *testing.T, req Request, code codes.Code) Reply {
	t.Helper()
	var in, out bytes.Buffer
	check(t, json.NewEncoder(&in).Encode(req))
	check(t, Run(&in, &out))
	var reply Reply
	check(t, json.Unmarshal(out.Bytes(), &reply))
	if reply.Code != code {
		t.Fatalf("%+v: want %v, got %+v", req, code, reply)
	}
	return reply
}

func TestMakeDir(t *testing.T) {
	const requestedMode = 0o755
	base := t.TempDir()
	fixture := base + "/fixture"
	check(t, os.Mkdir(fixture, requestedMode))
	root := base + "/tree"
	dir := root + "/deep"
	req := Request{Operation: "MakeDir", Path: dir}
	entry := call(t, req, codes.OK).Entry
	account, err := user.Current()
	check(t, err)
	if entry.Path != dir || entry.Name != "deep" || entry.Type != fs.FileType_FILE_TYPE_DIRECTORY ||
		entry.Mode != fixtureMode(t, dir) || entry.Mode != fixtureMode(t, fixture) ||
		entry.Owner != account.Username || entry.Group == "" {
		t.Fatal(entry)
	}
	call(t, Request{Operation: "Stat", Path: root}, codes.OK)
	call(t, req, codes.AlreadyExists)
	path := root + "/reg"
	check(t, os.WriteFile(path, nil, fileMode))
	req.Path = path
	call(t, req, codes.InvalidArgument)
}
