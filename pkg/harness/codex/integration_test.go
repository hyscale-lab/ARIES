//go:build integration

package codex_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/containerd/errdefs"
	bridgewiring "github.com/hyscale-lab/aries/internal/app/wiring/bridge"
	deploymentwiring "github.com/hyscale-lab/aries/internal/app/wiring/deployment"
	"github.com/hyscale-lab/aries/internal/testutil/dockerroute"
	managedbridge "github.com/hyscale-lab/aries/pkg/bridge"
	bridgecodex "github.com/hyscale-lab/aries/pkg/bridge/ssh/codex"
	"github.com/hyscale-lab/aries/pkg/config"
	"github.com/hyscale-lab/aries/pkg/core"
	dockerdeployment "github.com/hyscale-lab/aries/pkg/deployment/docker"
	harnesscommon "github.com/hyscale-lab/aries/pkg/harness"
	codexharness "github.com/hyscale-lab/aries/pkg/harness/codex"
	tasksandbox "github.com/hyscale-lab/aries/pkg/sandbox"
	"github.com/moby/moby/client"
	"github.com/sirupsen/logrus"
)

const integrationImage = "docker.io/library/debian:12.12-slim"
const integrationKey = "sk-codex-integration-not-a-real-model-key"

// This is the complete production path: upstream Codex emits a native tool
// call, its native exec-server receives it over the SSH bridge, and evaluation
// sees that exact task container only after both isolation gates succeed.
func TestCodexNativeSSHMutatesEvaluatorSandbox(t *testing.T) {
	runNativeSSHScenario(t, false, "", false)
}

// Cancellation ends the native turn and still revokes access and removes the
// staged executor. Process reaping belongs to Codex's own exec-server, which
// terminates its processes when its stdio connection closes.
func TestCodexNativeSSHCancelRevokesAndRemovesStaging(t *testing.T) {
	runNativeSSHScenario(t, true, "", false)
}

func TestCodexNativeSSHRetainsNonrootTaskIdentity(t *testing.T) {
	runNativeSSHScenario(t, false, "65532:65532", false)
}

// With sub-agents on, real Codex must accept the rendered multi-agent V2
// config, offer its spawn tool, carry the proactive delegation hint, and still
// send the profile's reasoning effort rather than an Ultra rewrite.
func TestCodexNativeSSHProactiveSubagentsKeepRequestedEffort(t *testing.T) {
	runNativeSSHScenario(t, false, "", true)
}

