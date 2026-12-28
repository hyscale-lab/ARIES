package grpc

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash"
	"io"
	"path"
	"time"

	"github.com/hyscale-lab/aries/internal/guestfs"
	pb "github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/transfer"
	"github.com/hyscale-lab/aries/pkg/deployment"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Grant revocation cancels the admitted context but not a pending client Recv.
func writeFrames(ctx context.Context, stream pb.FileTransfer_WriteFilesServer) func() (*pb.WriteFilesRequest, error) {
	type frame struct {
		msg *pb.WriteFilesRequest
		err error
	}
	frames := make(chan frame)
	go func() {
		for {
			msg, err := stream.Recv()
			select {
			case frames <- frame{msg, err}:
			case <-ctx.Done():
				return
			}
			if err != nil {
				return
			}
		}
	}()
	return func() (*pb.WriteFilesRequest, error) {
		select {
		case <-ctx.Done():
			return nil, status.FromContextError(ctx.Err()).Err()
		case f := <-frames:
			return f.msg, f.err
		}
	}
}

func (s *e2bService) WriteFiles(stream pb.FileTransfer_WriteFilesServer) error {
	return s.call(stream.Context(), "", nil, func(ctx context.Context, r *toolCallRecord) error {
		next := writeFrames(ctx, stream)
		invalid := status.Error(codes.InvalidArgument, "invalid file boundaries or size")
		first, err := next()
		if err != nil && err != io.EOF {
			return err
		}
		if first.GetHeader() == nil {
			return invalid
		}
		if !path.IsAbs(first.GetHeader().Path) && s.user.Home == "" {
			return unsupportedStatus(s.grant.Backend(), "WriteFiles", "relative-home")
		}
		var result pb.WriteFilesResponse
		var (
			open      bool
			remaining int64
			current   string    // path of the open file
			digest    hash.Hash // running digest of the open file
			count     int64     // bytes of the open file
		)
		// closeFile appends the open file. A partial file has no digest.
		closeFile := func(complete bool) {
			if current == "" {
				return
			}
			entry := fileRecord{Path: current, Bytes: count}
			if complete {
				entry.SHA256 = hex.EncodeToString(digest.Sum(nil))
			}
			r.Files = append(r.Files, entry)
			current, digest, count = "", nil, 0
		}
		r.Status = "failed"
		err = s.transfer(ctx, "WriteFiles", func(p *transferPipe) error {
			msg := first
			var err error
			for ; ; msg, err = next() {
				if err == io.EOF {
					if open {
						return invalid
					}
					return nil
				}
				if err != nil {
					return err
				}
				var req guestfs.Request
				switch part := msg.Part.(type) {
				case *pb.WriteFilesRequest_Header:
					h := part.Header
					if open || h.Size < 0 || h.Path == "" {
						return invalid
					}
					if !path.IsAbs(h.Path) && s.user.Home == "" {
						return unsupportedStatus(p.backend, p.operation, "relative-home")
					}
					name, ok := s.filePath(h.Path)
					if !ok {
						return invalid
					}
					open, remaining = true, h.Size
					current, digest, count = name, sha256.New(), 0
					req = guestfs.Request{Operation: "WriteFiles", Path: name, Metadata: h.Metadata}
				case *pb.WriteFilesRequest_Chunk:
					n := int64(len(part.Chunk))
					if !open || n > remaining {
						return invalid
					}
					remaining -= n
					req.Chunk = part.Chunk
				case *pb.WriteFilesRequest_End:
					if !open || remaining != 0 {
						return invalid
					}
					req.Operation = "End"
					open = false
				default:
					return invalid
				}
				reply, err := p.exchange(&req)
				if err != nil {
					return err
				}
				if open && !reply.Ready {
					return status.Error(codes.Unavailable, "stage not confirmed")
				}
				// The helper acknowledged this chunk, so the stage holds it.
				if req.Chunk != nil {
					digest.Write(req.Chunk)
					count += int64(len(req.Chunk))
				}
				if !open {
					if reply.Entry == nil {
						return status.Error(codes.Unavailable, "publication not confirmed")
					}
					result.Entries = append(result.Entries, reply.Entry)
					closeFile(true)
				}
			}
		})
		closeFile(false)
		if err != nil {
			return err
		}
		if err := stream.SendAndClose(&result); err != nil {
			return status.Error(codes.Unavailable, "files published; reply lost")
		}
		return nil
	})
}

