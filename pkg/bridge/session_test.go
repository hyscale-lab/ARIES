package bridge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	v1 "github.com/hyscale-lab/aries/pkg/bridge/control/v1"
	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/deployment"
	"github.com/hyscale-lab/aries/pkg/replay"
	"github.com/hyscale-lab/aries/pkg/runner"
	"google.golang.org/grpc"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

type lifecycleRuntime struct {
	deployment.Runtime
	running                        bool
	stops, downloads, closes       int
	downloadErr, stopErr, closeErr error
}

func (r *lifecycleRuntime) Running(context.Context, string) (bool, error) { return r.running, nil }
func (r *lifecycleRuntime) Stop(context.Context, string) error            { r.stops++; return r.stopErr }
func (r *lifecycleRuntime) Close() error                                  { r.closes++; return r.closeErr }
func (r *lifecycleRuntime) DownloadArchive(ctx context.Context, _, _ string) (io.ReadCloser, deployment.FileInfo, error) {
	r.downloads++
	if err := ctx.Err(); err != nil {
		return nil, deployment.FileInfo{}, err
	}
	if r.downloadErr != nil {
		return nil, deployment.FileInfo{}, r.downloadErr
	}
	return evidenceArchive("tool-calls.jsonl"), deployment.FileInfo{Size: int64(len(evidenceContent())), Mode: 0600}, nil
}

type releaseClient struct {
	v1.BridgeControlClient
	access        *v1.SandboxAccess
	err           error
	completionErr error
	calls         int
	register      func(*v1.RegisterSandboxRequest) (*v1.SandboxAccess, error)
}

func (c *releaseClient) RegisterSandbox(_ context.Context, req *v1.RegisterSandboxRequest, _ ...grpc.CallOption) (*v1.SandboxAccess, error) {
	return c.register(req)
}

func (c *releaseClient) ReleaseSandbox(context.Context, *v1.SandboxRequest, ...grpc.CallOption) (*v1.SandboxAccess, error) {
	c.calls++
	return c.access, c.err
}

const fixtureCompletedAt = "2026-11-05T12:00:00Z"

