package grpc

import (
	"bytes"
	"fmt"

	"github.com/hyscale-lab/aries/pkg/bridge/internal/bridgekit"
)

// toolCallRecord is the gRPC line of tool-calls.jsonl.
type toolCallRecord struct {
	bridgekit.ToolCallRecord
	PID uint32 `json:"pid,omitempty"`
}

// rawGRPCRecord is one entry of grpc_raw.log. It holds the identity and label
// fields of a call: a grant service records no request content.
type rawGRPCRecord struct {
	SandboxID      string
	OperationClass string
	Status         string
	RunID          string
	TaskID         string
	ContainerID    string
}

func (record rawGRPCRecord) RenderRaw(sequence uint64, timestamp string) ([]byte, error) {
	var output bytes.Buffer
	output.WriteString("--- ARIES GRPC CALL BEGIN ---\n")
	bridgekit.WriteRawField(&output, "sequence", fmt.Sprint(sequence))
	bridgekit.WriteRawField(&output, "sandbox_id", record.SandboxID)
	bridgekit.WriteRawField(&output, "timestamp", timestamp)
	bridgekit.WriteRawField(&output, "operation_class", record.OperationClass)
	bridgekit.WriteRawField(&output, "status", record.Status)
	bridgekit.WriteRawField(&output, "run_id", record.RunID)
	bridgekit.WriteRawField(&output, "task_id", record.TaskID)
	bridgekit.WriteRawField(&output, "container_id", record.ContainerID)
	output.WriteString("--- ARIES GRPC CALL END ---\n")
	return output.Bytes(), nil
}
