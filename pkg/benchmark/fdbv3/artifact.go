package fdbv3

import (
	"fmt"
)

// Upstream's report shapes, reduced to the fields ARIES reports.
type (
	toolEvaluationReport struct {
		ScenarioResults []struct {
			ScenarioID      string `json:"scenario_id"`
			TurnTakeSuccess bool   `json:"turn_take_success"`
			Metrics         struct {
				ToolSelectionAcc struct {
					Score     *float64 `json:"score"`
					Recall    *float64 `json:"recall"`
					Precision *float64 `json:"precision"`
				} `json:"tool_selection_acc"`
				ArgumentAcc struct {
					Score *float64 `json:"score"`
				} `json:"argument_acc"`
				ResponseQual struct {
					Score       *float64 `json:"score"`
					Explanation string   `json:"explanation"`
				} `json:"response_qual"`
			} `json:"metrics"`
			Latency struct {
				AgentResponseLatencyS *float64 `json:"agent_response_latency_s"`
				IsInterruption        *bool    `json:"is_interruption"`
			} `json:"latency"`
		} `json:"scenario_results"`
	}
	passRateReport struct {
		ScenarioResults []struct {
			ScenarioID    string `json:"scenario_id"`
			Passed        *bool  `json:"passed"`
			FailureReason string `json:"failure_reason"`
		} `json:"scenario_results"`
	}
	latencyReport struct {
		PerScenario []struct {
			ExampleID              string   `json:"example_id"`
			FirstResponseLatencyS  *float64 `json:"first_response_latency_s"`
			ToolCallLatencyS       *float64 `json:"tool_call_latency_s"`
			TaskCompletionLatencyS *float64 `json:"task_completion_latency_s"`
			NoteTaskCompletion     string   `json:"note_task_completion"`
		} `json:"per_scenario"`
	}
	resultFile struct {
		ExampleID         string   `json:"example_id"`
		Status            string   `json:"status"`
		InputTranscript   string   `json:"input_transcript"`
		Transcript        string   `json:"transcript"`
		UserSpeechEndRel  *float64 `json:"user_speech_end_rel"`
		ActualToolCalls   []any    `json:"actual_tool_calls"`
		PerceivedLatencyS *float64 `json:"perceived_total_latency"`
	}
)

// evaluationArtifact is fdbv3_evaluation.json: upstream's per-example
// metrics under ARIES names, how they were obtained, and every way the
// method departs from upstream's.
type evaluationArtifact struct {
	TaskFolder string `json:"task_folder"`
	ExampleID  string `json:"example_id"`
	// Passed is evaluate_pass_rate.py's strict pass, the Score.
	Passed          bool     `json:"passed"`
	FailureReason   string   `json:"failure_reason,omitempty"`
	TurnTakeSuccess bool     `json:"turn_take_success"`
	ToolSelectionF1 *float64 `json:"tool_selection_f1"`
	ToolRecall      *float64 `json:"tool_selection_recall"`
	ToolPrecision   *float64 `json:"tool_selection_precision"`
	ArgumentAcc     *float64 `json:"argument_accuracy"`
	// ResponseAcc is null without the judge, as upstream reports it.
	ResponseAcc *float64 `json:"response_accuracy"`
	Latency     struct {
		FirstResponseS  *float64 `json:"first_response_s"`
		ToolCallS       *float64 `json:"tool_call_s"`
		TaskCompletionS *float64 `json:"task_completion_s"`
	} `json:"latency_seconds"`
	ToolCalls       int              `json:"tool_calls"`
	InputTranscript string           `json:"input_transcript"`
	Transcript      string           `json:"transcript"`
	Response        windowedResponse `json:"response"`
	Judge           judgeArtifact    `json:"judge"`
	Upstream        upstreamArtifact `json:"upstream"`
	MethodNotes     []string         `json:"method_notes"`
}

type judgeArtifact struct {
	Enabled bool   `json:"enabled"`
	Model   string `json:"model,omitempty"`
	BaseURL string `json:"base_url,omitempty"`
	// FailedCalls counts judge requests that failed; upstream falls back on
	// each (exact match for arguments, 0 for the response) without saying so.
	FailedCalls int `json:"failed_calls"`
	// ArgumentMatching is how upstream matched arguments: its gpt-4o judge,
	// or its exact-match fallback without --use-llm.
	ArgumentMatching string `json:"argument_matching"`
}

type upstreamArtifact struct {
	Revision string   `json:"revision"`
	Provider string   `json:"provider"`
	Scripts  []string `json:"scripts"`
}

// methodNotes are the departures from upstream's pipeline that hold for every
// example; Evaluate adds per-example ones.
var methodNotes = []string{
	"Inference ran through the ARIES harness instead of LiveKit: the harness streamed the input in 20 ms chunks with 1.5 s of trailing silence and recorded the reply from the first input chunk; the reply was cut or zero-padded to upstream's window (the input's duration at 24 kHz).",
	"Tools were served over MCP streamable HTTP from the task sandbox with upstream's names, descriptions, parameters and defaults, calling upstream's MockAPIRegistry with latency profile instant; the harness may prefix tool names it shows the model.",
	"Tool-call times come from the sandbox's wall clock and the stream start from the harness host's; they share a clock on one Docker host.",
	"Upstream's per-turn heartbeat log (search_latency_breakdown, absolute_total_latency) has no ARIES counterpart and is absent from result_aries.json.",
	"parakeet-tdt-0.6b-v2 ran on CPU unless the evaluation sandbox had CUDA; upstream moves the model to CUDA unconditionally.",
}

