package qwenaudio

import (
	"slices"
	"strings"
	"testing"

	"github.com/hyscale-lab/aries/pkg/core"
)

func delegated() Launch {
	return Launch{
		Frontend:        Frontend{Provider: "openai", Model: "gpt-realtime-2.1"},
		Backend:         "hermes",
		BackendEnv:      []string{"HERMES_BIN=/opt/hermes/bin/hermes", "HERMES_WORKSPACE=/app"},
		PermissionMode:  "full",
		DataDir:         "/run/aries/qwaudio",
		Home:            "/run/aries/frontend",
		FrontendKeyPath: "/run/aries/hermes/frontend.key",
		AccessTokenPath: "/run/aries/hermes/gateway.key",
	}
}

func TestEnvironmentLeavesTheFrontendOnlyTalkingAndDelegating(t *testing.T) {
	environment, err := delegated().Environment()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"AGENT_PROTOCOL=hermes", "HERMES_WORKSPACE=/app", "QWEN_AUDIO_AGENT_BACKEND_PERMISSION_MODE=full",
		"QWEN_AUDIO_WEB_SEARCH_PROVIDER=none", "QWEN_AUDIO_KNOWLEDGE_TOOL_ENABLED=false", "QWEN_AUDIO_AGENT_COMPUTER_USE=false",
		"QWEN_AUDIO_SCHEDULE_TOOL_ENABLED=false", "QWEN_AUDIO_RECALL_TOOL_ENABLED=false", "QWEN_AUDIO_MEMORY_AUTO=off", "HOME=/run/aries/frontend",
		"QWAUDIO_CONFIG_DIR=/run/aries/qwaudio", "HOST=0.0.0.0", "PORT=3101",
		"QWEN_AUDIO_REALTIME_PROVIDER=openai", "QWEN_AUDIO_REALTIME_MODEL=gpt-realtime-2.1",
	} {
		if !slices.Contains(environment, want) {
			t.Errorf("environment lacks %q: %v", want, environment)
		}
	}
	for _, entry := range environment {
		if strings.HasPrefix(entry, "QWEN_AUDIO_REALTIME_API_KEY") || strings.HasPrefix(entry, "QWEN_AUDIO_GATEWAY_ACCESS_TOKEN") {
			t.Errorf("a secret is in the rendered environment: %q", entry)
		}
	}
	invalid := delegated()
	invalid.Frontend.Model = "a\nb"
	if _, err := invalid.Environment(); err == nil {
		t.Fatal("multi-line value accepted")
	}
	invalid = delegated()
	invalid.Backend = "claude"
	if _, err := invalid.Environment(); err == nil {
		t.Fatal("unsupported backend accepted")
	}
	invalid = delegated()
	invalid.BackendEnv = []string{"HERMES_WORKSPACE=/a\nb"}
	if _, err := invalid.Environment(); err == nil {
		t.Fatal("multi-line backend setting accepted")
	}
	invalid = delegated()
	invalid.PermissionMode = ""
	if _, err := invalid.Environment(); err == nil {
		t.Fatal("missing permission mode accepted")
	}
}

func TestLauncherTailReadsSecretsFromFilesAndStartsRelaysForFrontendDirect(t *testing.T) {
	tail, err := delegated().LauncherTail()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(tail), `QWEN_AUDIO_REALTIME_API_KEY="$(cat '/run/aries/hermes/frontend.key')"`) || !strings.HasSuffix(string(tail), "exec qwenaudio gateway --lan\n") || strings.Contains(string(tail), "node ") {
		t.Fatalf("delegated tail:\n%s", tail)
	}
	direct := delegated()
	direct.Backend = "none"
	forwards, err := Forwards([]core.MCPServerConfig{{Name: "fdbv3", URL: "http://172.18.0.5:8765/mcp"}})
	if err != nil {
		t.Fatal(err)
	}
	direct.Forwards, direct.ForwarderPath, direct.MCPScriptPath, direct.MCPConfigPath, direct.ToolTimeoutSecs = forwards, "/run/aries/forward.js", "/run/aries/mcp.js", "/run/aries/qwaudio/mcp.json", 30
	tail, err = direct.LauncherTail()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"node '/run/aries/forward.js' 18100=172.18.0.5:8765 &", "node '/run/aries/mcp.js' '/run/aries/qwaudio/mcp.json' 30000 fdbv3=18100/mcp"} {
		if !strings.Contains(string(tail), want) {
			t.Errorf("frontend-direct tail lacks %q:\n%s", want, tail)
		}
	}
	environment, err := direct.Environment()
	if err != nil || !slices.Contains(environment, "QWEN_AUDIO_FRONTEND_MCP_CONFIG=/run/aries/qwaudio/mcp.json") || !slices.Contains(environment, "AGENT_PROTOCOL=none") {
		t.Fatalf("frontend-direct environment %v, %v", environment, err)
	}
}
