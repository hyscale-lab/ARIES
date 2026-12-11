package fdbv3

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hyscale-lab/aries/pkg/core"
)

func TestParseCallLogBoundsAndShape(t *testing.T) {
	write := func(content string) string {
		path := filepath.Join(t.TempDir(), "calls.jsonl")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	valid := `{"function":"search_flights","args":{"destination":"Tokyo","date":"July 15"},"timestamp_start":1796617403.49,"timestamp_end":1796617403.50}` + "\n\n" +
		`{"function":"search_products","args":{"query":"headphones","max_price":null},"timestamp_start":1796617404,"timestamp_end":1796617404}` + "\n"
	calls, err := parseCallLog(write(valid))
	if err != nil || len(calls) != 2 || calls[0].Function != "search_flights" || calls[1].TimestampStart != 1796617404 {
		t.Fatalf("calls = %#v, %v", calls, err)
	}
	// Re-written lines keep upstream's call shape for the evaluator.
	out := filepath.Join(t.TempDir(), "out.jsonl")
	if err := writeCallLog(out, calls); err != nil {
		t.Fatal(err)
	}
	if again, err := parseCallLog(out); err != nil || len(again) != 2 || string(again[1].Args) != `{"query":"headphones","max_price":null}` {
		t.Fatalf("round trip = %#v, %v", again, err)
	}
	for name, content := range map[string]string{
		"unknown tool":     `{"function":"rm_rf","args":{},"timestamp_start":1,"timestamp_end":1}`,
		"array args":       `{"function":"track_order","args":[1],"timestamp_start":1,"timestamp_end":1}`,
		"missing args":     `{"function":"track_order","timestamp_start":1,"timestamp_end":1}`,
		"reversed times":   `{"function":"track_order","args":{},"timestamp_start":2,"timestamp_end":1}`,
		"zero time":        `{"function":"track_order","args":{},"timestamp_start":0,"timestamp_end":1}`,
		"extra field":      `{"function":"track_order","args":{},"timestamp_start":1,"timestamp_end":1,"result":{}}`,
		"truncated":        `{"function":"track_order","args":{`,
		"two records":      `{"function":"track_order","args":{},"timestamp_start":1,"timestamp_end":1}{"function":"track_order","args":{},"timestamp_start":1,"timestamp_end":1}`,
		"extra brace":      `{"function":"track_order","args":{},"timestamp_start":1,"timestamp_end":1}}`,
		"extra bracket":    `{"function":"track_order","args":{},"timestamp_start":1,"timestamp_end":1}]`,
		"trailing value":   `{"function":"track_order","args":{},"timestamp_start":1,"timestamp_end":1} 7`,
		"oversized line":   `{"function":"track_order","args":{"order_id":"` + strings.Repeat("x", maxCallLogLine) + `"},"timestamp_start":1,"timestamp_end":1}`,
		"too many records": strings.Repeat(`{"function":"track_order","args":{},"timestamp_start":1,"timestamp_end":1}`+"\n", maxCallLogLines+1),
	} {
		if _, err := parseCallLog(write(content)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func readPCM16(t *testing.T, path string) (int, []int16) {
	t.Helper()
	info, err := readWAVInfo(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.channels != 1 || info.bits != 16 {
		t.Fatalf("window WAV = %#v", info)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	samples := make([]int16, info.frames)
	for index := range samples {
		samples[index] = int16(binary.LittleEndian.Uint16(content[info.dataOffset+int64(index)*2:]))
	}
	return info.sampleRate, samples
}

func TestRecordingWindowMatchesUpstream(t *testing.T) {
	// livekit_inference: duration = samples at 48 kHz / 48000, window =
	// int(duration * 24000). A 16 kHz input is converted to 48 kHz first.
	for _, testCase := range []struct {
		rate   int
		frames int64
		want   int
	}{
		{48000, 2200320, 1100160},
		{48000, 48001, 24000},
		{16000, 16001, 24001},
		{44100, 44100, 24000},
	} {
		if got := recordingWindow(wavInfo{sampleRate: testCase.rate, frames: testCase.frames}); got != testCase.want {
			t.Errorf("recordingWindow(%d frames at %d) = %d, want %d", testCase.frames, testCase.rate, got, testCase.want)
		}
	}
}

func TestResponseWindowTruncatesPadsAndHandlesMissingResponses(t *testing.T) {
	input := wavInfo{sampleRate: 48000, frames: 96000} // 2 s: window 48000 samples at 24 kHz
	dir := t.TempDir()
	response := func(name string, content []byte) *core.Response {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
		return &core.Response{AudioPath: path, StreamStart: time.Unix(1796617400, 250000000)}
	}
	out := filepath.Join(dir, "window.wav")

	long := response("long.wav", wavBytes(24000, 1, 16, 60000, 7))
	window, err := writeResponseWindow(long, input, out)
	if err != nil || !window.Recorded || window.RecordedSamples != 60000 || window.WindowSamples != 48000 || window.StreamStart == nil {
		t.Fatalf("long window = %#v, %v", window, err)
	}
	if rate, samples := readPCM16(t, out); rate != 24000 || len(samples) != 48000 || samples[47999] != 0x0707 {
		t.Fatalf("long response not truncated to the window: rate %d, %d samples", rate, len(samples))
	}

	short := response("short.wav", wavBytes(24000, 1, 16, 1000, 7))
	if _, err := writeResponseWindow(short, input, out); err != nil {
		t.Fatal(err)
	}
	if _, samples := readPCM16(t, out); len(samples) != 48000 || samples[999] != 0x0707 || samples[1000] != 0 || samples[47999] != 0 {
		t.Fatal("short response not zero-padded to the window")
	}

	// Another rate keeps its own rate; the evaluator resamples it to 24 kHz.
	other := response("16k.wav", wavBytes(16000, 1, 16, 40000, 7))
	if window, err := writeResponseWindow(other, input, out); err != nil || window.SampleRate != 16000 {
		t.Fatalf("16 kHz window = %#v, %v", window, err)
	}
	if rate, samples := readPCM16(t, out); rate != 16000 || len(samples) != 32000 {
		t.Fatalf("16 kHz window = %d samples at %d", len(samples), rate)
	}

	// A recording cut short declares more data than it holds.
	partialBytes := wavBytes(24000, 1, 16, 2000, 7)
	partial := response("partial.wav", partialBytes[:len(partialBytes)-1001])
	if window, err := writeResponseWindow(partial, input, out); err != nil || window.RecordedSamples != 1499 {
		t.Fatalf("partial window = %#v, %v", window, err)
	}

	for name, missing := range map[string]*core.Response{
		"nil":          nil,
		"missing file": {AudioPath: filepath.Join(dir, "absent.wav"), StreamStart: time.Now()},
	} {
		window, err := writeResponseWindow(missing, input, out)
		if err != nil || window.Recorded || window.Note == "" || window.StreamStart != nil {
			t.Fatalf("%s window = %#v, %v", name, window, err)
		}
		if rate, samples := readPCM16(t, out); rate != 24000 || len(samples) != 48000 || samples[0] != 0 {
			t.Fatalf("%s: silence window = %d samples at %d", name, len(samples), rate)
		}
	}
	for name, content := range map[string][]byte{
		"stereo":  wavBytes(24000, 2, 16, 10, 1),
		"32-bit":  wavBytes(24000, 1, 32, 10, 1),
		"not WAV": []byte("not audio"),
		"no data": wavBytes(24000, 1, 16, 10, 1)[:36],
	} {
		if _, err := writeResponseWindow(response(name+".wav", content), input, out); err == nil {
			t.Errorf("%s response accepted", name)
		}
	}
}

// evaluatorStub stands in for image/aries_eval.py: it checks what the
// evaluation sandbox received and writes upstream-shaped reports.
func evaluatorStub(t *testing.T, passed bool, judged bool) func(*fakeSandbox, core.Command) (core.CommandResult, error) {
	return judgedEvaluatorStub(t, passed, judged, "gpt-4o", 0)
}

// judgedEvaluatorStub is evaluatorStub for a judge model, reporting
// failedJudgeCalls as image/aries_eval.py does.
func judgedEvaluatorStub(t *testing.T, passed, judged bool, judgeModel string, failedJudgeCalls int) func(*fakeSandbox, core.Command) (core.CommandResult, error) {
	return func(sandbox *fakeSandbox, command core.Command) (core.CommandResult, error) {
		if command.Path != evalPython {
			return core.CommandResult{}, nil
		}
		var params map[string]any
		if err := json.Unmarshal(sandbox.file(evalParamsPath), &params); err != nil {
			t.Errorf("params: %v", err)
		}
		wantModel := ""
		if judged {
			wantModel = judgeModel
		}
		if params["use_llm"] != judged || params["judge_model"] != wantModel || params["example_folder"] != testFolder || params["target_samples"] != float64(24000) {
			t.Errorf("params = %v", params)
		}
		if _, hasKey := command.Env["OPENAI_API_KEY"]; hasKey != judged {
			t.Errorf("judge key passed = %v, want %v", hasKey, judged)
		}
		if !strings.Contains(string(sandbox.file(evalResultsDir+"/"+testFolder+"/metadata.json")), "expected_tool_calls") {
			t.Error("verifier metadata not uploaded to the evaluation sandbox")
		}
		responseQual := "null"
		if judged {
			responseQual = "1.0"
		}
		score := map[bool]string{true: "1.0", false: "0.5"}[passed]
		sandbox.files[evalResultsDir+"/"+testFolder+"/result_aries.json"] = []byte(`{"example_id":"travel_01","status":"completed","transcript":"I found flights","input_transcript":"fly me","user_speech_end_rel":1.5,"actual_tool_calls":[{}]}`)
		sandbox.files[evalWorkDir+"/aries_evaluation_report.json"] = []byte(fmt.Sprintf(`{"scenario_results":[{"scenario_id":"travel_01","turn_take_success":true,"metrics":{"tool_selection_acc":{"score":%s,"recall":1.0,"precision":%s},"argument_acc":{"score":1.0},"response_qual":{"score":%s}},"latency":{"agent_response_latency_s":0.8}}]}`, score, score, responseQual))
		sandbox.files[evalWorkDir+"/aries_pass_rate_report.json"] = []byte(fmt.Sprintf(`{"scenario_results":[{"scenario_id":"travel_01","passed":%v,"failure_reason":""}]}`, passed))
		sandbox.files[evalWorkDir+"/aries_latency_report.json"] = []byte(`{"per_scenario":[{"example_id":"travel_01","first_response_latency_s":0.8,"tool_call_latency_s":0.4,"task_completion_latency_s":null}]}`)
		stdout := "processed\n"
		if judged {
			stdout += "key=" + command.Env["OPENAI_API_KEY"] + "\n" + fmt.Sprintf("%s%d\n", judgeFailuresMarker, failedJudgeCalls)
		}
		return core.CommandResult{Stdout: stdout}, nil
	}
}

func TestEvaluateRunsUpstreamPipelineInFreshSandbox(t *testing.T) {
	root := writeTestRoot(t, testPins(), testFolder)
	responseDir := t.TempDir()
	responsePath := filepath.Join(responseDir, "response.wav")
	if err := os.WriteFile(responsePath, wavBytes(24000, 1, 16, 30000, 3), 0o600); err != nil {
		t.Fatal(err)
	}
	calls := `{"function":"search_flights","args":{"destination":"Tokyo","date":"July 15"},"timestamp_start":1796617403.5,"timestamp_end":1796617403.6}` + "\n"

	for _, testCase := range []struct {
		name     string
		passed   bool
		judged   bool
		response *core.Response
		calls    string
	}{
		{name: "pass with judge", passed: true, judged: true, response: &core.Response{AudioPath: responsePath, StreamStart: time.Unix(1796617400, 0)}, calls: calls},
		{name: "fail without judge", passed: false, response: &core.Response{AudioPath: responsePath, StreamStart: time.Unix(1796617400, 0)}, calls: calls},
		{name: "failed harness without a response", passed: false, calls: calls},
		{name: "no tool calls", passed: false, response: &core.Response{AudioPath: responsePath, StreamStart: time.Unix(1796617400, 0)}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			options := Options{}
			if testCase.judged {
				options.Judge = core.ModelConfig{Provider: "openai", BaseURL: "https://judge.example/v1", Model: "gpt-4o", APIKeyEnv: "JUDGE_KEY"}
				options.APIKeyLookup = func(string) ([]byte, bool) { return []byte("sk-secret-judge"), true }
			}
			benchmark := newTestBenchmark(t, root, options)
			tasks, err := benchmark.Tasks(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			taskSandbox := newFakeSandbox()
			if testCase.calls != "" {
				taskSandbox.files[callLogPath] = []byte(testCase.calls)
			}
			fresh := &fakeEvaluationSandboxes{sandbox: newFakeSandbox()}
			fresh.sandbox.exec = evaluatorStub(t, testCase.passed, testCase.judged)

			evaluation, err := benchmark.EvaluateResponse(context.Background(), tasks[0], taskSandbox, fresh, testCase.response)
			if err != nil {
				t.Fatal(err)
			}
			wantScore, wantStatus := 0.0, core.StatusFailed
			if testCase.passed {
				wantScore, wantStatus = 1, core.StatusSucceeded
			}
			if evaluation.Score != wantScore || evaluation.Reward != wantScore || evaluation.Status != wantStatus || evaluation.VerifierStatus != wantStatus {
				t.Fatalf("evaluation = %#v", evaluation)
			}
			if len(fresh.environments) != 1 || fresh.environments[0].Image != benchmark.images.eval || fresh.environments[0].AllowNetwork != testCase.judged {
				t.Fatalf("evaluation sandbox environments = %#v", fresh.environments)
			}
			var artifact evaluationArtifact
			content, err := os.ReadFile(evaluation.LogPaths[len(evaluation.LogPaths)-1])
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(content, &artifact); err != nil {
				t.Fatal(err)
			}
			if artifact.Passed != testCase.passed || artifact.ExampleID != testExample || artifact.ToolSelectionF1 == nil || artifact.ArgumentAcc == nil || artifact.Judge.Enabled != testCase.judged {
				t.Fatalf("artifact = %s", content)
			}
			if (artifact.ResponseAcc != nil) != testCase.judged || artifact.Latency.FirstResponseS == nil || artifact.Latency.TaskCompletionS != nil {
				t.Fatalf("artifact metrics = %s", content)
			}
			if testCase.response == nil {
				if artifact.Response.Recorded || artifact.Latency.ToolCallS != nil || !strings.Contains(string(content), "no response was recorded") {
					t.Fatalf("missing response not recorded as silence: %s", content)
				}
				if fresh.sandbox.file(evalParamsPath) == nil || strings.Contains(string(fresh.sandbox.file(evalParamsPath)), `"stream_start_time":1`) {
					t.Fatal("missing response passed a stream start")
				}
			} else if artifact.Latency.ToolCallS == nil || artifact.Response.StreamStart == nil {
				t.Fatalf("recorded response lost its timing: %s", content)
			}
			if !testCase.judged && !strings.Contains(string(content), "without upstream's --use-llm") {
				t.Fatalf("disabled judge not recorded: %s", content)
			}
			uploadedCalls := string(fresh.sandbox.file(evalCallsPath))
			if strings.Count(uploadedCalls, "search_flights") != strings.Count(testCase.calls, "search_flights") {
				t.Fatalf("uploaded calls = %q", uploadedCalls)
			}
			for _, path := range evaluation.LogPaths {
				logged, err := os.ReadFile(path)
				if err != nil {
					t.Fatalf("artifact %s: %v", path, err)
				}
				if strings.Contains(string(logged), "sk-secret-judge") {
					t.Fatalf("artifact %s leaks the judge key", filepath.Base(path))
				}
			}
		})
	}
}

func TestEvaluateRecordsAnotherJudgeModelAsADeparture(t *testing.T) {
	root := writeTestRoot(t, testPins(), testFolder)
	responsePath := filepath.Join(t.TempDir(), "response.wav")
	if err := os.WriteFile(responsePath, wavBytes(24000, 1, 16, 30000, 3), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, testCase := range []struct {
		model     string
		failed    int
		departure bool
	}{{"gpt-4o", 0, false}, {"gpt-5", 2, true}} {
		t.Run(testCase.model, func(t *testing.T) {
			benchmark := newTestBenchmark(t, root, Options{
				Judge:        core.ModelConfig{Provider: "openai", BaseURL: "https://judge.example/v1", Model: testCase.model, APIKeyEnv: "JUDGE_KEY"},
				APIKeyLookup: func(string) ([]byte, bool) { return []byte("sk-secret-judge"), true },
			})
			tasks, err := benchmark.Tasks(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			taskSandbox := newFakeSandbox()
			taskSandbox.files[callLogPath] = []byte(`{"function":"search_flights","args":{},"timestamp_start":1796617403.5,"timestamp_end":1796617403.6}` + "\n")
			fresh := &fakeEvaluationSandboxes{sandbox: newFakeSandbox()}
			fresh.sandbox.exec = judgedEvaluatorStub(t, true, true, testCase.model, testCase.failed)
			evaluation, err := benchmark.EvaluateResponse(context.Background(), tasks[0], taskSandbox, fresh, &core.Response{AudioPath: responsePath, StreamStart: time.Unix(1796617400, 0)})
			if err != nil {
				t.Fatal(err)
			}
			content, err := os.ReadFile(evaluation.LogPaths[len(evaluation.LogPaths)-1])
			if err != nil {
				t.Fatal(err)
			}
			var artifact evaluationArtifact
			if err := json.Unmarshal(content, &artifact); err != nil {
				t.Fatal(err)
			}
			notes := strings.Join(artifact.MethodNotes, "\n")
			if artifact.Judge.Model != testCase.model || artifact.Judge.FailedCalls != testCase.failed {
				t.Fatalf("judge = %#v", artifact.Judge)
			}
			if strings.Contains(notes, "not upstream's gpt-4o") != testCase.departure {
				t.Fatalf("judge departure recorded = %v, want %v: %s", !testCase.departure, testCase.departure, notes)
			}
			if strings.Contains(notes, "judge request(s) failed") != (testCase.failed > 0) {
				t.Fatalf("failed judge requests not recorded: %s", notes)
			}
		})
	}
}

func TestEvaluateRequiresTheJudgeFailureCount(t *testing.T) {
	if _, err := judgeFailures("processed\n", true); err == nil {
		t.Fatal("a judged evaluation without a failure count was accepted")
	}
	if n, err := judgeFailures("processed\n", false); err != nil || n != 0 {
		t.Fatalf("unjudged evaluation: %d, %v", n, err)
	}
	if n, err := judgeFailures("x\n"+judgeFailuresMarker+"3\n", true); err != nil || n != 3 {
		t.Fatalf("count = %d, %v", n, err)
	}
}

func TestEvaluateRefusesUntrustedCallLogAndEvaluatorFailure(t *testing.T) {
	root := writeTestRoot(t, testPins(), testFolder)
	benchmark := newTestBenchmark(t, root, Options{})
	tasks, err := benchmark.Tasks(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	taskSandbox := newFakeSandbox()
	taskSandbox.files[callLogPath] = []byte(`{"function":"exfiltrate","args":{},"timestamp_start":1,"timestamp_end":1}`)
	fresh := &fakeEvaluationSandboxes{sandbox: newFakeSandbox()}
	evaluation, err := benchmark.EvaluateResponse(context.Background(), tasks[0], taskSandbox, fresh, nil)
	if err == nil || evaluation.Status != core.StatusFailed || len(fresh.environments) != 0 {
		t.Fatalf("untrusted log: evaluation = %#v, err = %v", evaluation, err)
	}

	delete(taskSandbox.files, callLogPath)
	fresh.sandbox.exec = func(_ *fakeSandbox, command core.Command) (core.CommandResult, error) {
		if command.Path == evalPython {
			return core.CommandResult{ExitCode: 1, Stderr: "Traceback"}, nil
		}
		return core.CommandResult{}, nil
	}
	evaluation, err = benchmark.Evaluate(context.Background(), tasks[0], taskSandbox, fresh)
	if err == nil || !strings.Contains(err.Error(), "exited with code 1") || len(evaluation.LogPaths) == 0 {
		t.Fatalf("evaluator failure: evaluation = %#v, err = %v", evaluation, err)
	}
	if stderr, _ := os.ReadFile(evaluation.LogPaths[3]); string(stderr) != "Traceback" {
		t.Fatalf("evaluator stderr artifact = %q", stderr)
	}

	// A report the summary rejects names only files that exist.
	unjudged := benchmark.judge
	benchmark.judge = &judge{model: "gpt-4o", apiKey: []byte("k")} // expects a failure count the stub does not print
	fresh.sandbox.exec = func(sandbox *fakeSandbox, command core.Command) (core.CommandResult, error) {
		result, err := judgedEvaluatorStub(t, true, true, "gpt-4o", 0)(sandbox, command)
		result.Stdout = "processed\n"
		return result, err
	}
	evaluation, err = benchmark.EvaluateResponse(context.Background(), tasks[0], taskSandbox, fresh, nil)
	benchmark.judge = unjudged
	if err == nil || !strings.Contains(err.Error(), "judge failures") {
		t.Fatalf("missing failure count: err = %v", err)
	}
	for _, path := range evaluation.LogPaths {
		if _, statErr := os.Stat(path); statErr != nil {
			t.Fatalf("a failed evaluation lists a missing artifact %s: %v", filepath.Base(path), statErr)
		}
	}

	// A report for another scenario is not scored.
	fresh.sandbox.exec = evaluatorStub(t, true, false)
	benchmark.details[tasks[0].ID] = func() taskDetails {
		details := benchmark.details[tasks[0].ID]
		details.exampleID = "travel_02"
		return details
	}()
	if _, err := benchmark.EvaluateResponse(context.Background(), tasks[0], taskSandbox, fresh, nil); err == nil || !strings.Contains(err.Error(), "travel_02") {
		t.Fatalf("mismatched report error = %v", err)
	}
}
