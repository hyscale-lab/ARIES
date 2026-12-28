package grpc

import (
	"bytes"
	"context"
	"encoding/json"
	"path"
	"strings"

	"github.com/hyscale-lab/aries/internal/guestfs"
	fs "github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/filesystem"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const filesystemMode = "filesystem"

// Let the guest resolve links before ".." and preserve trailing separators.
func (s *e2bService) filePath(name string) (string, bool) {
	resolved, ok := s.user.ResolvePath(name)
	if !ok || path.IsAbs(name) || name == "" || name == "~" {
		return resolved, ok
	}
	return strings.TrimRight(s.user.Home, "/") + "/" + strings.TrimPrefix(name, "~/"), true
}

func (s *e2bService) fileCall(ctx context.Context, req guestfs.Request) (guestfs.Reply, error) {
	paths := []string{req.Path}
	if req.Operation == "Move" {
		paths = append(paths, req.Destination)
	}
	var reply guestfs.Reply
	err := s.call(ctx, "", paths, func(ctx context.Context, r *toolCallRecord) error {
		var ok bool
		if req.Path, ok = s.filePath(req.Path); !ok {
			return status.Error(codes.InvalidArgument, "invalid guest path")
		}
		if req.Operation == "Stat" {
			r.Files = []fileRecord{{Path: req.Path}}
		}
		if req.Operation == "Move" {
			if req.Destination, ok = s.filePath(req.Destination); !ok {
				return status.Error(codes.InvalidArgument, "invalid guest destination")
			}
		}
		var in, out bytes.Buffer
		if err := json.NewEncoder(&in).Encode(req); err != nil {
			return status.Error(codes.Internal, "cannot encode filesystem request")
		}
		r.Status = "failed"
		if err := s.runGuest(ctx, filesystemMode, &in, &out); err != nil {
			return guestStatus(err)
		}
		if err := json.Unmarshal(out.Bytes(), &reply); err != nil {
			return status.Error(codes.Internal, "invalid filesystem response")
		}
		return status.Error(reply.Code, reply.Message)
	})
	return reply, err
}

func (s *e2bService) Stat(ctx context.Context, req *fs.StatRequest) (*fs.StatResponse, error) {
	reply, err := s.fileCall(ctx, guestfs.Request{Operation: "Stat", Path: req.Path})
	return &fs.StatResponse{Entry: reply.Entry}, err
}

func (s *e2bService) MakeDir(ctx context.Context, req *fs.MakeDirRequest) (*fs.MakeDirResponse, error) {
	reply, err := s.fileCall(ctx, guestfs.Request{Operation: "MakeDir", Path: req.Path})
	return &fs.MakeDirResponse{Entry: reply.Entry}, err
}

func (s *e2bService) Move(ctx context.Context, req *fs.MoveRequest) (*fs.MoveResponse, error) {
	reply, err := s.fileCall(ctx, guestfs.Request{Operation: "Move", Path: req.Source, Destination: req.Destination})
	return &fs.MoveResponse{Entry: reply.Entry}, err
}

func (s *e2bService) ListDir(ctx context.Context, req *fs.ListDirRequest) (*fs.ListDirResponse, error) {
	reply, err := s.fileCall(ctx, guestfs.Request{Operation: "ListDir", Path: req.Path, Depth: req.Depth})
	return &fs.ListDirResponse{Entries: reply.Entries}, err
}

func (s *e2bService) Remove(ctx context.Context, req *fs.RemoveRequest) (*fs.RemoveResponse, error) {
	_, err := s.fileCall(ctx, guestfs.Request{Operation: "Remove", Path: req.Path})
	return &fs.RemoveResponse{}, err
}
