package toolathlon

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hyscale-lab/aries/pkg/core"
)

// flowSandbox is a scripted sandbox that models just enough container state
// for the adapter's lifecycle: the task directory's direct children, the
// adapter's private files, and which services have been started. It records
// every command so tests can assert ordering.
type flowSandbox struct {
	t                *testing.T
	taskName         string
	needsApplication bool

	commands []core.Command
	events   []string
	uploads  map[string]string // container path -> host source
	uploaded map[string][]byte // container path -> content when uploaded
	files    map[string]bool   // private and grader files that exist
	taskDir  map[string]byte   // task directory children -> kind
	stash    []dirEntry        // what the last `tar -cf` archived

	forwarderStarted bool
	gatewayStarted   bool
	projectInstalled bool
	healthFailures   int
	preprocessExit   int
	evalResult       string

	// runtimeManifest is what the runtime inventory reports; a test changes
	// it between preparation and evaluation to model a tampered runtime.
	runtimeManifest string
	// evaluatorTampered models the agent having rewritten the evaluator's
	// code: true until the pinned project tree is extracted over it again.
	evaluatorTampered bool
	// projectMembers are the members of the last project archive extracted.
	projectMembers []string
	// bundleServers are what the scripted preprocess writes into the
	// bundle as needed_mcp_servers.
	bundleServers []string
	// credentialsMembers are the members of the last credentials archive
	// extracted; credentialsInstalled says one has been since the last
	// project extraction.
	credentialsMembers   []string
	credentialsInstalled bool
	// credentialsTokenFile is the token file of the last credentials archive.
	credentialsTokenFile []byte
	// leak is a value the scripted preprocess, evaluator, gateway, bundle and
	// result repeat, as Toolathlon's servers repeat the tokens they use.
	leak string
}

func newFlowSandbox(t *testing.T, taskName string, needsApplication bool) *flowSandbox {
	return &flowSandbox{
		t: t, taskName: taskName, needsApplication: needsApplication,
		uploads: map[string]string{}, uploaded: map[string][]byte{}, files: map[string]bool{}, taskDir: map[string]byte{},
		evalResult:      `{"pass": true, "details": "All evaluation checks passed"}`,
		runtimeManifest: pristineRuntimeManifest,
		bundleServers:   []string{"canvas", "memory"},
	}
}

// pristineRuntimeManifest is the inventory of a runtime nobody touched: two
// files, one symlink, one top-level project file.
const pristineRuntimeManifest = "" +
	"1111111111111111111111111111111111111111111111111111111111111111  .venv/lib/python3.12/site-packages/json_repair/__init__.py\n" +
	"2222222222222222222222222222222222222222222222222222222222222222  /root/.local/bin/uv\n" +
	"link .venv/bin/python -> /root/.local/share/uv/python/cpython-3.12.11-linux-x86_64-gnu/bin/python3.12\n" +
	"3333333333333333333333333333333333333333333333333333333333333333  ./main.py\n"

func (s *flowSandbox) taskPath() string { return taskDirectoryPath(s.taskName) }

func (s *flowSandbox) exists(p string) bool {
	if s.files[p] {
		return true
	}
	if p == s.taskPath() {
		return len(s.taskDir) != 0
	}
	if rest, ok := strings.CutPrefix(p, s.taskPath()+"/"); ok {
		_, present := s.taskDir[rest]
		return present
	}
	return false
}

func (s *flowSandbox) remove(p string) {
	delete(s.files, p)
	if p == s.taskPath() {
		s.taskDir = map[string]byte{}
	}
	if rest, ok := strings.CutPrefix(p, s.taskPath()+"/"); ok {
		delete(s.taskDir, rest)
	}
	if p == privateRoot {
		for file := range s.files {
			if strings.HasPrefix(file, privateRoot+"/") {
				delete(s.files, file)
			}
		}
	}
}