type transferPipe struct {
	ctx                context.Context
	backend, operation string
	send               *io.PipeWriter
	receive            *bufio.Reader
	sent, pending      bool
}

func (s *e2bService) Compose(ctx context.Context, req *pb.ComposeRequest) (*pb.ComposeResponse, error) {
	var result pb.ComposeResponse
	err := s.call(ctx, "", append(req.SourcePaths, req.Destination), func(ctx context.Context, r *toolCallRecord) error {
		dest, ok := s.filePath(req.Destination)
		if !ok || req.Destination == "" || len(req.SourcePaths) == 0 {
			return status.Error(codes.InvalidArgument, "expected sources and destination")
		}
		request := guestfs.Request{Operation: "Compose", Path: dest}
		for _, source := range req.SourcePaths {
			name, ok := s.filePath(source)
			if !ok || source == "" {
				return status.Error(codes.InvalidArgument, "invalid source")
			}
			request.Sources = append(request.Sources, name)
		}
		r.Status = "failed"
		r.Files = []fileRecord{{Path: dest}}
		return s.transfer(ctx, "Compose", func(p *transferPipe) error {
			ready, err := p.exchange(&request)
			if err != nil {
				return err
			}
			if !ready.Ready {
				return status.Error(codes.Internal, "compose stage not ready")
			}
			reply, err := p.exchange(&guestfs.Request{Operation: "End"})
			if err != nil {
				return err
			}
			if reply.Entry == nil {
				return status.Error(codes.Unavailable, "publication not confirmed")
			}
			result.Entry = reply.Entry
			r.Files[0].Bytes, r.Files[0].SHA256 = reply.Entry.Size, reply.Sha256
			return nil
		})
	})
	return &result, err
}

func (s *e2bService) transfer(ctx context.Context, operation string, run func(*transferPipe) error) error {
	guest, disconnect := context.WithCancel(context.WithoutCancel(ctx))
	defer disconnect()
	in, send := io.Pipe()
	receive, out := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := s.runGuest(guest, filesystemMode, in, out)
		in.Close()
		// Report guest exit separately from EOF in an incomplete frame.
		out.Close()
		done <- err
	}()
	// Input EOF aborts an unfinished stage. Keep output open for its cleanup.
	stop := context.AfterFunc(ctx, func() {
		send.Close()
		if operation == "ReadFile" {
			receive.Close()
			return
		}
		select {
		case <-guest.Done():
		case <-time.After(defaultBridgeCleanup):
			receive.Close()
			disconnect()
		}
	})
	defer stop()
	p := &transferPipe{ctx: ctx, backend: s.grant.Backend(), operation: operation, send: send, receive: bufio.NewReader(receive)}
	err := run(p)
	send.Close()
	defer receive.Close()
	drained := make(chan bool, 1)
	if operation == "ReadFile" {
		receive.Close()
		drained <- true
	} else {
		// The reader may already hold the guest's cleanup reply after cancellation.
		go func() {
			disposed := !p.pending
			for {
				var reply guestfs.Reply
				if err := guestfs.ReadFrame(p.receive, &reply); err != nil {
					drained <- disposed && err == io.EOF
					return
				}
				disposed = reply.Disposed
			}
		}()
	}
	select {
	case exit := <-done:
		// A refused placement or launch comes before a stage can exist.
		if errors.Is(exit, deployment.ErrGuestPlacement) {
			return exit
		}
		if disposed := <-drained; p.sent && (!disposed || exit != nil) {
			s.unconfirmedRelease()
			if err == nil && disposed {
				return status.Error(codes.Unavailable, "publication confirmed; guest exit not confirmed")
			}
			if err == nil {
				return status.Error(codes.Unavailable, "transfer cleanup not confirmed")
			}
		}
		if exit != nil && err == nil {
			return guestStatus(exit)
		}
	case <-time.After(defaultBridgeCleanup):
		if p.sent {
			s.unconfirmedRelease()
		}
		return status.Error(codes.Unavailable, "transfer cleanup not confirmed")
	}
	return err
}

