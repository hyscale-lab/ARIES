package grpc

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"time"

	sandboxv1 "github.com/hyscale-lab/aries/pkg/bridge/grpc/v1"
	"github.com/hyscale-lab/aries/pkg/replay"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// ReplayCalls sends a validated plan through a ready, private bridge client.
// It does not return while any started call can still use the bridge.
func ReplayCalls(ctx context.Context, callTimeout time.Duration, client sandboxv1.SandboxClient, plan replay.Plan) error {
	if len(plan.Calls) == 0 {
		return ctx.Err()
	}
	if plan.OriginType != "" && plan.OriginType != replay.OriginARIES && plan.OriginType != replay.OriginHarbor {
		return errors.New("replay caller does not support the plan origin")
	}
	if plan.HasWrapper() && plan.ATIF == nil {
		return errors.New("Harbor wrapper replay requires the ATIF schedule")
	}
	for _, call := range plan.Calls {
		if call.StdoutSpill != nil && plan.ATIF == nil {
			return errors.New("Harbor stdout spill replay requires the ATIF schedule")
		}
	}
	if _, bounded := ctx.Deadline(); !bounded {
		return errors.New("replay caller requires a deadline")
	}
	callsCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	results := make(chan error, len(plan.Calls))
	active := 0
	var failure error
	var cleanup *time.Timer
	var cleanupDone <-chan time.Time
	ctxDone := ctx.Done()
	defer func() {
		if cleanup != nil {
			cleanup.Stop()
		}
	}()
	fail := func(err error) {
		if err != nil && failure == nil {
			failure = err
			cancel()
			ctxDone = nil
			cleanup = time.NewTimer(defaultBridgeCleanup)
			cleanupDone = cleanup.C
		}
	}
	collect := func(err error) {
		active--
		fail(err)
	}
	drain := func() error {
		for active > 0 {
			select {
			case err := <-results:
				collect(err)
			case <-ctxDone:
				fail(ctx.Err())
			case <-cleanupDone:
				return errors.Join(failure, errors.New("replay caller termination is unconfirmed"))
			}
		}
		return failure
	}
	origin := time.Now()
	if plan.ReplayAt != nil {
		// Map the cross-process wall time to this process's monotonic clock once.
		origin = origin.Add(plan.ReplayAt.Round(0).Sub(origin.Round(0)))
	}
launch:
	for index, call := range plan.Calls {
		target := origin.Add(call.StartOffset)
		if plan.ATIF != nil {
			if err := drain(); err != nil {
				return err
			}
			target = time.Time{}
			if sourceTarget := plan.ATIF.CallTarget(call, index == 0); sourceTarget != nil && plan.ATIF.SourceAt != nil {
				target = origin.Add(sourceTarget.Sub(*plan.ATIF.SourceAt))
			}
		}
		for failure == nil {
			wait := time.Until(target)
			if wait <= 0 {
				break
			}
			timer := time.NewTimer(wait)
			select {
			case err := <-results:
				collect(err)
			case <-ctxDone:
				fail(ctx.Err())
			case <-timer.C:
			}
			timer.Stop()
		}
		// Collect completed calls before an overdue launch.
		for failure == nil && active > 0 {
			select {
			case err := <-results:
				collect(err)
			default:
				goto ready
			}
		}
	ready:
		if failure != nil {
			break launch
		}
		if err := ctx.Err(); err != nil {
			fail(err)
			break launch
		}
		active++
		callCtx, done := context.WithTimeout(callsCtx, callTimeout)
		go func() {
			defer done()
			err := replayCall(callCtx, client, call, plan.OriginType == replay.OriginHarbor, plan.SkipResponseCheck)
			if err != nil && plan.ATIF != nil {
				err = errors.Join(err, callCtx.Err())
			}
			results <- err
		}()
	}
	if err := drain(); err != nil {
		return err
	}
	wait := plan.FinalWait
	if plan.ATIF != nil {
		wait = 0
		if plan.ATIF.SourceAt != nil {
			wait = time.Until(origin.Add(plan.ATIF.PhaseEnd.Sub(*plan.ATIF.SourceAt)))
		}
	}
	if wait > 0 {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return ctx.Err()
}

func replayCall(ctx context.Context, client sandboxv1.SandboxClient, call replay.Call, harbor, skipResponseCheck bool) error {
	wrapper := call.Operation == replay.WrapperOperation
	update := call.Operation == "UpdateFile"
	if (wrapper || call.Wrapper != nil || call.Foreground) && (!wrapper || !harbor || !skipResponseCheck || call.Wrapper == nil) {
		return fmt.Errorf("replay call %d has invalid wrapper evidence", call.Sequence)
	}
	if (update || call.Update != nil) && (!update || !harbor || !skipResponseCheck || call.Update == nil ||
		call.HarborOutput != nil || call.HarborToolError != nil || call.HarborTruncated ||
		call.ExitCode != nil || call.Edit != nil || call.Script != "" || call.Login ||
		call.Workdir != "" || len(call.Body) != 0 || call.FirstLine != 0 || call.MaxLines != 0 ||
		call.MaxLineBytes != 0 || call.MaxBytes != 0) {
		return fmt.Errorf("replay call %d has invalid Update File evidence", call.Sequence)
	}
	if observer := call.CoveredObserver; observer != nil &&
		(!wrapper || !call.Foreground || !validCoveredObserver(call, observer.ToolCallID, observer.StepTargetAt)) {
		return fmt.Errorf("replay call %d has invalid covered observer evidence", call.Sequence)
	}
	if harbor && (call.ResponseSHA256 != "" || call.ResponseBytes != 0 || call.ResponseCode != "" ||
		!wrapper && !update && call.Operation != "Exec" && call.Operation != "WriteFile" && call.Operation != "ReadLines" && call.Operation != "ReadFile" && call.Operation != "Edit" && call.Operation != "AddFile" ||
		call.Operation == "Edit" && (call.HarborOutput != nil || call.HarborToolError != nil || call.HarborTruncated || call.ExitCode != nil) ||
		call.Operation == "Exec" && !skipResponseCheck && call.HarborOutput == nil ||
		call.Operation == "WriteFile" && (call.HarborOutput != nil || call.HarborTruncated) ||
		call.Operation == "ReadLines" && (call.FirstLine <= 0 || call.MaxLines <= 0) ||
		call.Operation == "ReadFile" && (call.FirstLine != 0 || call.MaxLines != 0) ||
		(call.Operation == "ReadLines" || call.Operation == "ReadFile") && (!skipResponseCheck ||
			call.MaxLineBytes != 0 || call.MaxBytes != 0 || len(call.Body) != 0 || call.ExitCode != nil ||
			call.HarborOutput != nil || call.HarborToolError != nil || call.HarborTruncated)) {
		return fmt.Errorf("replay call %d has invalid Harbor evidence", call.Sequence)
	}
	if call.Sequence != 0 {
		ctx = metadata.AppendToOutgoingContext(ctx, replaySourceSequenceKey, strconv.FormatUint(call.Sequence, replaySequenceBase))
	}
	if call.ToolCallID != "" {
		ctx = metadata.AppendToOutgoingContext(ctx, toolCallIDKey, call.ToolCallID)
	}
	if call.StdoutSpill != nil {
		if !harbor || !skipResponseCheck || call.Operation != "Exec" || len(call.Body) != 0 ||
			call.Login || call.HarborOutput != nil || call.HarborToolError != nil || call.HarborTruncated ||
			call.ExitCode != nil || call.Path != "" || call.Edit != nil || call.Wrapper != nil {
			return fmt.Errorf("replay call %d has invalid Bash stdout spill evidence", call.Sequence)
		}
		return replayHarborStdoutSpill(ctx, client, call)
	}
	var outcome *responseOutcome
	var err error
	var written *sandboxv1.WriteFileResponse
	var exitCodeChanged bool
	switch call.Operation {
	case replay.WrapperOperation:
		return replayHarborWrapper(ctx, client, call)
	case "UpdateFile":
		return replayHarborUpdate(ctx, client, call)
	case "AddFile":
		if !harbor || !skipResponseCheck || call.HarborOutput != nil || call.HarborToolError != nil ||
			call.HarborTruncated || call.ExitCode != nil || call.Edit != nil || call.Script != "" || call.Login {
			return fmt.Errorf("replay call %d has invalid Add File evidence", call.Sequence)
		}
		return replayHarborAdd(ctx, client, call)
	case "Edit":
		if !harbor {
			return fmt.Errorf("replay call %d has unknown operation", call.Sequence)
		}
		return replayHarborEdit(ctx, client, call, skipResponseCheck)
	case "Exec":
		response, callErr := client.Exec(ctx, &sandboxv1.ExecRequest{Script: call.Script, Stdin: call.Body, Login: call.Login})
		if harbor || skipResponseCheck {
			return checkHarborExec(call, response, callErr, skipResponseCheck)
		}
		outcome = newResponseOutcome(sandboxv1.Sandbox_Exec_FullMethodName)
		err = callErr
		if err == nil {
			outcome.message(response)
			exitCodeChanged = response.GetExitCode() != call.StrictExitCode()
		}
	case "Stat":
		if !skipResponseCheck {
			outcome = newResponseOutcome(sandboxv1.Sandbox_Stat_FullMethodName)
		}
		response, callErr := client.Stat(ctx, &sandboxv1.StatRequest{Path: call.Path})
		err = callErr
		if err == nil {
			outcome.message(response)
		}
	case "ReadFile":
		if !skipResponseCheck {
			outcome = newResponseOutcome(sandboxv1.Sandbox_ReadFile_FullMethodName)
		}
		var stream sandboxv1.Sandbox_ReadFileClient
		stream, err = client.ReadFile(ctx, &sandboxv1.ReadFileRequest{Path: call.Path, MaxBytes: call.MaxBytes})
		if harbor {
			if err != nil {
				return replayRPCError(call, err)
			}
			return checkHarborReadFile(call, stream)
		}
		if err == nil {
			chunks := &chunkWriter{send: func(body []byte) error {
				outcome.message(&sandboxv1.ReadFileResponse{Part: &sandboxv1.ReadFileResponse_Chunk{Chunk: body}})
				return nil
			}}
			for {
				response, recvErr := stream.Recv()
				if recvErr != nil {
					if recvErr != io.EOF {
						err = recvErr
					}
					_ = chunks.flush()
					break
				}
				if skipResponseCheck {
					continue
				}
				if response.GetHeader() != nil {
					_ = chunks.flush()
					outcome.message(response)
				} else if response.GetPart() != nil {
					_, _ = chunks.Write(response.GetChunk())
				}
			}
		}
	case "ReadLines":
		if !skipResponseCheck {
			outcome = newResponseOutcome(sandboxv1.Sandbox_ReadLines_FullMethodName)
		}
		var stream sandboxv1.Sandbox_ReadLinesClient
		stream, err = client.ReadLines(ctx, &sandboxv1.ReadLinesRequest{Path: call.Path, FirstLine: call.FirstLine, MaxLines: call.MaxLines, MaxLineBytes: call.MaxLineBytes})
		if harbor {
			if err != nil {
				return replayRPCError(call, err)
			}
			return checkHarborReadLines(call, stream)
		}
		if err == nil {
			chunks := &chunkWriter{send: func(body []byte) error {
				outcome.message(&sandboxv1.ReadLinesResponse{Part: &sandboxv1.ReadLinesResponse_Chunk{Chunk: body}})
				return nil
			}}
			for {
				response, recvErr := stream.Recv()
				if recvErr != nil {
					if recvErr != io.EOF {
						err = recvErr
					}
					_ = chunks.flush()
					break
				}
				if skipResponseCheck {
					continue
				}
				if response.GetSummary() != nil {
					_ = chunks.flush()
					outcome.message(response)
				} else if response.GetPart() != nil {
					_, _ = chunks.Write(response.GetChunk())
				}
			}
		}
	case "WriteFile":
		if !harbor && !skipResponseCheck {
			outcome = newResponseOutcome(sandboxv1.Sandbox_WriteFile_FullMethodName)
		}
		var stream sandboxv1.Sandbox_WriteFileClient
		stream, err = client.WriteFile(ctx)
		if err == nil {
			err = stream.Send(&sandboxv1.WriteFileRequest{Part: &sandboxv1.WriteFileRequest_Header{Header: &sandboxv1.WriteFileHeader{Path: call.Path, Size: int64(len(call.Body))}}})
		}
		for offset := 0; err == nil && offset < len(call.Body); offset += chunkBytes {
			end := min(offset+chunkBytes, len(call.Body))
			err = stream.Send(&sandboxv1.WriteFileRequest{Part: &sandboxv1.WriteFileRequest_Chunk{Chunk: call.Body[offset:end]}})
		}
		if err == nil {
			written, err = stream.CloseAndRecv()
			if err == nil && outcome != nil {
				outcome.message(written)
			}
		} else if skipResponseCheck && stream != nil && errors.Is(err, io.EOF) {
			// Send returns EOF when the final RPC status is waiting to be read.
			if _, recvErr := stream.CloseAndRecv(); recvErr != nil {
				err = recvErr
			}
		}
		if harbor || skipResponseCheck {
			if err != nil {
				if skipResponseCheck {
					return replayRPCError(call, err)
				}
				return fmt.Errorf("replay call %d WriteFile RPC failed (%s)", call.Sequence, status.Code(err))
			}
			if written == nil || written.GetBytesWritten() != int64(len(call.Body)) {
				return fmt.Errorf("replay call %d WriteFile write length mismatch", call.Sequence)
			}
			return nil
		}
	default:
		return fmt.Errorf("replay call %d has unknown operation", call.Sequence)
	}
	if skipResponseCheck {
		if err != nil {
			return replayRPCError(call, err)
		}
		return nil
	}
	outcome.field([]byte(status.Code(err).String()))
	outcome.field([]byte(status.Convert(err).Message()))
	if outcome.invalid || outcome.bytes != call.ResponseBytes || status.Code(err).String() != call.ResponseCode || exitCodeChanged || written != nil && written.GetBytesWritten() != int64(len(call.Body)) {
		return fmt.Errorf("replay call %d %s response mismatch", call.Sequence, call.Operation)
	}
	return nil
}

func checkHarborReadFile(call replay.Call, stream sandboxv1.Sandbox_ReadFileClient) error {
	invalid := fmt.Errorf("replay call %d has an invalid ReadFile stream", call.Sequence)
	response, err := stream.Recv()
	if err != nil {
		if err == io.EOF {
			return invalid
		}
		return replayRPCError(call, err)
	}
	header := response.GetHeader()
	if header == nil || header.Size < 0 || header.Truncated {
		return invalid
	}
	remaining := header.Size
	for {
		response, err := stream.Recv()
		if err == io.EOF {
			if remaining == 0 {
				return nil
			}
			return invalid
		}
		if err != nil {
			return replayRPCError(call, err)
		}
		chunk, ok := response.GetPart().(*sandboxv1.ReadFileResponse_Chunk)
		if !ok || int64(len(chunk.Chunk)) > remaining {
			return invalid
		}
		remaining -= int64(len(chunk.Chunk))
	}
}

func checkHarborReadLines(call replay.Call, stream sandboxv1.Sandbox_ReadLinesClient) error {
	var summary *sandboxv1.ReadLinesSummary
	var size, lineFeeds int64
	var endsWithLF bool
	for {
		response, err := stream.Recv()
		if err != nil {
			if err != io.EOF {
				return replayRPCError(call, err)
			}
			if summary != nil && validHarborReadLinesWindow(call, summary, size, lineFeeds, endsWithLF) {
				return nil
			}
			break
		}
		if summary != nil {
			break
		}
		if chunk, ok := response.GetPart().(*sandboxv1.ReadLinesResponse_Chunk); ok {
			body := chunk.Chunk
			if int64(len(body)) > math.MaxInt64-size {
				break
			}
			if len(body) > 0 {
				size += int64(len(body))
				lineFeeds += int64(bytes.Count(body, newlineByte))
				endsWithLF = bytes.HasSuffix(body, newlineByte)
			}
			continue
		}
		summary = response.GetSummary()
		if summary == nil {
			break
		}
	}
	return fmt.Errorf("replay call %d has an invalid ReadLines stream", call.Sequence)
}

func validHarborReadLinesWindow(call replay.Call, summary *sandboxv1.ReadLinesSummary, size, lineFeeds int64, endsWithLF bool) bool {
	hasTail := !summary.EndsWithNewline && summary.Size > 0
	if summary.TotalLines < 0 || summary.Size < summary.TotalLines ||
		summary.EndsWithNewline && summary.TotalLines == 0 ||
		hasTail && summary.Size == summary.TotalLines {
		return false
	}
	// TotalLines counts LF bytes. A nonempty unterminated last line adds one logical line.
	remainingLF := summary.TotalLines - (call.FirstLine - 1)
	wantLF := min(max(remainingLF, 0), call.MaxLines)
	if lineFeeds != wantLF || summary.More != (remainingLF > call.MaxLines) {
		return false
	}
	tailInWindow := hasTail && remainingLF >= 0 && remainingLF < call.MaxLines
	minWindow, minOutside := wantLF, summary.TotalLines-wantLF
	if tailInWindow {
		minWindow++
	} else if hasTail {
		minOutside++
	}
	// A window that selects no lines has no bytes. A full window has every byte.
	if minWindow == 0 {
		return size == 0
	}
	return size >= minWindow && size <= summary.Size-minOutside &&
		(minOutside != 0 || size == summary.Size) && endsWithLF != tailInWindow
}

func appendNULFields(input []byte, fields ...string) []byte {
	for _, field := range fields {
		input = append(append(input, field...), '\x00')
	}
	return input
}

func execHarborFixedScript(ctx context.Context, client sandboxv1.SandboxClient, call replay.Call, script string, input []byte, exitError string) error {
	response, err := client.Exec(ctx, &sandboxv1.ExecRequest{Script: script, Stdin: input})
	if err := checkHarborExec(call, response, err, true); err != nil {
		return err
	}
	if response.GetExitCode() != 0 {
		return fmt.Errorf("replay call %d %s", call.Sequence, exitError)
	}
	return nil
}

func checkHarborExec(call replay.Call, response *sandboxv1.ExecResponse, err error, skipResponseCheck bool) error {
	if err != nil {
		if skipResponseCheck {
			return replayRPCError(call, err)
		}
		return fmt.Errorf("replay call %d Exec RPC failed (%s)", call.Sequence, status.Code(err))
	}
	if response.GetReason() != sandboxv1.Reason_REASON_COMPLETED {
		if skipResponseCheck {
			switch response.GetReason() {
			case sandboxv1.Reason_REASON_CANCELED:
				return fmt.Errorf("replay call %d Exec did not complete: %w", call.Sequence, context.Canceled)
			case sandboxv1.Reason_REASON_TIMED_OUT:
				return fmt.Errorf("replay call %d Exec did not complete: %w", call.Sequence, context.DeadlineExceeded)
			}
		}
		return fmt.Errorf("replay call %d Exec did not complete", call.Sequence)
	}
	if skipResponseCheck {
		return nil
	}
	if response.GetExitCode() != call.StrictExitCode() {
		return fmt.Errorf("replay call %d Exec exit code mismatch", call.Sequence)
	}
	if !call.HarborTruncated && !response.GetTruncated() &&
		len(*call.HarborOutput) != len(response.GetStdout())+len(response.GetStderr()) {
		return fmt.Errorf("replay call %d Exec output length mismatch", call.Sequence)
	}
	return nil
}

func replayRPCError(call replay.Call, err error) error {
	switch status.Code(err) {
	case codes.Canceled:
		err = context.Canceled
	case codes.DeadlineExceeded:
		err = context.DeadlineExceeded
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("replay call %d %s RPC failed: %w", call.Sequence, call.Operation, err)
	}
	return fmt.Errorf("replay call %d %s RPC failed (%s)", call.Sequence, call.Operation, status.Code(err))
}
