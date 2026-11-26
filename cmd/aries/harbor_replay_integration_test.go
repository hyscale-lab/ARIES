//go:build integration

package main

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
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	bridgegrpc "github.com/hyscale-lab/aries/pkg/bridge/grpc"
	"github.com/hyscale-lab/aries/pkg/config"
	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/moby/moby/api/types/events"
	"github.com/moby/moby/client"
)

const (
	harborFixtureImage = "docker.io/library/debian:12.9"
	harborFixtureRun   = "synthetic-harbor"
	harborFirst        = "task__first"
	harborLater        = "task__later"
	harborEmpty        = "task__empty"
	harborTrialOffset  = 250 * time.Millisecond
	harborStepOffset   = 2 * time.Second
	harborFinalWait    = 3 * time.Second
	harborTimingSlack  = time.Second
	harborTestTimeout  = 2 * time.Minute
	harborReadPath     = "/tmp/harbor-replay.txt"
	harborReadOffset   = 2
	harborReadLimit    = 1
	harborTargetLine   = "target\n"
)

func TestHarborConversionToCLIReplay(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), harborTestTimeout)
	defer cancel()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	versionsFile := filepath.Join(root, "configs", "versions.json")
	versions, err := config.LoadVersions(versionsFile)
	if err != nil {
		t.Fatal(err)
	}
	api, err := client.New()
	if err != nil {
		t.Skipf("Docker client unavailable: %v", err)
	}
	t.Cleanup(func() { _ = api.Close() })
	for _, image := range []string{versions.Bridge.Image, harborFixtureImage} {
		if _, err := api.ImageInspect(ctx, image); err != nil {
			t.Skipf("Docker or fixture image %q unavailable: %v", image, err)
		}
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 is required to convert the Harbor fixture")
	}

	dir := t.TempDir()
	input, source := filepath.Join(dir, "harbor"), filepath.Join(dir, "source")
	emptySource := filepath.Join(dir, "checked-source")
	runHarborFixtureCommand(t, ctx, python, "testdata/harbor_replay.py", input)
	converter := filepath.Join(root, "scripts", "convert_harbor.py")
	runHarborFixtureCommand(t, ctx, python, converter, "--harbor-run", input, "--output-dir", source, "--drop-response-check")
	runHarborFixtureCommand(t, ctx, python, converter, "--harbor-trial", filepath.Join(input, harborEmpty), "--output-dir", emptySource)

	catalog := filepath.Join(dir, "catalog")
	taskDir := filepath.Join(catalog, "task")
	if err := os.MkdirAll(filepath.Join(taskDir, "tests"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeHarborFile(t, filepath.Join(taskDir, "instruction.md"), []byte("Synthetic replay fixture.\n"))
	writeHarborFile(t, filepath.Join(taskDir, "tests", "test.sh"), []byte("#!/bin/sh\nexit 1\n"))
	writeHarborFile(t, filepath.Join(taskDir, "task.toml"), []byte(fmt.Sprintf(`schema_version = "1.1"
[task]
name = "terminal-bench/task"
[agent]
timeout_sec = 60
[verifier]
timeout_sec = 60
[environment]
build_timeout_sec = 60
docker_image = %q
cpus = 1
memory_mb = 256
storage_mb = 1024
`, harborFixtureImage)))
	runHarborFixtureCommand(t, ctx, "git", "-C", catalog, "init", "-q")
	runHarborFixtureCommand(t, ctx, "git", "-C", catalog, "add", ".")
	runHarborFixtureCommand(t, ctx, "git", "-C", catalog, "-c", "user.name=ARIES", "-c", "user.email=fixture@example.invalid",
		"-c", "commit.gpgSign=false", "-c", "core.hooksPath=/dev/null", "commit", "-qm", "Add synthetic task")
	revision := strings.TrimSpace(runHarborFixtureCommand(t, ctx, "git", "-C", catalog, "rev-parse", "HEAD"))
	versions.TerminalBench2.Revision = revision
	versionsFile = filepath.Join(dir, "versions.json")
	writeHarborJSON(t, versionsFile, versions)

	task := core.Task{ID: "task", Environment: core.Environment{Image: harborFixtureImage}}
	revisions := map[string]string{"revision": revision}
	checkHarborSchedule(t, ctx, source, task, revisions, []string{harborFirst, harborLater, harborEmpty}, false)
	checkHarborSchedule(t, ctx, filepath.Join(source, harborLater), task, revisions, []string{harborLater}, false)
	checkHarborSchedule(t, ctx, emptySource, task, revisions, []string{harborEmpty}, true)

	binary := filepath.Join(dir, "aries")
	runHarborFixtureCommand(t, ctx, "go", "build", "-o", binary, ".")
	bridgeBinary, err := os.ReadFile(filepath.Join(root, "bin", "aries-bridge"))
	if err != nil {
		t.Skipf("run make bridge-image to prepare the bridge executable: %v", err)
	}
	writeHarborFile(t, filepath.Join(dir, "aries-bridge"), bridgeBinary)
	for _, tc := range []struct {
		name, source    string
		occurrences     []string
		check, rejected bool
	}{
		{name: "whole", source: "source", occurrences: []string{harborFirst, harborLater, harborEmpty}},
		{name: "one", source: filepath.Join("source", harborLater), occurrences: []string{harborLater}},
		{name: "checked-empty", source: "checked-source", occurrences: []string{harborEmpty}, check: true},
		{name: "checked-rejects-unchecked", source: "source", check: true, rejected: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := map[string]string{"backend": "docker"}
			output := filepath.Join(dir, tc.name)
			profile := output + ".json"
			const concurrency = 2
			writeHarborJSON(t, profile, map[string]any{
				"name": "harbor-fixture", "versions_file": versionsFile, "overrides_file": "",
				"benchmark":  map[string]any{"type": "terminalbench2", "root": catalog, "tasks": []string{task.ID}},
				"sandbox":    map[string]any{"deployment": target},
				"bridge":     map[string]any{"deployment": target, "type": "hermes-grpc", "mode": "managed"},
				"replay":     map[string]any{"deployment": target, "source": tc.source, "response_check": tc.check},
				"execution":  map[string]int{"concurrency": concurrency},
				"output_dir": output,
			})
			var stderr bytes.Buffer
			command := exec.CommandContext(ctx, binary, profile)
			command.Dir, command.Stderr = root, &stderr
			started := time.Now()
			stdout, err := command.Output()
			finished := time.Now()
			if tc.rejected {
				var exit *exec.ExitError
				if !errors.As(err, &exit) || !strings.Contains(stderr.String(), "export response_check is false") {
					t.Fatalf("checked CLI preflight: %v\n%s", err, &stderr)
				}
				if len(stdout) != 0 {
					t.Fatalf("rejected source published a result: %s", stdout)
				}
				entries, err := os.ReadDir(output)
				if err != nil {
					t.Fatal(err)
				}
				for _, entry := range entries {
					checkHarborDockerCleanup(t, api, entry.Name())
				}
				return
			}
			if err != nil {
				t.Fatalf("aries exit: %v\n%s\n%s", err, stdout, &stderr)
			}
			var result struct {
				core.RunResult
				SavedTasks []struct {
					core.TaskResult
					Grade map[string]json.RawMessage `json:"evaluation"`
				} `json:"tasks"`
			}
			if err := json.Unmarshal(stdout, &result); err != nil {
				t.Fatalf("decode aries output: %v\n%s", err, &stderr)
			}
			if result.RunID == "" || result.RunID == harborFixtureRun {
				t.Fatalf("invalid execution run ID %q", result.RunID)
			}
			t.Cleanup(func() { checkHarborDockerCleanup(t, api, result.RunID) })
			runDir := filepath.Join(output, result.RunID)
			saved, err := os.ReadFile(filepath.Join(runDir, "run-result.json"))
			if err != nil || !bytes.Equal(saved, stdout) {
				t.Fatalf("saved result differs from stdout: %v", err)
			}
			if result.Infrastructure == nil || result.Infrastructure.Cleanup.Status != core.StatusSucceeded ||
				result.Infrastructure.Error != "" || result.Summary.EvaluationsRun != 0 ||
				len(result.SavedTasks) != len(tc.occurrences) {
				t.Fatalf("unexpected run result: %s", saved)
			}
			sandboxes := map[string]bool{}
			callerCompleted := readHarborCallerCompletions(t, ctx, api, result.RunID, started, finished)
			for i, got := range result.SavedTasks {
				id := tc.occurrences[i]
				checkHarborGrade(t, id, got.Grade)
				if got.Replay == nil || got.Replay.Status != core.StatusSucceeded || got.Harness.Status != core.StatusNotStarted ||
					!got.Isolation.CallerStopped || !got.Isolation.BridgeRevoked || got.Cleanup.Status != core.StatusSucceeded ||
					got.Error != "" {
					t.Fatalf("%s: invalid replay or lifecycle: %+v, replay: %+v", id, got, got.Replay)
				}
				wantResponses := "skipped"
				if tc.check {
					wantResponses = "available"
				}
				if got.Replay.Responses == nil || got.Replay.Responses.Status != wantResponses || len(got.Replay.Responses.Calls) != 0 {
					t.Fatalf("%s: response checks = %+v, want %s and no calls", id, got.Replay.Responses, wantResponses)
				}
				bridge := filepath.Join(runDir, got.TaskID, "bridge")
				var runtime struct{ TargetRuntimeID string }
				readHarborJSON(t, filepath.Join(bridge, "runtime.json"), &runtime)
				if runtime.TargetRuntimeID == "" || sandboxes[runtime.TargetRuntimeID] {
					t.Fatalf("%s: no fresh sandbox identity: %q", id, runtime.TargetRuntimeID)
				}
				sandboxes[runtime.TargetRuntimeID] = true
				checkHarborStarts(t, filepath.Join(bridge, "tool-calls.jsonl"), got.Replay.Timing, id == harborEmpty, callerCompleted[got.TaskID])
			}
		})
	}
}

