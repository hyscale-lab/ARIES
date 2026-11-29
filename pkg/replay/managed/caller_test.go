package managed

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	bridgegrpc "github.com/hyscale-lab/aries/pkg/bridge/grpc"
	sandboxv1 "github.com/hyscale-lab/aries/pkg/bridge/grpc/v1"
	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/deployment"
	"github.com/hyscale-lab/aries/pkg/harness"
	"github.com/hyscale-lab/aries/pkg/replay"
	"github.com/hyscale-lab/aries/pkg/runner"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/proto"
)

type fakeRuntime struct {
	deployment.Runtime
	request       deployment.Request
	creates       int
	stops         int
	stopBounded   bool
	createErr     error
	emptyID       bool
	stopErr       error
	closeErr      error
	stagedTimeout time.Duration
	files         map[string][]byte
	resultDelay   time.Duration
	readyDelay    time.Duration
	resultReady   <-chan struct{}
	planUploads   int
	upload        func(context.Context, string) error
	create        func(context.Context) error
}

func TestReplayCallerSharesStartupDeadline(t *testing.T) {
	for _, test := range []struct {
		name   string
		cancel bool
	}{
		{name: "deadline from create through readiness"},
		{name: "parent cancellation during create", cancel: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				started := time.Now()
				deadline := started.Add(startTimeout)
				checkDeadline := func(stage string, ctx context.Context) {
					got, bounded := ctx.Deadline()
					if !bounded || !got.Equal(deadline) {
						t.Errorf("%s deadline = %v, bounded=%t, want %v", stage, got, bounded, deadline)
					}
				}
				const createDelay = startTimeout - pollInterval
				runtime := &fakeRuntime{files: make(map[string][]byte), readyDelay: startTimeout + pollInterval}
				runtime.create = func(ctx context.Context) error {
					checkDeadline("create", ctx)
					if test.cancel {
						cancel()
						<-ctx.Done()
						return ctx.Err()
					}
					<-time.After(createDelay)
					return nil
				}
				runtime.upload = func(ctx context.Context, name string) error {
					checkDeadline(name, ctx)
					return nil
				}
				placement := core.RuntimePlacement{AttachmentID: "task-network"}
				caller, err := New(Options{Runtime: runtime, Image: "aries-bridge:v1", Backend: "docker", BridgeBackend: "docker", BridgePlacement: placement})
				if err != nil {
					t.Fatal(err)
				}
				err = caller.Start(ctx, core.ToolEndpoint{Protocol: "grpc", Address: "10.0.0.1:8443"}, core.HarnessConnectivity{Placement: placement}, "run", "task")
				wantErr, wantWait := error(context.DeadlineExceeded), startTimeout
				if test.cancel {
					wantErr, wantWait = context.Canceled, 0
				}
				if !errors.Is(err, wantErr) || time.Since(started) != wantWait {
					t.Errorf("startup returned %v after %s, want %v after %s", err, time.Since(started), wantErr, wantWait)
				}
				const oneRemoval = 1
				if err := caller.Stop(context.Background()); err != nil || runtime.stops != oneRemoval || !runtime.stopBounded {
					t.Fatalf("cleanup after startup failure: error=%v, stops=%d, bounded=%t", err, runtime.stops, runtime.stopBounded)
				}
			})
		})
	}
}

func TestReplayCallerBoundsPlanStaging(t *testing.T) {
	const oneRemoval = 1
	for _, test := range []struct {
		name       string
		stalled    string
		firstDelay time.Duration
		cancel     bool
	}{
		{name: "plan upload", stalled: planFile},
		{name: "publication upload", stalled: planReadyFile},
		{name: "shared allowance", stalled: planReadyFile, firstDelay: startTimeout - pollInterval},
		{name: "parent cancellation", stalled: planReadyFile, cancel: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				runtime := &fakeRuntime{files: make(map[string][]byte)}
				runtime.upload = func(uploadCtx context.Context, name string) error {
					if name == launchFile {
						return nil
					}
					if _, bounded := uploadCtx.Deadline(); !bounded {
						return errors.New("plan upload has no deadline")
					}
					if name == planFile && test.firstDelay > 0 {
						<-time.After(test.firstDelay)
					}
					if name == test.stalled {
						if test.cancel {
							cancel()
						}
						<-uploadCtx.Done()
						return uploadCtx.Err()
					}
					return nil
				}
				placement := core.RuntimePlacement{AttachmentID: "task-network"}
				caller, err := New(Options{Runtime: runtime, Image: "aries-bridge:v1", Backend: "docker", BridgeBackend: "docker", BridgePlacement: placement, CallTimeout: time.Second})
				if err != nil {
					t.Fatal(err)
				}
				if err := caller.Start(ctx, core.ToolEndpoint{Protocol: "grpc", Address: "10.0.0.1:8443"}, core.HarnessConnectivity{Placement: placement}, "run", "task"); err != nil {
					t.Fatal(err)
				}
				started := time.Now()
				origin := time.Now().Add(startTimeout)
				runErr := caller.Run(ctx, replay.Plan{ReplayAt: &origin})
				wantErr, wantWait := error(context.DeadlineExceeded), startTimeout
				if test.cancel {
					wantErr, wantWait = context.Canceled, 0
				}
				if err := caller.Stop(context.Background()); err != nil {
					t.Fatal(err)
				}
				if err := caller.Stop(context.Background()); err != nil || runtime.stops != oneRemoval || !runtime.stopBounded {
					t.Fatalf("cleanup after staging failure: error=%v, stops=%d, bounded=%t", err, runtime.stops, runtime.stopBounded)
				}
				if !errors.Is(runErr, wantErr) || time.Since(started) != wantWait {
					t.Fatalf("staging returned %v after %s, want %v after %s", runErr, time.Since(started), wantErr, wantWait)
				}
				if err := caller.Run(context.Background(), replay.Plan{}); err == nil || !strings.Contains(err.Error(), "already run") {
					t.Fatalf("staging failure allowed another run: %v", err)
				}
			})
		})
	}
}

