package grpc

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/hyscale-lab/aries/pkg/bridge/internal/bridgekit"
	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/replay"
	"github.com/sirupsen/logrus"
	"google.golang.org/grpc/codes"
)

// The bound matches the finalized audit limit. Metadata and run results use
// the existing gRPC message bound; none of these files may grow without limit.
const maxReplayLogBytes int64 = 256 << 20

const replayFileMode os.FileMode = 0o600
const replayDirectoryMode os.FileMode = 0o700
const nativeReplaySchema = 1
const atifReplaySchema = 2
const harborRequestOnlyStatus = "request_only"

type replaySourceMetadata struct {
	OriginType         replaySourceOrigin `json:"origin_type"`
	RunID              string             `json:"run_id"`
	SchemaVersion      int                `json:"schema_version"`
	ReplayReady        bool               `json:"replay_ready"`
	SandboxID          string             `json:"SandboxID"`
	BenchmarkType      string             `json:"benchmark_type"`
	TaskID             string             `json:"task_id"`
	OccurrenceID       json.RawMessage    `json:"occurrence_id"`
	Image              string             `json:"image"`
	BenchmarkRevisions map[string]string  `json:"benchmark_revisions"`
	TaskPackageDigest  string             `json:"task_package_digest"`
	HarnessCompletedAt string             `json:"harness_completed_at"`
	ToolCallsBytes     *int64             `json:"tool_calls_bytes"`
	ToolCallsSHA256    string             `json:"tool_calls_sha256"`
}

type replaySourceOrigin string

func (origin *replaySourceOrigin) UnmarshalJSON(data []byte) error {
	var value string
	if *origin != "" || json.Unmarshal(data, &value) != nil || value != replay.OriginARIES && value != replay.OriginHarbor {
		return errors.New("replay origin_type must be one aries or harbor string")
	}
	*origin = replaySourceOrigin(value)
	return nil
}

// LoadReplaySource validates all private source evidence before returning a plan.
// It makes no sandbox call and does not run a benchmark verifier.
func LoadReplaySource(sourceDir string, task core.Task, benchmarkType string, revisions map[string]string) (replay.Plan, error) {
	return loadReplaySource(sourceDir, task, benchmarkType, revisions, replay.MaxPlanBytes)
}

func loadReplaySource(sourceDir string, task core.Task, benchmarkType string, revisions map[string]string, maxPlanBytes int) (replay.Plan, error) {
	return loadReplaySourceContext(context.Background(), sourceDir, task, benchmarkType, revisions, maxPlanBytes, nil, nil, nil, false)
}

