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
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	sandboxv1 "github.com/hyscale-lab/aries/pkg/bridge/grpc/v1"
	"github.com/hyscale-lab/aries/pkg/bridge/internal/bridgekit"
	"github.com/hyscale-lab/aries/pkg/bridge/internal/codexreplay"
	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/replay"
	"github.com/sirupsen/logrus"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	replayRunID      = "source-run"
	replayTaskID     = "task-001"
	replayLogicalID  = "task"
	replayImage      = "task-image:tag"
	replayBenchmark  = "terminalbench2"
	replayRevision   = "pinned-revision"
	replaySandboxID  = "source-sandbox"
	replayOutcome    = "recorded outcome"
	replaySourceTime = "2026-11-05T12:00:00Z"
)

var replayTask = core.Task{ID: replayLogicalID, Environment: core.Environment{Image: replayImage}}
var replayRevisions = map[string]string{"revision": replayRevision}

func replayRecord(started, completed time.Time, sequence uint64) toolCallRecord {
	digest := sha256.Sum256([]byte(replayOutcome))
	return toolCallRecord{ToolCallRecord: bridgekit.ToolCallRecord{
		SandboxID: replaySandboxID, RunID: replayRunID, TaskID: replayTaskID,
		Sequence: sequence, StartedAt: bridgekit.FormatTime(started), Timestamp: bridgekit.FormatTime(completed),
		OperationClass: kindFileStat, Path: "/app/file", Status: "completed", StdinEncoding: "utf-8",
	}, ResponseSHA256: hex.EncodeToString(digest[:]), ResponseBytes: int64(len(replayOutcome)), GRPCCode: "OK"}
}

func writeReplaySource(t *testing.T, records []toolCallRecord, completed time.Time, evaluation core.Evaluation) string {
	t.Helper()
	run := t.TempDir()
	if err := os.Chmod(run, 0o700); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(run, replayTaskID)
	bridgeDir := filepath.Join(source, "bridge")
	if err := os.MkdirAll(bridgeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	var log []byte
	for _, record := range records {
		line, err := bridgekit.MarshalJSONLine(record)
		if err != nil {
			t.Fatal(err)
		}
		log = append(log, line...)
	}
	if err := os.WriteFile(filepath.Join(bridgeDir, "tool-calls.jsonl"), log, 0o600); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(log)
	metadata := map[string]any{
		"schema_version": 1, "run_id": replayRunID, "replay_ready": true, "SandboxID": replaySandboxID,
		"benchmark_type": replayBenchmark, "task_id": replayLogicalID, "image": replayImage,
		"occurrence_id":       replayTaskID,
		"benchmark_revisions": replayRevisions, "harness_completed_at": bridgekit.FormatTime(completed),
		"tool_calls_bytes": len(log), "tool_calls_sha256": hex.EncodeToString(digest[:]),
	}
	writeReplayJSON(t, filepath.Join(bridgeDir, "runtime.json"), metadata)
	writeReplayJSON(t, filepath.Join(run, "run-result.json"), core.RunResult{
		RunID: replayRunID, Tasks: []core.TaskResult{{TaskID: replayTaskID, Evaluation: evaluation}},
	})
	return source
}

func writeReplayJSON(t *testing.T, path string, value any) {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLoadReplaySourceOrdersCallsAndPreservesEvaluation(t *testing.T) {
	first, err := time.Parse(time.RFC3339Nano, replaySourceTime)
	if err != nil {
		t.Fatal(err)
	}
	const startGap = 3 * time.Second
	const callLength = 2 * time.Second
	const lastCompletionLag = time.Second
	const finalWait = 4 * time.Second
	late := replayRecord(first.Add(startGap), first.Add(startGap+callLength), 1)
	early := replayRecord(first, first.Add(startGap+callLength+lastCompletionLag), 2)
	early.OperationClass = kindExec
	early.Command = "printf ok"
	early.CommandHash = bridgekit.CommandHash(early.Command)
	early.Path = bridgekit.RemoteShellPath
	early.Workdir = testWorkdir
	early.Argv = []string{bridgekit.RemoteShellPath, "-c", early.Command}
	const sourceScore = 0.5
	const sourceReward = 1.0
	evaluation := core.Evaluation{Status: core.StatusSucceeded, Score: sourceScore, Reward: sourceReward}
	source := writeReplaySource(t, []toolCallRecord{late, early}, first.Add(startGap+callLength+lastCompletionLag+finalWait), evaluation)

	plan, err := LoadReplaySource(source, replayTask, replayBenchmark, replayRevisions)
	if err != nil {
		t.Fatal(err)
	}
	if plan.SourceRunID != replayRunID || plan.SourceTaskID != replayTaskID || plan.Evaluation.Status != evaluation.Status || plan.Evaluation.Score != sourceScore || plan.Evaluation.Reward != sourceReward {
		t.Fatalf("source evaluation and identity = %+v", plan)
	}
	if len(plan.Calls) != 2 || plan.Calls[0].Operation != "Exec" || plan.Calls[0].Sequence != early.Sequence || plan.Calls[0].StartOffset != 0 || plan.Calls[0].Script != early.Command || plan.Calls[1].Operation != "Stat" || plan.Calls[1].Sequence != late.Sequence || plan.Calls[1].StartOffset != startGap || plan.FinalWait != finalWait {
		t.Fatalf("call plan = %+v", plan)
	}
}

func TestLoadReplaySourceRejectsIncompleteAndEmptyLines(t *testing.T) {
	start, err := time.Parse(time.RFC3339Nano, replaySourceTime)
	if err != nil {
		t.Fatal(err)
	}
	const firstSequence = 1
	for _, test := range []struct {
		name   string
		change func([]byte) []byte
		want   string
	}{
		{name: "incomplete", change: func(log []byte) []byte { return bytes.TrimSuffix(log, []byte{'\n'}) }, want: "ends with an incomplete line"},
		{name: "blank second line", change: func(log []byte) []byte { return append(log, '\n') }, want: "call 2 has invalid length"},
	} {
		t.Run(test.name, func(t *testing.T) {
			source := writeReplaySource(t, []toolCallRecord{replayRecord(start, start, firstSequence)}, start, core.Evaluation{Status: core.StatusSucceeded})
			path := filepath.Join(source, "bridge", "tool-calls.jsonl")
			log, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			log = test.change(log)
			if err := os.WriteFile(path, log, replayFileMode); err != nil {
				t.Fatal(err)
			}
			digest := sha256.Sum256(log)
			updateReplayMetadata(t, source, "tool_calls_bytes", len(log))
			updateReplayMetadata(t, source, "tool_calls_sha256", hex.EncodeToString(digest[:]))
			if _, err := LoadReplaySource(source, replayTask, replayBenchmark, replayRevisions); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("load error = %v, want %q", err, test.want)
			}
		})
	}
}

func TestLoadReplaySourceKeepsExecWorkdir(t *testing.T) {
	at, err := time.Parse(time.RFC3339Nano, replaySourceTime)
	if err != nil {
		t.Fatal(err)
	}
	record := replayRecord(at, at, 1)
	record.OperationClass, record.Command = kindExec, "touch relative-file"
	record.CommandHash, record.Path, record.Workdir = bridgekit.CommandHash(record.Command), bridgekit.RemoteShellPath, testWorkdir
	record.Argv = []string{bridgekit.RemoteShellPath, "-c", record.Command}
	source := writeReplaySource(t, []toolCallRecord{record}, at, core.Evaluation{Status: core.StatusSucceeded})
	for _, workdir := range []string{"", testWorkdir, "/other"} {
		t.Run("workdir="+workdir, func(t *testing.T) {
			task := replayTask
			task.Environment.Workdir = workdir
			plan, err := LoadReplaySource(source, task, replayBenchmark, replayRevisions)
			if workdir != "" && workdir != testWorkdir {
				if err == nil || len(plan.Calls) != 0 {
					t.Fatalf("changed workdir accepted: %+v, %v", plan, err)
				}
				return
			}
			if err != nil || len(plan.Calls) != 1 {
				t.Fatalf("same workdir source: %+v, %v", plan, err)
			}
			data, err := json.Marshal(plan.Calls[0])
			if err != nil {
				t.Fatal(err)
			}
			var call struct {
				Workdir string `json:"workdir"`
			}
			if err := json.Unmarshal(data, &call); err != nil || call.Workdir != testWorkdir {
				t.Fatalf("recorded workdir lost: %+v, %v", call, err)
			}
		})
	}
}

func TestLoadReplaySourceKeepsExecExitAndOptionalOutput(t *testing.T) {
	start, err := time.Parse(time.RFC3339Nano, replaySourceTime)
	if err != nil {
		t.Fatal(err)
	}
	const sourceExitCode = 7
	const sourceStdout = "source git hash aaa"
	record := replayRecord(start, start.Add(time.Second), 1)
	record.OperationClass, record.Command = kindExec, "git rev-parse HEAD"
	record.CommandHash, record.Path, record.Workdir = bridgekit.CommandHash(record.Command), bridgekit.RemoteShellPath, testWorkdir
	record.Argv = []string{bridgekit.RemoteShellPath, "-c", record.Command}
	record.ExitCode = sourceExitCode
	// This byte cannot start a valid UTF-8 sequence.
	const invalidUTF8Byte byte = 0xff
	record.setDebugResponse([]byte(sourceStdout), []byte{invalidUTF8Byte})
	for _, debug := range []bool{true, false} {
		copy := record
		if !debug {
			copy.ResponseDebug = false
			copy.ResponseStdout, copy.ResponseStderr = "", ""
			copy.ResponseStderrBase64 = nil
		}
		source := writeReplaySource(t, []toolCallRecord{copy}, start.Add(2*time.Second), core.Evaluation{Status: core.StatusSucceeded})
		plan, err := LoadReplaySource(source, replayTask, replayBenchmark, replayRevisions)
		if err != nil {
			t.Fatal(err)
		}
		call := plan.Calls[0]
		if call.ExitCode == nil || *call.ExitCode != sourceExitCode || call.ResponseDebug != debug {
			t.Fatalf("Exec exit and debug availability = %+v", call)
		}
		if debug && (string(call.ResponseStdout) != sourceStdout || !bytes.Equal(call.ResponseStderr, []byte{invalidUTF8Byte})) {
			t.Fatalf("Exec text and binary source output = %+v", call)
		}
	}
}

func TestLoadReplaySourceRejectsExecExitOutsideBridgeRange(t *testing.T) {
	start, err := time.Parse(time.RFC3339Nano, replaySourceTime)
	if err != nil {
		t.Fatal(err)
	}
	record := replayRecord(start, start.Add(time.Second), 1)
	record.OperationClass, record.Command = kindExec, "git rev-parse HEAD"
	record.CommandHash, record.Path, record.Workdir = bridgekit.CommandHash(record.Command), bridgekit.RemoteShellPath, testWorkdir
	record.Argv = []string{bridgekit.RemoteShellPath, "-c", record.Command}
	for _, invalidExitCode := range []int{refusedExitCode, int(^uint8(0)) + 1} {
		record.ExitCode = invalidExitCode
		source := writeReplaySource(t, []toolCallRecord{record}, start.Add(2*time.Second), core.Evaluation{Status: core.StatusSucceeded})
		if plan, err := LoadReplaySource(source, replayTask, replayBenchmark, replayRevisions); err == nil || len(plan.Calls) != 0 {
			t.Fatalf("invalid source Exec exit %d accepted: %+v, %v", invalidExitCode, plan, err)
		}
	}
	for name, change := range map[string]func(map[string]any){
		"missing": func(fields map[string]any) { delete(fields, "exit_code") },
		"null":    func(fields map[string]any) { fields["exit_code"] = nil },
	} {
		t.Run(name, func(t *testing.T) {
			record.ExitCode = 0
			source := writeReplaySource(t, []toolCallRecord{record}, start.Add(2*time.Second), core.Evaluation{Status: core.StatusSucceeded})
			rewriteReplayRecord(t, source, change)
			if plan, err := LoadReplaySource(source, replayTask, replayBenchmark, replayRevisions); err == nil || len(plan.Calls) != 0 {
				t.Fatalf("missing source Exec exit evidence accepted: %+v, %v", plan, err)
			}
		})
	}
}

func TestLoadReplaySourceRejectsAnyBadCall(t *testing.T) {
	start, err := time.Parse(time.RFC3339Nano, replaySourceTime)
	if err != nil {
		t.Fatal(err)
	}
	const earlierCalls = 10
	const callGap = time.Second
	const callDuration = time.Millisecond
	for name, change := range map[string]func(*toolCallRecord){
		"missing write body": func(record *toolCallRecord) {
			record.OperationClass, record.Path, record.StdinBytes = kindFileWrite, "/app/file", 1
		},
		"omitted write body": func(record *toolCallRecord) {
			record.OperationClass, record.Path, record.StdinEncoding, record.ReplayError = kindFileWrite, "/app/file", "binary-omitted", "write-content-omitted"
		},
		"rejected call":              func(record *toolCallRecord) { record.Status = "rejected" },
		"canceled call":              func(record *toolCallRecord) { record.Status = "canceled" },
		"replay error":               func(record *toolCallRecord) { record.ReplayError = "response-send-failed" },
		"failed file with OK status": func(record *toolCallRecord) { record.Status = "failed" },
		"missing fingerprint":        func(record *toolCallRecord) { record.ResponseSHA256 = "" },
		"missing outcome size":       func(record *toolCallRecord) { record.ResponseBytes = 0 },
		"invalid gRPC status":        func(record *toolCallRecord) { record.GRPCCode = "not-a-code" },
		"missing request path":       func(record *toolCallRecord) { record.Path = "" },
	} {
		t.Run(name, func(t *testing.T) {
			records := make([]toolCallRecord, earlierCalls+1)
			for index := range records {
				at := start.Add(time.Duration(index) * callGap)
				records[index] = replayRecord(at, at.Add(callDuration), uint64(index+1))
			}
			change(&records[earlierCalls])
			source := writeReplaySource(t, records, start.Add(time.Duration(len(records))*callGap), core.Evaluation{Status: core.StatusSucceeded})
			plan, err := LoadReplaySource(source, replayTask, replayBenchmark, replayRevisions)
			if err == nil || len(plan.Calls) != 0 {
				t.Fatalf("unreplayable call accepted: plan = %+v, error = %v", plan, err)
			}
		})
	}
}

func TestReplaySourceCarriesOccurrenceOrigin(t *testing.T) {
	at, err := time.Parse(time.RFC3339Nano, replaySourceTime)
	if err != nil {
		t.Fatal(err)
	}
	const packageDigest = "ca978112ca1bbdcafac231b39a23dc4da786eff8147c4e72b9807785afee48bb"
	for _, tc := range []struct {
		name   string
		origin any
		want   string
	}{
		{name: "legacy native", want: "aries"},
		{name: "explicit native", origin: "aries", want: "aries"},
		{name: "converted", origin: "harbor", want: "harbor"},
		{name: "unknown", origin: "other"},
		{name: "blank", origin: ""},
		{name: "null", origin: json.RawMessage("null")},
		{name: "boolean", origin: true},
		{name: "duplicate"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := writeReplaySource(t, nil, at, core.Evaluation{Status: core.StatusSucceeded})
			updateReplayMetadata(t, source, "origin_type", tc.origin)
			if tc.name == "duplicate" {
				path := filepath.Join(source, "bridge", "runtime.json")
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, append([]byte(`{"origin_type":"harbor","origin_type":"aries",`), bytes.TrimPrefix(data, []byte("{"))...), replayFileMode); err != nil {
					t.Fatal(err)
				}
			}
			if tc.want == "harbor" {
				updateReplayMetadata(t, source, "schema_version", atifReplaySchema)
				updateReplayMetadata(t, source, "response_check", true)
				updateReplayMetadata(t, source, "task_package_digest", packageDigest)
				updateReplayMetadata(t, source, "image", nil)
				updateReplayMetadata(t, source, "benchmark_revisions", nil)
			}
			ctx := context.Background()
			selection, err := PreflightReplaySource(ctx, source, []core.Task{replayTask}, replayBenchmark, replayRevisions, nil)
			if tc.want == "" {
				if err == nil || !strings.Contains(err.Error(), "origin_type") || selection != nil {
					t.Fatalf("invalid origin: preflight error = %v, want origin_type error and no selection", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			const firstOccurrence = 0
			plan, err := selection.Load(ctx, firstOccurrence)
			if err != nil {
				t.Fatal(err)
			}
			data, err := json.Marshal(plan)
			if err != nil {
				t.Fatal(err)
			}
			var evidence map[string]json.RawMessage
			if err := json.Unmarshal(data, &evidence); err != nil {
				t.Fatal(err)
			}
			if string(evidence["origin_type"]) != `"`+tc.want+`"` {
				t.Errorf("plan origin = %s, want %q", evidence["origin_type"], tc.want)
			}
			if tc.want == "harbor" && string(evidence["task_package_digest"]) != `"`+packageDigest+`"` {
				t.Errorf("plan package digest = %s, want %q", evidence["task_package_digest"], packageDigest)
			}
		})
	}
}

func TestReplayPreflightReportsSourceEnvironmentWithoutWaivingResponseChecks(t *testing.T) {
	at, err := time.Parse(time.RFC3339Nano, replaySourceTime)
	if err != nil {
		t.Fatal(err)
	}
	const sourceImage = "source-image:tag"
	const sourceRevision = "source-revision"
	const sourceEvaluator = "source-evaluator"
	for _, tc := range []struct {
		name       string
		image      any
		revisions  any
		comparison string
		wantImage  string
		wantRev    string
		wantExtra  string
	}{
		{name: "different", image: sourceImage, revisions: map[string]string{"revision": sourceRevision}, comparison: "different", wantImage: sourceImage, wantRev: sourceRevision},
		{name: "source-only revision", image: sourceImage, revisions: map[string]string{"revision": sourceRevision, "evaluator_revision": sourceEvaluator}, comparison: "different", wantImage: sourceImage, wantRev: sourceRevision, wantExtra: sourceEvaluator},
		{name: "missing", comparison: "unverified"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const callSequence = 1
			// The source response has a different status from the fake endpoint's response.
			source := writeReplaySource(t, []toolCallRecord{replayRecord(at, at, callSequence)}, at, core.Evaluation{Status: core.StatusNotRun})
			updateReplayMetadata(t, source, "image", tc.image)
			updateReplayMetadata(t, source, "benchmark_revisions", tc.revisions)
			var output bytes.Buffer
			logger := logrus.New()
			logger.SetOutput(&output)
			logger.SetFormatter(&logrus.JSONFormatter{})
			ctx, cancel := context.WithTimeout(context.Background(), replayTestDeadline)
			defer cancel()
			selection, err := PreflightReplaySource(ctx, source, []core.Task{replayTask}, replayBenchmark, replayRevisions, logger.WithField("run_id", "target-run"))
			if err != nil {
				t.Fatal(err)
			}
			want := map[string][2]string{"image": {tc.wantImage, replayImage}, "benchmark_revisions.revision": {tc.wantRev, replayRevision}}
			if tc.wantExtra != "" {
				want["benchmark_revisions.evaluator_revision"] = [2]string{tc.wantExtra, ""}
			}
			for line := range bytes.Lines(output.Bytes()) {
				var entry map[string]string
				if err := json.Unmarshal(line, &entry); err != nil {
					t.Fatal(err)
				}
				attribute := entry["attribute"]
				values, ok := want[attribute]
				target, hasTarget := entry["target_value"]
				if !ok || !hasTarget || entry["level"] != "warning" || entry["comparison"] != tc.comparison || entry["source_value"] != values[0] || target != values[1] || entry["source_task_id"] != replayTaskID {
					t.Fatalf("unexpected environment warning: %v", entry)
				}
				delete(want, attribute)
			}
			if len(want) != 0 {
				t.Fatalf("missing environment warnings: %v", want)
			}
			const firstOccurrence = 0
			plan, err := selection.Load(ctx, firstOccurrence)
			if err != nil {
				t.Fatal(err)
			}
			server := &replayServer{stat: func(context.Context, *sandboxv1.StatRequest) (*sandboxv1.StatResponse, error) {
				return nil, status.Error(codes.NotFound, "not in target")
			}}
			if err := ReplayCalls(ctx, replayTestDeadline, replayEndpoint(t, server), plan); err == nil || !strings.Contains(err.Error(), "response mismatch") {
				t.Fatalf("strict response difference did not fail replay: %v", err)
			}
		})
	}
}

func harborExecSource(t *testing.T) string {
	t.Helper()
	at, err := time.Parse(time.RFC3339Nano, replaySourceTime)
	if err != nil {
		t.Fatal(err)
	}
	const firstCall = 1
	const output = "é\n"
	record := replayRecord(at, at, firstCall)
	record.OperationClass = kindExec
	record.Command = "printf 'é\\n'"
	record.CommandHash = bridgekit.CommandHash(record.Command)
	record.Path, record.Workdir = bridgekit.RemoteShellPath, testWorkdir
	record.Argv = []string{record.Path, "-c", record.Command}
	source := writeReplaySource(t, []toolCallRecord{record}, at, core.Evaluation{Status: core.StatusNotRun})
	updateReplayMetadata(t, source, "origin_type", "harbor")
	updateReplayMetadata(t, source, "schema_version", atifReplaySchema)
	updateReplayMetadata(t, source, "response_check", true)
	rewriteReplayRecord(t, source, func(fields map[string]any) {
		delete(fields, "response_sha256")
		delete(fields, "response_bytes")
		delete(fields, "grpc_code")
		delete(fields, "started_at")
		delete(fields, "timestamp")
		delete(fields, "duration_ms")
		fields["tool_call_id"] = "fixture-call"
		fields["step_target_at"] = replaySourceTime
		fields["harbor_output"] = output
	})
	return source
}

func TestPreflightHarborStdoutSpill(t *testing.T) {
	const destination = "/app/spill $file"
	const recordedSize = 4400
	const occurrence = 0
	for _, tc := range []struct {
		name, field, want string
		value             any
		checked           bool
	}{
		{name: "unchecked"},
		{name: "checked", checked: true, want: "comparison evidence"},
		{name: "null", field: "stdout_spill", want: "spill"},
		{name: "unsafe", field: "stdout_spill", value: map[string]any{"path": "/app/../file", "recorded_size": recordedSize}, want: "path"},
		{name: "zero size", field: "stdout_spill", value: map[string]any{"path": destination, "recorded_size": 0}, want: "size"},
		{name: "historic preview", field: "stdout_spill", value: map[string]any{"path": destination, "recorded_size": recordedSize, "preview": "not input"}, want: "spill"},
		{name: "historic exit", field: "exit_code", value: 0, want: "spill"},
		{name: "historic output", field: "harbor_output", value: "not input", want: "spill"},
		{name: "other operation", field: "operation_class", value: kindFileRead, want: "spill"},
		{name: "request-only", field: "status", value: "request_only", want: "spill"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := harborExecSource(t)
			updateReplayMetadata(t, source, "response_check", tc.checked)
			rewriteReplayRecord(t, source, func(fields map[string]any) {
				for _, key := range []string{"container_id", "container_name", "stdout_bytes", "stderr_bytes", "exit_code", "harbor_output"} {
					delete(fields, key)
				}
				fields["stdout_spill"] = map[string]any{"path": destination, "recorded_size": recordedSize}
				if tc.field != "" {
					fields[tc.field] = tc.value
				}
			})
			selection, err := PreflightReplaySourceWithResponseCheck(t.Context(), source, []core.Task{replayTask}, replayBenchmark, replayRevisions, nil, tc.checked)
			if tc.want != "" {
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("preflight error = %v, want %q", err, tc.want)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			plan, err := selection.Load(t.Context(), occurrence)
			if err != nil {
				t.Fatal(err)
			}
			call := plan.Calls[occurrence]
			encoded, err := json.Marshal(call)
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(encoded, &fields); err != nil {
				t.Fatal(err)
			}
			if got := string(fields["stdout_spill"]); got != fmt.Sprintf(`{"path":%q,"recorded_size":%d}`, destination, recordedSize) ||
				call.Script != "printf 'é\\n'" || call.ExitCode != nil || call.HarborOutput != nil {
				t.Fatalf("unexpected staged call: %s", encoded)
			}
		})
	}
}

func TestReplayHarborStdoutSpill(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("foreground stdout spill uses Linux file utilities")
	}
	const producerSequence, readerSequence = 1, 2
	const recordedSize = 4400
	const previous = "previous file"
	const head, tail = "head\x00\n", "tail\r\n"
	const diagnostic = "stderr only"
	const liveExit = 7
	const extraByte = 1
	const missingTargetMarker = "changed to a directory"
	const producer = `[[ $(umask) == 0027 ]] || exit 1; printf 'head\0\n'; head -c "$SPILL_COUNT" /dev/zero; printf 'tail\r\n'; printf 'stderr only' >&2; exit 7`
	const reader = `[[ $(wc -c < "$SPILL_TARGET") == "$SPILL_TOTAL" ]] || exit 1`
	want := head + strings.Repeat("\x00", defaultOutputLimit+extraByte) + tail
	for _, scenario := range []string{"whole stdout", "capture failure", "publication failure", "canceled", "symlink", "symlink parent",
		"prepare timeout", "publish timeout", "missing prepare receipt", "missing stage"} {
		t.Run(scenario, func(t *testing.T) {
			dir := t.TempDir()
			target := filepath.Join(dir, "target $file")
			actual := target
			script := producer
			switch scenario {
			case "capture failure", "canceled", "symlink", "symlink parent", "prepare timeout", "publish timeout", "missing prepare receipt", "missing stage":
				script = `printf 'head\0\n'; printf 'stderr only' >&2; exit 7`
			case "publication failure":
				script = `mkdir -- "$SPILL_TARGET"; printf '%s' 'changed to a directory' >&2; printf 'head\0\n'; exit 7`
			}
			if scenario != "publication failure" {
				if err := os.WriteFile(actual, []byte(previous), replayFileMode); err != nil {
					t.Fatal(err)
				}
			}
			switch scenario {
			case "symlink":
				target = filepath.Join(dir, "alias")
				if err := os.Symlink(actual, target); err != nil {
					t.Fatal(err)
				}
			case "symlink parent":
				alias := filepath.Join(dir, "alias")
				if err := os.Symlink(dir, alias); err != nil {
					t.Fatal(err)
				}
				target = filepath.Join(alias, filepath.Base(actual))
			}
			call := replay.Call{Operation: "Exec", Script: script, Sequence: producerSequence}
			field := fmt.Sprintf(`{"stdout_spill":{"path":%q,"recorded_size":%d}}`, target, recordedSize)
			if err := json.Unmarshal([]byte(field), &call); err != nil {
				t.Fatal(err)
			}
			plan := replay.Plan{OriginType: replay.OriginHarbor, SkipResponseCheck: true, ATIF: &replay.ATIFSchedule{}, Calls: []replay.Call{call}}
			plan.Calls = append(plan.Calls, replay.Call{Operation: "Exec", Script: reader, Sequence: readerSequence})
			ctx, cancel := context.WithTimeout(t.Context(), replayTestDeadline)
			defer cancel()
			sawProducer := new(atomic.Bool)
			sawReader := new(atomic.Bool)
			sawCleanup := new(atomic.Bool)
			late := make(chan *exec.Cmd, 1)
			server := &replayServer{exec: func(rpcCtx context.Context, request *sandboxv1.ExecRequest) (*sandboxv1.ExecResponse, error) {
				body := request.GetScript()
				action, fields, _ := strings.Cut(string(request.GetStdin()), "\x00")
				isProducer := body == script || bytes.Contains(request.GetStdin(), []byte(script))
				if action == "cleanup" {
					sawCleanup.Store(true)
				}
				if body == reader {
					sawReader.Store(true)
				}
				if isProducer && scenario == "capture failure" {
					body = "ulimit -f 0; trap '' XFSZ\n" + body
				}
				ambiguous := (action == "prepare" && scenario == "prepare timeout") || (action == "publish" && scenario == "publish timeout")
				execCtx := rpcCtx
				if ambiguous {
					execCtx = ctx
				}
				command := exec.CommandContext(execCtx, bridgekit.RemoteShellPath, "-c", "umask 0027\n"+body)
				command.Dir = dir
				command.Env = append(os.Environ(), "SPILL_TARGET="+target,
					fmt.Sprintf("SPILL_COUNT=%d", defaultOutputLimit+extraByte), fmt.Sprintf("SPILL_TOTAL=%d", len(want)))
				command.Stdin = bytes.NewReader(request.GetStdin())
				if ambiguous {
					late <- command
					return nil, status.Error(codes.DeadlineExceeded, "fixture attachment lost")
				}
				if action == "publish" && scenario == "missing stage" {
					_, fields, _ = strings.Cut(fields, "\x00")
					stage, _, _ := strings.Cut(fields, "\x00")
					if err := os.Remove(filepath.Join(dir, stage)); err != nil {
						return nil, err
					}
				}
				var output, stderr bytes.Buffer
				stdout := newBoundedWriter(&output, defaultOutputLimit)
				command.Stdout, command.Stderr = stdout, &stderr
				runErr := command.Run()
				reply := &sandboxv1.ExecResponse{Reason: sandboxv1.Reason_REASON_COMPLETED, Stdout: output.Bytes(),
					Stderr: stderr.Bytes(), Truncated: stdout.truncated()}
				if exit, ok := runErr.(*exec.ExitError); ok {
					reply.ExitCode = int32(exit.ExitCode())
				} else if runErr != nil {
					return nil, runErr
				}
				if action == "prepare" && scenario == "missing prepare receipt" {
					reply.Stdout = nil
				}
				if isProducer {
					sawProducer.Store(true)
					if scenario == "canceled" {
						cancel()
					}
					if scenario == "whole stdout" && (reply.ExitCode != liveExit || stderr.String() != diagnostic) {
						return nil, status.Error(codes.Internal, "producer result changed")
					}
					if scenario == "publication failure" && stderr.String() != missingTargetMarker {
						return nil, status.Error(codes.Internal, "producer did not change target")
					}
				}
				if body == reader && reply.ExitCode != 0 {
					return nil, status.Error(codes.Internal, "reader did not see whole stdout")
				}
				return reply, nil
			}}
			err := ReplayCalls(ctx, replayTestDeadline, replayEndpoint(t, server), plan)
			success := scenario == "whole stdout"
			if (err == nil) != success || sawReader.Load() != success {
				t.Fatalf("replay error = %v, reader dispatched = %t, want success %t", err, sawReader.Load(), success)
			}
			if scenario == "canceled" && !errors.Is(err, context.Canceled) {
				t.Fatalf("replay returned %v, want cancellation", err)
			}
			ambiguousPrepare := scenario == "prepare timeout" || scenario == "missing prepare receipt"
			ambiguousPublish := scenario == "publish timeout"
			if ambiguousPrepare || ambiguousPublish {
				phase := "preparation"
				if ambiguousPublish {
					phase = "publication"
				}
				if err == nil || !strings.Contains(err.Error(), phase+" is unconfirmed") || sawCleanup.Load() {
					t.Errorf("replay error = %v, cleanup attempted = %t, want unconfirmed %s and no cleanup", err, sawCleanup.Load(), phase)
				}
			}
			if sawProducer.Load() == (scenario == "symlink" || scenario == "symlink parent" || ambiguousPrepare) {
				t.Fatalf("unexpected producer dispatch: %t", sawProducer.Load())
			}
			if scenario == "prepare timeout" || ambiguousPublish {
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Errorf("replay error lost the deadline: %v", err)
				}
				select {
				case command := <-late:
					if body, err := command.CombinedOutput(); err != nil {
						t.Fatalf("late helper could not complete: %v: %s", err, body)
					}
				default:
					t.Fatal("mock did not receive the delayed phase")
				}
			}
			names, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			stages := 0
			for _, name := range names {
				if name.Name() != filepath.Base(actual) && name.Name() != "alias" {
					stages++
				}
			}
			if (stages == 1) != ambiguousPrepare || stages > 1 {
				t.Fatalf("unexpected staging entry count: %d", stages)
			}
			if scenario == "publication failure" {
				info, err := os.Stat(actual)
				if err != nil || !info.IsDir() {
					t.Fatalf("target directory changed: %v, %v", info, err)
				}
				return
			}
			content, err := os.ReadFile(actual)
			expected := previous
			if success {
				expected = want
			} else if ambiguousPublish {
				expected = head
			}
			if err != nil || string(content) != expected {
				t.Fatalf("published %d bytes, want exact %d bytes, error = %v", len(content), len(expected), err)
			}
		})
	}
}