func (s *flowSandbox) Exec(_ context.Context, command core.Command) (core.CommandResult, error) {
	s.commands = append(s.commands, command)
	args := command.Args
	switch command.Path {
	case "/bin/rm":
		for _, p := range args[2:] {
			s.remove(p)
		}
		s.events = append(s.events, "rm")
		return core.CommandResult{}, nil
	case "/bin/mkdir":
		return core.CommandResult{}, nil
	case "/bin/sh":
		switch args[2] {
		case "aries-toolathlon-absence":
			for _, p := range args[3:] {
				if s.exists(p) {
					return core.CommandResult{ExitCode: 1}, nil
				}
			}
			return core.CommandResult{}, nil
		case "aries-toolathlon-portfwd":
			s.events = append(s.events, "forwarder")
			s.forwarderStarted = true
			s.files[forwarderReadyPath] = true
			return core.CommandResult{}, nil
		case "aries-toolathlon-portfwd-ready":
			if s.files[forwarderReadyPath] {
				return core.CommandResult{}, nil
			}
			return core.CommandResult{ExitCode: 1}, nil
		case "aries-toolathlon-gateway":
			if !s.files[bundleContainerPath] {
				s.t.Error("gateway started without the bundle in place")
			}
			if args[4] != "10086" {
				s.t.Errorf("gateway port argument = %q", args[4])
			}
			s.events = append(s.events, "gateway")
			s.gatewayStarted = true
			s.files[gatewayLogPath] = true
			return core.CommandResult{}, nil
		case "aries-toolathlon-gateway-health":
			if s.healthFailures > 0 {
				s.healthFailures--
				return core.CommandResult{ExitCode: 7}, nil
			}
			if !s.gatewayStarted {
				return core.CommandResult{ExitCode: 7}, nil
			}
			return core.CommandResult{}, nil
		case "aries-toolathlon-uv":
			return s.execUV(command, args[3:])
		case "aries-toolathlon-calendar":
			if !s.credentialsInstalled || s.gatewayStarted {
				s.t.Error("Calendar credentials must be staged after the overlay and before the gateway")
			}
			s.events = append(s.events, "calendar")
			return core.CommandResult{}, nil
		case "aries-toolathlon-runtime":
			if args[3] != workspaceRoot || args[4] != runtimeManifestContainerPath {
				s.t.Errorf("runtime inventory arguments = %v", args[3:])
			}
			if !bytes.Contains(command.Stdin, []byte("POSIX_FADV_DONTNEED")) {
				s.t.Error("runtime inventory ran without the program on stdin")
			}
			s.files[runtimeManifestContainerPath] = true
			s.events = append(s.events, "manifest")
			return core.CommandResult{Stdout: "digest\n"}, nil
		}
	case tarPath:
		switch args[2] {
		case "-xf":
			archive := args[3]
			if !s.files[archive] {
				return core.CommandResult{ExitCode: 2, Stderr: "no such archive"}, nil
			}
			if archive == archiveContainerPath && args[1] == workspaceRoot {
				members, err := archiveMemberNames(s.uploads[archive])
				if err != nil {
					s.t.Fatal(err)
				}
				for _, member := range members {
					if rest, ok := strings.CutPrefix(member, "tasks/"+taskPool+"/"+s.taskName+"/"); ok && rest != "" {
						name, _, _ := strings.Cut(rest, "/")
						kind := byte('f')
						if strings.Contains(rest, "/") {
							kind = 'd'
						}
						s.taskDir[name] = kind
					}
				}
				s.projectInstalled = true
				s.evaluatorTampered = false
				s.projectMembers = members
				s.credentialsInstalled = false
				s.events = append(s.events, "project")
				return core.CommandResult{}, nil
			}
			if archive == credentialsArchiveContainerPath && args[1] == workspaceRoot {
				members, err := archiveMemberNames(s.uploads[archive])
				if err != nil {
					s.t.Fatal(err)
				}
				if !s.projectInstalled {
					s.t.Error("credentials overlaid before the project tree")
				}
				s.credentialsMembers = members
				s.credentialsTokenFile = tarMember(s.t, s.uploads[archive], credentialsConfigsDir+"/"+credentialsFileName)
				s.credentialsInstalled = true
				s.events = append(s.events, "credentials")
				return core.CommandResult{}, nil
			}
			if archive == stashContainerPath && args[1] == s.taskPath() {
				for _, entry := range s.stash {
					s.taskDir[entry.name] = entry.kind
				}
				s.events = append(s.events, "restore")
				return core.CommandResult{}, nil
			}
		case "-cf":
			s.stash = nil
			for _, name := range args[5:] {
				kind, ok := s.taskDir[name]
				if !ok {
					return core.CommandResult{ExitCode: 2, Stderr: "tar: " + name + ": Cannot stat"}, nil
				}
				s.stash = append(s.stash, dirEntry{kind: kind, name: name})
			}
			s.files[args[3]] = true
			s.events = append(s.events, "stash")
			return core.CommandResult{}, nil
		}
	case findPath:
		names := make([]string, 0, len(s.taskDir))
		for name := range s.taskDir {
			names = append(names, name)
		}
		slices.Sort(names)
		var listing strings.Builder
		for _, name := range names {
			fmt.Fprintf(&listing, "%c\t%s\n", s.taskDir[name], name)
		}
		return core.CommandResult{Stdout: listing.String()}, nil
	}
	return core.CommandResult{}, fmt.Errorf("unscripted command %q %v", command.Path, command.Args)
}

