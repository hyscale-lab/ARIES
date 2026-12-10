// Package mcp serves Codex task tools through a sandbox client supplied by wiring.
package mcp

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"strings"
	"sync"

	pb "github.com/hyscale-lab/aries/pkg/bridge/grpc/v1"
	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/grpc/metadata"
)

// LoopbackPort is private to one managed harness container or pod.
const LoopbackPort = 18791

// NewHandler serves Streamable HTTP at /mcp. The caller owns the listener and client.
func NewHandler(client pb.SandboxClient) http.Handler {
	return newHandler(client, new(sync.Map))
}

func newHandler(client pb.SandboxClient, sessions *sync.Map) http.Handler {
	type session struct {
		host, user string
		stop       context.CancelFunc
		release    func()
	}
	userID := func(r *http.Request) string {
		if info := auth.TokenInfoFromContext(r.Context()); info != nil {
			return info.UserID
		}
		return ""
	}
	slots := make(chan struct{}, 8)
	handler := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		id := rand.Text()
		lifetime, stop := context.WithCancel(context.Background())
		commands := &execTools{client: client, lifetime: lifetime, slots: slots}
		release := sync.OnceFunc(func() {
			stop()
			commands.releaseAll()
			sessions.Delete(id)
		})
		owner := session{r.Host, userID(r), stop, release}
		return newServer(commands, id, func(s *mcp.ServerSession) {
			sessions.Store(id, owner)
			go func() { s.Wait(); release() }()
		})
	}, &mcp.StreamableHTTPOptions{JSONResponse: true})
	serve := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			id := r.Header.Get("Mcp-Session-Id")
			if value, ok := sessions.Load(id); ok {
				s := value.(session)
				if !strings.EqualFold(s.host, r.Host) || (s.user != "" && s.user != userID(r)) {
					http.Error(w, "session owner mismatch", http.StatusForbidden)
					return
				}
				// SDK Close waits for in-flight calls. Stop their RPCs first.
				s.stop()
				defer s.release()
			}
		}
		handler.ServeHTTP(w, r)
	})
	mux := http.NewServeMux()
	// A text byte can take six bytes in a JSON string. Allow the full native
	// payload in that form, plus the MCP request envelope and client metadata.
	const maxRequestBytes = 6*(48<<20) + (1 << 20)
	mux.Handle("/mcp", http.NewCrossOriginProtection().Handler(http.MaxBytesHandler(serve, maxRequestBytes)))
	return mux
}

func newServer(commands *execTools, id string, register func(*mcp.ServerSession)) *mcp.Server {
	var watch sync.Once
	server := mcp.NewServer(&mcp.Implementation{Name: "aries-task", Version: "1"}, &mcp.ServerOptions{
		GetSessionID: func() string { return id },
		Capabilities: &mcp.ServerCapabilities{
			Tools:        &mcp.ToolCapabilities{},
			Experimental: map[string]any{"codex/tool-catalog-cache": map[string]bool{"cacheable": false}},
		},
	})
	server.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			ctx, cancel := context.WithCancel(ctx)
			stop := context.AfterFunc(commands.lifetime, cancel)
			defer cancel()
			defer stop()
			result, err := next(ctx, method, req)
			if method == "initialize" && err == nil {
				watch.Do(func() { register(req.GetSession().(*mcp.ServerSession)) })
			}
			return result, err
		}
	})
	files := fileTools{commands.client}
	addTool(server, "Stat", "Report whether an absolute sandbox path exists, its type, size in bytes, and permission bits.", files.stat)
	addTool(server, "ReadFile", "Read a sandbox file as text or base64. Set max_bytes for a prefix. The result includes full size and truncation status.", files.readFile)
	addTool(server, "ReadLines", "Read a line window as text or base64, with the file size, newline count, trailing newline status, and more flag.", files.readLines)
	addTool(server, "WriteFile", "Create or atomically replace a sandbox file and create missing parents. Supply text or standard base64 content.", files.writeFile)
	mcp.AddTool(server, &mcp.Tool{Name: "Exec", Description: "Run a sandbox script or continue a yielded command. Supply exactly one of script and session_id. Poll with session_id alone. Output since the last call includes each stream's encoding. Collect final results to free one of eight outstanding commands per sandbox."}, commands.call)
	return server
}

func addTool[In any](server *mcp.Server, name, description string, run func(context.Context, In) (map[string]any, error)) {
	mcp.AddTool(server, &mcp.Tool{Name: name, Description: description}, func(ctx context.Context, req *mcp.CallToolRequest, args In) (*mcp.CallToolResult, any, error) {
		value, err := run(callContext(ctx, req), args)
		return toolResult(value, err)
	})
}

func callContext(ctx context.Context, req *mcp.CallToolRequest) context.Context {
	if id, ok := req.Params.Meta["callId"].(string); ok {
		return metadata.AppendToOutgoingContext(ctx, "aries-tool-call-id", id)
	}
	return ctx
}

func toolResult(value map[string]any, err error) (*mcp.CallToolResult, any, error) {
	failed := err != nil
	if failed && value == nil {
		return nil, nil, err
	}
	if failed {
		value["error"] = err.Error()
	}
	text, err := json.Marshal(value)
	if err != nil {
		return nil, nil, err
	}
	return &mcp.CallToolResult{IsError: failed, Content: []mcp.Content{&mcp.TextContent{Text: string(text)}}}, nil, nil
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
