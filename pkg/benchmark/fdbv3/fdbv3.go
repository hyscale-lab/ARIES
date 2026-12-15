// Package fdbv3 adapts Full-Duplex-Bench v3 (DanielLin94144/Full-Duplex-Bench,
// folder v3) to the ARIES Benchmark role.
//
// FDB-v3 plays a human recording of a spoken request to a voice agent that
// has twelve mock tools, records the agent's spoken reply for exactly the
// recording's duration, and scores the tool calls the agent made (strict
// pass, tool-selection F1, argument accuracy), the reply (response accuracy,
// via an optional gpt-4o judge) and three latencies.
//
// Here the recording is the task's Audio, the harness plays it and records
// the reply (core.Response), and the tools are an MCP server inside the task
// sandbox (image/tool_server.py) that calls upstream's own mock_apis.py and
// logs each call the way upstream's agent does. Evaluate runs upstream's
// pinned post-processing and scoring scripts in a fresh evaluation sandbox
// (image/aries_eval.py). The expected tool calls and the reference dialogue
// never leave the host until evaluation, and then only into that sandbox.
package fdbv3

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/runner"
)

const (
	// DefaultRoot is the conventional local data root.
	DefaultRoot = ".cache/fdbv3"

	// ToolServerName is the name the tool server is registered under in the
	// harness's MCP client configuration. A profile may not use it.
	ToolServerName = "fdbv3"
	// ToolServerPort is the tool server's port inside the task sandbox, and
	// ToolServerPath its streamable-HTTP endpoint.
	ToolServerPort = 8400
	ToolServerPath = "/mcp"
	// toolCallTimeoutSeconds bounds one call at the harness. The mock tools
	// answer at once (latency profile "instant").
	toolCallTimeoutSeconds = 60

	// provider is the provider name in upstream's result_<provider>.json.
	provider = "aries"

	// defaultTimeout bounds the harness session. Upstream has none of its
	// own: its recording window is the input's duration.
	defaultTimeout = 10 * time.Minute

	taskWorkdir = "/workspace"
	// privateRoot holds the tool server, its log and the call log, outside
	// the task workdir.
	privateRoot   = "/var/lib/aries-fdbv3"
	callLogPath   = privateRoot + "/tool_calls.jsonl"
	serverLogPath = privateRoot + "/tool_server.log"
)

// folderPattern is upstream's released-layout folder rule
// (run_tool_benchmark_all_released._FOLDER_RE): example ID, underscore,
// 24-hex speaker ID.
var folderPattern = regexp.MustCompile(`^(.+)_([0-9a-f]{24})$`)

// ToolService is the tool server as a service of the task's sandbox. The
// deployment resolves its address and the harness adds it as an MCP server.
func ToolService() core.TaskMCPService {
	return core.TaskMCPService{
		Name: ToolServerName, Port: ToolServerPort, Path: ToolServerPath,
		Transport: "streamable-http", TimeoutSeconds: toolCallTimeoutSeconds,
	}
}

// Options selects examples from one prepared data root.
type Options struct {
	Root             string
	TaskIDs          []string
	ExecutionTaskIDs []string
	OutputDir        string
	Pins             Pins
	// Judge is the OpenAI-compatible endpoint and key upstream's gpt-4o
	// judge calls (--use-llm). JudgeDisabled runs upstream's scripts
	// without --use-llm instead.
	Judge         core.ModelConfig
	JudgeDisabled bool
	APIKeyLookup  func(string) ([]byte, bool)
}

// Benchmark loads selected FDB-v3 examples and keeps their verifier data on
// the host until evaluation.
type Benchmark struct {
	root             string
	outputDir        string
	pins             Pins
	taskIDs          []string
	executionTaskIDs []string
	judge            *judge

	mu      sync.RWMutex
	tasks   []core.Task
	details map[string]taskDetails
	images  images
}

// judge is upstream's OpenAI client configuration: OPENAI_BASE_URL and
// OPENAI_API_KEY, passed only to the evaluator process.
type judge struct {
	baseURL string
	model   string
	apiKey  []byte
}

// taskDetails is the benchmark-private part of a task: where its recording
// and scenario live on the host and the recording window.
type taskDetails struct {
	folder       string
	exampleID    string
	inputPath    string
	metadataPath string
	input        wavInfo
}

var (
	_ runner.Benchmark         = (*Benchmark)(nil)
	_ runner.ResponseEvaluator = (*Benchmark)(nil)
)