func checkHarborSchedule(t *testing.T, ctx context.Context, source string, task core.Task, revisions map[string]string, ids []string, check bool) {
	t.Helper()
	selected, err := bridgegrpc.PreflightReplaySourceWithResponseCheck(ctx, source, []core.Task{task}, "terminalbench2", revisions, nil, check)
	if err != nil {
		t.Fatal(err)
	}
	if len(selected.Occurrences) != len(ids) {
		t.Fatalf("selected %d occurrences, want %d", len(selected.Occurrences), len(ids))
	}
	for i, id := range ids {
		plan, err := selected.Load(ctx, i)
		if err != nil {
			t.Fatal(err)
		}
		if plan.SourceTaskID != id || plan.ATIF == nil {
			t.Fatalf("invalid ATIF source identity: %+v", plan)
		}
		if id == harborEmpty {
			if len(plan.Calls) != 0 || plan.ATIF.SourceAt != nil {
				t.Fatal("zero-call trial has a call schedule")
			}
			continue
		}
		const callCount = 4
		const readIndex = callCount - 2
		if len(plan.Calls) != callCount || plan.Calls[0].StepTargetAt == nil || plan.Calls[1].StepTargetAt != nil ||
			plan.Calls[readIndex].StepTargetAt != nil || plan.Calls[callCount-1].StepTargetAt == nil || plan.ATIF.SourceAt == nil {
			t.Fatalf("%s: invalid step schedule: %+v", id, plan)
		}
		read := plan.Calls[readIndex]
		if read.ToolCallID != "read" || read.Operation != "ReadLines" || read.Path != harborReadPath ||
			read.FirstLine != harborReadOffset || read.MaxLines != harborReadLimit || read.MaxLineBytes != 0 {
			t.Fatalf("%s: incorrect read window: %+v", id, read)
		}
		first, last := *plan.Calls[0].StepTargetAt, *plan.Calls[callCount-1].StepTargetAt
		var offset time.Duration
		if len(ids) > 1 && id == harborLater {
			offset = harborTrialOffset
		}
		if first.Sub(*plan.ATIF.SourceAt) != offset || last.Sub(first) != harborStepOffset || plan.ATIF.PhaseEnd.Sub(last) != harborFinalWait {
			t.Fatalf("%s: wrong source-clock mapping: %+v", id, plan.ATIF)
		}
	}
}

