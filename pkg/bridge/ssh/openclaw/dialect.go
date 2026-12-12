// Package openclaw adapts OpenClaw's native SSH command and workspace dialect.
package openclaw

import (
	"maps"
	"slices"
	"strings"

	"github.com/hyscale-lab/aries/pkg/bridge/ssh"
	"github.com/hyscale-lab/aries/pkg/core"
)

// Dialect preserves OpenClaw's pinned workspace controls and quoting grammar.
// It owns no transport or execution lifecycle.
type Dialect struct {
	validationRoot string
	// skillsHome is the prepared directory, outside the task's files, that
	// holds OpenClaw's copy of the skills. It is empty when the sandbox
	// gave the copy no place, and the native skills commands are then
	// drained, as they were before.
	skillsHome string
}

// workspaceUploadClass is the native class of OpenClaw's skills upload.
const workspaceUploadClass = "workspace_upload"

var _ ssh.Dialect = Dialect{}

func (Dialect) Policy() ssh.Policy {
	return ssh.Policy{
		UnsupportedRequests:   ssh.RejectAndClose,
		InvalidOperationClass: "exec",
	}
}

func (dialect Dialect) Prepare(encoded, workdir string) (ssh.Prepared, *ssh.Refusal) {
	remote, err := decodeRemoteCommand(encoded)
	if err != nil {
		return ssh.Prepared{}, rejected()
	}
	validationRoot := workdir
	if dialect.validationRoot != "" {
		validationRoot = dialect.validationRoot
	}
	prepared := prepareRemoteCommand(remote, validationRoot, dialect.skillsHome)
	prepared.command.Dir = workdir
	action := ssh.Execute
	switch {
	case prepared.suppressed:
		action = ssh.DrainOnly
	case prepared.reportSuccess:
		action = ssh.ExecuteReportSuccess
	}
	return ssh.Prepared{
		Command: prepared.command, Action: action,
		HashInput: prepared.encoded, Display: replayDisplayCommand(prepared.command, prepared.operationClass),
		OperationClass: prepared.operationClass, RefusalClass: "exec",
		WorkspaceHome: prepared.workspaceHome,
		Environment:   slices.Sorted(maps.Keys(prepared.command.Env)),
	}, nil
}

func rejected() *ssh.Refusal {
	return &ssh.Refusal{OperationClass: "exec", Status: "rejected", Message: "invalid remote command"}
}

func (remote remoteCommand) command(workdir string) core.Command {
	index := 0
	environment := make(map[string]string)
	if remote.argv[0] == remoteEnv {
		index++
		for remote.argv[index] != remoteShell {
			name, value, _ := strings.Cut(remote.argv[index], "=")
			environment[name] = value
			index++
		}
	}
	if len(environment) == 0 {
		environment = nil
	}
	return core.Command{Path: remote.argv[index], Args: append([]string(nil), remote.argv[index+1:]...), Dir: workdir, Env: environment}
}

func replayDisplayCommand(command core.Command, class string) string {
	if class != "exec" {
		return ""
	}
	if command.Path == remoteShell && len(command.Args) >= 2 && command.Args[0] == "-c" {
		return command.Args[1]
	}
	return command.Path
}

func operationClass(command core.Command) string {
	if command.Path == remoteShell && matchesExactArgv(command.Args, "-c", directoryUploadScript, directoryUploadLabel, virtualSkillsWorkspace, virtualRuntimeRoot) {
		return workspaceUploadClass
	}
	return "exec"
}
