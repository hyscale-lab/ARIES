//go:build integration

package fdbv3

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hyscale-lab/aries/internal/testutil/dockerroute"
	"github.com/hyscale-lab/aries/pkg/config"
	"github.com/hyscale-lab/aries/pkg/core"
	dockerdeployment "github.com/hyscale-lab/aries/pkg/deployment/docker"
	"github.com/hyscale-lab/aries/pkg/runner"
	tasksandbox "github.com/hyscale-lab/aries/pkg/sandbox"
	"github.com/sirupsen/logrus"
)

// e2eFolder is an example whose recording is 16 kHz mono PCM16, so the
// recording itself can stand in for the agent's reply and exercise the
// evaluator's resampling to 24 kHz.
const e2eFolder = "ecommerce_04_6998abd731d2ec50d067d5bd"

// mcpCallProgram calls one tool through the MCP streamable-HTTP endpoint, as
// the harness would.
const mcpCallProgram = `import asyncio, json, sys
from mcp import ClientSession
from mcp.client.streamable_http import streamablehttp_client
async def main():
    async with streamablehttp_client(sys.argv[1]) as (read, write, _):
        async with ClientSession(read, write) as session:
            await session.initialize()
            tools = await session.list_tools()
            print(json.dumps(sorted(tool.name for tool in tools.tools)))
            result = await session.call_tool(sys.argv[2], json.loads(sys.argv[3]))
            print(result.content[0].text)
asyncio.run(main())`

