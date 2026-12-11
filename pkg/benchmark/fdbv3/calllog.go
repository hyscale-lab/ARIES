package fdbv3

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
)

const (
	maxCallLogBytes = 4 << 20
	maxCallLogLines = 4096
	maxCallLogLine  = 64 << 10
)

// toolNames are upstream's twelve tools, the only names the server logs.
var toolNames = []string{
	"search_flights", "book_flight", "update_identity_doc",
	"get_card_benefits", "get_exchange_rate", "modify_autopay",
	"search_apartments", "calculate_commute", "update_search_filter",
	"track_order", "search_products", "add_to_cart",
}

// toolCall is one line of the tool server's log, in the shape upstream's
// lk_agent_tool.log_tool_call writes under its "call" key.
type toolCall struct {
	Function       string          `json:"function"`
	Args           json.RawMessage `json:"args"`
	TimestampStart float64         `json:"timestamp_start"`
	TimestampEnd   float64         `json:"timestamp_end"`
}

// parseCallLog reads the downloaded call log. The sandbox is untrusted, so
// every line must be one complete call record of a known tool with an
// object of arguments and finite, ordered wall-clock times; anything else
// refuses evaluation rather than being scored.
func parseCallLog(name string) ([]toolCall, error) {
	file, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() > maxCallLogBytes {
		return nil, fmt.Errorf("tool call log exceeds %d bytes", maxCallLogBytes)
	}
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 4096), maxCallLogLine)
	var calls []toolCall
	for line := 1; scanner.Scan(); line++ {
		text := bytes.TrimSpace(scanner.Bytes())
		if len(text) == 0 {
			continue
		}
		if len(calls) == maxCallLogLines {
			return nil, fmt.Errorf("tool call log has more than %d calls", maxCallLogLines)
		}
		var call toolCall
		decoder := json.NewDecoder(bytes.NewReader(text))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&call); err != nil {
			return nil, fmt.Errorf("tool call log line %d: %w", line, err)
		}
		// Anything after the record, even a stray closing brace, makes the
		// line malformed rather than a valid prefix.
		if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("tool call log line %d holds more than one record", line)
		}
		if !slices.Contains(toolNames, call.Function) {
			return nil, fmt.Errorf("tool call log line %d names unknown tool %q", line, call.Function)
		}
		var args map[string]json.RawMessage
		if err := json.Unmarshal(call.Args, &args); err != nil || args == nil {
			return nil, fmt.Errorf("tool call log line %d: args must be an object", line)
		}
		if !finite(call.TimestampStart) || !finite(call.TimestampEnd) || call.TimestampStart <= 0 || call.TimestampEnd < call.TimestampStart {
			return nil, fmt.Errorf("tool call log line %d has invalid timestamps", line)
		}
		calls = append(calls, call)
	}
	if err := scanner.Err(); err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			return nil, fmt.Errorf("tool call log has a line over %d bytes", maxCallLogLine)
		}
		return nil, fmt.Errorf("read tool call log: %w", err)
	}
	return calls, nil
}

// writeCallLog writes validated calls as JSON lines for the evaluator.
func writeCallLog(name string, calls []toolCall) error {
	var buffer bytes.Buffer
	for _, call := range calls {
		line, err := json.Marshal(call)
		if err != nil {
			return err
		}
		buffer.Write(line)
		buffer.WriteByte('\n')
	}
	return os.WriteFile(name, buffer.Bytes(), 0o600)
}

func finite(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}
