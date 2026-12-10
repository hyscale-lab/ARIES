//go:build integration

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/hyscale-lab/aries/pkg/config"
	adapter "github.com/hyscale-lab/aries/pkg/harness/codex/mcp"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The native frame boundary at file:///tmp/!!! is a minimum capacity,
// not the MCP server's maximum. Reuse one path throughout one session.
var bulkSizes = []int{20 << 20, 20 << 20, 20 << 20, 20 << 20, 50331585, 50331586}

func bulkDigest(i int) string {
	return fmt.Sprintf("%x", sha256.Sum256(bytes.Repeat([]byte{byte('a' + i)}, bulkSizes[i])))
}

// Run a second MCP client in the same private harness network namespace.
// Only this fixture binary and sentinel are staged; no task or bridge access
// settings change. Require one exact run-owned harness before the transfer.
func runHarnessProbe(ctx context.Context, cfg config.Config, runID, test, parent, evidence string) error {
	var list, execute []string
	d := cfg.Harness.Deployment
	switch d.Backend {
	case "docker":
		socket := d.Docker.Socket
		if !strings.HasPrefix(socket, "unix://") {
			socket = "unix://" + socket
		}
		list = []string{"docker", "-H", socket, "ps", "-q", "--filter", "label=aries.run=" + runID, "--filter", "label=aries.kind=codex-harness"}
		execute = []string{"docker", "-H", socket, "exec", "-i"}
	case "kubernetes":
		list = []string{"kubectl", "-n", d.Kubernetes.Namespace, "get", "pods", "-l", "app.kubernetes.io/component=harness", "-o",
			`go-template={{range .items}}{{if eq (index .metadata.annotations "aries.run") "` + runID + `"}}{{.metadata.name}}{{"\n"}}{{end}}{{end}}`}
		execute = []string{"kubectl", "-n", d.Kubernetes.Namespace, "exec", "-i"}
	default:
		return errors.New("unsupported probe placement")
	}
	out, err := exec.CommandContext(ctx, list[0], list[1:]...).Output()
	if err != nil {
		return fmt.Errorf("locate managed harness: %w", err)
	}
	ids := strings.Fields(string(out))
	if len(ids) != 1 {
		return fmt.Errorf("expected one harness; found %d", len(ids))
	}
	execute = append(execute, ids[0])
	if d.Backend == "kubernetes" {
		execute = append(execute, "--")
	}
	execute = append(execute, "/bin/sh", "-c", `set -eu; umask 077; printf HARNESS_ONLY >/tmp/c6-input; cat >/run/aries/c6-test; chmod 500 /run/aries/c6-test; ARIES_C6_INSIDE=1 ARIES_C6_PARENT="$2" exec /run/aries/c6-test -test.run "^$1$" -test.v`, "probe", test, parent)
	command := exec.CommandContext(ctx, execute[0], execute[1:]...)
	path, err := os.Executable()
	if err != nil {
		return err
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	command.Stdin = file
	out, err = command.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "--- PASS: "+test+" ") {
		return fmt.Errorf("harness probe %s: %v: %s", test, err, out)
	}
	return os.WriteFile(filepath.Join(evidence, test+".log"), out, 0600)
}

func TestCodexMCPBulkClient(t *testing.T) {
	if os.Getenv("ARIES_C6_INSIDE") != "1" {
		t.Skip("only inside the managed acceptance harness")
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "capacity-probe", Version: "1"}, nil)
	session, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: "http://127.0.0.1:" + strconv.Itoa(adapter.LoopbackPort) + "/mcp"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	for i, size := range bulkSizes {
		result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "WriteFile", Arguments: map[string]string{
			"path": "/tmp/!!!", "content": strings.Repeat(string(byte('a'+i)), size),
		}, Meta: mcp.Meta{"callId": fmt.Sprintf("capacity-%d", i)}})
		if err != nil {
			t.Fatal(err)
		}
		if result.IsError {
			t.Fatalf("capacity write %d: %v", i, result.Content)
		}
	}
}