func loadReplaySourceContext(ctx context.Context, sourceDir string, task core.Task, benchmarkType string, revisions map[string]string, maxPlanBytes int, result *replayRunIndex, binding *replaySourceBinding, logger *logrus.Entry, skipResponseCheck bool) (replay.Plan, error) {
	var plan replay.Plan
	plan.SkipResponseCheck = skipResponseCheck
	if err := ctx.Err(); err != nil {
		return plan, err
	}
	parent := filepath.Dir(filepath.Clean(sourceDir))
	occurrence := filepath.Base(filepath.Clean(sourceDir))
	if occurrence == "." || occurrence == string(filepath.Separator) || sourceDir == "" {
		return plan, errors.New("replay source must name a task occurrence")
	}
	for _, dir := range []string{parent, sourceDir, filepath.Join(sourceDir, "bridge")} {
		info, err := os.Lstat(dir)
		if err != nil {
			return plan, fmt.Errorf("inspect replay source directory: %w", err)
		}
		if !info.IsDir() || info.Mode().Perm() != replayDirectoryMode {
			return plan, fmt.Errorf("replay source directory %q is not private: %v", dir, info.Mode())
		}
	}
	root, err := os.OpenRoot(parent)
	if err != nil {
		return plan, err
	}
	defer root.Close()
	source, err := root.OpenRoot(occurrence)
	if err != nil {
		return plan, err
	}
	defer source.Close()
	bridge, err := source.OpenRoot("bridge")
	if err != nil {
		return plan, err
	}
	defer bridge.Close()

	runtimeData, err := readReplayFile(ctx, bridge, "runtime.json", MaxMessageBytes)
	if err != nil {
		return plan, fmt.Errorf("read replay runtime: %w", err)
	}
	var metadata replaySourceMetadata
	if err := json.Unmarshal(runtimeData, &metadata); err != nil {
		return plan, fmt.Errorf("decode replay runtime: %w", err)
	}
	plan.OriginType = string(metadata.OriginType)
	if plan.OriginType == "" {
		plan.OriginType = replay.OriginARIES
	}
	harbor := plan.OriginType == replay.OriginHarbor
	schema := nativeReplaySchema
	var runtimeFields map[string]json.RawMessage
	if harbor {
		if metadata.SchemaVersion == nativeReplaySchema {
			return replay.Plan{}, errors.New("Harbor v1 replay source is retired; reconvert from the original ATIF trajectory")
		}
		schema = atifReplaySchema
		runtimeFields, err = harborFields(runtimeData)
		if err != nil {
			return replay.Plan{}, err
		}
	}
	plan.TaskPackageDigest = metadata.TaskPackageDigest
	if metadata.SchemaVersion != schema || !metadata.ReplayReady || metadata.SandboxID == "" || metadata.HarnessCompletedAt == "" || metadata.ToolCallsBytes == nil || *metadata.ToolCallsBytes < 0 || *metadata.ToolCallsBytes > maxReplayLogBytes || !validReplayDigest(metadata.ToolCallsSHA256) {
		return plan, errors.New("replay runtime is not finalized")
	}
	if benchmarkType == "" || task.ID == "" || task.Environment.Image == "" || len(revisions) == 0 || metadata.BenchmarkType != benchmarkType || metadata.TaskID != task.ID {
		return plan, errors.New("replay source task or benchmark does not match")
	}
	for name, revision := range revisions {
		if name == "" || revision == "" {
			return plan, errors.New("replay benchmark revision is missing")
		}
	}
	completed, err := time.Parse(time.RFC3339Nano, metadata.HarnessCompletedAt)
	if err != nil {
		return plan, fmt.Errorf("invalid replay completion marker: %w", err)
	}
	checkEvidence := !skipResponseCheck
	if harbor {
		switch string(runtimeFields["response_check"]) {
		case "true":
			checkEvidence = true
		case "false":
			if checkEvidence {
				return replay.Plan{}, errors.New("ATIF export response_check is false but replay requires comparisons")
			}
		default:
			return replay.Plan{}, errors.New("ATIF export requires a boolean response_check")
		}
		phaseStart, err := optionalATIFTime(runtimeFields["agent_started_at"])
		if err != nil || phaseStart != nil && phaseStart.After(completed) {
			return replay.Plan{}, errors.New("invalid ATIF agent_started_at")
		}
		plan.ATIF = &replay.ATIFSchedule{PhaseStart: phaseStart, PhaseEnd: completed.UTC()}
	}
	log, err := readReplayFile(ctx, bridge, "tool-calls.jsonl", maxReplayLogBytes)
	if err != nil {
		return plan, fmt.Errorf("read replay calls: %w", err)
	}
	digest := sha256.Sum256(log)
	if int64(len(log)) != *metadata.ToolCallsBytes || hex.EncodeToString(digest[:]) != metadata.ToolCallsSHA256 {
		return plan, errors.New("replay call log differs from finalized evidence")
	}
	if len(log) != 0 && log[len(log)-1] != '\n' {
		return plan, errors.New("replay call log ends with an incomplete line")
	}

	if result == nil {
		result, err = readReplayRunIndex(ctx, root)
		if err != nil {
			return plan, err
		}
	}
	if plan.OriginType == replay.OriginHarbor && !result.harborFieldsValid() {
		return replay.Plan{}, errors.New("Harbor parent index has noncanonical fields")
	}
	if metadata.RunID != result.RunID && (metadata.RunID != "" || len(log) == 0 || plan.OriginType == replay.OriginHarbor) {
		return plan, errors.New("replay source run binding is missing or differs from parent result")
	}
	rawEvaluation, err := result.occurrenceEvaluation(occurrence)
	if err != nil {
		return replay.Plan{}, err
	}
	plan.Evaluation, err = parseReplayEvaluation(rawEvaluation)
	if err != nil {
		return replay.Plan{}, err
	}
	plan.SourceTaskID = occurrence
	if metadata.OccurrenceID != nil {
		var recordedID string
		if err := json.Unmarshal(metadata.OccurrenceID, &recordedID); err != nil || recordedID != plan.SourceTaskID {
			return replay.Plan{}, errors.New("replay source occurrence binding differs from parent result")
		}
	} else if len(log) == 0 || plan.OriginType == replay.OriginHarbor {
		// Older traces must prove the binding with their call records.
		return replay.Plan{}, errors.New("replay source occurrence binding is missing")
	}
	plan.SourceRunID = result.RunID

	var first, latest time.Time
	starts := make(map[uint64]time.Time)
	harborCalls := make(map[string]struct{})
	var observerAt *time.Time
	remaining := len(log)
	for line := range bytes.Lines(log) {
		if err := ctx.Err(); err != nil {
			return replay.Plan{}, err
		}
		remaining -= len(line)
		line = line[:len(line)-1]
		number := len(plan.Calls) + 1
		if len(line) == 0 || len(line) > 2*MaxMessageBytes {
			return replay.Plan{}, fmt.Errorf("replay call %d has invalid length", number)
		}
		var record toolCallRecord
		if err := json.Unmarshal(line, &record); err != nil {
			return replay.Plan{}, fmt.Errorf("decode replay call %d: %w", number, err)
		}
		call, started, stamped, err := parseReplayCall(record, line, uint64(number), plan.SourceRunID, plan.SourceTaskID, metadata.SandboxID, harbor, !checkEvidence)
		if err != nil {
			return replay.Plan{}, fmt.Errorf("replay call %d: %w", number, err)
		}
		if harbor {
			if observerAt != nil && call.StepTargetAt != nil && call.StepTargetAt.Before(*observerAt) {
				return replay.Plan{}, fmt.Errorf("replay call %d: target precedes the covered observer", number)
			}
			if record.Status == harborRequestOnlyStatus && record.OperationClass == kindExec && remaining != 0 {
				return replay.Plan{}, fmt.Errorf("replay call %d: request-only Harbor Bash must be the final staged call", number)
			}
			if _, exists := harborCalls[call.ToolCallID]; exists {
				return replay.Plan{}, fmt.Errorf("replay call %d: duplicate Harbor tool call ID", number)
			}
			harborCalls[call.ToolCallID] = struct{}{}
			if call.Foreground && (call.StepTargetAt == nil || call.StepTargetAt.After(plan.ATIF.PhaseEnd) ||
				plan.ATIF.PhaseStart != nil && call.StepTargetAt.Before(*plan.ATIF.PhaseStart)) {
				return replay.Plan{}, fmt.Errorf("replay call %d: foreground wrapper target is outside the agent phase", number)
			}
			if observer := call.CoveredObserver; observer != nil {
				if _, exists := harborCalls[observer.ToolCallID]; exists {
					return replay.Plan{}, fmt.Errorf("replay call %d: duplicate Harbor tool call ID", number)
				}
				if observer.StepTargetAt.After(plan.ATIF.PhaseEnd) {
					return replay.Plan{}, fmt.Errorf("replay call %d: foreground wrapper targets are outside the agent phase", number)
				}
				harborCalls[observer.ToolCallID] = struct{}{}
				observerAt = &observer.StepTargetAt
			}
		}
		if !harbor {
			starts[record.Sequence] = started
			if len(plan.Calls) == 0 || started.Before(first) {
				first = started
			}
			if stamped.After(latest) {
				latest = stamped
			}
		}
		plan.Calls = append(plan.Calls, call)
	}
	if task.Environment.Workdir != "" {
		if err := plan.ValidateWorkdir(task.Environment.Workdir); err != nil {
			return replay.Plan{}, err
		}
	}
	if len(plan.Calls) != 0 && harbor {
		plan.ATIF.SourceAt = plan.ATIF.CallTarget(plan.Calls[0], true)
		if plan.ATIF.SourceAt != nil {
			plan.StartedAt = *plan.ATIF.SourceAt
		}
	} else if len(plan.Calls) != 0 {
		plan.StartedAt = first
		// File order follows call completion, not admission. The start time is the
		// schedule's origin even when a later file line started first.
		slices.SortFunc(plan.Calls, func(left, right replay.Call) int {
			return starts[left.Sequence].Compare(starts[right.Sequence])
		})
		for index := range plan.Calls {
			start := starts[plan.Calls[index].Sequence]
			offset := start.Sub(first)
			if offset < 0 || !first.Add(offset).Equal(start) {
				return replay.Plan{}, errors.New("replay call start offset is not representable")
			}
			plan.Calls[index].StartOffset = offset
		}
		plan.FinalWait = completed.Sub(latest)
		if plan.FinalWait < 0 || !latest.Add(plan.FinalWait).Equal(completed) {
			return replay.Plan{}, errors.New("replay completion wait is invalid")
		}
	}
	encoded, err := replay.EncodePlan(plan, maxPlanBytes)
	if err != nil {
		return replay.Plan{}, fmt.Errorf("encode replay source plan: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return replay.Plan{}, err
	}
	if binding != nil {
		*binding = replaySourceBinding{runtime: sha256.Sum256(runtimeData), calls: digest, result: result.digest, planBytes: len(encoded)}
	}
	if logger != nil {
		entry := logger.WithContext(ctx).WithFields(logrus.Fields{
			"source_run_id": plan.SourceRunID, "source_task_id": plan.SourceTaskID,
			"logical_task_id": task.ID, "origin_type": plan.OriginType,
		})
		logReplayAttribute(entry, "image", metadata.Image, task.Environment.Image)
		keys := slices.AppendSeq(slices.Collect(maps.Keys(revisions)), maps.Keys(metadata.BenchmarkRevisions))
		slices.Sort(keys)
		for _, name := range slices.Compact(keys) {
			logReplayAttribute(entry, "benchmark_revisions."+name, metadata.BenchmarkRevisions[name], revisions[name])
		}
	}
	return plan, nil
}

func logReplayAttribute(logger *logrus.Entry, attribute, source, target string) {
	if source == target {
		return
	}
	comparison := "different"
	if source == "" {
		comparison = "unverified"
	}
	logger.WithFields(logrus.Fields{
		"attribute": attribute, "comparison": comparison,
		"source_value": source, "target_value": target,
	}).Warn("replay starting environment check")
}

func parseReplayEvaluation(data json.RawMessage) (core.Evaluation, error) {
	unavailable := core.Evaluation{Status: core.StatusUnavailable}
	if data == nil {
		return unavailable, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return core.Evaluation{}, errors.New("replay source evaluation is invalid")
	}
	if len(fields) == 0 {
		return unavailable, nil
	}
	var evaluation core.Evaluation
	if err := json.Unmarshal(data, &evaluation); err != nil {
		return core.Evaluation{}, errors.New("replay source evaluation is invalid")
	}
	switch evaluation.Status {
	case core.StatusSucceeded, core.StatusFailed, core.StatusCanceled:
		if fields["score"] == nil && fields["reward"] == nil {
			return unavailable, nil
		}
		return evaluation, nil
	case core.StatusNotRun, core.StatusBlockedIsolation, core.StatusNotEnabled:
		// Native live results write zero placeholders when evaluation does not run.
		if evaluation.Score == 0 && evaluation.Reward == 0 {
			return unavailable, nil
		}
	}
	return core.Evaluation{}, errors.New("replay source evaluation status or grade is invalid")
}

func readReplayFile(ctx context.Context, root *os.Root, name string, bound int64) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != replayFileMode || info.Size() < 0 || info.Size() > bound {
		return nil, errors.New("replay evidence is not a bounded private regular file")
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !os.SameFile(info, opened) || opened.Mode().Perm() != replayFileMode || opened.Size() != info.Size() {
		return nil, errors.New("replay evidence changed before reading")
	}
	const readChunkBytes = 64 << 10
	content := make([]byte, info.Size()+1)
	read := 0
	for read < len(content) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		end := min(read+readChunkBytes, len(content))
		count, err := file.Read(content[read:end])
		read += count
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, err
		}
	}
	if int64(read) != info.Size() {
		return nil, errors.New("replay evidence changed while reading")
	}
	return content[:read], ctx.Err()
}

