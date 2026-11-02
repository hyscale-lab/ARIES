package hermes

import (
	"errors"
	"fmt"
	"strings"

	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/harness"
)

// pluginProbe is Hermes's own probe of one configured MCP server,
// `hermes mcp test NAME`, run through mcpProbeLauncherPath with the MCP
// credentials the Gateway has. Hermes connects with the code its Gateway uses,
// which finds the command (also looking for npx, npm and node outside the
// server's PATH) and filters the environment, and lists the server's tools.
var pluginProbe = harness.PluginProbe{
	Harness: "Hermes",
	Command: func(name string) core.Command {
		return core.Command{Path: mcpProbeLauncherPath, Args: []string{name}}
	},
	Check: checkMCPTest,
}

// checkMCPTest reads the output of `hermes mcp test`. After a handshake it
// prints "✓ Connected (Nms)" and "✓ Tools discovered: N"; otherwise
// "✗ Connection failed (Nms): cause". It exits 0 either way (Hermes
// v2026.8.31), so the output decides.
func checkMCPTest(_ string, result core.CommandResult) error {
	var connected, listed bool
	for _, line := range strings.Split(result.Stdout, "\n") {
		line = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "✓✗"))
		switch {
		case strings.HasPrefix(line, "Connection failed"):
			return errors.New(line)
		case strings.HasPrefix(line, "Connected ("):
			connected = true
		case strings.HasPrefix(line, "Tools discovered:"):
			listed = true
		}
	}
	if result.ExitCode == 0 && connected && listed {
		return nil
	}
	return fmt.Errorf("hermes mcp test exited %d without reporting a connection: %s", result.ExitCode, harness.ProbeOutputTail(result))
}
