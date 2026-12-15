package dsh

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/deployment"
	"github.com/hyscale-lab/aries/pkg/harness"
	"github.com/hyscale-lab/aries/pkg/harness/qwenaudio"
)

func renderTestConfig(t *testing.T, tools taskTools) ([]map[string]any, error) {
	t.Helper()
	model := core.ModelConfig{Provider: "openai", Model: "test-model", BaseURL: "http://model.local/v1", APIKeyEnv: "TEST_KEY"}
	endpoint := core.ToolEndpoint{Protocol: "ssh", Username: "aries", Address: "10.0.0.2:2222", Workdir: "/workspace"}
	content, err := renderConfig(model, harness.Options{SubagentsEnabled: true}, endpoint, strings.Repeat("a", 64), tools)
	if err != nil {
		return nil, err
	}
	var rows []map[string]any
	if err := json.Unmarshal(content, &rows); err != nil {
		t.Fatal(err)
	}
	return rows, nil
}

func disabledRows(rows []map[string]any) map[string]bool {
	disabled := map[string]bool{}
	for _, row := range rows {
		if id, ok := row["id"].(string); ok && row["disabled"] == true {
			disabled[id] = true
		}
	}
	return disabled
}

func mcpRows(rows []map[string]any) []map[string]any {
	var servers []map[string]any
	for _, row := range rows {
		inserted, _ := row["insert"].([]any)
		for _, entry := range inserted {
			if entry, ok := entry.(map[string]any); ok && entry["name"] == "@deepseek-ai/dsh-mcp-client" {
				servers = append(servers, entry)
			}
		}
	}
	return servers
}

