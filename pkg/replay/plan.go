// Package replay holds a validated sandbox-call plan for one source occurrence.
package replay

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/hyscale-lab/aries/pkg/core"
)

// Call is one recorded tool request and its expected logical outcome.
type Call struct {
	Operation       string        `json:"operation"`
	Sequence        uint64        `json:"sequence"`
	StartOffset     time.Duration `json:"start_offset"`
	StepTargetAt    *time.Time    `json:"step_target_at,omitempty"`
	ToolCallID      string        `json:"tool_call_id,omitempty"`
	Script          string        `json:"script,omitempty"`
	Login           bool          `json:"login,omitempty"`
	Workdir         string        `json:"workdir,omitempty"`
	Path            string        `json:"path,omitempty"`
	Edit            *TextEdit     `json:"edit,omitempty"`
	Update          *UpdateChunk  `json:"update,omitempty"`
	Wrapper         *Wrapper      `json:"wrapper,omitempty"`
	StdoutSpill     *StdoutSpill  `json:"stdout_spill,omitempty"`
	Body            []byte        `json:"body,omitempty"`
	MaxBytes        int64         `json:"max_bytes,omitempty"`
	FirstLine       int64         `json:"first_line,omitempty"`
	MaxLines        int64         `json:"max_lines,omitempty"`
	MaxLineBytes    int64         `json:"max_line_bytes,omitempty"`
	ResponseSHA256  string        `json:"response_sha256,omitempty"`
	ResponseBytes   int64         `json:"response_bytes,omitempty"`
	ResponseCode    string        `json:"response_code,omitempty"`
	HarborOutput    *string       `json:"harbor_output,omitempty"`
	HarborToolError *bool         `json:"harbor_tool_error,omitempty"`
	HarborTruncated bool          `json:"harbor_truncated,omitempty"`
	ExitCode        *int32        `json:"exit_code,omitempty"`
	ResponseDebug   bool          `json:"-"`
	ResponseStdout  []byte        `json:"-"`
	ResponseStderr  []byte        `json:"-"`

	Foreground      bool             `json:"foreground,omitempty"`
	CoveredObserver *CoveredObserver `json:"covered_observer,omitempty"`
}

const WrapperOperation = "Wrapper"

// StdoutSpill identifies a verified foreground Bash spill. Its recorded size
// is evidence, not a limit or a required size for the new output.
type StdoutSpill struct {
	Path         string `json:"path"`
	RecordedSize int64  `json:"recorded_size"`
}

// Wrapper holds verbatim JavaScript and its resolved execution settings.
type Wrapper struct {
	Script  string `json:"script"`
	Login   bool   `json:"login"`
	Workdir string `json:"workdir"`
}

// CoveredObserver identifies the source poll that first reported shell exit.
// Its target is evidence, not a dispatch time.
type CoveredObserver struct {
	ToolCallID   string    `json:"tool_call_id"`
	StepTargetAt time.Time `json:"step_target_at"`
}

// HasWrapper reports whether the selected Harbor trial needs a launcher.
func (plan Plan) HasWrapper() bool {
	if plan.OriginType == OriginHarbor {
		for _, call := range plan.Calls {
			if call.Operation == WrapperOperation && call.Wrapper != nil {
				return true
			}
		}
	}
	return false
}

// TextEdit is a literal replacement admitted from Harbor ATIF.
type TextEdit struct {
	OldString  string     `json:"old_string"`
	NewString  string     `json:"new_string"`
	ReplaceAll bool       `json:"replace_all"`
	Hunks      []EditHunk `json:"hunks,omitempty"`
}

// EditHunk holds complete patch text at the recorded one-based line starts.
type EditHunk struct {
	OldStart int    `json:"old_start"`
	NewStart int    `json:"new_start"`
	Before   string `json:"before"`
	After    string `json:"after"`
}

// UpdateChunk holds Codex LF-terminated lines without recorded coordinates.
// An Update can have one optional second chunk. No further chunks are valid.
type UpdateChunk struct {
	Before string       `json:"before"`
	After  string       `json:"after"`
	Second *UpdateChunk `json:"second,omitempty"`
}

// StrictExitCode reads the expected exit in a preflighted plan.
// Legacy staged plans omitted a recorded zero.
func (call Call) StrictExitCode() int32 {
	if call.ExitCode != nil {
		return *call.ExitCode
	}
	return 0
}

const (
	OriginARIES  = "aries"
	OriginHarbor = "harbor"
)

// ATIFSchedule uses absolute source times. SourceAt is nil without a selected anchor.
type ATIFSchedule struct {
	SourceAt   *time.Time `json:"source_at,omitempty"`
	PhaseStart *time.Time `json:"phase_start,omitempty"`
	PhaseEnd   time.Time  `json:"phase_end"`
}

// CallTarget returns the first call's phase fallback without changing its evidence.
func (schedule ATIFSchedule) CallTarget(call Call, first bool) *time.Time {
	if first && call.StepTargetAt == nil {
		return schedule.PhaseStart
	}
	return call.StepTargetAt
}

// Plan holds the complete request schedule and the recorded source evaluation.
type Plan struct {
	Calls             []Call        `json:"calls"`
	FinalWait         time.Duration `json:"final_wait"`
	SourceRunID       string        `json:"source_run_id"`
	SourceTaskID      string        `json:"source_task_id"`
	OriginType        string        `json:"origin_type"`
	TaskPackageDigest string        `json:"task_package_digest,omitempty"`
	SkipResponseCheck bool          `json:"skip_response_check,omitempty"`
	ATIF              *ATIFSchedule `json:"atif,omitempty"`
	// Evaluation reports unavailable when the source has no grade.
	Evaluation core.Evaluation `json:"evaluation"`
	// StartedAt is the recorded source timeline origin, not a replay scheduling epoch.
	StartedAt time.Time `json:"-"`
	// ReplayAt is the shared replay wall-clock origin. Nil uses caller-local timing.
	ReplayAt *time.Time `json:"replay_at,omitempty"`
}

// MaxPlanBytes bounds the managed caller's encoded plan.
// A plan expands retained request bytes through JSON base64 encoding.
const MaxPlanBytes = 512 << 20

// EncodePlan uses the managed caller's encoding and rejects data above the bound.
func EncodePlan(plan Plan, maxBytes int) ([]byte, error) {
	data, err := json.Marshal(plan)
	if err != nil || len(data) > maxBytes {
		return nil, errors.Join(err, errors.New("replay caller plan is too large or invalid"))
	}
	return data, nil
}

// ValidateWorkdir checks Exec calls against the selected or resolved workdir.
func (plan Plan) ValidateWorkdir(workdir string) error {
	for _, call := range plan.Calls {
		if call.Operation == "Exec" && call.Workdir != workdir {
			return fmt.Errorf("replay call %d Exec workdir %q differs from replay workdir %q", call.Sequence, call.Workdir, workdir)
		}
	}
	return nil
}
