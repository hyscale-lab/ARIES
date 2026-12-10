//go:build integration

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/hyscale-lab/aries/internal/app"
	"github.com/hyscale-lab/aries/pkg/config"
	"github.com/hyscale-lab/aries/pkg/core"
	adapter "github.com/hyscale-lab/aries/pkg/harness/codex/mcp"
	"github.com/hyscale-lab/aries/pkg/runner"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sirupsen/logrus"
)

type observedBridge struct {
	app.SharedBridge
	session chan<- runner.ToolBridge
}

func (b observedBridge) NewSession(root string) (runner.ToolBridge, error) {
	session, err := b.SharedBridge.NewSession(root)
	if err == nil {
		b.session <- session
	}
	return session, err
}

// Keep the same grant that the Runner uses. Stop it while Codex waits for input.
func captureGrant(w *app.Wiring) func(context.Context) error {
	session := make(chan runner.ToolBridge, 1)
	create := w.NewInfrastructure
	w.NewInfrastructure = func(cfg config.Config, run, root string, log *logrus.Logger) (*app.RunInfrastructure, error) {
		infra, err := create(cfg, run, root, log)
		if err != nil {
			return nil, err
		}
		createBridge := infra.NewBridge
		infra.NewBridge = func(p core.RuntimePlacement) (app.SharedBridge, error) {
			service, err := createBridge(p)
			if err != nil {
				return nil, err
			}
			return observedBridge{service, session}, nil
		}
		return infra, nil
	}
	return func(ctx context.Context) error {
		select {
		case bridge := <-session:
			return bridge.Stop(ctx)
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// Check the listener before the Runner removes the harness network namespace.
type observedHarness struct {
	runner.AgentHarness
	afterRun func(context.Context) error
}

func (h observedHarness) Run(ctx context.Context, instruction string) (core.HarnessResult, error) {
	result, err := h.AgentHarness.Run(ctx, instruction)
	return result, errors.Join(err, h.afterRun(ctx))
}

func checkAfterAdapterLoss(w *app.Wiring, model *scriptedResponses, probe func(context.Context) error) {
	create := w.NewHarness
	w.NewHarness = func(c config.Config, root string, read func(string) ([]byte, bool), log *logrus.Logger) (app.HarnessInstance, error) {
		instance, err := create(c, root, read, log)
		if err == nil {
			instance.Harness = observedHarness{instance.Harness, func(ctx context.Context) error {
				err := probe(ctx)
				model.refused.Store(err == nil)
				return err
			}}
		}
		return instance, err
	}
}

func TestCodexMCPAfterAdapterLoss(t *testing.T) {
	if os.Getenv("ARIES_C6_INSIDE") != "1" {
		t.Skip("only inside the managed acceptance harness")
	}
	addr := fmt.Sprintf("127.0.0.1:%d", adapter.LoopbackPort)
	conn, err := net.DialTimeout("tcp4", addr, time.Second)
	if err == nil {
		conn.Close()
		t.Fatal("adapter still accepts connections")
	}
	if !errors.Is(err, syscall.ECONNREFUSED) {
		t.Fatalf("expected connection refusal: %v", err)
	}
	if _, err := os.Stat("/tmp/c6-fallback"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("native fallback marker is not absent from the harness")
	}
}

func TestCodexMCPDisconnectClient(t *testing.T) {
	if os.Getenv("ARIES_C6_INSIDE") != "1" {
		t.Skip("only inside the managed acceptance harness")
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "disconnect-probe", Version: "1"}, nil)
	session, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: fmt.Sprintf("http://127.0.0.1:%d/mcp", adapter.LoopbackPort)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	call := func(id string, args map[string]any) (string, bool) {
		result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "Exec", Arguments: args, Meta: mcp.Meta{"callId": id}})
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Content) != 1 {
			t.Fatalf("%s: unexpected result: %v", id, result.Content)
		}
		return result.Content[0].(*mcp.TextContent).Text, result.IsError
	}
	if text, failed := call("foreign-handle", map[string]any{"session_id": os.Getenv("ARIES_C6_PARENT")}); !failed || !strings.Contains(text, "unknown command session") {
		t.Fatalf("foreign handle: %s", text)
	}
	text, failed := call("live-child", map[string]any{"script": `echo child >> /tmp/c6-child; printf READY; read x && printf '%s' "$x"; read y`, "yield_ms": 5000})
	match := probeSession.FindStringSubmatch(text)
	if failed || match == nil || !strings.Contains(text, "READY") {
		t.Fatalf("second client did not yield with live work: %s", text)
	}
	text, failed = call("child-liveness", map[string]any{"session_id": match[1], "stdin": "STILL_LIVE\n", "yield_ms": 1000})
	var live struct {
		Stdout    string
		SessionID string `json:"session_id"`
	}
	if failed || json.Unmarshal([]byte(text), &live) != nil || live.Stdout != "STILL_LIVE" || live.SessionID != match[1] {
		t.Fatalf("child did not acknowledge input and yield before disconnect: %s", text)
	}
	closeStart := time.Now().UTC()
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}
	fmt.Println("disconnect-start=" + closeStart.Format(time.RFC3339Nano))
}