type stdoutSpillTimingTarget struct {
	*fakeExecutor
	failCapture bool
}

func (target stdoutSpillTimingTarget) ExecStream(_ context.Context, _ core.Command, stdin io.Reader, stdout, _ io.Writer) (core.CommandResult, error) {
	input, err := io.ReadAll(stdin)
	if err != nil {
		return core.CommandResult{}, err
	}
	action, _, _ := strings.Cut(string(input), "\x00")
	if action == "capture" && target.failCapture {
		const failedCapture = 1
		return core.CommandResult{ExitCode: failedCapture}, nil
	}
	reply := map[string]string{"prepare": "prepared\n", "capture": "captured\n", "publish": "published\n"}
	_, err = io.WriteString(stdout, reply[action])
	return core.CommandResult{}, err
}

func TestReplayHarborStdoutSpillTiming(t *testing.T) {
	const producerSequence, readerSequence = 1, 2
	const prepareRow, captureRow, publishRow, readerRow = 0, 1, 2, 3
	const spillID = "spill-fixture"
	const expectedReason = "ATIF has no recorded per-call start times"
	const unconfirmedCleanup = "replay bridge audit has unconfirmed Harbor stdout spill cleanup"
	const sourceSequenceField = "replay_source_sequence"
	const fingerprintField = "command_hash"
	const successfulExit, nonzeroExit = 0, 7
	plan := replay.Plan{OriginType: replay.OriginHarbor, SkipResponseCheck: true, ATIF: &replay.ATIFSchedule{}, Calls: []replay.Call{
		{Operation: "Exec", Script: "printf fixture", Sequence: producerSequence, ToolCallID: spillID,
			StdoutSpill: &replay.StdoutSpill{Path: "/app/spill", RecordedSize: defaultOutputLimit}},
		{Operation: "Exec", Script: "true", Sequence: readerSequence, ToolCallID: "reader-fixture"},
	}}
	manager := newTestManager(t, Options{CaptureReplay: true, OmitRawLog: true})
	endpoint, err := manager.StartTarget(t.Context(), stdoutSpillTimingTarget{fakeExecutor: newFakeExecutor(nil)})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), replayTestDeadline)
	defer cancel()
	if err := ReplayCalls(ctx, replayTestDeadline, dial(t, endpoint), plan); err != nil {
		t.Fatal(err)
	}
	stop(t, manager)
	audit := endpoint.LogPaths[0]
	records := readToolCalls(t, audit)
	if len(records) != readerRow+1 {
		t.Fatalf("audit has %d rows; want all three spill phases and the reader", len(records))
	}
	if got := replay.ReadTiming(audit, plan); got.Reason != expectedReason || got.Status != "unavailable" {
		t.Errorf("timing = %+v, want %q", got, expectedReason)
	}
	if records[prepareRow][sourceSequenceField] != nil || records[publishRow][sourceSequenceField] != nil ||
		records[captureRow][sourceSequenceField] != float64(producerSequence) ||
		records[readerRow][sourceSequenceField] != float64(readerSequence) {
		t.Error("only capture and reader must have source sequences")
	}
	seen := make(map[any]bool)
	for _, record := range records[:readerRow] {
		fingerprint := record[fingerprintField]
		if !validReplayDigest(fmt.Sprint(fingerprint)) || seen[fingerprint] || record["tool_call_id"] != spillID {
			t.Error("spill phase fingerprints are not distinct and linked")
		}
		seen[fingerprint] = true
	}
	missing, invalid := "spill", "invalid"
	writeAudit := func(t *testing.T, rows []map[string]any) string {
		t.Helper()
		var output bytes.Buffer
		encoder := json.NewEncoder(&output)
		for _, record := range rows {
			if err := encoder.Encode(record); err != nil {
				t.Fatal(err)
			}
		}
		modified := filepath.Join(t.TempDir(), "tool-calls.jsonl")
		if err := os.WriteFile(modified, output.Bytes(), replayFileMode); err != nil {
			t.Fatal(err)
		}
		return modified
	}
	for _, tc := range []struct {
		name, want string
		mutate     func([]map[string]any) []map[string]any
	}{
		{"missing prepare", missing, func(rows []map[string]any) []map[string]any { return rows[captureRow:] }},
		{"missing capture", missing, func(rows []map[string]any) []map[string]any { return slices.Delete(rows, captureRow, publishRow) }},
		{"missing publish", missing, func(rows []map[string]any) []map[string]any { return slices.Delete(rows, publishRow, readerRow) }},
		{"duplicate prepare", invalid, func(rows []map[string]any) []map[string]any { return slices.Insert(rows, captureRow, rows[prepareRow]) }},
		{"early publish", invalid, func(rows []map[string]any) []map[string]any {
			rows[captureRow], rows[publishRow] = rows[publishRow], rows[captureRow]
			return rows
		}},
		{"wrong helper hash", invalid, func(rows []map[string]any) []map[string]any {
			rows[publishRow][fingerprintField] = rows[readerRow][fingerprintField]
			return rows
		}},
		{"wrong capture hash", invalid, func(rows []map[string]any) []map[string]any {
			rows[captureRow][fingerprintField] = rows[readerRow][fingerprintField]
			return rows
		}},
		{"wrong helper ID", invalid, func(rows []map[string]any) []map[string]any {
			rows[publishRow]["tool_call_id"] = rows[readerRow]["tool_call_id"]
			return rows
		}},
		{"invalid helper start", invalid, func(rows []map[string]any) []map[string]any {
			delete(rows[prepareRow], "started_at")
			return rows
		}},
		{"reader before publication", invalid, func(rows []map[string]any) []map[string]any {
			rows[publishRow], rows[readerRow] = rows[readerRow], rows[publishRow]
			return rows
		}},
		{"publish helper in place of reader", invalid, func(rows []map[string]any) []map[string]any {
			sequence := rows[readerRow][sourceSequenceField]
			rows[readerRow] = maps.Clone(rows[publishRow])
			rows[readerRow][sourceSequenceField] = sequence
			return rows
		}},
		{"completed capture with nonzero process exit", expectedReason, func(rows []map[string]any) []map[string]any {
			rows[captureRow]["exit_code"] = nonzeroExit
			return rows
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows := tc.mutate(readToolCalls(t, audit))
			if got := replay.ReadTiming(writeAudit(t, rows), plan); !strings.Contains(got.Reason, tc.want) {
				t.Errorf("timing = %+v, want reason containing %q", got, tc.want)
			}
		})
	}
	plan.OriginType, plan.ATIF = replay.OriginARIES, nil
	if got := replay.ReadTiming(audit, plan); got.Reason != "replay bridge audit has missing source sequence" {
		t.Errorf("native timing accepted Harbor helper rows: %+v", got)
	}
	t.Run("confirmed cleanup after failed capture", func(t *testing.T) {
		plan.OriginType, plan.ATIF = replay.OriginHarbor, &replay.ATIFSchedule{}
		plan.Calls = plan.Calls[:readerSequence-1]
		manager := newTestManager(t, Options{CaptureReplay: true, OmitRawLog: true})
		endpoint, err := manager.StartTarget(t.Context(), stdoutSpillTimingTarget{fakeExecutor: newFakeExecutor(nil), failCapture: true})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), replayTestDeadline)
		defer cancel()
		if err := ReplayCalls(ctx, replayTestDeadline, dial(t, endpoint), plan); err == nil {
			t.Fatal("replay accepted the failed capture")
		}
		stop(t, manager)
		records := readToolCalls(t, endpoint.LogPaths[0])
		if len(records) != readerRow || records[publishRow][sourceSequenceField] != nil ||
			records[publishRow]["tool_call_id"] != spillID || seen[records[publishRow][fingerprintField]] {
			t.Fatalf("cleanup did not leave a distinct linked helper row: %v", records)
		}
		if got := replay.ReadTiming(endpoint.LogPaths[0], plan); got.Reason != expectedReason {
			t.Errorf("timing = %+v, want %q", got, expectedReason)
		}
		for _, tc := range []struct {
			name, status string
			exit         any
		}{
			{"canceled with zero exit", "canceled", successfulExit},
			{"rejected with zero exit", "rejected", successfulExit},
			{"completed with nonzero exit", "completed", nonzeroExit},
			{"completed without an exit code", "completed", nil},
		} {
			t.Run(tc.name, func(t *testing.T) {
				rows := slices.Clone(records)
				cleanup := maps.Clone(rows[publishRow])
				rows[publishRow] = cleanup
				cleanup["status"] = tc.status
				if tc.exit == nil {
					delete(cleanup, "exit_code")
				} else {
					cleanup["exit_code"] = tc.exit
				}
				if got := replay.ReadTiming(writeAudit(t, rows), plan); got.Reason != unconfirmedCleanup {
					t.Errorf("timing = %+v, want %q", got, unconfirmedCleanup)
				}
			})
		}
	})
}

const harborWrapperFixture = "const r = await tools.exec_command({cmd:\"printf ok\",workdir:\"/app\"});\ntext(r.output);\n"

func harborWrapperSource(t *testing.T, checked bool) string {
	t.Helper()
	source := harborExecSource(t)
	updateReplayMetadata(t, source, "response_check", checked)
	rewriteReplayRecord(t, source, func(fields map[string]any) {
		for key := range fields {
			switch key {
			case "sequence", "status", "run_id", "task_id", "sandbox_id", "tool_call_id", "step_target_at":
			default:
				delete(fields, key)
			}
		}
		fields["operation_class"] = "wrapper"
		fields["wrapper"] = map[string]any{"script": harborWrapperFixture, "login": false, "workdir": "/app"}
	})
	return source
}

func TestHarborWrapperPreflightPreservesRequest(t *testing.T) {
	source := harborWrapperSource(t, false)
	selected, err := PreflightReplaySourceWithResponseCheck(t.Context(), source, []core.Task{replayTask},
		replayBenchmark, replayRevisions, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	const occurrenceIndex = 0
	plan, err := selected.Load(t.Context(), occurrenceIndex)
	const onlyCall = 1
	if err != nil || len(plan.Calls) != onlyCall || !plan.SkipResponseCheck || plan.ATIF == nil {
		t.Fatalf("load = %+v, %v; want one unchecked ATIF wrapper", plan, err)
	}
	encoded, err := replay.EncodePlan(plan, replay.MaxPlanBytes)
	if err != nil {
		t.Fatal(err)
	}
	var staged replay.Plan
	if err := json.Unmarshal(encoded, &staged); err != nil {
		t.Fatal(err)
	}
	call := staged.Calls[0]
	if !staged.HasWrapper() || *call.Wrapper != (replay.Wrapper{Script: harborWrapperFixture, Workdir: "/app", Login: false}) {
		t.Fatalf("staged plan does not preserve wrapper: %+v", call.Wrapper)
	}
	rewriteReplayRecord(t, source, func(fields map[string]any) {
		fields["wrapper"].(map[string]any)["login"] = true
	})
	if _, err := selected.Load(t.Context(), occurrenceIndex); err == nil || !strings.Contains(err.Error(), "changed after preflight") {
		t.Fatalf("reload changed wrapper: %v", err)
	}
}

const harborForegroundFixture = `const r = await tools.exec_command({cmd:"printf ok",workdir:"/app",yield_time_ms:250,max_output_tokens:200}); text(JSON.stringify(r));`

func TestHarborPlainForegroundPreflight(t *testing.T) {
	const plain = "foreground_wrapper"
	for _, tc := range []struct {
		name, class, script string
		observer, checked   bool
		wantErr             string
	}{
		{name: "plain", class: plain, script: harborWrapperFixture},
		{name: "legacy", class: "wrapper", script: harborWrapperFixture},
		{name: "pair", class: plain, script: harborForegroundFixture, observer: true},
		{name: "plain with observer", class: plain, script: harborWrapperFixture, observer: true, wantErr: "observer binding"},
		{name: "pair without observer", class: plain, script: harborForegroundFixture, wantErr: "observer binding"},
		{name: "checked", class: plain, script: harborWrapperFixture, checked: true, wantErr: "evidence"},
		{name: "unknown class", class: "wait_wrapper", script: harborWrapperFixture, wantErr: "unexpected Harbor wrapper evidence"},
		{name: "wrong display", class: plain, script: strings.ReplaceAll(harborWrapperFixture, "r.output", "r.exit_code"), wantErr: "foreground wrapper source"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := harborWrapperSource(t, tc.checked)
			rewriteReplayRecord(t, source, func(row map[string]any) {
				row["operation_class"] = tc.class
				row["wrapper"].(map[string]any)["script"] = tc.script
				if tc.observer {
					row["covered_observer"] = map[string]any{"tool_call_id": "observer", "step_target_at": row["step_target_at"]}
				}
			})
			selected, err := PreflightReplaySourceWithResponseCheck(t.Context(), source, []core.Task{replayTask},
				replayBenchmark, replayRevisions, nil, tc.checked)
			if tc.wantErr != "" {
				if err == nil || selected != nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("preflight = %v, %v; want %s", selected, err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			plan, err := selected.Load(t.Context(), 0)
			if err != nil {
				t.Fatal(err)
			}
			data, err := replay.EncodePlan(plan, replay.MaxPlanBytes)
			if err != nil {
				t.Fatal(err)
			}
			var staged replay.Plan
			if err := json.Unmarshal(data, &staged); err != nil {
				t.Fatal(err)
			}
			call := staged.Calls[0]
			if call.Foreground != (tc.class == plain) || (call.CoveredObserver != nil) != tc.observer ||
				call.ExitCode != nil || call.Wrapper == nil || call.Wrapper.Script != tc.script {
				t.Fatalf("wrong staged call: %+v", call)
			}
			if call.Foreground && !tc.observer {
				rewriteReplayRecord(t, source, func(row map[string]any) {
					row["operation_class"] = "wrapper"
				})
				if _, err := selected.Load(t.Context(), 0); err == nil || !strings.Contains(err.Error(), "changed after preflight") {
					t.Fatalf("reload changed foreground class: %v", err)
				}
			}
		})
	}
}

func TestNativeReplayDoesNotUseForegroundWrapper(t *testing.T) {
	at, err := time.Parse(time.RFC3339Nano, replaySourceTime)
	if err != nil {
		t.Fatal(err)
	}
	const sequence = 1
	source := writeReplaySource(t, []toolCallRecord{replayRecord(at, at, sequence)}, at, core.Evaluation{Status: core.StatusNotRun})
	plan, err := LoadReplaySource(source, replayTask, replayBenchmark, replayRevisions)
	if err != nil {
		t.Fatal(err)
	}
	data, err := replay.EncodePlan(plan, replay.MaxPlanBytes)
	if err != nil {
		t.Fatal(err)
	}
	var staged replay.Plan
	if err := json.Unmarshal(data, &staged); err != nil || len(staged.Calls) != sequence ||
		staged.Calls[0].Foreground || staged.Calls[0].CoveredObserver != nil {
		t.Fatalf("native plan gained foreground intent: %+v, %v", staged, err)
	}
	rewriteReplayRecord(t, source, func(row map[string]any) {
		row["operation_class"] = "foreground_wrapper"
	})
	if _, err := LoadReplaySource(source, replayTask, replayBenchmark, replayRevisions); err == nil {
		t.Fatal("native preflight accepted a Harbor foreground class")
	}
}

func TestHarborForegroundWrapperPreflightBindsObserver(t *testing.T) {
	source := harborWrapperSource(t, false)
	const observer = "covered-call"
	target, err := time.Parse(time.RFC3339Nano, replaySourceTime)
	if err != nil {
		t.Fatal(err)
	}
	rewriteReplayRecord(t, source, func(row map[string]any) {
		row["operation_class"] = "foreground_wrapper"
		row["wrapper"].(map[string]any)["script"] = harborForegroundFixture
		row["covered_observer"] = map[string]any{"tool_call_id": observer, "step_target_at": target}
	})
	selection, err := PreflightReplaySourceWithResponseCheck(t.Context(), source, []core.Task{replayTask},
		replayBenchmark, replayRevisions, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	const occurrenceIndex, onlyCall = 0, 1
	plan, err := selection.Load(t.Context(), occurrenceIndex)
	if err != nil || len(plan.Calls) != onlyCall || !plan.HasWrapper() {
		t.Fatalf("load = %+v, %v; want one foreground wrapper", plan, err)
	}
	data, err := replay.EncodePlan(plan, replay.MaxPlanBytes)
	if err != nil {
		t.Fatal(err)
	}
	var staged struct {
		Calls []struct {
			Observer struct {
				ID string    `json:"tool_call_id"`
				At time.Time `json:"step_target_at"`
			} `json:"covered_observer"`
		}
	}
	if err := json.Unmarshal(data, &staged); err != nil {
		t.Fatal(err)
	}
	if bound := staged.Calls[0].Observer; bound.ID != observer || !bound.At.Equal(target) {
		t.Fatalf("staged observer = %+v; want %s at %s", bound, observer, target)
	}
	if _, err := preflightReplaySource(t.Context(), source, []core.Task{replayTask}, replayBenchmark, replayRevisions,
		nil, len(data)-len(`,"covered_observer":{}`), false); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("staged bound omitted observer bytes: %v", err)
	}
	rewriteReplayRecord(t, source, func(row map[string]any) {
		row["covered_observer"].(map[string]any)["tool_call_id"] = "other-observer"
	})
	if _, err := selection.Load(t.Context(), occurrenceIndex); err == nil || !strings.Contains(err.Error(), "changed after preflight") {
		t.Fatalf("reload changed observer: %v", err)
	}
}

func TestHarborForegroundWrapperPreflightRejectsCorruptBindings(t *testing.T) {
	const observer = "covered-call"
	at, err := time.Parse(time.RFC3339Nano, replaySourceTime)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, want string
		change     func(map[string]any, map[string]any)
	}{
		{"missing", "observer binding is invalid", func(row, _ map[string]any) { delete(row, "covered_observer") }},
		{"wrong class", "unexpected Harbor covered observer", func(row, _ map[string]any) { row["operation_class"] = "wrapper" }},
		{"extra fields", "observer binding is invalid", func(_, covered map[string]any) { covered["extra"] = true }},
		{"invalid ID", "observer binding is invalid", func(_, covered map[string]any) { covered["tool_call_id"] = observer + "!" }},
		{"duplicate ID", "observer binding is invalid", func(row, covered map[string]any) { covered["tool_call_id"] = row["tool_call_id"] }},
		{"reversed", "observer binding is invalid", func(_, covered map[string]any) { covered["step_target_at"] = at.Add(-time.Second) }},
		{"after phase", "outside the agent phase", func(_, covered map[string]any) { covered["step_target_at"] = at.Add(time.Second) }},
		{"later collision", "duplicate Harbor tool call ID", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := harborWrapperSource(t, false)
			var log bytes.Buffer
			rewriteReplayRecord(t, source, func(row map[string]any) {
				covered := map[string]any{"tool_call_id": observer, "step_target_at": at}
				row["operation_class"] = "foreground_wrapper"
				row["covered_observer"] = covered
				row["wrapper"].(map[string]any)["script"] = harborForegroundFixture
				if tc.change != nil {
					tc.change(row, covered)
				} else {
					next := maps.Clone(row)
					const nextSequence = 2
					next["tool_call_id"], next["sequence"], next["operation_class"] = observer, nextSequence, "wrapper"
					delete(next, "covered_observer")
					encoder := json.NewEncoder(&log)
					if err := errors.Join(encoder.Encode(row), encoder.Encode(next)); err != nil {
						t.Fatal(err)
					}
				}
			})
			if log.Len() != 0 {
				writeReplayRecordLine(t, source, bytes.TrimSuffix(log.Bytes(), []byte("\n")))
			}
			selected, err := PreflightReplaySourceWithResponseCheck(t.Context(), source, []core.Task{replayTask},
				replayBenchmark, replayRevisions, nil, false)
			if selected != nil || err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("preflight = %v, %v; want %s", selected, err, tc.want)
			}
		})
	}
}