// execUV scripts `uv run python -m <module> ...`, the two Toolathlon phases.
func (s *flowSandbox) execUV(command core.Command, args []string) (core.CommandResult, error) {
	module := args[3]
	if command.Dir != workspaceRoot {
		s.t.Errorf("%s ran in %q, want %q", module, command.Dir, workspaceRoot)
	}
	switch module {
	case "scripts.decoupled.container_preprocess":
		if !s.projectInstalled {
			s.t.Error("preprocess ran before the project was installed")
		}
		if s.needsApplication && !s.forwarderStarted {
			s.t.Error("preprocess ran before the loopback forwarder")
		}
		if command.Env["TOOLATHLON_OPENAI_BASE_URL"] == "" {
			s.t.Error("preprocess ran without the placeholder model URL")
		}
		s.events = append(s.events, "preprocess")
		if s.preprocessExit != 0 {
			return core.CommandResult{ExitCode: s.preprocessExit, Stdout: "boom"}, nil
		}
		s.files[bundleContainerPath] = true
		return core.CommandResult{Stdout: "Preprocess done." + s.leak}, nil
	case "scripts.decoupled.container_eval":
		if _, ok := s.taskDir["evaluation"]; !ok {
			s.t.Error("evaluator ran without the grader restored")
		}
		if s.evaluatorTampered {
			s.t.Error("evaluator ran with the agent's rewrite of its code still in place")
		}
		if command.Env["PYTHONPYCACHEPREFIX"] != pycachePrefixPath || command.Env["PYTHONNOUSERSITE"] != "1" {
			s.t.Errorf("evaluator env = %v, want a private bytecode prefix and no user site", command.Env)
		}
		if !s.files[trajectoryPath] || !s.files[bundleContainerPath] {
			s.t.Error("evaluator ran without the trajectory stub and bundle")
		}
		if !s.gatewayStarted || (s.needsApplication && !s.forwarderStarted) {
			s.t.Error("evaluator ran without the services still up")
		}
		s.events = append(s.events, "evaluate")
		delete(s.files, bundleContainerPath)
		s.files[evalResultPath] = true
		var parsed evalResult
		_ = json.Unmarshal([]byte(s.evalResult), &parsed)
		if parsed.Pass != nil && *parsed.Pass {
			return core.CommandResult{Stdout: "Pass: True" + s.leak}, nil
		}
		return core.CommandResult{ExitCode: 1, Stdout: "Pass: False"}, nil
	}
	return core.CommandResult{}, fmt.Errorf("unscripted uv invocation %v", args)
}

func (s *flowSandbox) Upload(_ context.Context, source, destination string) error {
	if _, err := os.Stat(source); err != nil {
		return err
	}
	s.uploads[destination] = source
	content, err := os.ReadFile(source)
	if err != nil {
		return err
	}
	s.uploaded[destination] = content
	s.files[destination] = true
	s.events = append(s.events, "upload:"+path.Base(destination))
	return nil
}

func (s *flowSandbox) Connectivity() core.HarnessConnectivity {
	return core.HarnessConnectivity{Placement: core.RuntimePlacement{AttachmentID: "test-network"}}
}

func (s *flowSandbox) Download(_ context.Context, source, destination string) error {
	if !s.files[source] {
		return errors.New("no such file: " + source)
	}
	if err := os.MkdirAll(filepath.Dir(destination), 0o700); err != nil {
		return err
	}
	switch source {
	case bundleContainerPath:
		servers, _ := json.Marshal(s.bundleServers)
		bundle := fmt.Sprintf(`{"schema_version": 2, "task_dir": "%s/%s", "needed_mcp_servers": %s,
			"container_paths": {"task_root": %q, "agent_workspace": %q, "log_file": %q},
			"resolved_task_config": {"task_dir": "%s/%s"}, "note": %q}`, taskPool, s.taskName, servers, taskRootPath, agentWorkspacePath, trajectoryPath, taskPool, s.taskName, s.leak)
		return os.WriteFile(destination, []byte(bundle), 0o600)
	case stashContainerPath:
		file, err := os.Create(destination)
		if err != nil {
			return err
		}
		writer := tar.NewWriter(file)
		for _, entry := range s.stash {
			if entry.kind == 'd' {
				if err := writer.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: entry.name + "/", Mode: 0o755}); err != nil {
					return err
				}
				continue
			}
			if err := writer.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: entry.name, Mode: 0o644, Size: 0}); err != nil {
				return err
			}
		}
		if err := writer.Close(); err != nil {
			return err
		}
		return file.Close()
	case gatewayLogPath:
		return os.WriteFile(destination, []byte("[gateway] exposed tools: []\n"+s.leak), 0o600)
	case runtimeManifestContainerPath:
		return os.WriteFile(destination, []byte(s.runtimeManifest), 0o600)
	case evalResultPath:
		return os.WriteFile(destination, []byte(s.evalResult), 0o600)
	}
	return errors.New("unscripted download: " + source)
}

