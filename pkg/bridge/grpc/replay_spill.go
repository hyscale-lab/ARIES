package grpc

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/hyscale-lab/aries/internal/replayspill"
	sandboxv1 "github.com/hyscale-lab/aries/pkg/bridge/grpc/v1"
	"github.com/hyscale-lab/aries/pkg/bridge/internal/bridgekit"
	"github.com/hyscale-lab/aries/pkg/replay"
	"google.golang.org/grpc/metadata"
)

const spillStagePrefix = ".aries-stdout-"
const spillStageTokenBytes = 16
const spillStageOverhead = len("capture\x00\x00"+spillStagePrefix+"\x00\x00") + spillStageTokenBytes*2

func parseHarborStdoutSpill(fields map[string]json.RawMessage, record toolCallRecord, unchecked bool) (*replay.StdoutSpill, error) {
	if !unchecked {
		return nil, errors.New("Harbor Bash stdout spill comparison evidence is unavailable")
	}
	for key := range fields {
		switch key {
		case "sequence", "run_id", "task_id", "sandbox_id", "tool_call_id", "step_target_at", "status",
			"operation_class", "path", "workdir", "command", "command_hash", "argv",
			"stdin", "stdin_bytes", "stdin_encoding", "stdout_spill":
		default:
			return nil, errors.New("Harbor Bash stdout spill has unsupported fields")
		}
	}
	sub, err := harborFields(fields["stdout_spill"])
	var spill replay.StdoutSpill
	const spillFields = 2
	if err != nil || len(sub) != spillFields || !decodeEditString(sub["path"], &spill.Path) {
		return nil, errors.New("invalid Harbor Bash stdout spill fields")
	}
	if !validReplayNumber(sub["recorded_size"]) || json.Unmarshal(sub["recorded_size"], &spill.RecordedSize) != nil {
		return nil, errors.New("invalid Harbor Bash stdout spill size")
	}
	if !slices.Equal(record.Argv, []string{bridgekit.RemoteShellPath, "-c", record.Command}) {
		return nil, errors.New("Harbor Bash stdout spill requires the recorded non-login argv")
	}
	return &spill, validateHarborStdoutSpill(&spill, record.Command)
}

func validateHarborStdoutSpill(spill *replay.StdoutSpill, script string) error {
	name := spill.Path
	if len(name) >= linuxPathMax || !utf8.ValidString(name) || !path.IsAbs(name) || name == "/" ||
		name != path.Clean(name) || strings.ContainsAny(name, "\x00\r\n") || name != strings.TrimSpace(name) {
		return errors.New("invalid Harbor Bash stdout spill path")
	}
	if spill.RecordedSize <= 0 {
		return errors.New("invalid Harbor Bash stdout spill size")
	}
	if script == "" || !utf8.ValidString(script) || strings.ContainsRune(script, 0) ||
		len(name)+len(script)+spillStageOverhead > bridgekit.MaxRecordedInputBytes {
		return errors.New("invalid or oversized Harbor Bash stdout spill script")
	}
	return nil
}

func spillInput(action replayspill.Phase, name, stage, script string) []byte {
	return []byte(string(action) + "\x00" + name + "\x00" + stage + "\x00" + script + "\x00")
}

func replayHarborStdoutSpill(ctx context.Context, client sandboxv1.SandboxClient, call replay.Call) (err error) {
	spill := call.StdoutSpill
	if err := validateHarborStdoutSpill(spill, call.Script); err != nil {
		return fmt.Errorf("replay call %d: %w", call.Sequence, err)
	}
	var token [spillStageTokenBytes]byte
	if _, err := rand.Read(token[:]); err != nil {
		return err
	}
	stage := fmt.Sprintf("%s%x", spillStagePrefix, token)
	run := func(callCtx context.Context, action replayspill.Phase, script string) (*sandboxv1.ExecResponse, error) {
		reply, rpcErr := client.Exec(callCtx, &sandboxv1.ExecRequest{
			Script: replayspill.Script(action),
			Stdin:  spillInput(action, spill.Path, stage, script),
		})
		return reply, checkHarborExec(call, reply, rpcErr, true)
	}
	helperMetadata, _ := metadata.FromOutgoingContext(ctx)
	helperMetadata.Delete(replaySourceSequenceKey)
	helperCtx := metadata.NewOutgoingContext(context.WithoutCancel(ctx), helperMetadata)
	bounded := func(action replayspill.Phase) (*sandboxv1.ExecResponse, error) {
		fresh, cancel := context.WithTimeout(helperCtx, defaultBridgeCleanup)
		defer cancel()
		return run(fresh, action, "")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	unconfirmed := func(phase string, cause error) error {
		return errors.Join(fmt.Errorf("replay call %d Bash stdout spill %s is unconfirmed", call.Sequence, phase), cause)
	}
	prepared, prepareErr := bounded(replayspill.Prepare)
	if prepareErr == nil && prepared.GetExitCode() != 0 && string(prepared.GetStdout()) == "rejected\n" {
		return fmt.Errorf("replay call %d Bash stdout spill preparation failed", call.Sequence)
	}
	if prepareErr != nil || prepared.GetExitCode() != 0 || string(prepared.GetStdout()) != "prepared\n" {
		return unconfirmed("preparation", prepareErr)
	}
	cleanupAllowed := true
	defer func() {
		if err != nil && cleanupAllowed {
			cleaned, cleanupErr := bounded(replayspill.Cleanup)
			if cleanupErr != nil || cleaned.GetExitCode() != 0 {
				err = errors.Join(err, fmt.Errorf("replay call %d Bash stdout spill cleanup is unconfirmed", call.Sequence), cleanupErr)
			}
		}
	}()
	if err := ctx.Err(); err != nil {
		return err
	}
	// A canceled capture cannot recreate the stage after cleanup or publish it.
	captured, err := run(ctx, replayspill.Capture, call.Script)
	if err != nil {
		return err
	}
	if string(captured.GetStdout()) != "captured\n" {
		return fmt.Errorf("replay call %d Bash stdout capture failed", call.Sequence)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// As with WriteFile, a rename that starts has its own bounded context.
	published, err := bounded(replayspill.Publish)
	if err == nil && published.GetExitCode() != 0 && string(published.GetStdout()) == "rejected\n" {
		return fmt.Errorf("replay call %d Bash stdout publication failed", call.Sequence)
	}
	if err != nil || published.GetExitCode() != 0 || string(published.GetStdout()) != "published\n" {
		// The helper may still publish. Leave its path alone and rely on sandbox teardown.
		cleanupAllowed = false
		return unconfirmed("publication", err)
	}
	return nil
}
