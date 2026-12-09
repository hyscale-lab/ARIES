package replay

import (
	"encoding/json"
	"errors"
	"io"
	"time"

	"github.com/hyscale-lab/aries/internal/replayspill"
)

type spillTimingRow struct {
	Sequence    *uint64 `json:"replay_source_sequence"`
	StartedAt   string  `json:"started_at"`
	Operation   string  `json:"operation_class"`
	ToolCallID  string  `json:"tool_call_id"`
	CommandHash string  `json:"command_hash"`
	Status      string  `json:"status"`
	ExitCode    *int    `json:"exit_code"`
}

func (row spillTimingRow) phase(call Call, phase replayspill.Phase) bool {
	if row.Operation != "exec" || call.ToolCallID == "" || row.ToolCallID != call.ToolCallID ||
		row.CommandHash != replayspill.Fingerprint(phase) {
		return false
	}
	if phase == replayspill.Capture {
		return row.Sequence != nil && call.Sequence != 0 && *row.Sequence == call.Sequence
	}
	return row.Sequence == nil
}

func (row spillTimingRow) succeeded() bool {
	return row.Status == "completed" && row.ExitCode != nil && *row.ExitCode == 0
}

// readHarborSpillTiming checks the serialized audit without using helper
// records as primary source calls.
func readHarborSpillTiming(path string, calls []Call) error {
	invalid := errors.New("replay bridge audit has invalid Harbor stdout spill phase or order")
	missing := errors.New("replay bridge audit has missing Harbor stdout spill phases or calls")
	return readPrivateAudit(path, false, func(decoder *json.Decoder) error {
		read := func() (spillTimingRow, error) {
			var row spillTimingRow
			if err := decoder.Decode(&row); err != nil {
				if err == io.EOF {
					return row, missing
				}
				return row, errors.New("replay bridge audit has an invalid record")
			}
			if _, err := time.Parse(time.RFC3339Nano, row.StartedAt); err != nil {
				return row, errors.New("replay bridge audit has an invalid start time")
			}
			return row, nil
		}
		stopped := false
		for _, call := range calls {
			if stopped {
				return missing
			}
			row, err := read()
			if err != nil {
				return err
			}
			if call.StdoutSpill == nil {
				if row.Sequence == nil || call.Sequence == 0 || *row.Sequence != call.Sequence || row.ToolCallID != call.ToolCallID {
					return invalid
				}
				continue
			}
			if !row.phase(call, replayspill.Prepare) || !row.succeeded() {
				return invalid
			}
			row, err = read()
			if err != nil {
				return err
			}
			if row.phase(call, replayspill.Cleanup) {
				return missing
			}
			if !row.phase(call, replayspill.Capture) {
				return invalid
			}
			captureCompleted := row.Status == "completed"
			row, err = read()
			if err != nil {
				return err
			}
			if row.phase(call, replayspill.Publish) && captureCompleted {
				if row.succeeded() {
					continue
				}
				if row.Status != "completed" || row.ExitCode == nil {
					return errors.New("replay bridge audit has unconfirmed Harbor stdout spill publication")
				}
				row, err = read()
				if err != nil {
					return err
				}
			}
			if !row.phase(call, replayspill.Cleanup) {
				return invalid
			}
			if !row.succeeded() {
				return errors.New("replay bridge audit has unconfirmed Harbor stdout spill cleanup")
			}
			stopped = true
		}
		if err := decoder.Decode(new(json.RawMessage)); err != io.EOF {
			return invalid
		}
		return nil
	})
}