func runNativeSSHScenario(t *testing.T, cancelTool bool, taskUser string, subagents bool) {
	t.Helper()
	root, err := filepath.Abs("../../..")
	if err != nil {
		t.Fatal(err)
	}
	binary := integrationExecutable(t, "ARIES_CODEX_BINARY", filepath.Join(root, ".cache", "codex", "0.157.1", "codex"))
	helper := integrationExecutable(t, "ARIES_CODEX_SSH_CLIENT", filepath.Join(root, "bin", "aries-codex-ssh"))
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	api, err := client.New(client.FromEnv)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = api.Close() })
	versions, err := config.LoadVersions(filepath.Join(root, "configs", "versions.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := dockerdeployment.PullImages(ctx, "", []string{integrationImage}); err != nil {
		t.Fatal(err)
	}
	output := t.TempDir()
	logger := logrus.New()
	logger.SetOutput(io.Discard)
	runID := fmt.Sprintf("codex-integration-%d", time.Now().UnixNano())
	// This is registered before component cleanup, so it runs after the
	// containers/network are removed and before the Docker client is closed,
	// including when an earlier assertion aborts the test.
	t.Cleanup(func() {
		cleanup, done := context.WithTimeout(context.Background(), 30*time.Second)
		defer done()
		filters := client.Filters{}.Add("label", "aries.run="+runID)
		remaining, err := api.ContainerList(cleanup, client.ContainerListOptions{All: true, Filters: filters})
		if err != nil || len(remaining.Items) != 0 {
			t.Errorf("owned container leak count=%d err=%v", len(remaining.Items), err)
		}
	})
	environment := dockerroute.Environment(t, runID)
	provider, err := dockerdeployment.New(dockerdeployment.Options{Logger: logger})
	if err != nil {
		t.Fatal(err)
	}
	sandboxes, err := tasksandbox.New(tasksandbox.Options{Deployment: provider, NewEnvironment: environment.NewTaskEnvironment, OutputDir: output, Logger: logger})
	if err != nil {
		_ = provider.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sandboxes.Close() })
	live, err := sandboxes.Start(ctx, core.SandboxRequest{RunID: runID, TaskID: "native-ssh", Environment: core.Environment{
		Image: integrationImage, Workdir: "/app", MemoryMB: 1024, AllowNetwork: true, ExecUser: taskUser,
		Env: map[string]string{
			"RUSTUP_HOME": "/opt/task-rustup", "CARGO_HOME": "/opt/task-cargo", "ARIES_TASK_VALUE": "task-only",
			"PATH": "/opt/task-bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	sandbox := live.(*tasksandbox.Sandbox)
	t.Cleanup(func() {
		cleanup, done := context.WithTimeout(context.Background(), 30*time.Second)
		defer done()
		if err := sandboxes.Stop(cleanup, live); err != nil {
			t.Errorf("sandbox cleanup: %v", err)
		}
	})
	if taskUser != "" {
		prepared, err := sandbox.Exec(ctx, core.Command{Path: "/bin/chmod", Args: []string{"0777", "/app"}, User: "0:0"})
		if err != nil || prepared.ExitCode != 0 {
			t.Fatalf("prepare nonroot task workspace: %#v, %v", prepared, err)
		}
	}
	prepared, err := sandbox.Exec(ctx, core.Command{Path: "/bin/sh", Args: []string{"-c", `mkdir -m 0755 /opt/task-bin; printf '#!/bin/sh\nprintf TASK_TOOL_OK\n' > /opt/task-bin/task-tool; chmod 0755 /opt/task-bin/task-tool`}, User: "0:0"})
	if err != nil || prepared.ExitCode != 0 {
		t.Fatalf("prepare task toolchain: %#v, %v", prepared, err)
	}
	bridgeRuntime, err := dockerdeployment.New(dockerdeployment.Options{})
	if err != nil {
		t.Fatal(err)
	}
	clientConfig, err := bridgewiring.ClientConfig("codex-ssh", filepath.Dir(helper))
	if err != nil {
		t.Fatal(err)
	}
	// ClientConfig names the helper by its staged name; keep the file the
	// test selected (ARIES_CODEX_SSH_CLIENT may use another file name).
	clientConfig.SourcePath = helper
	staging, err := bridgecodex.NewStaging(binary)
	if err != nil {
		t.Fatal(err)
	}
	launch := bridgewiring.Launch(versions.Bridge.Image)
	launch.RuntimeBackend, launch.ResourceMetrics = "docker", "docker-stats"
	launch.Config.Backend = "docker"
	launch.Config.BackendEndpoint, launch.Request.Mounts = deploymentwiring.DockerExecutionAccess("")
	service, err := managedbridge.NewService(managedbridge.Options{RunID: runID, Placement: core.RuntimePlacement{AttachmentID: environment.NetworkName()}, Runtime: bridgeRuntime, Launch: launch, Client: clientConfig, Staging: staging, BridgeType: "codex-ssh", RetainRawLog: true, OutputDir: filepath.Join(output, "infrastructure", "bridge")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, done := context.WithTimeout(context.Background(), time.Minute)
		defer done()
		if err := service.Stop(cleanup); err != nil {
			t.Errorf("bridge service cleanup: %v", err)
		}
	})
	if err := service.Start(ctx); err != nil {
		t.Fatal(err)
	}
	bridge, err := service.NewSession(output)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, done := context.WithTimeout(context.Background(), 30*time.Second)
		defer done()
		if err := bridge.Stop(cleanup); err != nil {
			t.Errorf("bridge cleanup: %v", err)
		}
	})
	endpoint, err := bridge.Start(ctx, sandbox)
	if err != nil {
		t.Fatal(err)
	}
	// The harness container reaches this host-side fixture through the run
	// network's gateway, which is a host interface address.
	network, err := api.NetworkInspect(ctx, environment.NetworkName(), client.NetworkInspectOptions{})
	if err != nil || len(network.Network.IPAM.Config) == 0 || !network.Network.IPAM.Config[0].Gateway.IsValid() {
		t.Fatalf("run network gateway: %v", err)
	}
	gateway := network.Network.IPAM.Config[0].Gateway.String()
	listener, err := net.Listen("tcp4", net.JoinHostPort(gateway, "0"))
	if err != nil {
		t.Fatal(err)
	}
	_, modelPort, _ := net.SplitHostPort(listener.Addr().String())
	model := &responsesFixture{cancelTool: cancelTool, taskUser: taskUser, subagents: subagents}
	server := &http.Server{Handler: model, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	harnessDeployment, err := dockerdeployment.New(dockerdeployment.Options{Logger: logger})
	if err != nil {
		t.Fatal(err)
	}
	harness, err := codexharness.New(codexharness.Options{CodexPath: binary, CodexVersion: "0.157.1", Subagents: codexharness.Subagents{Enabled: subagents, MaxConcurrent: 2}, Runtime: harnesscommon.RuntimeOptions{
		Deployment: harnessDeployment, Image: integrationImage, OutputDir: output, Logger: logger,
		StartTimeout: 90 * time.Second, AgentTimeout: 90 * time.Second,
		APIKeyLookup: func(string) ([]byte, bool) { return []byte(integrationKey), true },
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, done := context.WithTimeout(context.Background(), 30*time.Second)
		defer done()
		if err := harness.Stop(cleanup); err != nil {
			t.Errorf("harness cleanup: %v", err)
		}
		_ = harness.Close()
	})
	request := core.HarnessRequest{RunID: runID, TaskID: "native-ssh", Endpoint: endpoint, Connectivity: sandbox.Connectivity(), Model: core.ModelConfig{Provider: "openai", BaseURL: "http://" + net.JoinHostPort(gateway, modelPort) + "/v1", Model: "aries-deterministic-codex", APIKeyEnv: "ARIES_CODEX_TEST_KEY", ReasoningEffort: "xhigh"}}
	if err := harness.Start(ctx, request); err != nil {
		t.Fatal(err)
	}
	filters := client.Filters{}.Add("label", "aries.run="+runID).Add("label", "aries.kind=codex-harness")
	containers, err := api.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: filters})
	if err != nil || len(containers.Items) != 1 {
		t.Fatalf("harness container inventory: %v, count=%d", err, len(containers.Items))
	}
	harnessID := containers.Items[0].ID
	if harnessID == sandbox.ContainerID() {
		t.Fatal("harness and task share a container")
	}
	inspection, err := api.ContainerInspect(ctx, harnessID, client.ContainerInspectOptions{})
	if err != nil {
		t.Fatal(err)
	}
	metadata, err := json.Marshal(inspection)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(metadata, []byte(integrationKey)) {
		t.Fatal("model credential entered Docker metadata")
	}
	var result core.HarnessResult
	var runErr error
	if cancelTool {
		result, runErr = cancelNativeTool(t, ctx, harness, sandbox)
	} else {
		result, runErr = harness.Run(ctx, "Use the terminal to complete the task in /app, then report completion.")
	}
	if err := harness.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if err := bridge.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	validResult := runErr == nil && result.Status == core.StatusSucceeded && result.FinalResponse == "native Codex SSH complete"
	if cancelTool {
		validResult = errors.Is(runErr, context.Canceled) && result.Status == core.StatusCanceled
	}
	if !validResult {
		for _, filename := range result.LogPaths {
			if strings.HasSuffix(filename, "stderr.log") || strings.HasSuffix(filename, "trajectory.jsonl") {
				content, _ := os.ReadFile(filename)
				t.Logf("%s:\n%s", filepath.Base(filename), content)
			}
		}
		t.Fatalf("native Codex run: status=%s final=%q error=%v", result.Status, result.FinalResponse, runErr)
	}
	model.mu.Lock()
	calls, modelErr := model.calls, model.err
	model.mu.Unlock()
	wantCalls := 2
	if cancelTool {
		wantCalls = 1
	}
	if calls != wantCalls || modelErr != nil {
		t.Fatalf("Responses exchange calls=%d error=%v", calls, modelErr)
	}
	// Release removes the staged executor before evaluation. Check with a raw
	// SDK exec so the verification does not depend on the bridge's own path.
	verification := `set -eu; for entry in /.aries-codex-*; do test ! -e "$entry" && test ! -L "$entry"; done`
	if !cancelTool {
		verification += `; test "$(cat /app/native-state)" = native-exec-state`
	}
	created, err := api.ExecCreate(ctx, sandbox.ContainerID(), client.ExecCreateOptions{Cmd: []string{"/bin/sh", "-c", verification}, User: "0:0"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := api.ExecStart(ctx, created.ID, client.ExecStartOptions{Detach: true}); err != nil {
		t.Fatal(err)
	}
	verificationCtx, verificationCancel := context.WithTimeout(ctx, 10*time.Second)
	defer verificationCancel()
	for {
		checked, err := api.ExecInspect(verificationCtx, created.ID, client.ExecInspectOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if !checked.Running {
			if checked.ExitCode != 0 {
				t.Fatal("executor staging was retained or native task state changed")
			}
			break
		}
		select {
		case <-verificationCtx.Done():
			t.Fatal(verificationCtx.Err())
		case <-time.After(20 * time.Millisecond):
		}
	}
	if _, err := api.ContainerInspect(ctx, harnessID, client.ContainerInspectOptions{}); !errdefs.IsNotFound(err) {
		t.Fatalf("harness absence was not confirmed: %v", err)
	}
	if connection, err := net.DialTimeout("tcp", endpoint.Address, 200*time.Millisecond); err == nil {
		connection.Close()
		t.Fatal("revoked bridge still accepts connections")
	}
	// Every executor call is its own exec: Codex's initialize, its filesystem
	// probes, and each process are separate records, each with its handshake.
	evidence, err := os.ReadFile(filepath.Join(output, "native-ssh", "bridge", "tool-calls.jsonl"))
	if err != nil {
		t.Fatalf("bridge executor evidence missing: %v", err)
	}
	records, processes := 0, 0
	for _, line := range bytes.Split(bytes.TrimSpace(evidence), []byte{'\n'}) {
		var record struct {
			OperationClass string `json:"operation_class"`
			Stdin          string `json:"stdin"`
		}
		if err := json.Unmarshal(line, &record); err != nil || record.OperationClass != "executor" || !strings.Contains(record.Stdin, `"aries-initialize"`) {
			t.Fatalf("bridge record is not one executor call: %s", line)
		}
		records++
		if strings.Contains(record.Stdin, `"process/start"`) {
			processes++
		}
	}
	if records < 3 || processes != 1 {
		t.Fatalf("bridge records = %d with %d process calls, want one record per call", records, processes)
	}
	for _, filename := range result.LogPaths {
		content, err := os.ReadFile(filename)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(content, []byte(integrationKey)) {
			t.Fatalf("credential in artifact %s", filename)
		}
		info, err := os.Stat(filename)
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("artifact is not private: %s", filename)
		}
	}
	trajectory, err := os.ReadFile(filepath.Join(output, "native-ssh", "harness", "trajectory.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	rollouts, err := filepath.Glob(filepath.Join(output, "native-ssh", "harness", "sessions", "rollout-*.jsonl"))
	if err != nil || len(rollouts) == 0 {
		t.Fatalf("native rollout was not retained: %v %v", rollouts, err)
	}
	rollout, err := os.ReadFile(rollouts[0])
	if err != nil || !bytes.Contains(rollout, []byte(`"type":"session_meta"`)) || !cancelTool && !bytes.Contains(rollout, []byte(`"type":"response_item"`)) {
		t.Fatalf("native rollout lacks session evidence: %s %v", rollout, err)
	}
	if cancelTool {
		// Native tool execution is established by the ready/PID gates above.
		// Cancellation can precede its JSONL item and truncate the final record.
		threadStarted, turnStarted := false, false
		for _, line := range bytes.Split(trajectory, []byte{'\n'}) {
			var event struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(line, &event) != nil {
				continue
			}
			threadStarted = threadStarted || event.Type == "thread.started"
			turnStarted = turnStarted || event.Type == "turn.started"
		}
		if !threadStarted || !turnStarted {
			t.Fatalf("canceled native trajectory has no valid thread/turn start: %s", trajectory)
		}
	} else if !bytes.Contains(trajectory, []byte(`"type":"command_execution"`)) || !bytes.Contains(trajectory, []byte(`"type":"turn.completed"`)) {
		t.Fatalf("native trajectory missing expected tool/turn evidence: %s", trajectory)
	}
	if err := sandboxes.Stop(ctx, live); err != nil {
		t.Fatal(err)
	}
}

func cancelNativeTool(t *testing.T, ctx context.Context, harness *codexharness.Manager, sandbox *tasksandbox.Sandbox) (core.HarnessResult, error) {
	t.Helper()
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	type outcome struct {
		result core.HarnessResult
		err    error
	}
	finished := make(chan outcome, 1)
	go func() {
		result, err := harness.Run(runCtx, "Use the terminal to work in /app.")
		finished <- outcome{result, err}
	}()
	readyCtx, readyCancel := context.WithTimeout(ctx, 30*time.Second)
	defer readyCancel()
	for {
		ready, err := sandbox.Exec(readyCtx, core.Command{Path: "/bin/sh", Args: []string{"-c", `test -s /app/native.started`}})
		if err == nil && ready.ExitCode == 0 {
			break
		}
		select {
		case ended := <-finished:
			t.Errorf("native tool ended before the cancellation gate: %v", ended.err)
			return ended.result, ended.err
		case <-readyCtx.Done():
			t.Errorf("native command did not reach the cancellation gate: %v", readyCtx.Err())
			cancel()
			ended := <-finished
			return ended.result, ended.err
		case <-time.After(50 * time.Millisecond):
		}
	}
	cancel()
	select {
	case ended := <-finished:
		return ended.result, ended.err
	case <-ctx.Done():
		t.Fatalf("Codex cancellation did not finish: %v", ctx.Err())
		return core.HarnessResult{}, ctx.Err()
	}
}

func integrationExecutable(t *testing.T, variable, fallback string) string {
	t.Helper()
	filename := os.Getenv(variable)
	if filename == "" {
		filename = fallback
	}
	info, err := os.Stat(filename)
	if errors.Is(err, os.ErrNotExist) {
		t.Skipf("native Codex integration requires %s or %s", variable, fallback)
	}
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		t.Fatalf("invalid integration executable %s: %v", filename, err)
	}
	return filename
}

type responsesFixture struct {
	mu         sync.Mutex
	calls      int
	err        error
	cancelTool bool
	taskUser   string
	subagents  bool
}

// checkDelegation inspects Codex's first request: the effort it sends and
// whether native delegation is offered with the proactive hint.
func (fixture *responsesFixture) checkDelegation(content []byte) error {
	var body struct {
		Reasoning *struct {
			Effort string `json:"effort"`
		} `json:"reasoning"`
	}
	if err := json.Unmarshal(content, &body); err != nil {
		return err
	}
	if body.Reasoning == nil || body.Reasoning.Effort != "xhigh" {
		return fmt.Errorf("Codex sent reasoning %+v, want effort xhigh", body.Reasoning)
	}
	proactive := bytes.Contains(content, []byte("Proactive multi-agent delegation is active"))
	spawn := bytes.Contains(content, []byte("spawn_agent"))
	if fixture.subagents && (!proactive || !spawn) {
		return fmt.Errorf("sub-agents enabled but proactive hint=%t spawn tool=%t", proactive, spawn)
	}
	if !fixture.subagents && (proactive || spawn) {
		return fmt.Errorf("sub-agents disabled but proactive hint=%t spawn tool=%t", proactive, spawn)
	}
	return nil
}

func (fixture *responsesFixture) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	if request.Method != http.MethodPost || request.URL.Path != "/v1/responses" {
		http.NotFound(writer, request)
		return
	}
	if request.Header.Get("Authorization") != "Bearer "+integrationKey {
		fixture.err = errors.New("Responses credential header is missing")
		http.Error(writer, "missing credentials", http.StatusUnauthorized)
		return
	}
	content, err := io.ReadAll(io.LimitReader(request.Body, 4<<20))
	if err != nil {
		fixture.err = err
		http.Error(writer, "invalid request", http.StatusBadRequest)
		return
	}
	if bytes.Contains(content, []byte(integrationKey)) {
		fixture.err = errors.New("credential entered Responses JSON")
		http.Error(writer, "invalid request", http.StatusBadRequest)
		return
	}
	fixture.calls++
	if fixture.calls == 1 {
		if err := fixture.checkDelegation(content); err != nil {
			fixture.err = err
		}
	}
	var item map[string]any
	switch fixture.calls {
	case 1:
		// The key name is deliberately visible; its value must be absent in
		// the native tool environment and its private harness file unreachable.
		command := `set -eu; test -z "${ARIES_CODEX_TEST_KEY+x}"; test ! -e /run/aries/codex/model.key; test "$PWD" = /app; `
		// The task image's toolchain environment and PATH must survive into
		// native commands, which run without a login shell.
		command += `test "${RUSTUP_HOME-}" = /opt/task-rustup; test "${CARGO_HOME-}" = /opt/task-cargo; test "${ARIES_TASK_VALUE-}" = task-only; test "$(task-tool)" = TASK_TOOL_OK; `
		if fixture.taskUser != "" {
			command += `test "$(id -u):$(id -g)" = 65532:65532; `
		}
		command += `printf native-exec-state > /app/native-state; printf REMOTE_CODEX_OK`
		if fixture.cancelTool {
			command = `set -eu; test -z "${ARIES_CODEX_TEST_KEY+x}"; printf ready > /app/native.started; sleep 600`
		}
		arguments, _ := json.Marshal(map[string]any{"cmd": command, "workdir": "/app", "yield_time_ms": 10000, "max_output_tokens": 1000})
		item = map[string]any{"type": "function_call", "call_id": "call-native-exec", "name": "exec_command", "arguments": string(arguments)}
	case 2:
		var body struct {
			Input []struct {
				Type   string          `json:"type"`
				Output json.RawMessage `json:"output"`
			} `json:"input"`
		}
		if err := json.Unmarshal(content, &body); err != nil {
			fixture.err = err
		}
		toolOutput := false
		for _, input := range body.Input {
			if input.Type == "function_call_output" && bytes.Contains(input.Output, []byte("REMOTE_CODEX_OK")) {
				toolOutput = true
			}
		}
		if !toolOutput {
			fixture.err = errors.New("native remote command did not return its marker")
		}
		item = map[string]any{"type": "message", "role": "assistant", "id": "message-final", "content": []any{map[string]any{"type": "output_text", "text": "native Codex SSH complete"}}}
	default:
		fixture.err = errors.New("unexpected additional Responses request")
		http.Error(writer, "too many requests", http.StatusBadRequest)
		return
	}
	writer.Header().Set("Content-Type", "text/event-stream")
	for _, event := range []map[string]any{
		{"type": "response.created", "response": map[string]any{"id": fmt.Sprintf("response-%d", fixture.calls)}},
		{"type": "response.output_item.done", "item": item},
		{"type": "response.completed", "response": map[string]any{"id": fmt.Sprintf("response-%d", fixture.calls), "usage": map[string]any{"input_tokens": 1, "output_tokens": 1, "total_tokens": 2}}},
	} {
		encoded, _ := json.Marshal(event)
		_, _ = fmt.Fprintf(writer, "event: %s\ndata: %s\n\n", event["type"], encoded)
	}
}
