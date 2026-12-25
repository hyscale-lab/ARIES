package grpc

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"time"

	pb "github.com/hyscale-lab/aries/pkg/bridge/grpc/v1"
	"github.com/hyscale-lab/aries/pkg/bridge/internal/bridgekit"
	"github.com/hyscale-lab/aries/pkg/bridge/target"
	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/deployment"
	"github.com/hyscale-lab/aries/pkg/runner"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func (svc *service) Exec(stream pb.Sandbox_ExecServer) (outcome error) {
	session := svc.session
	ctx, release := session.callContext(stream.Context())
	defer release()
	id, validID := incomingToolCallID(ctx)
	started := time.Now()
	record := toolCallRecord{ToolCallRecord: bridgekit.ToolCallRecord{
		OperationClass: kindExec, ToolCallID: id, Status: "rejected", ExitCode: refusedExitCode,
		StartedAt: bridgekit.FormatTime(started),
	}}
	raw := rawGRPCRecord{OperationClass: kindExec}
	defer func() {
		record.DurationMS = time.Since(started).Milliseconds()
		if outcome != nil {
			record.Error = status.Convert(outcome).Message()
			if status.Code(outcome) == codes.Canceled || status.Code(outcome) == codes.DeadlineExceeded {
				record.Status = "canceled"
			}
		}
		raw.StdinBytes = int64(len(raw.Stdin))
		record.StdinBytes = raw.StdinBytes
		record.Stdin, record.StdinEncoding = session.describeInput(raw.Stdin, raw.StdinBytes)
		session.writeRecord(record, raw)
	}()
	if session.revoked.Load() {
		return status.Error(codes.Unavailable, "session revoked")
	}
	if session.audit.Err() != nil {
		return status.Error(codes.Unavailable, auditFailed)
	}
	if !validID {
		return status.Error(codes.InvalidArgument, invalidToolCallID)
	}
	first, err := stream.Recv()
	if err != nil && err != io.EOF {
		return err
	}
	start := first.GetStart()
	if start == nil {
		return status.Error(codes.InvalidArgument, "first input must be Start")
	}
	raw.Script, raw.Login = start.Script, start.Login
	record.Command, record.CommandHash = start.Script, bridgekit.CommandHash(start.Script)
	if len(start.InitialStdin) > bridgekit.MaxRecordedInputBytes {
		return status.Error(codes.ResourceExhausted, "stdin exceeds the retained bound")
	}
	if strings.IndexByte(start.Script, 0) >= 0 {
		return status.Error(codes.InvalidArgument, "script contains NUL")
	}
	dir := session.sandbox.Workdir()
	if !bridgekit.ValidWorkdir(dir) {
		return status.Error(codes.FailedPrecondition, "sandbox workdir is not shell-neutral")
	}
	if start.Pty {
		capable, ok := session.sandbox.(runner.PTYSupport)
		if !ok || !capable.SupportsPTY() {
			return status.Error(codes.FailedPrecondition, "PTY unsupported")
		}
	}
	command := core.Command{Path: bridgekit.RemoteShellPath, Dir: dir, Args: []string{"-c", start.Script}, PTY: start.Pty}
	if start.Login {
		command.Args = append([]string{"-l"}, command.Args...)
	}
	record.Path, record.Workdir = command.Path, dir
	record.Argv = append([]string{command.Path}, command.Args...)
	serve := func(ctx context.Context, run target.CommandExec) error {
		return session.execCommand(ctx, stream, start, run, &record, &raw)
	}
	if grant, ok := session.sandbox.(target.CommandAdmission); ok {
		err := grant.WithAdmittedExec(ctx, command, serve)
		if errors.Is(err, target.ErrRevoked) {
			return status.Error(codes.Unavailable, "session revoked")
		}
		return err
	}
	return serve(ctx, func(ctx context.Context, in io.Reader, out, stderr io.Writer) (core.CommandResult, error) {
		return session.sandbox.ExecStream(ctx, command, in, out, stderr)
	})
}