// New validates options without touching the data root.
func New(options Options) (*Benchmark, error) {
	if strings.TrimSpace(options.Root) == "" {
		return nil, errors.New("fdbv3 root is required")
	}
	if len(options.TaskIDs) == 0 {
		return nil, errors.New("fdbv3 task IDs are required")
	}
	if strings.TrimSpace(options.OutputDir) == "" {
		return nil, errors.New("fdbv3 output directory is required")
	}
	if err := options.Pins.Validate(); err != nil {
		return nil, err
	}
	var settings *judge
	if options.JudgeDisabled {
		if options.Judge != (core.ModelConfig{}) {
			return nil, errors.New("fdbv3 judge model config must not be set when the judge is disabled")
		}
	} else {
		if strings.TrimSpace(options.Judge.BaseURL) == "" || strings.TrimSpace(options.Judge.Model) == "" || strings.TrimSpace(options.Judge.APIKeyEnv) == "" {
			return nil, errors.New("fdbv3 judge base URL, model and API key variable are required unless the judge is disabled")
		}
		if options.APIKeyLookup == nil {
			return nil, errors.New("fdbv3 judge API key lookup is required")
		}
		key, ok := options.APIKeyLookup(options.Judge.APIKeyEnv)
		if !ok || len(key) == 0 {
			return nil, fmt.Errorf("fdbv3 judge API key environment variable %q is not set", options.Judge.APIKeyEnv)
		}
		settings = &judge{baseURL: options.Judge.BaseURL, model: options.Judge.Model, apiKey: key}
	}

	seen := make(map[string]struct{}, len(options.TaskIDs))
	for _, id := range options.TaskIDs {
		if !ValidTaskID(id) {
			return nil, fmt.Errorf("invalid fdbv3 task ID %q: want an upstream example folder name {example_id}_{24-hex speaker_id}", id)
		}
		if _, duplicate := seen[id]; duplicate {
			return nil, fmt.Errorf("duplicate fdbv3 task ID %q", id)
		}
		seen[id] = struct{}{}
	}
	executionIDs := options.ExecutionTaskIDs
	if executionIDs == nil {
		executionIDs = options.TaskIDs
	} else if len(executionIDs) != len(options.TaskIDs) {
		return nil, errors.New("fdbv3 execution task IDs must match task IDs")
	} else {
		seen = make(map[string]struct{}, len(executionIDs))
		for index, id := range executionIDs {
			if !validExecutionTaskID(options.TaskIDs[index], id) {
				return nil, fmt.Errorf("invalid fdbv3 execution task ID %q", id)
			}
			if _, duplicate := seen[id]; duplicate {
				return nil, fmt.Errorf("duplicate fdbv3 execution task ID %q", id)
			}
			seen[id] = struct{}{}
		}
	}
	return &Benchmark{
		root:             filepath.Clean(options.Root),
		outputDir:        filepath.Clean(options.OutputDir),
		pins:             options.Pins,
		taskIDs:          slices.Clone(options.TaskIDs),
		executionTaskIDs: slices.Clone(executionIDs),
		judge:            settings,
		details:          make(map[string]taskDetails, len(options.TaskIDs)),
	}, nil
}

