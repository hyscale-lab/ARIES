//go:build integration

package openclaw

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/hyscale-lab/aries/internal/testutil/dockerroute"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	bridgessh "github.com/hyscale-lab/aries/pkg/bridge/ssh"
	"github.com/hyscale-lab/aries/pkg/bridge/ssh/internal/testfixture"
	"github.com/hyscale-lab/aries/pkg/core"
	dockerdeployment "github.com/hyscale-lab/aries/pkg/deployment/docker"
	tasksandbox "github.com/hyscale-lab/aries/pkg/sandbox"
	"github.com/sirupsen/logrus"
	"golang.org/x/crypto/ssh"
)

const bridgeFixtureImage = "docker.io/library/busybox:1.37.0-musl@sha256:222ad6d973c0d198014546a65cd02c5fdedcc172123c5b4c2bf0af636550bd94"

func TestBridgeExecMutatesTheEvaluatorSandbox(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	outputDir := t.TempDir()
	logger := logrus.New()
	if err := dockerdeployment.PullImages(ctx, "", []string{bridgeFixtureImage}); err != nil {
		t.Fatalf("prepare pinned bridge fixture image: %v", err)
	}
	sandboxes, err := tasksandbox.New(tasksandbox.Options{Deployment: integrationDeployment(t), NewEnvironment: dockerroute.Environment(t, "bridge-integration").NewTaskEnvironment, OutputDir: outputDir, Logger: logger})
	if err != nil {
		t.Fatal(err)
	}
	live, err := sandboxes.Start(ctx, core.SandboxRequest{
		RunID: "bridge-integration", TaskID: "same-state",
		Environment: core.Environment{Image: bridgeFixtureImage, Workdir: "/work", MemoryMB: 64},
	})
	if err != nil {
		t.Fatal(err)
	}
	sandbox := live.(*tasksandbox.Sandbox)
	t.Cleanup(func() {
		cleanup, done := context.WithTimeout(context.Background(), 20*time.Second)
		defer done()
		if err := sandboxes.Stop(cleanup, live); err != nil {
			t.Errorf("sandbox cleanup: %v", err)
		}
	})

	bridge := newIntegrationBridge(t, outputDir, logger, live.(*tasksandbox.Sandbox).Connectivity().Placement.AttachmentID)
	endpoint, err := bridge.StartTarget(ctx, sandboxTarget{sandbox})
	if err != nil {
		t.Fatal(err)
	}
	assertWorkspaceAlias(t, ctx, sandbox, "after bridge start")
	client := dialIntegrationBridge(t, endpoint)
	session, err := client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	session.Stdin = strings.NewReader("streamed-input")
	session.Stdout, session.Stderr = &stdout, &stderr
	remote := encodeCanonicalTokens(generatedArgv("cd " + virtualWorkspace + "; cat > " + virtualWorkspace + "/bridge-state; cat " + virtualWorkspace + "/bridge-state; printf tool-stderr >&2; exit 7"))
	err = session.Run(remote)
	_ = client.Close()
	var exitError *ssh.ExitError
	if !errors.As(err, &exitError) || exitError.ExitStatus() != 7 || stdout.String() != "streamed-input" || stderr.String() != "tool-stderr" {
		_ = bridge.Stop(ctx)
		structured, _ := os.ReadFile(endpoint.LogPaths[0])
		raw, _ := os.ReadFile(endpoint.LogPaths[1])
		t.Fatalf("SSH exec = err %v stdout %q stderr %q\nstructured:\n%s\nraw:\n%s", err, stdout.String(), stderr.String(), structured, raw)
	}
	direct, err := sandbox.Exec(ctx, core.Command{Path: "/bin/cat", Args: []string{"/work/bridge-state"}})
	if err != nil || direct.ExitCode != 0 || direct.Stdout != "streamed-input" {
		t.Fatalf("evaluator read = %#v, %v", direct, err)
	}
	if err := bridge.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	assertWorkspaceAlias(t, ctx, sandbox, "after bridge revocation")
	if connection, err := net.DialTimeout("tcp", endpoint.Address, 200*time.Millisecond); err == nil {
		_ = connection.Close()
		t.Fatal("bridge listener still accepts connections after Stop")
	}
	wantLogPaths := []string{
		filepath.Join(outputDir, "tool-calls.jsonl"),
		filepath.Join(outputDir, "ssh_raw.log"),
	}
	if !slices.Equal(endpoint.LogPaths, wantLogPaths) {
		t.Fatalf("log paths = %q, want %q", endpoint.LogPaths, wantLogPaths)
	}
	for _, path := range endpoint.LogPaths {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("retained bridge log %q = %v, %v", path, info, err)
		}
	}
	content, err := os.ReadFile(endpoint.LogPaths[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, evidence := range []string{
		`"run_id":"bridge-integration"`, `"task_id":"same-state"`,
		`"operation_class":"exec"`, `"exit_code":7`, `"status":"completed"`,
		`"stdin":"streamed-input"`, `"stdin_encoding":"utf-8"`,
		`"command":"cd '` + virtualWorkspace + `' && cd ` + virtualWorkspace + `; cat > ` + virtualWorkspace + `/bridge-state; cat ` + virtualWorkspace + `/bridge-state; printf tool-stderr >&2; exit 7"`,
		`"workspace_home":"` + "/tmp" + `"`,
	} {
		if !bytes.Contains(content, []byte(evidence)) {
			t.Fatalf("tool log lacks %s: %s", evidence, content)
		}
	}
	for _, forbidden := range []string{`"stdout":`, `"stderr":`} {
		if bytes.Contains(content, []byte(forbidden)) {
			t.Fatalf("tool log retained command output field %s: %s", forbidden, content)
		}
	}
	rawContent, err := os.ReadFile(endpoint.LogPaths[1])
	if err != nil {
		t.Fatal(err)
	}
	raw := testfixture.DecodeRawAuditRecords(t, rawContent)
	if len(raw) != 1 {
		t.Fatalf("raw record count = %d", len(raw))
	}
	payload := testfixture.UnescapeRawValue(t, raw[0]["payload"])
	if !bytes.Equal(payload, ssh.Marshal(struct{ Command string }{remote})) {
		t.Fatalf("raw payload = %x", payload)
	}
	if string(testfixture.UnescapeRawValue(t, raw[0]["stdin"])) != "streamed-input" {
		t.Fatalf("raw stdin = %#v", raw[0])
	}
	for _, forbidden := range [][]byte{[]byte("stdout="), []byte("stderr=")} {
		if bytes.Contains(rawContent, forbidden) {
			t.Fatalf("raw auxiliary field leakage %q: %s", forbidden, rawContent)
		}
	}
}

func TestBridgeMapsVirtualWorkspaceToContainerRoot(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	outputDir := t.TempDir()
	logger := logrus.New()
	logger.SetOutput(io.Discard)
	if err := dockerdeployment.PullImages(ctx, "", []string{bridgeFixtureImage}); err != nil {
		t.Fatalf("prepare pinned bridge fixture image: %v", err)
	}
	sandboxes, err := tasksandbox.New(tasksandbox.Options{Deployment: integrationDeployment(t), NewEnvironment: dockerroute.Environment(t, "bridge-root-integration").NewTaskEnvironment, OutputDir: outputDir, Logger: logger})
	if err != nil {
		t.Fatal(err)
	}
	live, err := sandboxes.Start(ctx, core.SandboxRequest{
		RunID: "bridge-root-integration", TaskID: "root-state",
		Environment: core.Environment{Image: bridgeFixtureImage, Workdir: "/", MemoryMB: 64},
	})
	if err != nil {
		t.Fatal(err)
	}
	sandbox := live.(*tasksandbox.Sandbox)
	t.Cleanup(func() {
		cleanup, done := context.WithTimeout(context.Background(), 20*time.Second)
		defer done()
		if err := sandboxes.Stop(cleanup, live); err != nil {
			t.Errorf("sandbox cleanup: %v", err)
		}
	})

	bridge := newIntegrationBridge(t, outputDir, logger, live.(*tasksandbox.Sandbox).Connectivity().Placement.AttachmentID)
	endpoint, err := bridge.StartTarget(ctx, sandboxTarget{sandbox})
	if err != nil {
		t.Fatal(err)
	}
	assertWorkspaceAlias(t, ctx, sandbox, "in root-workdir sandbox after bridge start")
	client := dialIntegrationBridge(t, endpoint)
	session, err := client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	remote := encodeCanonicalTokens(generatedArgv("printf root-state >" + virtualWorkspace + "/aries-root-mutation; cat " + virtualWorkspace + "/aries-root-mutation"))
	output, err := session.Output(remote)
	_ = client.Close()
	if err != nil || string(output) != "root-state" {
		t.Fatalf("root virtualized command = %q, %v", output, err)
	}
	if err := bridge.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	assertWorkspaceAlias(t, ctx, sandbox, "in root-workdir sandbox after bridge revocation")
	if connection, err := net.DialTimeout("tcp", endpoint.Address, 200*time.Millisecond); err == nil {
		_ = connection.Close()
		t.Fatal("revoked root-workdir bridge still accepts connections")
	}
	evaluated, err := sandbox.Exec(ctx, core.Command{Path: "/bin/cat", Args: []string{"/aries-root-mutation"}, Dir: "/"})
	if err != nil || evaluated.ExitCode != 0 || evaluated.Stdout != "root-state" {
		t.Fatalf("root evaluator read = %#v, %v", evaluated, err)
	}
	structured, err := os.ReadFile(endpoint.LogPaths[0])
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(structured, []byte(`"workspace_home":"/tmp"`)) || !bytes.Contains(structured, []byte(virtualWorkspace+"/aries-root-mutation")) {
		t.Fatalf("root alias structured evidence = %s", structured)
	}
}

func TestBridgeRunsConcurrentCallsWithoutAConvoy(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	outputDir := t.TempDir()
	logger := logrus.New()
	logger.SetOutput(bytes.NewBuffer(nil))
	if err := dockerdeployment.PullImages(ctx, "", []string{bridgeFixtureImage}); err != nil {
		t.Fatalf("prepare pinned bridge fixture image: %v", err)
	}
	sandboxes, err := tasksandbox.New(tasksandbox.Options{Deployment: integrationDeployment(t), NewEnvironment: dockerroute.Environment(t, "bridge-concurrent").NewTaskEnvironment, OutputDir: outputDir, Logger: logger})
	if err != nil {
		t.Fatal(err)
	}
	live, err := sandboxes.Start(ctx, core.SandboxRequest{
		RunID: "bridge-concurrent", TaskID: "concurrent-calls",
		Environment: core.Environment{Image: bridgeFixtureImage, Workdir: "/work", MemoryMB: 64},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, done := context.WithTimeout(context.Background(), 20*time.Second)
		defer done()
		if err := sandboxes.Stop(cleanup, live); err != nil {
			t.Errorf("sandbox cleanup: %v", err)
		}
	})

	bridge := newIntegrationBridge(t, outputDir, logger, live.(*tasksandbox.Sandbox).Connectivity().Placement.AttachmentID)
	endpoint, err := bridge.StartTarget(ctx, sandboxTarget{live.(*tasksandbox.Sandbox)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, done := context.WithTimeout(context.Background(), 20*time.Second)
		defer done()
		if err := bridge.Stop(cleanup); err != nil {
			t.Errorf("bridge cleanup: %v", err)
		}
	})
	client := dialIntegrationBridge(t, endpoint)
	defer client.Close()

	const calls = 8
	start := make(chan struct{})
	errorsByCall := make(chan error, calls)
	var wait sync.WaitGroup
	started := time.Now()
	for index := range calls {
		wait.Add(1)
		go func() {
			defer wait.Done()
			<-start
			session, sessionErr := client.NewSession()
			if sessionErr != nil {
				errorsByCall <- sessionErr
				return
			}
			defer session.Close()
			path := fmt.Sprintf("/work/file-%02d", index)
			remote := encodeCanonicalTokens([]string{remoteShell, "-c", `sleep 1; if [ -e "$1" ]; then printf "1\n"; else printf "0\n"; fi`, "aries-concurrency", path})
			output, sessionErr := session.Output(remote)
			if sessionErr == nil && string(output) != "0\n" {
				sessionErr = fmt.Errorf("unexpected probe output %q", output)
			}
			errorsByCall <- sessionErr
		}()
	}
	close(start)
	wait.Wait()
	close(errorsByCall)
	for callErr := range errorsByCall {
		if callErr != nil {
			t.Fatal(callErr)
		}
	}
	if elapsed := time.Since(started); elapsed > 3*time.Second {
		t.Fatalf("%d concurrent calls formed a %s convoy", calls, elapsed)
	}

	const activeCalls = 4
	activeSessions := make([]*ssh.Session, 0, activeCalls)
	for index := range activeCalls {
		session, sessionErr := client.NewSession()
		if sessionErr != nil {
			t.Fatal(sessionErr)
		}
		activeSessions = append(activeSessions, session)
		command := fmt.Sprintf("printf ready > /work/active-%d.ready; sleep 60", index)
		if sessionErr := session.Start(encodeCanonicalTokens([]string{remoteShell, "-c", command})); sessionErr != nil {
			t.Fatal(sessionErr)
		}
	}
	sandbox := live.(*tasksandbox.Sandbox)
	ready, err := sandbox.Exec(ctx, core.Command{
		Path: "/bin/sh", Args: []string{"-c", "attempt=0; until test -f /work/active-0.ready && test -f /work/active-1.ready && test -f /work/active-2.ready && test -f /work/active-3.ready; do attempt=$((attempt+1)); [ \"$attempt\" -lt 100 ] || exit 1; sleep 0.02; done"},
	})
	if err != nil || ready.ExitCode != 0 {
		t.Fatalf("concurrent calls did not all start: %#v, %v", ready, err)
	}
	stopping := time.Now()
	if err := bridge.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(stopping); elapsed > 8*time.Second {
		t.Fatalf("bridge revocation waited %s for concurrent calls", elapsed)
	}
	for _, session := range activeSessions {
		_ = session.Close()
	}
	if connection, err := net.DialTimeout("tcp", endpoint.Address, 200*time.Millisecond); err == nil {
		_ = connection.Close()
		t.Fatal("bridge listener still accepts connections after Stop")
	}
	postRevocation, err := sandbox.Exec(ctx, core.Command{
		Path: "/bin/sh", Args: []string{"-c", "printf evaluator > /work/after-bridge"},
	})
	if err != nil || postRevocation.ExitCode != 0 {
		t.Fatalf("sandbox was not usable for evaluation after revocation: %#v, %v", postRevocation, err)
	}
	structured := readIntegrationJSONL(t, endpoint.LogPaths[0])
	rawContent, err := os.ReadFile(endpoint.LogPaths[1])
	if err != nil {
		t.Fatal(err)
	}
	raw := testfixture.DecodeRawAuditRecords(t, rawContent)
	if len(structured) != len(raw) || len(raw) < calls+activeCalls {
		t.Fatalf("correlated audit counts = %d/%d", len(structured), len(raw))
	}
	commands := make(map[string]struct{}, len(raw))
	for index := range raw {
		wantSequence := index + 1
		if structured[index]["sequence"] != float64(wantSequence) || raw[index]["sequence"] != fmt.Sprint(wantSequence) {
			t.Fatalf("sequence %d = %#v/%#v", index, structured[index]["sequence"], raw[index]["sequence"])
		}
		payload := testfixture.UnescapeRawValue(t, raw[index]["payload"])
		var decoded struct{ Command string }
		if err := ssh.Unmarshal(payload, &decoded); err != nil {
			t.Fatalf("decode raw payload %d: %v", index, err)
		}
		commands[decoded.Command] = struct{}{}
	}
	if len(commands) < calls+activeCalls {
		t.Fatalf("raw audit lost unique concurrent commands: %d", len(commands))
	}
}

func assertWorkspaceAlias(t *testing.T, ctx context.Context, sandbox *tasksandbox.Sandbox, stage string) {
	t.Helper()
	result, err := sandbox.Exec(ctx, core.Command{
		Path: remoteShell,
		Args: []string{"-c", `test -L "$1" && test "$(readlink "$1")" = "$(cd "$2" && pwd -P)"`, "aries-workspace-alias", virtualWorkspace, sandbox.Workdir()},
		Dir:  sandbox.Workdir(),
	})
	if err != nil || result.ExitCode != 0 {
		t.Fatalf("workspace alias unavailable %s: %#v, %v", stage, result, err)
	}
}

func readIntegrationJSONL(t *testing.T, path string) []map[string]any {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var records []map[string]any
	for _, line := range bytes.Split(bytes.TrimSpace(content), []byte{'\n'}) {
		var record map[string]any
		if err := json.Unmarshal(line, &record); err != nil {
			t.Fatalf("decode %q: %v", path, err)
		}
		records = append(records, record)
	}
	return records
}

func newIntegrationBridge(t *testing.T, outputDir string, logger *logrus.Logger, network string) *Server {
	t.Helper()
	dialect := &Dialect{}
	fixture := testfixture.New(t, bridgessh.Options{Dialect: dialect, OutputDir: outputDir, Logger: logger, ResolveListen: func(ctx context.Context) (core.BridgeListen, error) { return dockerroute.Listen(ctx, network) }})
	return &Server{manager: fixture.Manager, dialect: dialect}
}

func dialIntegrationBridge(t *testing.T, endpoint core.ToolEndpoint) *ssh.Client {
	t.Helper()
	client, err := ssh.Dial("tcp", endpoint.Address, &ssh.ClientConfig{
		User:            endpoint.Username,
		HostKeyCallback: ssh.InsecureIgnoreHostKey(), HostKeyAlgorithms: []string{ssh.KeyAlgoED25519}, Timeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func integrationDeployment(t *testing.T) *dockerdeployment.Manager {
	t.Helper()
	deployment, err := dockerdeployment.New(dockerdeployment.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = deployment.Close() })
	return deployment
}

func TestBridgePreservesShellDataAndNativeCwdAsNonRoot(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	outputDir := t.TempDir()
	logger := logrus.New()
	logger.SetOutput(io.Discard)
	if err := dockerdeployment.PullImages(ctx, "", []string{bridgeFixtureImage}); err != nil {
		t.Fatal(err)
	}
	sandboxes, err := tasksandbox.New(tasksandbox.Options{Deployment: integrationDeployment(t), NewEnvironment: dockerroute.Environment(t, "bridge-paths").NewTaskEnvironment, OutputDir: outputDir, Logger: logger})
	if err != nil {
		t.Fatal(err)
	}
	live, err := sandboxes.Start(ctx, core.SandboxRequest{RunID: "bridge-paths", TaskID: "shell-data", Environment: core.Environment{Image: bridgeFixtureImage, Workdir: "/work", ExecUser: "1000:1000", MemoryMB: 64}})
	if err != nil {
		t.Fatal(err)
	}
	sandbox := live.(*tasksandbox.Sandbox)
	t.Cleanup(func() {
		cleanup, done := context.WithTimeout(context.Background(), 20*time.Second)
		defer done()
		if err := sandboxes.Stop(cleanup, live); err != nil {
			t.Errorf("sandbox cleanup: %v", err)
		}
	})
	setup, err := sandbox.Exec(ctx, core.Command{Path: remoteShell, Args: []string{"-c", "mkdir /work/subdir && chmod 777 /work /work/subdir && ln -s /work/subdir /work/symlink"}, User: "0:0"})
	if err != nil || setup.ExitCode != 0 {
		t.Fatalf("fixture setup: %#v %v", setup, err)
	}
	bridge := newIntegrationBridge(t, outputDir, logger, sandbox.Connectivity().Placement.AttachmentID)
	endpoint, err := bridge.StartTarget(ctx, sandboxTarget{sandbox})
	if err != nil {
		t.Fatal(err)
	}
	client := dialIntegrationBridge(t, endpoint)
	defer client.Close()
	run := func(argv []string) (string, error) {
		session, err := client.NewSession()
		if err != nil {
			return "", err
		}
		defer session.Close()
		output, err := session.Output(encodeCanonicalTokens(argv))
		return string(output), err
	}
	for attempt := 0; attempt < 2; attempt++ {
		output, err := run([]string{remoteShell, "-c", runtimeProbeScript, runtimeProbeSentinel, virtualRuntimeRoot})
		if err != nil || output != "1\n" {
			t.Fatalf("runtime probe: %q %v", output, err)
		}
	}
	literal := virtualWorkspace + "suffix " + virtualRuntimeRoot
	body := "test \"$(id -u)\" = 1000 && test \"$HOME\" = /tmp && test \"$EXTRA\" = preserved && " +
		"cat > literal <<'EOF'\n" + literal + "\nEOF\n" +
		"test \"$(cat literal)\" = '" + literal + "' && " +
		"base='" + virtualRuntimeRoot + "'; printf virtual > \"$base/workspace/absolute\" && " +
		"printf real > /work/real && cat /work/absolute /work/real && pwd -P"
	argv := generatedArgv(body)
	argv = append(argv[:4], append([]string{"EXTRA=preserved"}, argv[4:]...)...)
	output, err := run(argv)
	if err != nil || output != "virtualreal/work\n" {
		t.Fatalf("literal/absolute execution: %q %v", output, err)
	}
	for _, tc := range []struct {
		suffix string
		valid  bool
	}{{"", true}, {"/subdir", true}, {"/missing", false}, {"/symlink", false}} {
		cwd, err := run([]string{remoteShell, "-c", workdirValidationScript, workdirValidationLabel, virtualWorkspace + tc.suffix, virtualWorkspace})
		if (err == nil) != tc.valid {
			t.Fatalf("cwd %q: %q %v", tc.suffix, cwd, err)
		}
		if !tc.valid {
			continue
		}
		cwd = strings.TrimSuffix(cwd, "\n")
		output, err := run([]string{remoteEnv, "HOME=/tmp/custom-home", "OPENCLAW_SHELL=exec", remoteShell, "-c", "cd '" + cwd + "' && printf '%s\\n' \"$HOME\" && pwd -P"})
		if err != nil || output != "/tmp/custom-home\n/work"+tc.suffix+"\n" {
			t.Fatalf("subdir execution: %q %v", output, err)
		}
	}
	if err := bridge.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	assertWorkspaceAlias(t, ctx, sandbox, "after non-root execution and revocation")
	// The candidate keeps its own files, and the one entry the bridge adds to
	// them goes with revocation, before the runner evaluates anything: what a
	// benchmark captures is the working directory the task image left. The
	// alias outlives revocation, and nothing of the skills copy was ever in
	// the task's files.
	verify := `test "$(cat "$1/literal")" = "$2" && test ! -e /work/.openclaw && test ! -L /work/.openclaw && test ! -e /work/sandbox-skills`
	after, err := sandbox.Exec(ctx, core.Command{Path: remoteShell, Args: []string{"-c", verify, "verify-candidate", virtualWorkspace, literal}})
	if err != nil || after.ExitCode != 0 {
		t.Fatalf("candidate after revocation: %#v %v", after, err)
	}
}

// TestBridgeCopiesNativeSkillsOutsideTheTaskFiles drives OpenClaw's own
// skills clear and upload through the bridge, byte for byte as OpenClaw
// sends them, and checks what the agent then finds in a non-root sandbox:
// the skill body at the location OpenClaw lists, no write permission on
// it, and the task's own files holding nothing but the link to the copy.
func TestBridgeCopiesNativeSkillsOutsideTheTaskFiles(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	outputDir := t.TempDir()
	logger := logrus.New()
	logger.SetOutput(io.Discard)
	if err := dockerdeployment.PullImages(ctx, "", []string{bridgeFixtureImage}); err != nil {
		t.Fatalf("prepare pinned bridge fixture image: %v", err)
	}
	sandboxes, err := tasksandbox.New(tasksandbox.Options{Deployment: integrationDeployment(t), NewEnvironment: dockerroute.Environment(t, "bridge-skills").NewTaskEnvironment, OutputDir: outputDir, Logger: logger})
	if err != nil {
		t.Fatal(err)
	}
	live, err := sandboxes.Start(ctx, core.SandboxRequest{RunID: "bridge-skills", TaskID: "skills-copy", Environment: core.Environment{Image: bridgeFixtureImage, Workdir: "/work", ExecUser: "1000:1000", MemoryMB: 64}})
	if err != nil {
		t.Fatal(err)
	}
	sandbox := live.(*tasksandbox.Sandbox)
	t.Cleanup(func() {
		cleanup, done := context.WithTimeout(context.Background(), 20*time.Second)
		defer done()
		if err := sandboxes.Stop(cleanup, live); err != nil {
			t.Errorf("sandbox cleanup: %v", err)
		}
	})
	setup, err := sandbox.Exec(ctx, core.Command{Path: remoteShell, Args: []string{"-c", "printf task-content > /work/task-file && chmod 777 /work"}, User: "0:0"})
	if err != nil || setup.ExitCode != 0 {
		t.Fatalf("fixture setup: %#v %v", setup, err)
	}
	bridge := newIntegrationBridge(t, outputDir, logger, sandbox.Connectivity().Placement.AttachmentID)
	endpoint, err := bridge.StartTarget(ctx, sandboxTarget{sandbox})
	if err != nil {
		t.Fatal(err)
	}
	client := dialIntegrationBridge(t, endpoint)
	defer client.Close()
	run := func(remote string, stdin []byte) (string, error) {
		session, err := client.NewSession()
		if err != nil {
			return "", err
		}
		defer session.Close()
		if stdin != nil {
			session.Stdin = bytes.NewReader(stdin)
		}
		output, err := session.CombinedOutput(remote)
		return string(output), err
	}
	const phrase = "ARIES-SKILL-PHRASE-6Q2V-TANGERINE"
	archive := skillArchive(t, phrase)
	if output, err := run(encodeCanonicalTokens(nativeSkillsArgv(false)), nil); err != nil {
		t.Fatalf("native skills clear = %q, %v", output, err)
	}
	if output, err := run(encodeCanonicalTokens(nativeSkillsArgv(true)), archive); err != nil {
		t.Fatalf("native skills upload = %q, %v", output, err)
	}
	listed := virtualSkillsWorkspace + "/skills/probe/SKILL.md"
	body, err := run(encodeCanonicalTokens(generatedArgv("cat '"+listed+"'")), nil)
	if err != nil || !strings.Contains(body, phrase) {
		t.Fatalf("agent read of the listed skill = %q, %v", body, err)
	}
	if output, err := run(encodeCanonicalTokens(generatedArgv("printf edited > '"+listed+"'")), nil); err == nil {
		t.Fatalf("agent changed the read-only copy: %q", output)
	}
	// The archive's entries carry the sandbox user's own UID, and tar run by
	// the superuser keeps each entry's owner: without the copy's own chown
	// the agent would own the skill and could make it writable again.
	owner, err := run(encodeCanonicalTokens(generatedArgv("stat -c %u:%g '"+listed+"'")), nil)
	if err != nil || strings.TrimSpace(owner) != "0:0" {
		t.Fatalf("owner of the copied skill = %q, %v", owner, err)
	}
	if output, err := run(encodeCanonicalTokens(generatedArgv("chmod u+w '"+listed+"' && printf edited > '"+listed+"'")), nil); err == nil {
		t.Fatalf("agent took write permission back: %q", output)
	}
	state, err := run(encodeCanonicalTokens(generatedArgv("cat task-file && ls -A . && readlink .openclaw")), nil)
	if err != nil || !strings.Contains(state, "task-content") || !strings.Contains(state, skillsHomeDirectory) {
		t.Fatalf("task files after the copy = %q, %v", state, err)
	}
	for _, unwanted := range []string{"sandbox-skills", "SKILL.md"} {
		if strings.Contains(state, unwanted) {
			t.Fatalf("the copy reached the task's own files: %q", state)
		}
	}
	if err := bridge.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	gone := `test "$(cat /work/task-file)" = "task-content" && test ! -e /work/.openclaw && test ! -L /work/.openclaw`
	after, err := sandbox.Exec(ctx, core.Command{Path: remoteShell, Args: []string{"-c", gone, "verify-candidate"}})
	if err != nil || after.ExitCode != 0 {
		t.Fatalf("task files after revocation: %#v %v", after, err)
	}
	uploads := 0
	for _, record := range readIntegrationJSONL(t, endpoint.LogPaths[0]) {
		if record["operation_class"] != "workspace_upload" {
			continue
		}
		uploads++
		if record["exit_code"] != float64(0) || record["stdin_bytes"] != float64(len(archive)) {
			t.Fatalf("upload evidence = %#v", record)
		}
	}
	if uploads != 1 {
		t.Fatalf("upload records = %d, want one", uploads)
	}
}

// sandboxTarget passes a task sandbox to an SSH bridge, which never uses file
// operations.
type sandboxTarget struct{ *tasksandbox.Sandbox }

func (sandboxTarget) StatFile(context.Context, string) (fs.FileInfo, error) {
	return nil, errors.ErrUnsupported
}
func (sandboxTarget) OpenFile(context.Context, string) (io.ReadCloser, fs.FileInfo, error) {
	return nil, nil, errors.ErrUnsupported
}
func (sandboxTarget) WriteFile(context.Context, string, io.Reader, int64) (bool, error) {
	return false, errors.ErrUnsupported
}