func (runtime *fakeRuntime) UploadArchive(ctx context.Context, _, destination string, source io.Reader) error {
	if destination != "/tmp" {
		return fmt.Errorf("upload destination = %q, want /tmp", destination)
	}
	archive := tar.NewReader(source)
	header, err := archive.Next()
	if err != nil {
		return err
	}
	const wantPrivateMode = 0o600
	if header.Typeflag != tar.TypeReg || header.Mode != wantPrivateMode {
		return fmt.Errorf("upload %q has type %q and mode %#o, want a regular file with mode %#o", header.Name, header.Typeflag, header.Mode, wantPrivateMode)
	}
	if runtime.upload != nil {
		if err := runtime.upload(ctx, header.Name); err != nil {
			return err
		}
	}
	data, err := io.ReadAll(archive)
	if err != nil {
		return err
	}
	if _, err := archive.Next(); err != io.EOF {
		return fmt.Errorf("upload %q must contain one file; next entry error = %v", header.Name, err)
	}
	if runtime.files != nil {
		runtime.files[header.Name] = data
		if header.Name == planFile {
			runtime.planUploads++
		}
		if header.Name == planReadyFile {
			if _, exists := runtime.files[resultFile]; !exists {
				runtime.files[resultFile] = []byte(`{"done":true}`)
			}
		}
		return nil
	}
	if header.Name == launchFile {
		var launch childLaunch
		if err := json.Unmarshal(data, &launch); err != nil {
			return err
		}
		runtime.stagedTimeout = launch.CallTimeout
	}
	return errors.New("staging failed")
}

func TestUncheckedManagedReplayPreservesContextError(t *testing.T) {
	for label, want := range map[string]error{"canceled": context.Canceled, "deadline": context.DeadlineExceeded} {
		t.Run(label, func(t *testing.T) {
			message := "synthetic execution error"
			runtime := &fakeRuntime{files: map[string][]byte{
				resultFile: []byte(fmt.Sprintf(`{"done":true,"error":%q,"context_error":%q}`, message, label)),
			}}
			caller := &Caller{id: "owned-caller", options: Options{Runtime: runtime, CallTimeout: childTestDeadline}}
			err := caller.Run(t.Context(), replay.Plan{SkipResponseCheck: true})
			if !errors.Is(err, want) || err.Error() != message {
				t.Fatalf("unchecked managed caller error = %v, want %v", err, want)
			}
		})
	}
}

func (runtime *fakeRuntime) Create(ctx context.Context, request deployment.Request) (string, error) {
	runtime.creates++
	runtime.request = request
	if runtime.emptyID {
		return "", runtime.createErr
	}
	if runtime.create != nil {
		return "owned-caller", runtime.create(ctx)
	}
	return "owned-caller", runtime.createErr
}
func (runtime *fakeRuntime) Stop(ctx context.Context, _ string) error {
	runtime.stops++
	_, runtime.stopBounded = ctx.Deadline()
	return errors.Join(runtime.stopErr, ctx.Err())
}
func (runtime *fakeRuntime) Close() error { return runtime.closeErr }

func (runtime *fakeRuntime) Validate(context.Context, string, deployment.Request, [][]byte) error {
	return nil
}
func (runtime *fakeRuntime) Start(context.Context, string) error {
	runtime.files[readyFile] = nil
	return nil
}
func (runtime *fakeRuntime) Running(ctx context.Context, _ string) (bool, error) {
	return true, ctx.Err()
}
func (runtime *fakeRuntime) DownloadArchive(ctx context.Context, _, name string) (io.ReadCloser, deployment.FileInfo, error) {
	name = filepath.Base(name)
	data, ok := runtime.files[name]
	if !ok {
		return nil, deployment.FileInfo{}, runner.ErrNotFound
	}
	if name == readyFile {
		timer := time.NewTimer(runtime.readyDelay)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
			return nil, deployment.FileInfo{}, ctx.Err()
		}
	}
	if name == resultFile {
		if runtime.resultReady != nil {
			select {
			case <-runtime.resultReady:
			case <-ctx.Done():
				return nil, deployment.FileInfo{}, ctx.Err()
			}
		}
		timer := time.NewTimer(runtime.resultDelay)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
			return nil, deployment.FileInfo{}, ctx.Err()
		}
	}
	var buffer bytes.Buffer
	archive := tar.NewWriter(&buffer)
	if err := archive.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0600, Size: int64(len(data))}); err != nil {
		return nil, deployment.FileInfo{}, err
	}
	if _, err := archive.Write(data); err != nil {
		return nil, deployment.FileInfo{}, err
	}
	if err := archive.Close(); err != nil {
		return nil, deployment.FileInfo{}, err
	}
	return io.NopCloser(&buffer), deployment.FileInfo{Mode: 0600, Size: int64(len(data))}, nil
}