func readHarborCallerCompletions(t *testing.T, ctx context.Context, api *client.Client, runID string, since, until time.Time) map[string]time.Time {
	t.Helper()
	eventCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	stream := api.Events(eventCtx, client.EventsListOptions{
		Since: since.Format(time.RFC3339Nano), Until: until.Format(time.RFC3339Nano),
		Filters: make(client.Filters).
			Add("type", string(events.ContainerEventType)).
			Add("label", "aries.component=replay-caller", "aries.run="+runID).
			Add("event", string(events.ActionArchivePath), string(events.ActionDestroy)),
	})
	archives, completed := map[string]time.Time{}, map[string]time.Time{}
	for {
		select {
		case event := <-stream.Messages:
			if event.Actor.Attributes["aries.run"] != runID || event.Actor.Attributes["aries.component"] != "replay-caller" {
				continue
			}
			switch event.Action {
			case events.ActionArchivePath:
				archives[event.Actor.ID] = time.Unix(0, event.TimeNano)
			case events.ActionDestroy:
				// The last successful archive read is the caller result, before Stop.
				completed[event.Actor.Attributes["aries.task"]] = archives[event.Actor.ID]
			}
		case err := <-stream.Err:
			if err != io.EOF {
				t.Fatalf("read replay caller events: %v", err)
			}
			return completed
		case <-eventCtx.Done():
			t.Fatal(eventCtx.Err())
		}
	}
}

