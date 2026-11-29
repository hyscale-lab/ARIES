package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/hyscale-lab/aries/pkg/bridge/control"
	v1 "github.com/hyscale-lab/aries/pkg/bridge/control/v1"
	"github.com/hyscale-lab/aries/pkg/bridge/target"
	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/deployment"
	"github.com/hyscale-lab/aries/pkg/replay"
	"github.com/hyscale-lab/aries/pkg/runner"
)

type targetExporter interface {
	ExportBridgeTarget() (core.BridgeTarget, error)
}

const sourceSchemaVersion = 1

type sourceMetadata struct {
	Backend, RuntimeID, RuntimeName, SandboxID, TargetRuntimeID string
	RunID                                                       string            `json:"run_id"`
	SchemaVersion                                               int               `json:"schema_version"`
	BenchmarkType                                               string            `json:"benchmark_type,omitempty"`
	TaskID                                                      string            `json:"task_id,omitempty"`
	OccurrenceID                                                string            `json:"occurrence_id"`
	Image                                                       string            `json:"image,omitempty"`
	BenchmarkRevisions                                          map[string]string `json:"benchmark_revisions,omitempty"`
	HarnessCompletedAt                                          string            `json:"harness_completed_at,omitempty"`
	ToolCallsBytes                                              *int64            `json:"tool_calls_bytes,omitempty"`
	ToolCallsSHA256                                             string            `json:"tool_calls_sha256,omitempty"`
	ReplayReady                                                 bool              `json:"replay_ready"`
}

// Session is one sandbox's immutable bridge access and evidence owner.
type Session struct {
	mu                                        sync.Mutex
	service                                   *Service
	outputRoot                                string
	started, stopped                          bool
	descriptor                                core.BridgeTarget
	sandbox                                   runner.Sandbox
	local, remote, helper                     string
	staged                                    bool
	wrapperOwner                              *replayWrapperOwner
	registered, exposed, released, collected  bool
	manifest                                  []*v1.Artifact
	evidenceErr                               error
	metadata                                  sourceMetadata
	occurrenceImage                           string
	sourceBound, taskBound, metadataFinalized bool
}

var _ runner.ToolBridge = (*Session)(nil)

