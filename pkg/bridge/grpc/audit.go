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
	// Files holds one entry per file that a file call moved.
	Files []fileRecord `json:"files,omitempty"`
}

// fileRecord is one entry of a grant file call: the path, the byte count of
// the content the call moved, and the SHA-256 of that content when it completed.
type fileRecord struct {
	Path   string `json:"path"`
	Bytes  int64  `json:"bytes"`
	SHA256 string `json:"sha256,omitempty"`
}

// rawGRPCRecord is one entry of grpc_raw.log. It holds the identity and label
// fields of a call and, for a file call, the path, the byte count and the
// digest. A grant service records no request content.
type rawGRPCRecord struct {
	SandboxID      string
	OperationClass string
	Status         string
	RunID          string
	TaskID         string
	ContainerID    string
	Files          []fileRecord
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
	record.renderFiles(&output)
	output.WriteString("--- ARIES GRPC CALL END ---\n")
	return output.Bytes(), nil
}

// renderFiles writes the file fields. One file uses the legacy field names; a
// list prefixes each name with its index.
func (record rawGRPCRecord) renderFiles(output *bytes.Buffer) {
	switch len(record.Files) {
	case 0:
	case 1:
		record.writeFile(output, record.Files[0], "")
	default:
		bridgekit.WriteRawField(output, "files", fmt.Sprint(len(record.Files)))
		for i, file := range record.Files {
			record.writeFile(output, file, fmt.Sprintf("files.%d.", i))
		}
	}
}

func (rawGRPCRecord) writeFile(output *bytes.Buffer, file fileRecord, prefix string) {
	bridgekit.WriteRawField(output, prefix+"path", file.Path)
	bridgekit.WriteRawField(output, prefix+"bytes", fmt.Sprint(file.Bytes))
	bridgekit.WriteRawField(output, prefix+"sha256", file.SHA256)
}
