package guestfs

import (
	"bytes"
	"encoding/json"
	"os"
	"os/user"
	"slices"
	"strings"
	"testing"

	fs "github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/filesystem"
	"golang.org/x/sys/unix"
	"google.golang.org/grpc/codes"
)

const fileMode = 0o640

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