func (c *releaseClient) CompleteSandbox(_ context.Context, r *v1.SandboxRequest, _ ...grpc.CallOption) (*v1.Completion, error) {
	if c.completionErr != nil {
		return nil, c.completionErr
	}
	return &v1.Completion{SandboxId: r.SandboxId, CompletedAt: fixtureCompletedAt}, nil
}
func fixtureSession(t *testing.T) (*Session, *lifecycleRuntime, *releaseClient) {
	t.Helper()
	r := &lifecycleRuntime{running: true}
	c := &releaseClient{access: &v1.SandboxAccess{SandboxId: "sandbox", State: v1.State_RELEASED, Artifacts: evidenceManifest("tool-calls.jsonl")}}
	service := &Service{options: Options{Runtime: r}, runtimeID: "runtime", client: c, state: "running", transport: "ssh"}
	s := &Session{service: service, descriptor: core.BridgeTarget{SandboxID: "sandbox"}, registered: true, local: t.TempDir(), remote: "remote"}
	service.sessions = []*Session{s}
	return s, r, c
}
func TestSessionFinalizesReplaySourceOnlyWithCompletionAndMatchingImage(t *testing.T) {
	const logicalID = "catalog-task"
	const image = "task-image:tag"
	const benchmarkRevision = "pinned-revision"
	const sourceSchemaVersion = 1
	for _, test := range []struct {
		name            string
		complete        bool
		signalErr       bool
		image           string
		corrupt         bool
		downloadFailure bool
		ready           bool
	}{
		{name: "complete", complete: true, image: image, ready: true},
		{name: "missing completion", image: image},
		{name: "completion signal failed", complete: true, signalErr: true, image: image},
		{name: "changed occurrence image", complete: true, image: "other-image:tag"},
		{name: "corrupt manifest", complete: true, image: image, corrupt: true},
		{name: "partial collection", complete: true, image: image, downloadFailure: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, runtime, client := fixtureSession(t)
			s.service.transport = "grpc"
			s.service.options.CaptureReplay = true
			s.exposed = true
			s.service.options.BenchmarkType = "terminalbench2"
			s.service.options.BenchmarkRevisions = map[string]string{"revision": benchmarkRevision}
			s.descriptor.RunID, s.descriptor.TaskID = "source-run", "catalog-task-001"
			s.descriptor.RuntimeID = "target-runtime"
			s.service.runtimeName = "bridge-runtime-name"
			s.service.options.Launch.RuntimeBackend = "docker"
			s.RecordSource(logicalID, image)
			s.RecordTask(test.image)
			if err := s.record(); err != nil {
				t.Fatal(err)
			}
			if test.complete {
				if test.signalErr {
					client.completionErr = errors.New("completion unavailable")
				}
				if err := s.CompleteHarness(context.Background()); (err != nil) != test.signalErr {
					t.Fatalf("CompleteHarness() error = %v", err)
				}
			}
			if test.corrupt {
				client.access.Artifacts[0].Sha256 = "invalid"
			}
			if test.downloadFailure {
				runtime.downloadErr = errors.New("incomplete transfer")
			}
			err := s.Stop(context.Background())
			if (err != nil) != (test.corrupt || test.downloadFailure) {
				t.Fatalf("Stop() error = %v", err)
			}
			data, err := os.ReadFile(filepath.Join(s.local, "runtime.json"))
			if err != nil {
				t.Fatal(err)
			}
			var metadata struct {
				RunID              string            `json:"run_id"`
				SchemaVersion      int               `json:"schema_version"`
				BenchmarkType      string            `json:"benchmark_type"`
				TaskID             string            `json:"task_id"`
				OccurrenceID       string            `json:"occurrence_id"`
				Image              string            `json:"image"`
				BenchmarkRevisions map[string]string `json:"benchmark_revisions"`
				HarnessCompletedAt string            `json:"harness_completed_at"`
				ToolCallsBytes     *int64            `json:"tool_calls_bytes"`
				ToolCallsSHA256    string            `json:"tool_calls_sha256"`
				ReplayReady        bool              `json:"replay_ready"`
				RuntimeID          string            `json:"RuntimeID"`
				RuntimeName        string            `json:"RuntimeName"`
				SandboxID          string            `json:"SandboxID"`
				TargetRuntimeID    string            `json:"TargetRuntimeID"`
			}
			if err := json.Unmarshal(data, &metadata); err != nil {
				t.Fatal(err)
			}
			if metadata.OccurrenceID != s.descriptor.TaskID {
				t.Fatalf("runtime occurrence ID = %q, want %q", metadata.OccurrenceID, s.descriptor.TaskID)
			}
			if metadata.RunID != s.descriptor.RunID || metadata.SchemaVersion != sourceSchemaVersion || metadata.TaskID != logicalID || metadata.Image != image || metadata.BenchmarkType != "terminalbench2" || metadata.BenchmarkRevisions["revision"] != benchmarkRevision || metadata.ReplayReady != test.ready || metadata.RuntimeID != "runtime" || metadata.RuntimeName != "bridge-runtime-name" || metadata.SandboxID != "sandbox" || metadata.TargetRuntimeID != "target-runtime" {
				t.Fatalf("runtime metadata = %+v", metadata)
			}
			if test.complete && !test.signalErr && !test.corrupt && !test.downloadFailure && metadata.HarnessCompletedAt != fixtureCompletedAt {
				t.Fatalf("completion receipt = %q", metadata.HarnessCompletedAt)
			}
			if test.signalErr && (metadata.HarnessCompletedAt != "" || client.calls != 1) {
				t.Fatalf("failed completion retained marker or skipped release: %+v, releases = %d", metadata, client.calls)
			}
			if test.corrupt || test.downloadFailure {
				if client.calls != 1 || metadata.ToolCallsBytes != nil || metadata.ToolCallsSHA256 != "" {
					t.Fatalf("invalid evidence was bound or release skipped: %+v, releases = %d", metadata, client.calls)
				}
				return
			}
			if metadata.ToolCallsBytes == nil || *metadata.ToolCallsBytes != int64(len(evidenceContent())) || metadata.ToolCallsSHA256 != evidenceManifest("tool-calls.jsonl")[0].Sha256 {
				t.Fatalf("collected log binding = %+v", metadata)
			}
			info, err := os.Stat(filepath.Join(s.local, "runtime.json"))
			if err != nil || info.Mode().Perm() != 0600 {
				t.Fatalf("private runtime metadata = %v, %v", info, err)
			}
		})
	}
}

