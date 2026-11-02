package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/deployment"
)

const (
	pluginsRoot    = "/run/aries/plugins"
	pluginDataRoot = "/run/aries/plugin-data"
	// pluginProbeTimeout bounds a harness's probe of one plugin MCP server.
	// Both harnesses give up on a connection after 30 seconds by default.
	pluginProbeTimeout = 2 * time.Minute
	// commandLookupTimeout bounds the lookup that explains a failed probe.
	commandLookupTimeout = 10 * time.Second
)

// Plugin is one portable plugin package (Agent Plugins v1) prepared for a
// harness runtime. Its files are staged under PluginRoot(Name); its skills are
// directories below PluginRoot(Name)/skills; its MCP servers already name
// runtime paths, with ${PLUGIN_ROOT} and ${PLUGIN_DATA} expanded. Native
// packages render the skills and servers in their own configuration formats.
type Plugin struct {
	Name       string
	Version    string
	Source     string
	TreeSHA256 string
	Files      []PluginFile
	// Directories are the package's directories, empty ones included,
	// slash-separated and relative to the plugin root.
	Directories []string
	Skills      []string
	MCPServers  []core.MCPServerConfig
	// Ignored describes what the manifest declares that ARIES ignored, such as
	// an unknown field, which the specification has a client report.
	Ignored []string
}

// PluginFile is one regular file of a plugin package. Path is slash-separated
// and relative to the plugin root.
type PluginFile struct {
	Path       string
	Content    []byte
	Executable bool
}

// PluginRoot is where a plugin's files are staged in the harness runtime.
func PluginRoot(name string) string { return pluginsRoot + "/" + name }

// PluginDataDir is a plugin's writable data directory in the harness runtime.
// It is created empty for every occurrence.
func PluginDataDir(name string) string { return pluginDataRoot + "/" + name }

// PluginSkillDirs returns the runtime skills directory of each plugin that
// has skills, in plugin order.
func PluginSkillDirs(plugins []Plugin) []string {
	var dirs []string
	for _, plugin := range plugins {
		if len(plugin.Skills) > 0 {
			dirs = append(dirs, PluginRoot(plugin.Name)+"/skills")
		}
	}
	return dirs
}

// PluginArchive returns the directories and files that stage plugins for a
// runtime user. Package files are read-only; each plugin's data directory is
// private and writable. Every directory of the package is staged, empty ones
// included, and so is an MCP server's working directory under the data
// directory, so that each server starts in a directory that exists.
// Directories are listed parents first.
func PluginArchive(plugins []Plugin, uid, gid int) ([]ArchiveDirectory, map[string]ArchiveFile) {
	if len(plugins) == 0 {
		return nil, nil
	}
	root := strings.TrimPrefix(pluginsRoot, "/")
	dataRoot := strings.TrimPrefix(pluginDataRoot, "/")
	seen := map[string]bool{root: true, dataRoot: true}
	// addDirectory records dir and its parents up to base, which is recorded.
	addDirectory := func(dir, base string) {
		for ; dir != base && !seen[dir]; dir = path.Dir(dir) {
			seen[dir] = true
		}
	}
	var names []string
	files := make(map[string]ArchiveFile)
	for _, plugin := range plugins {
		pluginDir := strings.TrimPrefix(PluginRoot(plugin.Name), "/")
		dataDir := strings.TrimPrefix(PluginDataDir(plugin.Name), "/")
		seen[pluginDir] = true
		seen[dataDir] = true
		for _, directory := range plugin.Directories {
			addDirectory(pluginDir+"/"+directory, pluginDir)
		}
		for _, server := range plugin.MCPServers {
			if strings.HasPrefix(server.Cwd, PluginDataDir(plugin.Name)+"/") {
				addDirectory(strings.TrimPrefix(server.Cwd, "/"), dataDir)
			}
		}
		for _, file := range plugin.Files {
			name := pluginDir + "/" + file.Path
			addDirectory(path.Dir(name), pluginDir)
			mode := int64(0o444)
			if file.Executable {
				mode = 0o555
			}
			files[name] = ArchiveFile{Content: file.Content, Mode: mode, UID: uid, GID: gid}
		}
	}
	for dir := range seen {
		names = append(names, dir)
	}
	slices.Sort(names)
	directories := make([]ArchiveDirectory, 0, len(names))
	for _, dir := range names {
		mode := int64(0o755)
		if strings.HasPrefix(dir, dataRoot+"/") {
			mode = 0o700
		}
		directories = append(directories, ArchiveDirectory{Name: dir, Mode: mode, UID: uid, GID: gid})
	}
	return directories, files
}

// PluginProbe is a harness's own MCP handshake with one configured server,
// run inside its runtime: the harness starts the server with its own launch
// code and the environment it gives its servers, sends initialize, and lists
// the tools.
type PluginProbe struct {
	// Harness names the harness in errors.
	Harness string
	// Command probes the server configured under name.
	Command func(name string) core.Command
	// Check returns nil when result shows a completed handshake, and
	// otherwise the harness's account of the failure.
	Check func(name string, result core.CommandResult) error
}

