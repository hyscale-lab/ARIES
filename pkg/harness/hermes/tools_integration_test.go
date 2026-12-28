//go:build integration

package hermes

// The gRPC route end to end, short of a model: the harness starts the ARIES
// Hermes image with the ARIES plugin and the seam, the managed tool bridge
// serves a real Docker sandbox, and Hermes's own tool entry points run through
// it.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/containerd/errdefs"
	"github.com/hyscale-lab/aries/internal/testutil/dockerroute"
	"github.com/hyscale-lab/aries/pkg/config"
	"github.com/hyscale-lab/aries/pkg/core"
	dockerdeployment "github.com/hyscale-lab/aries/pkg/deployment/docker"
	"github.com/hyscale-lab/aries/pkg/runner"
	tasksandbox "github.com/hyscale-lab/aries/pkg/sandbox"
	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

// toolSandboxImage matches the bridge integration test: the bridge resolves
// `bash`, so the sandbox needs one.
const toolSandboxImage = "docker.io/library/debian:12-slim@sha256:abd67ffcfa541b485a3dff59865ab629aa048a6c613e639d36e7456b0b229241"

// toolProbe runs inside the harness container as the `hermes` user, the
// identity Hermes itself runs as.
const toolProbe = `
from hermes_cli.plugins import discover_plugins
discover_plugins()
from tools.file_tools import _get_file_ops
ops = _get_file_ops("tool-probe")
print("FILE_OPS", type(ops).__name__, type(ops.env).__name__)
from tools.terminal_tool import terminal_tool
print("TOOL", terminal_tool(command="echo aries-tool-ok && pwd", task_id="tool-probe"))
from tools.file_tools import read_file_tool, write_file_tool
print("WRITE", write_file_tool(path="/work/e2e/note.txt", content="first line\nsecond line\n", task_id="tool-probe"))
print("READ", read_file_tool(path="/work/e2e/note.txt", offset=2, limit=1, task_id="tool-probe"))
from model_tools import handle_function_call
print("DISPATCHED_READ", handle_function_call("read_file", {"path": "/work/e2e/note.txt", "offset": 2, "limit": 2},
    task_id="tool-probe", tool_call_id="` + probeToolCallID + `"))
print("CHECK", terminal_tool(command="cat /work/e2e/note.txt", task_id="tool-probe"))
print("ROOT", read_file_tool(path="/", task_id="tool-probe"))
# The command path through process.Process/Start: a command without stdin
# data reads the end of its input at once, a child that a signal stops gives
# the exit code of the runtime, and the output limit is a failure.
print("NO_STDIN", terminal_tool(command="cat", task_id="tool-probe"))
print("SIGNAL", terminal_tool(command="kill -9 $$", task_id="tool-probe"))
print("LIMIT", terminal_tool(command="head -c 16777217 /dev/zero", task_id="tool-probe"))
print("STDIN", ops.env.execute("cat", stdin_data="piped through SendInput\n"))
import base64, hashlib, os, sys, time
# A background child that keeps the output open holds it for 30 s. The end
# event must not wait for it. The terminal tool refuses a background command,
# so this call goes through the environment.
started = time.monotonic()
background = ops.env.execute("sleep 30 &", rewrite_compound_background=False)
print("BACKGROUND", "ENDED" if time.monotonic() - started < 20 else "WAITED", background)
large_path, large_size = sys.argv[1], int(sys.argv[2])
# write_file takes text: base64 of random bytes is ASCII of exactly large_size bytes.
large = base64.b64encode(os.urandom(large_size // 4 * 3)).decode()
started = time.monotonic()
written = ops.write_file(large_path, large)
print("LARGE_WRITE", written.bytes_written, written.verified, written.error, f"{time.monotonic() - started:.1f}s")
started = time.monotonic()
back = ops.read_file_bytes(large_path)
content = base64.b64decode(back.base64_content or "")
print("LARGE_READ", len(content), back.error, f"{time.monotonic() - started:.1f}s")
print("LARGE_SHA", hashlib.sha256(large.encode()).hexdigest(), hashlib.sha256(content).hexdigest())
`