func checkHarborStarts(t *testing.T, audit string, timing *core.ReplayTiming, empty bool, callerCompleted time.Time) {
	t.Helper()
	if timing == nil || timing.Status != "unavailable" || timing.Reason != "ATIF has no recorded per-call start times" || len(timing.Calls) != 0 {
		t.Fatalf("unexpected ATIF timing: %+v", timing)
	}
	data, err := os.ReadFile(audit)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"write", "verify", "read", "last"}
	if empty {
		want = nil
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	var firstStart, priorStepEnd, lastStart, completed time.Time
	for index, id := range want {
		var call struct {
			Sequence  int       `json:"replay_source_sequence"`
			ID        string    `json:"tool_call_id"`
			Started   time.Time `json:"started_at"`
			Completed time.Time `json:"timestamp"`
			ExitCode  *int      `json:"exit_code"`
			Status    string    `json:"status"`
			GRPCCode  string    `json:"grpc_code"`
			Class     string    `json:"operation_class"`
			Path      string    `json:"path"`
			FirstLine int64     `json:"first_line"`
			MaxLines  int64     `json:"max_lines"`
			Total     *int64    `json:"total_lines"`
			Size      int       `json:"stdout_bytes"`
			Digest    string    `json:"sha256"`
		}
		if err := decoder.Decode(&call); err != nil {
			t.Fatal(err)
		}
		const firstSequence = 1
		if call.Sequence != index+firstSequence || call.ID != id || call.Started.IsZero() || call.Started.Before(completed) ||
			call.Completed.Before(call.Started) || call.Status != "completed" || call.GRPCCode != "OK" {
			t.Fatalf("finalized call %q did not complete in order: %+v", id, call)
		}
		if id == "read" {
			digest := sha256.Sum256([]byte(harborTargetLine))
			if call.Class != "read" || call.Path != harborReadPath || call.FirstLine != harborReadOffset ||
				call.MaxLines != harborReadLimit || call.Total == nil || *call.Total != harborReadOffset ||
				call.Size != len(harborTargetLine) || call.Digest != hex.EncodeToString(digest[:]) {
				t.Fatalf("finalized read does not match the target window: %+v", call)
			}
		} else if call.Class != "exec" || call.ExitCode == nil || *call.ExitCode != 0 {
			t.Fatalf("finalized Bash call %q did not exit successfully: %+v", id, call)
		}
		if index == 0 {
			firstStart = call.Started
		}
		if index == len(want)-firstSequence {
			priorStepEnd, lastStart = completed, call.Started
		}
		completed = call.Completed
	}
	if err := decoder.Decode(new(json.RawMessage)); err != io.EOF {
		t.Fatalf("finalized audit has extra call evidence: %v", err)
	}
	if empty {
		return
	}
	// Bridge admission follows the caller clock; allow for staging and delivery delay.
	stepTarget := firstStart.Add(harborStepOffset)
	phaseEnd := stepTarget.Add(harborFinalWait)
	if priorStepEnd.After(stepTarget.Add(-harborTimingSlack)) || lastStart.Before(stepTarget.Add(-harborTimingSlack)) {
		t.Errorf("timed step: previous end %v, admission %v, approximate target %v", priorStepEnd, lastStart, stepTarget)
	}
	if completed.After(phaseEnd.Add(-harborTimingSlack)) || callerCompleted.Before(completed) || callerCompleted.Before(phaseEnd.Add(-harborTimingSlack)) {
		t.Errorf("phase end: last call end %v, caller result read %v, approximate target %v", completed, callerCompleted, phaseEnd)
	}
}