type delayedReplayClient struct {
	sandboxv1.SandboxClient
	exec func(context.Context) (*sandboxv1.ExecResponse, error)
}

func (client delayedReplayClient) Exec(ctx context.Context, _ *sandboxv1.ExecRequest, _ ...grpc.CallOption) (*sandboxv1.ExecResponse, error) {
	return client.exec(ctx)
}

func TestReplayChildAllowsProcessingAndFullFinalWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const callTimeout = time.Second
		const schedulingDelay = pollInterval
		const rpcDelay = callTimeout - pollInterval
		const processingDelay = pollInterval + pollInterval
		const finalWait = callTimeout
		plan := replay.Plan{Calls: []replay.Call{{Operation: "Exec", Script: "true", StartOffset: callTimeout, ResponseCode: codes.OK.String(), ExitCode: new(int32)}}, FinalWait: finalWait}
		completed := time.Time{}
		client := delayedReplayClient{exec: func(ctx context.Context) (*sandboxv1.ExecResponse, error) {
			deadline, bounded := ctx.Deadline()
			if !bounded || time.Until(deadline) != callTimeout {
				t.Errorf("RPC allowance = %s, bounded=%t, want %s", time.Until(deadline), bounded, callTimeout)
			}
			<-time.After(rpcDelay)
			if err := ctx.Err(); err != nil {
				t.Errorf("reply lost its RPC allowance: %v", err)
			}
			// The reply arrives before its deadline. Local processing can finish after it.
			<-time.After(processingDelay)
			completed = time.Now()
			return &sandboxv1.ExecResponse{}, nil
		}}
		// The outcome has five length-prefixed fields and an empty Exec reply.
		for _, field := range [][]byte{[]byte("aries.grpc.outcome.v1"), []byte(sandboxv1.Sandbox_Exec_FullMethodName), nil, []byte(codes.OK.String()), nil} {
			var prefix [binary.MaxVarintLen64]byte
			plan.Calls[0].ResponseBytes += int64(binary.PutUvarint(prefix[:], uint64(len(field))) + len(field))
		}
		wait, err := executionTimeout(plan, callTimeout)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), wait)
		defer cancel()
		<-time.After(schedulingDelay)
		if err := bridgegrpc.ReplayCalls(ctx, callTimeout, client, plan); err != nil {
			t.Fatalf("valid reply lost the recorded final wait: %v", err)
		}
		if completed.IsZero() || time.Since(completed) != finalWait {
			t.Fatalf("recorded final wait = %s, want %s", time.Since(completed), finalWait)
		}
	})
}

func TestATIFChildAllowsFullSerializedCallsAndPhaseEnd(t *testing.T) {
	for _, callsSlow := range []bool{true, false} {
		synctest.Test(t, func(t *testing.T) {
			const callTimeout = startTimeout / 2
			const callCount = 4
			const rpcDelay = callTimeout - pollInterval
			const phaseDuration = startTimeout + callTimeout + time.Second
			started := time.Now()
			origin := started.Round(0)
			plan := replay.Plan{OriginType: replay.OriginHarbor, SkipResponseCheck: true, ReplayAt: &origin,
				ATIF: &replay.ATIFSchedule{SourceAt: &origin, PhaseEnd: origin.Add(phaseDuration)}}
			for range callCount {
				plan.Calls = append(plan.Calls, replay.Call{Operation: "Exec"})
			}
			client := delayedReplayClient{exec: func(ctx context.Context) (*sandboxv1.ExecResponse, error) {
				if deadline, bounded := ctx.Deadline(); !bounded || time.Until(deadline) != callTimeout {
					return nil, errors.New("call lost part of its RPC allowance")
				}
				if callsSlow {
					<-time.After(rpcDelay)
				}
				return &sandboxv1.ExecResponse{Reason: sandboxv1.Reason_REASON_COMPLETED}, nil
			}}
			wait, err := executionTimeout(plan, callTimeout)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), wait)
			defer cancel()
			if err := bridgegrpc.ReplayCalls(ctx, callTimeout, client, plan); err != nil {
				t.Fatalf("serialized child budget expired: %v", err)
			}
			want := phaseDuration
			if callsSlow {
				want = callCount * rpcDelay
			}
			if elapsed := time.Since(started); elapsed != want {
				t.Fatalf("child finished at %s, want %s", elapsed, want)
			}
		})
	}
}

