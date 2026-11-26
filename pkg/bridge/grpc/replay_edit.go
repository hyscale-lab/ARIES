package grpc

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"
	"unicode/utf8"

	sandboxv1 "github.com/hyscale-lab/aries/pkg/bridge/grpc/v1"
	"github.com/hyscale-lab/aries/pkg/bridge/internal/bridgekit"
	"github.com/hyscale-lab/aries/pkg/replay"
)

const (
	kindHarborEdit = "edit"
	// Reserve room for NUL separators, flags, and decimal fields.
	editFieldOverhead = 64
	editHunkFields    = 4
)

//go:embed replay_edit.sh
var harborEditScript string

func parseHarborEdit(fields map[string]json.RawMessage, name string, skipResponseCheck bool) (*replay.TextEdit, error) {
	for field := range fields {
		switch field {
		case "sequence", "run_id", "task_id", "sandbox_id", "tool_call_id", "step_target_at",
			"operation_class", "status", "stdin_encoding", "path", "edit":
		default:
			return nil, errors.New("Harbor Edit has unsupported fields")
		}
	}
	invalid := errors.New("Harbor Edit has invalid request or patch fields")
	request, err := harborFields(fields["edit"])
	mode := string(request["replace_all"])
	if err != nil || mode != "true" && mode != "false" {
		return nil, invalid
	}
	for key := range request {
		switch key {
		case "old_string", "new_string", "replace_all", "hunks":
		default:
			return nil, invalid
		}
	}
	edit := &replay.TextEdit{ReplaceAll: mode == "true"}
	if !decodeEditString(request["old_string"], &edit.OldString) || !decodeEditString(request["new_string"], &edit.NewString) {
		return nil, invalid
	}
	if data := request["hunks"]; data != nil {
		var hunks []json.RawMessage
		if json.Unmarshal(data, &hunks) != nil || hunks == nil {
			return nil, invalid
		}
		for _, data := range hunks {
			fields, err := harborFields(data)
			var hunk replay.EditHunk
			if err != nil || len(fields) != editHunkFields || json.Unmarshal(fields["old_start"], &hunk.OldStart) != nil ||
				json.Unmarshal(fields["new_start"], &hunk.NewStart) != nil ||
				!decodeEditString(fields["before"], &hunk.Before) || !decodeEditString(fields["after"], &hunk.After) {
				return nil, invalid
			}
			edit.Hunks = append(edit.Hunks, hunk)
		}
	}
	_, err = validateHarborEdit(name, edit, skipResponseCheck)
	return edit, err
}

func decodeEditString(data json.RawMessage, target *string) bool {
	return len(data) != 0 && data[0] == '"' && json.Unmarshal(data, target) == nil
}

func validEditText(text string) bool {
	return utf8.ValidString(text) && !strings.ContainsRune(text, 0)
}

func editLineCount(text string) int {
	lines := strings.Count(text, "\n")
	if text != "" && !strings.HasSuffix(text, "\n") {
		lines++
	}
	return lines
}

