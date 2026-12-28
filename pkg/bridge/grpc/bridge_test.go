package grpc

import (
	"bytes"
	"context"
	"net"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/hyscale-lab/aries/pkg/bridge/grpc/e2b/process"
	"github.com/hyscale-lab/aries/pkg/bridge/target"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// TestStartTargetRefusesATargetThatIsNotAGrant pins that only a borrowed
// grant registers the grant services. The refusal leaves the manager unused.
func TestStartTargetRefusesATargetThatIsNotAGrant(t *testing.T) {
	manager := newTestManager(t, Options{})
	if _, err := manager.StartTarget(context.Background(), otherTarget{}); err == nil {
		t.Fatal("StartTarget accepted a target that is not a borrowed grant")
	}
	if _, err := manager.StartTarget(t.Context(), admissionGrant(t, "test", &admissionBackend{})); err != nil {
		t.Fatalf("StartTarget() after a refusal error = %v", err)
	}
}

// TestStartTargetRefusesANilGrant pins that a nil grant is refused before the
// listener opens and the manager is used. A nil pointer of the grant type is
// not a nil interface value.
func TestStartTargetRefusesANilGrant(t *testing.T) {
	manager := newTestManager(t, Options{})
	endpoint, err := manager.StartTarget(t.Context(), (*target.Borrowed)(nil))
	if err == nil || endpoint.Address != "" {
		t.Fatalf("StartTarget() with a nil grant = %v, %v", endpoint, err)
	}
	if _, err := manager.StartTarget(t.Context(), admissionGrant(t, "test", &admissionBackend{})); err != nil {
		t.Fatalf("StartTarget() after a nil grant error = %v", err)
	}
}

// After Stop the endpoint accepts nothing at all.
func TestStoppedTransportIsRefused(t *testing.T) {
	manager, _, endpoint := admissionBridge(t, &admissionBackend{})
	client := process.NewProcessClient(dialConnection(t, endpoint))
	stop(t, manager)
	if _, err := client.List(context.Background(), &process.ListRequest{}); status.Code(err) != codes.Unavailable {
		t.Fatalf("List() after Stop = %v, want Unavailable", err)
	}
	if connection, err := net.DialTimeout("tcp", endpoint.Address, time.Second); err == nil {
		_ = connection.Close()
		t.Fatal("bridge listener still accepts connections after Stop")
	}
}

func TestStopIsIdempotentAndTheManagerIsNotReused(t *testing.T) {
	manager, _, _ := admissionBridge(t, &admissionBackend{})
	for attempt := range 3 {
		if err := manager.Stop(context.Background()); err != nil {
			t.Fatalf("Stop() attempt %d error = %v", attempt+1, err)
		}
	}
	if _, err := manager.StartTarget(context.Background(), admissionGrant(t, "test", &admissionBackend{})); err == nil {
		t.Fatal("a revoked manager started again")
	}

	early := newTestManager(t, Options{})
	stop(t, early)
	if _, err := early.StartTarget(context.Background(), admissionGrant(t, "test", &admissionBackend{})); err == nil {
		t.Fatal("a manager stopped before start was used")
	}
}

func TestStartTargetRefusesASecondTarget(t *testing.T) {
	manager, _, _ := admissionBridge(t, &admissionBackend{})
	if _, err := manager.StartTarget(context.Background(), admissionGrant(t, "test", &admissionBackend{})); err == nil {
		t.Fatal("a second StartTarget was accepted")
	}
}

func TestNewRequiresItsInputs(t *testing.T) {
	valid := Options{SandboxID: "sandbox", ResolveListen: loopbackListen, OutputDir: filepath.Join(t.TempDir(), "nested")}
	if _, err := New(valid); err != nil {
		t.Fatalf("New() error = %v", err)
	}
	for name, change := range map[string]func(*Options){
		"sandbox ID": func(options *Options) { options.SandboxID = "" },
		"listen":     func(options *Options) { options.ResolveListen = nil },
		"output":     func(options *Options) { options.OutputDir = " " },
	} {
		options := valid
		change(&options)
		if _, err := New(options); err == nil {
			t.Fatalf("New() accepted a missing %s", name)
		}
	}
}

// The raw log exists only when retained and is private. An entry holds the
// identity and label fields of one call, and no request content.
func TestRawLogIsRetainedOnlyWhenAsked(t *testing.T) {
	for _, omit := range []bool{true, false} {
		grant := admissionGrant(t, "test", &admissionBackend{})
		manager := newTestManager(t, Options{OmitRawLog: omit})
		endpoint, err := manager.StartTarget(t.Context(), grant)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := process.NewProcessClient(dialConnection(t, endpoint)).List(t.Context(), &process.ListRequest{}); status.Code(err) != codes.Unimplemented {
			t.Fatal(err)
		}
		stop(t, manager)

		rawPath := filepath.Join(filepath.Dir(endpoint.LogPaths[0]), "grpc_raw.log")
		info, err := os.Stat(rawPath)
		if omit {
			if !os.IsNotExist(err) || len(endpoint.LogPaths) != 1 {
				t.Fatalf("omitted raw log: stat = %v, log paths = %v", err, endpoint.LogPaths)
			}
			continue
		}
		if err != nil || info.Mode().Perm() != 0o600 || !slices.Equal(endpoint.LogPaths, []string{endpoint.LogPaths[0], rawPath}) {
			t.Fatalf("raw log: info = %v, err = %v, log paths = %v", info, err, endpoint.LogPaths)
		}
		content, err := os.ReadFile(rawPath)
		if err != nil {
			t.Fatal(err)
		}
		records := decodeRawGRPCRecords(t, content)
		if len(records) != 1 || records[0]["sequence"] != "1" || records[0]["sandbox_id"] != "test-sandbox" || records[0]["container_id"] != "one" ||
			records[0]["operation_class"] != "List" || records[0]["status"] != "rejected" {
			t.Fatalf("raw records = %#v", records)
		}
	}
}

func decodeRawGRPCRecords(t *testing.T, content []byte) []map[string]string {
	t.Helper()
	const begin = "--- ARIES GRPC CALL BEGIN ---\n"
	const endLine = "--- ARIES GRPC CALL END ---"
	fields := []string{"sequence", "sandbox_id", "timestamp", "operation_class", "status", "run_id", "task_id", "container_id"}
	var records []map[string]string
	for len(content) > 0 {
		rest, ok := bytes.CutPrefix(content, []byte(begin))
		if !ok {
			t.Fatalf("raw log missing begin delimiter: %q", content)
		}
		record := make(map[string]string)
		for i := 0; ; i++ {
			line, after, ok := bytes.Cut(rest, []byte{'\n'})
			if !ok {
				t.Fatalf("raw log missing end delimiter: %q", rest)
			}
			if string(line) == endLine {
				rest = after
				break
			}
			if i < len(fields) {
				value, found := bytes.CutPrefix(line, []byte(fields[i]+"="))
				if !found {
					t.Fatalf("raw log field order: got %q want %s", line, fields[i])
				}
				record[fields[i]] = string(value)
			} else {
				key, value, found := bytes.Cut(line, []byte("="))
				if !found {
					t.Fatalf("raw log line has no '=': %q", line)
				}
				record[string(key)] = string(value)
			}
			rest = after
		}
		content = rest
		records = append(records, record)
	}
	return records
}
