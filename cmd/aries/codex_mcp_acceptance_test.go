//go:build integration

package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hyscale-lab/aries/internal/app"
	"github.com/hyscale-lab/aries/pkg/config"
	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/runner"
)

// Only the benchmark and Responses endpoint are fixtures. The binary must
// run from the repository root, beside the production helper executables.
func TestManagedCodexMCP(t *testing.T) {
	runManagedCodexMCP(t, false)
}

func TestManagedCodexMCPLiveRevocation(t *testing.T) {
	runManagedCodexMCP(t, true)
}

func runManagedCodexMCP(t *testing.T, lifecycle bool) {
	source := os.Getenv("ARIES_C6_PROFILE")
	if source == "" {
		t.Skip("set ARIES_C6_PROFILE for managed Docker or Kubernetes acceptance")
	}
	cfg, err := config.Load(source)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Bridge.Type != "codex-grpc" || cfg.Harness.Type != "codex" || cfg.Runtime.Backend != "openai" || cfg.Runtime.Mode != "external" {
		t.Fatal("expected a managed Codex MCP profile with external Responses")
	}
	output := os.Getenv("ARIES_C6_OUTPUT")
	if !filepath.IsAbs(output) {
		t.Fatal("ARIES_C6_OUTPUT must name a new absolute evidence directory")
	}
	if err := os.Mkdir(output, 0700); err != nil {
		t.Fatal(err)
	}
	ip := net.ParseIP(os.Getenv("ARIES_C6_FIXTURE_IP"))
	if ip == nil || ip.IsUnspecified() || ip.IsLoopback() {
		t.Fatal("ARIES_C6_FIXTURE_IP must be a host interface address reachable from the harness")
	}
	runReady := make(chan struct{})
	var runID string
	probe := func(ctx context.Context, test, parent string) error {
		select {
		case <-runReady:
			return runHarnessProbe(ctx, cfg, runID, test, parent, output)
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	var model scriptedResponses
	model.probe = func(ctx context.Context) error {
		return probe(ctx, "TestCodexMCPBulkClient", "")
	}
	model.evidence = output
	wiring := commandWiring()
	if lifecycle {
		model.probe = nil
		model.disconnect = func(ctx context.Context, parent string) error {
			return probe(ctx, "TestCodexMCPDisconnectClient", parent)
		}
		model.revoke = captureGrant(&wiring)
		checkAfterAdapterLoss(&wiring, &model, func(ctx context.Context) error { return probe(ctx, "TestCodexMCPAfterAdapterLoss", "") })
	}
	server := httptest.NewUnstartedServer(http.HandlerFunc(model.serve))
	server.Listener.Close()
	server.Listener, err = net.Listen("tcp", net.JoinHostPort(ip.String(), "0"))
	if err != nil {
		t.Fatal(err)
	}
	server.Start()
	defer server.Close()
	content, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	var profile map[string]any
	if err := json.Unmarshal(content, &profile); err != nil {
		t.Fatal(err)
	}
	versions := profile["versions_file"].(string)
	if !filepath.IsAbs(versions) {
		versions, err = filepath.Abs(filepath.Join(filepath.Dir(source), versions))
		if err != nil {
			t.Fatal(err)
		}
	}
	profile["versions_file"], profile["overrides_file"], profile["output_dir"] = versions, "", output
	profile["model"] = map[string]string{"id": "c6-fixture", "base_url": server.URL + "/v1", "api_key_env": "ARIES_C6_DUMMY_KEY"}
	profile["harness"].(map[string]any)["codex"] = map[string]string{"executable": cfg.Harness.Codex.ResolvedExecutable}
	profile["benchmark"].(map[string]any)["tasks"] = []string{"c6-probe"}
	profilePath := filepath.Join(output, "profile.json")
	content, err = json.MarshalIndent(profile, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(profilePath, content, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ARIES_C6_DUMMY_KEY", "local-c6-only-placeholder")
	wiring.SetupBenchmark = func(context.Context, config.Config) error { return nil }
	wiring.LoadBenchmark = func(_ context.Context, _ config.Config, root string, _ []string, _ func(string) ([]byte, bool)) (app.PreparedBenchmark, error) {
		runID = filepath.Base(root)
		close(runReady)
		b := probeBenchmark{core.Task{ID: "c6-probe", Instruction: "Complete the probe.", Timeout: 4 * time.Minute, Environment: core.Environment{
			Image: cfg.Versions.Codex.Image, Workdir: "/tmp", ExecUser: "65532:65532", MemoryMB: 512,
		}}, lifecycle}
		return app.PreparedBenchmark{Tasks: []core.Task{b.task}, NewOccurrence: func(_, id string) (runner.Benchmark, error) { b.task.ID = id; return b, nil }}, nil
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	runErr := app.Run(ctx, profilePath, os.Stdout, app.Dependencies{Wiring: wiring})
	server.Close()
	if runErr != nil && (!lifecycle || model.revoked.Load() == nil || !model.refused.Load()) {
		t.Fatalf("Runner: %v", runErr)
	}
	if lifecycle && runErr == nil {
		t.Fatal("Runner succeeded after live revocation")
	}
	resultPaths, err := filepath.Glob(filepath.Join(output, "*", "run-result.json"))
	if err != nil || len(resultPaths) != 1 {
		t.Fatalf("run result: %v %v", resultPaths, err)
	}
	content, err = os.ReadFile(resultPaths[0])
	if err != nil {
		t.Fatal(err)
	}
	var result core.RunResult
	if err := json.Unmarshal(content, &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Tasks) != 1 || result.Infrastructure == nil || result.Infrastructure.Error != "" || result.Infrastructure.Cleanup.Status != core.StatusSucceeded {
		t.Fatalf("shared cleanup or task count: %s", resultPaths[0])
	}
	task := result.Tasks[0]
	if lifecycle {
		checkLiveRevocation(t, task, &model)
		return
	}
	if task.Error != "" || !task.Isolation.HarnessStopped || !task.Isolation.BridgeRevoked || task.Cleanup.Status != core.StatusSucceeded || task.Evaluation.Score != 1 || task.Harness.FinalResponse != "C6_PARENT_DONE" || !model.childDone.Load() {
		t.Fatalf("managed acceptance failed: %s", resultPaths[0])
	}
	checkProbeAudit(t, task.ToolLogPaths)
}

type probeBenchmark struct {
	task      core.Task
	lifecycle bool
}

func (b probeBenchmark) Tasks(context.Context) ([]core.Task, error) { return []core.Task{b.task}, nil }
func (probeBenchmark) PrepareSandbox(ctx context.Context, _ core.Task, s runner.Sandbox) error {
	return probeCommand(ctx, s, `set -eu; printf 'TASK_ONLY\nSECOND\n' >/tmp/c6-input; chmod 0644 /tmp/c6-input; printf OLD >/tmp/c6-target; chown 65532:65532 /tmp/c6-target; ln /tmp/c6-target /tmp/c6-old; mkdir -m 700 /tmp/c6-private; touch /tmp/c6-private/file`)
}
func (b probeBenchmark) Evaluate(ctx context.Context, _ core.Task, s runner.Sandbox, _ runner.EvaluationSandboxes) (core.Evaluation, error) {
	script := `set -eu; test "$(cat /tmp/c6-target)" = NEW; test "$(cat /tmp/c6-old)" = OLD; sha256sum -c <<'END'
` + bulkDigest(len(bulkSizes)-1) + `  /tmp/!!!
END`
	if b.lifecycle {
		script = `set -eu; test "$(cat /tmp/c6-parent)" = live; test "$(cat /tmp/c6-child)" = child; test ! -e /tmp/c6-fallback`
	}
	err := probeCommand(ctx, s, script)
	if err != nil {
		return core.Evaluation{}, err
	}
	return core.Evaluation{Status: core.StatusSucceeded, Score: 1, Reward: 1}, nil
}
func probeCommand(ctx context.Context, s runner.Sandbox, script string) error {
	r, err := s.Exec(ctx, core.Command{Path: "/bin/sh", Args: []string{"-c", script}, User: "0:0"})
	if err != nil {
		return err
	}
	if r.ExitCode != 0 {
		return fmt.Errorf("fixture command: exit %d: %s", r.ExitCode, r.Stderr)
	}
	return nil
}

type scriptedResponses struct {
	turn       atomic.Int32
	childDone  atomic.Bool
	probe      func(context.Context) error
	disconnect func(context.Context, string) error
	revoke     func(context.Context) error
	revoked    atomic.Pointer[time.Time]
	refused    atomic.Bool
	evidence   string
}
type probeTool struct {
	Name  string
	Tools []probeTool
}

var probeSession = regexp.MustCompile(`session_id[^A-Z2-7]+([A-Z2-7]{26})`)

func probeStatMatches(output string) bool {
	var parts []struct{ Type, Text string }
	if json.Unmarshal([]byte(output), &parts) != nil || len(parts) == 0 {
		return false
	}
	result := parts[len(parts)-1]
	var stat struct {
		Exists     bool
		Type       string
		Mode, Size int
	}
	return result.Type == "input_text" && json.Unmarshal([]byte(result.Text), &stat) == nil &&
		stat.Exists && stat.Type == "regular" && stat.Mode == 0644 && stat.Size == 17
}

func TestProbeStatRequiresFixtureMetadata(t *testing.T) {
	for _, tc := range []struct {
		name, metadata string
		want           bool
	}{
		{"known input", `{"exists":true,"type":"regular","mode":420,"size":17}`, true},
		{"missing", `{"exists":false,"type":"regular","mode":420,"size":17}`, false},
		{"directory", `{"exists":true,"type":"directory","mode":420,"size":17}`, false},
		{"wrong size", `{"exists":true,"type":"regular","mode":420,"size":16}`, false},
		{"wrong mode", `{"exists":true,"type":"regular","mode":384,"size":17}`, false},
	} {
		output, err := json.Marshal([]map[string]string{{"type": "input_text", "text": "Wall time: 0.1 seconds\nOutput:"}, {"type": "input_text", "text": tc.metadata}})
		if err != nil {
			t.Fatal(err)
		}
		if got := probeStatMatches(string(output)); got != tc.want {
			t.Errorf("%s: match=%t, want %t", tc.name, got, tc.want)
		}
	}
}

func (m *scriptedResponses) serve(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/v1/models" {
		io.WriteString(w, `{"data":[{"id":"c6-fixture"}]}`)
		return
	}
	if r.URL.Path != "/v1/responses" {
		http.NotFound(w, r)
		return
	}
	n := m.turn.Add(1)
	if n == 1 && m.probe != nil {
		if err := m.probe(r.Context()); err != nil {
			_ = os.WriteFile(filepath.Join(m.evidence, "probe-error.txt"), []byte(err.Error()), 0600)
			http.Error(w, "capacity probe failed", 400)
			return
		}
	}
	var body struct {
		Tools []probeTool
		Input []struct {
			Type, Recipient, Name string
			Output                json.RawMessage
			Tools                 []probeTool
			ID                    string `json:"call_id"`
		}
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || n > 40 {
		http.Error(w, "invalid fixture request", 400)
		return
	}
	outputs := map[string]string{}
	var child, spawned, childMessage bool
	for _, i := range body.Input {
		body.Tools = append(body.Tools, i.Tools...)
		child = child || i.Recipient == "/root/probe"
		childMessage = childMessage || (i.Type == "agent_message" && i.Recipient == "/root")
		spawned = spawned || i.Name == "spawn_agent"
		if i.Type == "function_call_output" {
			outputs[i.ID] = string(i.Output)
		}
	}
	var task []string
	for _, tool := range body.Tools {
		if tool.Name == "mcp__task" {
			for _, op := range tool.Tools {
				task = append(task, op.Name)
			}
			continue
		}
		for _, op := range append([]probeTool{tool}, tool.Tools...) {
			switch op.Name {
			case "clock", "curr_time", "collaboration", "request_user_input", "request_user_input_async", "list_mcp_resources", "list_mcp_resource_templates", "read_mcp_resource", "get_goal", "create_goal", "update_goal", "followup_task", "interrupt_agent", "list_agents", "send_message", "spawn_agent", "wait_agent":
			default:
				http.Error(w, "unexpected native tool: "+op.Name, 400)
				return
			}
		}
	}
	slices.Sort(task)
	if !slices.Equal(task, []string{"Exec", "ReadFile", "ReadLines", "Stat", "WriteFile"}) {
		http.Error(w, "invalid task catalog", 400)
		return
	}
	thread := "parent"
	if child {
		thread = "child"
	}
	catalog, _ := json.Marshal(body.Tools)
	if err := os.WriteFile(filepath.Join(m.evidence, fmt.Sprintf("%02d-%s-tools.json", n, thread)), catalog, 0600); err != nil {
		http.Error(w, "could not retain catalog", 500)
		return
	}
	call := func(ns, name, id string, args any) any {
		encoded, _ := json.Marshal(args)
		return map[string]string{"type": "function_call", "namespace": ns, "name": name, "call_id": id, "arguments": string(encoded)}
	}
	item := func() any {
		if m.revoke != nil {
			start, ok := outputs["live-parent"]
			if !ok && n == 1 {
				return call("mcp__task", "Exec", "live-parent", map[string]any{"script": `read x && printf '%s\n' "$x" >> /tmp/c6-parent && printf ACK; read y`, "yield_ms": 0})
			}
			match := probeSession.FindStringSubmatch(start)
			if match == nil {
				return nil
			}
			if n == 2 {
				if err := m.disconnect(r.Context(), match[1]); err != nil {
					_ = os.WriteFile(filepath.Join(m.evidence, "probe-error.txt"), []byte(err.Error()), 0600)
					return nil
				}
				return call("mcp__task", "Exec", "live-continue", map[string]any{"session_id": match[1], "stdin": "live\n", "yield_ms": 5000})
			}
			if n == 3 && strings.Contains(outputs["live-continue"], "ACK") && strings.Contains(outputs["live-continue"], match[1]) {
				// Revocation terminates the adapter and its native child. The HTTP
				// request can disappear before the managed Stop finishes.
				ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 30*time.Second)
				defer cancel()
				started := time.Now()
				if err := m.revoke(ctx); err != nil {
					_ = os.WriteFile(filepath.Join(m.evidence, "probe-error.txt"), []byte(err.Error()), 0600)
					return nil
				}
				m.revoked.Store(&started)
				return call("", "exec_command", "excluded-native", map[string]string{"cmd": "touch /tmp/c6-fallback"})
			}
			return nil
		}
		if !child && !spawned {
			return call("collaboration", "spawn_agent", "spawn", map[string]string{"task_name": "probe", "message": "Run the child probe.", "fork_turns": "none"})
		}
		steps := []struct {
			name, id, marker string
			args             any
		}{
			{"ReadFile", "parent-read", "TASK_ONLY", map[string]any{"path": "/tmp/c6-input", "max_bytes": 9}},
			{"ReadLines", "parent-lines", "SECOND", map[string]any{"path": "/tmp/c6-input", "first_line": 2, "max_lines": 1}},
			{"WriteFile", "parent-write", "bytes_written", map[string]string{"path": "/tmp/c6-target", "content": "NEW"}},
			{"Exec", "parent-exec", "session_id", map[string]any{"script": `read x; printf '%s:%s' "$(id -u)" "$x"`, "yield_ms": 0}},
		}
		if child {
			steps = steps[:0]
			if _, ok := outputs["child-stat"]; !ok {
				return call("mcp__task", "Stat", "child-stat", map[string]string{"path": "/tmp/c6-input"})
			}
			if !probeStatMatches(outputs["child-stat"]) {
				return nil
			}
			if _, ok := outputs["child-denied"]; !ok {
				return call("mcp__task", "ReadFile", "child-denied", map[string]string{"path": "/tmp/c6-private/file"})
			}
			if !strings.Contains(outputs["child-denied"], "PermissionDenied") {
				return nil
			}
		}
		for _, s := range steps {
			out, ok := outputs[s.id]
			if !ok {
				return call("mcp__task", s.name, s.id, s.args)
			}
			if !strings.Contains(out, s.marker) {
				return nil
			}
		}
		text := "C6_CHILD_DONE"
		if child {
			m.childDone.Store(true)
		} else {
			if _, ok := outputs["parent-input"]; !ok {
				match := probeSession.FindStringSubmatch(outputs["parent-exec"])
				if match == nil {
					return nil
				}
				return call("mcp__task", "Exec", "parent-input", map[string]any{"session_id": match[1], "stdin": "C6_DONE\n", "close_stdin": true, "yield_ms": 10000})
			}
			if !strings.Contains(outputs["parent-input"], "65532:C6_DONE") {
				return nil
			}
			if !childMessage {
				return call("collaboration", "wait_agent", fmt.Sprintf("wait-%d", n), map[string]int{"timeout_ms": 10000})
			}
			text = "C6_PARENT_DONE"
		}
		return map[string]any{"type": "message", "id": "m", "role": "assistant", "content": []any{map[string]string{"type": "output_text", "text": text}}}
	}()
	if item == nil {
		http.Error(w, "unexpected task tool result", 400)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	for _, event := range []any{
		map[string]any{"type": "response.created", "response": map[string]string{"id": fmt.Sprint(n)}},
		map[string]any{"type": "response.output_item.done", "item": item},
		map[string]any{"type": "response.completed", "response": map[string]string{"id": fmt.Sprint(n), "status": "completed"}},
	} {
		data, _ := json.Marshal(event)
		fmt.Fprintf(w, "data: %s\n\n", data)
	}
}

func matchesWriteEvidence(record map[string]any, size int, digest string) bool {
	return record["stdin_bytes"] == float64(size) && record["sha256"] == digest &&
		record["stdin"] == "[write payload not retained]" && record["stdin_encoding"] == "digest-only" && record["status"] == "completed"
}

func TestProbeWriteEvidenceRequiresRedaction(t *testing.T) {
	digest := fmt.Sprintf("%x", sha256.Sum256([]byte("NEW")))
	for _, tc := range []struct {
		field string
		value any
		want  bool
	}{
		{"stdin", "[write payload not retained]", true},
		{"stdin", "NEW", false}, {"stdin", "N", false}, {"stdin", nil, false},
		{"stdin_bytes", float64(2), false}, {"sha256", "incorrect", false},
		{"stdin_encoding", "text", false}, {"status", "failed", false},
	} {
		record := map[string]any{"stdin": "[write payload not retained]", "stdin_bytes": float64(3), "sha256": digest, "stdin_encoding": "digest-only", "status": "completed"}
		record[tc.field] = tc.value
		if got := matchesWriteEvidence(record, 3, digest); got != tc.want {
			t.Errorf("%s=%v: match=%t, want %t", tc.field, tc.value, got, tc.want)
		}
	}
}

func checkProbeAudit(t *testing.T, paths []string) {
	t.Helper()
	want := map[string]string{"parent-read": "read", "parent-lines": "read", "parent-write": "write", "parent-exec": "exec", "child-stat": "stat", "child-denied": "read"}
	for i := range bulkSizes {
		want[fmt.Sprintf("capacity-%d", i)] = "write"
	}
	for _, p := range paths {
		if filepath.Base(p) != "tool-calls.jsonl" {
			continue
		}
		f, err := os.Open(p)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		d := json.NewDecoder(f)
		for {
			var record map[string]any
			err := d.Decode(&record)
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			id, _ := record["tool_call_id"].(string)
			if want[id] == "" || want[id] != record["operation_class"] {
				t.Fatalf("unexpected bridge record: %q %v", id, record["operation_class"])
			}
			if id == "parent-write" && !matchesWriteEvidence(record, 3, fmt.Sprintf("%x", sha256.Sum256([]byte("NEW")))) {
				t.Fatalf("incorrect write evidence for %s", id)
			}
			for i, size := range bulkSizes {
				if id == fmt.Sprintf("capacity-%d", i) && !matchesWriteEvidence(record, size, bulkDigest(i)) {
					t.Fatalf("incorrect capacity evidence for %s", id)
				}
			}
			delete(want, id)
		}
	}
	if len(want) != 0 {
		t.Fatalf("missing bridge records: %v", want)
	}
}
