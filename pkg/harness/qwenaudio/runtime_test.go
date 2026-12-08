package qwenaudio

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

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
	quoted := delegated()
	quoted.BackendEnv = []string{"HERMES_WORKSPACE=/tmp/o'neil"}
	if environment, err := quoted.Environment(); err != nil || !slices.Contains(environment, "HERMES_WORKSPACE=/tmp/o'neil") {
		t.Fatalf("a workdir with an apostrophe was refused: %v", err)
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
	direct.Forwards, direct.ForwarderPath, direct.MCPScriptPath, direct.MCPConfigPath = forwards, "/run/aries/forward.js", "/run/aries/mcp.js", "/run/aries/qwaudio/mcp.json"
	tail, err = direct.LauncherTail()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"node '/run/aries/forward.js' '18100=172.18.0.5:8765' &", "node '/run/aries/mcp.js' '/run/aries/qwaudio/mcp.json' 'fdbv3=30000=18100/mcp'"} {
		if !strings.Contains(string(tail), want) {
			t.Errorf("frontend-direct tail lacks %q:\n%s", want, tail)
		}
	}
	environment, err := direct.Environment()
	if err != nil || !slices.Contains(environment, "QWEN_AUDIO_FRONTEND_MCP_CONFIG=/run/aries/qwaudio/mcp.json") || !slices.Contains(environment, "AGENT_PROTOCOL=none") {
		t.Fatalf("frontend-direct environment %v, %v", environment, err)
	}
}

// The launcher tail runs under /bin/sh: every argument must reach node as one
// word, even a route the shell would otherwise parse.
func TestLauncherTailPassesEachArgumentAsOneShellWord(t *testing.T) {
	dir := t.TempDir()
	record := filepath.Join(dir, "calls")
	// One printf per call, so the background relay and discovery stubs
	// append whole records.
	stub := "#!/bin/sh\nprintf '%s\\n' \"$0\" \"$@\" -- >> " + ShellQuote(record) + "\n"
	for _, name := range []string{"node", "qwenaudio"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(stub), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"frontend.key", "gateway.key"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("secret"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	forwards, err := Forwards([]core.MCPServerConfig{{Name: "fdbv3", URL: "http://172.18.0.5:8765/tools(v1)/mcp", TimeoutSeconds: 12}})
	if err != nil {
		t.Fatal(err)
	}
	direct := delegated()
	direct.Backend = "none"
	direct.FrontendKeyPath, direct.AccessTokenPath = filepath.Join(dir, "frontend.key"), filepath.Join(dir, "gateway.key")
	direct.Forwards, direct.ForwarderPath, direct.MCPScriptPath, direct.MCPConfigPath = forwards, "/run/aries/forward.js", "/run/aries/mcp.js", "/run/aries/qwaudio/mcp.json"
	tail, err := direct.LauncherTail()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/bin/sh", "-c", "set -eu\n"+string(tail))
	cmd.Env = append(os.Environ(), "PATH="+dir+":/usr/bin:/bin")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("launcher failed: %v\n%s\n%s", err, output, tail)
	}
	var calls string
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		data, _ := os.ReadFile(record)
		if calls = string(data); strings.Count(calls, "--\n") == 3 {
			break
		}
	}
	for _, want := range []string{
		dir + "/node\n/run/aries/forward.js\n18100=172.18.0.5:8765\n--\n",
		dir + "/node\n/run/aries/mcp.js\n/run/aries/qwaudio/mcp.json\nfdbv3=12000=18100/tools(v1)/mcp\n--\n",
		dir + "/qwenaudio\ngateway\n--lan\n--\n",
	} {
		if !strings.Contains(calls, want) {
			t.Errorf("calls lack %q:\n%s", want, calls)
		}
	}
}

func TestLauncherTailRefusesATimeoutTheGatewayRejects(t *testing.T) {
	direct := delegated()
	direct.Backend = "none"
	direct.Forwards = []Forward{{Name: "fdbv3", LocalPort: 18100, Target: "h:1", Path: "/mcp", TimeoutMs: 60000}}
	direct.ForwarderPath, direct.MCPScriptPath, direct.MCPConfigPath = "/f.js", "/m.js", "/c.json"
	if _, err := direct.LauncherTail(); err == nil {
		t.Fatal("a 60000 ms tool timeout was accepted")
	}
}

func TestShellQuoteKeepsQuotes(t *testing.T) {
	out, err := exec.Command("/bin/sh", "-c", "printf %s "+ShellQuote(`it's $(x) "y"`)).Output()
	if err != nil || string(out) != `it's $(x) "y"` {
		t.Fatalf("quoted value = %q, %v", out, err)
	}
}
