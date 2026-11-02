package harness

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"

	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/deployment"
)

func testPlugin() Plugin {
	return Plugin{
		Name: "demo", Version: "1.0.0", Source: "path /plugins/demo", TreeSHA256: strings.Repeat("a", 64),
		Files: []PluginFile{
			{Path: "plugin.json", Content: []byte("{}")},
			{Path: "skills/summarize/SKILL.md", Content: []byte("skill")},
			{Path: "bin/server", Content: []byte("#!/bin/sh\n"), Executable: true},
		},
		Skills: []string{"summarize"},
		MCPServers: []core.MCPServerConfig{
			{Name: "local", Command: "/run/aries/plugins/demo/bin/server"},
			{Name: "npx-server", Command: "npx"},
			{Name: "remote", URL: "https://mcp.example.com/mcp"},
		},
	}
}

func TestPluginArchiveStagesReadOnlyFilesAndAPrivateDataDirectory(t *testing.T) {
	directories, files := PluginArchive([]Plugin{testPlugin()}, 1000, 1000)
	archive, err := StageArchive(directories, files)
	if err != nil {
		t.Fatal(err)
	}
	modes := map[string]int64{}
	reader := tar.NewReader(bytes.NewReader(archive))
	for {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if header.Uid != 1000 || header.Gid != 1000 {
			t.Fatalf("%s owned by %d:%d", header.Name, header.Uid, header.Gid)
		}
		modes[header.Name] = header.Mode
	}
	want := map[string]int64{
		"run/aries/plugin-data":                            0o755,
		"run/aries/plugin-data/demo":                       0o700,
		"run/aries/plugins":                                0o755,
		"run/aries/plugins/demo":                           0o755,
		"run/aries/plugins/demo/bin":                       0o755,
		"run/aries/plugins/demo/skills":                    0o755,
		"run/aries/plugins/demo/skills/summarize":          0o755,
		"run/aries/plugins/demo/plugin.json":               0o444,
		"run/aries/plugins/demo/skills/summarize/SKILL.md": 0o444,
		"run/aries/plugins/demo/bin/server":                0o555,
	}
	if !reflect.DeepEqual(modes, want) {
		t.Fatalf("staged modes = %v, want %v", modes, want)
	}
	if dirs, files := PluginArchive(nil, 1000, 1000); dirs != nil || files != nil {
		t.Fatal("no plugins must stage nothing")
	}
}

func TestPluginSkillDirsListsOnlyPluginsWithSkills(t *testing.T) {
	withSkills, without := testPlugin(), testPlugin()
	without.Name, without.Skills = "tools-only", nil
	if got := PluginSkillDirs([]Plugin{without, withSkills}); !reflect.DeepEqual(got, []string{"/run/aries/plugins/demo/skills"}) {
		t.Fatalf("skill dirs = %v", got)
	}
}

func TestPluginRecordNamesPinContentAndComponents(t *testing.T) {
	record, err := PluginRecord([]Plugin{testPlugin()})
	if err != nil {
		t.Fatal(err)
	}
	var decoded []map[string]any
	if err := json.Unmarshal(record, &decoded); err != nil {
		t.Fatal(err)
	}
	got := decoded[0]
	if got["name"] != "demo" || got["source"] != "path /plugins/demo" || got["tree_sha256"] != strings.Repeat("a", 64) ||
		got["staged_files"] != float64(3) || got["staged_bytes"] != float64(17) || len(got["mcp_servers"].([]any)) != 3 {
		t.Fatalf("record = %s", record)
	}
}

// probeDeployment answers the test probe (/probe NAME) with results[NAME], and
// the command lookup as if the command were missing unless found is set.
type probeDeployment struct {
	deployment.Deployment
	results  map[string]core.CommandResult
	found    bool
	execErr  error
	probed   []string
	executed []core.Command
}

func (d *probeDeployment) Exec(_ context.Context, id string, command core.Command) (core.CommandResult, error) {
	if id != "runtime" {
		return core.CommandResult{}, io.ErrUnexpectedEOF
	}
	d.executed = append(d.executed, command)
	switch {
	case command.Path == "/probe" && len(command.Args) == 1:
		if d.execErr != nil {
			return core.CommandResult{}, d.execErr
		}
		d.probed = append(d.probed, command.Args[0])
		return d.results[command.Args[0]], nil
	case command.Path == "/bin/sh" && len(command.Args) == 4:
		if d.found {
			return core.CommandResult{}, nil
		}
		return core.CommandResult{ExitCode: 1}, nil
	}
	return core.CommandResult{}, io.ErrUnexpectedEOF
}

func testProbe() PluginProbe {
	return PluginProbe{
		Harness: "Test",
		Command: func(name string) core.Command { return core.Command{Path: "/probe", Args: []string{name}} },
		Check: func(_ string, result core.CommandResult) error {
			if result.Stdout != "connected" {
				return errors.New("connection closed")
			}
			return nil
		},
	}
}