func (session *bridgeSession) execCommand(ctx context.Context, stream pb.Sandbox_ExecServer, start *pb.Start, run target.CommandExec, record *toolCallRecord, raw *rawGRPCRecord) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	if session.revoked.Load() {
		return status.Error(codes.Unavailable, "session revoked")
	}
	if session.audit.Err() != nil {
		return status.Error(codes.Unavailable, auditFailed)
	}
	if err := ctx.Err(); err != nil {
		return execStatus(err)
	}
	record.Status = "failed"
	raw.Stdin = start.InitialStdin
	send := session.execSender(ctx, cancel, stream)
	if err := send(ctx, &pb.ExecEvent{Part: &pb.ExecEvent_Accepted{Accepted: &pb.Accepted{SupportsInterrupt: false}}}); err != nil {
		return execStatus(err)
	}
	inputs := session.execReceiver(ctx, cancel, stream)
	reader, writer := io.Pipe()
	stopClose := context.AfterFunc(ctx, func() { reader.CloseWithError(context.Cause(ctx)) })
	defer stopClose()
	inputCtx, stopInput := context.WithCancel(ctx)
	chunks := make(chan []byte)
	var inputWorkers sync.WaitGroup
	inputWorkers.Go(func() {
		for data := range chunks {
			if _, err := writer.Write(data); err != nil {
				if !errors.Is(err, io.ErrClosedPipe) && inputCtx.Err() == nil {
					cancel(err)
				}
				return
			}
		}
		if !start.Pty {
			writer.Close()
		}
	})
	inputWorkers.Go(func() { pumpInput(inputCtx, start.Pty, inputs, chunks, send, &raw.Stdin, cancel) })
	src := pb.OutputSource_OUTPUT_SOURCE_STDOUT
	if start.Pty {
		src = pb.OutputSource_OUTPUT_SOURCE_TERMINAL
	}
	stdout := &execOutput{ctx: ctx, source: src, send: send}
	stderr := &execOutput{ctx: ctx, source: pb.OutputSource_OUTPUT_SOURCE_STDERR, send: send}
	result, err := run(ctx, reader, stdout, stderr)
	stopInput()
	reader.Close()
	inputWorkers.Wait()
	writer.Close()
	record.StdoutBytes, record.StderrBytes = stdout.total, stderr.total
	record.Truncated = stdout.total > defaultOutputLimit || stderr.total > defaultOutputLimit
	if cause := context.Cause(ctx); cause != nil {
		return execStatus(cause)
	}
	if err != nil {
		return execStatus(err)
	}
	if result.ExitCode < 0 || result.ExitCode > 255 {
		return status.Error(codes.Internal, "invalid backend exit code")
	}
	if err := send(ctx, &pb.ExecEvent{Part: &pb.ExecEvent_Finished{Finished: &pb.Finished{ExitCode: int32(result.ExitCode), Reason: pb.Reason_REASON_COMPLETED, Truncated: record.Truncated}}}); err != nil {
		return execStatus(err)
	}
	record.Status, record.ExitCode = "completed", result.ExitCode
	return nil
}

// A blocked transport call ends when the handler returns. Stop joins both
// transport workers before it seals the audit. Only the sender writes events.
type sendEvent func(context.Context, *pb.ExecEvent) error

func (session *bridgeSession) execSender(ctx context.Context, cancel context.CancelCauseFunc, stream pb.Sandbox_ExecServer) sendEvent {
	type delivery struct {
		event *pb.ExecEvent
		done  chan error
	}
	events := make(chan delivery)
	session.wait.Add(1)
	go func() {
		defer session.wait.Done()
		for {
			select {
			case <-ctx.Done():
				return
			case d := <-events:
				err := stream.Send(d.event)
				d.done <- err
				if err != nil {
					cancel(err)
					return
				}
			}
		}
	}()
	return func(wait context.Context, event *pb.ExecEvent) error {
		d := delivery{event, make(chan error, 1)}
		select {
		case events <- d:
		case <-wait.Done():
			return context.Cause(wait)
		}
		select {
		case err := <-d.done:
			return err
		case <-wait.Done():
			return context.Cause(wait)
		}
	}
}