func TestReplayCallerAllowsChildStartupAndResultTransfer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const callTimeout = time.Second
		plan := replay.Plan{Calls: []replay.Call{{StartOffset: callTimeout}}, FinalWait: callTimeout}
		const childBudget = callTimeout + callTimeout + callTimeout + startTimeout
		const stagingDelay = startTimeout - pollInterval
		const startupDelay = startTimeout - pollInterval
		const transferDelay = startTimeout - pollInterval
		runtime := &fakeRuntime{files: make(map[string][]byte), resultDelay: startupDelay + childBudget + transferDelay}
		runtime.upload = func(_ context.Context, name string) error {
			if name == planFile {
				<-time.After(stagingDelay)
			}
			return nil
		}
		placement := core.RuntimePlacement{AttachmentID: "task-network"}
		caller, err := New(Options{Runtime: runtime, Image: "aries-bridge:v1", Backend: "docker", BridgeBackend: "docker", BridgePlacement: placement, CallTimeout: callTimeout})
		if err != nil {
			t.Fatal(err)
		}
		if err := caller.Start(context.Background(), core.ToolEndpoint{Protocol: "grpc", Address: "10.0.0.1:8443"}, core.HarnessConnectivity{Placement: placement}, "run", "task"); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := caller.Stop(context.Background()); err != nil {
				t.Fatal(err)
			}
		}()
		started := time.Now()
		if err := caller.Run(context.Background(), plan); err != nil {
			t.Fatalf("child execution lost staging, startup or result allowance: %v", err)
		}
		if elapsed := time.Since(started); elapsed != stagingDelay+runtime.resultDelay {
			t.Fatalf("caller returned after %s, want %s", elapsed, stagingDelay+runtime.resultDelay)
		}
		wantPlan, err := json.Marshal(plan)
		if err != nil {
			t.Fatal(err)
		}
		const wantLaunch = `{"endpoint":"10.0.0.1:8443","call_timeout":1000000000}`
		for name, want := range map[string]string{
			"aries-replay-launch.json": wantLaunch,
			"aries-replay-plan.json":   string(wantPlan),
			"aries-replay-plan.ready":  "",
		} {
			if got, ok := runtime.files[name]; !ok || string(got) != want {
				t.Errorf("staged %s = %q, present=%t, want %q", name, got, ok, want)
			}
		}
	})
}

func TestReplayCallerUsesSharedOriginBudgetAfterStaging(t *testing.T) {
	const maxDuration = time.Duration(1<<63 - 1)
	const callTimeout = time.Second
	const finalWait = time.Second
	const offset = startTimeout + startTimeout
	const overhead = callTimeout + finalWait + startTimeout
	const headroom = startTimeout + startTimeout
	const futureDelay = headroom + headroom
	for _, test := range []struct {
		name         string
		originDelay  time.Duration
		offset       time.Duration
		readyDelay   time.Duration
		stageDelay   time.Duration
		resultDelay  time.Duration
		wantDeadline bool
		zeroOrigin   bool
	}{
		{name: "future origin", offset: offset, originDelay: futureDelay, readyDelay: pollInterval, stageDelay: pollInterval, resultDelay: futureDelay + offset},
		{name: "overdue origin", offset: offset, originDelay: -futureDelay, readyDelay: pollInterval, stageDelay: pollInterval, resultDelay: overhead + headroom + pollInterval, wantDeadline: true},
		{name: "explicit zero origin", offset: offset, zeroOrigin: true, resultDelay: overhead + headroom + pollInterval, wantDeadline: true},
		{name: "overdue large offset", offset: maxDuration - overhead - headroom, zeroOrigin: true, resultDelay: overhead + headroom + pollInterval, wantDeadline: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				origin := time.Now().Add(test.originDelay)
				if test.zeroOrigin {
					origin = time.Time{}
				}
				plan := replay.Plan{ReplayAt: &origin, Calls: []replay.Call{{StartOffset: test.offset}}, FinalWait: finalWait}
				runtime := &fakeRuntime{files: make(map[string][]byte), readyDelay: test.readyDelay, resultDelay: test.resultDelay}
				runtime.upload = func(_ context.Context, name string) error {
					if name == planFile {
						<-time.After(test.stageDelay)
					}
					return nil
				}
				placement := core.RuntimePlacement{AttachmentID: "task-network"}
				caller, err := New(Options{Runtime: runtime, Image: "aries-bridge:v1", Backend: "docker", BridgeBackend: "docker", BridgePlacement: placement, CallTimeout: callTimeout})
				if err != nil {
					t.Fatal(err)
				}
				if err := caller.Start(context.Background(), core.ToolEndpoint{Protocol: "grpc", Address: "10.0.0.1:8443"}, core.HarnessConnectivity{Placement: placement}, "run", "task"); err != nil {
					t.Fatal(err)
				}
				started := time.Now()
				err = caller.Run(context.Background(), plan)
				if test.wantDeadline {
					if !errors.Is(err, context.DeadlineExceeded) || time.Since(started) != test.stageDelay+overhead+headroom {
						t.Errorf("overdue caller = %v after %s, want bounded timeout after %s", err, time.Since(started), test.stageDelay+overhead+headroom)
					}
				} else if err != nil {
					t.Errorf("future origin lost execution allowance: %v", err)
				}
				var staged replay.Plan
				if err := json.Unmarshal(runtime.files[planFile], &staged); err != nil || staged.ReplayAt == nil || !staged.ReplayAt.Equal(origin) {
					t.Errorf("staged origin changed after readiness and upload: %v, %v", staged.ReplayAt, err)
				}
				if err := caller.Stop(context.Background()); err != nil || !runtime.stopBounded {
					t.Fatalf("cleanup = %v, bounded=%t", err, runtime.stopBounded)
				}
			})
		})
	}
}

