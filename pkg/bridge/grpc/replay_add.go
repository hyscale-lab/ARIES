package grpc

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"
	"unicode/utf8"

	sandboxv1 "github.com/hyscale-lab/aries/pkg/bridge/grpc/v1"
	"github.com/hyscale-lab/aries/pkg/bridge/internal/bridgekit"
	"github.com/hyscale-lab/aries/pkg/replay"
)

const kindHarborAdd = "add"
const addFieldOverhead = len("\x00\x00")

// Linux PATH_MAX includes the terminating NUL.
const linuxPathMax = 4096

//go:embed replay_add.sh
var harborAddScript string

func parseHarborAdd(fields map[string]json.RawMessage, call replay.Call, record toolCallRecord, skipResponseCheck bool) error {
	for field := range fields {
		switch field {
		case "sequence", "run_id", "task_id", "sandbox_id", "tool_call_id", "step_target_at",
			"operation_class", "status", "stdin_encoding", "path", "stdin", "stdin_bytes":
		default:
			return errors.New("Harbor Add File has unsupported fields")
		}
	}
	if !skipResponseCheck {
		return errors.New("Harbor Add File comparison evidence is missing")
	}
	if len(fields["stdin"]) == 0 || fields["stdin"][0] != '"' || !validReplayNumber(fields["stdin_bytes"]) ||
		record.StdinEncoding != "utf-8" || int64(len(call.Body)) != record.StdinBytes {
		return errors.New("Harbor Add File input is incomplete")
	}
	return validateHarborAdd(call.Path, call.Body)
}

func validateHarborAdd(name string, body []byte) error {
	if len(name) >= linuxPathMax || !utf8.ValidString(name) || !path.IsAbs(name) || name == "/" ||
		name != path.Clean(name) || strings.ContainsAny(name, "\x00\r\n") || name != strings.TrimSpace(name) {
		return errors.New("Harbor Add File path is invalid")
	}
	if len(name)+len(body)+addFieldOverhead > bridgekit.MaxRecordedInputBytes {
		return errors.New("Harbor Add File input exceeds the bound")
	}
	if !utf8.Valid(body) || bytes.ContainsAny(body, "\x00\r") || len(body) != 0 && body[len(body)-1] != '\n' {
		return errors.New("Harbor Add File body is not LF text")
	}
	return nil
}

func replayHarborAdd(ctx context.Context, client sandboxv1.SandboxClient, call replay.Call) error {
	if err := validateHarborAdd(call.Path, call.Body); err != nil {
		return fmt.Errorf("replay call %d: %w", call.Sequence, err)
	}
	input := make([]byte, 0, len(call.Path)+len(call.Body)+addFieldOverhead)
	input = append(input, call.Path...)
	input = append(input, 0)
	input = append(input, call.Body...)
	input = append(input, 0)
	response, err := client.Exec(ctx, &sandboxv1.ExecRequest{Script: harborAddScript, Stdin: input})
	if err := checkHarborExec(call, response, err, true); err != nil {
		return err
	}
	if response.GetExitCode() != 0 {
		return fmt.Errorf("replay call %d Add File write failed", call.Sequence)
	}
	return nil
}
