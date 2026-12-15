package fdbv3

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/runner"
)

const (
	// The evaluation sandbox's layout: upstream's released results layout
	// under workDir, with the ARIES inputs beside it.
	evalWorkDir = "/fdbv3/work"
	// upstreamJudgeModel is the model every upstream judge request names;
	// image/aries_eval.py sends those requests to the profile's judge.
	upstreamJudgeModel = "gpt-4o"
	// judgeFailuresMarker prefixes the failed judge request count that
	// image/aries_eval.py prints.
	judgeFailuresMarker = "aries_judge_failed_calls="
	evalResultsDir      = evalWorkDir + "/fdb_v3_data_released"
	evalResponsePath    = evalWorkDir + "/response.wav"
	evalCallsPath       = evalWorkDir + "/tool_calls.jsonl"
	evalParamsPath      = evalWorkDir + "/params.json"
	evalProgramPath     = "/opt/fdbv3/aries_eval.py"
	evalPython          = "/usr/local/bin/python3"
	evalRoom            = "aries-fdbv3"
	maxReportBytes      = 16 << 20
	maxEvaluatorLog     = 8 << 20
	evaluationTimeout   = 30 * time.Minute
)

var evaluationArtifactNames = []string{
	"tool_calls.jsonl",
	"response_window.wav",
	"result_" + provider + ".json",
	provider + "_evaluation_report.json",
	provider + "_pass_rate_report.json",
	provider + "_latency_report.json",
	"evaluator_stdout.log",
	"evaluator_stderr.log",
	evaluationArtifactName,
}

// evaluationArtifactName is the ARIES summary Evaluate writes last.
const evaluationArtifactName = "fdbv3_evaluation.json"

// Evaluate scores the example with no recorded response, as silence. Runner
// calls EvaluateResponse instead, since Benchmark is a ResponseEvaluator.
func (b *Benchmark) Evaluate(ctx context.Context, task core.Task, sandbox runner.Sandbox, sandboxes runner.EvaluationSandboxes) (core.Evaluation, error) {
	return b.EvaluateResponse(ctx, task, sandbox, sandboxes, nil)
}

