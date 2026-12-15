package fdbv3

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hyscale-lab/aries/pkg/core"
)

func TestTasksExposeRecordingAndToolServerButNotVerifierData(t *testing.T) {
	root := writeTestRoot(t, testPins(), testFolder)
	benchmark := newTestBenchmark(t, root, Options{})
	tasks, err := benchmark.Tasks(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 1 {
		t.Fatalf("tasks = %d", len(tasks))
	}
	task := tasks[0]
	wantAudio, _ := filepath.Abs(filepath.Join(root, dataDir, testFolder, "input.wav"))
	if task.ID != testFolder || task.Instruction != "" || !task.NoSandboxTools || task.Audio == nil || task.Audio.Path != wantAudio {
		t.Fatalf("task = %#v", task)
	}
	if !strings.HasPrefix(task.Environment.Image, toolsImageRepository+":aaaaaaaaaaaa-") || task.Environment.Workdir != taskWorkdir || task.Environment.AllowNetwork {
		t.Fatalf("environment = %#v", task.Environment)
	}
	want := core.TaskMCPService{Name: "fdbv3", Port: ToolServerPort, Path: "/mcp", Transport: "streamable-http", TimeoutSeconds: toolCallTimeoutSeconds}
	if len(task.Environment.Services.MCP) != 1 || task.Environment.Services.MCP[0] != want {
		t.Fatalf("MCP services = %#v", task.Environment.Services.MCP)
	}
	if err := core.ValidateMCPServer(core.MCPServerConfig{Name: want.Name, URL: "http://sandbox:8400/mcp", Transport: want.Transport}); err != nil {
		t.Fatalf("tool server is not a valid harness MCP server: %v", err)
	}
	encoded, err := json.Marshal(tasks)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{testSecret, "expected_tool_calls", "dialogue", "metadata.json"} {
		if strings.Contains(string(encoded), private) {
			t.Fatalf("task exposes verifier data %q: %s", private, encoded)
		}
	}
	// A repeated load and an occurrence keep the same public task.
	occurrence, err := benchmark.ForTask(testFolder, testFolder+"-002")
	if err != nil {
		t.Fatal(err)
	}
	occurrenceTasks, err := occurrence.Tasks(context.Background())
	if err != nil || len(occurrenceTasks) != 1 || occurrenceTasks[0].ID != testFolder+"-002" || occurrenceTasks[0].Audio.Path != wantAudio {
		t.Fatalf("occurrence tasks = %#v, %v", occurrenceTasks, err)
	}
}

func TestTaskIDsAndExamplesAreValidated(t *testing.T) {
	for id, want := range map[string]bool{
		testFolder:                              true,
		"housing_24_65e8cf8f4c7424fa062e54a3":   true,
		"travel_01":                             false,
		"travel_01_62A885D5B6AF18B3D4579E1B":    false,
		"../travel_01_62a885d5b6af18b3d4579e1b": false,
		"travel 01_62a885d5b6af18b3d4579e1b":    false,
		"_62a885d5b6af18b3d4579e1b":             false,
	} {
		if got := ValidTaskID(id); got != want {
			t.Errorf("ValidTaskID(%q) = %v, want %v", id, got, want)
		}
	}
	for name, options := range map[string]Options{
		"invalid":    {TaskIDs: []string{"travel_01"}},
		"duplicate":  {TaskIDs: []string{testFolder, testFolder}},
		"occurrence": {TaskIDs: []string{testFolder}, ExecutionTaskIDs: []string{"other-001"}},
	} {
		options.Root, options.OutputDir, options.Pins, options.JudgeDisabled = t.TempDir(), t.TempDir(), testPins(), true
		if _, err := New(options); err == nil {
			t.Errorf("%s: New accepted %#v", name, options)
		}
	}

	pins := testPins()
	root := writeTestRoot(t, pins, testFolder)
	// A file changed after setup is refused.
	if err := os.WriteFile(filepath.Join(root, dataDir, testFolder, "metadata.json"), testMetadata("travel_02"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := newTestBenchmark(t, root, Options{}).Tasks(context.Background()); err == nil || !strings.Contains(err.Error(), "changed since setup") {
		t.Fatalf("tampered example error = %v", err)
	}
	root = writeTestRoot(t, pins)
	if _, err := newTestBenchmark(t, root, Options{}).Tasks(context.Background()); err == nil || !strings.Contains(err.Error(), "not in the setup manifest") {
		t.Fatalf("missing example error = %v", err)
	}
	other := pins
	other.DataSHA256 = strings.Repeat("f", 64)
	root = writeTestRoot(t, other, testFolder)
	if _, err := newTestBenchmark(t, root, Options{}).Tasks(context.Background()); err == nil || !strings.Contains(err.Error(), "different pins") {
		t.Fatalf("stale root error = %v", err)
	}
}

func TestJudgeOptions(t *testing.T) {
	base := Options{Root: t.TempDir(), TaskIDs: []string{testFolder}, OutputDir: t.TempDir(), Pins: testPins()}
	judge := core.ModelConfig{Provider: "openai", BaseURL: "https://api.openai.com/v1", Model: "gpt-4o", APIKeyEnv: "JUDGE_KEY"}
	disabled := base
	disabled.JudgeDisabled = true
	disabled.APIKeyLookup = func(string) ([]byte, bool) { t.Fatal("disabled judge looked up a key"); return nil, false }
	if _, err := New(disabled); err != nil {
		t.Fatal(err)
	}
	disabled.Judge = judge
	if _, err := New(disabled); err == nil {
		t.Fatal("disabled judge with model settings accepted")
	}
	enabled := base
	enabled.Judge = judge
	enabled.APIKeyLookup = func(string) ([]byte, bool) { return nil, false }
	if _, err := New(enabled); err == nil || !strings.Contains(err.Error(), "JUDGE_KEY") {
		t.Fatalf("missing key error = %v", err)
	}
	enabled.APIKeyLookup = func(name string) ([]byte, bool) { return []byte("sk-test"), name == "JUDGE_KEY" }
	benchmark, err := New(enabled)
	if err != nil || benchmark.judge == nil || string(benchmark.judge.apiKey) != "sk-test" {
		t.Fatalf("enabled judge = %#v, %v", benchmark, err)
	}
}

func TestPrepareSandboxStartsServerAndRequiresAbsentLog(t *testing.T) {
	defer func(attempts int, delay time.Duration) {
		toolServerReadyAttempts, toolServerReadyDelay = attempts, delay
	}(toolServerReadyAttempts, toolServerReadyDelay)
	toolServerReadyAttempts = 2
	toolServerReadyDelay = 0
	root := writeTestRoot(t, testPins(), testFolder)
	benchmark := newTestBenchmark(t, root, Options{})
	tasks, err := benchmark.Tasks(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for name, testCase := range map[string]struct {
		healthy, logPresent bool
		want                string
	}{
		"ready":       {healthy: true},
		"never ready": {want: "did not become ready"},
		"stale log":   {healthy: true, logPresent: true, want: "exists before the harness"},
	} {
		t.Run(name, func(t *testing.T) {
			sandbox := newFakeSandbox()
			sandbox.exec = func(_ *fakeSandbox, command core.Command) (core.CommandResult, error) {
				switch {
				case strings.Contains(strings.Join(command.Args, " "), "/health") && !testCase.healthy:
					return core.CommandResult{ExitCode: 1}, nil
				case len(command.Args) > 2 && command.Args[2] == "aries-fdbv3-log-absence" && testCase.logPresent:
					return core.CommandResult{ExitCode: 1}, nil
				}
				return core.CommandResult{}, nil
			}
			err := benchmark.PrepareSandbox(context.Background(), tasks[0], sandbox)
			if testCase.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				start := sandbox.commands[0]
				if start.Path != "/bin/sh" || start.Args[3] != privateRoot || start.Args[4] != "8400" || start.Args[5] != callLogPath {
					t.Fatalf("start command = %#v", start)
				}
				if strings.HasPrefix(callLogPath, taskWorkdir) {
					t.Fatal("call log is inside the agent workdir")
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), testCase.want) {
				t.Fatalf("error = %v, want %q", err, testCase.want)
			}
		})
	}
}
