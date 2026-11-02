package openclaw

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/harness"
)

// pluginProbe is OpenClaw's own probe of one configured MCP server,
// `openclaw mcp probe NAME --json`, run through the launcher that exports the
// Gateway's credentials. OpenClaw connects with the session MCP runtime its
// agent uses and lists the server's tools.
var pluginProbe = harness.PluginProbe{
	Harness: "OpenClaw",
	Command: func(name string) core.Command {
		return core.Command{Path: launcherPath, Args: []string{"openclaw", "mcp", "probe", name, "--json"}}
	},
	Check: checkMCPProbe,
}

// mcpProbeResult is the part of `openclaw mcp probe --json` that tells
// whether a server completed its handshake.
type mcpProbeResult struct {
	Servers     map[string]json.RawMessage `json:"servers"`
	Diagnostics []struct {
		ServerName string `json:"serverName"`
		Message    string `json:"message"`
	} `json:"diagnostics"`
}

// checkMCPProbe reads `openclaw mcp probe NAME --json`. A server that
// completed its handshake is listed under servers; one that did not is left
// out and described in diagnostics. The command exits 0 either way (OpenClaw
// 2026.7.1), so the JSON decides, as OpenClaw's own `mcp add` probe does.
func checkMCPProbe(name string, result core.CommandResult) error {
	if result.ExitCode != 0 {
		return fmt.Errorf("openclaw mcp probe exited %d: %s", result.ExitCode, harness.ProbeOutputTail(result))
	}
	start := strings.Index(result.Stdout, "{")
	if start < 0 {
		return fmt.Errorf("openclaw mcp probe printed no JSON: %s", harness.ProbeOutputTail(result))
	}
	var probe mcpProbeResult
	if err := json.NewDecoder(strings.NewReader(result.Stdout[start:])).Decode(&probe); err != nil {
		return fmt.Errorf("read openclaw mcp probe output: %w", err)
	}
	for _, diagnostic := range probe.Diagnostics {
		if diagnostic.ServerName == name {
			return errors.New(diagnostic.Message)
		}
	}
	if _, ok := probe.Servers[name]; !ok {
		return errors.New("openclaw mcp probe did not list the server")
	}
	return nil
}
