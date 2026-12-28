// Package guestfs runs one filesystem request inside the guest.
package guestfs

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	fs "github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/filesystem"
	"golang.org/x/sys/unix"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	prefix        = "user.e2b."
	directoryMode = 0o755
	newFileMode   = 0o644
	decimal       = 10
)

type Request struct {
	Sources                                     []string          `json:",omitempty"`
	Metadata                                    map[string]string `json:",omitempty"`
	Chunk                                       []byte            `json:",omitempty"`
	Offset                                      int64
	Length                                      *int64
	Operation                                   string
	Path                                        string
	Destination                                 string
	Depth                                       uint32
	Recursive, IncludeEntry, AllowNetworkMounts bool
}

type Reply struct {
	Chunk    []byte `json:",omitempty"`
	Code     codes.Code
	Message  string              `json:",omitempty"`
	Entry    *fs.EntryInfo       `json:",omitempty"`
	Entries  []*fs.EntryInfo     `json:",omitempty"`
	Ready    bool                `json:",omitempty"`
	Event    *fs.FilesystemEvent `json:",omitempty"`
	Disposed bool                `json:",omitempty"`
	Sha256   string              `json:",omitempty"`
}

func failure(err error) Reply {
	code := codes.Internal
	if errors.Is(err, os.ErrNotExist) {
		code = codes.NotFound
	}
	return Reply{Code: code, Message: err.Error()}
}

// ReadFrame consumes the newline before the peer can wait for a response.
// Otherwise both ends of a synchronous pipe exchange can block on writes.
func ReadFrame(in *bufio.Reader, dst any) error {
	frame, err := in.ReadBytes('\n')
	if err == io.EOF && len(frame) != 0 {
		return io.ErrUnexpectedEOF
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(frame, dst)
}

func Run(in io.Reader, out io.Writer) error {
	var req Request
	decoder := bufio.NewReader(in)
	if err := ReadFrame(decoder, &req); err != nil {
		return err
	}
	encoder := json.NewEncoder(out)
	if !filepath.IsAbs(req.Path) {
		return encoder.Encode(Reply{Code: codes.InvalidArgument, Message: "expected an absolute guest path"})
	}
	switch req.Operation {
	case "ReadFile":
		return req.readFile(encoder)
	case "WriteFiles":
		return req.writeFiles(decoder, encoder)
	case "Compose":
		return encoder.Encode(req.compose(decoder, encoder))
	case "WatchDir", "CreateWatcher":
		return req.watch(decoder, encoder)
	}
	return encoder.Encode(req.execute())
}

func (req Request) execute() Reply {
	switch req.Operation {
	case "Stat":
	case "ListDir":
		return req.listDir()
	case "Move":
		if !filepath.IsAbs(req.Destination) {
			return Reply{Code: codes.InvalidArgument, Message: "expected an absolute destination"}
		}
		parent, _ := filepath.Split(strings.TrimRight(req.Destination, "/"))
		if parent == "" {
			parent = "/"
		}
		if err := os.MkdirAll(parent, directoryMode); err != nil {
			return failure(err)
		}
		if err := os.Rename(req.Path, req.Destination); err != nil {
			return failure(err)
		}
		req.Path = req.Destination
	case "Remove":
		if err := os.RemoveAll(req.Path); err != nil {
			return Reply{Code: codes.Internal, Message: err.Error()}
		}
		return Reply{}
	case "MakeDir":
		if info, err := os.Stat(req.Path); err == nil {
			if info.IsDir() {
				return Reply{Code: codes.AlreadyExists, Message: "directory exists"}
			}
			return Reply{Code: codes.InvalidArgument, Message: "path is not a directory"}
		}
		if err := os.MkdirAll(req.Path, directoryMode); err != nil {
			return failure(err)
		}
	default:
		return Reply{Code: codes.InvalidArgument, Message: "unknown filesystem operation"}
	}
	entry, err := stat(req.Path)
	if err != nil {
		return failure(err)
	}
	return Reply{Entry: entry}
}

func (req Request) listDir() Reply {
	root, err := filepath.EvalSymlinks(req.Path)
	if err != nil {
		// EvalSymlinks has no exported error for its link limit.
		if errors.Is(err, unix.ELOOP) || err.Error() == "EvalSymlinks: too many links" {
			return Reply{Code: codes.FailedPrecondition, Message: err.Error()}
		}
		return failure(err)
	}
	info, err := os.Stat(root)
	if err != nil {
		return failure(err)
	}
	if !info.IsDir() {
		return Reply{Code: codes.InvalidArgument, Message: "path is not a directory"}
	}
	var reply Reply
	if err := reply.walk(root, req.Path, max(1, req.Depth)); err != nil {
		return failure(err)
	}
	return reply
}

// Do not clean the requested root. A link before ".." changes its meaning.
func guestPath(root, name string) string {
	if name == "" {
		return root
	}
	return strings.TrimRight(root, "/") + "/" + name
}

func (r *Reply) walk(root, display string, depth uint32) error {
	children, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	for _, child := range children {
		path := filepath.Join(root, child.Name())
		entry, err := stat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		entry.Path = guestPath(display, child.Name())
		r.Entries = append(r.Entries, entry)
		if depth > 1 && !entry.IsSymlink && entry.Type == fs.FileType_FILE_TYPE_DIRECTORY {
			if err := r.walk(path, entry.Path, depth-1); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}

func stat(path string) (*fs.EntryInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	return entryInfo(path, info), nil
}

func entryInfo(path string, info os.FileInfo) *fs.EntryInfo {
	raw := info.Sys().(*syscall.Stat_t)
	entry := &fs.EntryInfo{
		Name: info.Name(), Path: path, Size: info.Size(), Permissions: info.Mode().String(),
		Owner:    strconv.FormatUint(uint64(raw.Uid), decimal),
		Group:    strconv.FormatUint(uint64(raw.Gid), decimal),
		Metadata: metadata(path),
	}
	if account, err := user.LookupId(entry.Owner); err == nil {
		entry.Owner = account.Username
	}
	if group, err := user.LookupGroupId(entry.Group); err == nil {
		entry.Group = group.Name
	}
	if !info.ModTime().IsZero() {
		entry.ModifiedTime = timestamppb.New(info.ModTime())
	}
	if info.Mode()&os.ModeSymlink != 0 {
		entry.IsSymlink = true
		entry.SymlinkTarget = &path
		// Keep the link entry even if its target is missing or disappears after resolution.
		info = nil
		if target, err := filepath.EvalSymlinks(path); err == nil {
			entry.SymlinkTarget = &target
			info, _ = os.Stat(target)
		}
	}
	if info == nil {
		return entry
	}
	entry.Mode = uint32(info.Mode().Perm())
	entry.Type = fs.FileType_FILE_TYPE_FILE
	if info.IsDir() {
		entry.Type = fs.FileType_FILE_TYPE_DIRECTORY
	}
	return entry
}

func metadata(path string) map[string]string {
	size, err := unix.Listxattr(path, nil)
	if err != nil || size == 0 {
		return nil
	}
	keys := make([]byte, size)
	n, err := unix.Listxattr(path, keys)
	if err != nil {
		return nil
	}
	values := make(map[string]string)
	for key := range bytes.SplitSeq(keys[:n], []byte{0}) {
		name, ok := strings.CutPrefix(string(key), prefix)
		if !ok {
			continue
		}
		size, err := unix.Getxattr(path, string(key), nil)
		if err != nil {
			continue
		}
		data := make([]byte, size)
		if n, err := unix.Getxattr(path, string(key), data); err == nil && n <= len(data) {
			values[name] = string(data[:n])
		}
	}
	return values
}