func (s *Session) RecordSource(logicalID, image string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started || !s.service.options.CaptureReplay {
		return
	}
	s.metadata.TaskID, s.metadata.Image = logicalID, image
	s.sourceBound = logicalID != "" && image != ""
}
func (s *Session) RecordTask(image string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started || !s.service.options.CaptureReplay {
		return
	}
	s.occurrenceImage, s.taskBound = image, image != ""
}
func (s *Session) record() error {
	s.metadata.Backend = s.service.options.Launch.RuntimeBackend
	s.metadata.RuntimeID = s.service.runtimeID
	s.metadata.RuntimeName = s.service.runtimeName
	s.metadata.SandboxID = s.descriptor.SandboxID
	s.metadata.TargetRuntimeID = s.descriptor.RuntimeID
	s.metadata.RunID = s.descriptor.RunID
	s.metadata.OccurrenceID = s.descriptor.TaskID
	s.metadata.SchemaVersion = sourceSchemaVersion
	s.metadata.BenchmarkType = s.service.options.BenchmarkType
	s.metadata.BenchmarkRevisions = maps.Clone(s.service.options.BenchmarkRevisions)
	var metadata any = s.metadata
	if !s.service.options.CaptureReplay {
		metadata = struct{ Backend, RuntimeID, RuntimeName, SandboxID, TargetRuntimeID string }{s.metadata.Backend, s.metadata.RuntimeID, s.metadata.RuntimeName, s.metadata.SandboxID, s.metadata.TargetRuntimeID}
	}
	b, err := json.MarshalIndent(metadata, "", "  ")
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(s.local, ".runtime-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err = file.Write(b); err != nil {
		return errors.Join(err, file.Close())
	}
	if err = file.Sync(); err != nil {
		return errors.Join(err, file.Close())
	}
	if err = file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), filepath.Join(s.local, "runtime.json"))
}
func (s *Session) CompleteHarness(ctx context.Context) error {
	if !s.service.options.CaptureReplay || s.service.transport != "grpc" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.exposed || s.stopped {
		return errors.New("bridge session cannot record harness completion")
	}
	completed, err := s.service.client.CompleteSandbox(ctx, s.request())
	if err != nil {
		return err
	}
	if completed == nil || completed.SandboxId != s.descriptor.SandboxID {
		return errors.New("bridge completion identity differs")
	}
	if _, err = time.Parse(time.RFC3339Nano, completed.CompletedAt); err != nil {
		return fmt.Errorf("invalid bridge completion timestamp: %w", err)
	}
	s.metadata.HarnessCompletedAt = completed.CompletedAt
	return nil
}
func (s *Session) Start(ctx context.Context, sandbox runner.Sandbox) (core.ToolEndpoint, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var endpoint core.ToolEndpoint
	if s.started || s.stopped {
		return endpoint, errors.New("bridge session cannot be reused")
	}
	s.started = true
	s.service.mu.Lock()
	running := s.service.state == "running"
	s.service.mu.Unlock()
	if !running {
		return endpoint, errors.New("bridge service is not running")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	exporter, ok := sandbox.(targetExporter)
	if !ok {
		return endpoint, errors.New("sandbox cannot export a bridge target")
	}
	d, err := exporter.ExportBridgeTarget()
	if err != nil {
		return endpoint, err
	}
	if err = target.Validate(d); err != nil {
		return endpoint, err
	}
	if d.Backend != s.service.options.Launch.Config.Backend || d.RunID != s.service.options.RunID {
		return endpoint, errors.New("sandbox backend or run does not match bridge service")
	}
	s.descriptor = d
	s.local = filepath.Join(s.outputRoot, d.TaskID, "bridge")
	s.remote = filepath.Join(s.service.options.Launch.Config.OutputDir, d.SandboxID)
	if err = os.MkdirAll(s.local, 0700); err != nil {
		return endpoint, err
	}
	if err = s.record(); err != nil {
		return endpoint, err
	}
	if staging := s.staging(); staging != nil {
		// Staging precedes registration, and ownership of its removal is
		// retained from the first attempt so a partial start is still cleaned.
		s.sandbox, s.staged = sandbox, true
		if err = staging.Stage(ctx, sandbox, d); err != nil {
			return endpoint, fmt.Errorf("stage native executor: %w", err)
		}
	}
	if s.wrapperOwner != nil && s.wrapperOwner.invalidControl.Load() {
		return endpoint, errWrapperReadiness
	}
	s.registered = true // Retain cleanup ownership even if the response is lost.
	access, err := s.registerSandbox(ctx, control.Registration(d))
	if err != nil {
		return endpoint, err
	}
	if access.State != v1.State_READY || access.Endpoint == nil {
		return endpoint, fmt.Errorf("bridge sandbox registration failed: state %s: %s", access.State, access.Error)
	}
	native := access.Endpoint
	if native.Transport != s.service.transport || native.User != "aries" || native.Port == 0 || native.Port > 65535 {
		return endpoint, errors.New("invalid native bridge endpoint")
	}
	// Binding is reported by the child; deployment resolves the consumer address.
	address, err := s.service.options.Runtime.(deployment.ServiceRuntime).TaskAddress(ctx, s.service.runtimeID, int(native.Port))
	if err != nil {
		return endpoint, err
	}
	host, port, err := net.SplitHostPort(address)
	if err != nil || host == "" {
		return endpoint, errors.New("invalid resolved native endpoint")
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return endpoint, errors.New("invalid resolved native endpoint port")
	}
	endpoint = core.ToolEndpoint{Protocol: s.service.transport, Address: address, Username: native.User, Workdir: d.Workdir, LogPaths: []string{filepath.Join(s.local, "tool-calls.jsonl")}}
	if s.service.options.RetainRawLog {
		endpoint.LogPaths = append(endpoint.LogPaths, filepath.Join(s.local, rawLogName(s.service.transport)))
	}
	client := s.service.options.Client
	if client.SourcePath != "" {
		endpoint.ClientCommand = client.Command
		endpoint.ClientSourceFile = filepath.Join(s.local, filepath.Base(client.Command))
		s.helper = endpoint.ClientSourceFile
		if err = stageClientHelper(client.SourcePath, s.helper); err != nil {
			return core.ToolEndpoint{}, err
		}
	}
	s.exposed = true
	return endpoint, nil
}
func (s *Session) request() *v1.SandboxRequest {
	return &v1.SandboxRequest{SandboxId: s.descriptor.SandboxID}
}
func (s *Session) validateAccess(a *v1.SandboxAccess) error {
	if a == nil || a.SandboxId != s.descriptor.SandboxID {
		return errors.New("bridge sandbox identity differs")
	}
	return nil
}
func (s *Session) Stop(ctx context.Context) (stopErr error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopped = true
	if s.evidenceErr != nil {
		return errors.Join(s.evidenceErr, s.removeStaging(ctx), s.removeHelper())
	}
	if s.registered && !s.released {
		a, err := s.service.client.ReleaseSandbox(ctx, s.request())
		if err != nil {
			running, runErr := s.service.options.Runtime.Running(ctx, s.service.runtimeID)
			if runErr != nil || running {
				return errors.Join(fmt.Errorf("bridge release unconfirmed: %w", err), runErr)
			}
			s.released = true
			if s.exposed {
				s.evidenceErr = errors.New("bridge exited without finalized evidence")
				return errors.Join(s.evidenceErr, s.removeStaging(ctx), s.removeHelper())
			}
			s.collected = true
		} else {
			if err = s.validateAccess(a); err != nil {
				return err
			}
			if a.State != v1.State_RELEASED || a.CleanupError != "" {
				return fmt.Errorf("bridge access closure or evidence finalization unconfirmed (state %s): %s", a.State, a.CleanupError)
			}
			s.released = true
			s.manifest = a.Artifacts
			if !s.exposed && len(a.Artifacts) == 0 {
				s.collected = true
			}
		}
	}
	// Access is closed once release is confirmed, so the executor can leave
	// the sandbox before evaluation; evidence collection follows either way.
	if s.registered && !s.released {
		return errors.New("bridge release was not confirmed")
	}
	stagingCtx := ctx
	if deadline, bounded := ctx.Deadline(); bounded && s.wrapperOwner != nil && s.released && !s.collected {
		// Reserve half of the remaining cleanup time for the released audit.
		const cleanupShares = 2
		var cancel context.CancelFunc
		stagingCtx, cancel = context.WithTimeout(ctx, time.Until(deadline)/cleanupShares)
		defer cancel()
	}
	if err := s.removeStaging(stagingCtx); err != nil {
		if s.wrapperOwner == nil {
			return err
		}
		// A failed join does not invalidate the released bridge audit.
		defer func() { stopErr = errors.Join(err, stopErr) }()
	}
	if s.released && !s.collected {
		expected := map[string]bool{"tool-calls.jsonl": false}
		if s.service.options.RetainRawLog {
			expected[rawLogName(s.service.transport)] = false
		}
		for _, entry := range s.manifest {
			seen, ok := expected[entry.Name]
			if !ok || seen {
				return errors.New("bridge evidence manifest is incomplete or unexpected")
			}
			if entry.Status == "absent" && !s.exposed && entry.Size == 0 && entry.Sha256 == "" {
				expected[entry.Name] = true
				continue
			}
			if entry.Status != "complete" {
				return errors.New("bridge evidence manifest is incomplete or unexpected")
			}
			if err := collectArtifact(ctx, s.service.options.Runtime, s.service.runtimeID, s.remote, s.local, s.service.transport, Artifact{Name: entry.Name, Size: entry.Size, SHA256: entry.Sha256}); err != nil {
				return err
			}
			expected[entry.Name] = true
		}
		for _, seen := range expected {
			if !seen {
				return errors.New("bridge evidence missing from finalized manifest")
			}
		}
		s.collected = true
	}
	if s.service.options.CaptureReplay && s.exposed && s.collected && !s.metadataFinalized {
		var manifest *v1.Artifact
		for _, entry := range s.manifest {
			if entry.Name == "tool-calls.jsonl" {
				manifest = entry
				break
			}
		}
		if manifest == nil {
			return errors.Join(errors.New("bridge tool-call evidence is missing"), s.removeHelper())
		}
		collected, err := finalizeArtifacts(s.local, s.service.transport, []string{"tool-calls.jsonl"})
		if err != nil {
			return errors.Join(err, s.removeHelper())
		}
		if collected[0].Size != manifest.Size || collected[0].SHA256 != manifest.Sha256 {
			return errors.Join(errors.New("collected tool-call evidence differs from manifest"), s.removeHelper())
		}
		s.metadata.ToolCallsBytes = &collected[0].Size
		s.metadata.ToolCallsSHA256 = collected[0].SHA256
		auditReady := true
		if s.service.transport == "grpc" {
			auditErr := replay.LiveAuditError(filepath.Join(s.local, "tool-calls.jsonl"))
			if auditErr != nil && !errors.Is(auditErr, replay.ErrExecResponseTooLarge) {
				return errors.Join(auditErr, s.removeHelper())
			}
			auditReady = auditErr == nil
		}
		s.metadata.ReplayReady = auditReady && s.service.transport == "grpc" && s.sourceBound && s.taskBound && s.metadata.Image == s.occurrenceImage && s.metadata.HarnessCompletedAt != "" && s.service.options.BenchmarkType != "" && len(s.service.options.BenchmarkRevisions) != 0
		for _, revision := range s.service.options.BenchmarkRevisions {
			if revision == "" {
				s.metadata.ReplayReady = false
			}
		}
		if err := s.record(); err != nil {
			return errors.Join(err, s.removeHelper())
		}
		s.metadataFinalized = true
	}
	return s.removeHelper()
}

func (s *Session) staging() SandboxStaging {
	if s.wrapperOwner != nil {
		return s.wrapperOwner
	}
	return s.service.options.Staging
}

// removeStaging runs once access is closed. Failure retains ownership so a
// later Stop retries; success leaves no executor files in the evaluated sandbox.
func (s *Session) removeStaging(ctx context.Context) error {
	if !s.staged {
		return nil
	}
	if err := s.staging().Remove(ctx, s.sandbox, s.descriptor); err != nil {
		return fmt.Errorf("remove native executor staging: %w", err)
	}
	s.staged = false
	return nil
}

func (s *Session) removeHelper() error {
	if s.helper != "" {
		if err := os.Remove(s.helper); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}
func stageClientHelper(source, destination string) error {
	const maxHelperBytes int64 = 64 << 20
	before, err := os.Lstat(source)
	if err != nil {
		return err
	}
	if !before.Mode().IsRegular() || before.Mode().Perm()&0111 == 0 || before.Size() <= 0 || before.Size() > maxHelperBytes {
		return errors.New("bridge helper must be a bounded regular executable")
	}
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	content, readErr := io.ReadAll(io.LimitReader(input, maxHelperBytes+1))
	closeErr := input.Close()
	if err = errors.Join(readErr, closeErr); err != nil {
		return err
	}
	after, err := os.Lstat(source)
	if err != nil {
		return err
	}
	if !os.SameFile(before, after) || before.Size() != int64(len(content)) || before.Mode() != after.Mode() || !before.ModTime().Equal(after.ModTime()) {
		return errors.New("bridge helper source changed while staging")
	}
	output, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, writeErr := output.Write(content)
	modeErr := output.Chmod(0555)
	return errors.Join(writeErr, modeErr, output.Close())
}
