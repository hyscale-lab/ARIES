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
	editProofPasses   = 4
	firstLine         = 1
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
	if edit.OldString == "" {
		const singleHunk = 1
		if !validHarborEditPath(name) || string(fields["stdin_encoding"]) != `"utf-8"` ||
			edit.ReplaceAll || len(edit.Hunks) != singleHunk || !validEditText(edit.NewString) || !strings.HasSuffix(edit.NewString, "\n") {
			return nil, invalid
		}
		hunk := edit.Hunks[0]
		if hunk.OldStart != firstLine || hunk.NewStart != firstLine || hunk.Before != "" || hunk.After != edit.NewString {
			return nil, invalid
		}
		size := editFieldOverhead + len(name) + len(edit.NewString) + editFieldOverhead + len(hunk.After)
		if size > bridgekit.MaxRecordedInputBytes {
			return nil, errors.New("Harbor Edit input exceeds the bound")
		}
		if !skipResponseCheck {
			return nil, errors.New("Harbor WriteFile comparison evidence is missing")
		}
		return edit, nil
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

func validHarborEditPath(name string) bool {
	return validEditText(name) && path.IsAbs(name) && name != "/" && name == path.Clean(name)
}

func editLineCount(text string) int {
	lines := strings.Count(text, "\n")
	if text != "" && !strings.HasSuffix(text, "\n") {
		lines++
	}
	return lines
}

func validateHarborEdit(name string, edit *replay.TextEdit, skipResponseCheck bool) (int, error) {
	const limit = bridgekit.MaxRecordedInputBytes
	if !validHarborEditPath(name) {
		return 0, errors.New("Harbor Edit path is invalid")
	}
	if edit == nil || edit.OldString == "" || !validEditText(edit.OldString) || !validEditText(edit.NewString) {
		return 0, errors.New("Harbor Edit text is invalid")
	}
	if !skipResponseCheck && len(edit.Hunks) == 0 {
		return 0, errors.New("Harbor Edit comparison evidence is missing")
	}
	size := editFieldOverhead + len(name) + len(edit.OldString) + len(edit.NewString)
	oldEnd, newEnd := firstLine, firstLine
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
			if count == 0 || int64(len(hunk.After)) != resultSize || strings.ReplaceAll(hunk.Before, edit.OldString, edit.NewString) != hunk.After {
				return 0, errors.New("Harbor Edit patch contradicts replacement")
			}
		}
	}
	if size > limit {
		return 0, errors.New("Harbor Edit input exceeds the bound")
	}
	if !edit.ReplaceAll && len(edit.Hunks) != 0 {
		return editPatchOffset(edit, size)
	}
	return 0, nil
}

func editCommonPrefix(before, after string) int {
	length := min(len(before), len(after))
	index := 0
	for index < length && before[index] == after[index] {
		index++
	}
	return index
}

// singleEditOffset requires exactly one offset that produces the full postimage.
func singleEditOffset(before, after, old, replacement string) int {
	if len(after) != len(before)-len(old)+len(replacement) {
		return -1
	}
	// Only consider offsets that leave the shared prefix and suffix unchanged.
	common := min(len(before), len(after))
	prefix, suffix := editCommonPrefix(before, after), 0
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

func editPatchOffset(edit *replay.TextEdit, size int) (int, error) {
	first := edit.Hunks[0]
	old, replacement := edit.OldString, edit.NewString
	if len(edit.Hunks) == 1 {
		if offset := singleEditOffset(first.Before, first.After, old, replacement); offset >= 0 {
			return offset, nil
		}
	}
	invalid := errors.New("Harbor Edit patch contradicts replacement or has ambiguous placement")
	delta := 0
	for _, hunk := range edit.Hunks {
		delta += len(hunk.After) - len(hunk.Before)
	}
	if delta != len(replacement)-len(old) {
		return 0, invalid
	}
	work := bridgekit.MaxRecordedInputBytes * editProofPasses
	found, result := false, 0
	start := 0
	if first.OldStart > 1 {
		start = -editCommonPrefix(old, replacement)
	}
	// ponytail: Charge each candidate for one input pass. Index alignments if this bound rejects useful patches.
	last := editCommonPrefix(first.Before, first.After)
	for offset := start; offset <= last; offset++ {
		if offset < 0 && old[-offset-1] != '\n' {
			continue
		}
		work -= size
		if work < 0 {
			return 0, errors.New("Harbor Edit patch matching exceeds the bound")
		}
		if editWitness(edit.Hunks, old, replacement, offset) {
			if found {
				return 0, invalid
			}
			found, result = true, offset
		}
	}
	if !found {
		return 0, invalid
	}
	return result, nil
}

func editWitness(hunks []replay.EditHunk, old, replacement string, offset int) bool {
	prefix := old[:max(0, -offset)]
	first := hunks[0]
	if prefix != "" && (!strings.HasSuffix(prefix, "\n") || strings.Count(prefix, "\n") >= first.OldStart) {
		return false
	}
	// Only request bytes can supply lines omitted between hunks.
	var preimage, postimage strings.Builder
	preimage.WriteString(prefix)
	postimage.WriteString(prefix)
	oldAt := len(prefix)
	start := max(0, offset)
	for index, hunk := range hunks {
		preimage.WriteString(hunk.Before)
		postimage.WriteString(hunk.After)
		oldAt += len(hunk.Before)
		if index+1 == len(hunks) {
			break
		}
		gap := hunks[index+1].OldStart - hunk.OldStart - editLineCount(hunk.Before)
		gapStart := oldAt - start
		gapEnd := gapStart
		for ; gap > 0; gap-- {
			if gapEnd >= len(old) {
				return false
			}
			newline := strings.IndexByte(old[gapEnd:], '\n')
			if newline < 0 {
				return false
			}
			gapEnd += newline + 1
		}
		if gapEnd > gapStart {
			preimage.WriteString(old[gapStart:gapEnd])
			postimage.WriteString(old[gapStart:gapEnd])
			oldAt += gapEnd - gapStart
		}
	}
	if end := oldAt - start; end < len(old) {
		last := hunks[len(hunks)-1]
		if last.Before != "" && !strings.HasSuffix(last.Before, "\n") ||
			last.After != "" && !strings.HasSuffix(last.After, "\n") {
			return false
		}
		preimage.WriteString(old[end:])
		postimage.WriteString(old[end:])
	}
	before := preimage.String()
	return strings.HasPrefix(before[start:], old) &&
		before[:start]+replacement+before[start+len(old):] == postimage.String()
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