// TestDockerToolServerAndEvaluation prepares the pinned data and both images,
// serves the tools from a real task sandbox, calls one through MCP, and
// scores a fabricated reply (the example's own recording) in a real
// evaluation sandbox with the judge disabled.
func TestDockerToolServerAndEvaluation(t *testing.T) {
	if os.Getenv("ARIES_FDBV3_DOCKER_E2E") != "1" {
		t.Skip("set ARIES_FDBV3_DOCKER_E2E=1 to prepare FDB-v3 and run its images")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Minute)
	defer cancel()
	versions, err := config.LoadVersions(filepath.Join("..", "..", "..", "configs", "versions.json"))
	if err != nil {
		t.Fatal(err)
	}
	pins := Pins{
		CodeURL: versions.FDBv3.CodeURL, CodeRevision: versions.FDBv3.CodeRevision, CodeSHA256: versions.FDBv3.CodeSHA256,
		DataURL: versions.FDBv3.DataURL, DataSHA256: versions.FDBv3.DataSHA256, BaseImage: versions.FDBv3.BaseImage,
		MCP: versions.FDBv3.MCP, Torch: versions.FDBv3.Torch, NeMoToolkit: versions.FDBv3.NeMoToolkit, OpenAI: versions.FDBv3.OpenAI,
		Pydub: versions.FDBv3.Pydub, PythonDotenv: versions.FDBv3.PythonDotenv,
		ASRModel: versions.FDBv3.ASRModel, ASRModelRevision: versions.FDBv3.ASRModelRevision, ASRModelSHA256: versions.FDBv3.ASRModelSHA256,
	}
	root := filepath.Clean(filepath.Join("..", "..", "..", DefaultRoot))
	if err := Setup(ctx, root, pins); err != nil {
		t.Fatal(err)
	}
	specs, err := Images(root, pins)
	if err != nil {
		t.Fatal(err)
	}
	for _, spec := range specs {
		if err := dockerdeployment.PullImages(ctx, "", []string{spec.Base}); err != nil {
			t.Fatal(err)
		}
		if err := dockerdeployment.BuildImage(ctx, "", spec.Image, spec.Dockerfile, spec.Files, spec.BuildArgs); err != nil {
			t.Fatal(err)
		}
	}

	outputDir := t.TempDir()
	benchmark, err := New(Options{Root: root, TaskIDs: []string{e2eFolder}, OutputDir: outputDir, Pins: pins, JudgeDisabled: true})
	if err != nil {
		t.Fatal(err)
	}
	tasks, err := benchmark.Tasks(ctx)
	if err != nil {
		t.Fatal(err)
	}
	deployment, err := dockerdeployment.New(dockerdeployment.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = deployment.Close() })
	manager, err := tasksandbox.New(tasksandbox.Options{
		Deployment: deployment, NewEnvironment: dockerroute.Environment(t, "fdbv3-e2e").NewTaskEnvironment,
		OutputDir: outputDir, CleanupTimeout: 2 * time.Minute, Logger: logrus.New(),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = manager.Close() })
	live, err := manager.Start(ctx, core.SandboxRequest{RunID: "fdbv3-e2e", TaskID: tasks[0].ID, Environment: tasks[0].Environment})
	if err != nil {
		t.Fatal(err)
	}
	fresh := &managerEvaluationSandboxes{manager: manager, runID: "fdbv3-e2e", taskID: tasks[0].ID}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cleanupCancel()
		if err := errors.Join(fresh.stop(cleanupCtx), manager.Stop(cleanupCtx, live)); err != nil {
			t.Errorf("sandbox cleanup: %v", err)
		}
	})
	if err := benchmark.PrepareSandbox(ctx, tasks[0], live); err != nil {
		t.Fatal(err)
	}
	if len(live.Connectivity().MCPServers) != 1 || !strings.HasSuffix(live.Connectivity().MCPServers[0].URL, ":8400/mcp") {
		t.Fatalf("harness MCP servers = %#v", live.Connectivity().MCPServers)
	}

	// The reply "starts" 12 s before the tool call, after the user's speech.
	streamStart := time.Now().Add(-12 * time.Second)
	called, err := live.Exec(ctx, core.Command{Path: "/usr/local/bin/python3", Args: []string{"-I", "-c", mcpCallProgram, "http://127.0.0.1:8400/mcp", "track_order", `{"order_id":"XYZ88"}`}})
	if err != nil || called.ExitCode != 0 {
		t.Fatalf("MCP call: %#v, %v", called, err)
	}
	t.Logf("MCP tools and result:\n%s", called.Stdout)
	for _, name := range toolNames {
		if !strings.Contains(called.Stdout, `"`+name+`"`) {
			t.Fatalf("tool %s not served", name)
		}
	}

	response := filepath.Join(t.TempDir(), "response.wav")
	recording, err := os.ReadFile(filepath.Join(root, dataDir, e2eFolder, "input.wav"))
	if err != nil {
		t.Fatal(err)
	}
	if binary.LittleEndian.Uint32(recording[24:28]) != 16000 {
		t.Fatal("the e2e example is no longer a 16 kHz recording")
	}
	if err := os.WriteFile(response, recording, 0o600); err != nil {
		t.Fatal(err)
	}
	evaluation, err := benchmark.EvaluateResponse(ctx, tasks[0], live, fresh, &core.Response{AudioPath: response, StreamStart: streamStart})
	if err != nil {
		for _, path := range evaluation.LogPaths {
			if strings.HasSuffix(path, ".log") {
				content, _ := os.ReadFile(path)
				t.Logf("%s:\n%s", filepath.Base(path), tail(string(content), 4000))
			}
		}
		t.Fatal(err)
	}
	artifact, err := os.ReadFile(evaluation.LogPaths[len(evaluation.LogPaths)-1])
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("evaluation = %+v\n%s", evaluation, artifact)
	var summary evaluationArtifact
	if err := json.Unmarshal(artifact, &summary); err != nil {
		t.Fatal(err)
	}
	if evaluation.Score != 1 || !summary.Passed || summary.ToolCalls != 1 || summary.Transcript == "" || summary.Latency.ToolCallS == nil || summary.Latency.FirstResponseS == nil {
		t.Fatalf("evaluation = %+v, artifact = %s", evaluation, artifact)
	}
}

func tail(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	return text[len(text)-limit:]
}

// managerEvaluationSandboxes starts evaluation sandboxes as the Runner does.
type managerEvaluationSandboxes struct {
	manager *tasksandbox.Manager
	runID   string
	taskID  string
	started []runner.Sandbox
}

func (s *managerEvaluationSandboxes) Start(ctx context.Context, environment core.Environment) (runner.Sandbox, error) {
	live, err := s.manager.Start(ctx, core.SandboxRequest{RunID: s.runID, TaskID: s.taskID, Purpose: core.SandboxPurposeEvaluation, Environment: environment})
	if err != nil {
		return nil, err
	}
	s.started = append(s.started, live)
	return live, nil
}

func (s *managerEvaluationSandboxes) stop(ctx context.Context) error {
	var errs []error
	for _, live := range s.started {
		errs = append(errs, s.manager.Stop(ctx, live))
	}
	s.started = nil
	return errors.Join(errs...)
}
