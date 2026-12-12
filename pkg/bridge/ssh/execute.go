package ssh

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/hyscale-lab/aries/pkg/bridge/internal/bridgekit"
	"github.com/hyscale-lab/aries/pkg/core"
	gossh "golang.org/x/crypto/ssh"
)

type byteCounter struct {
	writer io.Writer
	n      atomic.Int64
}

func (counter *byteCounter) Write(content []byte) (int, error) {
	n, err := counter.writer.Write(content)
	counter.n.Add(int64(n))
	return n, err
}

func (counter *byteCounter) count() int64 { return counter.n.Load() }

// recordedInput relays task stdin and retains a bounded snapshot of it for
// evidence. Retention is bounded; relaying is not. A native executor such as
// Codex's exec-server keeps one stdin open for the whole session, so failing
// the read at the cap would end the agent's tool access rather than its
// evidence. Past the cap the record keeps the retained prefix, the exact total
// byte count, and a truncation mark.
type recordedInput struct {
	reader    io.Reader
	mu        sync.Mutex
	n         int64
	data      bytes.Buffer
	truncated bool
}

func (input *recordedInput) Read(content []byte) (int, error) {
	n, err := input.reader.Read(content)
	if n > 0 {
		input.mu.Lock()
		input.n += int64(n)
		if remaining := bridgekit.MaxRecordedInputBytes - input.data.Len(); n > remaining {
			_, _ = input.data.Write(content[:remaining])
			input.truncated = true
		} else {
			_, _ = input.data.Write(content[:n])
		}
		input.mu.Unlock()
	}
	return n, err
}

// record snapshots the count, the retained bytes and the truncation mark
// together. The structured text is the retained prefix when it is printable
// UTF-8; otherwise a note says how many bytes were retained and where.
func (input *recordedInput) record(retainedRaw bool) (int64, string, string, []byte, bool) {
	input.mu.Lock()
	count := input.n
	content := bytes.Clone(input.data.Bytes())
	truncated := input.truncated
	input.mu.Unlock()
	if bridgekit.SafeStructuredText(content) {
		return count, string(content), "utf-8", content, truncated
	}
	// The cap may split a multibyte character. Only that incomplete suffix is
	// dropped from the readable text; the raw record keeps the exact bytes.
	if truncated {
		if text := trimIncompleteRune(content); len(text) != len(content) && bridgekit.SafeStructuredText(text) {
			return count, string(text), "utf-8", content, truncated
		}
	}
	// Without the raw log the bytes are retained nowhere, so the note must not
	// point at an artifact this run did not write.
	note := fmt.Sprintf("[binary input omitted; %d bytes not retained]", count)
	if retainedRaw && truncated {
		note = fmt.Sprintf("[binary input omitted; first %d of %d bytes retained in ssh_raw.log]", len(content), count)
	} else if retainedRaw {
		note = fmt.Sprintf("[binary input omitted; %d bytes retained in ssh_raw.log]", count)
	}
	return count, note, "binary-omitted", content, truncated
}

// trimIncompleteRune drops a trailing partial UTF-8 sequence, at most three
// bytes, and leaves any other content unchanged.
func trimIncompleteRune(content []byte) []byte {
	for back := 1; back <= 3 && back <= len(content); back++ {
		start := len(content) - back
		if !utf8.RuneStart(content[start]) {
			continue
		}
		if !utf8.FullRune(content[start:]) {
			return content[:start]
		}
		break
	}
	return content
}