// ForTask creates fresh occurrence state from the catalog loaded by Tasks.
func (b *Benchmark) ForTask(logicalID, occurrenceID string) (runner.Benchmark, error) {
	if occurrenceID != logicalID && !validExecutionTaskID(logicalID, occurrenceID) {
		return nil, fmt.Errorf("invalid fdbv3 execution task ID %q", occurrenceID)
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	for _, task := range b.tasks {
		if task.ID != logicalID {
			continue
		}
		private, ok := b.details[logicalID]
		if !ok {
			break
		}
		task.ID = occurrenceID
		return &Benchmark{
			root: b.root, outputDir: b.outputDir, pins: b.pins, judge: b.judge, images: b.images,
			tasks:   core.CloneTasks([]core.Task{task}),
			details: map[string]taskDetails{occurrenceID: private},
		}, nil
	}
	return nil, fmt.Errorf("fdbv3 task %q was not loaded by Tasks", logicalID)
}

// Tasks loads each selected example folder from the verified data root.
// The task carries the recording and the tool server; the scenario (the
// expected tool calls and the reference dialogue) stays in taskDetails.
func (b *Benchmark) Tasks(ctx context.Context) ([]core.Task, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if b.tasks != nil {
		return core.CloneTasks(b.tasks), nil
	}
	manifest, err := readManifest(b.root, b.pins)
	if err != nil {
		return nil, err
	}
	for _, name := range append(slices.Clone(toolImageUpstreamFiles), evalImageUpstreamFiles...) {
		if err := manifest.verify(b.root, codeDir+"/v3/"+name); err != nil {
			return nil, err
		}
	}
	built, err := imageSpecs(b.root, b.pins)
	if err != nil {
		return nil, err
	}
	absoluteRoot, err := filepath.Abs(b.root)
	if err != nil {
		return nil, fmt.Errorf("resolve fdbv3 root: %w", err)
	}
	tasks := make([]core.Task, 0, len(b.taskIDs))
	details := make(map[string]taskDetails, len(b.taskIDs))
	for index, id := range b.taskIDs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		private, err := loadExample(absoluteRoot, manifest, id)
		if err != nil {
			return nil, fmt.Errorf("load fdbv3 task %q: %w", id, err)
		}
		executionID := b.executionTaskIDs[index]
		tasks = append(tasks, core.Task{
			ID:             executionID,
			Timeout:        defaultTimeout,
			NoSandboxTools: true,
			Audio:          &core.AudioInput{Path: private.inputPath},
			Environment: core.Environment{
				Image:    built.tools.Image,
				Workdir:  taskWorkdir,
				CPU:      1,
				MemoryMB: 1024,
				Services: core.TaskServices{MCP: []core.TaskMCPService{ToolService()}},
			},
		})
		details[executionID] = private
	}
	b.images = images{tools: built.tools.Image, eval: built.eval.Image}
	b.details = details
	b.tasks = core.CloneTasks(tasks)
	return tasks, nil
}

// loadExample checks one example folder against the setup manifest and
// reads what evaluation needs. The scenario must name the folder's example.
func loadExample(root string, manifest manifest, id string) (taskDetails, error) {
	match := folderPattern.FindStringSubmatch(id)
	if match == nil {
		return taskDetails{}, errors.New("not an upstream example folder name")
	}
	relative := dataDir + "/" + id
	for _, name := range []string{"input.wav", "metadata.json"} {
		if err := manifest.verify(root, relative+"/"+name); err != nil {
			return taskDetails{}, err
		}
	}
	folder := filepath.Join(root, filepath.FromSlash(relative))
	metadataPath := filepath.Join(folder, "metadata.json")
	scenario, err := readScenarioID(metadataPath)
	if err != nil {
		return taskDetails{}, err
	}
	if scenario != match[1] {
		return taskDetails{}, fmt.Errorf("metadata.json id %q does not match folder example %q", scenario, match[1])
	}
	inputPath := filepath.Join(folder, "input.wav")
	info, err := readWAVInfo(inputPath)
	if err != nil {
		return taskDetails{}, fmt.Errorf("input.wav: %w", err)
	}
	if info.frames == 0 {
		return taskDetails{}, errors.New("input.wav has no audio")
	}
	return taskDetails{folder: id, exampleID: match[1], inputPath: inputPath, metadataPath: metadataPath, input: info}, nil
}

// PrepareSandbox starts the tool server, waits until it answers, and
// confirms its call log starts absent, before the harness can reach it.
func (b *Benchmark) PrepareSandbox(ctx context.Context, task core.Task, sandbox runner.Sandbox) error {
	if sandbox == nil {
		return errors.New("fdbv3 preparation requires a live sandbox")
	}
	b.mu.RLock()
	_, loaded := b.details[task.ID]
	b.mu.RUnlock()
	if !loaded {
		return fmt.Errorf("fdbv3 task %q was not loaded by Tasks", task.ID)
	}
	return startToolServer(ctx, sandbox)
}

// ValidTaskID reports whether id is an upstream released example folder
// name that is also safe as an ARIES task ID.
func ValidTaskID(id string) bool {
	if id == "" || len(id) > 128 || !folderPattern.MatchString(id) {
		return false
	}
	for index, character := range id {
		if character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z' || character >= '0' && character <= '9' || index > 0 && (character == '-' || character == '_' || character == '.') {
			continue
		}
		return false
	}
	return true
}

func validExecutionTaskID(logicalID, id string) bool {
	if len(id) > 149 || !strings.HasPrefix(id, logicalID+"-") {
		return false
	}
	suffix := strings.TrimPrefix(id, logicalID+"-")
	if len(suffix) < 3 {
		return false
	}
	index, err := strconv.ParseUint(suffix, 10, 64)
	return err == nil && index > 0
}
