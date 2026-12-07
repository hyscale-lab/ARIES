package toolathlon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/runner"
)

var evalTimeout = 15 * time.Minute

// trajectoryStub is the trajectory file Toolathlon's container_eval reads.
// Its grader trusts nothing in it: the task config is replaced from the
// bundle preserved on the host, and the status from --agent_exit_code. What
// it grades is the sandbox state — the workspace files and the self-hosted
// applications — which is the ARIES evaluation contract. No pinned grader
// reads the messages, so an empty list is the honest value: the harness's
// own trajectory is a separate ARIES artifact.
const trajectoryStub = `{"config": {}, "status": "success", "messages": [], "tool_calls": {},` +
	` "aries": "trajectory stub written by the ARIES Toolathlon adapter; the agent ran in the harness"}` + "\n"

// injectBundle uploads the trusted bundle kept in memory since preparation
// through a private temporary file, removed as soon as the upload returns:
// the run directory holds only the scrubbed copy.
func injectBundle(ctx context.Context, sandbox runner.Sandbox, bundle []byte) error {
	dir, err := os.MkdirTemp("", "aries-toolathlon-bundle-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "task_bundle.json")
	if err := os.WriteFile(path, bundle, 0o600); err != nil {
		return err
	}
	return sandbox.Upload(ctx, path, bundleContainerPath)
}

// evalResult is Toolathlon's eval_res.json.
type evalResult struct {
	Pass    *bool  `json:"pass"`
	Details string `json:"details"`
	Failure string `json:"failure"`
}

// Evaluate restores the grader, re-installs the pinned project tree over
// whatever the agent left of it, confirms the evaluator's runtime is the
// one inventoried before the agent existed (runtime.go), re-injects the
// trusted bundle, and runs Toolathlon's container_eval against the sandbox
// the agent left behind. The gateway and the loopback forwarder are still
// running: graders for application-backed tasks query the applications the
// same way preprocess seeded them.
func (b *Benchmark) Evaluate(ctx context.Context, task core.Task, sandbox runner.Sandbox, _ runner.EvaluationSandboxes, _ *core.Response) (core.Evaluation, error) {
	started := time.Now()
	evaluation := core.Evaluation{Status: core.StatusFailed, VerifierStatus: core.StatusFailed}
	// Errors may quote the grader's output, which may quote a credential.
	scrub := b.scrubber()
	finish := func(err error) (core.Evaluation, error) {
		evaluation.Duration = time.Since(started)
		err = scrub.err(err)
		if err != nil {
			evaluation.Error = err.Error()
		}
		return evaluation, err
	}

	if sandbox == nil {
		return finish(errors.New("toolathlon evaluator requires a live sandbox"))
	}
	b.mu.RLock()
	details, ok := b.details[task.ID]
	b.mu.RUnlock()
	if !ok {
		return finish(fmt.Errorf("toolathlon task %q was not loaded by Tasks", task.ID))
	}
	if details.stashed == nil {
		return finish(fmt.Errorf("toolathlon task %q was not prepared", task.ID))
	}
	if err := VerifyRevision(ctx, b.root, b.revision); err != nil {
		return finish(fmt.Errorf("reverify toolathlon checkout before evaluation: %w", err))
	}

	hostDir := filepath.Join(b.outputDir, task.ID, "toolathlon")
	stashHostPath := filepath.Join(hostDir, "artifact-stash.tar")
	manifestBeforePath := filepath.Join(hostDir, runtimeManifestHostName)
	manifestAfterPath := filepath.Join(hostDir, "runtime-manifest-after.txt")
	evalLogPath := filepath.Join(hostDir, "eval.log")
	evalResultHostPath := filepath.Join(hostDir, "eval_res.json")
	gatewayLogHostPath := filepath.Join(hostDir, "gateway.log")
	evaluation.LogPaths = []string{evalLogPath, evalResultHostPath}
	for _, path := range []string{evalLogPath, evalResultHostPath, gatewayLogHostPath} {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return finish(fmt.Errorf("remove stale evaluator artifact %q: %w", path, err))
		}
	}
	if len(details.bundle) == 0 {
		return finish(fmt.Errorf("toolathlon task %q has no trusted task bundle from preparation", task.ID))
	}
	for _, path := range []string{stashHostPath, manifestBeforePath} {
		if _, err := os.Stat(path); err != nil {
			return finish(fmt.Errorf("trusted preparation artifact missing: %w", err))
		}
	}

	// The gateway log is telemetry, not evidence; its absence is not an
	// evaluation failure.
	if err := sandbox.Download(ctx, gatewayLogPath, gatewayLogHostPath); err == nil {
		// Servers log their requests, headers included.
		if err := scrub.file(gatewayLogHostPath); err != nil {
			return finish(fmt.Errorf("scrub gateway log: %w", err))
		}
		evaluation.LogPaths = append(evaluation.LogPaths, gatewayLogHostPath)
	}

	if err := restoreArtifacts(ctx, sandbox, details.name, stashHostPath, details.stashed); err != nil {
		return finish(fmt.Errorf("restore grader artifacts: %w", err))
	}
	// The evaluator's own code -- container_eval and everything it imports
	// from the project tree -- comes back from the verified host checkout,
	// not from the sandbox the agent had root in. The task directory is
	// left as restored: preprocess writes the ground truth some graders read
	// (seeded product IDs, expected results), and the stash carries that
	// state; the checkout's copy would be stale.
	if err := b.installProject(ctx, sandbox, "", nil, hostDir); err != nil {
		return finish(fmt.Errorf("reinstall project code before evaluation: %w", err))
	}
	// The reinstall put the checkout's example token file back; a grader
	// that talks to the account needs the real one, from the host, not
	// whatever the agent left.
	if details.needsCredentials {
		if err := b.installCredentials(ctx, sandbox, hostDir); err != nil {
			return finish(fmt.Errorf("reinstall credentials before evaluation: %w", err))
		}
	}
	if err := writeRuntimeManifest(ctx, sandbox, manifestAfterPath); err != nil {
		return finish(fmt.Errorf("inventory evaluator runtime after harness: %w", err))
	}
	if err := compareRuntimeManifests(manifestBeforePath, manifestAfterPath); err != nil {
		return finish(err)
	}
	// Anything the agent left at the two paths the grader reads is discarded.
	if err := removePaths(ctx, sandbox, []string{trajectoryPath, evalResultPath, bundleContainerPath}); err != nil {
		return finish(fmt.Errorf("clear grader inputs: %w", err))
	}
	stubHostPath := filepath.Join(hostDir, "traj_log.json")
	if err := os.WriteFile(stubHostPath, []byte(trajectoryStub), 0o600); err != nil {
		return finish(fmt.Errorf("write trajectory stub: %w", err))
	}
	if err := sandbox.Upload(ctx, stubHostPath, trajectoryPath); err != nil {
		return finish(fmt.Errorf("inject trajectory stub: %w", err))
	}
	if err := injectBundle(ctx, sandbox, details.bundle); err != nil {
		return finish(fmt.Errorf("inject trusted task bundle: %w", err))
	}

	command := uvCommand(
		"run", "python", "-m", "scripts.decoupled.container_eval",
		"--bundle_file", bundleContainerPath,
		"--require_resolved_task_config",
		"--consume_bundle",
		"--agent_exit_code", "0",
	)
	// Bytecode is compiled into a prefix the agent never saw, so a planted
	// .pyc is never loaded; the user site directory is disabled for the
	// same reason (see runtime.go).
	command.Env = map[string]string{"PYTHONPYCACHEPREFIX": pycachePrefixPath, "PYTHONNOUSERSITE": "1"}
	command.Timeout = evalTimeout
	result, execErr := sandbox.Exec(ctx, command)
	var artifactErrors []error
	if err := os.WriteFile(evalLogPath, []byte(scrub.text(result.Stdout+result.Stderr)), 0o600); err != nil {
		artifactErrors = append(artifactErrors, fmt.Errorf("write evaluator log: %w", err))
	}
	if err := sandbox.Download(ctx, evalResultPath, evalResultHostPath); err != nil {
		artifactErrors = append(artifactErrors, fmt.Errorf("download evaluator result: %w", err))
	} else if err := scrub.file(evalResultHostPath); err != nil {
		artifactErrors = append(artifactErrors, fmt.Errorf("scrub evaluator result: %w", err))
	}
	if execErr != nil {
		artifactErrors = append(artifactErrors, fmt.Errorf("run toolathlon evaluator: %w", execErr))
	}
	if len(artifactErrors) != 0 {
		return finish(errors.Join(artifactErrors...))
	}
	// container_eval exits 1 for a graded failure as well as for a crash;
	// the result file, not the exit code, is the verdict.
	parsed, err := parseEvalResultFile(evalResultHostPath)
	if err != nil {
		return finish(fmt.Errorf("%w (evaluator exit code %d)", err, result.ExitCode))
	}
	if parsed.Pass == nil {
		return finish(fmt.Errorf("toolathlon evaluator did not grade the task: %s", strings.TrimSpace(parsed.Details)))
	}
	if *parsed.Pass {
		evaluation.Score = 1
		evaluation.Reward = 1
		evaluation.Status = core.StatusSucceeded
		evaluation.VerifierStatus = core.StatusSucceeded
	}
	return finish(nil)
}

func parseEvalResultFile(path string) (evalResult, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return evalResult{}, fmt.Errorf("read evaluator result: %w", err)
	}
	return parseEvalResult(content)
}

func parseEvalResult(content []byte) (evalResult, error) {
	var parsed evalResult
	if err := json.Unmarshal(content, &parsed); err != nil {
		return evalResult{}, fmt.Errorf("parse evaluator result: %w", err)
	}
	return parsed, nil
}
