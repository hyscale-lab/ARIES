package hermes

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/harness"
)

// Output of `hermes mcp test` in the pinned image (v2026.8.31) on the VM,
// against the aries-probe server and against a command that does not exist.
const (
	mcpTestConnected = "\n  Testing 'aries-probe'...\n  Transport: stdio → node\n  Auth: none\n  ✓ Connected (1870ms)\n  ✓ Tools discovered: 1\n    aries_plugin_probe                   Return the ARIES probe marker. Takes no arguments.\n\n"
	mcpTestFailed    = "\n  Testing 'missing'...\n  Transport: stdio → no-such-command-aries\n  Auth: none\n  ✗ Connection failed (8949ms): Connection closed\n\n"
)

func TestCheckMCPTestReadsHermesOutput(t *testing.T) {
	if err := checkMCPTest("aries-probe", core.CommandResult{Stdout: mcpTestConnected}); err != nil {
		t.Fatalf("connected: %v", err)
	}
	if err := checkMCPTest("missing", core.CommandResult{Stdout: mcpTestFailed}); err == nil || err.Error() != "Connection failed (8949ms): Connection closed" {
		t.Fatalf("failed: %v", err)
	}
	for name, result := range map[string]core.CommandResult{
		"not configured": {Stdout: "\n  ✗ Server 'x' not found in config.\n"},
		"crashed":        {ExitCode: 1, Stderr: "Traceback (most recent call last):\nPermissionError: [Errno 13] Permission denied: '/run/aries/hermes/cron'\n"},
		"no tool list":   {Stdout: "  ✓ Connected (5ms)\n"},
		"silent":         {},
	} {
		if err := checkMCPTest("x", result); err == nil || !strings.Contains(err.Error(), "without reporting a connection") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestMCPProbeLauncherExportsTheGatewaysMCPCredentials(t *testing.T) {
	probe := string(mcpProbeLauncherScript("NOTES_API_KEY"))
	exports := mcpSecretExports([]string{"NOTES_API_KEY"})
	if !strings.HasPrefix(probe, "#!/bin/sh\nset -eu\n") || !strings.Contains(probe, exports) || !strings.HasSuffix(probe, "exec hermes mcp test \"$1\"\n") {
		t.Fatalf("probe launcher:\n%s", probe)
	}
	if !strings.Contains(exports, "NOTES_API_KEY=\"$(cat /run/aries/hermes/mcp_NOTES_API_KEY.key)\"\nexport NOTES_API_KEY\n") {
		t.Fatalf("exports:\n%s", exports)
	}
	if gateway := string(gatewayLauncherScript("MODEL_KEY", false, "NOTES_API_KEY")); !strings.Contains(gateway, exports) {
		t.Fatalf("the Gateway launcher exports differently:\n%s", gateway)
	}
	if strings.Contains(probe, "MODEL_KEY") || strings.Contains(probe, "API_SERVER_KEY") {
		t.Fatalf("the probe launcher exports more than the MCP credentials:\n%s", probe)
	}
}

func probePluginManager(t *testing.T, fake *fakeDeployment) *Manager {
	t.Helper()
	t.Cleanup(fake.closeGateway)
	plugin := harness.Plugin{
		Name: "aries-probe", Version: "0.0.1", Source: "path /plugins/aries-probe", TreeSHA256: strings.Repeat("a", 64),
		Files:      []harness.PluginFile{{Path: "server.mjs", Content: []byte("// server\n")}},
		MCPServers: []core.MCPServerConfig{{Name: "aries-probe", Command: "node", Args: []string{"/run/aries/plugins/aries-probe/server.mjs"}}},
	}
	manager, err := New(Options{Runtime: harness.RuntimeOptions{
		Deployment:   fake,
		Image:        testHermesImage,
		OutputDir:    t.TempDir(),
		StartTimeout: 2 * time.Second,
		AgentTimeout: 2 * time.Second,
		APIKeyLookup: func(string) ([]byte, bool) { return []byte("model-secret"), true },
	}, Common: harness.Options{Plugins: []harness.Plugin{plugin}}})
	if err != nil {
		t.Fatal(err)
	}
	manager.newID = func() (string, error) { return "attempt", nil }
	return manager
}

// The probe runs once the Gateway is ready, through the staged launcher, for
// each plugin command server.
func TestStartProbesPluginServersOnceReady(t *testing.T) {
	fake := newFakeDeployment(t)
	manager := probePluginManager(t, fake)
	if err := manager.Start(context.Background(), testRequest(t)); err != nil {
		t.Fatal(err)
	}
	defer manager.Stop(context.Background())
	var probes []core.Command
	for _, command := range fake.execs {
		if command.Path == mcpProbeLauncherPath {
			probes = append(probes, command)
		}
	}
	if len(probes) != 1 || len(probes[0].Args) != 1 || probes[0].Args[0] != "aries-probe" {
		t.Fatalf("probes = %#v", probes)
	}
	if header, ok := archiveEntries(t, fake.archive)[strings.TrimPrefix(mcpProbeLauncherPath, "/")]; !ok || header.Mode != 0o555 {
		t.Fatalf("probe launcher staged: %v", ok)
	}
}

func TestStartFailsWhenAPluginServerDoesNotConnect(t *testing.T) {
	fake := newFakeDeployment(t)
	fake.probeStdout = mcpTestFailed
	manager := probePluginManager(t, fake)
	err := manager.Start(context.Background(), testRequest(t))
	if err == nil || !strings.Contains(err.Error(), `plugin "aries-probe" MCP server "aries-probe" did not complete an MCP handshake in Hermes: Connection failed (8949ms): Connection closed`) {
		t.Fatalf("Start = %v", err)
	}
	if !fake.removed {
		t.Fatal("the harness container was left after a failed probe")
	}
}

// A run without plugin command servers stages no probe launcher.
func TestStartStagesNoProbeLauncherWithoutPlugins(t *testing.T) {
	fake := newFakeDeployment(t)
	manager := newTestManager(t, fake, []byte("model-secret"))
	if err := manager.Start(context.Background(), testRequest(t)); err != nil {
		t.Fatal(err)
	}
	defer manager.Stop(context.Background())
	if _, ok := archiveEntries(t, fake.archive)[strings.TrimPrefix(mcpProbeLauncherPath, "/")]; ok {
		t.Fatal("probe launcher staged without plugins")
	}
}
