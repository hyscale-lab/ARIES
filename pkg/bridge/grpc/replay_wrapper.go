package grpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	sandboxv1 "github.com/hyscale-lab/aries/pkg/bridge/grpc/v1"
	"github.com/hyscale-lab/aries/pkg/bridge/internal/codexreplay"
	"github.com/hyscale-lab/aries/pkg/replay"
)

const kindHarborWrapper = "wrapper"

func parseHarborWrapper(fields map[string]json.RawMessage, unchecked bool) (*replay.Wrapper, error) {
	if !unchecked {
		return nil, errors.New("Harbor wrapper comparison evidence is unavailable")
	}
	for key := range fields {
		switch key {
		case "sequence", "run_id", "task_id", "sandbox_id", "tool_call_id", "step_target_at",
			"operation_class", "status", "wrapper":
		default:
			return nil, errors.New("Harbor wrapper has unsupported fields")
		}
	}
	request, err := harborFields(fields["wrapper"])
	var wrapper replay.Wrapper
	login := string(request["login"])
	const wrapperFields = 3
	if err != nil || len(request) != wrapperFields || login != "true" && login != "false" ||
		!decodeEditString(request["script"], &wrapper.Script) || !decodeEditString(request["workdir"], &wrapper.Workdir) {
		return nil, errors.New("Harbor wrapper fields are invalid")
	}
	wrapper.Login = login == "true"
	if _, err := codexreplay.Input(&wrapper, codexreplay.MaxTimeoutMS); err != nil {
		return nil, err
	}
	return &wrapper, nil
}

func replayHarborWrapper(ctx context.Context, client sandboxv1.SandboxClient, call replay.Call) error {
	if call.Script != "" || call.Login || call.Workdir != "" || call.Path != "" || call.Edit != nil ||
		len(call.Body) != 0 || call.MaxBytes != 0 || call.FirstLine != 0 || call.MaxLines != 0 || call.MaxLineBytes != 0 ||
		call.HarborOutput != nil || call.HarborToolError != nil || call.HarborTruncated || call.ExitCode != nil {
		return fmt.Errorf("replay call %d has conflicting wrapper fields", call.Sequence)
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		return errors.New("Harbor wrapper requires a deadline")
	}
	remaining := time.Until(deadline)
	if remaining <= 0 {
		return context.DeadlineExceeded
	}
	input, err := codexreplay.Input(call.Wrapper, min(max(remaining.Milliseconds(), 1), codexreplay.MaxTimeoutMS))
	if err != nil {
		return fmt.Errorf("replay call %d: %w", call.Sequence, err)
	}
	const clientScript = "exec " + codexreplay.Node + " " + codexreplay.Runner + " " + codexreplay.Socket
	response, err := client.Exec(ctx, &sandboxv1.ExecRequest{Script: clientScript, Stdin: input})
	if err != nil {
		return replayRPCError(call, err)
	}
	if err := checkHarborExec(call, response, nil, true); err != nil {
		return err
	}
	if response.GetExitCode() != 0 {
		return fmt.Errorf("replay call %d wrapper client failed (status %d)", call.Sequence, response.GetExitCode())
	}
	const replyFields = 2
	invalid := fmt.Errorf("replay call %d has an invalid wrapper reply", call.Sequence)
	if response.GetTruncated() || !json.Valid(response.GetStdout()) {
		return invalid
	}
	fields, err := harborFields(response.GetStdout())
	if err != nil || len(fields) != replyFields {
		return invalid
	}
	var exit int64
	var output []json.RawMessage
	const maxOutputStrings = 2
	if string(fields["exit_code"]) != "null" && json.Unmarshal(fields["exit_code"], &exit) != nil ||
		json.Unmarshal(fields["output"], &output) != nil || len(output) == 0 || len(output) > maxOutputStrings {
		return invalid
	}
	for _, entry := range output {
		if !decodeEditString(entry, new(string)) {
			return invalid
		}
	}
	return nil
}
