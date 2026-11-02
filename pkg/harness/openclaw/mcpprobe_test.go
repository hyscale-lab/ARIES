package openclaw

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/harness"
)

// Output of `openclaw mcp probe NAME --json` in the pinned image (2026.7.1)
// on the VM, against the aries-probe server and against a missing command.
const (
	mcpProbeConnected = `{
  "generatedAt": "2026-12-08T12:18:07.941Z",
  "servers": {
    "aries-probe": {
      "launch": "node /run/aries/plugins/aries-probe/server.mjs",
      "tools": 1,
      "requestTimeoutMs": 60000
    }
  },
  "tools": [
    "aries-probe__aries_plugin_probe"
  ],
  "diagnostics": []
}
`
	mcpProbeMissing = `{
  "generatedAt": "2026-12-08T12:18:11.848Z",
  "servers": {},
  "tools": [],
  "diagnostics": [
    {
      "serverName": "aries-probe",
      "safeServerName": "aries-probe",
      "launchSummary": "no-such-command-aries",
      "message": "Error: write EPIPE"
    }
  ]
}
`
)

func TestCheckMCPProbeReadsOpenClawJSON(t *testing.T) {
	if err := checkMCPProbe("aries-probe", core.CommandResult{Stdout: mcpProbeConnected}); err != nil {
		t.Fatalf("connected: %v", err)
	}
	if err := checkMCPProbe("aries-probe", core.CommandResult{Stdout: mcpProbeMissing}); err == nil || err.Error() != "Error: write EPIPE" {
		t.Fatalf("missing: %v", err)
	}
	// A line OpenClaw prints before the JSON does not hide it.
	if err := checkMCPProbe("aries-probe", core.CommandResult{Stdout: "[plugins] loaded 3 plugins\n" + mcpProbeConnected}); err != nil {
		t.Fatalf("connected after a log line: %v", err)
	}
	for name, test := range map[string]struct {
		result core.CommandResult
		want   string
	}{
		"other server":  {core.CommandResult{Stdout: strings.ReplaceAll(mcpProbeConnected, `"aries-probe": {`, `"other": {`)}, "did not list the server"},
		"failed to run": {core.CommandResult{ExitCode: 1, Stderr: "Error: unknown command 'probe'\n"}, "exited 1: Error: unknown command 'probe'"},
		"no JSON":       {core.CommandResult{Stdout: "MCP probe (/run/aries/openclaw.json):\n"}, "printed no JSON"},
		"broken JSON":   {core.CommandResult{Stdout: `{"servers": `}, "read openclaw mcp probe output"},
	} {
		if err := checkMCPProbe("aries-probe", test.result); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: %v, want %q", name, err, test.want)
		}
	}
}

func probePluginManager(t *testing.T, fake *fakeDeployment) *Manager {
	t.Helper()
	plugin := harness.Plugin{
		Name: "aries-probe", Version: "0.0.1", Source: "path /plugins/aries-probe", TreeSHA256: strings.Repeat("a", 64),
		Files:      []harness.PluginFile{{Path: "server.mjs", Content: []byte("// server\n")}},
		MCPServers: []core.MCPServerConfig{{Name: "aries-probe", Command: "node", Args: []string{"/run/aries/plugins/aries-probe/server.mjs"}}},
	}
	manager, err := New(Options{Runtime: harness.RuntimeOptions{
		Deployment:   fake,
		Image:        testOpenClawImage,
		OutputDir:    t.TempDir(),
		StartTimeout: time.Second,
		AgentTimeout: time.Second,
		APIKeyLookup: func(string) ([]byte, bool) { return []byte("model-secret"), true },
	}, Common: harness.Options{Plugins: []harness.Plugin{plugin}}})
	if err != nil {
		t.Fatal(err)
	}
	manager.newID = func() (string, error) { return "attempt", nil }
	manager.newGateway = func(string, []byte) (gatewayConnection, error) { return &stubGateway{}, nil }
	return manager
}

func probeRequest(t *testing.T) core.HarnessRequest {
	return core.HarnessRequest{Connectivity: core.HarnessConnectivity{SearchURL: "http://search.example:8123", Placement: core.RuntimePlacement{AttachmentID: "aries-net-test"}}, RunID: "run-1", TaskID: "fix-git", Endpoint: endpointFiles(t), Model: testModel()}
}

// The probe runs once the gateway is ready, through the launcher that exports
// the gateway's credentials, for each plugin command server.
func TestStartProbesPluginServersOnceReady(t *testing.T) {
	fake := newFakeDeployment()
	fake.probeStdout = mcpProbeConnected
	manager := probePluginManager(t, fake)
	if err := manager.Start(context.Background(), probeRequest(t)); err != nil {
		t.Fatal(err)
	}
	defer manager.Stop(context.Background())
	var probes []core.Command
	for _, command := range fake.execs {
		if command.Path == launcherPath {
			probes = append(probes, command)
		}
	}
	if len(probes) != 1 || !slices.Equal(probes[0].Args, []string{"openclaw", "mcp", "probe", "aries-probe", "--json"}) {
		t.Fatalf("probes = %#v", probes)
	}
}

func TestStartFailsWhenAPluginServerDoesNotConnect(t *testing.T) {
	fake := newFakeDeployment()
	fake.probeStdout = mcpProbeMissing
	manager := probePluginManager(t, fake)
	err := manager.Start(context.Background(), probeRequest(t))
	if err == nil || !strings.Contains(err.Error(), `plugin "aries-probe" MCP server "aries-probe" did not complete an MCP handshake in OpenClaw: Error: write EPIPE`) {
		t.Fatalf("Start = %v", err)
	}
	if !fake.removed {
		t.Fatal("the harness container was left after a failed probe")
	}
}
