// Package mcp serves Codex task tools through a sandbox client supplied by wiring.
package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	pb "github.com/hyscale-lab/aries/pkg/bridge/grpc/v1"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/grpc/metadata"
)

// NewHandler serves Streamable HTTP at /mcp. The caller owns the listener and client.
func NewHandler(client pb.SandboxClient) http.Handler {
	server := mcp.NewServer(&mcp.Implementation{Name: "aries-task", Version: "1"}, &mcp.ServerOptions{
		Capabilities: &mcp.ServerCapabilities{
			Tools:        &mcp.ToolCapabilities{},
			Experimental: map[string]any{"codex/tool-catalog-cache": map[string]bool{"cacheable": false}},
		},
	})
	files := fileTools{client}
	addTool(server, "Stat", "Report whether an absolute sandbox path exists, its type, size in bytes, and permission bits.", files.stat)
	addTool(server, "ReadFile", "Read a sandbox file as text or base64. Set max_bytes for a prefix. The result includes full size and truncation status.", files.readFile)
	addTool(server, "ReadLines", "Read a line window as text or base64, with the file size, newline count, trailing newline status, and more flag.", files.readLines)
	addTool(server, "WriteFile", "Create or atomically replace a sandbox file and create missing parents. Supply text or standard base64 content.", files.writeFile)
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{JSONResponse: true})
	mux := http.NewServeMux()
	// A text byte can take six bytes in a JSON string. Allow the full native
	// payload in that form, plus the MCP request envelope and client metadata.
	const maxRequestBytes = 6*(48<<20) + (1 << 20)
	mux.Handle("/mcp", http.NewCrossOriginProtection().Handler(http.MaxBytesHandler(handler, maxRequestBytes)))
	return mux
}

func addTool[In any](server *mcp.Server, name, description string, run func(context.Context, In) (map[string]any, error)) {
	mcp.AddTool(server, &mcp.Tool{Name: name, Description: description}, func(ctx context.Context, req *mcp.CallToolRequest, args In) (*mcp.CallToolResult, any, error) {
		if id, ok := req.Params.Meta["callId"].(string); ok {
			ctx = metadata.AppendToOutgoingContext(ctx, "aries-tool-call-id", id)
		}
		value, err := run(ctx, args)
		if err != nil {
			return nil, nil, err
		}
		text, err := json.Marshal(value)
		if err != nil {
			return nil, nil, err
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(text)}}}, nil, nil
	})
}

type fileTools struct{ client pb.SandboxClient }

type pathArgs struct {
	Path string `json:"path" jsonschema:"Absolute sandbox path."`
}

func (f fileTools) stat(ctx context.Context, args pathArgs) (map[string]any, error) {
	r, err := f.client.Stat(ctx, &pb.StatRequest{Path: args.Path})
	if err != nil {
		return nil, err
	}
	return map[string]any{"exists": r.Exists, "type": strings.ToLower(strings.TrimPrefix(r.Type.String(), "FILE_TYPE_")), "size": r.Size, "mode": r.Mode}, nil
}