func TestSessionOversizedExecAuditCannotClaimReplayReady(t *testing.T) {
	const image = "task-image:tag"
	s, _, _ := fixtureSession(t)
	s.service.transport = "grpc"
	s.service.options.CaptureReplay = true
	s.service.options.BenchmarkType = "terminalbench2"
	s.service.options.BenchmarkRevisions = map[string]string{"revision": "pinned-revision"}
	s.exposed, s.released, s.collected = true, true, true
	s.metadata.HarnessCompletedAt = fixtureCompletedAt
	s.RecordSource("catalog-task", image)
	s.RecordTask(image)
	content := []byte("{\"replay_error\":\"response-debug-too-large\"}\n")
	path := filepath.Join(s.local, "tool-calls.jsonl")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(content)
	s.manifest = []*v1.Artifact{{Name: "tool-calls.jsonl", Status: "complete", Size: int64(len(content)), Sha256: hex.EncodeToString(sum[:])}}
	if err := s.Stop(context.Background()); err != nil {
		t.Fatalf("confirmed release rejected bounded marker: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(s.local, "runtime.json"))
	if err != nil {
		t.Fatal(err)
	}
	var metadata struct {
		ReplayReady bool `json:"replay_ready"`
	}
	if err := json.Unmarshal(data, &metadata); err != nil || metadata.ReplayReady {
		t.Fatalf("oversized response claimed replay readiness: %+v, %v", metadata, err)
	}
}

func TestFinalMetadataFailureStillRemovesHelperAfterRelease(t *testing.T) {
	s, runtime, client := fixtureSession(t)
	s.service.transport = "grpc"
	s.service.options.CaptureReplay = true
	s.service.options.BenchmarkType = "terminalbench2"
	s.service.options.BenchmarkRevisions = map[string]string{"revision": "pinned-revision"}
	s.RecordSource("catalog-task", "task-image:tag")
	s.RecordTask("task-image:tag")
	s.exposed = true
	if err := s.record(); err != nil {
		t.Fatal(err)
	}
	if err := s.CompleteHarness(context.Background()); err != nil {
		t.Fatal(err)
	}
	initial := filepath.Join(s.local, "runtime.json")
	unready := filepath.Join(s.local, "runtime.unready.json")
	if err := os.Rename(initial, unready); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(initial, 0700); err != nil {
		t.Fatal(err)
	}
	s.helper = filepath.Join(s.local, "staged-helper")
	if err := os.WriteFile(s.helper, []byte("helper"), 0600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := s.Stop(context.Background()); err == nil {
			t.Fatal("invalid final metadata accepted")
		}
		if _, err := os.Stat(s.helper); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("staged helper remains after release: %v", err)
		}
	}
	if client.calls != 1 || runtime.downloads != 1 || !s.released || !s.collected {
		t.Fatalf("release calls = %d, downloads = %d, released = %t, collected = %t", client.calls, runtime.downloads, s.released, s.collected)
	}
	data, err := os.ReadFile(unready)
	if err != nil {
		t.Fatal(err)
	}
	var metadata struct {
		ReplayReady bool `json:"replay_ready"`
	}
	if err := json.Unmarshal(data, &metadata); err != nil || metadata.ReplayReady {
		t.Fatalf("source became replay-ready: %v, %v", metadata, err)
	}
}

func TestSessionStopRequiresReleaseBeforeEvidence(t *testing.T) {
	for _, state := range []v1.State{v1.State_REGISTERING, v1.State_READY, v1.State_RELEASING} {
		s, r, c := fixtureSession(t)
		c.access.State = state
		if err := s.Stop(context.Background()); err == nil {
			t.Fatal(state)
		}
		if r.stops != 0 || r.downloads != 0 {
			t.Fatal("unconfirmed cleanup discarded ownership")
		}
	}
}
func TestEvidenceFailureRetriesWithoutAffectingService(t *testing.T) {
	s, r, c := fixtureSession(t)
	r.downloadErr = errors.New("archive failure")
	if err := s.Stop(context.Background()); err == nil {
		t.Fatal("lost evidence accepted")
	}
	r.downloadErr = nil
	if err := s.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if r.stops != 0 || r.closes != 0 || r.downloads != 2 || c.calls != 1 {
		t.Fatal(r, c.calls)
	}
	if err := s.service.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if r.stops != 1 || r.closes != 1 {
		t.Fatal(r)
	}
}
func TestSessionRejectsCorruptManifestOrSandboxIdentity(t *testing.T) {
	for _, change := range []func(*v1.SandboxAccess){func(a *v1.SandboxAccess) { a.SandboxId = "other" }, func(a *v1.SandboxAccess) { a.Artifacts = nil }, func(a *v1.SandboxAccess) { a.Artifacts[0].Sha256 = "wrong" }, func(a *v1.SandboxAccess) { a.Artifacts[0].Name = "../private" }} {
		s, r, c := fixtureSession(t)
		s.exposed = true
		change(c.access)
		if err := s.Stop(context.Background()); err == nil {
			t.Fatal("invalid evidence accepted")
		}
		if r.stops != 0 {
			t.Fatal("session removed shared runtime")
		}
	}
}
func TestCrashReportsEvidenceFailureButOnlyServiceRemovesRuntime(t *testing.T) {
	s, r, c := fixtureSession(t)
	s.exposed = true
	r.running = false
	c.err = errors.New("disconnected")
	for range 2 {
		if err := s.Stop(context.Background()); err == nil || !strings.Contains(err.Error(), "finalized evidence") {
			t.Fatal(err)
		}
	}
	if r.stops != 0 {
		t.Fatal("session removed runtime")
	}
	if err := s.service.Stop(context.Background()); err == nil {
		t.Fatal("run lost evidence failure")
	}
	if r.stops != 1 || r.closes != 1 {
		t.Fatal(r)
	}
}
func TestUnexposedCrashAndReleasedBeforeRegistrationCleanlyStop(t *testing.T) {
	for _, crash := range []bool{false, true} {
		s, r, c := fixtureSession(t)
		if crash {
			r.running = false
			c.err = errors.New("disconnected")
		} else {
			c.access.Artifacts = nil
		}
		if err := s.Stop(context.Background()); err != nil {
			t.Fatal(err)
		}
		if r.downloads != 0 || r.stops != 0 {
			t.Fatal(r)
		}
	}
}
func TestServiceRemovalAndCloseRetry(t *testing.T) {
	s, r, c := fixtureSession(t)
	r.stopErr = errors.New("remove failed")
	if err := s.service.Stop(context.Background()); err == nil {
		t.Fatal("remove error hidden")
	}
	r.stopErr = nil
	r.closeErr = errors.New("close failed")
	if err := s.service.Stop(context.Background()); err == nil {
		t.Fatal("close error hidden")
	}
	r.closeErr = nil
	if err := s.service.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if r.downloads != 1 || r.stops != 2 || r.closes != 2 || c.calls != 1 {
		t.Fatal(r, c.calls)
	}
}
func TestClientHelperStagingAndSessionCleanup(t *testing.T) {
	s, _, _ := fixtureSession(t)
	source := filepath.Join(t.TempDir(), "helper")
	s.helper = filepath.Join(s.local, "client")
	if err := os.WriteFile(source, []byte("binary"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := stageClientHelper(source, s.helper); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(s.helper)
	if err != nil || info.Mode().Perm() != 0555 {
		t.Fatal(info, err)
	}
	if err := stageClientHelper(source, s.helper); err == nil {
		t.Fatal("overwrote existing helper")
	}
	if err := s.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.helper); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	_ = os.Symlink(source, link)
	if err := stageClientHelper(link, s.helper); err == nil {
		t.Fatal("symlink source accepted")
	}
}

type recordingStaging struct {
	removeErr error
	removes   int
	released  func() bool
	order     []bool
}

func (s *recordingStaging) Stage(context.Context, runner.Sandbox, core.BridgeTarget) error {
	return nil
}
func (s *recordingStaging) Remove(context.Context, runner.Sandbox, core.BridgeTarget) error {
	s.removes++
	s.order = append(s.order, s.released())
	return s.removeErr
}

func TestSandboxStagingIsRemovedOnlyAfterConfirmedRelease(t *testing.T) {
	s, r, c := fixtureSession(t)
	staging := &recordingStaging{removeErr: errors.New("remove failed")}
	staging.released = func() bool { return c.calls > 0 }
	s.service.options.Staging, s.staged = staging, true
	c.access.State = v1.State_RELEASING
	if err := s.Stop(context.Background()); err == nil || staging.removes != 0 {
		t.Fatalf("staging removed before release was confirmed: %v removes=%d", err, staging.removes)
	}
	c.access.State = v1.State_RELEASED
	if err := s.Stop(context.Background()); err == nil || !strings.Contains(err.Error(), "remove failed") {
		t.Fatalf("failed staging removal accepted: %v", err)
	}
	if r.downloads != 0 {
		t.Fatal("evidence collected before staging removal")
	}
	staging.removeErr = nil
	if err := s.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if staging.removes != 2 || !slices.Equal(staging.order, []bool{true, true}) || s.staged {
		t.Fatalf("removes=%d order=%v staged=%v", staging.removes, staging.order, s.staged)
	}
	if err := s.Stop(context.Background()); err != nil || staging.removes != 2 {
		t.Fatalf("repeated Stop removed again: %v removes=%d", err, staging.removes)
	}
}

type wrapperSandbox struct {
	runner.Sandbox
	target core.BridgeTarget
	stream func(context.Context, core.Command, io.Reader, io.Writer) (core.CommandResult, error)
}

func (s wrapperSandbox) ExportBridgeTarget() (core.BridgeTarget, error) { return s.target, nil }

func (s wrapperSandbox) ExecStream(ctx context.Context, cmd core.Command, stdin io.Reader, stdout, _ io.Writer) (core.CommandResult, error) {
	return s.stream(ctx, cmd, stdin, stdout)
}

func (*lifecycleRuntime) TaskAddress(context.Context, string, int) (string, error) {
	return "bridge:5000", nil
}

func TestReplayWrapperSessionOwnsAttachment(t *testing.T) {
	const ready, joined = "{\"ready\":true}\n", "{\"joined\":true}\n"
	const replayOwnerTestDeadline = 10 * time.Second
	const shortCleanupBudget = 4 * time.Second
	const nativePort = 5000
	for _, scenario := range []struct {
		name, frame                   string
		launch, register, join, audit bool
		loss, premature, execError    bool
		hang, lateJoin                bool
	}{
		{name: "empty trial", register: true, audit: true},
		{name: "one launcher for two calls", frame: ready, launch: true, register: true, join: true, audit: true},
		{name: "lost attachment with zero exit", frame: ready, launch: true, register: true, audit: true, loss: true},
		{name: "marker before EOF", frame: ready, launch: true, register: true, audit: true, premature: true},
		{name: "attachment failure after marker", frame: ready, launch: true, register: true, audit: true, execError: true},
		{name: "join timeout still collects audit", frame: ready, launch: true, register: true, audit: true, hang: true},
		{name: "malformed readiness", frame: "not ready\n", launch: true},
		{name: "silent readiness timeout", launch: true},
		{name: "readiness timeout with clean join", launch: true, lateJoin: true, join: true},
		{name: "partial start exits", launch: true, loss: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			s, runtime, client := fixtureSession(t)
			synctest.Test(t, func(t *testing.T) {
				s.registered = false
				s.service.transport = "grpc"
				s.service.options.CaptureReplay = true
				s.service.options.RunID = "run"
				s.service.options.Launch.Config.Backend = "docker"
				d := core.BridgeTarget{Backend: "docker", RunID: "run", TaskID: "task", SandboxID: "sandbox", RuntimeID: "runtime", Workdir: "/app", ExecUser: "1000:1000"}
				started, registered := 0, 0
				lost := make(chan struct{})
				sandbox := wrapperSandbox{target: d, stream: func(ctx context.Context, cmd core.Command, stdin io.Reader, stdout io.Writer) (core.CommandResult, error) {
					started++
					if stdin == nil || cmd.User != d.ExecUser || cmd.Timeout != 0 {
						t.Errorf("invalid owner exec: %+v", cmd)
					}
					if scenario.frame == "" && scenario.loss {
						return core.CommandResult{}, nil
					}
					for _, part := range strings.SplitAfter(scenario.frame, ":") {
						_, _ = io.WriteString(stdout, part)
					}
					if scenario.loss || scenario.premature {
						<-lost
						if scenario.premature {
							_, _ = io.WriteString(stdout, joined)
						} else {
							return core.CommandResult{}, nil
						}
					}
					data, err := io.ReadAll(stdin)
					if len(data) != 0 || err != nil || ctx.Err() != nil {
						t.Errorf("owner received data or cancellation before EOF: %q %v %v", data, err, ctx.Err())
					}
					if scenario.register && client.calls == 0 {
						t.Error("owner EOF before bridge release")
					}
					if scenario.hang {
						<-ctx.Done()
						return core.CommandResult{}, ctx.Err()
					}
					if (scenario.frame == ready || scenario.lateJoin) && !scenario.premature {
						_, _ = io.WriteString(stdout, joined)
					}
					if scenario.execError {
						return core.CommandResult{}, errors.New("attachment failed")
					}
					return core.CommandResult{}, nil
				}}
				client.register = func(req *v1.RegisterSandboxRequest) (*v1.SandboxAccess, error) {
					registered++
					if scenario.launch && started != 1 {
						t.Error("registration preceded launcher")
					}
					return &v1.SandboxAccess{SandboxId: d.SandboxID, State: v1.State_READY,
						Endpoint: &v1.Endpoint{Transport: "grpc", User: "aries", Port: nativePort}}, nil
				}
				plan := replay.Plan{OriginType: replay.OriginHarbor, SkipResponseCheck: true, ATIF: &replay.ATIFSchedule{}}
				if scenario.launch {
					call := replay.Call{Operation: replay.WrapperOperation, Wrapper: &replay.Wrapper{Script: "synthetic", Workdir: "/app"}}
					plan.Calls = []replay.Call{call, call}
				}
				if err := s.PrepareReplay(plan); err != nil {
					t.Fatal(err)
				}
				output := s.local
				s.outputRoot = output
				runCtx, cancel := context.WithCancel(t.Context())
				defer cancel()
				_, startErr := s.Start(runCtx, sandbox)
				if (startErr == nil) != scenario.register || (registered == 1) != scenario.register {
					t.Errorf("start error = %v, registrations = %d", startErr, registered)
				}
				cancel()
				close(lost)
				synctest.Wait()
				cleanupBudget := replayOwnerTestDeadline
				if scenario.hang {
					cleanupBudget = shortCleanupBudget
				}
				cleanup, stop := context.WithTimeout(t.Context(), cleanupBudget)
				defer stop()
				err := s.Stop(cleanup)
				if (err == nil) != (!scenario.launch || scenario.join) {
					t.Errorf("stop error = %v", err)
				}
				_, auditErr := os.Stat(filepath.Join(output, d.TaskID, "bridge", "tool-calls.jsonl"))
				if (auditErr == nil) != scenario.audit || (runtime.downloads == 1) != scenario.audit {
					t.Errorf("audit downloads = %d, file error = %v", runtime.downloads, auditErr)
				}
				if scenario.hang && cleanup.Err() != nil {
					t.Errorf("join used the entire cleanup budget: %v", cleanup.Err())
				}
				if (started == 1) != scenario.launch {
					t.Errorf("owner execs = %d", started)
				}
				if again := s.Stop(cleanup); (again == nil) != (err == nil) {
					t.Errorf("join state changed on retry: %v, %v", err, again)
				}
			})
		})
	}
}

type wrapperWritesContext struct {
	context.Context
	written <-chan struct{}
}

func (c wrapperWritesContext) Deadline() (time.Time, bool) {
	<-c.written
	return c.Context.Deadline()
}

func TestReplayWrapperRejectsObservedMalformedControl(t *testing.T) {
	written := make(chan struct{})
	// The stage must see both writes before it can take the provisional readiness signal.
	ctx := wrapperWritesContext{Context: t.Context(), written: written}
	target := core.BridgeTarget{Backend: "docker"}
	sandbox := wrapperSandbox{target: target, stream: func(_ context.Context, _ core.Command, stdin io.Reader, stdout io.Writer) (core.CommandResult, error) {
		_, _ = io.WriteString(stdout, "{\"ready\":true}\n")
		_, _ = io.WriteString(stdout, "malformed control\n")
		close(written)
		_, _ = io.Copy(io.Discard, stdin)
		return core.CommandResult{}, nil
	}}
	var owner replayWrapperOwner
	err := owner.Stage(ctx, sandbox, target)
	if cleanupErr := owner.Remove(t.Context(), sandbox, target); cleanupErr == nil {
		t.Error("malformed control confirmed owner join")
	}
	if err == nil || !strings.Contains(err.Error(), "invalid readiness") {
		t.Fatalf("stage = %v; want invalid readiness before registration", err)
	}
}

func TestOrdinarySessionKeepsOnlyBaselineRuntimeFields(t *testing.T) {
	for _, transport := range []string{"grpc", "ssh"} {
		t.Run(transport, func(t *testing.T) {
			s, r, c := fixtureSession(t)
			s.service.transport = transport
			s.service.options.Launch.RuntimeBackend = "docker"
			s.service.runtimeName = "bridge-runtime"
			s.descriptor.RuntimeID = "sandbox-runtime"
			s.service.options.BenchmarkType = "terminalbench2"
			s.service.options.BenchmarkRevisions = map[string]string{"revision": "pin"}
			s.exposed = true
			s.RecordSource("logical-task", "image:tag")
			s.RecordTask("image:tag")
			c.completionErr = errors.New("completion must not be sent")
			if err := s.record(); err != nil {
				t.Fatal(err)
			}
			if err := s.CompleteHarness(context.Background()); err != nil {
				t.Fatal(err)
			}
			if err := s.Stop(context.Background()); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(filepath.Join(s.local, "runtime.json"))
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]any
			if err := json.Unmarshal(data, &fields); err != nil {
				t.Fatal(err)
			}
			want := map[string]any{"Backend": "docker", "RuntimeID": "runtime", "RuntimeName": "bridge-runtime", "SandboxID": "sandbox", "TargetRuntimeID": "sandbox-runtime"}
			if !reflect.DeepEqual(fields, want) {
				t.Fatalf("runtime fields=%v, want %v", fields, want)
			}
			if c.calls != 1 || r.downloads != 1 || !s.collected || !s.released {
				t.Fatalf("baseline release/evidence lost: client=%+v runtime=%+v", c, r)
			}
		})
	}
}