// largeFileBytes equals the gRPC message limit (maxMessageBytes in
// pkg/bridge/grpc), so the file moves only in chunks. It is also above the
// audit's retained input bound and the probe's output limit, so the probe
// prints only sizes and digests.
const (
	largeFilePath  = "/work/e2e/large.txt"
	largeFileBytes = 64 << 20
)

// probeToolCallID is the id the probe gives its one dispatched read_file, as
// the model's tool call would. That read asks for another window than the
// direct read, so Hermes's read dedup does not answer it from memory.
const probeToolCallID = "call_probe_read"

// toolsHarness is the harness of the tools tests: the ARIES Hermes image with
// the plugin and the seam, a Docker sandbox, and the managed bridge between
// them.
type toolsHarness struct {
	manager  *Manager
	sandbox  runner.Sandbox
	bridge   runner.ToolBridge
	endpoint core.ToolEndpoint
}

// startToolsHarness starts the harness, the sandbox and the bridge of a tools
// test. The test owns ctx and the cleanup that the parts register.
func startToolsHarness(ctx context.Context, t *testing.T, runID string) toolsHarness {
	t.Helper()
	requireDockerImage(t)
	versions, err := config.LoadVersions(filepath.Join("..", "..", "..", "configs", "versions.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := dockerdeployment.PullImages(ctx, "", []string{toolSandboxImage}); err != nil {
		t.Fatal(err)
	}
	output := t.TempDir()
	provider, err := dockerdeployment.New(dockerdeployment.Options{})
	if err != nil {
		t.Fatal(err)
	}
	runEnvironment := dockerroute.Environment(t, runID)
	sandboxes, err := tasksandbox.New(tasksandbox.Options{Deployment: provider, NewEnvironment: runEnvironment.NewTaskEnvironment, OutputDir: output})
	if err != nil {
		_ = provider.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := sandboxes.Close(); err != nil {
			t.Error(err)
		}
	})
	service := startBridgeService(ctx, t, versions.Bridge.Image, "hermes-grpc", runID, runEnvironment.NetworkName(), output)
	live, err := sandboxes.Start(ctx, core.SandboxRequest{RunID: runID, TaskID: "tool-task", Environment: core.Environment{Image: toolSandboxImage, Workdir: "/work", MemoryMB: 128}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, done := context.WithTimeout(context.Background(), 30*time.Second)
		defer done()
		if err := sandboxes.Stop(cleanup, live); err != nil {
			t.Error(err)
		}
	})
	session, err := service.NewSession(output)
	if err != nil {
		t.Fatal(err)
	}
	endpoint, err := session.Start(ctx, live)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, done := context.WithTimeout(context.Background(), 30*time.Second)
		defer done()
		_ = session.Stop(cleanup)
	})
	manager := integrationManager(t, output)
	manager.runtime.Options.Image = preparedImage(t, integrationImage)
	if err := manager.Start(ctx, core.HarnessRequest{
		RunID: runID, TaskID: "tool-task", Endpoint: endpoint,
		Connectivity: live.(interface {
			Connectivity() core.HarnessConnectivity
		}).Connectivity(),
		Model: core.ModelConfig{Provider: "deepseek", BaseURL: "https://api.deepseek.com", Model: "deepseek-flash", APIKeyEnv: "DEEPSEEK_API_KEY"},
	}); err != nil {
		t.Fatalf("start Hermes: %v", err)
	}
	return toolsHarness{manager: manager, sandbox: live, bridge: session, endpoint: endpoint}
}

