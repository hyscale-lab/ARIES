package qwenaudio

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"time"

	"github.com/hyscale-lab/aries/pkg/harness/internal/privatefiles"
	frontendgateway "github.com/hyscale-lab/aries/pkg/harness/qwenaudio/gateway"
)

// TaskCorrelationFile links each Gateway Task to the backend requests that
// served it.
const TaskCorrelationFile = "frontend-tasks.json"

// matchSlack tolerates the different clocks of the Gateway (milliseconds) and
// the backend's telemetry when a backend request starts as its Task starts.
const matchSlack = time.Second

// BackendTurn is one request the backend served for the Gateway, such as an
// ACP session/prompt, with its wall-clock window and telemetry identifiers.
type BackendTurn struct {
	Method    string    `json:"method"`
	Start     time.Time `json:"start"`
	End       time.Time `json:"end"`
	SessionID string    `json:"session_id,omitempty"`
	TraceID   string    `json:"trace_id,omitempty"`
	SpanID    string    `json:"span_id,omitempty"`
}

// TaskTurns is one Gateway Task and the backend requests matched to it.
type TaskTurns struct {
	TaskID      string        `json:"task_id"`
	Objective   string        `json:"objective"`
	WorkState   string        `json:"work_state"`
	StartedAt   *time.Time    `json:"started_at,omitempty"`
	CompletedAt *time.Time    `json:"completed_at,omitempty"`
	Turns       []BackendTurn `json:"backend_turns"`
}

// AmbiguousTurn is a backend request that more than one Task could have
// issued; it is listed with those Tasks instead of being assigned to one.
type AmbiguousTurn struct {
	BackendTurn
	Candidates []string `json:"candidate_task_ids"`
}

// TaskCorrelation is the content of TaskCorrelationFile.
type TaskCorrelation struct {
	SchemaVersion int             `json:"schema_version"`
	Method        string          `json:"method"`
	Tasks         []TaskTurns     `json:"tasks"`
	Ambiguous     []AmbiguousTurn `json:"ambiguous_turns,omitempty"`
	Unmatched     []BackendTurn   `json:"unmatched_turns,omitempty"`
}

const correlationMethod = "The pinned Gateway passes no Task ID to its ACP backend, so each backend request is matched by time. " +
	"A request belongs to the one Task whose run window (start to completion, open while running) contains its start; " +
	"if no window contains it, to the one window within 1 s of it, which absorbs clock skew between the Gateway and the backend's telemetry. " +
	"A request that more than one Task could have issued is listed under ambiguous_turns with those Tasks; " +
	"one near no window is listed under unmatched_turns."

// CorrelateTasks matches each backend turn to the one Task whose run window
// contains the turn's start or, failing that, to the one window within
// matchSlack of it. A turn with several such Tasks is ambiguous and a turn
// with none is unmatched; neither is assigned.
func CorrelateTasks(tasks []frontendgateway.TaskSnapshot, turns []BackendTurn) TaskCorrelation {
	result := TaskCorrelation{SchemaVersion: 1, Method: correlationMethod, Tasks: []TaskTurns{}}
	type window struct {
		start, end time.Time
		index      int
	}
	var windows []window
	for _, task := range tasks {
		entry := TaskTurns{TaskID: task.ID, Objective: task.Objective, WorkState: task.WorkState, Turns: []BackendTurn{}}
		if task.StartedAt > 0 {
			started := time.UnixMilli(task.StartedAt).UTC()
			entry.StartedAt = &started
			end := time.Time{}
			if task.CompletedAt > 0 {
				completed := time.UnixMilli(task.CompletedAt).UTC()
				entry.CompletedAt = &completed
				end = completed
			}
			windows = append(windows, window{start: started, end: end, index: len(result.Tasks)})
		}
		result.Tasks = append(result.Tasks, entry)
	}
	sorted := slices.Clone(turns)
	slices.SortFunc(sorted, func(a, b BackendTurn) int { return a.Start.Compare(b.Start) })
	for _, turn := range sorted {
		var exact, near []int
		for _, w := range windows {
			var gap time.Duration
			switch {
			case turn.Start.Before(w.start):
				gap = w.start.Sub(turn.Start)
			case !w.end.IsZero() && turn.Start.After(w.end):
				gap = turn.Start.Sub(w.end)
			}
			if gap == 0 {
				exact = append(exact, w.index)
			} else if gap <= matchSlack {
				near = append(near, w.index)
			}
		}
		candidates := exact
		if len(candidates) == 0 {
			candidates = near
		}
		switch len(candidates) {
		case 0:
			result.Unmatched = append(result.Unmatched, turn)
		case 1:
			result.Tasks[candidates[0]].Turns = append(result.Tasks[candidates[0]].Turns, turn)
		default:
			ambiguous := AmbiguousTurn{BackendTurn: turn}
			for _, index := range candidates {
				ambiguous.Candidates = append(ambiguous.Candidates, result.Tasks[index].TaskID)
			}
			result.Ambiguous = append(result.Ambiguous, ambiguous)
		}
	}
	return result
}

// WriteTaskCorrelation writes TaskCorrelationFile into dir and returns its path.
func WriteTaskCorrelation(dir string, correlation TaskCorrelation, redact func([]byte) []byte) (string, error) {
	content, err := json.Marshal(correlation)
	if err == nil {
		content, err = redactJSON(content, redact, true)
	}
	if err != nil {
		return "", fmt.Errorf("encode Task correlation: %w", err)
	}
	path := filepath.Join(dir, TaskCorrelationFile)
	if err := privatefiles.WriteArtifact(path, append(content, '\n')); err != nil {
		return "", fmt.Errorf("write Task correlation: %w", err)
	}
	return path, nil
}
