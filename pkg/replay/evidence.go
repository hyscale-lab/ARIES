package replay

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
)

// EvidenceRow contains no guest payload. Missing and ambiguous are not outcomes.
type EvidenceRow struct {
	Sequence       uint64 `json:"source_sequence"`
	Operation      string `json:"operation"`
	Comparison     string `json:"status"`
	ExpectedSHA256 string `json:"expected_sha256"`
	ActualSHA256   string `json:"actual_sha256,omitempty"`
	CallerSHA256   string `json:"caller_sha256,omitempty"`
	ExpectedBytes  int64  `json:"expected_response_bytes"`
	ActualBytes    *int64 `json:"actual_response_bytes,omitempty"`
	ExpectedCode   string `json:"expected_grpc_code"`
	ActualCode     string `json:"actual_grpc_code,omitempty"`
	ExpectedExit   *int32 `json:"expected_exit,omitempty"`
	ActualExit     *int32 `json:"actual_exit,omitempty"`
	Outcome        string `json:"operation_status,omitempty"`
	Truncated      bool   `json:"truncated"`
	FileSHA256     string `json:"file_sha256,omitempty"`
}

// NativeEvidence retains independently decoded rows when a private audit is incomplete.
// An error prohibits acceptance of the attempt, regardless of the individual rows.
func NativeEvidence(path string, plan Plan) ([]EvidenceRow, error) {
	rows := make([]EvidenceRow, len(plan.Calls))
	index := make(map[uint64]int, len(rows))
	for i, c := range plan.Calls {
		rows[i] = EvidenceRow{Sequence: c.Sequence, Operation: c.Operation, Comparison: "missing", ExpectedSHA256: c.ResponseSHA256, ExpectedBytes: c.ResponseBytes, ExpectedCode: c.ResponseCode}
		if c.Operation == "Exec" {
			rows[i].ExpectedExit = &c.ExitCode
		}
		index[c.Sequence] = i
	}
	valid := true
	err := readPrivateAuditStream(path, false, func(input io.Reader) error {
		lines := bufio.NewScanner(input)
		lines.Buffer(nil, int(maxTimingAuditBytes))
		for lines.Scan() {
			var a struct {
				SourceSequence uint64 `json:"replay_source_sequence"`
				OperationClass string `json:"operation_class"`
				Hash           string `json:"response_sha256"`
				Bytes          *int64 `json:"response_bytes"`
				Code           string `json:"grpc_code"`
				Exit           *int32 `json:"exit_code"`
				Status         string `json:"status"`
				ReplayError    string `json:"replay_error"`
				FileSHA256     string `json:"sha256"`
				Truncated      bool   `json:"truncated"`
			}
			if err := json.Unmarshal(lines.Bytes(), &a); err != nil {
				valid = false
				continue
			}
			i, ok := index[a.SourceSequence]
			if !ok {
				valid = false
				continue
			}
			r := &rows[i]
			if r.Comparison != "missing" {
				r.Comparison = "ambiguous"
				valid = false
				continue
			}
			r.ActualBytes, r.ActualCode, r.ActualSHA256, r.Outcome, r.FileSHA256, r.Truncated = a.Bytes, a.Code, a.Hash, a.Status, a.FileSHA256, a.Truncated
			if r.Operation == "Exec" {
				r.ActualExit = a.Exit
			}
			h, err := hex.DecodeString(a.Hash)
			if err != nil || len(h) != sha256.Size || hex.EncodeToString(h) != a.Hash || a.OperationClass != operationClass(r.Operation) || a.Bytes == nil || *a.Bytes <= 0 || a.ReplayError != "" || a.Code != "OK" || a.Status != "completed" || r.Operation == "Exec" && (a.Exit == nil || *a.Exit < 0 || *a.Exit > 255) {
				r.Comparison = "invalid"
				valid = false
				continue
			}
			r.Comparison = "matched"
			if a.Hash != r.ExpectedSHA256 || *a.Bytes != r.ExpectedBytes || a.Code != r.ExpectedCode || r.ExpectedExit != nil && *r.ExpectedExit != *r.ActualExit {
				r.Comparison = "drifted"
			}
		}
		return lines.Err()
	})
	for _, r := range rows {
		if r.Comparison == "missing" {
			valid = false
		}
	}
	if !valid {
		err = errors.Join(err, errors.New("incomplete or invalid native audit"))
	}
	return rows, err
}