func validReplayNumber(value json.RawMessage) bool {
	return len(value) > 0 && (value[0] == '-' || value[0] >= '0' && value[0] <= '9')
}

func validReplayDigest(value string) bool {
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == sha256.Size && hex.EncodeToString(decoded) == value
}

// Inspect raw keys because the typed decoder folds case and merges duplicates.
func replayCallFields(line []byte) (map[string]json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(line))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return nil, errors.New("expected a replay call object")
	}
	fields := make(map[string]json.RawMessage)
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		name, ok := key.(string)
		if !ok {
			return nil, errors.New("invalid replay call field name")
		}
		for _, field := range [...]string{"response_bytes", "response_sha256", "grpc_code", "exit_code"} {
			if strings.EqualFold(name, field) && (name != field || fields[field] != nil) {
				return nil, fmt.Errorf("duplicate or noncanonical replay response field %q", field)
			}
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, err
		}
		fields[name] = value
	}
	return fields, nil
}

func optionalATIFTime(value json.RawMessage) (*time.Time, error) {
	if value == nil {
		return nil, nil
	}
	var at *time.Time
	if err := json.Unmarshal(value, &at); err != nil || at == nil {
		return nil, errors.New("invalid ATIF timestamp")
	}
	return new(at.UTC()), nil
}

