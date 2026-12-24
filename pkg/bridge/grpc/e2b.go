package grpc

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/filesystem"
	"github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/process"
	"github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/transfer"
	"github.com/hyscale-lab/aries/pkg/bridge/internal/bridgekit"
	"github.com/hyscale-lab/aries/pkg/bridge/target"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// Each grant owns one service instance for all three APIs.
type e2bService struct {
	process.UnimplementedProcessServer
	filesystem.UnimplementedFilesystemServer
	transfer.UnimplementedFileTransferServer
	session     *bridgeSession
	grant       *target.Borrowed
	user        target.GuestIdentity
	workers     sync.WaitGroup
	mu          sync.Mutex
	processes   map[*child]bool
	unconfirmed bool
}

func (session *bridgeSession) registerE2B(grant *target.Borrowed, user target.GuestIdentity) {
	s := &e2bService{session: session, grant: grant, user: user, processes: make(map[*child]bool)}
	session.e2b = s
	process.RegisterProcessServer(session.server, s)
	filesystem.RegisterFilesystemServer(session.server, s)
	transfer.RegisterFileTransferServer(session.server, s)
}

// Basic selects a guest account. It does not authenticate the caller.
func (s *e2bService) matchesUser(ctx context.Context) bool {
	values := metadata.ValueFromIncomingContext(ctx, "authorization")
	if len(values) == 0 {
		return true
	}
	if len(values) != 1 {
		return false
	}
	scheme, value, _ := strings.Cut(values[0], " ")
	if !strings.EqualFold(scheme, "Basic") {
		return true
	}
	data, err := base64.StdEncoding.DecodeString(value)
	name, _, ok := strings.Cut(string(data), ":")
	return err == nil && ok && name != "" && (name == s.user.UID || name == s.user.Name)
}

func (s *e2bService) unsupported(ctx context.Context, mode string, paths ...string) (outcome error) {
	return s.call(ctx, mode, paths, nil)
}

func (s *e2bService) call(ctx context.Context, mode string, paths []string, serve func(context.Context, *toolCallRecord) error) (outcome error) {
	method, _ := grpc.Method(ctx)
	operation := path.Base(method)
	id, valid := incomingToolCallID(ctx)
	started := time.Now()
	record := toolCallRecord{ToolCallRecord: bridgekit.ToolCallRecord{
		OperationClass: operation, ToolCallID: id, Status: "rejected", ExitCode: refusedExitCode,
		StartedAt: bridgekit.FormatTime(started),
	}}
	defer func() {
		record.DurationMS = time.Since(started).Milliseconds()
		if outcome == nil {
			record.Status = "completed"
		} else {
			record.Error = status.Convert(outcome).Message()
			if status.Code(outcome) == codes.Canceled || status.Code(outcome) == codes.DeadlineExceeded {
				record.Status = "canceled"
			}
		}
		s.session.writeRecord(record, rawGRPCRecord{OperationClass: operation})
	}()
	if s.session.revoked.Load() {
		return status.Error(codes.Unavailable, "session revoked")
	}
	if s.session.audit.Err() != nil {
		return status.Error(codes.Unavailable, auditFailed)
	}
	if !valid {
		return status.Error(codes.InvalidArgument, invalidToolCallID)
	}
	ctx, cancel := s.session.callContext(ctx)
	defer cancel()
	err := s.grant.WithAdmission(ctx, func(ctx context.Context) error {
		if ctx.Err() != nil {
			return status.FromContextError(ctx.Err()).Err()
		}
		if !s.matchesUser(ctx) {
			return status.Error(codes.PermissionDenied, "execution user does not match the grant")
		}
		for _, name := range paths {
			if !path.IsAbs(name) && s.user.Home == "" {
				if mode != "" {
					mode += ","
				}
				mode += "relative-home"
				return unsupportedStatus(s.grant.Backend(), operation, mode)
			}
		}
		if serve == nil || !s.grant.SupportsGuest() {
			return unsupportedStatus(s.grant.Backend(), operation, mode)
		}
		return serve(ctx, &record)
	})
	if errors.Is(err, target.ErrRevoked) {
		return status.Error(codes.Unavailable, "session revoked")
	}
	return err
}