// summarize maps upstream's reports for the one example into the artifact.
func (b *Benchmark) summarize(details taskDetails, paths map[string]string, window windowedResponse, calls, failedJudgeCalls int, notes []string) (evaluationArtifact, error) {
	var (
		result   resultFile
		tools    toolEvaluationReport
		passRate passRateReport
		latency  latencyReport
	)
	for name, destination := range map[string]any{
		"result_" + provider + ".json":       &result,
		provider + "_evaluation_report.json": &tools,
		provider + "_pass_rate_report.json":  &passRate,
		provider + "_latency_report.json":    &latency,
	} {
		if err := decodeReport(paths[name], destination); err != nil {
			return evaluationArtifact{}, err
		}
	}
	if result.ExampleID != details.exampleID || result.Status != "completed" {
		return evaluationArtifact{}, fmt.Errorf("result_%s.json is for %q with status %q, want completed %q", provider, result.ExampleID, result.Status, details.exampleID)
	}
	if len(tools.ScenarioResults) != 1 || tools.ScenarioResults[0].ScenarioID != details.exampleID {
		return evaluationArtifact{}, fmt.Errorf("evaluate_tool_calls.py scored %d scenarios, want only %q", len(tools.ScenarioResults), details.exampleID)
	}
	if len(passRate.ScenarioResults) != 1 || passRate.ScenarioResults[0].ScenarioID != details.exampleID || passRate.ScenarioResults[0].Passed == nil {
		return evaluationArtifact{}, fmt.Errorf("evaluate_pass_rate.py scored %d scenarios, want only %q", len(passRate.ScenarioResults), details.exampleID)
	}
	if len(latency.PerScenario) != 1 || latency.PerScenario[0].ExampleID != details.exampleID {
		return evaluationArtifact{}, fmt.Errorf("analyze_tool_latency.py analyzed %d scenarios, want only %q", len(latency.PerScenario), details.exampleID)
	}
	scored, passed, timed := tools.ScenarioResults[0], passRate.ScenarioResults[0], latency.PerScenario[0]

	artifact := evaluationArtifact{
		TaskFolder: details.folder, ExampleID: details.exampleID,
		Passed: *passed.Passed, FailureReason: passed.FailureReason,
		TurnTakeSuccess: scored.TurnTakeSuccess,
		ToolSelectionF1: scored.Metrics.ToolSelectionAcc.Score,
		ToolRecall:      scored.Metrics.ToolSelectionAcc.Recall,
		ToolPrecision:   scored.Metrics.ToolSelectionAcc.Precision,
		ArgumentAcc:     scored.Metrics.ArgumentAcc.Score,
		ResponseAcc:     scored.Metrics.ResponseQual.Score,
		ToolCalls:       calls,
		InputTranscript: result.InputTranscript, Transcript: result.Transcript,
		Response: window,
		Upstream: upstreamArtifact{
			Revision: b.pins.CodeRevision, Provider: provider,
			Scripts: []string{"run_tool_benchmark.process_single", "evaluate_tool_calls.py", "evaluate_pass_rate.py", "analyze_tool_latency.py"},
		},
	}
	artifact.Latency.FirstResponseS = timed.FirstResponseLatencyS
	artifact.Latency.ToolCallS = timed.ToolCallLatencyS
	artifact.Latency.TaskCompletionS = timed.TaskCompletionLatencyS
	artifact.MethodNotes = append(append([]string{}, methodNotes...), notes...)
	if window.StreamStart == nil && calls > 0 {
		// Upstream keeps absolute times when it has no stream start, which
		// would make the tool-call latency meaningless.
		artifact.Latency.ToolCallS = nil
		artifact.MethodNotes = append(artifact.MethodNotes, "tool-call latency withheld: without a stream start the call times are not on the recording's timeline")
	}
	if b.judge != nil {
		artifact.Judge = judgeArtifact{Enabled: true, Model: b.judge.model, BaseURL: b.judge.baseURL, FailedCalls: failedJudgeCalls,
			ArgumentMatching: "llm judge (upstream falls back to exact match when a judge call fails)"}
		if b.judge.model != upstreamJudgeModel {
			artifact.MethodNotes = append(artifact.MethodNotes, fmt.Sprintf(
				"The judge was %s, not upstream's %s: each judge request upstream makes went to %s with upstream's prompt and settings (temperature 0; max_tokens 200 for argument and response judging, 500 in analyze_tool_latency), so argument accuracy, response accuracy and the pass rate are not comparable with upstream's %s results.",
				b.judge.model, upstreamJudgeModel, b.judge.model, upstreamJudgeModel))
		}
		if failedJudgeCalls > 0 {
			artifact.MethodNotes = append(artifact.MethodNotes, fmt.Sprintf(
				"%d judge request(s) failed; for each, upstream matched arguments exactly or scored the response 0.", failedJudgeCalls))
		}
	} else {
		artifact.Judge = judgeArtifact{ArgumentMatching: "exact match (upstream without --use-llm)"}
		artifact.MethodNotes = append(artifact.MethodNotes,
			"Grading ran without upstream's --use-llm: arguments were exact-matched, response accuracy and task-completion latency were not computed, and analyze_tool_latency's compute_latencies ran with client=None because its script cannot start without an OpenAI key.")
	}
	return artifact, nil
}