func parseReplayCall(record toolCallRecord, line []byte, sequence uint64, runID, taskID, sandboxID string, harbor, skipResponseCheck bool) (replay.Call, time.Time, time.Time, error) {
	var call replay.Call
	if record.Sequence != sequence || record.RunID != runID || record.TaskID != taskID || record.SandboxID != sandboxID || !harbor && record.Status != "completed" && record.Status != "failed" || record.ReplayError != "" || record.DurationMS < 0 {
		return call, time.Time{}, time.Time{}, errors.New("replay call has incomplete or rejected evidence")
	}
	var fields map[string]json.RawMessage
	var err error
	if harbor {
		fields, err = harborFields(line)
	} else {
		fields, err = replayCallFields(line)
	}
	if err != nil {
		return call, time.Time{}, time.Time{}, err
	}
	if fields["stdout_spill"] != nil {
		if !harbor || record.OperationClass != kindExec || record.Status != "completed" {
			return call, time.Time{}, time.Time{}, errors.New("unexpected Bash stdout spill evidence")
		}
		call.StdoutSpill, err = parseHarborStdoutSpill(fields, record, skipResponseCheck)
		if err != nil {
			return call, time.Time{}, time.Time{}, err
		}
	}
	var started, stamped time.Time
	if harbor {
		if record.ToolCallID == "" {
			return call, started, stamped, errors.New("ATIF call requires a nonempty tool_call_id")
		}
		if fields["started_at"] != nil || fields["timestamp"] != nil || fields["duration_ms"] != nil {
			return call, started, stamped, errors.New("ATIF call has legacy call timestamps")
		}
		call.StepTargetAt, err = optionalATIFTime(fields["step_target_at"])
		if err != nil {
			return call, started, stamped, err
		}
	} else {
		var stampErr error
		started, err = time.Parse(time.RFC3339Nano, record.StartedAt)
		stamped, stampErr = time.Parse(time.RFC3339Nano, record.Timestamp)
		if err != nil || stampErr != nil || stamped.Before(started) {
			return call, time.Time{}, time.Time{}, errors.New("replay call has invalid timestamps")
		}
	}
	if len(record.ToolCallID) > maxToolCallIDBytes || strings.Trim(record.ToolCallID, toolCallIDChars) != "" {
		return call, time.Time{}, time.Time{}, errors.New("replay call has invalid tool call ID")
	}
	call.Sequence, call.ToolCallID = sequence, record.ToolCallID
	foreground := record.OperationClass == kindHarborForegroundWrapper
	if fields["foreground"] != nil {
		return call, started, stamped, errors.New("unexpected staged foreground field in replay source")
	}
	if fields["covered_observer"] != nil && (!harbor || !foreground) {
		return call, started, stamped, errors.New("unexpected Harbor covered observer evidence")
	}
	if harbor {
		if fields["wrapper"] != nil && record.OperationClass != kindHarborWrapper && !foreground {
			return call, started, stamped, errors.New("unexpected Harbor wrapper evidence")
		}
		if fields["operation"] != nil || fields["rejection_reason"] != nil || fields["source_rejection"] != nil {
			return call, time.Time{}, time.Time{}, errors.New("Harbor call has unsupported fields")
		}
		switch record.Status {
		case "completed":
		case harborRequestOnlyStatus:
			if !skipResponseCheck {
				return call, started, stamped, errors.New("request-only Harbor evidence requires response checks to be disabled")
			}
			switch record.OperationClass {
			case kindFileRead:
			case kindExec:
				for field := range fields {
					switch field {
					case "sequence", "run_id", "task_id", "sandbox_id", "tool_call_id", "step_target_at",
						"operation_class", "status", "path", "workdir", "argv", "command", "command_hash",
						"stdin", "stdin_bytes", "stdin_encoding":
					default:
						return call, started, stamped, errors.New("request-only Harbor Bash has an unsupported field")
					}
				}
				if record.Command == "" || strings.ContainsRune(record.Command, 0) {
					return call, started, stamped, errors.New("request-only Harbor evidence has an invalid Bash command")
				}
			default:
				return call, started, stamped, errors.New("request-only Harbor call has an unsupported operation")
			}
		default:
			return call, time.Time{}, time.Time{}, errors.New("Harbor call did not complete at the source")
		}
		if record.ResponseSHA256 != "" || record.ResponseBytes != 0 || record.GRPCCode != "" ||
			fields["response_sha256"] != nil || fields["response_bytes"] != nil || fields["grpc_code"] != nil {
			return call, time.Time{}, time.Time{}, errors.New("native response frames are not Harbor evidence")
		}
		for _, key := range []string{"response_debug", "response_stdout", "response_stderr", "response_stdout_base64", "response_stderr_base64", "truncated"} {
			if fields[key] != nil {
				return call, time.Time{}, time.Time{}, errors.New("native output fields are not Harbor evidence")
			}
		}
		if record.OperationClass != kindExec && record.OperationClass != kindFileRead &&
			record.OperationClass != kindHarborEdit && record.OperationClass != kindHarborAdd &&
			record.OperationClass != kindHarborUpdate && record.OperationClass != kindHarborWrapper && !foreground {
			return call, time.Time{}, time.Time{}, errors.New("Harbor call has an unsupported operation")
		}
		if record.OperationClass != kindHarborEdit && fields["edit"] != nil {
			return call, started, stamped, errors.New("unexpected Harbor Edit evidence")
		}
		if record.OperationClass != kindHarborUpdate && fields["update"] != nil {
			return call, started, stamped, errors.New("unexpected Harbor Update File evidence")
		}
		if fields["harbor_patch"] != nil || fields["harbor_truncated"] != nil {
			return call, time.Time{}, time.Time{}, errors.New("Harbor call has legacy evidence fields")
		}
		if value := fields["harbor_tool_error"]; value != nil && (json.Unmarshal(value, &call.HarborToolError) != nil || call.HarborToolError == nil) {
			return call, time.Time{}, time.Time{}, errors.New("Harbor Exec tool result flag is invalid")
		}
		if fields["harbor_output"] != nil && (json.Unmarshal(fields["harbor_output"], &call.HarborOutput) != nil || call.HarborOutput == nil) {
			return call, time.Time{}, time.Time{}, errors.New("Harbor Exec output evidence is invalid")
		}
	} else {
		if (!skipResponseCheck || fields["response_sha256"] != nil) && !validReplayDigest(record.ResponseSHA256) ||
			(!skipResponseCheck || fields["response_bytes"] != nil) && record.ResponseBytes <= 0 ||
			fields["harbor_output"] != nil || fields["harbor_truncated"] != nil || fields["harbor_patch"] != nil || fields["harbor_tool_error"] != nil {
			return call, time.Time{}, time.Time{}, errors.New("replay call has incomplete or rejected evidence")
		}
		validCode := false
		for code := codes.OK; code <= codes.Unauthenticated; code++ {
			if record.GRPCCode == code.String() {
				validCode = true
				break
			}
		}
		if (!skipResponseCheck || fields["grpc_code"] != nil) &&
			(!validCode || record.Status == "completed" && record.GRPCCode != codes.OK.String() || record.Status == "failed" && record.OperationClass != kindExec && record.GRPCCode == codes.OK.String()) {
			return call, time.Time{}, time.Time{}, errors.New("replay call has invalid gRPC status")
		}
	}
	call.ResponseSHA256, call.ResponseBytes, call.ResponseCode = record.ResponseSHA256, record.ResponseBytes, record.GRPCCode
	switch record.OperationClass {
	case kindHarborWrapper, kindHarborForegroundWrapper:
		if !harbor {
			return call, started, stamped, errors.New("unknown replay operation")
		}
		call.Operation = replay.WrapperOperation
		call.Wrapper, err = parseHarborWrapper(fields, skipResponseCheck, foreground)
		if err != nil {
			return call, started, stamped, err
		}
		if foreground {
			call.Foreground = true
			if err := foregroundWrapperSource(call.Wrapper, fields["covered_observer"] != nil); err != nil {
				return call, started, stamped, err
			}
			if fields["covered_observer"] != nil {
				call.CoveredObserver, err = parseCoveredObserver(fields["covered_observer"], call)
				if err != nil {
					return call, started, stamped, err
				}
			}
		}
	case kindHarborAdd:
		if !harbor {
			return call, started, stamped, errors.New("unknown replay operation")
		}
		call.Operation, call.Path, call.Body = "AddFile", record.Path, []byte(record.Stdin)
		if err := parseHarborAdd(fields, call, record, skipResponseCheck); err != nil {
			return call, started, stamped, err
		}
	case kindHarborUpdate:
		if !harbor {
			return call, started, stamped, errors.New("unknown replay operation")
		}
		call.Operation, call.Path = "UpdateFile", record.Path
		call.Update, err = parseHarborUpdate(fields, call.Path, skipResponseCheck)
		if err != nil {
			return call, started, stamped, err
		}
	case kindHarborEdit:
		if !harbor {
			return call, started, stamped, errors.New("unknown replay operation")
		}
		call.Operation, call.Path = "Edit", record.Path
		call.Edit, err = parseHarborEdit(fields, call.Path, skipResponseCheck)
		if err != nil {
			return call, started, stamped, err
		}
		if call.Edit.OldString == "" {
			call.Operation, call.Body, call.Edit = "WriteFile", []byte(call.Edit.NewString), nil
		}
	case kindExec:
		if fields["exit_code"] != nil || !harbor && !skipResponseCheck {
			if !validReplayNumber(fields["exit_code"]) || record.ExitCode < 0 || record.ExitCode > int(^uint8(0)) {
				return replay.Call{}, time.Time{}, time.Time{}, errors.New("replay Exec exit code is invalid")
			}
			call.ExitCode = new(int32(record.ExitCode))
		}
		if call.HarborToolError != nil && call.ExitCode != nil && *call.HarborToolError != (*call.ExitCode != 0) {
			return replay.Call{}, time.Time{}, time.Time{}, errors.New("Harbor Exec tool result contradicts the exit code")
		}
		if harbor && !skipResponseCheck && (call.HarborOutput == nil || call.ExitCode == nil) {
			return replay.Call{}, time.Time{}, time.Time{}, errors.New("Harbor Exec comparison evidence is missing")
		}
		command := fields["command"]
		if harbor && (len(command) == 0 || record.StdinBytes != 0) {
			return replay.Call{}, time.Time{}, time.Time{}, errors.New("Harbor Exec requires a recorded shell script and no stdin")
		}
		if len(command) > 0 && command[0] != '"' || len(fields["stdin"]) == 0 || fields["stdin"][0] != '"' || !validReplayNumber(fields["stdin_bytes"]) || record.CommandHash != bridgekit.CommandHash(record.Command) || record.StdinEncoding != "utf-8" || int64(len(record.Stdin)) != record.StdinBytes || !bridgekit.ValidWorkdir(record.Workdir) {
			return replay.Call{}, time.Time{}, time.Time{}, errors.New("replay Exec input is incomplete")
		}
		login := slices.Equal(record.Argv, []string{bridgekit.RemoteShellPath, "-l", "-c", record.Command})
		if record.Path != bridgekit.RemoteShellPath || !login && !slices.Equal(record.Argv, []string{bridgekit.RemoteShellPath, "-c", record.Command}) {
			return replay.Call{}, time.Time{}, time.Time{}, errors.New("replay Exec argv differs from the recorded command")
		}
		call.Operation, call.Script, call.Login, call.Body = "Exec", record.Command, login, []byte(record.Stdin)
		call.Workdir = record.Workdir
		if record.ResponseDebug {
			call.ResponseDebug = true
			call.ResponseStdout, call.ResponseStderr = []byte(record.ResponseStdout), []byte(record.ResponseStderr)
			if record.ResponseStdoutBase64 != nil {
				call.ResponseStdout = record.ResponseStdoutBase64
			}
			if record.ResponseStderrBase64 != nil {
				call.ResponseStderr = record.ResponseStderrBase64
			}
		}
	case kindFileStat, kindFileRead, kindFileWrite:
		if !strings.HasPrefix(record.Path, "/") || strings.ContainsRune(record.Path, 0) {
			return replay.Call{}, time.Time{}, time.Time{}, errors.New("replay file path is invalid")
		}
		call.Path = record.Path
		switch record.OperationClass {
		case kindFileStat:
			call.Operation = "Stat"
		case kindFileRead:
			wholeFile := record.FirstLine == 0 && record.MaxLines == 0
			if harbor {
				wholeFile = fields["max_bytes"] != nil
				operation := "ReadLines"
				if wholeFile {
					operation = "ReadFile"
				}
				if !skipResponseCheck {
					return replay.Call{}, time.Time{}, time.Time{}, fmt.Errorf("Harbor %s comparison evidence is missing", operation)
				}
				for field := range fields {
					switch field {
					case "sequence", "run_id", "task_id", "sandbox_id", "tool_call_id", "step_target_at",
						"operation_class", "status", "stdin_encoding", "path", "max_bytes":
						continue
					case "first_line", "max_lines", "max_line_bytes":
						if !wholeFile {
							continue
						}
					}
					return replay.Call{}, time.Time{}, time.Time{}, fmt.Errorf("Harbor %s has unsupported fields", operation)
				}
				if wholeFile {
					if string(fields["max_bytes"]) != "0" {
						return replay.Call{}, time.Time{}, time.Time{}, errors.New("Harbor ReadFile limit is invalid")
					}
				} else if !validReplayNumber(fields["first_line"]) || !validReplayNumber(fields["max_lines"]) ||
					record.FirstLine <= 0 || record.MaxLines <= 0 ||
					fields["max_line_bytes"] != nil && string(fields["max_line_bytes"]) != "0" {
					return replay.Call{}, time.Time{}, time.Time{}, errors.New("Harbor ReadLines window is invalid")
				}
			}
			if wholeFile {
				if record.MaxBytes < 0 {
					return replay.Call{}, time.Time{}, time.Time{}, errors.New("replay ReadFile limit is invalid")
				}
				call.Operation, call.MaxBytes = "ReadFile", record.MaxBytes
			} else {
				if record.FirstLine <= 0 || record.MaxLines <= 0 || record.MaxLineBytes < 0 {
					return replay.Call{}, time.Time{}, time.Time{}, errors.New("replay ReadLines window is invalid")
				}
				call.Operation, call.FirstLine, call.MaxLines, call.MaxLineBytes = "ReadLines", record.FirstLine, record.MaxLines, record.MaxLineBytes
			}
		case kindFileWrite:
			if len(fields["stdin"]) == 0 || fields["stdin"][0] != '"' || !validReplayNumber(fields["stdin_bytes"]) || record.StdinEncoding != "utf-8" || record.StdinBytes < 0 || int64(len(record.Stdin)) != record.StdinBytes || record.Status != "completed" {
				return replay.Call{}, time.Time{}, time.Time{}, errors.New("replay WriteFile input is incomplete")
			}
			bodyDigest := sha256.Sum256([]byte(record.Stdin))
			if hex.EncodeToString(bodyDigest[:]) != record.SHA256 {
				return replay.Call{}, time.Time{}, time.Time{}, errors.New("replay WriteFile body differs from recorded digest")
			}
			call.Operation, call.Body = "WriteFile", []byte(record.Stdin)
		}
	default:
		return replay.Call{}, time.Time{}, time.Time{}, errors.New("unknown replay operation")
	}
	return call, started, stamped, nil
}