func unsupportedStatus(backend, operation, mode string) error {
	fields := map[string]string{"backend": backend, "operation": operation}
	message := fmt.Sprintf("backend %s does not support %s", backend, operation)
	if mode != "" {
		fields["mode"] = mode
		message += " in mode " + mode
	}
	st, err := status.New(codes.Unimplemented, message).WithDetails(&errdetails.ErrorInfo{
		Reason: "UNSUPPORTED", Domain: "aries.sandbox.v1", Metadata: fields,
	})
	if err != nil {
		return status.Error(codes.Internal, "cannot encode unsupported operation")
	}
	return st.Err()
}

func (s *e2bService) Update(ctx context.Context, req *process.UpdateRequest) (*process.UpdateResponse, error) {
	mode := "noop"
	if req.Pty != nil {
		mode = "pty"
	}
	return nil, s.unsupported(ctx, mode)
}

func (s *e2bService) StreamInput(stream process.Process_StreamInputServer) error {
	return s.unsupported(stream.Context(), "")
}

func (s *e2bService) SendInput(ctx context.Context, req *process.SendInputRequest) (*process.SendInputResponse, error) {
	var mode string
	switch req.GetInput().GetInput().(type) {
	case *process.ProcessInput_Pty:
		mode = "pty"
	case *process.ProcessInput_Stdin:
		mode = "pipes"
	}
	return nil, s.unsupported(ctx, mode)
}

func (s *e2bService) SendSignal(ctx context.Context, _ *process.SendSignalRequest) (*process.SendSignalResponse, error) {
	return nil, s.unsupported(ctx, "")
}

func (s *e2bService) CloseStdin(ctx context.Context, _ *process.CloseStdinRequest) (*process.CloseStdinResponse, error) {
	return nil, s.unsupported(ctx, "")
}

func (s *e2bService) Stat(ctx context.Context, req *filesystem.StatRequest) (*filesystem.StatResponse, error) {
	return nil, s.unsupported(ctx, "", req.Path)
}

func (s *e2bService) MakeDir(ctx context.Context, req *filesystem.MakeDirRequest) (*filesystem.MakeDirResponse, error) {
	return nil, s.unsupported(ctx, "", req.Path)
}

func (s *e2bService) Move(ctx context.Context, req *filesystem.MoveRequest) (*filesystem.MoveResponse, error) {
	return nil, s.unsupported(ctx, "", req.Source, req.Destination)
}

func (s *e2bService) ListDir(ctx context.Context, req *filesystem.ListDirRequest) (*filesystem.ListDirResponse, error) {
	return nil, s.unsupported(ctx, "", req.Path)
}

func (s *e2bService) Remove(ctx context.Context, req *filesystem.RemoveRequest) (*filesystem.RemoveResponse, error) {
	return nil, s.unsupported(ctx, "", req.Path)
}

func watchMode(recursive bool) string {
	if recursive {
		return "recursive"
	}
	return ""
}

func (s *e2bService) WatchDir(req *filesystem.WatchDirRequest, stream filesystem.Filesystem_WatchDirServer) error {
	return s.unsupported(stream.Context(), watchMode(req.Recursive), req.Path)
}

func (s *e2bService) CreateWatcher(ctx context.Context, req *filesystem.CreateWatcherRequest) (*filesystem.CreateWatcherResponse, error) {
	return nil, s.unsupported(ctx, watchMode(req.Recursive), req.Path)
}

func (s *e2bService) GetWatcherEvents(ctx context.Context, _ *filesystem.GetWatcherEventsRequest) (*filesystem.GetWatcherEventsResponse, error) {
	return nil, s.unsupported(ctx, "")
}

func (s *e2bService) RemoveWatcher(ctx context.Context, _ *filesystem.RemoveWatcherRequest) (*filesystem.RemoveWatcherResponse, error) {
	return nil, s.unsupported(ctx, "")
}

func (s *e2bService) ReadFile(req *transfer.RangeReadRequest, stream transfer.FileTransfer_ReadFileServer) error {
	var mode string
	if req.Offset != 0 || req.Length != nil {
		mode = "range"
	}
	return s.unsupported(stream.Context(), mode, req.Path)
}

func (s *e2bService) WriteFiles(stream transfer.FileTransfer_WriteFilesServer) error {
	return s.unsupported(stream.Context(), "")
}

func (s *e2bService) Compose(ctx context.Context, req *transfer.ComposeRequest) (*transfer.ComposeResponse, error) {
	return nil, s.unsupported(ctx, "", append(req.SourcePaths, req.Destination)...)
}