// On the gRPC route file tools go through the typed procedures end to end:
// plugin, client, bridge and the Docker sandbox's file access.
func TestPluginRunsHermesToolsThroughTheGRPCBridge(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	harness := startToolsHarness(ctx, t, "hermes-tools-integration")
	// The image carries the seam; the probe runs as the unprivileged user,
	// with the container's own environment.
	result, err := harness.manager.runtime.Options.Deployment.Exec(ctx, harness.manager.active.ID, core.Command{
		Path: "python3", Args: []string{"-c", toolProbe, largeFilePath, fmt.Sprint(largeFileBytes)}, Dir: "/opt/hermes", User: "10000:10000", OutputLimitBytes: maxDockerOutput,
	})
	text := result.Stdout + result.Stderr
	if err != nil || result.ExitCode != 0 {
		t.Fatalf("tool probe: %v (exit %d)\n%s", err, result.ExitCode, text)
	}
	t.Logf("tool probe output:\n%s", text)
	if !strings.Contains(text, "FILE_OPS AriesFileOperations AriesEnvironment") {
		t.Fatalf("file tools did not reach the plugin through the seam:\n%s", text)
	}
	if !strings.Contains(text, "aries-tool-ok") || !strings.Contains(text, "/work") || !strings.Contains(text, `"exit_code": 0`) {
		t.Fatalf("terminal tool did not run in the sandbox workdir:\n%s", text)
	}
	write, read := strings.Index(text, "WRITE"), strings.Index(text, "READ")
	if write < 0 || read < write || strings.Contains(text[write:read], `"error"`) {
		t.Fatalf("write_file failed:\n%s", text)
	}
	if !strings.Contains(text, "2|second line") || strings.Contains(text, "1|first line") {
		t.Fatalf("read_file did not return the requested line:\n%s", text)
	}
	if !strings.Contains(text, `first line\nsecond line`) {
		t.Fatalf("the written bytes are not in the sandbox:\n%s", text)
	}
	// Stock Hermes answers a read of the container root with this message.
	if !strings.Contains(text, "Cannot read '/': not a regular file") {
		t.Fatalf("read_file(/) did not give the stock not-regular error:\n%s", text)
	}
	// Hermes's write_file checks the sandbox copy with sha256sum itself, so
	// True here is its own verification of the write.
	if !strings.Contains(text, fmt.Sprintf("LARGE_WRITE %d True None ", largeFileBytes)) ||
		!strings.Contains(text, fmt.Sprintf("LARGE_READ %d None ", largeFileBytes)) {
		t.Fatalf("the large file did not move through the plugin:\n%s", text)
	}
	var largeSHA string
	for _, line := range strings.Split(text, "\n") {
		if fields := strings.Fields(line); len(fields) == 3 && fields[0] == "LARGE_SHA" && fields[1] == fields[2] {
			largeSHA = fields[1]
		}
	}
	if largeSHA == "" {
		t.Fatalf("the large file read back differs from the written one:\n%s", text)
	}
	// The sandbox copy, checked past the bridge.
	sum, err := harness.sandbox.Exec(ctx, core.Command{Path: "/usr/bin/sha256sum", Args: []string{largeFilePath}})
	if err != nil || sum.ExitCode != 0 || !strings.HasPrefix(sum.Stdout, largeSHA+" ") {
		t.Fatalf("sandbox sha256sum %v (exit %d): %q, want %s", err, sum.ExitCode, sum.Stdout+sum.Stderr, largeSHA)
	}
	// The command path keeps its observable results on the real bridge. The
	// print of a probe result is one line that starts with its name.
	for name, want := range map[string][]string{
		"NO_STDIN": {`"exit_code": 0`},
		// A child that SIGKILL stops gives 128 and 9, with no notice.
		"SIGNAL": {`"exit_code": 137`, `"output": ""`},
		"LIMIT":  {`"exit_code": 255`, "invalid command output"},
		"STDIN":  {"piped through SendInput"},
		// The end event does not wait for a background child.
		"BACKGROUND": {"ENDED", `'returncode': 0`},
	} {
		var line string
		for _, candidate := range strings.Split(text, "\n") {
			if strings.HasPrefix(candidate, name+" ") {
				line = candidate
			}
		}
		for _, part := range want {
			if !strings.Contains(line, part) {
				t.Fatalf("%s result lacks %q:\n%s", name, part, text)
			}
		}
	}

	// Revocation order as the Runner: harness first, then the bridge, which
	// finalizes and collects the audit.
	if err := harness.manager.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if err := harness.bridge.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	log, err := os.ReadFile(harness.endpoint.LogPaths[0])
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, line := range bytes.Split(bytes.TrimSpace(log), []byte("\n")) {
		var record struct {
			OperationClass string `json:"operation_class"`
			Command        string `json:"command"`
			Status         string `json:"status"`
			ToolCallID     string `json:"tool_call_id"`
			Stdin          string `json:"stdin"`
			StdinEncoding  string `json:"stdin_encoding"`
			Files          []struct {
				Path   string `json:"path"`
				Bytes  int64  `json:"bytes"`
				SHA256 string `json:"sha256"`
			} `json:"files"`
		}
		if err := json.Unmarshal(line, &record); err != nil {
			t.Fatalf("decode record: %v\n%s", err, line)
		}
		if record.Status == "rejected" {
			t.Fatalf("the bridge rejected a call: %s", line)
		}
		// Each record is a call of a grant service and names its method.
		switch record.OperationClass {
		case "Start", "ProcessExit", "SendInput", "CloseStdin", "Stat", "ReadFile", "WriteFiles":
		default:
			t.Fatalf("unexpected operation class: %s", line)
		}
		// Only the dispatched read_file runs inside a Hermes tool call, so it
		// alone gives its sandbox calls an id, and all of them share it.
		if record.ToolCallID != "" {
			if record.ToolCallID != probeToolCallID {
				t.Fatalf("a sandbox call has a wrong tool call id: %s", line)
			}
			seen["dispatched "+record.OperationClass] = true
		}
		// A command leaves a Start record and, after its exit, a ProcessExit
		// record. They hold no command text. A SendInput record counts the
		// input and keeps none of it.
		switch {
		case record.OperationClass == "Start", record.OperationClass == "ProcessExit",
			record.OperationClass == "SendInput", record.OperationClass == "CloseStdin":
			if record.Command != "" || record.OperationClass == "SendInput" && (record.Stdin != "" || record.StdinEncoding != "omitted") {
				t.Fatalf("the %s record holds request content: %s", record.OperationClass, line)
			}
			seen[strings.ToLower(record.OperationClass)] = true
		case record.OperationClass == "Stat", record.OperationClass == "ReadFile", record.OperationClass == "WriteFiles":
			seen[record.OperationClass] = true
			// A file call records one entry per file: the path, the byte
			// count and, when it completed, the digest. It records no content.
			if len(record.Files) == 0 {
				t.Fatalf("the %s record holds no files: %s", record.OperationClass, line)
			}
			for _, file := range record.Files {
				if file.Path == "" {
					t.Fatalf("the %s record holds a file without a path: %s", record.OperationClass, line)
				}
				if record.Status == "completed" && record.OperationClass != "Stat" && file.SHA256 == "" {
					t.Fatalf("the completed %s record holds no digest: %s", record.OperationClass, line)
				}
			}
		}
	}
	for _, want := range []string{"start", "processexit", "sendinput", "closestdin", "Stat", "ReadFile", "WriteFiles", "dispatched Stat", "dispatched ReadFile"} {
		if !seen[want] {
			t.Fatalf("no %s record in tool-calls.jsonl:\n%s", want, log)
		}
	}
}

