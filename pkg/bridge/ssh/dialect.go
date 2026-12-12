package ssh

import "github.com/hyscale-lab/aries/pkg/core"

// Dialect adapts harness command semantics without owning transport or execution.
type Dialect interface {
	Prepare(encoded, workdir string) (Prepared, *Refusal)
	Policy() Policy
}

// StreamLocalDialect optionally carries native Unix socket streams through the
// exact same sandbox execution capability as exec channels.
type StreamLocalDialect interface {
	PrepareStreamLocal(socket, workdir string) (Prepared, *Refusal)
}

type Action uint8

const (
	Execute Action = iota
	DrainOnly
	// ExecuteReportSuccess runs the command and reports success to the
	// harness whatever it exits with. It is for native scaffolding a
	// harness does not expect to fail and whose failure must not end the
	// agent's session; the real exit code and the cause reach the
	// evidence.
	ExecuteReportSuccess
)

// Prepared separates exact execution from the native evidence representation.
type Prepared struct {
	Command                                                         core.Command
	Action                                                          Action
	HashInput, Display, OperationClass, RefusalClass, WorkspaceHome string
	Environment                                                     []string
}

// Refusal distinguishes malformed input from native policy denial.
type Refusal struct {
	OperationClass, Status, Message string
}

type UnsupportedRequests uint8

const (
	RejectAndClose UnsupportedRequests = iota
	RejectAndContinue
)

type Policy struct {
	UnsupportedRequests   UnsupportedRequests
	InvalidOperationClass string
	RefusedExitCode       int
	// SummarizeTruncatedInput records only a summary of oversized native
	// protocol input in structured evidence, even for a printable prefix.
	SummarizeTruncatedInput bool
}