func TestHarborForegroundWrapperPreflightChecksFollowingTarget(t *testing.T) {
	observerAt, err := time.Parse(time.RFC3339Nano, replaySourceTime)
	if err != nil {
		t.Fatal(err)
	}
	const step = time.Second
	const firstOccurrence, nextSequence = 0, 2
	const producerID, observerID, nextID = "producer", "observer", "next"
	for _, tc := range []struct {
		name string
		gap  time.Duration
		want bool
	}{
		{"reversed", -step, false},
		{"equal", 0, true},
		{"later", step, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := harborWrapperSource(t, false)
			updateReplayMetadata(t, source, "harness_completed_at", observerAt.Add(step))
			var records bytes.Buffer
			target := observerAt.Add(tc.gap)
			rewriteReplayRecord(t, source, func(row map[string]any) {
				next := maps.Clone(row)
				next["tool_call_id"], next["sequence"], next["step_target_at"] = nextID, nextSequence, target
				row["tool_call_id"], row["operation_class"] = producerID, "foreground_wrapper"
				row["step_target_at"] = observerAt.Add(-step)
				row["wrapper"] = map[string]any{"script": harborForegroundFixture, "login": false, "workdir": "/app"}
				row["covered_observer"] = map[string]any{"tool_call_id": observerID, "step_target_at": observerAt}
				encoder := json.NewEncoder(&records)
				if err := errors.Join(encoder.Encode(row), encoder.Encode(next)); err != nil {
					t.Fatal(err)
				}
			})
			// Bind the changed JSONL independently of preflight.
			writeReplayRecordLine(t, source, bytes.TrimSuffix(records.Bytes(), []byte("\n")))
			selected, err := PreflightReplaySourceWithResponseCheck(t.Context(), source, []core.Task{replayTask},
				replayBenchmark, replayRevisions, nil, false)
			if !tc.want {
				if selected != nil || err == nil || !strings.Contains(err.Error(), "precedes the covered observer") {
					t.Fatalf("preflight = %v, %v; want chronology rejection", selected, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			plan, err := selected.Load(t.Context(), firstOccurrence)
			if err != nil || len(plan.Calls) != nextSequence {
				t.Fatalf("load = %+v, %v; want two dispatches", plan, err)
			}
			if at := plan.Calls[nextSequence-1].StepTargetAt; at == nil || !at.Equal(target) {
				t.Fatalf("next target = %v; want unchanged %v", at, target)
			}
		})
	}
}

func TestHarborWrapperPreflightRejectsInvalidEnvelope(t *testing.T) {
	const runnerRequestBound = 1 << 20
	for _, tc := range []struct {
		name, want      string
		edit            func(map[string]any, map[string]any)
		source, profile bool
	}{
		{name: "checked export", source: true, want: "comparison evidence"},
		{name: "checked replay", profile: true, want: "export response_check is false"},
		{name: "missing wrapper", want: "fields are invalid", edit: func(row, _ map[string]any) { delete(row, "wrapper") }},
		{name: "missing login", want: "fields are invalid", edit: func(_, request map[string]any) { delete(request, "login") }},
		{name: "null login", want: "fields are invalid", edit: func(_, request map[string]any) { request["login"] = nil }},
		{name: "string login", want: "fields are invalid", edit: func(_, request map[string]any) { request["login"] = "false" }},
		{name: "relative path", want: "request is invalid", edit: func(_, request map[string]any) { request["workdir"] = "app" }},
		{name: "path is not normalized", want: "workdir is not normalized", edit: func(_, request map[string]any) { request["workdir"] = "/app/../tmp" }},
		{name: "blank script", want: "request is invalid", edit: func(_, request map[string]any) { request["script"] = " " }},
		{name: "deployment field", want: "fields are invalid", edit: func(_, request map[string]any) { request["socket"] = "/tmp/socket" }},
		{name: "conflicting operation", want: "unexpected Harbor wrapper", edit: func(row, _ map[string]any) { row["operation_class"] = "exec" }},
		{name: "conflicting row field", want: "unsupported fields", edit: func(row, _ map[string]any) { row["command"] = "true" }},
		{name: "encoded request too large", want: "encoded bound", edit: func(_, request map[string]any) {
			request["script"] = strings.Repeat(`\`, runnerRequestBound/len(`\\`))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := harborWrapperSource(t, tc.source)
			if tc.edit != nil {
				rewriteReplayRecord(t, source, func(row map[string]any) {
					tc.edit(row, row["wrapper"].(map[string]any))
				})
			}
			selection, err := PreflightReplaySourceWithResponseCheck(t.Context(), source, []core.Task{replayTask},
				replayBenchmark, replayRevisions, nil, tc.profile)
			if selection != nil || err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("preflight = %v, %v; want %s", selection, err, tc.want)
			}
		})
	}
}

func harborEditSource(t *testing.T, path, old, replacement string, all, checked bool, hunks []map[string]any) string {
	t.Helper()
	source := harborExecSource(t)
	updateReplayMetadata(t, source, "response_check", checked)
	rewriteReplayRecord(t, source, func(fields map[string]any) {
		for key := range fields {
			switch key {
			case "sequence", "status", "stdin_encoding", "run_id", "task_id", "sandbox_id", "tool_call_id", "step_target_at":
			default:
				delete(fields, key)
			}
		}
		edit := map[string]any{"old_string": old, "new_string": replacement, "replace_all": all}
		if len(hunks) != 0 {
			edit["hunks"] = hunks
		}
		fields["operation_class"], fields["path"], fields["edit"] = "edit", path, edit
	})
	return source
}

func TestHarborEditPreflightRejectsInvalidEvidence(t *testing.T) {
	const (
		path      = "/app/example.txt"
		firstLine = 1
	)
	for _, tc := range []struct {
		name string
		edit map[string]any
	}{
		{name: "missing comparison"},
		{name: "null mode", edit: map[string]any{"replace_all": nil}},
		{name: "empty old", edit: map[string]any{"old_string": ""}},
		{name: "embedded NUL", edit: map[string]any{"new_string": "\x00new"}},
		{name: "unknown field", edit: map[string]any{"script": "unused"}},
		{name: "contradictory patch", edit: map[string]any{"hunks": []map[string]any{
			{"old_start": firstLine, "new_start": firstLine, "before": "old\n", "after": "different\n"},
		}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checked := tc.edit == nil
			source := harborEditSource(t, path, "old", "new", false, checked, nil)
			rewriteReplayRecord(t, source, func(fields map[string]any) {
				maps.Copy(fields["edit"].(map[string]any), tc.edit)
			})
			_, err := PreflightReplaySourceWithResponseCheck(t.Context(), source, []core.Task{replayTask},
				replayBenchmark, replayRevisions, nil, checked)
			if err == nil || !strings.Contains(err.Error(), "Edit") {
				t.Fatalf("preflight error = %v, want Edit evidence rejection", err)
			}
		})
	}
}

func TestHarborEmptyOldEditReplay(t *testing.T) {
	const (
		target    = "/app/example.txt"
		body      = "first  \n\ncafé\n"
		old       = "existing content that must be replaced\n"
		firstLine = 1
		oneCall   = 1
		oneByte   = 1
	)
	for _, scenario := range []string{
		"create", "overwrite", "directory target", "short count", "checked source", "checked profile",
		"inconsistent body", "missing patch", "multiple hunks", "replace all", "later lines",
		"old lines", "missing final LF", "unclean path", "wrong encoding", "bare write",
	} {
		t.Run(scenario, func(t *testing.T) {
			hunk := map[string]any{"old_start": firstLine, "new_start": firstLine, "before": "", "after": body}
			name, replacement := target, body
			hunks := []map[string]any{hunk}
			switch scenario {
			case "inconsistent body":
				hunk["after"] = "different\n"
			case "missing patch":
				hunks = nil
			case "multiple hunks":
				hunks = append(hunks, hunk)
			case "later lines":
				hunk["old_start"], hunk["new_start"] = firstLine+1, firstLine+1
			case "old lines":
				hunk["before"] = old
			case "missing final LF":
				replacement = strings.TrimSuffix(body, "\n")
				hunk["after"] = replacement
			case "unclean path":
				name = "/app/../example.txt"
			}
			source := harborEditSource(t, name, "", replacement, scenario == "replace all", scenario == "checked source", hunks)
			if scenario == "bare write" {
				rewriteReplayRecord(t, source, func(fields map[string]any) {
					delete(fields, "edit")
					fields["operation_class"] = kindFileWrite
				})
			} else if scenario == "wrong encoding" {
				rewriteReplayRecord(t, source, func(fields map[string]any) {
					fields["stdin_encoding"] = "base64"
				})
			}
			selected, err := PreflightReplaySourceWithResponseCheck(t.Context(), source, []core.Task{replayTask},
				replayBenchmark, replayRevisions, nil, scenario == "checked profile")
			switch scenario {
			case "create", "overwrite", "directory target", "short count":
				if err != nil {
					t.Fatal(err)
				}
			default:
				want := "Edit"
				switch scenario {
				case "checked source":
					want = "WriteFile comparison evidence"
				case "checked profile":
					want = "export response_check is false"
				case "bare write":
					want = "unsupported operation"
				}
				if selected != nil || err == nil || !strings.Contains(err.Error(), want) {
					t.Fatalf("preflight = %v, %v; want rejection for %s", selected, err, want)
				}
				return
			}
			plan, err := selected.Load(t.Context(), 0)
			if err != nil || len(plan.Calls) != oneCall || !plan.SkipResponseCheck {
				t.Fatalf("load = %+v, %v", plan, err)
			}
			call := plan.Calls[0]
			if call.Operation != "WriteFile" || call.Path != target || string(call.Body) != body || call.Edit != nil ||
				call.ResponseSHA256 != "" || call.ResponseBytes != 0 || call.ResponseCode != "" {
				t.Fatalf("loaded write = %+v", call)
			}
			ctx, cancel := context.WithTimeout(t.Context(), replayTestDeadline)
			defer cancel()
			if scenario == "short count" {
				server := &replayServer{writeFile: harborTestWrite(t, target, body, int64(len(body)-oneByte), false, "")}
				err := ReplayCalls(ctx, replayTestDeadline, replayEndpoint(t, server), plan)
				if err == nil || !strings.Contains(err.Error(), "write length mismatch") {
					t.Fatalf("short write error = %v", err)
				}
				return
			}
			files := fstest.MapFS{}
			switch scenario {
			case "overwrite":
				files[fsName(target)] = &fstest.MapFile{Data: []byte(old)}
			case "directory target":
				files[fsName(target)] = &fstest.MapFile{Mode: os.ModeDir}
			}
			executor := newFakeExecutor(files)
			manager, client, _ := startBridge(t, executor, Options{})
			err = ReplayCalls(ctx, replayTestDeadline, client, plan)
			stop(t, manager)
			commands, _, fileOps := executor.snapshot()
			if len(commands) != 0 || fileOps != oneCall {
				t.Fatalf("replay ran %d commands and %d file operations", len(commands), fileOps)
			}
			got := files[fsName(target)]
			if scenario == "directory target" {
				if err == nil || got == nil || !got.Mode.IsDir() {
					t.Fatalf("directory write = %v, %v", got, err)
				}
			} else if err != nil || got == nil || string(got.Data) != body {
				t.Fatalf("write result = %v, %v", got, err)
			}
		})
	}
}

func harborAddSource(t *testing.T, path, body string, checked bool) string {
	t.Helper()
	source := harborExecSource(t)
	updateReplayMetadata(t, source, "response_check", checked)
	rewriteReplayRecord(t, source, func(fields map[string]any) {
		for key := range fields {
			switch key {
			case "sequence", "status", "stdin_encoding", "run_id", "task_id", "sandbox_id", "tool_call_id", "step_target_at":
			default:
				delete(fields, key)
			}
		}
		fields["operation_class"], fields["path"], fields["stdin"], fields["stdin_bytes"] = "add", path, body, len(body)
	})
	return source
}

func TestHarborAddPreflight(t *testing.T) {
	const target, body = "/app/example.txt", "first  \n\ncafé\n"
	for _, tc := range []struct {
		name          string
		checkResponse bool
		sourceChecked bool
		change        map[string]any
		want          string
	}{
		{name: "valid"},
		{name: "checked profile", checkResponse: true, want: "export response_check is false"},
		{name: "checked source under unchecked profile", sourceChecked: true, want: "comparison evidence"},
		{name: "relative path", change: map[string]any{"path": "example.txt"}, want: "path"},
		{name: "unclean path", change: map[string]any{"path": "/app/../example.txt"}, want: "path"},
		{name: "incorrect length", change: map[string]any{"stdin_bytes": len(body) - 1}, want: "input"},
		{name: "wrong encoding", change: map[string]any{"stdin_encoding": "base64"}, want: "input"},
		{name: "non-LF ending", change: map[string]any{"stdin": "x", "stdin_bytes": len("x")}, want: "body"},
		{name: "NUL in body", change: map[string]any{"stdin": "\x00\n", "stdin_bytes": len("\x00\n")}, want: "body"},
		{name: "CRLF in body", change: map[string]any{"stdin": "x\r\n", "stdin_bytes": len("x\r\n")}, want: "body"},
		{name: "fake output", change: map[string]any{"harbor_output": "{}"}, want: "unsupported fields"},
		{name: "fake exit", change: map[string]any{"exit_code": 0}, want: "unsupported fields"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := harborAddSource(t, target, body, tc.sourceChecked)
			if tc.change != nil {
				rewriteReplayRecord(t, source, func(fields map[string]any) { maps.Copy(fields, tc.change) })
			}
			selected, err := PreflightReplaySourceWithResponseCheck(t.Context(), source, []core.Task{replayTask},
				replayBenchmark, replayRevisions, nil, tc.checkResponse)
			if tc.want != "" {
				if selected != nil || err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("preflight = %v, %v; want %s", selected, err, tc.want)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			plan, err := selected.Load(t.Context(), 0)
			const onlyCall = 1
			if err != nil || len(plan.Calls) != onlyCall || !plan.SkipResponseCheck {
				t.Fatalf("load = %+v, %v", plan, err)
			}
			call := plan.Calls[0]
			if call.Operation != "AddFile" || call.Path != target || string(call.Body) != body || call.ExitCode != nil {
				t.Fatalf("loaded Add File = %+v", call)
			}
		})
	}
}

func TestHarborUpdatePreflight(t *testing.T) {
	target := filepath.Join(t.TempDir(), "absent sample note.txt")
	const before, after = "old café  \n", "new $HOME  \n"
	const tail, replacement = "old tail\n", "new tail\n"
	const chunkCount = 2
	const oneByteOver = 1
	const separators = "\x00\x00\x00\x00\x00"
	const lf = "\n"
	// Each chunk fits alone. Together they exceed the wire limit by one byte.
	firstOld := strings.Repeat("a", bridgekit.MaxRecordedInputBytes/chunkCount-len(lf)) + lf
	secondOldSize := bridgekit.MaxRecordedInputBytes + oneByteOver -
		len(target) - len(firstOld) - len(after) - len(replacement) - len(separators)
	secondOld := strings.Repeat("b", secondOldSize-len(lf)) + lf
	for _, tc := range []struct {
		name   string
		change map[string]any
		want   string
		second map[string]any
	}{
		{name: "valid"},
		{name: "two chunks", second: map[string]any{"before": tail, "after": replacement}},
		{name: "combined input exceeds bound", change: map[string]any{"update": map[string]any{
			"before": firstOld, "after": after, "second": map[string]any{"before": secondOld, "after": replacement}}},
			want: "Harbor Update File input exceeds the bound"},
		{name: "null second", second: map[string]any{"before": nil, "after": replacement}, want: "chunk"},
		{name: "extra chunk", second: map[string]any{"before": tail, "after": replacement,
			"second": map[string]any{"before": "another\n", "after": "last\n"}}, want: "chunk"},
		{name: "duplicate preimage", second: map[string]any{"before": before, "after": replacement}, want: "chunk"},
		{name: "empty second replacement", second: map[string]any{"before": tail, "after": ""}, want: "chunk"},
		{name: "unchanged second", second: map[string]any{"before": tail, "after": tail}, want: "chunk"},
		{name: "unchanged first", change: map[string]any{"update": map[string]any{
			"before": before, "after": before, "second": map[string]any{"before": tail, "after": replacement}}}, want: "chunk"},
		{name: "relative", change: map[string]any{"path": "file"}, want: "path"},
		{name: "null", change: map[string]any{"update": map[string]any{"before": before, "after": nil}}, want: "chunk"},
		{name: "coordinates", change: map[string]any{"update": map[string]any{"before": before, "after": after, "old_start": "first"}}, want: "chunk"},
		{name: "pure insertion", change: map[string]any{"update": map[string]any{"before": "", "after": after}}, want: "chunk"},
		{name: "CRLF", change: map[string]any{"update": map[string]any{"before": "old\r\n", "after": after}}, want: "chunk"},
		{name: "response", change: map[string]any{"harbor_output": "{}"}, want: "unsupported fields"},
		{name: "script", change: map[string]any{"command": "echo forbidden"}, want: "unsupported fields"},
		{name: "failed source", change: map[string]any{"status": "failed"}, want: "did not complete"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := harborAddSource(t, target, before, false)
			rewriteReplayRecord(t, source, func(fields map[string]any) {
				delete(fields, "stdin")
				delete(fields, "stdin_bytes")
				fields["operation_class"] = "update"
				update := map[string]any{"before": before, "after": after}
				if tc.second != nil {
					update["second"] = tc.second
				}
				fields["update"] = update
				maps.Copy(fields, tc.change)
			})
			selected, err := PreflightReplaySourceWithResponseCheck(t.Context(), source, []core.Task{replayTask},
				replayBenchmark, replayRevisions, nil, false)
			if tc.want != "" {
				if selected != nil || err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("preflight = %v, %v; want %s", selected, err, tc.want)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			plan, err := selected.Load(t.Context(), 0)
			const onlyCall = 1
			if err != nil || len(plan.Calls) != onlyCall || plan.Calls[0].Operation != "UpdateFile" ||
				plan.Calls[0].Path != target || !plan.SkipResponseCheck || plan.Calls[0].Update == nil {
				t.Fatalf("loaded Update File = %+v, %v", plan, err)
			}
			update := plan.Calls[0].Update
			if update.Before != before || update.After != after {
				t.Fatalf("first chunk = %+v", update)
			}
			if tc.second == nil && update.Second != nil || tc.second != nil &&
				(update.Second == nil || *update.Second != (replay.UpdateChunk{Before: tail, After: replacement})) {
				t.Fatalf("second chunk = %+v", update.Second)
			}
		})
	}
}

func TestHarborUpdateReplay(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Harbor Update File uses Linux file utilities")
	}
	if _, err := exec.LookPath("iconv"); err != nil {
		t.Skip("iconv is not available")
	}
	const before = "keep  \nold café\t\n"
	const after = "keep  \nnew $(printf literal)\\\t\n"
	const initial = "keep  \nold café\n\nheader\n" + before + "suffix\n"
	const updated = "keep  \nold café\n\nheader\n" + after + "suffix\n"
	const tail = "old tail\nshorten\n"
	const tailAfter = "new tail\n"
	const gap = "\ngap  \n\n"
	const mode = 0o640
	const oneCall = 1
	for _, tc := range []struct {
		name, data, postimage string
		chunk                 *replay.UpdateChunk
		second                *replay.UpdateChunk
		hardLink              bool
	}{
		{name: "ordinary", data: initial, postimage: updated},
		{name: "hard-link", data: initial, postimage: updated, hardLink: true},
		{name: "hard-link trailing blank", data: initial + "\n", hardLink: true},
		{name: "two chunks with gap", data: before + gap + tail + "suffix\n",
			postimage: after + gap + tailAfter + "suffix\n", second: &replay.UpdateChunk{Before: tail, After: tailAfter},
			hardLink: true},
		{name: "two adjacent chunks", data: before + tail, postimage: after + tailAfter,
			second: &replay.UpdateChunk{Before: tail, After: tailAfter}},
		{name: "earlier second preimage outside remaining region", data: tail + before + tail,
			postimage: tail + after + tailAfter, second: &replay.UpdateChunk{Before: tail, After: tailAfter}},
		{name: "missing second", data: initial, second: &replay.UpdateChunk{Before: tail, After: tailAfter}},
		{name: "ambiguous second", data: before + tail + gap + tail,
			second: &replay.UpdateChunk{Before: tail, After: tailAfter}, hardLink: true},
		{name: "overlapping second candidates", data: before + "row\nrow\nrow\n",
			second: &replay.UpdateChunk{Before: "row\nrow\n", After: tailAfter}},
		{name: "reversed chunks", data: tail + before, second: &replay.UpdateChunk{Before: tail, After: tailAfter}},
		{name: "overlapping chunks", data: before + tail,
			second: &replay.UpdateChunk{Before: "old café\t\n" + tail, After: tailAfter}},
		{name: "second matches only inserted bytes", data: initial,
			second: &replay.UpdateChunk{Before: after, After: tailAfter}},
		{name: "two chunks with unrelated trailing blank", data: before + gap + tail + "\n",
			second: &replay.UpdateChunk{Before: tail, After: tailAfter}, hardLink: true},
		{name: "first line", data: before + "suffix\n", postimage: after + "suffix\n"},
		{name: "last line", data: "header\n" + before, postimage: "header\n" + after},
		{name: "end without LF", data: "header\n" + strings.TrimSuffix(before, "\n")},
		{name: "wrong preimage", data: "keep\nold café\t\n"},
		{name: "not a line boundary", data: "prefix " + before},
		{name: "repeated context", data: before + before},
		{name: "overlapping context", data: "old\nold\nold\n", chunk: &replay.UpdateChunk{Before: "old\nold\n", After: "new\n"}},
		{name: "delete matched lines", data: before + "suffix\n", postimage: "suffix\n", chunk: &replay.UpdateChunk{Before: before}},
		{name: "invalid UTF-8", data: "\xf4\x90\x80\x80\n" + before},
		{name: "NUL", data: "\x00\n" + before},
		{name: "CRLF", data: "unrelated\r\n" + before},
		{name: "symlink", data: initial},
		{name: "symlink parent", data: initial},
		{name: "directory", data: initial},
		{name: "missing", data: initial},
		{name: "checked", data: initial},
		{name: "native", data: initial},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			target := filepath.Join(dir, "sample $file")
			link := filepath.Join(dir, "alias")
			untouched := filepath.Join(dir, "unrelated")
			for path, data := range map[string]string{target: tc.data, untouched: before} {
				if err := os.WriteFile(path, []byte(data), mode); err != nil {
					t.Fatal(err)
				}
			}
			name := target
			if tc.hardLink {
				if err := os.Link(target, link); err != nil {
					t.Fatal(err)
				}
			}
			switch tc.name {
			case "symlink", "symlink parent":
				referent := target
				if tc.name == "symlink parent" {
					referent = dir
				}
				if err := os.Symlink(referent, link); err != nil {
					t.Fatal(err)
				}
				name = link
				if tc.name == "symlink parent" {
					name = filepath.Join(link, filepath.Base(target))
				}
			case "missing":
				name = filepath.Join(dir, "missing")
			case "directory":
				name = dir
			}
			info, err := os.Stat(target)
			if err != nil {
				t.Fatal(err)
			}
			chunk := tc.chunk
			if chunk == nil {
				chunk = &replay.UpdateChunk{Before: before, After: after, Second: tc.second}
			}
			call := replay.Call{Operation: "UpdateFile", Path: name, Sequence: oneCall, Update: chunk}
			input := name + "\x00" + chunk.Before + "\x00" + chunk.After + "\x00"
			if tc.second != nil {
				input += tc.second.Before + "\x00" + tc.second.After + "\x00"
			}
			calls := new(atomic.Int32)
			server := &replayServer{exec: func(ctx context.Context, request *sandboxv1.ExecRequest) (*sandboxv1.ExecResponse, error) {
				calls.Add(1)
				if request.GetLogin() || strings.Contains(request.GetScript(), name) ||
					string(request.GetStdin()) != input {
					return nil, status.Error(codes.InvalidArgument, "Update File did not keep data in stdin")
				}
				command := exec.CommandContext(ctx, bridgekit.RemoteShellPath, "-c", request.GetScript())
				command.Stdin = bytes.NewReader(request.GetStdin())
				output, err := command.CombinedOutput()
				response := &sandboxv1.ExecResponse{Reason: sandboxv1.Reason_REASON_COMPLETED, Stdout: output}
				if exit, ok := err.(*exec.ExitError); ok {
					response.ExitCode = int32(exit.ExitCode())
				} else if err != nil {
					return nil, err
				}
				return response, nil
			}}
			origin := replay.OriginHarbor
			if tc.name == "native" {
				origin = replay.OriginARIES
			}
			plan := replay.Plan{OriginType: origin, SkipResponseCheck: tc.name != "checked", Calls: []replay.Call{call}}
			ctx, cancel := context.WithTimeout(t.Context(), replayTestDeadline)
			defer cancel()
			err = ReplayCalls(ctx, replayTestDeadline, replayEndpoint(t, server), plan)
			wantCalls := int32(oneCall)
			if tc.name == "checked" || tc.name == "native" {
				wantCalls = 0
			}
			success := tc.postimage != ""
			if (err == nil) != success || calls.Load() != wantCalls {
				t.Fatalf("replay = %v; want success %t, Exec calls = %d, want %d", err, success, calls.Load(), wantCalls)
			}
			want := tc.data
			if success {
				want = tc.postimage
			}
			got, err := os.ReadFile(target)
			if err != nil || string(got) != want {
				t.Fatalf("target = %q, %v; want %q", got, err, want)
			}
			if current, err := os.Stat(target); err != nil || current.Mode() != info.Mode() || !os.SameFile(info, current) {
				t.Fatalf("target mode or inode changed: %v, %v", current, err)
			}
			if got, err := os.ReadFile(untouched); err != nil || string(got) != before {
				t.Fatalf("unrelated file = %q, %v", got, err)
			}
			if tc.hardLink {
				if got, err := os.ReadFile(link); err != nil || string(got) != want {
					t.Fatalf("hard link = %q, %v; want %q", got, err, want)
				}
				if current, err := os.Stat(link); err != nil || !os.SameFile(info, current) {
					t.Fatalf("hard link inode changed: %v, %v", current, err)
				}
			}
			if tc.name == "missing" {
				if _, err := os.Lstat(name); !os.IsNotExist(err) {
					t.Fatalf("validation created a file: %v", err)
				}
			}
		})
	}
}

func TestHarborAddReplay(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Harbor Add File uses Linux file utilities")
	}
	const body = "  café $(printf literal) \\\n\n+end\n"
	const old = "existing file content that must not survive the write\n"
	const mode = 0o640
	const restrictedParentMode = 0o477
	const oneCall = 1
	for _, scenario := range []string{
		"create", "parents", "overwrite", "hard-link", "symlink", "dangling-target", "symlink-parent",
		"directory-target", "file-parent", "truncated-input", "mkdir-failure", "parent-umask", "write-failure",
		"rpc", "timeout", "nonzero", "checked", "native",
	} {
		t.Run(scenario, func(t *testing.T) {
			if scenario == "parent-umask" && os.Geteuid() == 0 {
				t.Skip("root can traverse a parent without execute permission")
			}
			dir := t.TempDir()
			target := filepath.Join(dir, "target $file")
			name := target
			var initial os.FileInfo
			hardLink := filepath.Join(dir, "hard-link")
			want := body
			switch scenario {
			case "checked", "native", "rpc", "timeout", "nonzero", "truncated-input", "write-failure",
				"overwrite", "hard-link", "symlink", "symlink-parent", "file-parent":
				if err := os.WriteFile(target, []byte(old), mode); err != nil {
					t.Fatal(err)
				}
				var err error
				initial, err = os.Stat(target)
				if err != nil {
					t.Fatal(err)
				}
			}
			switch scenario {
			case "parents", "mkdir-failure", "parent-umask":
				target = filepath.Join(dir, "new", "parent", filepath.Base(name))
				name = target
			case "write-failure":
				want = ""
			case "hard-link":
				if err := os.Link(target, hardLink); err != nil {
					t.Fatal(err)
				}
			case "symlink", "dangling-target":
				name = filepath.Join(dir, "alias")
				if err := os.Symlink(target, name); err != nil {
					t.Fatal(err)
				}
				want = old
			case "symlink-parent":
				alias := filepath.Join(dir, "alias")
				if err := os.Symlink(dir, alias); err != nil {
					t.Fatal(err)
				}
				name = filepath.Join(alias, "must-not-create", filepath.Base(target))
				want = old
			case "directory-target":
				if err := os.Mkdir(target, replayDirectoryMode); err != nil {
					t.Fatal(err)
				}
			case "file-parent":
				name, want = filepath.Join(target, "child"), old
			case "truncated-input", "rpc", "timeout", "nonzero", "checked", "native":
				want = old
			}
			calls := new(atomic.Int32)
			server := &replayServer{exec: func(ctx context.Context, request *sandboxv1.ExecRequest) (*sandboxv1.ExecResponse, error) {
				calls.Add(1)
				if request.GetLogin() || strings.Contains(request.GetScript(), name) || strings.Contains(request.GetScript(), body) ||
					string(request.GetStdin()) != name+"\x00"+body+"\x00" {
					return nil, status.Error(codes.InvalidArgument, "Add File did not keep data in stdin")
				}
				switch scenario {
				case "rpc":
					return nil, status.Error(codes.Unavailable, "unknown write state")
				case "timeout":
					return &sandboxv1.ExecResponse{Reason: sandboxv1.Reason_REASON_TIMED_OUT}, nil
				case "nonzero":
					const failedExit = 1
					return &sandboxv1.ExecResponse{Reason: sandboxv1.Reason_REASON_COMPLETED, ExitCode: failedExit}, nil
				}
				input := request.GetStdin()
				if scenario == "truncated-input" {
					input = bytes.TrimSuffix(input, []byte{0})
				}
				script := request.GetScript()
				if scenario == "write-failure" {
					// Forbid file data writes but let Bash report the error.
					script = "ulimit -f 0; trap '' XFSZ\n" + script
				} else if scenario == "parent-umask" {
					script = "umask 0300\n" + script
				}
				command := exec.CommandContext(ctx, bridgekit.RemoteShellPath, "-c", script)
				if scenario == "mkdir-failure" {
					command.Env = append(os.Environ(), "PATH="+dir)
				}
				command.Stdin = bytes.NewReader(input)
				output, err := command.CombinedOutput()
				response := &sandboxv1.ExecResponse{Reason: sandboxv1.Reason_REASON_COMPLETED, Stdout: output}
				if exit, ok := err.(*exec.ExitError); ok {
					response.ExitCode = int32(exit.ExitCode())
				} else if err != nil {
					return nil, err
				}
				return response, nil
			}}
			plan := replay.Plan{
				OriginType: replay.OriginHarbor, SkipResponseCheck: scenario != "checked",
				Calls: []replay.Call{{Operation: "AddFile", Path: name, Body: []byte(body), Sequence: oneCall}},
			}
			if scenario == "native" {
				plan.OriginType = replay.OriginARIES
			}
			ctx, cancel := context.WithTimeout(t.Context(), replayTestDeadline)
			defer cancel()
			err := ReplayCalls(ctx, replayTestDeadline, replayEndpoint(t, server), plan)
			success := scenario == "create" || scenario == "parents" || scenario == "overwrite" || scenario == "hard-link"
			wantCalls := int32(oneCall)
			if scenario == "checked" || scenario == "native" {
				wantCalls = 0
			}
			if (err == nil) != success || calls.Load() != wantCalls {
				t.Fatalf("replay error = %v, want success %t; Exec calls = %d, want %d", err, success, calls.Load(), wantCalls)
			}
			if scenario == "parent-umask" {
				parent, err := os.Lstat(filepath.Join(dir, "new"))
				if err != nil || parent.Mode().Perm() != restrictedParentMode {
					t.Fatalf("new parent mode = %v; want %o: %v", parent, restrictedParentMode, err)
				}
				return
			}
			if scenario == "dangling-target" || scenario == "symlink-parent" || scenario == "mkdir-failure" {
				missing := target
				if scenario == "symlink-parent" {
					missing = filepath.Join(dir, "must-not-create")
				} else if scenario == "mkdir-failure" {
					missing = filepath.Join(dir, "new")
				}
				if _, err := os.Lstat(missing); !os.IsNotExist(err) {
					t.Fatalf("precondition failure created a path: %v", err)
				}
			}
			if scenario == "directory-target" || scenario == "dangling-target" || scenario == "mkdir-failure" {
				return
			}
			actual, err := os.ReadFile(target)
			if err != nil || string(actual) != want {
				t.Fatalf("file = %q, want %q: %v", actual, want, err)
			}
			if initial != nil {
				info, err := os.Stat(target)
				if err != nil || info.Mode().Perm() != initial.Mode().Perm() || !os.SameFile(initial, info) {
					t.Fatalf("target mode or inode changed: %v, %v", info, err)
				}
			}
			if scenario == "hard-link" {
				actual, err := os.ReadFile(hardLink)
				if err != nil || string(actual) != want {
					t.Fatalf("hard link = %q, want %q: %v", actual, want, err)
				}
			}
		})
	}
}

func TestHarborEditPreflightRejectsHunksAfterEOF(t *testing.T) {
	const (
		path       = "/app/example.txt"
		firstLine  = 1
		secondLine = firstLine + 1
	)
	for _, tc := range []struct {
		side, old, replacement, laterBefore, laterAfter string
	}{
		{side: "before", old: "old", replacement: "new\n", laterBefore: "old\n", laterAfter: "new\n\n"},
		{side: "after", old: "old\n", replacement: "new", laterBefore: "old\ntail\n", laterAfter: "newtail\n"},
	} {
		for _, checked := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/checked=%t", tc.side, checked), func(t *testing.T) {
				hunks := []map[string]any{
					{"old_start": firstLine, "new_start": firstLine, "before": tc.old, "after": tc.replacement},
					{"old_start": secondLine, "new_start": secondLine, "before": tc.laterBefore, "after": tc.laterAfter},
				}
				source := harborEditSource(t, path, tc.old, tc.replacement, true, checked, hunks)
				_, err := PreflightReplaySourceWithResponseCheck(t.Context(), source, []core.Task{replayTask},
					replayBenchmark, replayRevisions, nil, checked)
				if err == nil || !strings.Contains(err.Error(), "Edit patch continues after EOF") {
					t.Fatalf("preflight error = %v, want Edit patch EOF rejection", err)
				}
			})
		}
	}
}

func TestHarborEditPreflightJointProof(t *testing.T) {
	const (
		path             = "/app/example.txt"
		firstLine        = 1
		secondLine       = firstLine + 1
		thirdLine        = secondLine + 1
		proofPrefixLines = 1 << 12
	)
	proofPrefix := strings.Repeat("x\n", proofPrefixLines)
	hunk := func(line int, before, after string) map[string]any {
		return map[string]any{"old_start": line, "new_start": line, "before": before, "after": after}
	}
	for _, tc := range []struct {
		name, old, new, reason string
		hunks                  []map[string]any
	}{
		{name: "shared gap changed", old: "old\nmiddle\nold\n", new: "new\nother\nnew\n",
			reason: "contradicts replacement", hunks: []map[string]any{
				hunk(firstLine, "old\n", "new\n"), hunk(thirdLine, "old\n", "new\n"),
			}},
		{name: "matching budget", old: proofPrefix + "old\n", new: proofPrefix + "new\n",
			reason: "matching exceeds the bound", hunks: []map[string]any{
				hunk(firstLine+proofPrefixLines, "old\n", "new\n"),
			}},
	} {
		for _, checked := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/checked=%t", tc.name, checked), func(t *testing.T) {
				source := harborEditSource(t, path, tc.old, tc.new, false, checked, tc.hunks)
				_, err := PreflightReplaySourceWithResponseCheck(t.Context(), source, []core.Task{replayTask},
					replayBenchmark, replayRevisions, nil, checked)
				if err == nil || !strings.Contains(err.Error(), tc.reason) {
					t.Fatalf("preflight error = %v, want %q", err, tc.reason)
				}
			})
		}
	}
}

func TestHarborEditReplay(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Harbor Edit uses Linux file utilities")
	}
	if _, err := os.Stat(bridgekit.RemoteShellPath); err != nil {
		t.Skip("Bash is not installed")
	}
	const (
		needle = "$*\né\n"
		value  = `$(false) & \ * ?` + "\n\n"
		header = "header\n"
		tail   = "unchanged\n\n"
		mode   = 0o640
		first  = 1
		second = first + 1
	)
	hunk := func(line int, before, after string) map[string]any {
		return map[string]any{"old_start": line, "new_start": line, "before": before, "after": after}
	}
	type editCase struct {
		name, before, after string
		old, replacement    string
		link, failure       string
		diagnostic          string
		all, checked        bool
		hunks               []map[string]any
	}
	cases := []editCase{
		{name: "single", before: header + needle + tail, after: header + value + tail},
		{name: "all", before: needle + header + needle + tail, after: value + header + value + tail, all: true},
		{name: "checked all", before: needle + header + needle + tail, after: value + header + value + tail,
			all: true, checked: true, hunks: []map[string]any{
				hunk(first, needle, value), hunk(second+strings.Count(needle, "\n"), needle, value),
			}},
		{name: "patch disambiguates", before: needle + header + needle + tail, after: needle + header + value + tail,
			checked: true, hunks: []map[string]any{hunk(second+strings.Count(needle, "\n")-1, header+needle, header+value)}},
		{name: "bad live context", before: needle + tail + needle, hunks: []map[string]any{hunk(first, header+needle, header+value)}},
		{name: "unique single conflicts with supplied patch", before: tail + needle,
			hunks: []map[string]any{hunk(first, header+needle, header+value)}},
		{name: "replace all conflicts with supplied patch", before: needle + tail + needle, all: true,
			hunks: []map[string]any{hunk(first, header+needle, header+value)}},
		{name: "replace all patch omits a match", before: needle + tail + needle, all: true,
			hunks: []map[string]any{hunk(first, needle, value)}},
		{name: "duplicate patch context", before: header + needle + header + needle,
			hunks: []map[string]any{hunk(first, header+needle, header+value)}},
		{name: "ambiguous", before: needle + header + needle + tail},
		{name: "no match", before: tail},
		{name: "binary", before: needle + "\x00"},
		{name: "target symlink", before: needle, link: "target"},
		{name: "parent symlink", before: needle, link: "parent"},
		{name: "hard link", before: needle, link: "hard"},
		{name: "RPC failure", before: needle, failure: "rpc"},
		{name: "execution incomplete", before: needle, failure: "reason"},
		{name: "publication fails", before: needle, failure: "mv"},
	}
	const (
		oldA        = "old-A\n"
		oldB        = "old-B\n"
		newA        = "new-A\n"
		newB        = "new-B\n"
		gap         = "middle\n"
		old         = oldA + gap + oldB
		newText     = newA + gap + newB
		fileContext = header + old + tail
		distractors = header + oldA + tail + oldB + tail + old
	)
	joint := []map[string]any{
		hunk(first, header+oldA, header+newA), hunk(second+strings.Count(header+gap, "\n"), oldB+tail, newB+tail),
	}
	const (
		paddingBytes = 1 << 20
		proofMiB     = 64
	)
	repeated := fileContext + strings.Repeat(old, proofMiB) + strings.Repeat("x", paddingBytes)
	for _, checked := range []bool{true, false} {
		cases = append(cases,
			editCase{name: "compact", old: old, replacement: oldA + gap + newB, checked: checked,
				before: fileContext, after: header + oldA + gap + newB + tail,
				hunks: []map[string]any{hunk(second+strings.Count(header+gap, "\n"), oldB, newB)}},
			editCase{name: "compact literal differs", old: old, replacement: oldA + gap + newB, checked: checked,
				before:     header + oldA + header + oldB + tail + old,
				diagnostic: "patch literal differs",
				hunks:      []map[string]any{hunk(second+strings.Count(header+gap, "\n"), oldB, newB)}},
			editCase{name: "joint", old: old, replacement: newText, checked: checked,
				before: fileContext + distractors, after: header + newText + tail + distractors, hunks: joint},
			editCase{name: "joint ambiguous", old: old, replacement: newText, checked: checked,
				before: fileContext + fileContext, hunks: joint, diagnostic: "patch context is ambiguous"},
			editCase{name: "joint recorded location differs", old: old, replacement: newText, checked: checked,
				before: tail + fileContext, hunks: joint, diagnostic: "patch preimage differs"},
			editCase{name: "joint live matching budget", old: old, replacement: newText, checked: checked,
				before: repeated, hunks: joint, diagnostic: "patch matching exceeds the bound"},
		)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.old == "" {
				tc.old, tc.replacement = needle, value
			}
			dir := t.TempDir()
			target := filepath.Join(dir, `file & '$(false)'`)
			if err := os.WriteFile(target, []byte(tc.before), mode); err != nil {
				t.Fatal(err)
			}
			initial, err := os.Stat(target)
			if err != nil {
				t.Fatal(err)
			}
			path := target
			switch tc.link {
			case "target", "hard":
				path = filepath.Join(dir, "alias")
				link := os.Symlink
				if tc.link == "hard" {
					link = os.Link
				}
				if err := link(target, path); err != nil {
					t.Fatal(err)
				}
			case "parent":
				alias := filepath.Join(t.TempDir(), "alias")
				if err := os.Symlink(dir, alias); err != nil {
					t.Fatal(err)
				}
				path = filepath.Join(alias, filepath.Base(target))
			}
			source := harborEditSource(t, path, tc.old, tc.replacement, tc.all, tc.checked, tc.hunks)
			selection, err := PreflightReplaySourceWithResponseCheck(t.Context(), source, []core.Task{replayTask},
				replayBenchmark, replayRevisions, nil, tc.checked)
			if err != nil {
				t.Fatal(err)
			}
			plan, err := selection.Load(t.Context(), 0)
			if err != nil {
				t.Fatal(err)
			}
			var environment []string
			if tc.failure == "mv" {
				bin := t.TempDir()
				for _, utility := range []string{"stat", "cmp", "mktemp", "chmod", "false", "rm"} {
					executable, err := exec.LookPath(utility)
					if err != nil {
						t.Fatal(err)
					}
					name := utility
					if name == "false" {
						name = "mv"
					}
					if err := os.Symlink(executable, filepath.Join(bin, name)); err != nil {
						t.Fatal(err)
					}
				}
				environment = append(os.Environ(), "PATH="+bin)
			}
			var calls atomic.Int32
			server := &replayServer{exec: func(ctx context.Context, request *sandboxv1.ExecRequest) (*sandboxv1.ExecResponse, error) {
				calls.Add(1)
				switch tc.failure {
				case "rpc":
					return nil, status.Error(codes.Unavailable, "unknown write state")
				case "reason":
					return &sandboxv1.ExecResponse{Reason: sandboxv1.Reason_REASON_SANDBOX_ERROR}, nil
				}
				if request.GetLogin() || strings.Contains(request.GetScript(), path) ||
					!bytes.Contains(request.GetStdin(), []byte(tc.old+"\x00")) {
					return nil, status.Error(codes.InvalidArgument, "Edit did not keep data in stdin")
				}
				command := exec.CommandContext(ctx, bridgekit.RemoteShellPath, "-c", request.GetScript())
				command.Env = environment
				command.Stdin = bytes.NewReader(request.GetStdin())
				output, err := command.CombinedOutput()
				if tc.diagnostic != "" && !strings.Contains(string(output), tc.diagnostic) {
					t.Errorf("Edit diagnostic = %q, want %q", output, tc.diagnostic)
				}
				response := &sandboxv1.ExecResponse{Reason: sandboxv1.Reason_REASON_COMPLETED, Stdout: output}
				if exit, ok := err.(*exec.ExitError); ok {
					response.ExitCode = int32(exit.ExitCode())
				} else if err != nil {
					return nil, err
				}
				return response, nil
			}}
			ctx, cancel := context.WithTimeout(t.Context(), replayTestDeadline)
			defer cancel()
			err = ReplayCalls(ctx, replayTestDeadline, replayEndpoint(t, server), plan)
			success := tc.after != ""
			if (err == nil) != success || calls.Load() != first {
				t.Errorf("replay error = %v, want success %t; Exec calls = %d", err, success, calls.Load())
			}
			want := tc.before
			if success {
				want = tc.after
			}
			body, err := os.ReadFile(target)
			if err != nil || string(body) != want {
				t.Fatalf("file = %q, want %q: %v", body, want, err)
			}
			info, err := os.Stat(target)
			if err != nil || info.Mode().Perm() != mode || os.SameFile(initial, info) == success {
				t.Fatalf("file mode or inode does not match atomic publication: %v, %v", info, err)
			}
			entries, err := os.ReadDir(dir)
			wantEntries := first
			if tc.link == "target" || tc.link == "hard" {
				wantEntries++
			}
			if err != nil || len(entries) != wantEntries {
				t.Fatalf("unexpected staging files: %v, %v", entries, err)
			}
		})
	}
}

func TestLoadHarborExecCompletion(t *testing.T) {
	const nonzeroExit = 7
	source := harborExecSource(t)
	rewriteReplayRecord(t, source, func(fields map[string]any) {
		fields["status"] = "failed"
		fields["harbor_output"] = ""
	})
	if _, err := LoadReplaySource(source, replayTask, replayBenchmark, replayRevisions); err == nil {
		t.Fatal("accepted an incomplete source command with zero exit and empty output")
	}
	rewriteReplayRecord(t, source, func(fields map[string]any) {
		fields["status"] = "completed"
		fields["exit_code"] = nonzeroExit
	})
	plan, err := LoadReplaySource(source, replayTask, replayBenchmark, replayRevisions)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Calls[0].ExitCode == nil || *plan.Calls[0].ExitCode != nonzeroExit {
		t.Fatal("lost the nonzero exit of a completed command")
	}
}

func TestHarborV1PreflightRequiresReconversion(t *testing.T) {
	at, err := time.Parse(time.RFC3339Nano, replaySourceTime)
	if err != nil {
		t.Fatal(err)
	}
	source := writeReplaySource(t, nil, at, core.Evaluation{Status: core.StatusNotRun})
	updateReplayMetadata(t, source, "origin_type", replay.OriginHarbor)
	for _, path := range []string{source, filepath.Dir(source)} {
		for _, check := range []bool{true, false} {
			selection, err := PreflightReplaySourceWithResponseCheck(t.Context(), path, []core.Task{replayTask}, replayBenchmark, replayRevisions, nil, check)
			if selection != nil || err == nil || !strings.Contains(err.Error(), "reconvert from the original ATIF trajectory") {
				t.Errorf("%s (response_check=%t): selected = %t, error = %v", path, check, selection != nil, err)
			}
		}
	}
}

func TestATIFPreflightRejectsLegacyHarborCalls(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		change     func(map[string]any)
	}{
		{"old output flag", "legacy evidence", func(fields map[string]any) { fields["harbor_truncated"] = false }},
		{"implicit completion", "did not complete", func(fields map[string]any) {
			delete(fields, "status")
			fields["harbor_tool_error"] = false
		}},
		{"add-file evidence", "unsupported operation", func(fields map[string]any) {
			const body = "fixture\n"
			digest := sha256.Sum256([]byte(body))
			fields["operation_class"], fields["harbor_patch"] = kindFileWrite, "add"
			fields["path"], fields["stdin"], fields["stdin_bytes"] = "/app/file", body, len(body)
			fields["sha256"] = hex.EncodeToString(digest[:])
			delete(fields, "harbor_output")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := harborExecSource(t)
			rewriteReplayRecord(t, source, tc.change)
			selection, err := PreflightReplaySource(t.Context(), source, []core.Task{replayTask}, replayBenchmark, replayRevisions, nil)
			if selection != nil || err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("selected = %t, error = %v, want %q", selection != nil, err, tc.want)
			}
		})
	}
}

func TestHarborATIFConverterPreflight(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Harbor converter publication requires Linux")
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is not available")
	}
	const fixture = `
from pathlib import Path
import json
import sys
from test_convert_harbor import (
    CODEX_AGENT, FIRST_STEP_ID, FOREGROUND_PAIR_AGENT_VERSION, LATER, LOCAL_POLL, LOCAL_SHELL,
    NONZERO, READ_FIRST_LINE, READ_OFFSET, READ_PATH,
    START, TERMINAL_DISPLAY,
    UPDATE_AGENT_VERSION, UPDATE_WRAPPERS,
    atif_add_step, atif_alternate_update_step, atif_bash, atif_bash_result,
    atif_edit, atif_edit_indent, atif_edit_success, atif_refusal, atif_read, atif_read_gap, atif_read_result,
    atif_extra_plan_before_shell_step, atif_final_shell_plan_step, atif_foreground_pair, atif_plan_before_shell_step,
    atif_plan_before_shell_eof_step, atif_step, atif_terminal_step, atif_update_step, atif_wrapper_step,
    codex_prelude,
    write_atif_run_result, write_atif_trial,
)

job = Path(sys.argv[1])
if sys.argv[2] == "checked":
    trial = write_atif_trial(job, [atif_step([atif_edit("refused")], [atif_refusal("refused")])])
elif sys.argv[2] == "edit":
    request = dict(file_path="/app/edit.txt", old_string="before", new_string="after", replace_all=False)
    first_line = 1
    marker = r"\ No newline at end of file"
    patch = [dict(oldStart=first_line, newStart=first_line, oldLines=first_line, newLines=first_line,
                  lines=["-before", marker, "+after", marker])]
    call, result = atif_edit_success("edit", request, patch)
    trial = write_atif_trial(job, [atif_step([call], [result], timestamp=START)])
elif sys.argv[2] in ("indent-edit", "indent-edit-unchecked"):
    call, result = atif_edit_indent("indent-edit")
    trial = write_atif_trial(job, [atif_step([call], [result], timestamp=START)])
elif sys.argv[2] == "empty-old":
    request = dict(file_path="/app/edit.txt", old_string="", new_string="first  \n\ncafé\n", replace_all=False)
    first_line = 1
    patch = [dict(oldStart=first_line, newStart=first_line, oldLines=0,
                  newLines=request["new_string"].count("\n"), lines=["+first  ", "+", "+café"])]
    call, result = atif_edit_success("edit", request, patch)
    result["extra"]["tool_result_metadata"]["tool_use_result"]["originalFile"] = ""
    trial = write_atif_trial(job, [atif_step([call], [result], timestamp=START)])
elif sys.argv[2] == "add":
    patch = "*** Begin Patch\n*** Add File: /app/add.txt\n+café\n+\n*** End Patch"
    trial = write_atif_trial(job, [atif_add_step("add", patch)])
elif sys.argv[2] == "update":
    patch = "*** Begin Patch\n*** Update File: /app/update.txt\n@@\n café  \n-old\n+new\n*** End Patch"
    steps = [atif_update_step("update", patch)]
    for name, wrapper in UPDATE_WRAPPERS.items():
        step = atif_alternate_update_step(name, wrapper.format(json.dumps(patch)))
        step.update(timestamp=LATER, step_id=len(steps) + FIRST_STEP_ID)
        steps.append(step)
    trial = write_atif_trial(job, steps, agent_name=CODEX_AGENT, agent_version=UPDATE_AGENT_VERSION)
elif sys.argv[2] == "two-chunk-update":
    patch = ("*** Begin Patch\n*** Update File: /app/update.txt\n@@\n-old\n+new\n+more\n"
             "@@\n-tail\n+end\n*** End Patch")
    trial = write_atif_trial(job, [atif_update_step("two-chunks", patch)], agent_name=CODEX_AGENT,
                             agent_version=UPDATE_AGENT_VERSION)
elif sys.argv[2] == "wrapper":
    trial = write_atif_trial(job, [
        atif_wrapper_step("no-wait", sys.argv[3], "output"),
        dict(atif_wrapper_step("wait", sys.argv[4], "first"), timestamp=LATER),
    ])
    path = trial / "result.json"
    result = json.loads(path.read_bytes())
    del result["verifier_result"]
    path.write_text(json.dumps(result), encoding="utf-8")
elif sys.argv[2] in ("foreground-plain", "foreground-plain-no-prelude"):
    first = atif_terminal_step("plain", sys.argv[3], "")
    next_step = dict(atif_terminal_step("next", sys.argv[3], "historical text"),
                     timestamp=LATER, step_id=FIRST_STEP_ID + 1)
    prefix = codex_prelude() if sys.argv[2] == "foreground-plain" else []
    trial = write_atif_trial(job, prefix + [first, next_step], agent_name=CODEX_AGENT)
    path = trial / "result.json"
    result = json.loads(path.read_bytes())
    del result["verifier_result"]
    path.write_text(json.dumps(result), encoding="utf-8")
elif sys.argv[2] in ("terminal-wrapper", "terminal-wrapper-tty-false"):
    display = json.dumps(dict(TERMINAL_DISPLAY, exit_code=NONZERO, output="historical\0display"))
    trial = write_atif_trial(job, [atif_terminal_step("terminal", sys.argv[5], display)], agent_name=CODEX_AGENT)
elif sys.argv[2] == "final-shell-plan":
    prior = atif_step([atif_bash("prior")], [atif_bash_result("prior")], timestamp=START)
    tail = dict(source="agent", timestamp=LATER, message="Sample finished.")
    trial = write_atif_trial(job, [prior, atif_final_shell_plan_step(), tail], agent_name=CODEX_AGENT)
elif sys.argv[2] == "plan-before-shell":
    plain = atif_plan_before_shell_step("plain", "before")
    eof = dict(atif_plan_before_shell_eof_step("eof"), timestamp=LATER, step_id=plain["step_id"] + 1)
    typed = atif_plan_before_shell_step("terminal", "terminal")
    typed.update(timestamp=LATER, step_id=eof["step_id"] + 1)
    direct, _ = atif_extra_plan_before_shell_step("direct", "direct")
    direct.update(timestamp=LATER, step_id=typed["step_id"] + 1)
    trial = write_atif_trial(job, [plain, eof, typed, direct], agent_name=CODEX_AGENT,
                             agent_version=FOREGROUND_PAIR_AGENT_VERSION)
elif sys.argv[2] == "foreground-pair":
    producer, observer = atif_foreground_pair(producer_source=sys.argv[5])
    following = atif_terminal_step("next", sys.argv[5], json.dumps(TERMINAL_DISPLAY))
    following.update(timestamp=LATER, step_id=observer["step_id"] + 1)
    trial = write_atif_trial(job, [producer, observer, following], agent_name=CODEX_AGENT,
                             agent_version=FOREGROUND_PAIR_AGENT_VERSION)
elif sys.argv[2] == "local-observer":
    local = atif_terminal_step("local", LOCAL_SHELL + LOCAL_POLL, "")
    following = atif_terminal_step("next", sys.argv[5], json.dumps(TERMINAL_DISPLAY))
    following.update(timestamp=LATER, step_id=FIRST_STEP_ID + 1)
    trial = write_atif_trial(job, [local, following], agent_name=CODEX_AGENT,
                             agent_version=FOREGROUND_PAIR_AGENT_VERSION)
elif sys.argv[2] == "reads":
    calls, results = [], []
    for name in ("whole", "image", "pdf", "file_unchanged", "partial"):
        calls.append(dict(tool_call_id=name, function_name="Read", arguments=dict(file_path=READ_PATH)))
        if name != "whole":
            results.append(atif_read_gap(name, name))
    calls.append(atif_read("bounded"))
    calls.append(dict(tool_call_id="eof", function_name="Read", arguments=dict(file_path=READ_PATH, offset=READ_OFFSET)))
    eof = atif_read_result("eof", limit=READ_FIRST_LINE)
    eof["extra"]["tool_result_metadata"]["tool_use_result"]["file"]["totalLines"] = READ_OFFSET
    results.append(eof)
    trial = write_atif_trial(job, [atif_step(calls, results, timestamp=START)])
elif sys.argv[2] == "final-bash":
    trial = write_atif_trial(job, [atif_step([atif_bash("final")], [], timestamp=START)])
else:
    trial = write_atif_trial(job, [
        atif_step([atif_bash("first"), atif_bash("second"), atif_read("read")],
                  [atif_bash_result("second", error=True), atif_read_result("read"), atif_bash_result("first")],
                  timestamp=START),
    ])
write_atif_run_result(job, trial)
`
	const occurrence = "task__example"
	const phaseEnd = "2026-11-05T12:00:04Z"
	const stepTarget = "2026-11-05T12:00:01.123456789Z"
	const script = "  printf '%s\\n' 'héllo' \n"
	const captured = "  héllo\r\n\n"
	const reportedExit = 7
	const readPath, readFirst, readLimit = "/app/example.txt", 75, 25
	const noWait = " \tconst r = await tools.exec_command({cmd:\"printf 'café<&'\",workdir:\"/app\",login:false});\r\ntext(r.output);\n"
	const wait = `const r = await tools.exec_command({cmd:"printf 'hello'",workdir:"/app/",login:true});
text(r.output);
if (r.session_id) text((await tools.write_stdin({session_id:r.session_id, chars:""})).output);
`
	const terminalOptions = `const r = await tools.exec_command({cmd:"printf 'café<&'","workdir":"/app","yield_time_ms":250,"max_output_tokens":1000`
	const terminalEnd = `});
text(JSON.stringify(r));
`
	const terminal = terminalOptions + terminalEnd
	const terminalTTYFalse = terminalOptions + `,"tty":false` + terminalEnd
	const projectedTerminal = `const r = await tools.exec_command({cmd:"  printf '%s\\n' 'h\u00e9llo' \n",workdir:"/app",yield_time_ms:1000,max_output_tokens:200});
text(JSON.stringify(r));
`
	wantIDs := []string{"first", "second"}
	for _, mode := range []string{"--harbor-trial", "--harbor-run"} {
		for _, scenario := range []string{"checked", "edit", "indent-edit", "indent-edit-unchecked", "empty-old", "add", "update", "two-chunk-update", "wrapper", "terminal-wrapper", "terminal-wrapper-tty-false", "final-shell-plan", "plan-before-shell", "foreground-plain", "foreground-pair", "local-observer", "unchecked", "reads", "final-bash"} {
			t.Run(fmt.Sprintf("%s/%s", mode, scenario), func(t *testing.T) {
				dir := t.TempDir()
				job, source := filepath.Join(dir, "job"), filepath.Join(dir, "source")
				check := scenario == "checked" || scenario == "edit" || scenario == "indent-edit"
				run := func(args ...string) {
					t.Helper()
					command := exec.CommandContext(t.Context(), python, args...)
					command.Dir = "../../../scripts"
					if output, err := command.CombinedOutput(); err != nil {
						t.Fatalf("python %q: %v\n%s", args, err, output)
					}
				}
				terminalSource := terminal
				if scenario == "terminal-wrapper-tty-false" {
					terminalSource = terminalTTYFalse
				}
				run("-B", "-c", fixture, job, scenario, noWait, wait, terminalSource)
				input := job
				if mode == "--harbor-trial" {
					input = filepath.Join(job, occurrence)
				}
				args := []string{"convert_harbor.py", mode, input, "--output-dir", source}
				if !check {
					args = append(args, "--drop-response-check")
				}
				run(args...)
				for _, path := range []string{source, filepath.Join(source, occurrence)} {
					if !check {
						selection, err := PreflightReplaySource(t.Context(), path, []core.Task{replayTask}, replayBenchmark, replayRevisions, nil)
						if selection != nil || err == nil || !strings.Contains(err.Error(), "export response_check is false") {
							t.Fatalf("checked preflight of unchecked source: %v, %v", selection, err)
						}
					}
					selected, err := PreflightReplaySourceWithResponseCheck(t.Context(), path, []core.Task{replayTask}, replayBenchmark, replayRevisions, nil, check)
					const onlyOccurrence = 0
					if err != nil || len(selected.Occurrences) != onlyOccurrence+1 {
						t.Fatalf("preflight of %s: %v, %v", path, selected, err)
					}
					plan, err := selected.Load(t.Context(), onlyOccurrence)
					if err != nil {
						t.Fatal(err)
					}
					wantEvaluation := core.StatusSucceeded
					if scenario == "wrapper" || scenario == "foreground-plain" {
						wantEvaluation = core.StatusUnavailable
					}
					if plan.SourceRunID != replayRunID || plan.SourceTaskID != occurrence ||
						plan.OriginType != replay.OriginHarbor || plan.ATIF == nil ||
						plan.ATIF.PhaseEnd.Format(time.RFC3339Nano) != phaseEnd ||
						plan.SkipResponseCheck == check || plan.Evaluation.Status != wantEvaluation {
						t.Fatalf("wrong source binding, phase end, policy, or grade: %+v", plan)
					}
					if scenario == "final-bash" {
						const onlyCall = 1
						if len(plan.Calls) != onlyCall {
							t.Fatalf("converted Bash count = %d, want %d", len(plan.Calls), onlyCall)
						}
						call := plan.Calls[0]
						if call.Sequence != onlyCall || call.ToolCallID != "final" || call.Operation != "Exec" ||
							call.Script != script || call.Workdir != "/app" || call.Login || len(call.Body) != 0 ||
							call.StepTargetAt == nil || call.StepTargetAt.Format(time.RFC3339Nano) != stepTarget ||
							call.ExitCode != nil || call.HarborOutput != nil || call.HarborToolError != nil ||
							call.ResponseSHA256 != "" {
							t.Fatalf("converted final Bash changed: %+v", call)
						}
						continue
					}
					if scenario == "reads" {
						want := []replay.Call{
							{ToolCallID: "whole", Operation: "ReadFile"},
							{ToolCallID: "image", Operation: "ReadFile"},
							{ToolCallID: "pdf", Operation: "ReadFile"},
							{ToolCallID: "file_unchanged", Operation: "ReadFile"},
							{ToolCallID: "partial", Operation: "ReadFile"},
							{ToolCallID: "bounded", Operation: "ReadLines", FirstLine: readFirst, MaxLines: readLimit},
							{ToolCallID: "eof", Operation: "ReadLines", FirstLine: readFirst, MaxLines: math.MaxInt64},
						}
						if len(plan.Calls) != len(want) {
							t.Fatalf("converted Reads = %d, want %d", len(plan.Calls), len(want))
						}
						for i, call := range plan.Calls {
							if call.ToolCallID != want[i].ToolCallID || call.Operation != want[i].Operation ||
								call.Path != readPath || call.MaxBytes != 0 || call.FirstLine != want[i].FirstLine ||
								call.MaxLines != want[i].MaxLines || call.MaxLineBytes != 0 ||
								call.HarborOutput != nil || call.ResponseSHA256 != "" || call.ExitCode != nil {
								t.Fatalf("converted Read %d changed: %+v", i, call)
							}
						}
						if path == source {
							plan.Calls = plan.Calls[len(plan.Calls)-1:]
							checkLiveReadEOF(t, plan)
						}
						continue
					}
					if scenario == "edit" {
						const onlyCall = 1
						if len(plan.Calls) != onlyCall {
							t.Fatalf("converted Edit count = %d, want %d", len(plan.Calls), onlyCall)
						}
						call := plan.Calls[0]
						if call.Operation != "Edit" || call.Path != "/app/edit.txt" || call.Edit == nil ||
							call.Edit.OldString != "before" || call.Edit.NewString != "after" || call.Edit.ReplaceAll ||
							len(call.Edit.Hunks) != onlyCall || call.Edit.Hunks[0].Before != "before" || call.Edit.Hunks[0].After != "after" {
							t.Fatalf("converted Edit changed: %+v", call)
						}
						continue
					}
					if scenario == "indent-edit" || scenario == "indent-edit-unchecked" {
						const onlyCall = 1
						const hunkLine = 3 // The hunk follows the header and the menu row.
						const requestPrefix = "\tmenu:\n"
						want := replay.EditHunk{OldStart: hunkLine, NewStart: hunkLine,
							Before: "\t\told café\tlabel  \n\tkeep\n", After: "\t\tnew café\tlabel  \n\n\tmore\n\tkeep\n"}
						if len(plan.Calls) != onlyCall {
							t.Fatalf("converted Edit count = %d, want %d", len(plan.Calls), onlyCall)
						}
						call := plan.Calls[0]
						if call.Operation != "Edit" || call.Path != readPath || call.ToolCallID != "indent-edit" ||
							call.Edit == nil || call.Edit.OldString != requestPrefix+want.Before ||
							call.Edit.NewString != requestPrefix+want.After || call.Edit.ReplaceAll ||
							len(call.Edit.Hunks) != onlyCall || call.Edit.Hunks[0] != want {
							t.Fatalf("converted indentation Edit changed: %+v", call)
						}
						continue
					}
					if scenario == "add" {
						const onlyCall = 1
						if len(plan.Calls) != onlyCall {
							t.Fatalf("converted Add File count = %d, want %d", len(plan.Calls), onlyCall)
						}
						call := plan.Calls[0]
						if call.Operation != "AddFile" || call.Path != "/app/add.txt" || string(call.Body) != "café\n\n" ||
							call.ExitCode != nil || call.HarborOutput != nil {
							t.Fatalf("converted Add File changed: %+v", call)
						}
						continue
					}
					if scenario == "two-chunk-update" {
						const onlyCall = 1
						if len(plan.Calls) != onlyCall {
							t.Fatalf("converted two-chunk Update File count = %d, want %d", len(plan.Calls), onlyCall)
						}
						call := plan.Calls[0]
						wantSecond := replay.UpdateChunk{Before: "tail\n", After: "end\n"}
						if call.Operation != "UpdateFile" || call.Path != "/app/update.txt" ||
							call.ToolCallID != "two-chunks" || call.Sequence != onlyCall || call.Script != "" ||
							call.Update == nil || call.Update.Before != "old\n" || call.Update.After != "new\nmore\n" ||
							call.Update.Second == nil || *call.Update.Second != wantSecond {
							t.Fatalf("converted two-chunk Update File changed: %+v", call)
						}
						continue
					}
					if scenario == "update" {
						wantIDs := []string{"update", "bound", "same-line", "next-line", "no-final-lf", "inline"}
						if len(plan.Calls) != len(wantIDs) {
							t.Fatalf("converted Update File count = %d, want %d", len(plan.Calls), len(wantIDs))
						}
						const firstSequence = 1
						const laterTarget = "2026-11-05T12:00:03Z"
						want := replay.UpdateChunk{Before: "café  \nold\n", After: "café  \nnew\n"}
						for i, call := range plan.Calls {
							target := laterTarget
							if call.ToolCallID == "update" {
								target = stepTarget
							}
							if call.Operation != "UpdateFile" || call.Path != "/app/update.txt" ||
								call.ToolCallID != wantIDs[i] || call.Sequence != uint64(i)+firstSequence ||
								call.StepTargetAt == nil || call.StepTargetAt.Format(time.RFC3339Nano) != target ||
								call.Update == nil || *call.Update != want || call.ExitCode != nil || call.HarborOutput != nil {
								t.Fatalf("converted Update File changed: %+v", call)
							}
						}
						continue
					}
					if scenario == "empty-old" {
						const onlyCall = 1
						if len(plan.Calls) != onlyCall {
							t.Fatalf("converted WriteFile count = %d, want %d", len(plan.Calls), onlyCall)
						}
						call := plan.Calls[0]
						if call.Operation != "WriteFile" || call.Path != "/app/edit.txt" || string(call.Body) != "first  \n\ncafé\n" ||
							call.Edit != nil || call.ResponseSHA256 != "" || call.ResponseBytes != 0 || call.ResponseCode != "" {
							t.Fatalf("converted WriteFile changed: %+v", call)
						}
						continue
					}
					if scenario == "final-shell-plan" {
						const priorSequence, shellSequence = 1, 2
						const shellTarget = "2026-11-05T12:00:02.234567891Z"
						if !plan.HasWrapper() || len(plan.Calls) != shellSequence || plan.ATIF.SourceAt == nil ||
							plan.ATIF.SourceAt.Format(time.RFC3339Nano) != stepTarget {
							t.Fatalf("wrong final shell plan: %+v", plan)
						}
						prior, shell := plan.Calls[0], plan.Calls[1]
						if prior.Sequence != priorSequence || prior.ToolCallID != "prior" || prior.Operation != "Exec" ||
							prior.Script != script || prior.StepTargetAt == nil || prior.StepTargetAt.Format(time.RFC3339Nano) != stepTarget {
							t.Fatalf("preceding call changed: %+v", prior)
						}
						want := replay.Wrapper{Script: projectedTerminal, Workdir: "/app"}
						if shell.Sequence != shellSequence || shell.ToolCallID != "final-shell" ||
							shell.Operation != replay.WrapperOperation || shell.Wrapper == nil || *shell.Wrapper != want ||
							shell.StepTargetAt == nil || shell.StepTargetAt.Format(time.RFC3339Nano) != shellTarget ||
							shell.ExitCode != nil || shell.HarborOutput != nil || shell.HarborToolError != nil || shell.ResponseSHA256 != "" {
							t.Fatalf("projected shell changed: %+v", shell)
						}
						if _, err := codexreplay.Input(shell.Wrapper, codexreplay.MaxTimeoutMS, false); err != nil {
							t.Fatal(err)
						}
						continue
					}
					if scenario == "foreground-plain" {
						const laterTarget = "2026-11-05T12:00:03Z"
						wantTargets := []string{stepTarget, laterTarget}
						wantIDs := []string{"plain", "next"}
						if !plan.HasWrapper() || len(plan.Calls) != len(wantIDs) {
							t.Fatalf("wrong plain foreground plan: %+v", plan)
						}
						for index, call := range plan.Calls {
							if !call.Foreground || call.CoveredObserver != nil || call.ExitCode != nil || call.HarborOutput != nil ||
								call.ToolCallID != wantIDs[index] || call.Wrapper == nil || call.Wrapper.Script != noWait ||
								call.StepTargetAt == nil || call.StepTargetAt.Format(time.RFC3339Nano) != wantTargets[index] {
								t.Fatalf("wrong plain foreground call: %+v", call)
							}
						}
					}
					if scenario == "foreground-pair" {
						const producerSequence, nextSequence = 1, 2
						const observerTarget, nextTarget = "2026-11-05T12:00:02Z", "2026-11-05T12:00:03Z"
						if !plan.HasWrapper() || len(plan.Calls) != nextSequence {
							t.Fatalf("wrong foreground wrapper plan: %+v", plan)
						}
						pair, next := plan.Calls[0], plan.Calls[1]
						observer := pair.CoveredObserver
						if pair.Operation != replay.WrapperOperation || pair.Wrapper == nil || pair.Wrapper.Script != terminal ||
							pair.Sequence != producerSequence || pair.ToolCallID != "pair-producer" ||
							pair.StepTargetAt == nil || pair.StepTargetAt.Format(time.RFC3339Nano) != stepTarget ||
							pair.ExitCode != nil || !pair.Foreground || observer == nil || observer.ToolCallID != "pair-observer" ||
							observer.StepTargetAt.Format(time.RFC3339Nano) != observerTarget ||
							next.Sequence != nextSequence || next.ToolCallID != "next" || next.CoveredObserver != nil ||
							next.StepTargetAt == nil || next.StepTargetAt.Format(time.RFC3339Nano) != nextTarget {
							t.Fatalf("converted foreground wrapper or following target changed: %+v", plan.Calls)
						}
						continue
					}
					const projected = `const r = await tools.exec_command({cmd:"  printf '%s\\n' 'h\u00e9llo' \n","workdir":"/app","yield_time_ms":1000,"max_output_tokens":200});
text(r.output);
`
					if scenario == "local-observer" {
						const localIndex, nextIndex = 0, 1
						const nextTarget = "2026-11-05T12:00:03Z"
						if len(plan.Calls) != nextIndex+1 {
							t.Fatalf("wrong local observer replay plan: %+v", plan)
						}
						local, next := plan.Calls[localIndex], plan.Calls[nextIndex]
						if local.Operation != replay.WrapperOperation || !local.Foreground ||
							local.Wrapper == nil || local.Wrapper.Script != projected || local.ToolCallID != "local" ||
							local.CoveredObserver != nil || local.ExitCode != nil || local.HarborOutput != nil ||
							local.StepTargetAt == nil || local.StepTargetAt.Format(time.RFC3339Nano) != stepTarget ||
							next.ToolCallID != "next" || next.StepTargetAt == nil ||
							next.StepTargetAt.Format(time.RFC3339Nano) != nextTarget {
							t.Fatalf("converted local shell or next target changed: %+v", plan.Calls)
						}
						if _, err := codexreplay.Input(local.Wrapper, codexreplay.MaxTimeoutMS, local.Foreground); err != nil {
							t.Fatal(err)
						}
						continue
					}
					if scenario == "plan-before-shell" {
						const laterTarget = "2026-11-05T12:00:03Z"
						const projectedPlain = `const r = await tools.exec_command({cmd:"  printf '%s\\n' 'h\u00e9llo' \n",workdir:"/app",yield_time_ms:1000,max_output_tokens:200});
text(r.output);
`
						wantIDs := []string{"plain", "eof", "terminal", "direct"}
						wantTargets := []string{stepTarget, laterTarget, laterTarget, laterTarget}
						wantScripts := []string{projectedPlain, projected, projectedTerminal, projectedTerminal}
						if !plan.HasWrapper() || len(plan.Calls) != len(wantIDs) {
							t.Fatalf("wrong plan before shell replay plan: %+v", plan)
						}
						for index, call := range plan.Calls {
							foreground := wantIDs[index] == "plain" || wantIDs[index] == "eof"
							if call.Foreground != foreground || call.CoveredObserver != nil ||
								call.ExitCode != nil || call.HarborOutput != nil ||
								call.Operation != replay.WrapperOperation || call.ToolCallID != wantIDs[index] ||
								call.Wrapper == nil || call.Wrapper.Script != wantScripts[index] ||
								call.StepTargetAt == nil || call.StepTargetAt.Format(time.RFC3339Nano) != wantTargets[index] {
								t.Fatalf("wrong projected shell call: %+v", call)
							}
							if _, err := codexreplay.Input(call.Wrapper, codexreplay.MaxTimeoutMS, call.Foreground); err != nil {
								t.Fatal(err)
							}
						}
						continue
					}
					if scenario == "terminal-wrapper" || scenario == "terminal-wrapper-tty-false" {
						const onlyCall = 1
						if !plan.HasWrapper() || len(plan.Calls) != onlyCall {
							t.Fatalf("wrong terminal wrapper plan: %+v", plan)
						}
						call := plan.Calls[0]
						want := replay.Wrapper{Script: terminalSource, Workdir: "/app"}
						if call.Operation != replay.WrapperOperation || call.Wrapper == nil || *call.Wrapper != want ||
							call.Sequence != onlyCall || call.ToolCallID != "terminal" || call.StepTargetAt == nil ||
							call.StepTargetAt.Format(time.RFC3339Nano) != stepTarget ||
							call.ExitCode != nil || call.HarborOutput != nil || call.HarborToolError != nil || call.ResponseSHA256 != "" {
							t.Fatalf("converted terminal wrapper changed: %+v", call)
						}
						if _, err := codexreplay.Input(call.Wrapper, codexreplay.MaxTimeoutMS, false); err != nil {
							t.Fatal(err)
						}
						continue
					}
					if scenario == "wrapper" {
						const laterTarget = "2026-11-05T12:00:03Z"
						wantIDs := []string{"no-wait", "wait"}
						wantTargets := []string{stepTarget, laterTarget}
						want := []replay.Wrapper{
							{Script: noWait, Workdir: "/app"},
							{Script: wait, Login: true, Workdir: "/app/"},
						}
						if !plan.HasWrapper() || len(plan.Calls) != len(want) ||
							plan.ATIF.SourceAt == nil || plan.ATIF.SourceAt.Format(time.RFC3339Nano) != stepTarget {
							t.Fatalf("wrong wrapper plan: %+v", plan)
						}
						for i, call := range plan.Calls {
							if call.Operation != replay.WrapperOperation || call.Wrapper == nil || *call.Wrapper != want[i] ||
								call.ToolCallID != wantIDs[i] || call.StepTargetAt == nil ||
								call.StepTargetAt.Format(time.RFC3339Nano) != wantTargets[i] ||
								call.Foreground || call.ExitCode != nil || call.HarborOutput != nil || call.HarborToolError != nil {
								t.Fatalf("converted wrapper %d changed: %+v", i, call)
							}
							if _, err := codexreplay.Input(call.Wrapper, codexreplay.MaxTimeoutMS, false); err != nil {
								t.Fatal(err)
							}
						}
					}
					if scenario == "wrapper" || scenario == "foreground-plain" {
						if path == source {
							encoded, err := replay.EncodePlan(plan, replay.MaxPlanBytes)
							if err != nil {
								t.Fatal(err)
							}
							if scenario == "foreground-plain" {
								noPreludeJob, noPreludeSource := filepath.Join(dir, "no-prelude-job"), filepath.Join(dir, "no-prelude-source")
								run("-B", "-c", fixture, noPreludeJob, "foreground-plain-no-prelude", noWait)
								noPreludeInput := noPreludeJob
								if mode == "--harbor-trial" {
									noPreludeInput = filepath.Join(noPreludeJob, occurrence)
								}
								run("convert_harbor.py", mode, noPreludeInput, "--output-dir", noPreludeSource, "--drop-response-check")
								withoutPrelude, err := PreflightReplaySourceWithResponseCheck(t.Context(), noPreludeSource,
									[]core.Task{replayTask}, replayBenchmark, replayRevisions, nil, false)
								if err != nil {
									t.Fatal(err)
								}
								noPreludePlan, err := withoutPrelude.Load(t.Context(), onlyOccurrence)
								if err != nil {
									t.Fatal(err)
								}
								noPreludeEncoded, err := replay.EncodePlan(noPreludePlan, replay.MaxPlanBytes)
								if err != nil {
									t.Fatal(err)
								}
								if !bytes.Equal(encoded, noPreludeEncoded) {
									t.Fatal("Codex message prelude changed the replay plan")
								}
							}
							const boundedCLI = `import sys, convert_harbor as c; c.MAX_PLAN_BYTES = int(sys.argv.pop(1)); sys.exit(c.main())`
							for _, limit := range []int{len(encoded), len(encoded) - 1} {
								outputDir := filepath.Join(dir, fmt.Sprintf("bounded-%d", limit))
								command := exec.CommandContext(t.Context(), python, "-B", "-c", boundedCLI, fmt.Sprint(limit),
									mode, input, "--output-dir", outputDir, "--drop-response-check")
								command.Dir = "../../../scripts"
								output, err := command.CombinedOutput()
								if limit == len(encoded) {
									if err != nil {
										t.Fatalf("converter rejected the exact Go plan size: %v\n%s", err, output)
									}
								} else if err == nil || !strings.Contains(string(output), "plan exceeds ARIES size limit") {
									t.Fatalf("converter accepted or misdiagnosed an oversized plan: %v\n%s", err, output)
								}
							}
						}
						continue
					}
					if scenario == "checked" {
						if len(plan.Calls) != 0 || !plan.StartedAt.IsZero() || plan.ATIF.SourceAt != nil {
							t.Fatalf("checked refusal-only source has a call or a clock: %+v", plan)
						}
						continue
					}
					if len(plan.Calls) != len(wantIDs)+1 {
						t.Fatalf("call count = %d, want %d", len(plan.Calls), len(wantIDs)+1)
					}
					for index, call := range plan.Calls[:len(wantIDs)] {
						if call.ToolCallID != wantIDs[index] || call.Operation != "Exec" || call.Script != script ||
							call.Login || call.Workdir != "/app" || len(call.Body) != 0 {
							t.Fatalf("request %d changed: %+v", index, call)
						}
					}
					read := plan.Calls[len(wantIDs)]
					if read.ToolCallID != "read" || read.Operation != "ReadLines" || read.Path != readPath ||
						read.FirstLine != readFirst || read.MaxLines != readLimit || read.MaxLineBytes != 0 ||
						read.StepTargetAt != nil || read.HarborOutput != nil || read.ResponseSHA256 != "" {
						t.Fatalf("converted read window changed: %+v", read)
					}
					first, second := plan.Calls[0], plan.Calls[1]
					if first.StepTargetAt == nil || first.StepTargetAt.Format(time.RFC3339Nano) != stepTarget ||
						second.StepTargetAt != nil || first.ExitCode != nil || first.HarborOutput == nil ||
						*first.HarborOutput != captured || second.ExitCode == nil || *second.ExitCode != reportedExit ||
						second.HarborOutput != nil {
						t.Fatal("step timing or observed response fields changed")
					}
				}
			})
		}
	}
}

func checkLiveReadEOF(t *testing.T, plan replay.Plan) {
	t.Helper()
	const historical = "recorded line\n"
	const want = historical + "additional line\nunterminated tail"
	call := plan.Calls[0]
	live := strings.Repeat("earlier line\n", int(call.FirstLine)-1) + want
	var called atomic.Bool
	client := replayEndpoint(t, &replayServer{
		readLines: func(req *sandboxv1.ReadLinesRequest, stream grpc.ServerStreamingServer[sandboxv1.ReadLinesResponse]) error {
			called.Store(true)
			var body bytes.Buffer
			summary, err := readLines(strings.NewReader(live), &body, req.GetFirstLine(), req.GetMaxLines(), req.GetMaxLineBytes())
			if err != nil {
				return err
			}
			if req.GetPath() != call.Path || body.String() != want || summary.GetMore() {
				t.Errorf("ReadLines did not read to live EOF: request = %v, body = %q, summary = %v", req, body.String(), summary)
			}
			if err := stream.Send(&sandboxv1.ReadLinesResponse{Part: &sandboxv1.ReadLinesResponse_Chunk{Chunk: body.Bytes()}}); err != nil {
				return err
			}
			summary.Size = int64(len(live))
			return stream.Send(&sandboxv1.ReadLinesResponse{Part: &sandboxv1.ReadLinesResponse_Summary{Summary: summary}})
		},
	})
	ctx, cancel := context.WithTimeout(t.Context(), replayTestDeadline)
	defer cancel()
	if err := ReplayCalls(ctx, replayTestDeadline, client, plan); err != nil || !called.Load() {
		t.Fatalf("replayed ReadLines: called = %t, error = %v", called.Load(), err)
	}
}

func TestATIFPreflightChecksExportPolicyAndEvidence(t *testing.T) {
	tests := []struct {
		name          string
		policy        any
		profileChecks bool
		dropOutput    bool
		wantError     string
	}{
		{name: "checked export", policy: true, profileChecks: true},
		{name: "missing policy", wantError: "response_check"},
		{name: "null policy", policy: json.RawMessage("null"), wantError: "response_check"},
		{name: "unchecked with checks enabled", policy: false, profileChecks: true, wantError: "response_check"},
		{name: "unchecked with checks disabled", policy: false, dropOutput: true},
		{name: "claimed checked but missing evidence", policy: true, dropOutput: true, wantError: "comparison evidence"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			source := harborExecSource(t)
			updateReplayMetadata(t, source, "agent_started_at", replaySourceTime)
			updateReplayMetadata(t, source, "response_check", tc.policy)
			if tc.dropOutput {
				deleteReplayRecordField(t, source, "harbor_output")
			}
			selection, err := PreflightReplaySourceWithResponseCheck(t.Context(), source, []core.Task{replayTask}, replayBenchmark, replayRevisions, nil, tc.profileChecks)
			if tc.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantError) || selection != nil {
					t.Fatalf("preflight selection = %v, error = %v, want %q", selection != nil, err, tc.wantError)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			const onlyOccurrence = 0
			if _, err := selection.Load(t.Context(), onlyOccurrence); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestATIFPreflightRequiresToolCallID(t *testing.T) {
	for name, value := range map[string]any{"missing": nil, "null": json.RawMessage("null"), "empty": ""} {
		t.Run(name, func(t *testing.T) {
			source := harborExecSource(t)
			rewriteReplayRecord(t, source, func(fields map[string]any) {
				delete(fields, "tool_call_id")
				if value != nil {
					fields["tool_call_id"] = value
				}
			})
			selection, err := PreflightReplaySource(t.Context(), source, []core.Task{replayTask}, replayBenchmark, replayRevisions, nil)
			if selection != nil || err == nil || !strings.Contains(err.Error(), "tool_call_id") {
				t.Fatalf("invalid tool_call_id accepted or misdiagnosed: selected = %t, error = %v", selection != nil, err)
			}
		})
	}
}

func TestATIFPreflightMapsSelectedAnchorsWithoutSortingCalls(t *testing.T) {
	start, err := time.Parse(time.RFC3339Nano, replaySourceTime)
	if err != nil {
		t.Fatal(err)
	}
	const step = time.Second
	const phaseDuration = step + step + step
	phaseEnd := start.Add(phaseDuration)
	tests := []struct {
		id      string
		phase   *time.Time
		targets []*time.Time
	}{
		{id: "empty", phase: new(start.Add(-step))},
		{id: "timed", phase: new(start.Add(-step)), targets: []*time.Time{new(start.Add(step)), nil, new(start.Add(step)), new(start.Add(-step))}},
		{id: "fallback", phase: &start, targets: []*time.Time{nil}},
		{id: "unanchored", targets: []*time.Time{nil, new(start.Add(-step))}},
	}
	inputs := make([]replayOccurrenceFixture, 0, len(tests))
	for _, tc := range tests {
		inputs = append(inputs, replayOccurrenceFixture{id: tc.id, task: replayTask})
	}
	run := writeReplayRun(t, inputs, phaseEnd)
	template, err := os.ReadFile(filepath.Join(harborExecSource(t), "bridge", "tool-calls.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range tests {
		source := filepath.Join(run, tc.id)
		updateReplayMetadata(t, source, "schema_version", atifReplaySchema)
		updateReplayMetadata(t, source, "origin_type", replay.OriginHarbor)
		updateReplayMetadata(t, source, "response_check", true)
		if tc.phase != nil {
			updateReplayMetadata(t, source, "agent_started_at", tc.phase)
		}
		var calls bytes.Buffer
		const firstSequence = 1
		encoder := json.NewEncoder(&calls)
		for index, target := range tc.targets {
			var record map[string]any
			if err := json.Unmarshal(template, &record); err != nil {
				t.Fatal(err)
			}
			record["task_id"], record["sequence"] = tc.id, index+firstSequence
			record["tool_call_id"] = fmt.Sprintf("fixture-call-%d", index+firstSequence)
			delete(record, "step_target_at")
			if target != nil {
				record["step_target_at"] = target
			}
			if err := encoder.Encode(record); err != nil {
				t.Fatal(err)
			}
		}
		if calls.Len() != 0 {
			writeReplayRecordLine(t, source, bytes.TrimSuffix(calls.Bytes(), []byte("\n")))
		}
	}
	selection, err := PreflightReplaySource(t.Context(), run, []core.Task{replayTask}, replayBenchmark, replayRevisions, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !selection.StartedAt.Equal(start) {
		t.Fatalf("selected source origin = %v, want %v", selection.StartedAt, start)
	}
	for index, tc := range tests {
		plan, err := selection.Load(t.Context(), index)
		if err != nil {
			t.Fatal(err)
		}
		if plan.ATIF == nil || !plan.ATIF.PhaseEnd.Equal(phaseEnd) || len(plan.Calls) != len(tc.targets) {
			t.Fatalf("%s: wrong phase end or call count: %+v", tc.id, plan)
		}
		if len(tc.targets) == 0 {
			if plan.ATIF.SourceAt != nil {
				t.Fatal("zero-call occurrence has an origin")
			}
			continue
		}
		if plan.ATIF.SourceAt == nil || !plan.ATIF.SourceAt.Equal(start) {
			t.Fatalf("%s: wrong shared origin: %v", tc.id, plan.ATIF.SourceAt)
		}
		for i, target := range tc.targets {
			call := plan.Calls[i]
			const firstSequence = 1
			if call.Sequence != uint64(i+firstSequence) || (call.StepTargetAt == nil) != (target == nil) || target != nil && !call.StepTargetAt.Equal(*target) {
				t.Fatalf("%s: call %d lost JSONL order or optional target: %+v", tc.id, i, call)
			}
		}
	}
}

func TestReplayPreflightRejectsRemovedHarborRefusal(t *testing.T) {
	const duration = time.Second
	const finalWait = 2 * duration
	at, err := time.Parse(time.RFC3339Nano, replaySourceTime)
	if err != nil {
		t.Fatal(err)
	}
	for _, check := range []bool{true, false} {
		source := harborExecSource(t)
		rewriteReplayRecord(t, source, func(fields map[string]any) {
			for key := range fields {
				switch key {
				case "sequence", "run_id", "task_id", "sandbox_id", "tool_call_id":
				default:
					delete(fields, key)
				}
			}
			fields["operation_class"], fields["operation"], fields["rejection_reason"] = "source_rejection", "Edit", "file_not_read"
		})
		updateReplayMetadata(t, source, "harness_completed_at", at.Add(duration+finalWait))
		tasks := []core.Task{replayTask}
		selection, err := PreflightReplaySourceWithResponseCheck(t.Context(), source, tasks, replayBenchmark, replayRevisions, nil, check)
		if selection != nil || err == nil {
			t.Errorf("preflight admitted a removed refusal with response check %t: %v", check, err)
		}
	}
}

func TestLoadHarborRejectsAmbiguousCallFields(t *testing.T) {
	for _, tc := range []struct{ name, replace, with string }{
		{"conflicting exit", `"exit_code":0`, `"exit_code":7,"EXIT_CODE":0`},
		{"duplicate exit", `"exit_code":0`, `"exit_code":7,"exit_code":0`},
		{"alias only for binding", `"run_id":"source-run"`, `"RUN_ID":"source-run"`},
		{"conflicting binding", `"task_id":"task-001"`, `"task_id":"wrong","TASK_ID":"task-001"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := harborExecSource(t)
			replaceHarborRecordText(t, source, tc.replace, tc.with)
			if _, err := LoadReplaySource(source, replayTask, replayBenchmark, replayRevisions); err == nil {
				t.Fatal("accepted an ambiguous or noncanonical Harbor call")
			}
		})
	}
}

func TestLoadHarborRejectsAmbiguousRuntimeBinding(t *testing.T) {
	for key, value := range map[string]string{"RUN_ID": replayRunID, "sandboxid": replaySandboxID} {
		t.Run(key, func(t *testing.T) {
			source := harborExecSource(t)
			updateReplayMetadata(t, source, key, value)
			if _, err := LoadReplaySource(source, replayTask, replayBenchmark, replayRevisions); err == nil {
				t.Fatal("accepted a noncanonical Harbor runtime binding")
			}
		})
	}
}

func TestLoadHarborRejectsAmbiguousParentBinding(t *testing.T) {
	source := harborExecSource(t)
	writeReplayJSON(t, filepath.Join(filepath.Dir(source), "run-result.json"), map[string]any{
		"run_id": replayRunID,
		"tasks":  []any{map[string]string{"TASK_ID": replayTaskID}},
	})
	if _, err := LoadReplaySource(source, replayTask, replayBenchmark, replayRevisions); err == nil {
		t.Fatal("accepted a noncanonical Harbor parent binding")
	}
}

func TestReplayMixedIndexKeepsNativeAdmissionAndHarborBinding(t *testing.T) {
	at, err := time.Parse(time.RFC3339Nano, replaySourceTime)
	if err != nil {
		t.Fatal(err)
	}
	const harborID = "harbor-trial"
	const secondHarborID = "harbor-trial-2"
	const firstOccurrence = 0
	const firstHarbor = firstOccurrence + 1
	run := writeReplayRun(t, []replayOccurrenceFixture{
		{id: replayTaskID, task: replayTask},
		{id: harborID, task: replayTask},
		{id: secondHarborID, task: replayTask},
	}, at)
	for _, id := range []string{harborID, secondHarborID} {
		source := filepath.Join(run, id)
		updateReplayMetadata(t, source, "origin_type", "harbor")
		updateReplayMetadata(t, source, "schema_version", atifReplaySchema)
		updateReplayMetadata(t, source, "response_check", true)
	}
	selection, err := PreflightReplaySource(t.Context(), run, []core.Task{replayTask}, replayBenchmark, replayRevisions, nil)
	if err != nil {
		t.Fatal(err)
	}
	index := filepath.Join(run, "run-result.json")
	data, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(index, append(data, '\n'), replayFileMode); err != nil {
		t.Fatal(err)
	}
	if _, err := selection.Load(t.Context(), firstHarbor); err == nil || !strings.Contains(err.Error(), "changed after preflight") {
		t.Fatalf("Harbor reload error = %v, want binding rejection", err)
	}
	aliased := bytes.ReplaceAll(data, []byte(`"run_id":`), []byte(`"RUN_ID":`))
	if err := os.WriteFile(index, aliased, replayFileMode); err != nil {
		t.Fatal(err)
	}
	if _, err := PreflightReplaySource(t.Context(), filepath.Join(run, replayTaskID), []core.Task{replayTask}, replayBenchmark, replayRevisions, nil); err != nil {
		t.Fatalf("native preflight changed: %v", err)
	}
	if _, err := PreflightReplaySource(t.Context(), run, []core.Task{replayTask}, replayBenchmark, replayRevisions, nil); err == nil || !strings.Contains(err.Error(), "Harbor parent index") {
		t.Fatalf("mixed preflight error = %v, want Harbor parent binding rejection", err)
	}
}

func TestLoadHarborPreservesOutputScalars(t *testing.T) {
	for _, tc := range []struct{ name, encoded, want string }{
		{"unpaired high", `"\ud800"`, ""},
		{"unpaired low", `"\udc00"`, ""},
		{"reversed pair", `"\udc00\ud800"`, ""},
		{"valid pair", `"\ud83d\ude00"`, "😀"},
		{"literal replacement character", `"�"`, "�"},
		{"escaped replacement character", `"\ufffd"`, "�"},
		{"literal escape text", `"\\ud800"`, `\ud800`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := harborExecSource(t)
			replaceHarborRecordText(t, source, `"harbor_output":"é\n"`, `"harbor_output":`+tc.encoded)
			plan, err := LoadReplaySource(source, replayTask, replayBenchmark, replayRevisions)
			if tc.want == "" {
				if err == nil {
					t.Fatal("accepted an unpaired surrogate")
				}
				return
			}
			if err != nil || plan.Calls[0].HarborOutput == nil || *plan.Calls[0].HarborOutput != tc.want {
				t.Fatalf("valid output did not survive decoding: %v", err)
			}
		})
	}
}

func replaceHarborRecordText(t *testing.T, source, old, new string) {
	t.Helper()
	path := filepath.Join(source, "bridge", "tool-calls.jsonl")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte(old)) {
		t.Fatal("missing text in Harbor test record")
	}
	log := bytes.ReplaceAll(data, []byte(old), []byte(new))
	if err := os.WriteFile(path, log, replayFileMode); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(log)
	updateReplayMetadata(t, source, "tool_calls_bytes", len(log))
	updateReplayMetadata(t, source, "tool_calls_sha256", hex.EncodeToString(digest[:]))
}

func TestLoadHarborExecEvidence(t *testing.T) {
	plan, err := LoadReplaySource(harborExecSource(t), replayTask, replayBenchmark, replayRevisions)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	var staged struct {
		Calls []map[string]json.RawMessage `json:"calls"`
	}
	if err := json.Unmarshal(data, &staged); err != nil {
		t.Fatal(err)
	}
	call := staged.Calls[0]
	if string(call["harbor_output"]) != `"é\n"` || call["response_sha256"] != nil || call["response_bytes"] != nil || call["response_code"] != nil {
		t.Fatal("staged Harbor Exec evidence differs from source")
	}
}

func TestPreflightHarborRequestOnly(t *testing.T) {
	const occurrence = 0
	const firstSequence = 1
	const readPath = "/app/input.txt"
	const firstLine, maxLines = 3, 5
	const unlimited, zeroExit = 0, 0
	const emptyStdin = ""
	const script = "printf '%s' ok"
	for _, tc := range []struct {
		name, operation, field, want  string
		value                         any
		checkedSource, checkedProfile bool
		followedByRead                bool
	}{
		{name: "whole-file Read before another call", operation: "ReadFile", followedByRead: true},
		{name: "bounded Read", operation: "ReadLines"},
		{name: "final Bash", operation: "Exec"},
		{name: "checked source", checkedSource: true, want: "requires response checks to be disabled"},
		{name: "checked profile", checkedProfile: true, want: "export response_check is false"},
		{name: "nonfinal Bash", followedByRead: true, want: "must be the final staged call"},
		{name: "unsupported kind", field: "operation_class", value: kindFileStat, want: "unsupported operation"},
		{name: "exit code", field: "exit_code", value: zeroExit, want: "unsupported field"},
		{name: "empty output", field: "harbor_output", value: "", want: "unsupported field"},
		{name: "false tool error", field: "harbor_tool_error", value: false, want: "unsupported field"},
		{name: "null response", field: "response_bytes", want: "unsupported field"},
		{name: "completion error", field: "error", value: "failed", want: "unsupported field"},
		{name: "Read digest", operation: "ReadFile", field: "sha256", value: "digest", want: "unsupported field"},
		{name: "bad workdir", field: "workdir", value: "relative", want: "Exec input is incomplete"},
		{name: "bad command hash", field: "command_hash", value: "wrong", want: "Exec input is incomplete"},
		{name: "empty command", field: "command", value: "", want: "invalid Bash command"},
		{name: "NUL command", field: "command", value: script + "\x00", want: "invalid Bash command"},
		{name: "bad Read path", operation: "ReadFile", field: "path", value: "relative", want: "file path is invalid"},
		{name: "wrong sandbox", field: "sandbox_id", value: "other", want: "incomplete or rejected evidence"},
		{name: "legacy completion time", field: "timestamp", value: replaySourceTime, want: "legacy call timestamps"},
		{name: "invalid step time", field: "step_target_at", value: "invalid", want: "invalid ATIF timestamp"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			binding := map[string]any{
				"sequence": firstSequence, "run_id": replayRunID, "task_id": replayTaskID, "sandbox_id": replaySandboxID,
				"tool_call_id": "fixture-call", "step_target_at": replaySourceTime, "status": "request_only",
				"stdin_encoding": "utf-8",
			}
			record := maps.Clone(binding)
			switch tc.operation {
			case "ReadFile":
				record["operation_class"], record["path"], record["max_bytes"] = kindFileRead, readPath, unlimited
			case "ReadLines":
				record["operation_class"], record["path"] = kindFileRead, readPath
				record["first_line"], record["max_lines"] = firstLine, maxLines
			default:
				record["operation_class"], record["path"], record["workdir"] = kindExec, bridgekit.RemoteShellPath, testWorkdir
				record["command"], record["command_hash"] = script, bridgekit.CommandHash(script)
				record["argv"] = []string{bridgekit.RemoteShellPath, "-c", script}
				record["stdin"], record["stdin_bytes"] = emptyStdin, len(emptyStdin)
			}
			if tc.field != "" {
				record[tc.field] = tc.value
			}
			if tc.field == "command" {
				command := tc.value.(string)
				record["command_hash"] = bridgekit.CommandHash(command)
				record["argv"] = []string{bridgekit.RemoteShellPath, "-c", command}
			}
			var log bytes.Buffer
			encoder := json.NewEncoder(&log)
			if err := encoder.Encode(record); err != nil {
				t.Fatal(err)
			}
			if tc.followedByRead {
				binding["sequence"], binding["tool_call_id"] = firstSequence+1, "next-call"
				binding["operation_class"], binding["path"], binding["max_bytes"] = kindFileRead, readPath, unlimited
				if err := encoder.Encode(binding); err != nil {
					t.Fatal(err)
				}
			}
			source := harborExecSource(t)
			updateReplayMetadata(t, source, "response_check", tc.checkedSource)
			writeReplayRecordLine(t, source, bytes.TrimSuffix(log.Bytes(), []byte("\n")))
			selection, err := PreflightReplaySourceWithResponseCheck(t.Context(), source, []core.Task{replayTask},
				replayBenchmark, replayRevisions, nil, tc.checkedProfile)
			if tc.want != "" {
				if selection != nil || err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("preflight error = %v, want %q", err, tc.want)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			plan, err := selection.Load(t.Context(), occurrence)
			if err != nil {
				t.Fatal(err)
			}
			call := plan.Calls[occurrence]
			if !plan.SkipResponseCheck || call.Operation != tc.operation || call.ToolCallID != "fixture-call" ||
				call.StepTargetAt == nil || call.StepTargetAt.Format(time.RFC3339Nano) != replaySourceTime ||
				call.ExitCode != nil || call.HarborOutput != nil || call.HarborToolError != nil ||
				call.ResponseCode != "" || call.ResponseSHA256 != "" || call.ResponseBytes != 0 {
				t.Fatalf("incorrect request-only plan: %+v", call)
			}
			switch tc.operation {
			case "Exec":
				if call.Script != script || call.Workdir != testWorkdir || call.Login || len(call.Body) != 0 {
					t.Fatalf("incorrect Bash request: %+v", call)
				}
			case "ReadFile":
				if call.Path != readPath || call.MaxBytes != unlimited {
					t.Fatalf("incorrect whole-file request: %+v", call)
				}
			case "ReadLines":
				if call.Path != readPath || call.FirstLine != firstLine || call.MaxLines != maxLines {
					t.Fatalf("incorrect Read window: %+v", call)
				}
			}
		})
	}
}

func TestPreflightHarborReadWindow(t *testing.T) {
	const first, limit = 75, 25
	const readPath = "/app/<read>.txt"
	const occurrence = 0
	for _, tc := range []struct {
		name, field, want string
		value             any
		checkedExport     bool
	}{
		{name: "unchecked"},
		{name: "checked export", checkedExport: true, want: "comparison evidence is missing"},
		{name: "whole-file fields", field: "max_bytes", value: 0, want: "unsupported fields"},
		{name: "missing limit", field: "max_lines", want: "window is invalid"},
		{name: "null first line", field: "first_line", value: json.RawMessage("null"), want: "window is invalid"},
		{name: "bad first line", field: "first_line", value: -first, want: "window is invalid"},
		{name: "clamped", field: "max_line_bytes", value: limit, want: "window is invalid"},
		{name: "bad path", field: "path", value: "relative", want: "path is invalid"},
		{name: "failed call", field: "status", value: "failed", want: "did not complete"},
		{name: "display output", field: "harbor_output", value: "rendered", want: "unsupported fields"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := harborExecSource(t)
			updateReplayMetadata(t, source, "response_check", tc.checkedExport)
			rewriteReplayRecord(t, source, func(fields map[string]any) {
				for key := range fields {
					switch key {
					case "sequence", "status", "stdin_encoding", "run_id", "task_id", "sandbox_id", "tool_call_id", "step_target_at":
					default:
						delete(fields, key)
					}
				}
				fields["operation_class"], fields["path"] = kindFileRead, readPath
				fields["first_line"], fields["max_lines"] = first, limit
				if tc.field != "" {
					if tc.value == nil {
						delete(fields, tc.field)
					} else {
						fields[tc.field] = tc.value
					}
				}
			})
			tasks := []core.Task{replayTask}
			selected, err := PreflightReplaySourceWithResponseCheck(t.Context(), source, tasks, replayBenchmark, replayRevisions, nil, false)
			if tc.want != "" {
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("preflight error = %v, want %q", err, tc.want)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			plan, err := selected.Load(t.Context(), occurrence)
			if err != nil {
				t.Fatal(err)
			}
			call := plan.Calls[occurrence]
			if !plan.SkipResponseCheck || call.Operation != "ReadLines" || call.Path != readPath || call.FirstLine != first ||
				call.MaxLines != limit || call.MaxLineBytes != 0 || call.ResponseSHA256 != "" || call.HarborOutput != nil {
				t.Fatalf("incorrect unchecked window: %+v", call)
			}
			if _, err := PreflightReplaySource(t.Context(), source, tasks, replayBenchmark, replayRevisions, nil); err == nil ||
				!strings.Contains(err.Error(), "export response_check is false") {
				t.Fatalf("checked preflight accepted unchecked read: %v", err)
			}
		})
	}
}

func TestPreflightHarborReadWholeFile(t *testing.T) {
	const path = "/fixture assets/éxample.png"
	const occurrence, unlimited = 0, 0
	const historicalText = "recorded line\n"
	const liveText = historicalText + "additional line\nlast line"
	for _, tc := range []struct {
		name, field, want string
		value             any
		checked, missing  bool
	}{
		{name: "unchecked reads to EOF"},
		{name: "unchecked missing live file", missing: true},
		{name: "checked", checked: true, want: "comparison evidence is missing"},
		{name: "ambiguous without byte limit field", field: "max_bytes", want: "window is invalid"},
		{name: "null limit", field: "max_bytes", value: json.RawMessage("null"), want: "limit is invalid"},
		{name: "nonzero limit", field: "max_bytes", value: len(historicalText), want: "limit is invalid"},
		{name: "line limit", field: "max_lines", value: strings.Count(historicalText, "\n"), want: "unsupported fields"},
		{name: "explicit zero offset", field: "first_line", value: unlimited, want: "unsupported fields"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := harborExecSource(t)
			updateReplayMetadata(t, source, "response_check", tc.checked)
			rewriteReplayRecord(t, source, func(fields map[string]any) {
				for key := range fields {
					switch key {
					case "sequence", "status", "stdin_encoding", "run_id", "task_id", "sandbox_id", "tool_call_id", "step_target_at":
					default:
						delete(fields, key)
					}
				}
				fields["operation_class"], fields["path"], fields["max_bytes"] = kindFileRead, path, unlimited
				if tc.value != nil {
					fields[tc.field] = tc.value
				} else {
					delete(fields, tc.field)
				}
			})
			tasks := []core.Task{replayTask}
			selected, err := PreflightReplaySourceWithResponseCheck(t.Context(), source, tasks, replayBenchmark, replayRevisions, nil, false)
			if tc.want != "" {
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("preflight error = %v, want %q", err, tc.want)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			plan, err := selected.Load(t.Context(), occurrence)
			if err != nil {
				t.Fatal(err)
			}
			call := plan.Calls[occurrence]
			if !plan.SkipResponseCheck || call.Operation != "ReadFile" || call.Path != path ||
				call.MaxBytes != unlimited || call.FirstLine != 0 || call.MaxLines != 0 || call.MaxLineBytes != 0 ||
				call.ResponseSHA256 != "" || call.HarborOutput != nil {
				t.Fatalf("incorrect whole-file request: %+v", call)
			}
			if _, err := PreflightReplaySource(t.Context(), source, tasks, replayBenchmark, replayRevisions, nil); err == nil ||
				!strings.Contains(err.Error(), "export response_check is false") {
				t.Fatalf("checked preflight accepted unchecked read: %v", err)
			}
			files := fstest.MapFS{}
			if !tc.missing {
				files[path[1:]] = &fstest.MapFile{Data: []byte(liveText)}
			}
			executor := newFakeExecutor(files)
			manager, client, endpoint := startBridge(t, executor, Options{CaptureReplay: true, OmitRawLog: true})
			ctx, cancel := context.WithTimeout(t.Context(), replayTestDeadline)
			defer cancel()
			err = ReplayCalls(ctx, replayTestDeadline, client, plan)
			stop(t, manager)
			if tc.missing {
				if err == nil || !strings.Contains(err.Error(), "RPC failed (NotFound)") {
					t.Fatalf("missing live file replay error = %v, want NotFound", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			digest := sha256.Sum256([]byte(liveText))
			records := readToolCalls(t, endpoint.LogPaths[0])
			if len(records) != len(plan.Calls) || records[occurrence]["sha256"] != hex.EncodeToString(digest[:]) ||
				records[occurrence]["grpc_code"] != codes.OK.String() {
				t.Fatalf("finalized audit did not record all live bytes: %v", records)
			}
		})
	}
}

func TestPreflightUncheckedHarborKeepsBindingAndRequestValidation(t *testing.T) {
	for _, root := range []bool{false, true} {
		source := harborExecSource(t)
		updateReplayMetadata(t, source, "response_check", false)
		rewriteReplayRecord(t, source, func(fields map[string]any) {
			delete(fields, "exit_code")
			fields["harbor_output"] = ""
			fields["harbor_tool_error"] = false
		})
		selected := source
		if root {
			selected = filepath.Dir(source)
		}
		tasks := []core.Task{replayTask}
		if _, err := PreflightReplaySource(t.Context(), selected, tasks, replayBenchmark, replayRevisions, nil); err == nil || !strings.Contains(err.Error(), "export response_check is false") {
			t.Fatalf("strict preflight admitted missing evidence: %v", err)
		}
		selection, err := PreflightReplaySourceWithResponseCheck(t.Context(), selected, tasks, replayBenchmark, replayRevisions, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		const occurrence = 0
		plan, err := selection.Load(t.Context(), occurrence)
		if err != nil {
			t.Fatal(err)
		}
		call := plan.Calls[occurrence]
		if !plan.SkipResponseCheck || call.ExitCode != nil || call.HarborOutput == nil || *call.HarborOutput != "" {
			t.Fatalf("partial response not preserved: %+v", call)
		}
		rewriteReplayRecord(t, source, func(fields map[string]any) { fields["harbor_output"] = "changed" })
		if _, err := selection.Load(t.Context(), occurrence); err == nil || !strings.Contains(err.Error(), "changed after preflight") {
			t.Fatalf("unchecked reload accepted changed evidence: %v", err)
		}
		rewriteReplayRecord(t, source, func(fields map[string]any) { fields["workdir"] = "../not-absolute" })
		if _, err := PreflightReplaySourceWithResponseCheck(t.Context(), selected, tasks, replayBenchmark, replayRevisions, nil, false); err == nil || !strings.Contains(err.Error(), "Exec input is incomplete") {
			t.Fatalf("unchecked preflight admitted invalid request: %v", err)
		}
	}
}

func TestPreflightUncheckedNativeKeepsFinalizationAndPartialResponse(t *testing.T) {
	at, err := time.Parse(time.RFC3339Nano, replaySourceTime)
	if err != nil {
		t.Fatal(err)
	}
	const firstCall = 1
	const occurrence = 0
	tasks := []core.Task{replayTask}
	newSource := func() string {
		source := writeReplaySource(t, []toolCallRecord{replayRecord(at, at, firstCall)}, at, core.Evaluation{Status: core.StatusNotRun})
		rewriteReplayRecord(t, source, func(fields map[string]any) {
			delete(fields, "response_bytes")
			delete(fields, "grpc_code")
		})
		return source
	}
	source := newSource()
	if _, err := PreflightReplaySource(t.Context(), source, tasks, replayBenchmark, replayRevisions, nil); err == nil {
		t.Fatal("strict preflight admitted a native record without comparison fields")
	}
	selection, err := PreflightReplaySourceWithResponseCheck(t.Context(), source, tasks, replayBenchmark, replayRevisions, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := selection.Load(t.Context(), occurrence)
	if err != nil {
		t.Fatal(err)
	}
	call := plan.Calls[occurrence]
	if !plan.SkipResponseCheck || call.ResponseSHA256 == "" || call.ResponseBytes != 0 || call.ResponseCode != "" {
		t.Fatalf("partial response not preserved: %+v", call)
	}
	updateReplayMetadata(t, source, "image", "different:tag")
	if _, err := selection.Load(t.Context(), occurrence); err == nil || !strings.Contains(err.Error(), "changed after preflight") {
		t.Fatalf("unchecked reload accepted changed evidence: %v", err)
	}
	for _, tc := range []struct {
		name, field, want string
		value             any
	}{
		{"contradictory status", "grpc_code", "invalid gRPC status", codes.Unavailable.String()},
		{"null response size", "response_bytes", "incomplete or rejected evidence", nil},
		{"invalid request", "path", "file path is invalid", "relative"},
		{"wrong sandbox", "sandbox_id", "incomplete or rejected evidence", "other-sandbox"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := newSource()
			rewriteReplayRecord(t, source, func(fields map[string]any) { fields[tc.field] = tc.value })
			selection, err := PreflightReplaySourceWithResponseCheck(t.Context(), source, tasks, replayBenchmark, replayRevisions, nil, false)
			if err == nil || !strings.Contains(err.Error(), tc.want) || selection != nil {
				t.Fatalf("unchecked preflight error = %v, want %q", err, tc.want)
			}
		})
	}
	t.Run("unfinished capture", func(t *testing.T) {
		source := newSource()
		updateReplayMetadata(t, source, "replay_ready", false)
		selection, err := PreflightReplaySourceWithResponseCheck(t.Context(), source, tasks, replayBenchmark, replayRevisions, nil, false)
		if err == nil || !strings.Contains(err.Error(), "not finalized") || selection != nil {
			t.Fatalf("unchecked preflight admitted an unfinalized source: %v", err)
		}
	})
}

func TestPreflightRejectsAmbiguousNativeResponseFields(t *testing.T) {
	at, err := time.Parse(time.RFC3339Nano, replaySourceTime)
	if err != nil {
		t.Fatal(err)
	}
	const firstCall = 1
	record := replayRecord(at, at, firstCall)
	record.OperationClass, record.Command = kindExec, "true"
	record.CommandHash, record.Path, record.Workdir = bridgekit.CommandHash(record.Command), bridgekit.RemoteShellPath, testWorkdir
	record.Argv = []string{bridgekit.RemoteShellPath, "-c", record.Command}
	for _, tc := range []struct{ field, alias, invalid string }{
		{"response_bytes", "RESPONSE_BYTES", "-1"},
		{"response_sha256", "reſponse_sha256", `"bad-digest"`},
		{"grpc_code", "GRPC_CODE", `"Unavailable"`},
		{"exit_code", "EXIT_CODE", "-1"},
	} {
		t.Run(tc.field, func(t *testing.T) {
			for _, spelling := range []string{"absent", "alias only", "alias with canonical", "duplicate canonical"} {
				t.Run(spelling, func(t *testing.T) {
					source := writeReplaySource(t, []toolCallRecord{record}, at, core.Evaluation{Status: core.StatusNotRun})
					if spelling == "absent" || spelling == "alias only" {
						rewriteReplayRecord(t, source, func(fields map[string]any) { delete(fields, tc.field) })
					}
					if spelling != "absent" {
						key := tc.alias
						if spelling == "duplicate canonical" {
							key = tc.field
						}
						log, err := os.ReadFile(filepath.Join(source, "bridge", "tool-calls.jsonl"))
						if err != nil {
							t.Fatal(err)
						}
						prefix := []byte(fmt.Sprintf(`{%q:%s,`, key, tc.invalid))
						writeReplayRecordLine(t, source, append(prefix, bytes.TrimPrefix(bytes.TrimSpace(log), []byte("{"))...))
					}
					for _, checked := range []bool{true, false} {
						selection, err := PreflightReplaySourceWithResponseCheck(t.Context(), source, []core.Task{replayTask}, replayBenchmark, replayRevisions, nil, checked)
						if spelling == "absent" && !checked {
							if selection == nil || err != nil {
								t.Errorf("unchecked preflight rejected absent evidence: %v", err)
							}
							continue
						}
						if selection != nil || err == nil {
							t.Errorf("response checks enabled=%t: invalid source admitted", checked)
						} else if spelling != "absent" && !strings.Contains(err.Error(), "duplicate or noncanonical replay response field") {
							t.Errorf("response checks enabled=%t: unexpected error: %v", checked, err)
						}
					}
				})
			}
		})
	}
}

func TestReplayPreflightRejectsUnusableHarborEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, field string
		value       any
		want        string
	}{
		{name: "native frames are not Harbor evidence", want: "native response frames are not Harbor evidence"},
		{name: "wrong occurrence", field: "occurrence_id", value: "other-occurrence", want: "occurrence binding"},
		{name: "missing occurrence", field: "occurrence_id", want: "occurrence binding"},
		{name: "missing run", field: "run_id", want: "run binding"},
		{name: "wrong logical task", field: "task_id", value: "unknown-task", want: "no matching logical task"},
		{name: "invalid completion", field: "harness_completed_at", value: "not a timestamp", want: "completion marker"},
		{name: "corrupt log digest", field: "tool_calls_sha256", value: strings.Repeat("0", sha256.Size*2), want: "differs from finalized evidence"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			source := harborExecSource(t)
			if tc.field != "" {
				updateReplayMetadata(t, source, tc.field, tc.value)
			} else {
				rewriteReplayRecord(t, source, func(fields map[string]any) { fields["grpc_code"] = "OK" })
			}
			selection, err := PreflightReplaySource(context.Background(), source, []core.Task{replayTask}, replayBenchmark, replayRevisions, nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) || selection != nil {
				t.Fatalf("preflight error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestLoadReplaySourceRejectsIncompleteEvidenceAndWrongTask(t *testing.T) {
	start, err := time.Parse(time.RFC3339Nano, replaySourceTime)
	if err != nil {
		t.Fatal(err)
	}
	const callGap = time.Second
	const finalWait = 2 * time.Second
	records := []toolCallRecord{
		replayRecord(start, start.Add(callGap), 1),
		replayRecord(start.Add(callGap), start.Add(2*callGap), 2),
	}
	for name, change := range map[string]func(string){
		"complete-line truncation": func(source string) {
			path := filepath.Join(source, "bridge", "tool-calls.jsonl")
			log, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			firstLine := append([]byte(nil), log[:bytes.IndexByte(log, '\n')+1]...)
			if err := os.WriteFile(path, firstLine, 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"unfinalized source": func(source string) { updateReplayMetadata(t, source, "replay_ready", false) },
		"old schema":         func(source string) { updateReplayMetadata(t, source, "schema_version", 0) },
		"missing completion": func(source string) { updateReplayMetadata(t, source, "harness_completed_at", "") },
		"wrong benchmark":    func(source string) { updateReplayMetadata(t, source, "benchmark_type", "other") },
		"wrong logical task": func(source string) { updateReplayMetadata(t, source, "task_id", "other") },
		"wrong occurrence":   func(source string) { updateReplayMetadata(t, source, "occurrence_id", "other") },
		"missing evaluation status": func(source string) {
			writeReplayJSON(t, filepath.Join(filepath.Dir(source), "run-result.json"), core.RunResult{RunID: replayRunID, Tasks: []core.TaskResult{{TaskID: replayTaskID}}})
		},
		"missing parent occurrence": func(source string) {
			writeReplayJSON(t, filepath.Join(filepath.Dir(source), "run-result.json"), core.RunResult{RunID: replayRunID})
		},
		"duplicate ungraded occurrence": func(source string) {
			writeReplayJSON(t, filepath.Join(filepath.Dir(source), "run-result.json"), map[string]any{
				"run_id": replayRunID, "tasks": []map[string]string{{"task_id": replayTaskID}, {"task_id": replayTaskID}},
			})
		},
		"unknown evaluation status": func(source string) {
			writeReplayJSON(t, filepath.Join(filepath.Dir(source), "run-result.json"), core.RunResult{RunID: replayRunID, Tasks: []core.TaskResult{{TaskID: replayTaskID, Evaluation: core.Evaluation{Status: "unknown"}}}})
		},
		"duplicate source evaluation": func(source string) {
			writeReplayJSON(t, filepath.Join(filepath.Dir(source), "run-result.json"), core.RunResult{RunID: replayRunID, Tasks: []core.TaskResult{{TaskID: replayTaskID, Evaluation: core.Evaluation{Status: core.StatusSucceeded}}, {TaskID: replayTaskID, Evaluation: core.Evaluation{Status: core.StatusSucceeded}}}})
		},
		"negative final wait": func(source string) {
			updateReplayMetadata(t, source, "harness_completed_at", bridgekit.FormatTime(start))
		},
	} {
		t.Run(name, func(t *testing.T) {
			source := writeReplaySource(t, records, start.Add(2*callGap+finalWait), core.Evaluation{Status: core.StatusSucceeded})
			change(source)
			plan, err := LoadReplaySource(source, replayTask, replayBenchmark, replayRevisions)
			if err == nil || len(plan.Calls) != 0 {
				t.Fatalf("unreplayable source accepted: plan = %+v, error = %v", plan, err)
			}
		})
	}
}

func TestPreflightReplaySourceSelectsOccurrences(t *testing.T) {
	start, err := time.Parse(time.RFC3339Nano, replaySourceTime)
	if err != nil {
		t.Fatal(err)
	}
	const otherTaskID = "other-task"
	const otherImage = "other-image:tag"
	const otherWorkdir = "/other-workdir"
	const repeatedOccurrenceID = "task-002"
	const otherOccurrenceID = "other-task-001"
	const emptyOccurrenceID = "empty-task-001"
	const startGap = 3 * time.Second
	otherTask := core.Task{ID: otherTaskID, Environment: core.Environment{Image: otherImage, Workdir: otherWorkdir}}
	other := replayRecord(start, start, 1)
	other.OperationClass, other.Command = kindExec, "pwd"
	other.CommandHash, other.Path, other.Workdir = bridgekit.CommandHash(other.Command), bridgekit.RemoteShellPath, otherWorkdir
	other.Argv = []string{bridgekit.RemoteShellPath, "-c", other.Command}
	inputs := []replayOccurrenceFixture{
		{id: replayTaskID, task: replayTask, records: []toolCallRecord{
			replayRecord(start.Add(startGap), start.Add(startGap), 1),
			replayRecord(start.Add(startGap), start.Add(startGap), 2),
		}},
		{id: repeatedOccurrenceID, task: replayTask, records: []toolCallRecord{replayRecord(start, start, 1)}},
		{id: otherOccurrenceID, task: otherTask, records: []toolCallRecord{other}},
		{id: emptyOccurrenceID, task: replayTask},
	}
	run := writeReplayRun(t, inputs, start.Add(startGap))
	catalog := []core.Task{replayTask, otherTask}
	selection, err := PreflightReplaySource(context.Background(), run, catalog, replayBenchmark, replayRevisions, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(selection.Occurrences) != len(inputs) || !selection.StartedAt.Equal(start) {
		t.Fatalf("selected workload = %+v", selection)
	}
	for index, input := range inputs {
		occurrence := selection.Occurrences[index]
		if occurrence.SourceTaskID != input.id || occurrence.LogicalTaskID != input.task.ID || len(occurrence.Calls) != len(input.records) {
			t.Fatalf("selected occurrence = %+v", occurrence)
		}
		plan, err := selection.Load(context.Background(), index)
		if err != nil || plan.SourceTaskID != input.id || len(plan.Calls) != len(input.records) || plan.Evaluation.Status != core.StatusFailed {
			t.Fatalf("admitted occurrence = %+v, %v", plan, err)
		}
		if len(plan.Calls) != 0 {
			wantOffset := time.Duration(0)
			if index == 0 {
				wantOffset = startGap
			}
			if !plan.StartedAt.Equal(start) {
				t.Fatalf("global offsets have an occurrence-local source origin: %+v", plan)
			}
			for callIndex, call := range plan.Calls {
				if call.StartOffset != wantOffset || occurrence.Calls[callIndex].StartOffset != wantOffset {
					t.Fatalf("global call offsets = %+v, %+v", plan.Calls, occurrence.Calls)
				}
				if got := plan.StartedAt.Add(call.StartOffset); !got.Equal(start.Add(wantOffset)) {
					t.Fatalf("absolute call start was shifted twice: got %s", got)
				}
			}
		} else if !plan.StartedAt.IsZero() || !occurrence.StartedAt.IsZero() || plan.FinalWait != 0 {
			t.Fatalf("empty occurrence invented timing: %+v, %+v", plan, occurrence)
		}
	}
	selection.Occurrences[0] = ReplayOccurrence{}
	selection.StartedAt = start.Add(startGap)
	boundPlan, err := selection.Load(context.Background(), 0)
	if err != nil || boundPlan.SourceTaskID != replayTaskID || !boundPlan.StartedAt.Equal(start) || boundPlan.Calls[0].StartOffset != startGap {
		t.Fatalf("summary mutation changed the private admission binding: %+v, %v", boundPlan, err)
	}
	source := filepath.Join(run, replayTaskID)
	single, err := PreflightReplaySource(context.Background(), source, catalog, replayBenchmark, replayRevisions, nil)
	if err != nil || len(single.Occurrences) != 1 || !single.StartedAt.Equal(start.Add(startGap)) {
		t.Fatalf("single source selection = %+v, %v", single, err)
	}
	plan, err := single.Load(context.Background(), 0)
	if err != nil || plan.Calls[0].StartOffset != 0 {
		t.Fatalf("single source admission = %+v, %v", plan, err)
	}
}

func TestPreflightReplaySourceWarnsCrossOccurrenceStarts(t *testing.T) {
	start, err := time.Parse(time.RFC3339Nano, replaySourceTime)
	if err != nil {
		t.Fatal(err)
	}
	const secondOccurrenceID = "task-002"
	const privatePath = "/private/recorded-input"
	const owningRunID = "replay-run"
	const firstSequence uint64 = 1
	const secondSequence = firstSequence + 1
	const tieOffset = time.Second
	first := replayRecord(start, start, firstSequence)
	tied := replayRecord(start.Add(tieOffset), start.Add(tieOffset), secondSequence)
	tied.Path = privatePath
	other := replayRecord(start.Add(tieOffset), start.Add(tieOffset), firstSequence)
	other.Path = privatePath
	run := writeReplayRun(t, []replayOccurrenceFixture{
		{id: replayTaskID, task: replayTask, records: []toolCallRecord{first, tied}},
		{id: secondOccurrenceID, task: replayTask, records: []toolCallRecord{other}},
	}, start.Add(tieOffset))
	var output bytes.Buffer
	logger := logrus.New()
	logger.SetOutput(&output)
	logger.SetFormatter(&logrus.JSONFormatter{})
	selection, err := PreflightReplaySource(context.Background(), run, []core.Task{replayTask}, replayBenchmark, replayRevisions, logger.WithField("run_id", owningRunID))
	if err != nil || selection == nil {
		t.Fatalf("tied selection = %+v, %v", selection, err)
	}
	var warning struct {
		Level          string        `json:"level"`
		Message        string        `json:"msg"`
		RunID          string        `json:"run_id"`
		SourceRunID    string        `json:"source_run_id"`
		SourceTaskID   string        `json:"source_task_id"`
		SourceSequence uint64        `json:"source_sequence"`
		TiedTaskID     string        `json:"tied_source_task_id"`
		TiedSequence   uint64        `json:"tied_source_sequence"`
		StartedAt      string        `json:"started_at"`
		StartOffset    time.Duration `json:"start_offset_ns"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(output.Bytes()), &warning); err != nil {
		t.Fatalf("cross-occurrence warning is missing or invalid: %q, %v", output.String(), err)
	}
	if warning.Level != logrus.WarnLevel.String() || warning.Message != "replay calls have equal start timestamps" || warning.RunID != owningRunID || warning.SourceRunID != replayRunID || warning.SourceTaskID != replayTaskID || warning.SourceSequence != secondSequence || warning.TiedTaskID != secondOccurrenceID || warning.TiedSequence != firstSequence || warning.StartedAt != bridgekit.FormatTime(start.Add(tieOffset)) || warning.StartOffset != tieOffset {
		t.Fatalf("cross-occurrence warning lost identity or timing: %s", output.String())
	}
	if strings.Contains(output.String(), privatePath) || strings.Contains(output.String(), replayOutcome) {
		t.Fatalf("cross-occurrence warning contains private payloads: %s", output.String())
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	logger.SetOutput(cancelReplayLogWriter{cancel: cancel})
	if got, err := PreflightReplaySource(ctx, run, []core.Task{replayTask}, replayBenchmark, replayRevisions, logger.WithField("run_id", owningRunID)); err != context.Canceled || got != nil {
		t.Fatalf("cancellation during preflight exposed a selection: %+v, %v", got, err)
	}
}

type cancelReplayLogWriter struct {
	cancel context.CancelFunc
}

func (writer cancelReplayLogWriter) Write(data []byte) (int, error) {
	writer.cancel()
	return len(data), nil
}

func TestPreflightReplaySourceRejectsInvalidFinalOccurrence(t *testing.T) {
	start, err := time.Parse(time.RFC3339Nano, replaySourceTime)
	if err != nil {
		t.Fatal(err)
	}
	const finalID = "task-002"
	inputs := []replayOccurrenceFixture{
		{id: replayTaskID, task: replayTask, records: []toolCallRecord{replayRecord(start, start, 1)}},
		{id: finalID, task: replayTask, records: []toolCallRecord{replayRecord(start, start, 1)}},
	}
	for name, change := range map[string]func(string){
		"missing occurrence": func(run string) {
			if err := os.Rename(filepath.Join(run, finalID), filepath.Join(run, "unlisted")); err != nil {
				t.Fatal(err)
			}
		},
		"duplicate occurrence": func(run string) { rewriteReplayIndex(t, run, finalID, true) },
		"empty occurrence":     func(run string) { rewriteReplayIndex(t, run, "", false) },
		"escaped occurrence":   func(run string) { rewriteReplayIndex(t, run, "../"+finalID, false) },
		"absolute occurrence":  func(run string) { rewriteReplayIndex(t, run, filepath.Join(run, finalID), false) },
		"nested occurrence":    func(run string) { rewriteReplayIndex(t, run, finalID+"/child", false) },
		"dot occurrence":       func(run string) { rewriteReplayIndex(t, run, ".", false) },
		"symlink occurrence": func(run string) {
			path := filepath.Join(run, finalID)
			other := filepath.Join(run, "unlisted")
			if err := os.Rename(path, other); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(other, path); err != nil {
				t.Fatal(err)
			}
		},
		"mismatched occurrence": func(run string) {
			updateReplayMetadata(t, filepath.Join(run, finalID), "occurrence_id", nil)
			rewriteReplayRecord(t, filepath.Join(run, finalID), func(record map[string]any) { record["task_id"] = replayTaskID })
		},
		"mismatched logical task": func(run string) { updateReplayMetadata(t, filepath.Join(run, finalID), "task_id", "unknown") },
		"mismatched run":          func(run string) { updateReplayMetadata(t, filepath.Join(run, finalID), "run_id", "other-run") },
		"incomplete evidence":     func(run string) { updateReplayMetadata(t, filepath.Join(run, finalID), "replay_ready", false) },
		"missing evaluation": func(run string) {
			writeReplayJSON(t, filepath.Join(run, "run-result.json"), core.RunResult{RunID: replayRunID, Tasks: []core.TaskResult{
				{TaskID: replayTaskID, Evaluation: core.Evaluation{Status: core.StatusSucceeded}}, {TaskID: finalID},
			}})
		},
	} {
		t.Run(name, func(t *testing.T) {
			run := writeReplayRun(t, inputs, start)
			change(run)
			selection, err := PreflightReplaySource(context.Background(), run, []core.Task{replayTask}, replayBenchmark, replayRevisions, nil)
			if err == nil || selection != nil {
				t.Fatalf("invalid final occurrence exposed an admissible selection: %+v, %v", selection, err)
			}
		})
	}
}

func rewriteReplayIndex(t *testing.T, run, finalID string, duplicate bool) {
	t.Helper()
	tasks := []core.TaskResult{
		{TaskID: replayTaskID, Evaluation: core.Evaluation{Status: core.StatusSucceeded}},
		{TaskID: finalID, Evaluation: core.Evaluation{Status: core.StatusSucceeded}},
	}
	if duplicate {
		tasks = append(tasks, tasks[len(tasks)-1])
	}
	writeReplayJSON(t, filepath.Join(run, "run-result.json"), core.RunResult{RunID: replayRunID, Tasks: tasks})
}

func TestReplaySelectionRejectsChangedFinalizedEvidence(t *testing.T) {
	start, err := time.Parse(time.RFC3339Nano, replaySourceTime)
	if err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(string){
		"refinalized call": func(source string) {
			rewriteReplayRecord(t, source, func(record map[string]any) { record["path"] = "/changed-input" })
		},
		"runtime completion": func(source string) {
			updateReplayMetadata(t, source, "harness_completed_at", bridgekit.FormatTime(start.Add(time.Second)))
		},
		"runtime image": func(source string) {
			updateReplayMetadata(t, source, "image", "other:image")
		},
		"runtime origin": func(source string) {
			updateReplayMetadata(t, source, "origin_type", "aries")
		},
		"parent result": func(source string) {
			writeReplayJSON(t, filepath.Join(filepath.Dir(source), "run-result.json"), core.RunResult{RunID: replayRunID, Name: "changed", Tasks: []core.TaskResult{
				{TaskID: replayTaskID, Evaluation: core.Evaluation{Status: core.StatusSucceeded}},
			}})
		},
		"parent result without grade": func(source string) {
			writeReplayJSON(t, filepath.Join(filepath.Dir(source), "run-result.json"), map[string]any{
				"run_id": replayRunID, "tasks": []map[string]string{{"task_id": replayTaskID}},
			})
		},
	} {
		t.Run(name, func(t *testing.T) {
			source := writeReplaySource(t, []toolCallRecord{replayRecord(start, start, 1)}, start, core.Evaluation{Status: core.StatusSucceeded})
			selection, err := PreflightReplaySource(context.Background(), source, []core.Task{replayTask}, replayBenchmark, replayRevisions, nil)
			if err != nil {
				t.Fatal(err)
			}
			change(source)
			plan, err := selection.Load(context.Background(), 0)
			if err == nil || !strings.Contains(err.Error(), "changed after preflight") || plan.SourceRunID != "" || len(plan.Calls) != 0 {
				t.Fatalf("changed finalized source admitted: %+v, %v", plan, err)
			}
		})
	}
}

func TestReplaySourceRejectsUnboundEmptyOccurrence(t *testing.T) {
	start, err := time.Parse(time.RFC3339Nano, replaySourceTime)
	if err != nil {
		t.Fatal(err)
	}
	const secondOccurrenceID = "task-002"
	for _, test := range []struct {
		name string
		id   any
	}{
		{name: "different occurrence", id: secondOccurrenceID},
		{name: "previous metadata without occurrence ID"},
		{name: "blank occurrence ID", id: ""},
		{name: "null occurrence ID", id: json.RawMessage("null")},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := context.Background()
			run := writeReplayRun(t, []replayOccurrenceFixture{{id: replayTaskID, task: replayTask}, {id: secondOccurrenceID, task: replayTask}}, start)
			selection, err := PreflightReplaySource(ctx, run, []core.Task{replayTask}, replayBenchmark, replayRevisions, nil)
			if err != nil {
				t.Fatal(err)
			}
			updateReplayMetadata(t, filepath.Join(run, replayTaskID), "occurrence_id", test.id)
			const firstOccurrence = 0
			if _, err := selection.Load(ctx, firstOccurrence); err == nil || !strings.Contains(err.Error(), "occurrence binding") {
				t.Errorf("admission did not check the occurrence binding: %v", err)
			}
			if selection, err := PreflightReplaySource(ctx, run, []core.Task{replayTask}, replayBenchmark, replayRevisions, nil); err == nil || !strings.Contains(err.Error(), "occurrence binding") || selection != nil {
				t.Errorf("preflight accepted an unbound occurrence: %+v, %v", selection, err)
			}
		})
	}
}

func TestPreflightReplaySourceEmptyAndLegacySources(t *testing.T) {
	start, err := time.Parse(time.RFC3339Nano, replaySourceTime)
	if err != nil {
		t.Fatal(err)
	}
	const secondOccurrenceID = "task-002"
	run := writeReplayRun(t, []replayOccurrenceFixture{{id: replayTaskID, task: replayTask}, {id: secondOccurrenceID, task: replayTask}}, start)
	selection, err := PreflightReplaySource(context.Background(), run, []core.Task{replayTask}, replayBenchmark, replayRevisions, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !selection.StartedAt.IsZero() {
		t.Fatalf("empty workload invented a source origin: %+v", selection)
	}
	for index, occurrence := range selection.Occurrences {
		plan, err := selection.Load(context.Background(), index)
		if err != nil || len(occurrence.Calls) != 0 || !occurrence.StartedAt.IsZero() || len(plan.Calls) != 0 || plan.FinalWait != 0 || !plan.StartedAt.IsZero() {
			t.Fatalf("empty source admission = %+v, %+v, %v", occurrence, plan, err)
		}
	}
	source := writeReplaySource(t, []toolCallRecord{replayRecord(start, start, 1)}, start, core.Evaluation{Status: core.StatusSucceeded})
	updateReplayMetadata(t, source, "occurrence_id", nil)
	updateReplayMetadata(t, source, "run_id", nil)
	before := make(map[string][]byte)
	for _, path := range []string{filepath.Join(source, "bridge", "runtime.json"), filepath.Join(source, "bridge", "tool-calls.jsonl"), filepath.Join(filepath.Dir(source), "run-result.json")} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		before[path] = data
	}
	legacy, err := PreflightReplaySource(context.Background(), source, []core.Task{replayTask}, replayBenchmark, replayRevisions, nil)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := legacy.Load(context.Background(), 0)
	if err != nil || len(plan.Calls) != 1 {
		t.Fatalf("legacy source admission = %+v, %v", plan, err)
	}
	for path, original := range before {
		data, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(data, original) {
			t.Fatalf("source evidence changed: %s, %v", path, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got, err := PreflightReplaySource(ctx, source, []core.Task{replayTask}, replayBenchmark, replayRevisions, nil); err != context.Canceled || got != nil {
		t.Fatalf("canceled preflight = %+v, %v", got, err)
	}
	if got, err := legacy.Load(ctx, 0); err != context.Canceled || len(got.Calls) != 0 {
		t.Fatalf("canceled admission = %+v, %v", got, err)
	}
}

func TestPreflightReplaySourceUsesRecordedGlobalTimeBounds(t *testing.T) {
	const earlyTimestamp = "0001-01-01T00:00:00Z"
	const lateTimestamp = "9999-01-01T00:00:00Z"
	const laterOccurrenceID = "task-002"
	early, err := time.Parse(time.RFC3339Nano, earlyTimestamp)
	if err != nil {
		t.Fatal(err)
	}
	late, err := time.Parse(time.RFC3339Nano, lateTimestamp)
	if err != nil {
		t.Fatal(err)
	}
	for name, later := range map[string]time.Time{"zero source time": early.Add(time.Second), "unrepresentable offset": late} {
		t.Run(name, func(t *testing.T) {
			// Completion markers are local to each source, not the run timeline.
			firstSource := writeReplaySource(t, []toolCallRecord{replayRecord(early, early, 1)}, early, core.Evaluation{Status: core.StatusSucceeded})
			second := replayRecord(later, later, 1)
			second.TaskID = laterOccurrenceID
			secondSource := writeReplaySource(t, []toolCallRecord{second}, later, core.Evaluation{Status: core.StatusSucceeded})
			updateReplayMetadata(t, secondSource, "occurrence_id", laterOccurrenceID)
			run := filepath.Dir(firstSource)
			if err := os.Rename(secondSource, filepath.Join(run, laterOccurrenceID)); err != nil {
				t.Fatal(err)
			}
			rewriteReplayIndex(t, run, laterOccurrenceID, false)
			selection, err := PreflightReplaySource(context.Background(), run, []core.Task{replayTask}, replayBenchmark, replayRevisions, nil)
			if later.Equal(late) {
				if err == nil || selection != nil {
					t.Fatalf("unrepresentable global offset accepted: %+v, %v", selection, err)
				}
				return
			}
			if err != nil || !selection.StartedAt.Equal(early) {
				t.Fatalf("recorded zero origin treated as an empty trace: %+v, %v", selection, err)
			}
			plan, err := selection.Load(context.Background(), len(selection.Occurrences)-1)
			if err != nil || plan.Calls[0].StartOffset != time.Second || !plan.StartedAt.Equal(early) {
				t.Fatalf("recorded global source origin and offset = %+v, %v", plan, err)
			}
		})
	}
}

func TestPreflightReplaySourceChecksGlobalPlanBound(t *testing.T) {
	start, err := time.Parse(time.RFC3339Nano, replaySourceTime)
	if err != nil {
		t.Fatal(err)
	}
	const laterOccurrenceID = "task-002"
	const callGap = time.Second
	run := writeReplayRun(t, []replayOccurrenceFixture{
		{id: replayTaskID, task: replayTask, records: []toolCallRecord{replayRecord(start, start, 1)}},
		{id: laterOccurrenceID, task: replayTask, records: []toolCallRecord{replayRecord(start.Add(callGap), start.Add(callGap), 1)}},
	}, start.Add(callGap))
	updateReplayMetadata(t, filepath.Join(run, replayTaskID), "harness_completed_at", bridgekit.FormatTime(start))
	plan, err := LoadReplaySource(filepath.Join(run, laterOccurrenceID), replayTask, replayBenchmark, replayRevisions)
	if err != nil {
		t.Fatal(err)
	}
	localData, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	plan.Calls[0].StartOffset = callGap
	const replayOrigin = "2026-11-05T12:00:00.000000001Z"
	replayAt, err := time.Parse(time.RFC3339Nano, replayOrigin)
	if err != nil {
		t.Fatal(err)
	}
	plan.ReplayAt = &replayAt
	globalData, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	const oneByte = 1
	for _, bound := range []int{len(localData), len(globalData) - oneByte, len(globalData)} {
		selection, err := preflightReplaySource(context.Background(), run, []core.Task{replayTask}, replayBenchmark, replayRevisions, nil, bound, true)
		if bound < len(globalData) {
			if err == nil || selection != nil {
				t.Fatalf("global plan above encoded bound accepted: %+v, %v", selection, err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		got, err := selection.Load(context.Background(), len(selection.Occurrences)-1)
		if err != nil || got.Calls[0].StartOffset != callGap {
			t.Fatalf("exact global plan bound rejected: %+v, %v", got, err)
		}
		got.ReplayAt = &replayAt
		encoded, err := json.Marshal(got)
		if err != nil || len(encoded) != bound {
			t.Fatalf("preflight did not cover serialized origin: bytes=%d bound=%d err=%v", len(encoded), bound, err)
		}
	}
}

func TestPreflightReplaySourceKeepsLocalPlanBounds(t *testing.T) {
	start, err := time.Parse(time.RFC3339Nano, replaySourceTime)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name    string
		records []toolCallRecord
	}{
		{name: "empty"},
		{name: "calls", records: []toolCallRecord{replayRecord(start, start, 1)}},
	} {
		t.Run(test.name, func(t *testing.T) {
			source := writeReplaySource(t, test.records, start, core.Evaluation{Status: core.StatusSucceeded})
			plan, err := LoadReplaySource(source, replayTask, replayBenchmark, replayRevisions)
			if err != nil {
				t.Fatal(err)
			}
			data, err := json.Marshal(plan)
			if err != nil {
				t.Fatal(err)
			}
			const oneByte = 1
			for _, bound := range []int{len(data) - oneByte, len(data)} {
				selection, err := preflightReplaySource(context.Background(), source, []core.Task{replayTask}, replayBenchmark, replayRevisions, nil, bound, true)
				if bound < len(data) {
					if err == nil || selection != nil {
						t.Fatalf("local plan exceeded preflight bound: %+v %v", selection, err)
					}
					continue
				}
				if err != nil {
					t.Fatal(err)
				}
				got, err := selection.Load(context.Background(), 0)
				if err != nil || len(got.Calls) != len(test.records) || got.ReplayAt != nil {
					t.Fatalf("local plan bound changed: %+v %v", got, err)
				}
			}
		})
	}
}

func TestReplaySelectionDoesNotRetainPayloadPlans(t *testing.T) {
	start, err := time.Parse(time.RFC3339Nano, replaySourceTime)
	if err != nil {
		t.Fatal(err)
	}
	const payloadBytes = 2 << 20
	const occurrenceCount = 8
	const retainedPayloadLimit = 2 * payloadBytes
	inputs := make([]replayOccurrenceFixture, occurrenceCount)
	for index := range inputs {
		record := replayRecord(start, start, 1)
		record.OperationClass, record.Stdin = kindFileWrite, strings.Repeat("x", payloadBytes)
		record.StdinBytes = int64(len(record.Stdin))
		digest := sha256.Sum256([]byte(record.Stdin))
		record.SHA256 = hex.EncodeToString(digest[:])
		inputs[index] = replayOccurrenceFixture{id: replayTaskID + strings.Repeat("-repeat", index), task: replayTask, records: []toolCallRecord{record}}
	}
	run := writeReplayRun(t, inputs, start)
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	selection, err := PreflightReplaySource(context.Background(), run, []core.Task{replayTask}, replayBenchmark, replayRevisions, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	if retained := int64(after.HeapAlloc) - int64(before.HeapAlloc); retained >= retainedPayloadLimit {
		t.Fatalf("selection retained payload-sized heap: %d bytes", retained)
	}
	for index := range selection.Occurrences {
		plan, err := selection.Load(context.Background(), index)
		if err != nil || len(plan.Calls) != 1 || len(plan.Calls[0].Body) != payloadBytes {
			t.Fatalf("bounded payload admission = %d calls, %v", len(plan.Calls), err)
		}
	}
	runtime.KeepAlive(selection)
}

type replayOccurrenceFixture struct {
	id      string
	task    core.Task
	records []toolCallRecord
}

func writeReplayRun(t *testing.T, inputs []replayOccurrenceFixture, completed time.Time) string {
	t.Helper()
	run := t.TempDir()
	if err := os.Chmod(run, replayDirectoryMode); err != nil {
		t.Fatal(err)
	}
	result := core.RunResult{RunID: replayRunID}
	for _, input := range inputs {
		records := slices.Clone(input.records)
		for index := range records {
			records[index].TaskID = input.id
		}
		evaluation := core.Evaluation{Status: core.StatusFailed}
		source := writeReplaySource(t, records, completed, evaluation)
		updateReplayMetadata(t, source, "occurrence_id", input.id)
		updateReplayMetadata(t, source, "task_id", input.task.ID)
		updateReplayMetadata(t, source, "image", input.task.Environment.Image)
		if err := os.Rename(source, filepath.Join(run, input.id)); err != nil {
			t.Fatal(err)
		}
		result.Tasks = append(result.Tasks, core.TaskResult{TaskID: input.id, Evaluation: evaluation})
	}
	writeReplayJSON(t, filepath.Join(run, "run-result.json"), result)
	return run
}

func updateReplayMetadata(t *testing.T, source, key string, value any) {
	t.Helper()
	path := filepath.Join(source, "bridge", "runtime.json")
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var metadata map[string]any
	if err := json.Unmarshal(content, &metadata); err != nil {
		t.Fatal(err)
	}
	if value == nil {
		delete(metadata, key)
	} else {
		metadata[key] = value
	}
	writeReplayJSON(t, path, metadata)
}

func TestLoadReplaySourceChecksEncodedPlanBound(t *testing.T) {
	at, err := time.Parse(time.RFC3339Nano, replaySourceTime)
	if err != nil {
		t.Fatal(err)
	}
	const payloadBytes = 4 << 10
	const boundaryByte = 1
	const firstSequence = 1
	const callGap = time.Second
	write := replayRecord(at, at, firstSequence)
	write.OperationClass, write.Stdin = kindFileWrite, strings.Repeat("a", payloadBytes)
	write.StdinBytes = int64(len(write.Stdin))
	digest := sha256.Sum256([]byte(write.Stdin))
	write.SHA256 = hex.EncodeToString(digest[:])
	stat := replayRecord(at.Add(callGap), at.Add(callGap), firstSequence+1)
	stat.Path = "/" + strings.Repeat("<", payloadBytes)
	for name, records := range map[string][]toolCallRecord{
		"escaping and base64": {write, stat},
		"empty":               nil,
	} {
		t.Run(name, func(t *testing.T) {
			source := writeReplaySource(t, records, at.Add(callGap+callGap), core.Evaluation{Status: core.StatusSucceeded})
			plan, err := LoadReplaySource(source, replayTask, replayBenchmark, replayRevisions)
			if err != nil {
				t.Fatal(err)
			}
			data, err := json.Marshal(plan)
			if err != nil {
				t.Fatal(err)
			}
			log, err := os.ReadFile(filepath.Join(source, "bridge", "tool-calls.jsonl"))
			if err != nil {
				t.Fatal(err)
			}
			if len(log) >= len(data)-boundaryByte || int64(len(log)) > maxReplayLogBytes {
				t.Fatalf("audit must fit below the plan bound: audit=%d, plan=%d", len(log), len(data))
			}
			for _, bound := range []int{len(data) - boundaryByte, len(data)} {
				got, err := loadReplaySource(source, replayTask, replayBenchmark, replayRevisions, bound)
				if bound == len(data) {
					if err != nil || got.SourceRunID != replayRunID || len(got.Calls) != len(records) || got.FinalWait != plan.FinalWait {
						t.Fatalf("exact plan bound rejected: %+v, %v", got, err)
					}
				} else if err == nil || !strings.Contains(err.Error(), "plan") || got.SourceRunID != "" || len(got.Calls) != 0 {
					t.Fatalf("oversized plan accepted: bound=%d, plan=%d, error=%v", bound, len(data), err)
				}
			}
		})
	}
}

func TestLoadReplaySourceBindsParentRun(t *testing.T) {
	at, err := time.Parse(time.RFC3339Nano, replaySourceTime)
	if err != nil {
		t.Fatal(err)
	}
	const otherRunID = "other-run"
	for _, test := range []struct {
		name     string
		records  []toolCallRecord
		runID    any
		parentID string
		valid    bool
	}{
		{name: "bound empty", runID: replayRunID, parentID: replayRunID, valid: true},
		{name: "copied empty", runID: replayRunID, parentID: otherRunID},
		{name: "legacy empty", parentID: replayRunID},
		{name: "legacy nonempty", records: []toolCallRecord{replayRecord(at, at, 1)}, parentID: replayRunID, valid: true},
		{name: "copied legacy nonempty", records: []toolCallRecord{replayRecord(at, at, 1)}, parentID: otherRunID},
		{name: "wrong metadata on nonempty", records: []toolCallRecord{replayRecord(at, at, 1)}, runID: otherRunID, parentID: replayRunID},
	} {
		t.Run(test.name, func(t *testing.T) {
			source := writeReplaySource(t, test.records, at, core.Evaluation{Status: core.StatusSucceeded})
			updateReplayMetadata(t, source, "run_id", test.runID)
			writeReplayJSON(t, filepath.Join(filepath.Dir(source), "run-result.json"), core.RunResult{
				RunID: test.parentID, Tasks: []core.TaskResult{{TaskID: replayTaskID, Evaluation: core.Evaluation{Status: core.StatusSucceeded}}},
			})
			plan, err := LoadReplaySource(source, replayTask, replayBenchmark, replayRevisions)
			if test.valid {
				if err != nil || plan.SourceRunID != replayRunID || plan.Evaluation.Status != core.StatusSucceeded {
					t.Fatalf("bound source = %+v, error = %v", plan, err)
				}
			} else if err == nil || plan.SourceRunID != "" || len(plan.Calls) != 0 {
				t.Fatalf("unbound source accepted: %+v, error = %v", plan, err)
			} else if len(test.records) == 0 && !strings.Contains(err.Error(), "source run binding") {
				t.Fatalf("unclear empty source error: %v", err)
			}
		})
	}
}

func TestLoadReplaySourceEmptyTraceHasNoFinalWait(t *testing.T) {
	at, err := time.Parse(time.RFC3339Nano, replaySourceTime)
	if err != nil {
		t.Fatal(err)
	}
	source := writeReplaySource(t, nil, at, core.Evaluation{Status: core.StatusSucceeded})
	plan, err := LoadReplaySource(source, replayTask, replayBenchmark, replayRevisions)
	if err != nil || len(plan.Calls) != 0 || plan.FinalWait != 0 || plan.SourceRunID != replayRunID || plan.Evaluation.Status != core.StatusSucceeded {
		t.Fatalf("empty replay plan = %+v, error = %v", plan, err)
	}
}

func TestLoadReplaySourceReplaysEqualStartsWithOverlap(t *testing.T) {
	start, err := time.Parse(time.RFC3339Nano, replaySourceTime)
	if err != nil {
		t.Fatal(err)
	}
	const callDuration = time.Second
	const firstSequence uint64 = 1
	const secondSequence = firstSequence + 1
	response := &sandboxv1.StatResponse{}
	expected := expectedReplayCall("Stat", response)
	records := []toolCallRecord{
		replayRecord(start, start.Add(callDuration), firstSequence),
		replayRecord(start, start.Add(callDuration+callDuration), secondSequence),
	}
	for index := range records {
		records[index].ResponseBytes = expected.ResponseBytes
		records[index].ResponseSHA256 = expected.ResponseSHA256
	}
	source := writeReplaySource(t, records, start.Add(callDuration+callDuration), core.Evaluation{Status: core.StatusSucceeded})
	plan, err := LoadReplaySource(source, replayTask, replayBenchmark, replayRevisions)
	if err != nil {
		t.Fatal(err)
	}
	sequences := make(map[uint64]bool, len(records))
	for _, call := range plan.Calls {
		if call.StartOffset != 0 || sequences[call.Sequence] {
			t.Fatalf("tied call lost its offset or identity: %+v", plan.Calls)
		}
		sequences[call.Sequence] = true
	}
	if len(plan.Calls) != len(records) || !sequences[firstSequence] || !sequences[secondSequence] || plan.FinalWait != 0 || !plan.StartedAt.Equal(start) {
		t.Fatalf("tied call plan = %+v", plan)
	}

	entered := make(chan struct{}, len(records))
	release := make(chan struct{}, len(records))
	defer close(release)
	server := &replayServer{stat: func(ctx context.Context, _ *sandboxv1.StatRequest) (*sandboxv1.StatResponse, error) {
		entered <- struct{}{}
		select {
		case <-release:
			return response, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}}
	client := replayEndpoint(t, server)
	ctx, cancel := context.WithTimeout(context.Background(), replayTestDeadline)
	defer cancel()
	const callerResults = 1
	done := make(chan error, callerResults)
	go func() { done <- ReplayCalls(ctx, replayTestDeadline, client, plan) }()
	for range records {
		select {
		case <-entered:
		case <-ctx.Done():
			t.Fatal("tied calls did not overlap")
		}
	}
	// Both calls are active before either can finish.
	for range records {
		release <- struct{}{}
	}
	if err := <-done; err != nil {
		t.Fatalf("replay tied calls: %v", err)
	}
}

func TestLoadReplaySourceRejectsBadEqualStartEvidence(t *testing.T) {
	start, err := time.Parse(time.RFC3339Nano, replaySourceTime)
	if err != nil {
		t.Fatal(err)
	}
	const firstSequence uint64 = 1
	const secondSequence = firstSequence + 1
	const callDuration = time.Second
	for name, change := range map[string]func(*toolCallRecord){
		"sequence gap":       func(record *toolCallRecord) { record.Sequence = secondSequence + 1 },
		"duplicate sequence": func(record *toolCallRecord) { record.Sequence = firstSequence },
		"invalid start":      func(record *toolCallRecord) { record.StartedAt = "invalid" },
		"invalid completion": func(record *toolCallRecord) { record.Timestamp = "invalid" },
		"completion before start": func(record *toolCallRecord) {
			record.Timestamp = bridgekit.FormatTime(start.Add(-callDuration))
		},
		"incomplete response": func(record *toolCallRecord) { record.ResponseSHA256 = "" },
	} {
		t.Run(name, func(t *testing.T) {
			records := []toolCallRecord{
				replayRecord(start, start.Add(callDuration), firstSequence),
				replayRecord(start, start.Add(callDuration), secondSequence),
			}
			change(&records[len(records)-1])
			source := writeReplaySource(t, records, start.Add(callDuration), core.Evaluation{Status: core.StatusSucceeded})
			if plan, err := LoadReplaySource(source, replayTask, replayBenchmark, replayRevisions); err == nil || len(plan.Calls) != 0 {
				t.Fatalf("bad equal-start evidence accepted: plan=%+v error=%v", plan, err)
			}
		})
	}
}

func TestLoadReplaySourceRejectsUnrepresentableTiming(t *testing.T) {
	const earlyTimestamp = "0001-01-01T00:00:00Z"
	const lateTimestamp = "9999-01-01T00:00:00Z"
	early, err := time.Parse(time.RFC3339Nano, earlyTimestamp)
	if err != nil {
		t.Fatal(err)
	}
	late, err := time.Parse(time.RFC3339Nano, lateTimestamp)
	if err != nil {
		t.Fatal(err)
	}
	for name, records := range map[string][]toolCallRecord{
		"start offset": {replayRecord(early, early, 1), replayRecord(late, late, 2)},
		"final wait":   {replayRecord(early, early, 1)},
	} {
		t.Run(name, func(t *testing.T) {
			source := writeReplaySource(t, records, late, core.Evaluation{Status: core.StatusSucceeded})
			if plan, err := LoadReplaySource(source, replayTask, replayBenchmark, replayRevisions); err == nil || len(plan.Calls) != 0 {
				t.Fatalf("unrepresentable timing accepted: plan = %+v, error = %v", plan, err)
			}
		})
	}
}

func TestLoadReplaySourceKeepsFileRequestsAndRecordedFailure(t *testing.T) {
	start, err := time.Parse(time.RFC3339Nano, replaySourceTime)
	if err != nil {
		t.Fatal(err)
	}
	const gap = time.Second
	records := make([]toolCallRecord, 4)
	for index := range records {
		at := start.Add(time.Duration(index) * gap)
		records[index] = replayRecord(at, at.Add(gap), uint64(index+1))
	}
	records[0].Status, records[0].GRPCCode = "failed", "NotFound"
	records[1].OperationClass = kindFileRead
	records[1].MaxBytes = 1
	records[2].OperationClass = kindFileRead
	records[2].FirstLine, records[2].MaxLines = 2, 3
	records[3].OperationClass, records[3].Stdin = kindFileWrite, "body"
	records[3].StdinBytes = int64(len(records[3].Stdin))
	digest := sha256.Sum256([]byte(records[3].Stdin))
	records[3].SHA256 = hex.EncodeToString(digest[:])
	const finalWait = 2 * time.Second
	source := writeReplaySource(t, records, start.Add(time.Duration(len(records))*gap+finalWait), core.Evaluation{Status: core.StatusFailed})
	plan, err := LoadReplaySource(source, replayTask, replayBenchmark, replayRevisions)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Calls) != len(records) || plan.Calls[0].Operation != "Stat" || plan.Calls[0].ResponseCode != records[0].GRPCCode || plan.Calls[1].Operation != "ReadFile" || plan.Calls[1].MaxBytes != records[1].MaxBytes || plan.Calls[2].Operation != "ReadLines" || plan.Calls[2].FirstLine != records[2].FirstLine || plan.Calls[2].MaxLines != records[2].MaxLines || plan.Calls[3].Operation != "WriteFile" || string(plan.Calls[3].Body) != records[3].Stdin || plan.FinalWait != finalWait || plan.Evaluation.Status != core.StatusFailed {
		t.Fatalf("file request plan = %+v", plan)
	}
}

func TestLoadReplaySourceRejectsMissingFieldsAndUnsafeSourceFiles(t *testing.T) {
	start, err := time.Parse(time.RFC3339Nano, replaySourceTime)
	if err != nil {
		t.Fatal(err)
	}
	const callLength = time.Second
	for name, change := range map[string]func(string){
		"missing stdin":      func(source string) { deleteReplayRecordField(t, source, "stdin") },
		"missing started_at": func(source string) { deleteReplayRecordField(t, source, "started_at") },
		"partial final line": func(source string) {
			path := filepath.Join(source, "bridge", "tool-calls.jsonl")
			log, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, log[:len(log)-1], replayFileMode); err != nil {
				t.Fatal(err)
			}
		},
		"symlink log": func(source string) {
			path := filepath.Join(source, "bridge", "tool-calls.jsonl")
			other := filepath.Join(source, "other-log")
			log, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(other, log, replayFileMode); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(other, path); err != nil {
				t.Fatal(err)
			}
		},
		"public log": func(source string) {
			if err := os.Chmod(filepath.Join(source, "bridge", "tool-calls.jsonl"), 0o644); err != nil {
				t.Fatal(err)
			}
		},
		"missing result": func(source string) {
			if err := os.Remove(filepath.Join(filepath.Dir(source), "run-result.json")); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			source := writeReplaySource(t, []toolCallRecord{replayRecord(start, start.Add(callLength), 1)}, start.Add(callLength), core.Evaluation{Status: core.StatusSucceeded})
			change(source)
			plan, err := LoadReplaySource(source, replayTask, replayBenchmark, replayRevisions)
			if err == nil || len(plan.Calls) != 0 {
				t.Fatalf("unsafe replay source accepted: plan = %+v, error = %v", plan, err)
			}
		})
	}
}

func TestLoadReplaySourceAcceptsRecordedGRPCCalls(t *testing.T) {
	executor := newFakeExecutor(fstest.MapFS{"app/f": &fstest.MapFile{Data: []byte("x\n"), Mode: 0o600}})
	manager, client, endpoint := startBridge(t, executor, Options{CaptureReplay: true, OmitRawLog: true})
	for name, err := range callEveryRPC(client) {
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	stop(t, manager)
	log, err := os.ReadFile(endpoint.LogPaths[0])
	if err != nil {
		t.Fatal(err)
	}
	var records []toolCallRecord
	for _, line := range bytes.Split(bytes.TrimSpace(log), []byte{'\n'}) {
		var record toolCallRecord
		if err := json.Unmarshal(line, &record); err != nil {
			t.Fatal(err)
		}
		record.RunID, record.TaskID, record.SandboxID = replayRunID, replayTaskID, replaySandboxID
		records = append(records, record)
	}
	completed, err := time.Parse(time.RFC3339Nano, records[len(records)-1].Timestamp)
	if err != nil {
		t.Fatal(err)
	}
	source := writeReplaySource(t, records, completed, core.Evaluation{Status: core.StatusSucceeded})
	plan, err := LoadReplaySource(source, replayTask, replayBenchmark, replayRevisions)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Calls) != len(records) {
		t.Fatalf("recorded calls = %d, planned calls = %d", len(records), len(plan.Calls))
	}
	var operations []string
	for _, call := range plan.Calls {
		operations = append(operations, call.Operation)
	}
	if !slices.Equal(operations, []string{"Exec", "Stat", "ReadFile", "ReadLines", "WriteFile"}) {
		t.Fatalf("planned operations = %v", operations)
	}
}

func TestReplayCallsReplaysRecordedGRPCMethods(t *testing.T) {
	const callerDeadline = time.Minute
	const replayStep = 200 * time.Millisecond
	files := fstest.MapFS{"app/f": &fstest.MapFile{Data: []byte("x\n"), Mode: 0o600}}
	sourceTarget := newFakeExecutor(files)
	sourceManager := newTestManager(t, Options{CaptureReplay: true, OmitRawLog: true})
	sourceEndpoint, err := sourceManager.StartTarget(context.Background(), sourceTarget)
	if err != nil {
		t.Fatal(err)
	}
	sourceClient := dial(t, sourceEndpoint, withToolCallID("recorded-tool")...)
	for operation, callErr := range callEveryRPC(sourceClient) {
		if callErr != nil {
			t.Fatalf("record %s: %v", operation, callErr)
		}
	}
	stop(t, sourceManager)
	log, err := os.ReadFile(sourceEndpoint.LogPaths[0])
	if err != nil {
		t.Fatal(err)
	}
	var records []toolCallRecord
	for _, line := range bytes.Split(bytes.TrimSpace(log), []byte{'\n'}) {
		var record toolCallRecord
		if err := json.Unmarshal(line, &record); err != nil {
			t.Fatal(err)
		}
		record.RunID, record.TaskID, record.SandboxID = replayRunID, replayTaskID, replaySandboxID
		records = append(records, record)
	}
	completed, err := time.Parse(time.RFC3339Nano, records[len(records)-1].Timestamp)
	if err != nil {
		t.Fatal(err)
	}
	source := writeReplaySource(t, records, completed, core.Evaluation{Status: core.StatusSucceeded})
	plan, err := LoadReplaySource(source, replayTask, replayBenchmark, replayRevisions)
	if err != nil {
		t.Fatal(err)
	}
	// Separate dependent file calls so a fast replay cannot overtake its write.
	for index := range plan.Calls {
		plan.Calls[index].StartOffset = time.Duration(index) * replayStep
	}
	target := newFakeExecutor(fstest.MapFS{"app/f": &fstest.MapFile{Data: []byte("x\n"), Mode: 0o600}})
	manager, client, endpoint := startBridge(t, target, Options{CaptureReplay: true, SandboxID: "new-sandbox", OmitRawLog: true})
	ctx, cancel := context.WithTimeout(context.Background(), callerDeadline)
	defer cancel()
	if err := ReplayCalls(ctx, callerDeadline, client, plan); err != nil {
		t.Fatalf("ReplayCalls: %v", err)
	}
	stop(t, manager)
	commands, stdins, fileOps := target.snapshot()
	if len(commands) != 1 || commands[0].Args[len(commands[0].Args)-1] != "true" || len(stdins) != 1 || fileOps != len(plan.Calls)-len(commands) {
		t.Fatalf("replayed commands = %#v, stdin = %q, file calls = %d", commands, stdins, fileOps)
	}
	newLog, err := os.ReadFile(endpoint.LogPaths[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range bytes.Split(bytes.TrimSpace(newLog), []byte{'\n'}) {
		var record toolCallRecord
		if err := json.Unmarshal(line, &record); err != nil {
			t.Fatal(err)
		}
		if record.SandboxID != "new-sandbox" || record.RunID != target.RunID() || record.TaskID != target.TaskID() || record.ToolCallID != "recorded-tool" {
			t.Fatalf("replayed call identity = %+v", record.ToolCallRecord)
		}
	}
}

func TestLoadReplaySourceAcceptsCapturedEmptyExec(t *testing.T) {
	manager, client, endpoint := startBridge(t, newFakeExecutor(nil), Options{CaptureReplay: true, OmitRawLog: true})
	if _, err := client.Exec(context.Background(), &sandboxv1.ExecRequest{}); err != nil {
		t.Fatal(err)
	}
	stop(t, manager)
	log, err := os.ReadFile(endpoint.LogPaths[0])
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(bytes.TrimSpace(log), &fields); err != nil {
		t.Fatal(err)
	}
	if _, present := fields["command"]; present {
		t.Fatal("empty script unexpectedly appears in the recorded command field")
	}
	var record toolCallRecord
	if err := json.Unmarshal(bytes.TrimSpace(log), &record); err != nil {
		t.Fatal(err)
	}
	record.RunID, record.TaskID, record.SandboxID = replayRunID, replayTaskID, replaySandboxID
	completed, err := time.Parse(time.RFC3339Nano, record.Timestamp)
	if err != nil {
		t.Fatal(err)
	}
	source := writeReplaySource(t, []toolCallRecord{record}, completed, core.Evaluation{Status: core.StatusSucceeded})
	plan, err := LoadReplaySource(source, replayTask, replayBenchmark, replayRevisions)
	if err != nil || len(plan.Calls) != 1 || plan.Calls[0].Operation != "Exec" || plan.Calls[0].Script != "" {
		t.Fatalf("captured empty Exec = %+v, error = %v", plan, err)
	}
}

func TestLoadReplaySourceRejectsMissingOrNullRequestInputs(t *testing.T) {
	start, err := time.Parse(time.RFC3339Nano, replaySourceTime)
	if err != nil {
		t.Fatal(err)
	}
	const callLength = time.Second
	for name, change := range map[string]func(map[string]any){
		"missing Exec stdin bytes": func(record map[string]any) { delete(record, "stdin_bytes") },
		"null Exec stdin bytes":    func(record map[string]any) { record["stdin_bytes"] = nil },
		"null Exec stdin":          func(record map[string]any) { record["stdin"] = nil },
		"missing Exec command hash": func(record map[string]any) {
			delete(record, "command_hash")
		},
		"null write stdin": func(record map[string]any) {
			record["operation_class"] = kindFileWrite
			record["stdin"] = nil
			digest := sha256.Sum256(nil)
			record["sha256"] = hex.EncodeToString(digest[:])
		},
		"null write stdin bytes": func(record map[string]any) {
			record["operation_class"] = kindFileWrite
			record["stdin_bytes"] = nil
			digest := sha256.Sum256(nil)
			record["sha256"] = hex.EncodeToString(digest[:])
		},
	} {
		t.Run(name, func(t *testing.T) {
			record := replayRecord(start, start.Add(callLength), 1)
			record.OperationClass, record.Path, record.Command = kindExec, bridgekit.RemoteShellPath, "true"
			record.CommandHash = bridgekit.CommandHash(record.Command)
			record.Workdir = testWorkdir
			record.Argv = []string{bridgekit.RemoteShellPath, "-c", record.Command}
			source := writeReplaySource(t, []toolCallRecord{record}, start.Add(callLength), core.Evaluation{Status: core.StatusSucceeded})
			rewriteReplayRecord(t, source, change)
			plan, err := LoadReplaySource(source, replayTask, replayBenchmark, replayRevisions)
			if err == nil || len(plan.Calls) != 0 {
				t.Fatalf("incomplete request accepted: plan = %+v, error = %v", plan, err)
			}
		})
	}
}

func TestLoadReplaySourceRejectsInvalidEvaluationGrades(t *testing.T) {
	start, err := time.Parse(time.RFC3339Nano, replaySourceTime)
	if err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(map[string]any){
		"null score":     func(evaluation map[string]any) { evaluation["score"] = nil },
		"null reward":    func(evaluation map[string]any) { evaluation["reward"] = nil },
		"quoted score":   func(evaluation map[string]any) { evaluation["score"] = "0" },
		"boolean reward": func(evaluation map[string]any) { evaluation["reward"] = false },
		"out of range":   func(evaluation map[string]any) { evaluation["score"] = json.Number("1e1000") },
		"nonzero native not run": func(evaluation map[string]any) {
			evaluation["status"], evaluation["score"] = core.StatusNotRun, json.Number("0.25")
		},
		"nonzero native blocked": func(evaluation map[string]any) {
			evaluation["status"], evaluation["reward"] = core.StatusBlockedIsolation, json.Number("1")
		},
		"nonzero native disabled": func(evaluation map[string]any) {
			evaluation["status"], evaluation["reward"] = core.StatusNotEnabled, json.Number("1")
		},
		"alias cannot substitute for null grade": func(evaluation map[string]any) {
			evaluation["Score"], evaluation["score"] = json.Number("1"), nil
		},
		"underflowing native placeholder": func(evaluation map[string]any) {
			evaluation["status"], evaluation["reward"] = core.StatusNotRun, json.Number("1e-1000")
		},
	} {
		t.Run(name, func(t *testing.T) {
			source := writeReplaySource(t, nil, start, core.Evaluation{Status: core.StatusSucceeded})
			evaluation := map[string]any{"status": core.StatusSucceeded, "score": 0, "reward": 0}
			change(evaluation)
			writeReplayJSON(t, filepath.Join(filepath.Dir(source), "run-result.json"), map[string]any{
				"run_id": replayRunID, "tasks": []any{map[string]any{"task_id": replayTaskID, "evaluation": evaluation}},
			})
			plan, err := LoadReplaySource(source, replayTask, replayBenchmark, replayRevisions)
			if err == nil || len(plan.Calls) != 0 {
				t.Fatalf("invalid evaluation accepted: plan = %+v, error = %v", plan, err)
			}
		})
	}
}

func deleteReplayRecordField(t *testing.T, source, field string) {
	t.Helper()
	rewriteReplayRecord(t, source, func(record map[string]any) {
		if field == "stdin" {
			record["operation_class"] = kindFileWrite
			bodyDigest := sha256.Sum256(nil)
			record["sha256"] = hex.EncodeToString(bodyDigest[:])
		}
		delete(record, field)
	})
}

func rewriteReplayRecord(t *testing.T, source string, change func(map[string]any)) {
	t.Helper()
	path := filepath.Join(source, "bridge", "tool-calls.jsonl")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var record map[string]any
	if err := json.Unmarshal(bytes.TrimSpace(data), &record); err != nil {
		t.Fatal(err)
	}
	change(record)
	line, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	writeReplayRecordLine(t, source, line)
}

func writeReplayRecordLine(t *testing.T, source string, line []byte) {
	t.Helper()
	path := filepath.Join(source, "bridge", "tool-calls.jsonl")
	log := append(line, '\n')
	if err := os.WriteFile(path, log, replayFileMode); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(log)
	updateReplayMetadata(t, source, "tool_calls_bytes", len(log))
	updateReplayMetadata(t, source, "tool_calls_sha256", hex.EncodeToString(digest[:]))
}