func harborFields(data []byte) (map[string]json.RawMessage, error) {
	invalid := errors.New("Harbor evidence has invalid or noncanonical fields")
	if !utf8.Valid(data) || !pairedJSONSurrogates(data) {
		return nil, errors.New("Harbor evidence has invalid Unicode")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return nil, invalid
	}
	fields := make(map[string]json.RawMessage)
	for decoder.More() {
		token, err := decoder.Token()
		key, ok := token.(string)
		if err != nil || !ok || key == "" || fields[key] != nil {
			return nil, invalid
		}
		// SandboxID is the only mixed-case key in converted evidence.
		if key != "SandboxID" && (strings.EqualFold(key, "SandboxID") || strings.ContainsFunc(key, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_')
		})) {
			return nil, invalid
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, invalid
		}
		fields[key] = value
	}
	if _, err := decoder.Token(); err != nil {
		return nil, invalid
	}
	return fields, nil
}

// pairedJSONSurrogates checks escapes in otherwise valid JSON before decoding
// can replace an unpaired surrogate with U+FFFD.
func pairedJSONSurrogates(data []byte) bool {
	const lowSurrogate = 0xdc00
	const hexBase = 16
	const codeUnitBits = 16
	const escapeSize = len(`\u0000`)
	for {
		next := bytes.IndexByte(data, '\\')
		if next < 0 {
			return true
		}
		data = data[next:]
		if len(data) < len(`\\`) {
			return false
		}
		if data[1] != 'u' {
			data = data[len(`\\`):]
			continue
		}
		if len(data) < escapeSize {
			return false
		}
		unit, err := strconv.ParseUint(string(data[len(`\u`):escapeSize]), hexBase, codeUnitBits)
		if err != nil {
			return false
		}
		data = data[escapeSize:]
		if !utf16.IsSurrogate(rune(unit)) {
			continue
		}
		if unit >= lowSurrogate || len(data) < escapeSize || !bytes.HasPrefix(data, []byte(`\u`)) {
			return false
		}
		low, err := strconv.ParseUint(string(data[len(`\u`):escapeSize]), hexBase, codeUnitBits)
		if err != nil || low < lowSurrogate || !utf16.IsSurrogate(rune(low)) {
			return false
		}
		data = data[escapeSize:]
	}
}