func validateHarborEdit(name string, edit *replay.TextEdit, skipResponseCheck bool) (int, error) {
	const (
		limit          = bridgekit.MaxRecordedInputBytes
		firstLine      = 1
		maxSingleHunks = 1
	)
	if !validEditText(name) || !path.IsAbs(name) || name == "/" || name != path.Clean(name) {
		return 0, errors.New("Harbor Edit path is invalid")
	}
	if edit == nil || edit.OldString == "" || !validEditText(edit.OldString) || !validEditText(edit.NewString) {
		return 0, errors.New("Harbor Edit text is invalid")
	}
	if !skipResponseCheck && len(edit.Hunks) == 0 {
		return 0, errors.New("Harbor Edit comparison evidence is missing")
	}
	if !edit.ReplaceAll && len(edit.Hunks) > maxSingleHunks {
		return 0, errors.New("Harbor Edit single replacement has more than one hunk")
	}
	size := editFieldOverhead + len(name) + len(edit.OldString) + len(edit.NewString)
	oldEnd, newEnd, offset := firstLine, firstLine, 0
	for index, hunk := range edit.Hunks {
		size += editFieldOverhead + len(hunk.Before) + len(hunk.After)
		if size > limit {
			return 0, errors.New("Harbor Edit input exceeds the bound")
		}
		if hunk.OldStart < oldEnd || hunk.OldStart > limit+firstLine ||
			hunk.NewStart < newEnd || hunk.NewStart > limit+firstLine ||
			hunk.NewStart-newEnd != hunk.OldStart-oldEnd || hunk.Before == hunk.After ||
			!validEditText(hunk.Before) || !validEditText(hunk.After) {
			return 0, errors.New("Harbor Edit patch is invalid")
		}
		if index < len(edit.Hunks)-1 && (hunk.Before != "" && !strings.HasSuffix(hunk.Before, "\n") ||
			hunk.After != "" && !strings.HasSuffix(hunk.After, "\n")) {
			return 0, errors.New("Harbor Edit patch continues after EOF")
		}
		oldEnd = hunk.OldStart + editLineCount(hunk.Before)
		newEnd = hunk.NewStart + editLineCount(hunk.After)
		if edit.ReplaceAll {
			count := strings.Count(hunk.Before, edit.OldString)
			resultSize := int64(len(hunk.Before)) + int64(count)*int64(len(edit.NewString)-len(edit.OldString))
			if count > 0 && int64(len(hunk.After)) == resultSize && strings.ReplaceAll(hunk.Before, edit.OldString, edit.NewString) == hunk.After {
				continue
			}
		} else if offset = singleEditOffset(hunk.Before, hunk.After, edit.OldString, edit.NewString); offset >= 0 {
			continue
		}
		return 0, errors.New("Harbor Edit patch contradicts replacement")
	}
	if size > limit {
		return 0, errors.New("Harbor Edit input exceeds the bound")
	}
	return offset, nil
}

// singleEditOffset requires exactly one offset that produces the full postimage.
func singleEditOffset(before, after, old, replacement string) int {
	if len(after) != len(before)-len(old)+len(replacement) {
		return -1
	}
	// Only consider offsets that leave the shared prefix and suffix unchanged.
	common := min(len(before), len(after))
	prefix, suffix := 0, 0
	for prefix < common && before[prefix] == after[prefix] {
		prefix++
	}
	for suffix < common && before[len(before)-1-suffix] == after[len(after)-1-suffix] {
		suffix++
	}
	first := max(0, len(before)-suffix-len(old))
	end := min(len(before), prefix+len(old))
	offset := -1
	for first <= end {
		index := strings.Index(before[first:end], old)
		if index < 0 {
			break
		}
		first += index
		if strings.HasPrefix(after[first:], replacement) {
			if offset >= 0 {
				return -1
			}
			offset = first
		}
		first++
	}
	return offset
}

func replayHarborEdit(ctx context.Context, client sandboxv1.SandboxClient, call replay.Call, skipResponseCheck bool) error {
	offset, err := validateHarborEdit(call.Path, call.Edit, skipResponseCheck)
	if err != nil {
		return fmt.Errorf("replay call %d: %w", call.Sequence, err)
	}
	edit := call.Edit
	var input []byte
	add := func(fields ...string) {
		for _, field := range fields {
			input = append(input, field...)
			input = append(input, 0)
		}
	}
	add(call.Path, edit.OldString, edit.NewString, strconv.FormatBool(edit.ReplaceAll),
		strconv.Itoa(bridgekit.MaxRecordedInputBytes), strconv.Itoa(len(edit.Hunks)), strconv.Itoa(offset))
	for _, hunk := range edit.Hunks {
		add(strconv.Itoa(hunk.OldStart), hunk.Before, hunk.After)
	}
	response, err := client.Exec(ctx, &sandboxv1.ExecRequest{Script: harborEditScript, Stdin: input})
	if err != nil {
		return replayRPCError(call, err)
	}
	if err := checkHarborExec(call, response, nil, true); err != nil {
		return err
	}
	if response.GetExitCode() != 0 {
		return fmt.Errorf("replay call %d Edit did not publish the replacement", call.Sequence)
	}
	return nil
}
