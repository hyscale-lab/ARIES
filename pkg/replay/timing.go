package replay

import (
	"encoding/json"
	"errors"
	"io"
	"time"

	"github.com/hyscale-lab/aries/pkg/core"
)

// ReadTiming compares finalized bridge starts with one validated source plan.
func ReadTiming(path string, plan Plan) core.ReplayTiming {
	basis := "occurrence_first_start"
	if plan.ReplayAt != nil {
		basis = "shared_replay_origin"
	}
	if plan.ATIF != nil {
		basis = ""
	}
	unavailable := func(reason string) core.ReplayTiming {
		return core.ReplayTiming{Status: "unavailable", Basis: basis, Reason: reason}
	}
	if path == "" {
		return unavailable("replay bridge audit is missing")
	}
	if plan.OriginType == OriginHarbor && plan.ATIF != nil && plan.SkipResponseCheck {
		for _, call := range plan.Calls {
			if call.StdoutSpill != nil {
				if err := readHarborSpillTiming(path, plan.Calls); err != nil {
					return unavailable(err.Error())
				}
				return unavailable("ATIF has no recorded per-call start times")
			}
		}
	}
	count := len(plan.Calls)
	var starts map[uint64]time.Time
	var first time.Time
	err := readPrivateAudit(path, false, func(decoder *json.Decoder) error {
		starts = make(map[uint64]time.Time, count)
		for {
			var record struct {
				SourceSequence *uint64 `json:"replay_source_sequence"`
				StartedAt      string  `json:"started_at"`
			}
			if err := decoder.Decode(&record); err != nil {
				if err == io.EOF {
					return nil
				}
				return errors.New("replay bridge audit has an invalid record")
			}
			if record.SourceSequence == nil || *record.SourceSequence == 0 {
				return errors.New("replay bridge audit has missing source sequence")
			}
			if _, exists := starts[*record.SourceSequence]; exists {
				return errors.New("replay bridge audit has duplicate source sequence")
			}
			started, err := time.Parse(time.RFC3339Nano, record.StartedAt)
			if err != nil {
				return errors.New("replay bridge audit has an invalid start time")
			}
			starts[*record.SourceSequence] = started
			if first.IsZero() || started.Before(first) {
				first = started
			}
			if len(starts) > count {
				return errors.New("replay bridge audit has extra calls")
			}
		}
	})
	if err != nil {
		return unavailable(err.Error())
	}
	if len(starts) != count {
		return unavailable("replay bridge audit has missing calls")
	}
	if plan.ReplayAt != nil {
		first = plan.ReplayAt.Round(0)
	}
	timing := core.ReplayTiming{Status: "available", Basis: basis}
	for _, call := range plan.Calls {
		started, exists := starts[call.Sequence]
		if !exists || call.Sequence == 0 || plan.ATIF == nil && call.StartOffset < 0 {
			return unavailable("replay bridge audit has an unknown source sequence")
		}
		if plan.ATIF != nil {
			continue
		}
		offset := started.Sub(first)
		if !first.Add(offset).Equal(started) {
			return unavailable("replay bridge audit start offset is not representable")
		}
		drift := offset - call.StartOffset
		if drift > offset {
			return unavailable("replay bridge audit start drift is not representable")
		}
		timing.Calls = append(timing.Calls, core.ReplayCallTiming{SourceSequence: call.Sequence, DriftNS: drift.Nanoseconds()})
	}
	if plan.ATIF != nil {
		return unavailable("ATIF has no recorded per-call start times")
	}
	return timing
}