// EvaluateResponse reproduces upstream's post-inference pipeline for one example
// after both isolation gates: it takes the tool server's call log from the
// task sandbox and the harness's recorded response, then runs upstream's
// pinned process_single, evaluate_tool_calls.py, evaluate_pass_rate.py and
// analyze_tool_latency.py in a fresh evaluation sandbox (image/aries_eval.py).
// Score and Reward are upstream's strict pass (1 or 0); the continuous
// metrics and latencies are in fdbv3_evaluation.json. A failed harness still
// gets scored: no response is scored as silence, as upstream records zeros
// when the agent never speaks.
func (b *Benchmark) EvaluateResponse(ctx context.Context, task core.Task, sandbox runner.Sandbox, sandboxes runner.EvaluationSandboxes, response *core.Response) (core.Evaluation, error) {
	started := time.Now()
	evaluation := core.Evaluation{Status: core.StatusFailed, VerifierStatus: core.StatusFailed}
	finish := func(err error) (core.Evaluation, error) {
		evaluation.Duration = time.Since(started)
		if err != nil {
			evaluation.Error = b.scrub(err.Error())
			err = errors.New(evaluation.Error)
		}
		return evaluation, err
	}
	if sandbox == nil {
		return finish(errors.New("fdbv3 evaluator requires the task sandbox"))
	}
	if sandboxes == nil {
		return finish(errors.New("fdbv3 evaluator requires fresh evaluation sandboxes"))
	}
	b.mu.RLock()
	details, loaded := b.details[task.ID]
	evalImage := b.images.eval
	b.mu.RUnlock()
	if !loaded || evalImage == "" {
		return finish(fmt.Errorf("fdbv3 task %q was not loaded by Tasks", task.ID))
	}
	manifest, err := readManifest(b.root, b.pins)
	if err != nil {
		return finish(err)
	}
	for _, path := range []string{details.inputPath, details.metadataPath} {
		relative, err := filepath.Rel(mustAbs(b.root), path)
		if err != nil {
			return finish(err)
		}
		if err := manifest.verify(b.root, filepath.ToSlash(relative)); err != nil {
			return finish(fmt.Errorf("reverify fdbv3 example before evaluation: %w", err))
		}
	}

	artifactDir := filepath.Join(b.outputDir, task.ID, "evaluation")
	if err := os.MkdirAll(artifactDir, 0o700); err != nil {
		return finish(fmt.Errorf("create evaluator artifact directory: %w", err))
	}
	paths := make(map[string]string, len(evaluationArtifactNames))
	for _, name := range evaluationArtifactNames {
		paths[name] = filepath.Join(artifactDir, name)
		if err := os.Remove(paths[name]); err != nil && !errors.Is(err, os.ErrNotExist) {
			return finish(fmt.Errorf("remove stale evaluator artifact: %w", err))
		}
	}
	var notes []string

	// The call log: absent means the agent called no tool.
	downloaded := filepath.Join(artifactDir, ".tool_calls.raw")
	defer os.Remove(downloaded)
	var calls []toolCall
	switch err := downloadLimited(ctx, sandbox, callLogPath, downloaded, maxCallLogBytes); {
	case errors.Is(err, runner.ErrNotFound):
		notes = append(notes, "the tool server logged no calls")
	case err != nil:
		return finish(fmt.Errorf("download fdbv3 tool call log: %w", err))
	default:
		if calls, err = parseCallLog(downloaded); err != nil {
			return finish(err)
		}
	}
	if err := writeCallLog(paths["tool_calls.jsonl"], calls); err != nil {
		return finish(fmt.Errorf("write tool call log: %w", err))
	}

	window, err := writeResponseWindow(response, details.input, paths["response_window.wav"])
	if err != nil {
		return finish(err)
	}
	if window.Note != "" {
		notes = append(notes, window.Note)
	}
	var streamStart any
	if window.StreamStart != nil {
		streamStart = float64(window.StreamStart.UnixNano()) / 1e9
	}
	judgeModel := ""
	if b.judge != nil {
		judgeModel = b.judge.model
	}
	params, err := json.Marshal(map[string]any{
		"work_dir": evalWorkDir, "example_folder": details.folder, "provider": provider, "room": evalRoom,
		"stream_start_time": streamStart, "target_samples": recordingWindow(details.input), "use_llm": b.judge != nil,
		"judge_model": judgeModel, "calls_path": evalCallsPath, "response_path": evalResponsePath,
	})
	if err != nil {
		return finish(err)
	}
	paramsPath := filepath.Join(artifactDir, ".params.json")
	defer os.Remove(paramsPath)
	if err := os.WriteFile(paramsPath, params, 0o600); err != nil {
		return finish(err)
	}

	fresh, err := sandboxes.Start(ctx, core.Environment{
		Image: evalImage, Workdir: evalWorkDir, CPU: 4, MemoryMB: 8192,
		// Only upstream's judge needs the network; ASR runs offline.
		AllowNetwork: b.judge != nil,
	})
	if err != nil {
		return finish(fmt.Errorf("start fdbv3 evaluation sandbox: %w", err))
	}
	if _, ok := fresh.(runner.LimitedDownloader); !ok {
		return finish(errors.New("fdbv3 evaluation requires bounded sandbox downloads"))
	}
	exampleDir := evalResultsDir + "/" + details.folder
	if result, err := fresh.Exec(ctx, core.Command{Path: "/bin/mkdir", Args: []string{"-p", "--", exampleDir}}); err != nil || result.ExitCode != 0 {
		return finish(fmt.Errorf("create evaluator results directory: %v (exit %d)", err, result.ExitCode))
	}
	for _, upload := range []struct{ source, destination string }{
		{details.inputPath, exampleDir + "/input.wav"},
		{details.metadataPath, exampleDir + "/metadata.json"},
		{paths["response_window.wav"], evalResponsePath},
		{paths["tool_calls.jsonl"], evalCallsPath},
		{paramsPath, evalParamsPath},
	} {
		if err := fresh.Upload(ctx, upload.source, upload.destination); err != nil {
			return finish(fmt.Errorf("upload %s to evaluation sandbox: %w", filepath.Base(upload.destination), err))
		}
	}

	command := core.Command{
		Path: evalPython, Args: []string{"-I", evalProgramPath, "--params", evalParamsPath},
		Dir: evalWorkDir, Timeout: evaluationTimeout, OutputLimitBytes: maxEvaluatorLog,
	}
	if b.judge != nil {
		command.Env = map[string]string{"OPENAI_API_KEY": string(b.judge.apiKey), "OPENAI_BASE_URL": b.judge.baseURL}
	}
	result, execErr := fresh.Exec(ctx, command)
	for name, output := range map[string]string{"evaluator_stdout.log": result.Stdout, "evaluator_stderr.log": result.Stderr} {
		if err := os.WriteFile(paths[name], []byte(b.scrub(output)), 0o600); err != nil {
			return finish(fmt.Errorf("write %s: %w", name, err))
		}
	}
	evaluation.LogPaths = []string{paths["tool_calls.jsonl"], paths["response_window.wav"], paths["evaluator_stdout.log"], paths["evaluator_stderr.log"]}
	if execErr != nil {
		return finish(fmt.Errorf("run fdbv3 evaluator: %w", execErr))
	}
	if result.ExitCode != 0 {
		return finish(fmt.Errorf("fdbv3 evaluator exited with code %d (see evaluator_stderr.log)", result.ExitCode))
	}
	for name, source := range map[string]string{
		"result_" + provider + ".json":       exampleDir + "/result_" + provider + ".json",
		provider + "_evaluation_report.json": evalWorkDir + "/" + provider + "_evaluation_report.json",
		provider + "_pass_rate_report.json":  evalWorkDir + "/" + provider + "_pass_rate_report.json",
		provider + "_latency_report.json":    evalWorkDir + "/" + provider + "_latency_report.json",
	} {
		if err := downloadLimited(ctx, fresh, source, paths[name], maxReportBytes); err != nil {
			return finish(fmt.Errorf("download %s: %w", name, err))
		}
	}
	evaluation.LogPaths = make([]string, 0, len(evaluationArtifactNames))
	for _, name := range evaluationArtifactNames {
		if name != evaluationArtifactName {
			evaluation.LogPaths = append(evaluation.LogPaths, paths[name])
		}
	}

	failedJudgeCalls, err := judgeFailures(result.Stdout, b.judge != nil)
	if err != nil {
		return finish(err)
	}
	artifact, err := b.summarize(details, paths, window, len(calls), failedJudgeCalls, notes)
	if err != nil {
		return finish(err)
	}
	content, err := json.MarshalIndent(artifact, "", "  ")
	if err != nil {
		return finish(err)
	}
	if err := os.WriteFile(paths[evaluationArtifactName], append(content, '\n'), 0o600); err != nil {
		return finish(fmt.Errorf("write fdbv3 evaluation artifact: %w", err))
	}
	// Listed only once it exists, so a failed evaluation names no missing file.
	evaluation.LogPaths = append(evaluation.LogPaths, paths[evaluationArtifactName])
	if artifact.Passed {
		evaluation.Score, evaluation.Reward = 1, 1
		evaluation.Status, evaluation.VerifierStatus = core.StatusSucceeded, core.StatusSucceeded
	}
	return finish(nil)
}

