package grpc

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	sandboxv1 "github.com/hyscale-lab/aries/pkg/bridge/grpc/v1"
	"github.com/hyscale-lab/aries/pkg/bridge/internal/bridgekit"
	"github.com/hyscale-lab/aries/pkg/replay"
)

const kindHarborUpdate = "update"
const updateFieldOverhead = len("\x00\x00\x00")

//go:embed replay_update.sh
var harborUpdateScript string

func parseHarborUpdate(fields map[string]json.RawMessage, name string, skipResponseCheck bool) (*replay.UpdateChunk, error) {
	for field := range fields {
		switch field {
		case "sequence", "run_id", "task_id", "sandbox_id", "tool_call_id", "step_target_at",
			"operation_class", "status", "stdin_encoding", "path", "update":
		default:
			return nil, errors.New("Harbor Update File has unsupported fields")
		}
	}
	if !skipResponseCheck {
		return nil, errors.New("Harbor Update File comparison evidence is missing")
	}
	chunk, err := harborFields(fields["update"])
	update := new(replay.UpdateChunk)
	const chunkFields = 2
	if err != nil || len(chunk) != chunkFields || string(fields["stdin_encoding"]) != `"utf-8"` ||
		!decodeEditString(chunk["before"], &update.Before) || !decodeEditString(chunk["after"], &update.After) {
		return nil, errors.New("Harbor Update File chunk is incomplete")
	}
	return update, validateHarborUpdate(name, update)
}

func validateHarborUpdate(name string, update *replay.UpdateChunk) error {
	if !validHarborEditPath(name) || len(name) >= linuxPathMax ||
		name != strings.TrimSpace(name) || strings.ContainsAny(name, "\r\n") {
		return errors.New("Harbor Update File path is invalid")
	}
	if update == nil || update.Before == "" || !strings.HasSuffix(update.Before, "\n") ||
		update.After != "" && !strings.HasSuffix(update.After, "\n") ||
		!validEditText(update.Before) || !validEditText(update.After) ||
		strings.ContainsRune(update.Before, '\r') || strings.ContainsRune(update.After, '\r') {
		return errors.New("Harbor Update File chunk is not LF text")
	}
	if len(name)+len(update.Before)+len(update.After)+updateFieldOverhead > bridgekit.MaxRecordedInputBytes {
		return errors.New("Harbor Update File input exceeds the bound")
	}
	return nil
}

func replayHarborUpdate(ctx context.Context, client sandboxv1.SandboxClient, call replay.Call) error {
	if err := validateHarborUpdate(call.Path, call.Update); err != nil {
		return fmt.Errorf("replay call %d: %w", call.Sequence, err)
	}
	input := []byte(call.Path + "\x00" + call.Update.Before + "\x00" + call.Update.After + "\x00")
	script := fmt.Sprintf("limit=%d\n", bridgekit.MaxRecordedInputBytes) + harborUpdateScript
	response, err := client.Exec(ctx, &sandboxv1.ExecRequest{Script: script, Stdin: input})
	if err := checkHarborExec(call, response, err, true); err != nil {
		return err
	}
	if response.GetExitCode() != 0 {
		return fmt.Errorf("replay call %d Update File failed", call.Sequence)
	}
	return nil
}