func (session *bridgeSession) execute(ctx context.Context, channel gossh.Channel, prepared Prepared, audit requestAudit) int {
	started := time.Now()
	stdin := &recordedInput{reader: channel}
	stdout := &byteCounter{writer: channel}
	stderr := &byteCounter{writer: channel.Stderr()}
	var result core.CommandResult
	var err error
	if prepared.Action == DrainOnly {
		_, err = io.Copy(io.Discard, stdin)
	} else {
		result, err = session.sandbox.ExecStream(ctx, prepared.Command, stdin, stdout, stderr)
	}
	exitCode := result.ExitCode
	status, message := "completed", ""
	if err != nil {
		exitCode = 255
		status, message = "failed", "sandbox execution failed"
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			status, message = "canceled", "session canceled"
		}
	}
	if exitCode < 0 || exitCode > 255 {
		exitCode = 255
	}
	// Native scaffolding reports success however it ended, as it did when
	// the bridge only drained it. The record keeps the real exit code and
	// names the substitution.
	reported := exitCode
	if prepared.Action == ExecuteReportSuccess && (exitCode != 0 || err != nil) {
		reported = 0
		if message == "" {
			message = "native scaffolding failed; success reported to the harness"
		} else {
			message += "; success reported to the harness"
		}
	}
	retainRaw := session.audit.RetainsRaw()
	stdinBytes, stdinContent, stdinEncoding, rawStdin, stdinTruncated := stdin.record(retainRaw)
	if stdinTruncated && session.dialect.Policy().SummarizeTruncatedInput {
		stdinEncoding = "truncated-prefix"
		stdinContent = fmt.Sprintf("[stream input truncated; %d total bytes; input bytes not retained]", stdinBytes)
		if retainRaw {
			stdinContent = fmt.Sprintf("[stream input truncated; %d total bytes; %d prefix bytes retained in ssh_raw.log]", stdinBytes, len(rawStdin))
		}
	}
	session.writeRecord(toolCallRecord{ToolCallRecord: bridgekit.ToolCallRecord{
		ContainerID: session.sandbox.ContainerID(), ContainerName: session.sandbox.ContainerName(),
		OperationClass: prepared.OperationClass, Path: prepared.Command.Path, Workdir: prepared.Command.Dir,
		CommandHash: bridgekit.CommandHash(prepared.HashInput),
		Command:     prepared.Display, WorkspaceHome: prepared.WorkspaceHome, Environment: prepared.Environment,
		Argv:  append([]string{prepared.Command.Path}, prepared.Command.Args...),
		Stdin: stdinContent, StdinEncoding: stdinEncoding,
		StdinBytes: stdinBytes, StdoutBytes: stdout.count(), StderrBytes: stderr.count(),
		ExitCode: exitCode, StartedAt: bridgekit.FormatTime(started), DurationMS: time.Since(started).Milliseconds(),
		Status: status, Error: message,
	}, StdinTruncated: stdinTruncated, RequestType: audit.requestType, WantReply: audit.wantReply,
	}, rawRecord(audit, stdinBytes, rawStdin, status))
	return reported
}

func (session *bridgeSession) logRejected(audit requestAudit, kind string) {
	session.logRequestFailure(audit, kind, "rejected", "invalid remote command")
}

// logRequestFailure records a request that never reached the sandbox. The kind
// is whatever decoding established before the failure, so a refused file sync
// is not filed as an agent command; kindUnknown marks a payload that never
// decoded far enough to classify.
func (session *bridgeSession) logRequestFailure(audit requestAudit, kind, status, message string) {
	session.writeRecord(toolCallRecord{ToolCallRecord: bridgekit.ToolCallRecord{
		ContainerID: session.sandbox.ContainerID(), ContainerName: session.sandbox.ContainerName(),
		OperationClass: kind, CommandHash: bridgekit.CommandHash(audit.remoteCommand),
		StdinEncoding: "utf-8",
		// The request never ran, so the record must not carry the exit code of
		// a successful command.
		ExitCode:  session.dialect.Policy().RefusedExitCode,
		StartedAt: bridgekit.FormatTime(time.Now()),
		Status:    status, Error: message,
	}, RequestType: audit.requestType, WantReply: audit.wantReply,
	}, rawRecord(audit, 0, nil, status))
}

func rawRecord(audit requestAudit, stdinBytes int64, stdin []byte, status string) rawSSHRecord {
	return rawSSHRecord{
		RequestType: audit.requestType, WantReply: audit.wantReply,
		WireCommand: audit.remoteCommand, Payload: bytes.Clone(audit.payload), PayloadBytes: int64(len(audit.payload)),
		Stdin: bytes.Clone(stdin), StdinBytes: stdinBytes, Status: status,
	}
}

func (session *bridgeSession) writeRecord(record toolCallRecord, raw rawSSHRecord) {
	record.SandboxID = session.sandboxID
	raw.SandboxID = session.sandboxID
	record.RunID = session.sandbox.RunID()
	record.TaskID = session.sandbox.TaskID()
	raw.RunID = session.sandbox.RunID()
	raw.TaskID = session.sandbox.TaskID()
	raw.ContainerID = session.sandbox.ContainerID()
	session.audit.Enqueue(&record, raw)
}
