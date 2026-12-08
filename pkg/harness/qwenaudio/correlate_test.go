package qwenaudio

import (
	"encoding/json"
	"os"
	"testing"
	"time"

	frontendgateway "github.com/hyscale-lab/aries/pkg/harness/qwenaudio/gateway"
)

func at(seconds float64) time.Time {
	return time.Unix(1_800_000_000, 0).Add(time.Duration(seconds * float64(time.Second))).UTC()
}

func millis(seconds float64) int64 { return at(seconds).UnixMilli() }

func TestCorrelateTasksAssignsEachTurnToTheTaskRunningWhenItStarted(t *testing.T) {
	tasks := []frontendgateway.TaskSnapshot{
		{ID: "task_1", Objective: "find flights", WorkState: "completed", StartedAt: millis(10), CompletedAt: millis(20)},
		{ID: "task_2", Objective: "book it", WorkState: "completed", StartedAt: millis(15), CompletedAt: millis(30)},
		{ID: "task_3", Objective: "never started", WorkState: "submitted"},
	}
	turns := []BackendTurn{
		{Method: "session/prompt", Start: at(20.5), End: at(29), SpanID: "p2"}, // task_1 ran out; task_2 started later
		{Method: "session/new", Start: at(10.05), End: at(15), SpanID: "new"},
		{Method: "session/prompt", Start: at(9.6), End: at(14), SpanID: "p1"}, // within the clock tolerance of task_1
		{Method: "session/prompt", Start: at(40), End: at(41), SpanID: "late"},
	}
	got := CorrelateTasks(tasks, turns)
	ids := func(turns []BackendTurn) (out []string) {
		for _, turn := range turns {
			out = append(out, turn.SpanID)
		}
		return out
	}
	if want := []string{"p1", "new"}; len(got.Tasks) != 3 || !equal(ids(got.Tasks[0].Turns), want) {
		t.Fatalf("task_1 turns = %v, want %v", ids(got.Tasks[0].Turns), want)
	}
	if want := []string{"p2"}; !equal(ids(got.Tasks[1].Turns), want) {
		t.Fatalf("task_2 turns = %v, want %v", ids(got.Tasks[1].Turns), want)
	}
	if len(got.Tasks[2].Turns) != 0 || got.Tasks[2].StartedAt != nil {
		t.Fatalf("an unstarted Task got turns: %#v", got.Tasks[2])
	}
	if want := []string{"late"}; !equal(ids(got.Unmatched), want) {
		t.Fatalf("unmatched = %v, want %v", ids(got.Unmatched), want)
	}
	if got.Tasks[0].StartedAt == nil || !got.Tasks[0].StartedAt.Equal(at(10)) || !got.Tasks[0].CompletedAt.Equal(at(20)) {
		t.Fatalf("task_1 window = %v .. %v", got.Tasks[0].StartedAt, got.Tasks[0].CompletedAt)
	}
}

func TestCorrelateTasksKeepsARunningTaskOpen(t *testing.T) {
	got := CorrelateTasks([]frontendgateway.TaskSnapshot{{ID: "task_1", WorkState: "working", StartedAt: millis(10)}},
		[]BackendTurn{{Method: "session/prompt", Start: at(500), SpanID: "p"}})
	if len(got.Tasks[0].Turns) != 1 || len(got.Unmatched) != 0 {
		t.Fatalf("a still-running Task did not take its turn: %#v", got)
	}
}

func TestWriteTaskCorrelationWritesRedactedJSON(t *testing.T) {
	dir := t.TempDir()
	correlation := CorrelateTasks([]frontendgateway.TaskSnapshot{{ID: "task_1", Objective: "use key sk-123", StartedAt: millis(1)}}, nil)
	path, err := WriteTaskCorrelation(dir, correlation, func(value []byte) []byte {
		if string(value) == "use key sk-123" {
			return []byte("use key [REDACTED]")
		}
		return value
	})
	if err != nil {
		t.Fatal(err)
	}
	content, _ := os.ReadFile(path)
	var decoded TaskCorrelation
	if err := json.Unmarshal(content, &decoded); err != nil || decoded.SchemaVersion != 1 || decoded.Tasks[0].Objective != "use key [REDACTED]" || decoded.Method == "" {
		t.Fatalf("written %s: %v", content, err)
	}
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