func TestProbePluginServersProbesEveryCommandServer(t *testing.T) {
	connected := core.CommandResult{Stdout: "connected"}
	runtime := &probeDeployment{results: map[string]core.CommandResult{"local": connected, "npx-server": connected}}
	if err := ProbePluginServers(context.Background(), runtime, "runtime", []Plugin{testPlugin()}, testProbe()); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(runtime.probed, []string{"local", "npx-server"}) || len(runtime.executed) != 2 {
		t.Fatalf("probed %v in %d commands; a url server is not probed, and a passing probe needs no lookup", runtime.probed, len(runtime.executed))
	}
}

// A failed probe fails the start with the harness's account; the lookup adds
// the likely cause only when the command is not where an exec looks for it.
func TestProbePluginServersReportsTheHarnessDiagnosis(t *testing.T) {
	runtime := &probeDeployment{results: map[string]core.CommandResult{"local": {Stdout: "connected"}}}
	err := ProbePluginServers(context.Background(), runtime, "runtime", []Plugin{testPlugin()}, testProbe())
	want := `plugin "demo" MCP server "npx-server" did not complete an MCP handshake in Test: connection closed (command "npx" is not an executable file on the server's PATH)`
	if err == nil || err.Error() != want {
		t.Fatalf("error = %v\nwant    %s", err, want)
	}
	if lookup := runtime.executed[len(runtime.executed)-1]; lookup.Args[3] != "npx" {
		t.Fatalf("looked up %v", lookup.Args)
	}
	runtime = &probeDeployment{results: map[string]core.CommandResult{"local": {Stdout: "connected"}}, found: true}
	err = ProbePluginServers(context.Background(), runtime, "runtime", []Plugin{testPlugin()}, testProbe())
	if err == nil || !strings.HasSuffix(err.Error(), "in Test: connection closed") {
		t.Fatalf("error with the command found = %v", err)
	}
}

func TestProbePluginServersReportsAnExecFailure(t *testing.T) {
	failure := errors.New("exec failed")
	runtime := &probeDeployment{execErr: failure}
	err := ProbePluginServers(context.Background(), runtime, "runtime", []Plugin{testPlugin()}, testProbe())
	if !errors.Is(err, failure) || !strings.HasPrefix(err.Error(), `probe plugin "demo" MCP server "local" in Test: `) {
		t.Fatalf("error = %v", err)
	}
}

func TestProbeOutputTailKeepsTheLastLines(t *testing.T) {
	result := core.CommandResult{Stdout: "  one\n\n  two\n  three\n", Stderr: "  four\n"}
	if got := ProbeOutputTail(result); got != "two | three | four" {
		t.Fatalf("tail = %q", got)
	}
	if got := ProbeOutputTail(core.CommandResult{}); got != "no output" {
		t.Fatalf("empty tail = %q", got)
	}
	long := strings.Repeat("é", 500)
	if got := []rune(ProbeOutputTail(core.CommandResult{Stdout: long})); len(got) != 403 || string(got[:3]) != "..." {
		t.Fatalf("long tail has %d runes", len(got))
	}
}

// A package may put its own bin directory on the server's PATH; the lookup
// runs with the environment and working directory the server is launched with.
func TestCommandHintUsesTheServerEnvironment(t *testing.T) {
	server := core.MCPServerConfig{
		Name: "bundled", Command: "server",
		Env: map[string]string{"PATH": "/run/aries/plugins/demo/bin:/usr/bin:/bin"}, Cwd: "/run/aries/plugins/demo",
	}
	runtime := &probeDeployment{found: true}
	if hint := commandHint(context.Background(), runtime, "runtime", server); hint != "" {
		t.Fatalf("hint = %q", hint)
	}
	got := runtime.executed[0]
	if got.Env["PATH"] != "/run/aries/plugins/demo/bin:/usr/bin:/bin" || got.Dir != "/run/aries/plugins/demo" {
		t.Fatalf("lookup ran with env %v in %q", got.Env, got.Dir)
	}
}

// shellDeployment runs a command on this host, as an instance's Exec would.
type shellDeployment struct{ deployment.Deployment }

func (shellDeployment) Exec(ctx context.Context, _ string, command core.Command) (core.CommandResult, error) {
	cmd := exec.CommandContext(ctx, command.Path, command.Args...)
	cmd.Env, cmd.Dir = os.Environ(), command.Dir
	for name, value := range command.Env {
		cmd.Env = append(cmd.Env, name+"="+value)
	}
	err := cmd.Run()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return core.CommandResult{ExitCode: exit.ExitCode()}, nil
	}
	return core.CommandResult{}, err
}

// An exec starts a file, so a shell builtin such as export is not found, while
// echo, a builtin that is also a file, is.
func TestCommandHintWantsAnExecutableFile(t *testing.T) {
	for command, available := range map[string]bool{"export": false, "echo": true, "/bin/sh": true, "no-such-command-aries": false} {
		hint := commandHint(context.Background(), shellDeployment{}, "runtime", core.MCPServerConfig{Name: "server", Command: command})
		if available != (hint == "") {
			t.Errorf("command %q: hint %q, want available %v", command, hint, available)
		}
	}
}