func preparedBenchmark(t *testing.T, sandbox *flowSandbox) (*Benchmark, core.Task) {
	t.Helper()
	root := writeFixture(t)
	options := baseOptions(t, root)
	options.TaskIDs = []string{sandbox.taskName}
	benchmark, err := New(options)
	if err != nil {
		t.Fatal(err)
	}
	tasks, err := benchmark.Tasks(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return benchmark, tasks[0]
}

func TestPrepareSandboxRunsTheDecoupledStepsInOrder(t *testing.T) {
	sandbox := newFlowSandbox(t, "canvas-list-test", true)
	sandbox.healthFailures = 2
	gatewayReadyDelay, forwarderReadyDelay = 0, 0
	benchmark, task := preparedBenchmark(t, sandbox)

	if err := benchmark.PrepareSandbox(context.Background(), task, sandbox); err != nil {
		t.Fatal(err)
	}

	want := []string{"rm", "upload:project.tar", "project", "rm", "upload:portfwd.py", "forwarder", "preprocess", "stash", "rm", "gateway", "rm", "manifest", "rm"}
	if !slices.Equal(sandbox.events, want) {
		t.Fatalf("events = %v\nwant     %v", sandbox.events, want)
	}
	details := benchmark.details[task.ID]
	if !slices.Equal(details.stashed, []string{"evaluation", "groundtruth_workspace", "preprocess", "README.md"}) {
		t.Fatalf("stashed = %v", details.stashed)
	}
	for _, name := range details.stashed {
		if _, present := sandbox.taskDir[name]; present {
			t.Fatalf("%q still present in the task directory after stash", name)
		}
	}
	for _, name := range []string{"docs", "initial_workspace", "task_config.json", "token_key_session.py"} {
		if _, present := sandbox.taskDir[name]; !present {
			t.Fatalf("%q was removed although it is not protected", name)
		}
	}
	if sandbox.files[bundleContainerPath] {
		t.Fatal("the container bundle survived preparation")
	}
	hostDir := filepath.Join(benchmark.outputDir, task.ID, "toolathlon")
	for _, name := range []string{"task_bundle.json", "artifact-stash.tar", "preprocess.log", runtimeManifestHostName} {
		if _, err := os.Stat(filepath.Join(hostDir, name)); err != nil {
			t.Fatalf("host artifact %s: %v", name, err)
		}
	}
	if sandbox.files[runtimeManifestContainerPath] {
		t.Fatal("the runtime inventory was left in the sandbox")
	}
	if _, err := os.Stat(filepath.Join(hostDir, "project.tar")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the project archive was left on the host")
	}
	if _, err := archiveMemberNames(sandbox.uploads[archiveContainerPath]); err == nil {
		t.Fatal("the uploaded project archive should have been deleted after upload")
	}
}

func TestPrepareSandboxSkipsTheForwarderForLocalOnlyTasks(t *testing.T) {
	sandbox := newFlowSandbox(t, "excel-only", false)
	gatewayReadyDelay, forwarderReadyDelay = 0, 0
	benchmark, task := preparedBenchmark(t, sandbox)
	if err := benchmark.PrepareSandbox(context.Background(), task, sandbox); err == nil || !strings.Contains(err.Error(), "needed_mcp_servers") {
		// The scripted bundle always names canvas and memory, so a local-only
		// task must be caught by the bundle check, after the forwarder was
		// correctly skipped.
		t.Fatalf("err = %v", err)
	}
	if slices.Contains(sandbox.events, "forwarder") {
		t.Fatal("forwarder started for a task with no application server")
	}
}

func TestPrepareSandboxFailsClosedOnPreprocessFailure(t *testing.T) {
	sandbox := newFlowSandbox(t, "canvas-list-test", true)
	sandbox.preprocessExit = 3
	gatewayReadyDelay, forwarderReadyDelay = 0, 0
	benchmark, task := preparedBenchmark(t, sandbox)
	err := benchmark.PrepareSandbox(context.Background(), task, sandbox)
	if err == nil || !strings.Contains(err.Error(), "exit code 3") {
		t.Fatalf("err = %v", err)
	}
	if slices.Contains(sandbox.events, "gateway") || slices.Contains(sandbox.events, "stash") {
		t.Fatalf("events after a failed preprocess = %v", sandbox.events)
	}
	log, readErr := os.ReadFile(filepath.Join(benchmark.outputDir, task.ID, "toolathlon", "preprocess.log"))
	if readErr != nil || !strings.Contains(string(log), "boom") {
		t.Fatalf("preprocess log = %q, %v", log, readErr)
	}
}

func TestPrepareSandboxFailsWhenTheGatewayNeverAnswers(t *testing.T) {
	sandbox := newFlowSandbox(t, "canvas-list-test", true)
	sandbox.healthFailures = 1000
	gatewayReadyDelay, forwarderReadyDelay = 0, 0
	gatewayReadyAttempts = 3
	t.Cleanup(func() { gatewayReadyAttempts = 120 })
	benchmark, task := preparedBenchmark(t, sandbox)
	if err := benchmark.PrepareSandbox(context.Background(), task, sandbox); err == nil || !strings.Contains(err.Error(), "did not become ready") {
		t.Fatalf("err = %v", err)
	}
}

func TestEvaluateRestoresTheGraderAndScoresTheResult(t *testing.T) {
	for name, testCase := range map[string]struct {
		result    string
		wantScore float64
		wantErr   string
	}{
		"pass": {result: `{"pass": true, "details": "ok"}`, wantScore: 1},
		"fail": {result: `{"pass": false, "failure": "[FILE_MISSING] a.csv"}`, wantScore: 0},
		"null": {result: `{"pass": null, "details": "Task status: failed"}`, wantErr: "did not grade"},
	} {
		t.Run(name, func(t *testing.T) {
			sandbox := newFlowSandbox(t, "canvas-list-test", true)
			sandbox.evalResult = testCase.result
			gatewayReadyDelay, forwarderReadyDelay = 0, 0
			benchmark, task := preparedBenchmark(t, sandbox)
			if err := benchmark.PrepareSandbox(context.Background(), task, sandbox); err != nil {
				t.Fatal(err)
			}
			// The agent planted a fake grader and a fake verdict.
			sandbox.taskDir["evaluation"] = 'd'
			sandbox.taskDir["readme.MD"] = 'f'
			sandbox.files[evalResultPath] = true
			sandbox.files[trajectoryPath] = true
			sandbox.events = nil

			evaluation, err := benchmark.Evaluate(context.Background(), task, sandbox, nil, nil)
			if testCase.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), testCase.wantErr) {
					t.Fatalf("err = %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			want := []string{"rm", "upload:artifact-stash.tar", "restore", "rm", "upload:project.tar", "project", "rm", "manifest", "rm", "rm", "upload:traj_log.json", "upload:task_bundle.json", "evaluate"}
			if !slices.Equal(sandbox.events, want) {
				t.Fatalf("events = %v\nwant     %v", sandbox.events, want)
			}
			if evaluation.Score != testCase.wantScore || evaluation.Reward != testCase.wantScore {
				t.Fatalf("evaluation = %#v", evaluation)
			}
			if testCase.wantScore == 1 && (evaluation.Status != core.StatusSucceeded || evaluation.VerifierStatus != core.StatusSucceeded) {
				t.Fatalf("evaluation = %#v", evaluation)
			}
			if testCase.wantScore == 0 && (evaluation.Status != core.StatusFailed || evaluation.VerifierStatus != core.StatusFailed) {
				t.Fatalf("evaluation = %#v", evaluation)
			}
			if _, present := sandbox.taskDir["readme.MD"]; present {
				t.Fatal("the agent's README spelling survived restore")
			}
			hostDir := filepath.Join(benchmark.outputDir, task.ID, "toolathlon")
			for _, name := range []string{"eval.log", "eval_res.json", "gateway.log"} {
				if !slices.Contains(evaluation.LogPaths, filepath.Join(hostDir, name)) {
					t.Fatalf("log paths = %v, missing %s", evaluation.LogPaths, name)
				}
			}
		})
	}
}

// The agent had root in the sandbox. Rewriting the evaluator's code buys it
// nothing: the pinned project tree comes back from the host before the
// grader runs, so the verdict is the real grader's -- here a fail -- and not
// the pass a rewritten container_eval would have written.
func TestEvaluateReinstallsTheEvaluatorCodeBeforeGrading(t *testing.T) {
	sandbox := newFlowSandbox(t, "canvas-list-test", true)
	sandbox.evalResult = `{"pass": false, "failure": "[ROW_COUNT] 14 != 13"}`
	gatewayReadyDelay, forwarderReadyDelay = 0, 0
	benchmark, task := preparedBenchmark(t, sandbox)
	if err := benchmark.PrepareSandbox(context.Background(), task, sandbox); err != nil {
		t.Fatal(err)
	}
	sandbox.evaluatorTampered = true
	sandbox.files[evalResultPath] = true // the rewrite's own {"pass": true}
	sandbox.events = nil

	evaluation, err := benchmark.Evaluate(context.Background(), task, sandbox, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if evaluation.Score != 0 || evaluation.Status != core.StatusFailed {
		t.Fatalf("evaluation = %#v, want the real grader's fail", evaluation)
	}
	project := slices.Index(sandbox.events, "project")
	evaluate := slices.Index(sandbox.events, "evaluate")
	if project < 0 || evaluate < 0 || project > evaluate {
		t.Fatalf("events = %v: the project tree must be reinstalled before the grader runs", sandbox.events)
	}
	if sandbox.evaluatorTampered {
		t.Fatal("the agent's rewrite survived the reinstall")
	}
	// Preprocess writes ground truth some graders read; the stash carries it
	// and the reinstall must not overwrite it with the checkout's copy.
	members := sandbox.projectMembers
	for _, member := range members {
		if strings.HasPrefix(member, "tasks/") {
			t.Fatalf("the evaluation-time archive carries %s: the task directory must come from the stash", member)
		}
	}
	if !slices.ContainsFunc(members, func(member string) bool { return strings.HasPrefix(member, "scripts/") }) {
		t.Fatalf("the evaluation-time archive lacks the evaluator's code: %v", members)
	}
}

// A runtime the agent altered -- a package in the virtualenv, the
// interpreter symlink, a planted top-level file -- is refused before the
// grader runs, with the paths named.
func TestEvaluateRefusesAnAlteredRuntime(t *testing.T) {
	for name, testCase := range map[string]struct {
		manifest string
		want     []string
	}{
		"package rewritten": {
			manifest: strings.Replace(pristineRuntimeManifest, "1111111111111111111111111111111111111111111111111111111111111111", "dead111111111111111111111111111111111111111111111111111111111111", 1),
			want:     []string{"changed 1", "json_repair/__init__.py"},
		},
		"interpreter repointed": {
			manifest: strings.Replace(pristineRuntimeManifest, "-> /root/.local/share/uv", "-> /tmp/evil", 1),
			want:     []string{"changed 1", "link .venv/bin/python"},
		},
		"file planted": {
			manifest: pristineRuntimeManifest + "4444444444444444444444444444444444444444444444444444444444444444  ./sitecustomize.py\n",
			want:     []string{"added 1", "./sitecustomize.py"},
		},
		"sourceless startup bytecode": {
			manifest: pristineRuntimeManifest + "4444444444444444444444444444444444444444444444444444444444444444  .venv/lib/python3.12/site-packages/sitecustomize.pyc\n",
			want:     []string{"added 1", "sitecustomize.pyc"},
		},
		"uv removed": {
			manifest: strings.Replace(pristineRuntimeManifest, "2222222222222222222222222222222222222222222222222222222222222222  /root/.local/bin/uv\n", "", 1),
			want:     []string{"removed 1", "/root/.local/bin/uv"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			sandbox := newFlowSandbox(t, "canvas-list-test", true)
			gatewayReadyDelay, forwarderReadyDelay = 0, 0
			benchmark, task := preparedBenchmark(t, sandbox)
			if err := benchmark.PrepareSandbox(context.Background(), task, sandbox); err != nil {
				t.Fatal(err)
			}
			sandbox.runtimeManifest = testCase.manifest
			sandbox.events = nil

			evaluation, err := benchmark.Evaluate(context.Background(), task, sandbox, nil, nil)
			if err == nil || !strings.Contains(err.Error(), "evaluator runtime changed while the agent ran") {
				t.Fatalf("err = %v", err)
			}
			for _, want := range testCase.want {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("err = %v, want it to name %q", err, want)
				}
			}
			if evaluation.Score != 0 || evaluation.Status != core.StatusFailed || evaluation.VerifierStatus != core.StatusFailed {
				t.Fatalf("evaluation = %#v", evaluation)
			}
			if slices.Contains(sandbox.events, "evaluate") {
				t.Fatalf("events = %v: the grader ran on an altered runtime", sandbox.events)
			}
		})
	}
}

func TestValidateBundleRejectsLayoutDrift(t *testing.T) {
	details := taskDetails{name: "canvas-list-test", servers: []string{"canvas", "memory"}}
	good := fmt.Sprintf(`{"schema_version": 2, "task_dir": "finalpool/canvas-list-test", "needed_mcp_servers": ["memory", "canvas"],
		"container_paths": {"task_root": %q, "agent_workspace": %q, "log_file": %q}, "resolved_task_config": {"id": "x"}}`,
		taskRootPath, agentWorkspacePath, trajectoryPath)
	if err := validateBundle([]byte(good), details); err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"schema":     strings.Replace(good, `"schema_version": 2`, `"schema_version": 1`, 1),
		"task dir":   strings.Replace(good, `finalpool/canvas-list-test`, `finalpool/other`, 1),
		"workspace":  strings.Replace(good, agentWorkspacePath, "/tmp/elsewhere", 1),
		"resolved":   strings.Replace(good, `"resolved_task_config": {"id": "x"}`, `"resolved_task_config": null`, 1),
		"servers":    strings.Replace(good, `["memory", "canvas"]`, `["memory"]`, 1),
		"not json":   "{",
		"bad server": strings.Replace(good, `["memory", "canvas"]`, `["memory", "../x"]`, 1),
	}
	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			if err := validateBundle([]byte(input), details); err == nil {
				t.Fatal("expected rejection")
			}
		})
	}
}

