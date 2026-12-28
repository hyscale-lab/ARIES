package grpc

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"testing"

	"github.com/hyscale-lab/aries/pkg/bridge/target"
	"github.com/hyscale-lab/aries/pkg/core"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
)

// admissionBackend is a backend without the guest seam. Its only command runs
// dispatch.
type admissionBackend struct {
	target.Backend
	dispatch func(context.Context, io.Reader) (core.CommandResult, error)
}

func (*admissionBackend) ValidateBridgeTarget(context.Context, core.BridgeTarget) error { return nil }
func (b *admissionBackend) ExecStream(ctx context.Context, _ string, command core.Command, input io.Reader, _, _ io.Writer) (core.CommandResult, error) {
	if command.Path == "/usr/bin/id" {
		return core.CommandResult{}, errors.ErrUnsupported
	}
	return b.dispatch(ctx, input)
}

func admissionBridge(t *testing.T, b target.Backend) (*Manager, *target.Borrowed, core.ToolEndpoint) {
	t.Helper()
	return namedBridge(t, "test", b)
}

// namedBridge is admissionBridge for a grant whose backend reports name.
func namedBridge(t *testing.T, name string, b target.Backend) (*Manager, *target.Borrowed, core.ToolEndpoint) {
	t.Helper()
	grant := admissionGrant(t, name, b)
	manager := newTestManager(t, Options{OmitRawLog: true})
	ep, err := manager.StartTarget(t.Context(), grant)
	if err != nil {
		t.Fatal(err)
	}
	return manager, grant, ep
}

// admissionGrant is a borrowed grant whose backend reports name.
func admissionGrant(t *testing.T, name string, b target.Backend) *target.Borrowed {
	t.Helper()
	grant, err := target.New(t.Context(), core.BridgeTarget{RunID: "run", TaskID: "task", SandboxID: "sandbox", Backend: name, RuntimeID: "one", Workdir: "/work"}, b)
	if err != nil {
		t.Fatal(err)
	}
	return grant
}

// otherTarget is a target.Executor that is not a borrowed grant. A test makes
// no call on it.
type otherTarget struct{ target.Executor }

// defaultOutputLimit is the size of the output burst of the tests of a slow
// observer.
const defaultOutputLimit = 16 << 20

// testToolCallID is a tool call id of the form Hermes sends.
const testToolCallID = "call_1"

func loopbackListen(context.Context) (core.BridgeListen, error) {
	return core.BridgeListen{BindHost: "127.0.0.1"}, nil
}

func newTestManager(t *testing.T, options Options) *Manager {
	t.Helper()
	if options.OutputDir == "" {
		options.OutputDir = t.TempDir()
	}
	if options.SandboxID == "" {
		options.SandboxID = "test-sandbox"
	}
	if options.ResolveListen == nil {
		options.ResolveListen = loopbackListen
	}
	manager, err := New(options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = manager.Stop(context.Background()) })
	return manager
}

// dialConnection connects as the shipped client does: plaintext, no
// credentials. The proxy is skipped so a host proxy setting cannot divert a
// loopback dial.
func dialConnection(t *testing.T, endpoint core.ToolEndpoint, options ...grpc.DialOption) *grpc.ClientConn {
	t.Helper()
	options = append(options, grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithNoProxy(),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(maxMessageBytes)))
	connection, err := grpc.NewClient(endpoint.Address, options...)
	if err != nil {
		t.Fatalf("dial bridge: %v", err)
	}
	t.Cleanup(func() { _ = connection.Close() })
	return connection
}

// withToolCallID makes every call of a client carry values as its tool call
// id metadata, one metadata value per element.
func withToolCallID(values ...string) []grpc.DialOption {
	tag := func(ctx context.Context) context.Context {
		for _, value := range values {
			ctx = metadata.AppendToOutgoingContext(ctx, toolCallIDKey, value)
		}
		return ctx
	}
	return []grpc.DialOption{
		grpc.WithUnaryInterceptor(func(ctx context.Context, method string, request, reply any, connection *grpc.ClientConn, invoker grpc.UnaryInvoker, options ...grpc.CallOption) error {
			return invoker(tag(ctx), method, request, reply, connection, options...)
		}),
		grpc.WithStreamInterceptor(func(ctx context.Context, description *grpc.StreamDesc, connection *grpc.ClientConn, method string, streamer grpc.Streamer, options ...grpc.CallOption) (grpc.ClientStream, error) {
			return streamer(tag(ctx), description, connection, method, options...)
		}),
	}
}

func stop(t *testing.T, manager *Manager) {
	t.Helper()
	if err := manager.Stop(context.Background()); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
}

func readToolCalls(t *testing.T, path string) []map[string]any {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var records []map[string]any
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 1<<20), 2*maxMessageBytes)
	for scanner.Scan() {
		var record map[string]any
		if err := json.Unmarshal(scanner.Bytes(), &record); err != nil {
			t.Fatalf("tool-calls line is not JSON: %v", err)
		}
		records = append(records, record)
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	return records
}

// sha256Hex is the hex SHA-256 of content, as sha256sum prints it.
func sha256Hex(t *testing.T, content []byte) string {
	t.Helper()
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

// fileRecords returns the files list of the first record of the operation.
func fileRecords(t *testing.T, records []map[string]any, operation string) []map[string]any {
	t.Helper()
	for _, record := range records {
		if record["operation_class"] != operation {
			continue
		}
		list, ok := record["files"].([]any)
		if !ok {
			t.Fatalf("%s record has no files list: %v", operation, record)
		}
		files := make([]map[string]any, len(list))
		for i, entry := range list {
			files[i], ok = entry.(map[string]any)
			if !ok {
				t.Fatalf("%s record file %d is not an object: %v", operation, i, entry)
			}
		}
		return files
	}
	t.Fatalf("no %s record", operation)
	return nil
}

// lastFileDigest returns the sha256 of the last record of operation whose
// files list has a file at filePath.
func lastFileDigest(t *testing.T, records []map[string]any, operation, filePath string) string {
	t.Helper()
	for i := len(records) - 1; i >= 0; i-- {
		if records[i]["operation_class"] != operation {
			continue
		}
		list, _ := records[i]["files"].([]any)
		for _, entry := range list {
			file, _ := entry.(map[string]any)
			if file["path"] == filePath {
				digest, _ := file["sha256"].(string)
				return digest
			}
		}
	}
	t.Fatalf("no %s record for %s", operation, filePath)
	return ""
}