// readDeadlineFixture is the file of the deadline case of a file read: 64 MiB,
// so that the read is in flight when the deadline of 0.1 s ends it. The Go
// test writes it below readDeadlineRoot and passes that directory.
const (
	readDeadlineRoot    = "/work/read-deadline"
	readDeadlineFixture = `mkdir -p ` + readDeadlineRoot + ` && cd ` + readDeadlineRoot + ` &&
yes '0123456789' | head -c $((64 << 20)) > 64-mib.txt`
)

// TestPluginFileReadDeadlineOnDocker is the cancel case of a file read on the
// real bridge. A read that a deadline ends gives the Hermes timeout text.
// The plugin cancels its stream, and the bridge records the call as canceled.
func TestPluginFileReadDeadlineOnDocker(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	harness := startToolsHarness(ctx, t, "hermes-read-deadline-integration")
	if result, err := harness.sandbox.Exec(ctx, core.Command{Path: "/bin/sh", Args: []string{"-ec", readDeadlineFixture}}); err != nil || result.ExitCode != 0 {
		t.Fatalf("read fixture: %v (exit %d)\n%s", err, result.ExitCode, result.Stdout+result.Stderr)
	}
	script, err := os.ReadFile(filepath.Join("testdata", "read_deadline.py"))
	if err != nil {
		t.Fatal(err)
	}
	result, err := harness.manager.runtime.Options.Deployment.Exec(ctx, harness.manager.active.ID, core.Command{
		Path: "python3", Args: []string{"-c", string(script), readDeadlineRoot}, Dir: "/opt/hermes", User: "10000:10000", OutputLimitBytes: maxDockerOutput,
	})
	text := result.Stdout + result.Stderr
	t.Logf("read deadline:\n%s", text)
	if err != nil || result.ExitCode != 0 || !strings.Contains(text, "DEADLINE aries: file read timed out after 0.1s\n") {
		t.Fatalf("read deadline: %v (exit %d)\n%s", err, result.ExitCode, text)
	}
	if err := harness.manager.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if err := harness.bridge.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	log, err := os.ReadFile(harness.endpoint.LogPaths[0])
	if err != nil {
		t.Fatal(err)
	}
	// The read of the deadline case is the one file read of the run.
	var reads []string
	for _, line := range bytes.Split(bytes.TrimSpace(log), []byte("\n")) {
		var record struct {
			OperationClass string `json:"operation_class"`
			Status         string `json:"status"`
		}
		if err := json.Unmarshal(line, &record); err != nil {
			t.Fatalf("decode record: %v\n%s", err, line)
		}
		if record.OperationClass == "ReadFile" {
			reads = append(reads, record.Status)
		}
	}
	if len(reads) != 1 || reads[0] != "canceled" {
		t.Fatalf("ReadFile records %v, want one canceled read:\n%s", reads, log)
	}
}

