//go:build integration

package grpc

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/hyscale-lab/aries/pkg/bridge/target"
	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestCodexMCPWriteCapacity(t *testing.T) {
	ctx := t.Context()
	const image = "docker.io/library/busybox:1.37.0-musl@sha256:222ad6d973c0d198014546a65cd02c5fdedcc172123c5b4c2bf0af636550bd94"
	backend, grant := dockerFixture(t, ctx, image)
	grant.ExecUser = "65532:65532"
	borrowed, err := target.NewTaskUserReads(ctx, grant, backend)
	if err != nil {
		t.Fatal(err)
	}
	manager := newTestManager(t, Options{SandboxID: grant.SandboxID, DigestOnlyWrites: true})
	endpoint, err := manager.StartTarget(ctx, borrowed)
	if err != nil {
		t.Fatal(err)
	}
	session := mcpSession(t, dial(t, endpoint))
	// With path file:///tmp/!!!, the compact native request has 84 envelope bytes.
	// 50,331,585 raw bytes fill the remaining 67,108,780 base64 bytes exactly.
	const last = 50331585
	sizes := []int{last, 20 << 20}
	for range 18 {
		sizes = append(sizes, 15<<20)
	}
	digests := make([]string, len(sizes))
	for i, n := range sizes {
		data := bytes.Repeat([]byte{byte(i + 1)}, n)
		result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: "WriteFile", Arguments: map[string]any{
			"path": "/tmp/!!!", "encoding": "base64", "content": base64.StdEncoding.EncodeToString(data),
		}, Meta: mcp.Meta{"callId": fmt.Sprintf("write-%d", i)}})
		if err != nil {
			t.Fatal(err)
		}
		if result.IsError {
			t.Fatalf("write %d (%d bytes): %s; bridge stop: %v", i, n, result.Content[0].(*mcp.TextContent).Text, manager.Stop(ctx))
		}
		digests[i] = fmt.Sprintf("%x", sha256.Sum256(data))
		sum, err := backend.Exec(ctx, grant.RuntimeID, core.Command{Path: "sha256sum", Args: []string{"/tmp/!!!"}, User: grant.ExecUser})
		if err != nil || sum.ExitCode != 0 || !strings.HasPrefix(sum.Stdout, digests[i]+" ") {
			t.Fatalf("target digest after %d bytes: %v %v", n, sum, err)
		}
	}
	stop(t, manager)
	for _, path := range endpoint.LogPaths {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Size() > 64<<10 || info.Size() == 0 {
			t.Fatalf("unexpected evidence size %d: %s", info.Size(), path)
		}
	}
	records := readToolCalls(t, endpoint.LogPaths[0])
	if len(records) != len(sizes) {
		t.Fatalf("bridge received %d calls", len(records))
	}
	for i, record := range records {
		if record["operation_class"] != "write" || record["tool_call_id"] != fmt.Sprintf("write-%d", i) ||
			record["stdin_bytes"] != float64(sizes[i]) || record["sha256"] != digests[i] || record["stdin_encoding"] != "digest-only" || record["status"] != "completed" {
			t.Fatalf("incorrect audit record for write %d", i)
		}
	}
}