// ProbePluginServers has the harness complete an MCP handshake with every
// plugin MCP command server in its running runtime, before the agent starts.
// Each harness finds and starts a command in its own way (Hermes, for one,
// also looks for npx, npm and node outside the server's PATH), so only the
// harness's probe decides. A server that does not complete the handshake fails
// the start; otherwise the run would proceed without its tools, with the cause
// only in a harness log. A URL server is not probed: whether it answers
// depends on the network at the moment, which the run's own calls meet.
func ProbePluginServers(ctx context.Context, runtime deployment.Deployment, id string, plugins []Plugin, probe PluginProbe) error {
	for _, plugin := range plugins {
		for _, server := range plugin.MCPServers {
			if server.Command == "" {
				continue
			}
			probeCtx, cancel := context.WithTimeout(ctx, pluginProbeTimeout)
			result, err := runtime.Exec(probeCtx, id, probe.Command(server.Name))
			cancel()
			if err != nil {
				return fmt.Errorf("probe plugin %q MCP server %q in %s: %w", plugin.Name, server.Name, probe.Harness, err)
			}
			if err := probe.Check(server.Name, result); err != nil {
				return fmt.Errorf("plugin %q MCP server %q did not complete an MCP handshake in %s: %w%s",
					plugin.Name, server.Name, probe.Harness, err, commandHint(ctx, runtime, id, server))
			}
		}
	}
	return nil
}

// ProbeOutputTail returns the last few lines a probe printed, bounded, for an
// error that has no better account of the failure.
func ProbeOutputTail(result core.CommandResult) string {
	var lines []string
	for _, line := range strings.Split(result.Stdout+"\n"+result.Stderr, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	if len(lines) == 0 {
		return "no output"
	}
	if len(lines) > 3 {
		lines = lines[len(lines)-3:]
	}
	tail := []rune(strings.Join(lines, " | "))
	if len(tail) > 400 {
		tail = append([]rune("..."), tail[len(tail)-400:]...)
	}
	return string(tail)
}

// commandHint names the likely cause of a failed probe when the server's
// command is not an executable file where a launch without a shell looks:
// the path itself, or the server's PATH for a bare name. The harnesses report
// a missing command only as a closed connection. The lookup decides nothing:
// a harness may find a command elsewhere, and the probe already ran.
func commandHint(ctx context.Context, runtime deployment.Deployment, id string, server core.MCPServerConfig) string {
	lookupCtx, cancel := context.WithTimeout(ctx, commandLookupTimeout)
	defer cancel()
	result, err := runtime.Exec(lookupCtx, id, core.Command{
		Path: "/bin/sh", Args: []string{"-c", commandLookupScript, "sh", server.Command}, Env: server.Env, Dir: server.Cwd,
	})
	if err != nil || result.ExitCode == 0 {
		return ""
	}
	return fmt.Sprintf(" (command %q is not an executable file on the server's PATH)", server.Command)
}

// commandLookupScript succeeds when $1 names an executable regular file: the
// path itself if it holds a slash, otherwise the first match in a PATH
// directory, an empty entry meaning the working directory. A shell builtin
// such as export, which `command -v` reports, does not count, because the
// harnesses execute an MCP command without a shell.
const commandLookupScript = `case "$1" in
*/*) test -f "$1" && test -x "$1"; exit ;;
esac
rest=$PATH
while :; do
  dir=${rest%%:*}
  test -f "${dir:-.}/$1" && test -x "${dir:-.}/$1" && exit 0
  case "$rest" in
  *:*) rest=${rest#*:} ;;
  *) exit 1 ;;
  esac
done`

type pluginRecord struct {
	Name       string            `json:"name"`
	Version    string            `json:"version,omitempty"`
	Source     string            `json:"source"`
	TreeSHA256 string            `json:"tree_sha256"`
	StagedFile int               `json:"staged_files"`
	Bytes      int               `json:"staged_bytes"`
	Skills     []string          `json:"skills"`
	MCPServers []pluginServerRef `json:"mcp_servers"`
	Ignored    []string          `json:"ignored,omitempty"`
}

type pluginServerRef struct {
	Name    string `json:"name"`
	Command string `json:"command,omitempty"`
	URL     string `json:"url,omitempty"`
}

// PluginRecord is the plugins.json evidence for one occurrence: which plugin
// packages were staged, from which pin, and what they contributed.
func PluginRecord(plugins []Plugin) ([]byte, error) {
	records := make([]pluginRecord, 0, len(plugins))
	for _, plugin := range plugins {
		record := pluginRecord{
			Name: plugin.Name, Version: plugin.Version, Source: plugin.Source, TreeSHA256: plugin.TreeSHA256,
			StagedFile: len(plugin.Files), Skills: append([]string{}, plugin.Skills...), MCPServers: []pluginServerRef{},
			Ignored: plugin.Ignored,
		}
		for _, file := range plugin.Files {
			record.Bytes += len(file.Content)
		}
		for _, server := range plugin.MCPServers {
			record.MCPServers = append(record.MCPServers, pluginServerRef{Name: server.Name, Command: server.Command, URL: server.URL})
		}
		records = append(records, record)
	}
	encoded, err := json.MarshalIndent(records, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode plugin record: %w", err)
	}
	return append(encoded, '\n'), nil
}
