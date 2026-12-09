package grpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	sandboxv1 "github.com/hyscale-lab/aries/pkg/bridge/grpc/v1"
	"github.com/hyscale-lab/aries/pkg/bridge/internal/codexreplay"
	"github.com/hyscale-lab/aries/pkg/replay"
)

const kindHarborWrapper = "wrapper"
const kindHarborForegroundWrapper = "foreground_wrapper"

const wrapperSpace = `[\t\n\v\f\r \x{00a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}]*`
const wrapperString = `"(?:[^"\\\x00-\x1f]|\\(?:["\\/bfnrt]|u[0-9a-fA-F]{4}))*"`
const wrapperDigits = `(?:0|[1-9][0-9]*)`

var (
	wrapperStart  = regexp.MustCompile(`^` + wrapperSpace + `const r = await tools\.exec_command\(\{`)
	wrapperOption = regexp.MustCompile(`^` + wrapperSpace + `(` + wrapperString + `|[a-z_]+)` + wrapperSpace + `:` +
		wrapperSpace + `(` + wrapperString + `|` + wrapperDigits + `|true|false)` + wrapperSpace)
	wrapperEnd = regexp.MustCompile(`^` + wrapperSpace + `\}\);(?:` + wrapperSpace + `text\(r\.output\);` + wrapperSpace +
		`|(?:\n|[ \t]+)(text\(JSON\.stringify\(r\)\);)\n?)$`)
)

// Check the same foreground literal forms as the converter and pinned runner.
func foregroundWrapperSource(wrapper *replay.Wrapper, observer bool) error {
	invalid := errors.New("Harbor foreground wrapper source is invalid")
	if wrapper == nil || len(wrapper.Script) > codexreplay.MaxRequestBytes ||
		len(wrapper.Workdir) >= linuxPathMax || !path.IsAbs(wrapper.Workdir) || path.Clean(wrapper.Workdir) != wrapper.Workdir {
		return invalid
	}
	start := wrapperStart.FindStringIndex(wrapper.Script)
	if start == nil {
		return invalid
	}
	source := wrapper.Script[start[1]:]
	options := make(map[string]bool)
	var order []string
	var login bool
	for {
		option := wrapperOption.FindStringSubmatch(source)
		if option == nil {
			return invalid
		}
		key, token := option[1], option[2]
		order = append(order, key)
		if key[0] == '"' && json.Unmarshal([]byte(key), &key) != nil || options[key] {
			return invalid
		}
		options[key] = true
		switch key {
		case "cmd", "workdir":
			var value string
			if !pairedJSONSurrogates([]byte(token)) || !decodeEditString([]byte(token), &value) ||
				!validEditText(value) || key == "workdir" && value != wrapper.Workdir {
				return invalid
			}
		case "login":
			if token != "true" && token != "false" {
				return invalid
			}
			login = token == "true"
		case "yield_time_ms", "max_output_tokens":
			number, err := strconv.ParseUint(token, 10, 64)
			if err != nil || number > codexreplay.MaxSafeInteger {
				return invalid
			}
		default:
			return invalid
		}
		source = source[len(option[0]):]
		if !strings.HasPrefix(source, ",") {
			break
		}
		source = source[len(","):]
		if wrapperEnd.MatchString(source) {
			break
		}
	}
	end := wrapperEnd.FindStringSubmatch(source)
	if end == nil || !options["cmd"] || !options["workdir"] || login != wrapper.Login {
		return invalid
	}
	structured := end[1] != ""
	if structured {
		switch strings.Join(order, ",") {
		case `cmd,workdir,yield_time_ms,max_output_tokens`, `cmd,"workdir","yield_time_ms","max_output_tokens"`:
		default:
			return invalid
		}
		if login || strings.HasSuffix(wrapper.Workdir, "/") {
			return invalid
		}
	}
	if structured != observer {
		return errors.New("Harbor covered observer binding is invalid for the foreground wrapper source")
	}
	return nil
}

func parseHarborWrapper(fields map[string]json.RawMessage, unchecked, foreground bool) (*replay.Wrapper, error) {
	if !unchecked {
		return nil, errors.New("Harbor wrapper comparison evidence is unavailable")
	}
	for key := range fields {
		switch key {
		case "sequence", "run_id", "task_id", "sandbox_id", "tool_call_id", "step_target_at",
			"operation_class", "status", "wrapper", "covered_observer":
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
	if _, err := codexreplay.Input(&wrapper, codexreplay.MaxTimeoutMS, foreground); err != nil {
		return nil, err
	}
	return &wrapper, nil
}

func parseCoveredObserver(data json.RawMessage, call replay.Call) (*replay.CoveredObserver, error) {
	fields, err := harborFields(data)
	at, atErr := optionalATIFTime(fields["step_target_at"])
	var id string
	const observerFields = 2
	if err != nil || len(fields) != observerFields || atErr != nil || at == nil ||
		!decodeEditString(fields["tool_call_id"], &id) || !validCoveredObserver(call, id, *at) {
		return nil, errors.New("Harbor covered observer binding is invalid")
	}
	return &replay.CoveredObserver{ToolCallID: id, StepTargetAt: *at}, nil
}

func validCoveredObserver(call replay.Call, id string, at time.Time) bool {
	return call.ToolCallID != "" && id != "" && id != call.ToolCallID &&
		len(id) <= maxToolCallIDBytes && strings.Trim(id, toolCallIDChars) == "" &&
		call.StepTargetAt != nil && !at.Before(*call.StepTargetAt)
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
	foreground := call.Foreground
	if foreground {
		if err := foregroundWrapperSource(call.Wrapper, call.CoveredObserver != nil); err != nil {
			return fmt.Errorf("replay call %d: %w", call.Sequence, err)
		}
	}
	input, err := codexreplay.Input(call.Wrapper, min(max(remaining.Milliseconds(), 1), codexreplay.MaxTimeoutMS), foreground)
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
	if foreground {
		var serialized string
		if string(fields["exit_code"]) == "null" || len(output) != 1 ||
			exit < -codexreplay.MaxSafeInteger || exit > codexreplay.MaxSafeInteger ||
			!decodeEditString(output[0], &serialized) || call.CoveredObserver != nil && !validForegroundReply(serialized, exit) {
			return invalid
		}
		return ctx.Err()
	}
	for _, entry := range output {
		if !decodeEditString(entry, new(string)) {
			return invalid
		}
	}
	return nil
}

var wrapperChunkID = regexp.MustCompile(`^[0-9a-f]{6}$`)

func validForegroundReply(serialized string, exit int64) bool {
	data := []byte(serialized)
	if !json.Valid(data) {
		return false
	}
	fields, err := harborFields(data)
	var chunk, output string
	var shellExit, tokens *int64
	var wall *float64
	const terminalFields = 5
	return err == nil && len(fields) == terminalFields &&
		decodeEditString(fields["chunk_id"], &chunk) && wrapperChunkID.MatchString(chunk) &&
		decodeEditString(fields["output"], &output) &&
		json.Unmarshal(fields["exit_code"], &shellExit) == nil && shellExit != nil && *shellExit == exit &&
		json.Unmarshal(fields["original_token_count"], &tokens) == nil && tokens != nil &&
		*tokens >= 0 && *tokens <= codexreplay.MaxSafeInteger &&
		json.Unmarshal(fields["wall_time_seconds"], &wall) == nil && wall != nil && !math.Signbit(*wall)
}