func (session *bridgeSession) execReceiver(ctx context.Context, cancel context.CancelCauseFunc, stream pb.Sandbox_ExecServer) <-chan *pb.ExecInput {
	inputs := make(chan *pb.ExecInput)
	session.wait.Add(1)
	go func() {
		defer session.wait.Done()
		defer close(inputs)
		for {
			msg, err := stream.Recv()
			if err != nil {
				if err != io.EOF {
					cancel(err)
				}
				return
			}
			select {
			case inputs <- msg:
			case <-ctx.Done():
				return
			}
		}
	}()
	return inputs
}

func execStatus(err error) error {
	// A placement refusal keeps its cause. call turns it into UNSUPPORTED.
	if errors.Is(err, deployment.ErrGuestPlacement) {
		return err
	}
	if _, ok := status.FromError(err); ok {
		return err
	}
	if bridgekit.HasCancellationCause(err) {
		return status.FromContextError(err).Err()
	}
	return status.Error(codes.Internal, "sandbox execution failed")
}

// The audit buffer is also the pending input queue. A writer borrows immutable
// prefixes. A stalled write cannot block validation or control handling, and
// one-byte messages do not allocate an unbounded queue of descriptors.
func pumpInput(ctx context.Context, pty bool, inputs <-chan *pb.ExecInput, chunks chan []byte, send sendEvent, retained *[]byte, cancel context.CancelCauseFunc) {
	defer func() {
		if chunks != nil {
			close(chunks)
		}
	}()
	offset := 0
	closed := false
	for {
		var next chan<- []byte
		pending := (*retained)[offset:]
		if len(pending) > 0 {
			next = chunks
		} else {
			if closed && chunks != nil {
				close(chunks)
				chunks = nil
			}
			if inputs == nil {
				return
			}
		}
		select {
		case <-ctx.Done():
			return
		case next <- pending:
			offset += len(pending)
		case msg, open := <-inputs:
			if !open {
				inputs = nil
				closed = true
				continue
			}
			switch part := msg.Part.(type) {
			case *pb.ExecInput_Stdin:
				if closed {
					cancel(status.Error(codes.InvalidArgument, "stdin already closed"))
					return
				}
				data := part.Stdin.Data
				if len(data) > chunkBytes || len(data) > bridgekit.MaxRecordedInputBytes-len(*retained) {
					cancel(status.Error(codes.ResourceExhausted, "stdin exceeds the input bound"))
					return
				}
				*retained = append(*retained, data...)
			case *pb.ExecInput_CloseStdin:
				if pty {
					cancel(status.Error(codes.InvalidArgument, "PTY has no independent stdin pipe"))
					return
				}
				closed = true
			case *pb.ExecInput_Interrupt:
				if err := send(ctx, &pb.ExecEvent{Part: &pb.ExecEvent_InterruptUnsupported{InterruptUnsupported: &pb.InterruptUnsupported{}}}); err != nil {
					if ctx.Err() == nil {
						cancel(err)
					}
					return
				}
			default:
				cancel(status.Error(codes.InvalidArgument, "unexpected input after Start"))
				return
			}
		}
	}
}

// Each source keeps its own byte count. Send bounded copies because a canceled
// write can return before gRPC has finished with the message.
type execOutput struct {
	ctx    context.Context
	source pb.OutputSource
	send   sendEvent
	mu     sync.Mutex
	total  int64
}

func (w *execOutput) Write(p []byte) (int, error) { return w.WriteContext(w.ctx, p) }

func (w *execOutput) WriteContext(ctx context.Context, p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	offered := len(p)
	available := defaultOutputLimit - min(w.total, defaultOutputLimit)
	w.total += int64(offered)
	p = p[:min(int64(offered), available)]
	sent := 0
	for len(p) > 0 {
		n := min(len(p), chunkBytes)
		output := &pb.Output{Source: w.source, Data: append([]byte(nil), p[:n]...)}
		if err := w.send(ctx, &pb.ExecEvent{Part: &pb.ExecEvent_Output{Output: output}}); err != nil {
			return sent, err
		}
		sent += n
		p = p[n:]
	}
	return offered, nil
}