func TestReplayCallerRejectsRepeatedRun(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const onePlan = 1
		release := make(chan struct{})
		runtime := &fakeRuntime{files: make(map[string][]byte), resultReady: release}
		placement := core.RuntimePlacement{AttachmentID: "task-network"}
		caller, err := New(Options{Runtime: runtime, Image: "aries-bridge:v1", Backend: "docker", BridgeBackend: "docker", BridgePlacement: placement, CallTimeout: time.Second})
		if err != nil {
			t.Fatal(err)
		}
		if err := caller.Start(context.Background(), core.ToolEndpoint{Protocol: "grpc", Address: "10.0.0.1:8443"}, core.HarnessConnectivity{Placement: placement}, "run", "task"); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		first := make(chan error, onePlan)
		go func() { first <- caller.Run(ctx, replay.Plan{}) }()
		synctest.Wait()
		second := make(chan error, onePlan)
		go func() { second <- caller.Run(ctx, replay.Plan{}) }()
		synctest.Wait()
		select {
		case err := <-second:
			if err == nil || !strings.Contains(err.Error(), "already run") {
				t.Fatalf("concurrent run not rejected: %v", err)
			}
		default:
			cancel()
			t.Fatal("concurrent run waited for the first plan's result")
		}
		close(release)
		if err := <-first; err != nil {
			t.Fatalf("first run failed: %v", err)
		}
		if err := caller.Run(ctx, replay.Plan{FinalWait: time.Second}); err == nil || !strings.Contains(err.Error(), "already run") {
			t.Fatalf("later run reused a stale result: %v", err)
		}
		if runtime.planUploads != onePlan {
			t.Fatalf("plan uploads = %d, want %d", runtime.planUploads, onePlan)
		}
		if err := caller.Stop(context.Background()); err != nil {
			t.Fatal(err)
		}
	})
}

func TestReplayChildExecutionBudgetBoundaries(t *testing.T) {
	const maxDuration = time.Duration(1<<63 - 1)
	for _, test := range []struct {
		name    string
		timeout time.Duration
		plan    replay.Plan
		valid   bool
	}{
		{name: "negative call timeout", timeout: -time.Second},
		{name: "zero call timeout"},
		{name: "negative final wait", timeout: time.Second, plan: replay.Plan{FinalWait: -time.Second}},
		{name: "negative offset", timeout: time.Second, plan: replay.Plan{Calls: []replay.Call{{StartOffset: -time.Second}}}},
		{name: "call overhead overflow", timeout: maxDuration},
		{name: "final wait overhead overflow", timeout: time.Second, plan: replay.Plan{FinalWait: maxDuration - time.Second}},
		{name: "offset overhead overflow", timeout: time.Second, plan: replay.Plan{Calls: []replay.Call{{StartOffset: maxDuration - time.Second}}}},
		{name: "largest call budget", timeout: maxDuration - startTimeout, valid: true},
		{name: "largest final wait", timeout: time.Second, plan: replay.Plan{FinalWait: maxDuration - time.Second - startTimeout}, valid: true},
		{name: "largest offset", timeout: time.Second, plan: replay.Plan{Calls: []replay.Call{{StartOffset: maxDuration - time.Second - startTimeout}}}, valid: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			wait, err := executionTimeout(test.plan, test.timeout)
			if test.valid {
				if err != nil || wait != maxDuration {
					t.Fatalf("largest child budget = %s, error=%v", wait, err)
				}
			} else if err == nil {
				t.Fatalf("invalid child budget accepted: %s", wait)
			}
		})
	}
}