func checkHarborGrade(t *testing.T, id string, fields map[string]json.RawMessage) {
	t.Helper()
	want := map[string]string{"source_run_id": `"` + harborFixtureRun + `"`, "source_task_id": `"` + id + `"`}
	switch id {
	case harborFirst:
		want["score"], want["reward"] = "0", "1"
	case harborLater:
		want["reward"] = "0"
	}
	gradeStatus := `"unavailable"`
	if want["reward"] != "" {
		gradeStatus, want["reused"] = `"succeeded"`, "true"
	}
	want["status"] = gradeStatus
	got := map[string]string{}
	for _, key := range []string{"source_run_id", "source_task_id", "score", "reward", "reused", "status"} {
		if value, ok := fields[key]; ok {
			got[key] = string(value)
		}
	}
	if !maps.Equal(got, want) {
		t.Fatalf("%s: saved grade = %v, want %v", id, got, want)
	}
}

func checkHarborDockerCleanup(t *testing.T, api *client.Client, runID string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), harborTestTimeout)
	defer cancel()
	filter := make(client.Filters).Add("label", "aries.run="+runID)
	containers, err := api.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: filter})
	if err != nil || len(containers.Items) != 0 {
		t.Errorf("run containers remain or could not be checked: %+v, %v", containers.Items, err)
	}
	networks, err := api.NetworkList(ctx, client.NetworkListOptions{Filters: filter})
	if err != nil || len(networks.Items) != 0 {
		t.Errorf("run networks remain or could not be checked: %+v, %v", networks.Items, err)
	}
}

func runHarborFixtureCommand(t *testing.T, ctx context.Context, command string, args ...string) string {
	t.Helper()
	output, err := exec.CommandContext(ctx, command, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v: %v\n%s", command, args, err, output)
	}
	return string(output)
}

func readHarborJSON(t *testing.T, path string, into any) {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(content, into); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}

func writeHarborJSON(t *testing.T, path string, value any) {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	writeHarborFile(t, path, data)
}

func writeHarborFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}