func TestRenderConfigAddsTaskMCPServersAndWithholdsSandboxTools(t *testing.T) {
	rows, err := renderTestConfig(t, taskTools{
		MCPServers:     []core.MCPServerConfig{{Name: "fdbv3", URL: "http://10.0.0.3:8400/mcp", Transport: "streamable-http", TimeoutSeconds: 30, Headers: map[string]string{"X-Task": "travel"}}},
		NoSandboxTools: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	servers := mcpRows(rows)
	if len(servers) != 1 || servers[0]["id"] != "mcp-fdbv3" {
		t.Fatalf("MCP rows = %#v", servers)
	}
	config := servers[0]["config"].(map[string]any)
	if config["serverName"] != "fdbv3" || config["transport"] != "streamable-http" || config["url"] != "http://10.0.0.3:8400/mcp" ||
		config["failOnStartupError"] != true || config["toolCallTimeoutMs"] != float64(30000) || config["headers"].(map[string]any)["X-Task"] != "travel" {
		t.Fatalf("MCP config = %#v", config)
	}
	disabled := disabledRows(rows)
	for _, id := range sandboxToolRows {
		if !disabled[id] {
			t.Errorf("sandbox tool %s stays enabled for a task without sandbox tools", id)
		}
	}
	// The SSH services stay: the native runner still requires them.
	for _, id := range []string{"tool-web", "fs-ssh", "subprocess-ssh"} {
		if disabled[id] {
			t.Errorf("%s was disabled", id)
		}
	}
}

func TestRenderConfigKeepsSandboxToolsByDefault(t *testing.T) {
	rows, err := renderTestConfig(t, taskTools{})
	if err != nil {
		t.Fatal(err)
	}
	if servers := mcpRows(rows); len(servers) != 0 {
		t.Fatalf("MCP rows without task servers: %#v", servers)
	}
	disabled := disabledRows(rows)
	for _, id := range sandboxToolRows {
		if disabled[id] {
			t.Errorf("sandbox tool %s disabled for an ordinary task", id)
		}
	}
}

func TestRenderConfigRefusesTaskMCPServersDSHCannotUse(t *testing.T) {
	for name, server := range map[string]core.MCPServerConfig{
		"command server": {Name: "local", Command: "npx"},
		"sse":            {Name: "events", URL: "http://10.0.0.3:8400/sse", Transport: "sse"},
		"bad name":       {Name: "fdb.v3", URL: "http://10.0.0.3:8400/mcp"},
		"secret env":     {Name: "fdbv3", URL: "http://10.0.0.3:8400/mcp", SecretEnv: map[string]string{"TOKEN": "HOST_TOKEN"}},
	} {
		if _, err := renderTestConfig(t, taskTools{MCPServers: []core.MCPServerConfig{server}}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestRenderConfigForTheACPProfileSelectsItsModelAndKeepsTheTools(t *testing.T) {
	model := core.ModelConfig{Provider: "openai", Model: "test-model", BaseURL: "http://model.local/v1", APIKeyEnv: "TEST_KEY"}
	endpoint := core.ToolEndpoint{Protocol: "ssh", Username: "aries", Address: "10.0.0.2:2222", Workdir: "/workspace"}
	content, err := renderConfig(model, harness.Options{Mode: ModeVoiceFrontend, SubagentsEnabled: true}, endpoint, strings.Repeat("a", 64),
		taskTools{MCPServers: []core.MCPServerConfig{{Name: "fdbv3", URL: "http://10.0.0.3:8400/mcp"}}, NoSandboxTools: true})
	if err != nil {
		t.Fatal(err)
	}
	text := string(content)
	if strings.Contains(text, "headless-runner") || strings.Contains(text, `"ARIES_MODEL_API_KEY"`) || !strings.Contains(text, `"`+frontendModelKeyEnv+`"`) {
		t.Fatalf("ACP config keeps headless settings: %s", text)
	}
	var rows []map[string]any
	if err := json.Unmarshal(content, &rows); err != nil {
		t.Fatal(err)
	}
	acp := false
	for _, row := range rows {
		if row["id"] != "acp" {
			continue
		}
		acp = true
		config := row["config"].(map[string]any)
		inject := fmt.Sprint(row["inject"])
		if config["provider"] != "openai" || config["model"] != "test-model" || !strings.Contains(inject, "acpAppStartup") || !strings.Contains(inject, "subprocess") {
			t.Fatalf("acp row = %#v", row)
		}
	}
	if !acp || len(mcpRows(rows)) != 1 || !disabledRows(rows)["tool-bash"] {
		t.Fatalf("ACP config lacks the acp row, the task's server or the tool restriction: %s", text)
	}
}

// unusedDeployment satisfies the constructor; these tests never reach it.
type unusedDeployment struct{ deployment.Deployment }

func testRuntimeOptions(t *testing.T) harness.RuntimeOptions {
	return harness.RuntimeOptions{Deployment: unusedDeployment{}, Image: "aries-local/dsh:0.2.0-rc.2-test", OutputDir: t.TempDir()}
}

func TestNewAcceptsVoiceFrontendOnlyWithItsOptions(t *testing.T) {
	if _, err := New(Options{Runtime: testRuntimeOptions(t), Common: harness.Options{Mode: "realtime"}}); err == nil || !strings.Contains(err.Error(), "agent or voice-frontend") {
		t.Fatalf("realtime mode: %v", err)
	}
	if _, err := New(Options{Runtime: testRuntimeOptions(t), VoiceFrontend: qwenaudio.Options{Condition: qwenaudio.Delegated}}); err == nil || !strings.Contains(err.Error(), "require voice-frontend mode") {
		t.Fatalf("voice-frontend options in agent mode: %v", err)
	}
	if _, err := New(Options{Runtime: testRuntimeOptions(t)}); err != nil {
		t.Fatalf("agent mode: %v", err)
	}
}

func TestAgentModeRefusesTaskAudio(t *testing.T) {
	manager, err := New(Options{Runtime: testRuntimeOptions(t)})
	if err != nil {
		t.Fatal(err)
	}
	err = manager.Start(context.Background(), core.HarnessRequest{RunID: "run-1", TaskID: "task-1", Audio: &core.AudioInput{Path: "/data/input.wav"}})
	if err == nil || !strings.Contains(err.Error(), "does not accept audio") {
		t.Fatalf("a spoken task reached DSH's agent mode: %v", err)
	}
}

func TestFrontendLauncherWaitsForStagingAndExportsTheKeyByItsDSHName(t *testing.T) {
	launch := &qwenaudio.Launch{
		Frontend: qwenaudio.Frontend{Provider: "openai", Model: "gpt-realtime-2.1"}, Backend: "deepseek",
		BackendEnv: []string{"DEEPSEEK_HARNESS_BIN=" + dshPath, "DEEPSEEK_HARNESS_WORKSPACE=/workspace"}, PermissionMode: "full",
		DataDir: frontendConfigDir, Home: frontendRoot, FrontendKeyPath: frontendKeyPath, AccessTokenPath: gatewayKeyPath,
	}
	environment, err := launch.Environment()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(environment, "AGENT_PROTOCOL=deepseek") || !slices.Contains(environment, "DEEPSEEK_HARNESS_BIN="+dshPath) {
		t.Fatalf("Gateway environment = %v", environment)
	}
	script, err := frontendLauncher(launch, "/work space")
	if err != nil {
		t.Fatal(err)
	}
	text := string(script)
	ready := strings.Index(text, frontendReadyPath)
	gateway := strings.Index(text, "exec qwenaudio gateway")
	if ready < 0 || gateway < ready || !strings.Contains(text, "export "+frontendModelKeyEnv) || !strings.Contains(text, `profiles/acp/node_modules`) || !strings.Contains(text, `'/work space'`) {
		t.Fatalf("launcher:\n%s", text)
	}
}