func TestReplayCallerRejectsInvalidDeadline(t *testing.T) {
	const maxDuration = time.Duration(1<<63 - 1)
	farFuture := time.Now().Add(maxDuration)
	beyondFuture := farFuture.Add(startTimeout)
	offsetFuture := time.Now().Add(maxDuration - startTimeout)
	for _, test := range []struct {
		name    string
		timeout time.Duration
		plan    replay.Plan
	}{
		{name: "shared future subtraction overflow", timeout: time.Second, plan: replay.Plan{ReplayAt: &beyondFuture, Calls: []replay.Call{{}}}},
		{name: "shared future origin overflow", timeout: time.Second, plan: replay.Plan{ReplayAt: &farFuture, Calls: []replay.Call{{}}}},
		{name: "shared origin and offset overflow", timeout: time.Second, plan: replay.Plan{ReplayAt: &offsetFuture, Calls: []replay.Call{{StartOffset: startTimeout}}}},
		{name: "negative final wait", timeout: time.Second, plan: replay.Plan{FinalWait: -time.Second}},
		{name: "negative offset", timeout: time.Second, plan: replay.Plan{Calls: []replay.Call{{StartOffset: -time.Second}}}},
		{name: "execution overflow", timeout: maxDuration, plan: replay.Plan{FinalWait: time.Second}},
		{name: "offset overflow", timeout: time.Second, plan: replay.Plan{Calls: []replay.Call{{StartOffset: maxDuration}}}},
		{name: "headroom overflow", timeout: maxDuration - startTimeout},
		{name: "child overhead and parent headroom overflow", timeout: maxDuration - startTimeout - startTimeout},
	} {
		t.Run(test.name, func(t *testing.T) {
			runtime := &fakeRuntime{files: make(map[string][]byte)}
			placement := core.RuntimePlacement{AttachmentID: "task-network"}
			caller, err := New(Options{Runtime: runtime, Image: "aries-bridge:v1", Backend: "docker", BridgeBackend: "docker", BridgePlacement: placement, CallTimeout: test.timeout})
			if err != nil {
				t.Fatal(err)
			}
			if err := caller.Start(context.Background(), core.ToolEndpoint{Protocol: "grpc", Address: "10.0.0.1:8443"}, core.HarnessConnectivity{Placement: placement}, "run", "task"); err != nil {
				t.Fatal(err)
			}
			if err := caller.Run(context.Background(), test.plan); err == nil || !strings.Contains(err.Error(), "schedule") {
				t.Fatalf("invalid replay deadline not rejected before execution: %v", err)
			}
			if runtime.planUploads != 0 {
				t.Fatal("invalid schedule reached private plan staging")
			}
			if err := caller.Stop(context.Background()); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestReplayChildConfirmsBridgeReachabilityBeforePlan(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	service := grpc.NewServer()
	go func() { _ = service.Serve(listener) }()
	t.Cleanup(service.Stop)

	folder := t.TempDir()
	launch, err := json.Marshal(childLaunch{Endpoint: listener.Addr().String(), CallTimeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, launchFile), launch, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- RunChild(ctx, filepath.Join(folder, launchFile)) }()
	for {
		if _, err := os.Stat(filepath.Join(folder, readyFile)); err == nil {
			break
		}
		if err := poll(ctx); err != nil {
			t.Fatalf("bridge readiness not confirmed: %v", err)
		}
	}
	if err := os.WriteFile(filepath.Join(folder, planFile), []byte(`{"calls":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, planReadyFile), nil, 0600); err != nil {
		t.Fatal(err)
	}
	for {
		if result, err := os.ReadFile(filepath.Join(folder, resultFile)); err == nil {
			var outcome childResult
			if err := json.Unmarshal(result, &outcome); err != nil || !outcome.Done || outcome.Error != "" {
				t.Fatalf("empty replay result = %s, %v", result, err)
			}
			break
		}
		if err := poll(ctx); err != nil {
			t.Fatalf("replay child did not finish: %v", err)
		}
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("replay child shutdown: %v", err)
	}
}

// A local gRPC call and private staging must complete before this test deadline.
const childTestDeadline = 5 * time.Second

type largeExecServer struct {
	sandboxv1.UnimplementedSandboxServer
	response *sandboxv1.ExecResponse
	started  chan<- time.Time
}

func (server *largeExecServer) Exec(context.Context, *sandboxv1.ExecRequest) (*sandboxv1.ExecResponse, error) {
	if server.started != nil {
		server.started <- time.Now()
	}
	return server.response, nil
}

func TestReplayChildReceivesLargeExecReply(t *testing.T) {
	const grpcDefaultReplyBytes = 4 << 20 // grpc-go rejects larger replies without a receive option.
	response := &sandboxv1.ExecResponse{Stdout: bytes.Repeat([]byte("x"), grpcDefaultReplyBytes+1)}
	encoded, err := (proto.MarshalOptions{Deterministic: true}).Marshal(response)
	if err != nil {
		t.Fatal(err)
	}
	fingerprint := sha256.New()
	var responseBytes int64
	for _, field := range [][]byte{[]byte("aries.grpc.outcome.v1"), []byte(sandboxv1.Sandbox_Exec_FullMethodName), encoded, []byte(codes.OK.String()), nil} {
		var prefix [binary.MaxVarintLen64]byte
		length := binary.PutUvarint(prefix[:], uint64(len(field)))
		_, _ = fingerprint.Write(prefix[:length])
		_, _ = fingerprint.Write(field)
		responseBytes += int64(length + len(field))
	}
	plan := replay.Plan{Calls: []replay.Call{{Operation: "Exec", Script: "true", ResponseCode: codes.OK.String(), ResponseSHA256: hex.EncodeToString(fingerprint.Sum(nil)), ResponseBytes: responseBytes, ExitCode: new(response.GetExitCode())}}}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	service := grpc.NewServer()
	sandboxv1.RegisterSandboxServer(service, &largeExecServer{response: response})
	go func() { _ = service.Serve(listener) }()
	t.Cleanup(service.Stop)
	folder := t.TempDir()
	launch, _ := json.Marshal(childLaunch{Endpoint: listener.Addr().String(), CallTimeout: childTestDeadline})
	if err := os.WriteFile(filepath.Join(folder, launchFile), launch, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), childTestDeadline)
	done := make(chan error, 1)
	go func() { done <- RunChild(ctx, filepath.Join(folder, launchFile)) }()
	t.Cleanup(func() { cancel(); <-done })
	for {
		if _, err := os.Stat(filepath.Join(folder, readyFile)); err == nil {
			break
		}
		if err := poll(ctx); err != nil {
			t.Fatal(err)
		}
	}
	data, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, planFile), data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, planReadyFile), nil, 0600); err != nil {
		t.Fatal(err)
	}
	for {
		if data, err := os.ReadFile(filepath.Join(folder, resultFile)); err == nil {
			var outcome childResult
			if err := json.Unmarshal(data, &outcome); err != nil || !outcome.Done || outcome.Error != "" {
				t.Fatalf("large Exec replay = %s, %v", data, err)
			}
			return
		}
		if err := poll(ctx); err != nil {
			t.Fatal(err)
		}
	}
}

func TestReplayChildKeepsSharedOriginAfterCompletePlanUpload(t *testing.T) {
	const oneCall = 1
	const callOffset = time.Second
	origin := time.Now()
	started := make(chan time.Time, oneCall)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	service := grpc.NewServer()
	sandboxv1.RegisterSandboxServer(service, &largeExecServer{response: &sandboxv1.ExecResponse{}, started: started})
	go func() { _ = service.Serve(listener) }()
	t.Cleanup(service.Stop)
	folder := t.TempDir()
	launch, _ := json.Marshal(childLaunch{Endpoint: listener.Addr().String(), CallTimeout: childTestDeadline})
	if err := os.WriteFile(filepath.Join(folder, launchFile), launch, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), childTestDeadline)
	done := make(chan error, 1)
	go func() { done <- RunChild(ctx, filepath.Join(folder, launchFile)) }()
	t.Cleanup(func() { cancel(); <-done })
	for {
		if _, err := os.Stat(filepath.Join(folder, readyFile)); err == nil {
			break
		}
		if err := poll(ctx); err != nil {
			t.Fatal(err)
		}
	}
	plan := replay.Plan{ReplayAt: &origin, Calls: []replay.Call{{Operation: "Exec", Script: "true", StartOffset: callOffset, ResponseCode: codes.OK.String(), ExitCode: new(int32)}}}
	// The outcome has five length-prefixed fields and an empty Exec reply.
	for _, field := range [][]byte{[]byte("aries.grpc.outcome.v1"), []byte(sandboxv1.Sandbox_Exec_FullMethodName), nil, []byte(codes.OK.String()), nil} {
		var prefix [binary.MaxVarintLen64]byte
		plan.Calls[0].ResponseBytes += int64(binary.PutUvarint(prefix[:], uint64(len(field))) + len(field))
	}
	complete, err := replay.EncodePlan(plan, replay.MaxPlanBytes)
	if err != nil {
		t.Fatal(err)
	}
	partial := complete[:len(complete)/2]
	planPath := filepath.Join(folder, planFile)
	if err := os.WriteFile(planPath, partial, 0600); err != nil {
		t.Fatal(err)
	}
	observation := time.NewTimer(callOffset + callOffset)
	defer observation.Stop()
	for {
		if data, err := os.ReadFile(filepath.Join(folder, resultFile)); err == nil {
			t.Fatalf("caller read partial plan before publication: %s", data)
		}
		select {
		case <-observation.C:
			goto completed
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(pollInterval):
		}
	}
completed:
	file, err := os.OpenFile(planPath, os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write(complete[len(partial):]); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	published := time.Now()
	if err := os.WriteFile(filepath.Join(folder, planReadyFile), nil, 0600); err != nil {
		t.Fatal(err)
	}
	for {
		if data, err := os.ReadFile(filepath.Join(folder, resultFile)); err == nil {
			var outcome childResult
			if err := json.Unmarshal(data, &outcome); err != nil || !outcome.Done || outcome.Error != "" {
				t.Fatalf("complete plan replay = %s, %v", data, err)
			}
			if launched := <-started; launched.Sub(published) >= callOffset {
				t.Fatalf("plan acceptance reset the origin: launch delay = %s", launched.Sub(published))
			}
			return
		}
		if err := poll(ctx); err != nil {
			t.Fatal(err)
		}
	}
}

func TestReplayChildRejectsUnreachableBridgeBeforeReady(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	listener.Close()
	folder := t.TempDir()
	launch, _ := json.Marshal(childLaunch{Endpoint: address, CallTimeout: time.Second})
	if err := os.WriteFile(filepath.Join(folder, launchFile), launch, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- RunChild(ctx, filepath.Join(folder, launchFile)) }()
	<-ctx.Done()
	if err := <-done; err != nil {
		t.Fatalf("unreachable bridge child: %v", err)
	}
	if _, err := os.Stat(filepath.Join(folder, readyFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("caller reported readiness without private bridge access")
	}
	result, err := os.ReadFile(filepath.Join(folder, resultFile))
	if err != nil || !strings.Contains(string(result), "deadline exceeded") {
		t.Fatalf("unreachable bridge was not reported: %s, %v", result, err)
	}
}

func TestReplayCallerUsesLiveTimeoutAndRejectsNegativeTimeout(t *testing.T) {
	placement := core.RuntimePlacement{AttachmentID: "task-network"}
	positive := harness.DefaultAgentTimeout + time.Minute
	for _, test := range []struct {
		name        string
		given, want time.Duration
		reject      bool
	}{
		{name: "zero uses live default", given: 0, want: harness.DefaultAgentTimeout},
		{name: "positive stays unchanged", given: positive, want: positive},
		{name: "negative is invalid", given: -time.Second, reject: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			runtime := &fakeRuntime{}
			caller, err := New(Options{Runtime: runtime, Image: "aries-bridge:v1", Backend: "docker", BridgeBackend: "docker", BridgePlacement: placement, CallTimeout: test.given})
			if test.reject {
				if err == nil || !strings.Contains(err.Error(), "timeout") || runtime.creates != 0 {
					t.Fatalf("negative call timeout accepted: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := caller.Start(context.Background(), core.ToolEndpoint{Protocol: "grpc", Address: "10.0.0.1:8443"}, core.HarnessConnectivity{Placement: placement}, "run", "task"); err == nil || runtime.stagedTimeout != test.want {
				t.Fatalf("staged call timeout = %s, want %s; startup = %v", runtime.stagedTimeout, test.want, err)
			}
			if err := caller.Stop(context.Background()); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestReplayCallerRejectsDifferentBridgeBackendOrTaskAttachment(t *testing.T) {
	attachment := core.RuntimePlacement{AttachmentID: "task-network"}
	for _, test := range []struct {
		name, backend   string
		bridgePlacement core.RuntimePlacement
	}{
		{name: "backend", backend: "kubernetes", bridgePlacement: attachment},
		{name: "task attachment", backend: "docker", bridgePlacement: core.RuntimePlacement{AttachmentID: "another-network"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			runtime := &fakeRuntime{}
			caller, err := New(Options{Runtime: runtime, Image: "aries-bridge:v1", Backend: test.backend, BridgeBackend: "docker", BridgePlacement: test.bridgePlacement, CallTimeout: time.Second})
			if err != nil {
				t.Fatal(err)
			}
			err = caller.Start(context.Background(), core.ToolEndpoint{Protocol: "grpc", Address: "10.0.0.1:8443"}, core.HarnessConnectivity{Placement: attachment}, "run", "task")
			if err == nil || !strings.Contains(err.Error(), "bridge") {
				t.Fatalf("incompatible route accepted: %v", err)
			}
			if runtime.creates != 0 {
				t.Fatal("allocated caller before the route check")
			}
		})
	}
}

func TestReplayCallerRemovesKnownIdentityAfterPartialCreate(t *testing.T) {
	const oneRemoval = 1
	closeErr := errors.New("runtime transport close failed")
	stopErr := errors.New("runtime removal unconfirmed")
	for _, test := range []struct {
		name      string
		emptyID   bool
		stopErr   error
		closeErr  error
		uncertain bool
	}{
		{name: "owned removal clears uncertainty"},
		{name: "owned removal preserves close error", closeErr: closeErr},
		{name: "unknown identity stays uncertain", emptyID: true, uncertain: true},
		{name: "failed removal stays uncertain", stopErr: stopErr, uncertain: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			runtime := &fakeRuntime{createErr: deployment.ErrAllocationUnconfirmed, emptyID: test.emptyID, stopErr: test.stopErr, closeErr: test.closeErr}
			placement := core.RuntimePlacement{AttachmentID: "task-network"}
			caller, err := New(Options{Runtime: runtime, Image: "aries-bridge:v1", Backend: "docker", BridgeBackend: "docker", BridgePlacement: placement, CallTimeout: time.Second})
			if err != nil {
				t.Fatal(err)
			}
			if err := caller.Start(context.Background(), core.ToolEndpoint{Protocol: "grpc", Address: "10.0.0.1:8443"}, core.HarnessConnectivity{Placement: placement}, "run", "task"); !errors.Is(err, deployment.ErrAllocationUnconfirmed) {
				t.Fatalf("partial create error = %v", err)
			}
			err = caller.Stop(context.Background())
			if errors.Is(err, deployment.ErrAllocationUnconfirmed) != test.uncertain || test.closeErr != nil && !errors.Is(err, test.closeErr) || test.stopErr != nil && !errors.Is(err, test.stopErr) {
				t.Fatalf("cleanup errors changed: %v", err)
			}
			wantStops := oneRemoval
			if test.emptyID {
				wantStops = 0
			}
			if runtime.stops != wantStops {
				t.Fatalf("removals = %d, want %d", runtime.stops, wantStops)
			}
		})
	}
}

func TestReplayCallerUsesPrivateTaskAttachmentAndStopsAfterStagingFailure(t *testing.T) {
	runtime := &fakeRuntime{}
	placement := core.RuntimePlacement{AttachmentID: "task-network"}
	caller, err := New(Options{Runtime: runtime, Image: "aries-bridge:v1", Backend: "docker", BridgeBackend: "docker", BridgePlacement: placement, CallTimeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	if err := caller.Start(context.Background(), core.ToolEndpoint{Protocol: "grpc", Address: "10.0.0.1:8443"}, core.HarnessConnectivity{Placement: placement}, "run", "task"); err == nil {
		t.Fatal("staging failure was not reported")
	}
	request := runtime.request
	if runtime.creates != 1 || request.Image != "aries-bridge:v1" || request.Placement != placement || request.ServicePort != 0 || request.InternalPort != 0 || len(request.Mounts) != 0 || len(request.Env) != 0 || request.NoNewPrivileges || !request.DisableServiceAccountToken {
		t.Fatalf("caller request differs from the private live harness defaults: %+v", request)
	}
	if err := caller.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := caller.Stop(context.Background()); err != nil || runtime.stops != 1 || !runtime.stopBounded {
		t.Fatalf("stop not idempotent or bounded: %v, stops %d, bounded %t", err, runtime.stops, runtime.stopBounded)
	}
}
