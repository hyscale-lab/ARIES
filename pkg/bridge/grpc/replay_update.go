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
const updateChunkOverhead = len("\x00\x00")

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
	if err != nil || string(fields["stdin_encoding"]) != `"utf-8"` ||
		!decodeEditString(chunk["before"], &update.Before) || !decodeEditString(chunk["after"], &update.After) {
		return nil, errors.New("Harbor Update File chunk is incomplete")
	}
	if raw, ok := chunk["second"]; ok && len(chunk) == chunkFields+1 {
		second, err := harborFields(raw)
		update.Second = new(replay.UpdateChunk)
		if err != nil || len(second) != chunkFields ||
			!decodeEditString(second["before"], &update.Second.Before) ||
			!decodeEditString(second["after"], &update.Second.After) {
			return nil, errors.New("Harbor Update File second chunk is incomplete")
		}
	} else if len(chunk) != chunkFields {
		return nil, errors.New("Harbor Update File chunk is incomplete")
	}
	_, err = validateHarborUpdate(name, update)
	return update, err
}

func validUpdateChunk(chunk *replay.UpdateChunk) bool {
	return chunk != nil && strings.HasSuffix(chunk.Before, "\n") &&
		(chunk.After == "" || strings.HasSuffix(chunk.After, "\n")) &&
		validEditText(chunk.Before) && validEditText(chunk.After) &&
		!strings.ContainsRune(chunk.Before, '\r') && !strings.ContainsRune(chunk.After, '\r')
}

func validateHarborUpdate(name string, update *replay.UpdateChunk) (int, error) {
	if !validHarborEditPath(name) || len(name) >= linuxPathMax ||
		name != strings.TrimSpace(name) || strings.ContainsAny(name, "\r\n") {
		return 0, errors.New("Harbor Update File path is invalid")
	}
	if !validUpdateChunk(update) {
		return 0, errors.New("Harbor Update File chunk is not LF text")
	}
	size := len(name) + len("\x00") + len(update.Before) + len(update.After) + updateChunkOverhead
	if second := update.Second; second != nil {
		if second.Second != nil || !validUpdateChunk(second) || second.Before == update.Before ||
			second.After == "" || update.After == "" || second.Before == second.After || update.Before == update.After {
			return 0, errors.New("Harbor Update File requires two distinct, nonempty changed chunks")
		}
		size += len(second.Before) + len(second.After) + updateChunkOverhead
	}
	if size > bridgekit.MaxRecordedInputBytes {
		return 0, errors.New("Harbor Update File input exceeds the bound")
	}
	return size, nil
}

func replayHarborUpdate(ctx context.Context, client sandboxv1.SandboxClient, call replay.Call) error {
	update := call.Update
	size, err := validateHarborUpdate(call.Path, update)
	if err != nil {
		return fmt.Errorf("replay call %d: %w", call.Sequence, err)
	}
	input := appendNULFields(make([]byte, 0, size), call.Path, update.Before, update.After)
	second := update.Second
	if second != nil {
		input = appendNULFields(input, second.Before, second.After)
	}
	script := fmt.Sprintf("limit=%d\nhas_second=%t\n", bridgekit.MaxRecordedInputBytes, second != nil) + harborUpdateScript
	return execHarborFixedScript(ctx, client, call, script, input, "Update File failed")
}
