package fdbv3

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/runner"
)

const (
	testFolder  = "travel_01_62a885d5b6af18b3d4579e1b"
	testExample = "travel_01"
	// testSecret appears only in the verifier data.
	testSecret = "Tokyo-verifier-only"
)

func testPins() Pins {
	return Pins{
		CodeURL: "https://example.test/code.tar.gz", CodeRevision: strings.Repeat("a", 40), CodeSHA256: strings.Repeat("b", 64),
		DataURL: "https://example.test/data.zip", DataSHA256: strings.Repeat("c", 64),
		BaseImage: "docker.io/library/python:3.10.20-slim-bookworm", MCP: "1.30.0", Torch: "2.11.0", NeMoToolkit: "2.7.3",
		OpenAI: "2.31.0", Pydub: "0.25.1", PythonDotenv: "1.2.2",
		ASRModel: "nvidia/parakeet-tdt-0.6b-v2", ASRModelRevision: strings.Repeat("d", 40), ASRModelSHA256: strings.Repeat("e", 64),
	}
}

// wavBytes builds a PCM WAV header plus frames*blockAlign data bytes.
func wavBytes(rate, channels, bits, frames int, fill byte) []byte {
	blockAlign := channels * bits / 8
	data := bytes.Repeat([]byte{fill}, frames*blockAlign)
	var buffer bytes.Buffer
	buffer.WriteString("RIFF")
	binary.Write(&buffer, binary.LittleEndian, uint32(36+len(data)))
	buffer.WriteString("WAVEfmt ")
	binary.Write(&buffer, binary.LittleEndian, uint32(16))
	binary.Write(&buffer, binary.LittleEndian, uint16(1))
	binary.Write(&buffer, binary.LittleEndian, uint16(channels))
	binary.Write(&buffer, binary.LittleEndian, uint32(rate))
	binary.Write(&buffer, binary.LittleEndian, uint32(rate*blockAlign))
	binary.Write(&buffer, binary.LittleEndian, uint16(blockAlign))
	binary.Write(&buffer, binary.LittleEndian, uint16(bits))
	buffer.WriteString("data")
	binary.Write(&buffer, binary.LittleEndian, uint32(len(data)))
	buffer.Write(data)
	return buffer.Bytes()
}

func testMetadata(id string) []byte {
	return []byte(fmt.Sprintf(`{"id":%q,"domain":"travel_identity","title":"Simple Flight Search","difficulty":"easy",`+
		`"dialogue":[{"user":"fly me","ai":"I'll search flights to %s."}],`+
		`"expected_tool_calls":[{"function":"search_flights","args":{"destination":%q,"date":"July 15"}}]}`, id, testSecret, testSecret))
}

// writeTestRoot lays out a prepared root with a manifest, as Setup would.
func writeTestRoot(t *testing.T, pins Pins, folders ...string) string {
	t.Helper()
	root := t.TempDir()
	files := map[string][]byte{}
	for _, name := range append(append([]string{}, toolImageUpstreamFiles...), evalImageUpstreamFiles...) {
		files[codeDir+"/v3/"+name] = []byte("# pinned " + name + "\n")
	}
	for _, folder := range folders {
		files[dataDir+"/"+folder+"/input.wav"] = wavBytes(48000, 2, 32, 48000, 1)
		files[dataDir+"/"+folder+"/metadata.json"] = testMetadata(folderPattern.FindStringSubmatch(folder)[1])
	}
	digests := map[string]string{}
	for name, content := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, content, 0o644); err != nil {
			t.Fatal(err)
		}
		digest, err := fileSHA256(path)
		if err != nil {
			t.Fatal(err)
		}
		digests[name] = digest
	}
	content, err := json.Marshal(manifest{CodeRevision: pins.CodeRevision, CodeSHA256: pins.CodeSHA256, DataSHA256: pins.DataSHA256, Files: digests})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, manifestName), content, 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

func newTestBenchmark(t *testing.T, root string, options Options) *Benchmark {
	t.Helper()
	if options.Root == "" {
		options.Root = root
	}
	if options.TaskIDs == nil {
		options.TaskIDs = []string{testFolder}
	}
	if options.OutputDir == "" {
		options.OutputDir = t.TempDir()
	}
	if options.Pins == (Pins{}) {
		options.Pins = testPins()
	}
	if options.Judge == (core.ModelConfig{}) && !options.JudgeDisabled {
		options.JudgeDisabled = true
	}
	benchmark, err := New(options)
	if err != nil {
		t.Fatal(err)
	}
	return benchmark
}

// fakeSandbox keeps files in memory and answers Exec through a handler.
type fakeSandbox struct {
	mu       sync.Mutex
	files    map[string][]byte
	commands []core.Command
	exec     func(*fakeSandbox, core.Command) (core.CommandResult, error)
}

func newFakeSandbox() *fakeSandbox { return &fakeSandbox{files: map[string][]byte{}} }

func (s *fakeSandbox) Connectivity() core.HarnessConnectivity { return core.HarnessConnectivity{} }

func (s *fakeSandbox) Exec(_ context.Context, command core.Command) (core.CommandResult, error) {
	s.mu.Lock()
	s.commands = append(s.commands, command)
	handler := s.exec
	s.mu.Unlock()
	if handler == nil {
		return core.CommandResult{}, nil
	}
	return handler(s, command)
}

func (s *fakeSandbox) Upload(_ context.Context, source, destination string) error {
	content, err := os.ReadFile(source)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.files[destination] = content
	return nil
}

func (s *fakeSandbox) Download(ctx context.Context, source, destination string) error {
	return s.DownloadLimit(ctx, source, destination, 1<<40)
}

func (s *fakeSandbox) DownloadLimit(_ context.Context, source, destination string, limit int64) error {
	s.mu.Lock()
	content, ok := s.files[source]
	s.mu.Unlock()
	if !ok {
		return fmt.Errorf("%s: %w", source, runner.ErrNotFound)
	}
	if int64(len(content)) > limit {
		return errors.New("download exceeds limit")
	}
	return os.WriteFile(destination, content, 0o600)
}

func (s *fakeSandbox) file(name string) []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.files[name]
}

type fakeEvaluationSandboxes struct {
	sandbox      *fakeSandbox
	environments []core.Environment
}

func (f *fakeEvaluationSandboxes) Start(_ context.Context, environment core.Environment) (runner.Sandbox, error) {
	f.environments = append(f.environments, environment)
	return f.sandbox, nil
}