// judgeFailures reads the count of failed judge requests that the evaluator
// prints after the upstream scripts when the judge is on.
func judgeFailures(stdout string, judged bool) (int, error) {
	if !judged {
		return 0, nil
	}
	for _, line := range strings.Split(stdout, "\n") {
		if count, ok := strings.CutPrefix(strings.TrimSpace(line), judgeFailuresMarker); ok {
			n, err := strconv.Atoi(count)
			if err != nil || n < 0 {
				return 0, fmt.Errorf("fdbv3 evaluator reported an invalid judge failure count %q", count)
			}
			return n, nil
		}
	}
	return 0, errors.New("fdbv3 evaluator did not report its judge failures")
}

// scrub removes the judge key from evaluator output and errors.
func (b *Benchmark) scrub(text string) string {
	if b.judge == nil || len(b.judge.apiKey) == 0 {
		return text
	}
	return strings.ReplaceAll(text, string(b.judge.apiKey), "[REDACTED]")
}

func downloadLimited(ctx context.Context, sandbox runner.Sandbox, source, destination string, limit int64) error {
	downloader, ok := sandbox.(runner.LimitedDownloader)
	if !ok {
		return errors.New("sandbox does not support bounded downloads")
	}
	return downloader.DownloadLimit(ctx, source, destination, limit)
}

func mustAbs(path string) string {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	return absolute
}

// readScenarioID reads metadata.json's scenario id.
func readScenarioID(name string) (string, error) {
	content, err := readBounded(name, 1<<20)
	if err != nil {
		return "", fmt.Errorf("read metadata.json: %w", err)
	}
	var metadata struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(content, &metadata); err != nil {
		return "", fmt.Errorf("decode metadata.json: %w", err)
	}
	return metadata.ID, nil
}

func readBounded(name string, limit int64) ([]byte, error) {
	info, err := os.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", name)
	}
	if info.Size() > limit {
		return nil, fmt.Errorf("%s exceeds %d bytes", name, limit)
	}
	return os.ReadFile(name)
}

// decodeReport reads one bounded JSON report the evaluator produced.
func decodeReport(name string, destination any) error {
	content, err := readBounded(name, maxReportBytes)
	if err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(content))
	if err := decoder.Decode(destination); err != nil {
		return fmt.Errorf("decode %s: %w", filepath.Base(name), err)
	}
	return nil
}
