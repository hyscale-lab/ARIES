package dsh

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/harness"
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