// TestPluginFileOperationsInThePinnedImage runs the plugin checks, the file
// operations and the command path, inside the ARIES Hermes image against a
// local fake gRPC bridge. Hermes is importable only there, so this is where
// the adapter's unit test lives.
// The binds name package paths: a snap Docker cannot see the host's /tmp.
func TestPluginFileOperationsInThePinnedImage(t *testing.T) {
	requireDockerImage(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	here, err := filepath.Abs(".")
	if err != nil {
		t.Fatal(err)
	}
	script := "cd /opt/hermes && /opt/hermes/.venv/bin/python /t/plugin_check.py"
	status, output := runScriptInImage(ctx, t, preparedImage(t, integrationImage), "", script,
		[]string{"HERMES_WRITE_SAFE_ROOT="},
		[]string{
			filepath.Join(here, "plugin") + ":/plugin:ro",
			filepath.Join(here, "testdata") + ":/t:ro",
		})
	if status != 0 || !strings.Contains(output, "PLUGIN_CHECK_OK") {
		t.Fatalf("plugin check exit %d:\n%s", status, output)
	}
}

// runScriptInImage runs script with sh in a new container of image, without a
// network, as user ("" is the image's user). It returns the exit status and
// the combined output, and confirms the container is gone afterwards.
func runScriptInImage(ctx context.Context, t *testing.T, image, user, script string, env, binds []string) (int64, string) {
	t.Helper()
	api, err := client.New(client.FromEnv)
	if err != nil {
		t.Fatal(err)
	}
	defer api.Close()
	created, err := api.ContainerCreate(ctx, client.ContainerCreateOptions{
		Config: &container.Config{
			Image: image, User: user, Entrypoint: []string{"sh"}, Cmd: []string{"-c", script}, Env: env,
		},
		HostConfig: &container.HostConfig{NetworkMode: "none", Binds: binds},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		cleanup, done := context.WithTimeout(context.Background(), 30*time.Second)
		defer done()
		if _, err := api.ContainerRemove(cleanup, created.ID, client.ContainerRemoveOptions{Force: true, RemoveVolumes: true}); err != nil {
			t.Errorf("remove script container: %v", err)
		}
		if _, err := api.ContainerInspect(cleanup, created.ID, client.ContainerInspectOptions{}); !errdefs.IsNotFound(err) {
			t.Errorf("script container absence not confirmed: %v", err)
		}
	}()
	if _, err := api.ContainerStart(ctx, created.ID, client.ContainerStartOptions{}); err != nil {
		t.Fatal(err)
	}
	wait := api.ContainerWait(ctx, created.ID, client.ContainerWaitOptions{})
	var status int64
	select {
	case result := <-wait.Result:
		status = result.StatusCode
	case err := <-wait.Error:
		t.Fatal(err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	logs, err := api.ContainerLogs(ctx, created.ID, client.ContainerLogsOptions{ShowStdout: true, ShowStderr: true})
	if err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	_, copyErr := stdcopy.StdCopy(&output, &output, logs)
	_ = logs.Close()
	if copyErr != nil {
		t.Fatal(copyErr)
	}
	return status, output.String()
}