func checkLiveRevocation(t *testing.T, task core.TaskResult, model *scriptedResponses) {
	t.Helper()
	revokeStart := model.revoked.Load()
	if !model.refused.Load() || revokeStart == nil || model.turn.Load() != 3 || task.Harness.Status != core.StatusFailed || task.Harness.FinalResponse != "" ||
		task.Harness.Error != "Codex exec exited with status 1" || task.Error != "run harness: "+task.Harness.Error || !task.Isolation.HarnessStopped || !task.Isolation.BridgeRevoked || task.Evaluation.Score != 1 || task.Cleanup.Status != core.StatusSucceeded {
		t.Fatalf("live revocation failed: turns=%d revoked=%t refused=%t result=%+v", model.turn.Load(), revokeStart != nil, model.refused.Load(), task)
	}
	var disconnected bool
	for _, path := range task.Harness.LogPaths {
		if filepath.Base(path) == "stderr.log" {
			data, err := os.ReadFile(path)
			disconnected = err == nil && strings.Contains(string(data), "task bridge disconnected")
		}
	}
	if !disconnected {
		t.Fatal("adapter did not report loss of its grant connection")
	}
	log, err := os.ReadFile(filepath.Join(model.evidence, "TestCodexMCPDisconnectClient.log"))
	if err != nil {
		t.Fatal(err)
	}
	_, after, found := strings.Cut(string(log), "\ndisconnect-start=")
	stamp, _, _ := strings.Cut(after, "\n")
	closeStart, err := time.Parse(time.RFC3339Nano, stamp)
	if !found || err != nil || !closeStart.Before(*revokeStart) {
		t.Fatalf("invalid disconnect timestamp %q (grant Stop: %s)", stamp, revokeStart)
	}
	want := map[string]bool{"live-parent": true, "live-child": true}
	for _, path := range task.ToolLogPaths {
		if filepath.Base(path) != "tool-calls.jsonl" {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			var record map[string]any
			if err := json.Unmarshal([]byte(line), &record); err != nil {
				t.Fatal(err)
			}
			id, _ := record["tool_call_id"].(string)
			if !want[id] || record["operation_class"] != "exec" || record["status"] != "canceled" {
				t.Fatalf("unexpected sealed record: id=%q operation=%v status=%v", id, record["operation_class"], record["status"])
			}
			// Docker and local k3d share the Runner's host clock. A later
			// cancellation could come from revocation instead of MCP DELETE.
			stamp, _ := record["timestamp"].(string)
			end, err := time.Parse(time.RFC3339Nano, stamp)
			if err != nil || end.Before(closeStart) || (id == "live-child") != end.Before(*revokeStart) {
				t.Fatalf("unexpected cancellation time: %s %s, disconnect began at %s, grant Stop began at %s", id, stamp, closeStart, revokeStart)
			}
			delete(want, id)
		}
	}
	if len(want) != 0 {
		t.Fatalf("missing sealed records: %v", want)
	}
}