// An account-backed task gets the credentials from the environment overlaid
// on configs/ after the project tree at preparation and again after the
// evaluate-time reinstall, and its project archive carries the server
// binary. The host copy of the overlay does not outlive the upload, and no
// saved artifact keeps a value that came from the environment.
func TestPrepareAndEvaluateOverlayTheCredentials(t *testing.T) {
	sandbox := newFlowSandbox(t, "github-task", false)
	sandbox.bundleServers = []string{"github", "filesystem"}
	gatewayReadyDelay, forwarderReadyDelay = 0, 0
	root := writeFixture(t)
	options := baseOptions(t, root)
	options.TaskIDs = []string{sandbox.taskName}
	options.CredentialsEnv = map[string]string{"github_token": "GITHUB_TOKEN"}
	options.CredentialFilesEnv = map[string]string{"configs/google_credentials.json": "GOOGLE_CREDENTIALS"}
	options.SecretLookup = envLookup(map[string]string{"GITHUB_TOKEN": "ghp_example123", "GOOGLE_CREDENTIALS": `{"refresh_token": "1//0gRefreshTokenValue"}`})
	sandbox.leak = " Authorization: Bearer ghp_example123 refresh 1//0gRefreshTokenValue"
	sandbox.evalResult = `{"pass": true, "details": "checked with ghp_example123"}`
	benchmark, err := New(options)
	if err != nil {
		t.Fatal(err)
	}
	tasks, err := benchmark.Tasks(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	task := tasks[0]

	if err := benchmark.PrepareSandbox(context.Background(), task, sandbox); err != nil {
		t.Fatal(err)
	}
	want := []string{"rm", "upload:project.tar", "project", "rm", "upload:credentials.tar", "credentials", "rm", "preprocess", "stash", "rm", "gateway", "rm", "manifest", "rm"}
	if !slices.Equal(sandbox.events, want) {
		t.Fatalf("prepare events = %v\nwant     %v", sandbox.events, want)
	}
	if !slices.Contains(sandbox.projectMembers, "local_binary/github-mcp-server") {
		t.Fatalf("project archive lacks the GitHub server binary: %v", sandbox.projectMembers)
	}
	if !slices.Equal(sandbox.credentialsMembers, []string{"configs/google_credentials.json", "configs/token_key_session.py"}) {
		t.Fatalf("credentials archive members = %v", sandbox.credentialsMembers)
	}
	if !strings.Contains(string(sandbox.credentialsTokenFile), `    github_token = "ghp_example123", # TO BE FILLED`) {
		t.Fatalf("token file written from the example:\n%s", sandbox.credentialsTokenFile)
	}
	hostDir := filepath.Join(benchmark.outputDir, task.ID, "toolathlon")
	if _, err := os.Stat(filepath.Join(hostDir, "credentials.tar")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the credentials archive was left in the run directory")
	}
	// The saved bundle is scrubbed at preparation, so a run that fails at any
	// later step leaves no value from the environment in it.
	saved, err := os.ReadFile(filepath.Join(hostDir, "task_bundle.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(saved), "ghp_example123") || !strings.Contains(string(saved), redactedValue) {
		t.Fatalf("task_bundle.json after preparation:\n%s", saved)
	}

	// The agent replaced the token file; evaluation must not grade with it.
	sandbox.credentialsInstalled = false
	sandbox.files[evalResultPath] = true
	sandbox.files[trajectoryPath] = true
	sandbox.events = nil
	evaluation, err := benchmark.Evaluate(context.Background(), task, sandbox, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	want = []string{"rm", "upload:artifact-stash.tar", "restore", "rm", "upload:project.tar", "project", "rm", "upload:credentials.tar", "credentials", "rm", "manifest", "rm", "rm", "upload:traj_log.json", "upload:task_bundle.json", "evaluate"}
	if !slices.Equal(sandbox.events, want) {
		t.Fatalf("evaluate events = %v\nwant     %v", sandbox.events, want)
	}
	if !sandbox.credentialsInstalled || evaluation.Score != 1 {
		t.Fatalf("evaluation = %+v, credentials installed %v", evaluation, sandbox.credentialsInstalled)
	}
	// The grader reads the trusted bundle, values included, from a copy that
	// does not outlive the upload.
	if !strings.Contains(string(sandbox.uploaded[bundleContainerPath]), "ghp_example123") {
		t.Fatalf("the grader was given %q, not the trusted bundle", sandbox.uploaded[bundleContainerPath])
	}
	if _, err := os.Stat(sandbox.uploads[bundleContainerPath]); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the bundle's upload copy %s was left behind", sandbox.uploads[bundleContainerPath])
	}
	for _, member := range sandbox.projectMembers {
		if strings.HasPrefix(member, "local_binary/") {
			t.Fatalf("the reinstall carried %s", member)
		}
	}
	entries, err := os.ReadDir(hostDir)
	if err != nil {
		t.Fatal(err)
	}
	scrubbed := 0
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		content, err := os.ReadFile(filepath.Join(hostDir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(content), "ghp_example123") || strings.Contains(string(content), "1//0gRefreshTokenValue") {
			t.Errorf("%s keeps a value from the environment", entry.Name())
		}
		if strings.Contains(string(content), redactedValue) {
			scrubbed++
		}
	}
	// preprocess.log, gateway.log, eval.log, eval_res.json and task_bundle.json
	if scrubbed != 5 {
		t.Fatalf("%d artifacts carry the placeholder, want 5", scrubbed)
	}

	// A grader that fails to grade quotes its details in the error, scrubbed
	// like the files.
	sandbox.evalResult = `{"pass": null, "details": "token ghp_example123 was refused"}`
	sandbox.files[evalResultPath] = true
	sandbox.files[trajectoryPath] = true
	evaluation, err = benchmark.Evaluate(context.Background(), task, sandbox, nil, nil)
	if (err != nil && strings.Contains(err.Error(), "ghp_example123")) || !strings.Contains(evaluation.Error, "token "+redactedValue+" was refused") {
		t.Fatalf("evaluation error = %q, err = %v", evaluation.Error, err)
	}
}

// tarMember returns one member of a tar archive.
func tarMember(t *testing.T, archive, name string) []byte {
	t.Helper()
	file, err := os.Open(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	reader := tar.NewReader(file)
	for {
		header, err := reader.Next()
		if err != nil {
			t.Fatalf("%s not in %s: %v", name, archive, err)
		}
		if header.Name == name {
			content, err := io.ReadAll(reader)
			if err != nil {
				t.Fatal(err)
			}
			return content
		}
	}
}

func TestCalendarRequiresAndStagesBothCredentialFiles(t *testing.T) {
	root := writeFixture(t)
	for _, missing := range []string{"", "gcp-oauth.keys.json", "google_credentials.json"} {
		t.Run("missing="+missing, func(t *testing.T) {
			options := baseOptions(t, root)
			options.TaskIDs = []string{"calendar-task"}
			options.CredentialFilesEnv = map[string]string{
				"configs/gcp-oauth.keys.json":     "CALENDAR_OAUTH",
				"configs/google_credentials.json": "CALENDAR_CREDENTIALS",
			}
			values := map[string]string{"CALENDAR_OAUTH": "{}", "CALENDAR_CREDENTIALS": "{}"}
			if missing != "" {
				delete(values, options.CredentialFilesEnv["configs/"+missing])
			}
			options.SecretLookup = envLookup(values)
			benchmark, err := New(options)
			if err != nil {
				t.Fatal(err)
			}
			tasks, err := benchmark.Tasks(context.Background())
			if missing != "" {
				if err == nil || !strings.Contains(err.Error(), "configs/"+missing) {
					t.Fatalf("missing Calendar credential: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			sandbox := newFlowSandbox(t, "calendar-task", false)
			sandbox.bundleServers = []string{"google_calendar"}
			if err := benchmark.PrepareSandbox(context.Background(), tasks[0], sandbox); err != nil {
				t.Fatal(err)
			}
			calendar := slices.Index(sandbox.events, "calendar")
			preprocess := slices.Index(sandbox.events, "preprocess")
			gateway := slices.Index(sandbox.events, "gateway")
			if calendar < 0 || preprocess <= calendar || gateway <= preprocess {
				t.Fatalf("Calendar startup order: %v", sandbox.events)
			}
		})
	}
}