func (p *transferPipe) Write(frame []byte) (int, error) {
	if p.operation == "ReadFile" {
		return p.send.Write(frame)
	}
	sent, pending := p.sent, p.pending
	p.sent, p.pending = true, true
	n, err := p.send.Write(frame)
	// A complete object can dispatch before its newline. An incomplete frame
	// cannot undo an earlier delivery or its pending stage.
	if err != nil && !json.Valid(frame[:n]) {
		p.sent, p.pending = sent, pending
	}
	return n, err
}

func (p *transferPipe) exchange(req *guestfs.Request) (guestfs.Reply, error) {
	var reply guestfs.Reply
	if p.ctx.Err() != nil {
		return reply, status.FromContextError(p.ctx.Err()).Err()
	}
	var err error
	if req != nil {
		err = json.NewEncoder(p).Encode(req)
	}
	if err == nil {
		err = guestfs.ReadFrame(p.receive, &reply)
		if err == nil && reply.Disposed {
			p.pending = false
		}
	}
	if p.ctx.Err() != nil {
		return reply, status.FromContextError(p.ctx.Err()).Err()
	}
	if err != nil {
		if req != nil && req.Operation == "End" {
			return reply, status.Error(codes.Unavailable, "guest transfer lost; publication state unknown")
		}
		return reply, status.Error(codes.Unavailable, "guest transfer lost")
	}
	if reply.Code == codes.Unimplemented {
		return reply, unsupportedStatus(p.backend, p.operation, reply.Message)
	}
	return reply, status.Error(reply.Code, reply.Message)
}

func (s *e2bService) ReadFile(req *pb.RangeReadRequest, stream pb.FileTransfer_ReadFileServer) error {
	var mode string
	if req.Offset != 0 || req.Length != nil {
		mode = "range"
	}
	return s.call(stream.Context(), mode, []string{req.Path}, func(ctx context.Context, r *toolCallRecord) error {
		path, ok := s.filePath(req.Path)
		if !ok || req.Path == "" || req.Offset < 0 || req.GetLength() < 0 {
			return status.Error(codes.InvalidArgument, "invalid path or range")
		}
		r.Status = "failed"
		digest := sha256.New()
		var count int64
		err := s.transfer(ctx, "ReadFile", func(p *transferPipe) error {
			reply, err := p.exchange(&guestfs.Request{Operation: "ReadFile", Path: path, Offset: req.Offset, Length: req.Length})
			if err != nil {
				return err
			}
			if reply.Entry == nil {
				return status.Error(codes.Internal, "missing file header")
			}
			h := &pb.RangeReadHeader{Size: reply.Entry.Size, Entry: reply.Entry}
			if err := stream.Send(&pb.RangeReadResponse{Part: &pb.RangeReadResponse_Header{Header: h}}); err != nil {
				return err
			}
			for {
				reply, err := p.exchange(nil)
				if err != nil || reply.Disposed {
					return err
				}
				if err := stream.Send(&pb.RangeReadResponse{Part: &pb.RangeReadResponse_Chunk{Chunk: reply.Chunk}}); err != nil {
					return err
				}
				digest.Write(reply.Chunk)
				count += int64(len(reply.Chunk))
			}
		})
		r.Files = []fileRecord{{Path: path, Bytes: count}}
		if err == nil {
			r.Files[0].SHA256 = hex.EncodeToString(digest.Sum(nil))
		}
		return err
	})
}
