package fdbv3

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func codeArchive(t *testing.T, extra map[string]string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	compressed := gzip.NewWriter(&buffer)
	writer := tar.NewWriter(compressed)
	files := map[string]string{"LICENSE": "CC BY-NC 4.0", "v3/README.md": "readme", "v1/other.py": "ignored"}
	for _, name := range append(append([]string{}, toolImageUpstreamFiles...), evalImageUpstreamFiles...) {
		files["v3/"+name] = "# " + name
	}
	for name, content := range extra {
		files[name] = content
	}
	for name, content := range files {
		if err := writer.WriteHeader(&tar.Header{Name: "Full-Duplex-Bench-rev/" + name, Mode: 0o644, Size: int64(len(content)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		writer.Write([]byte(content))
	}
	writer.WriteHeader(&tar.Header{Name: "Full-Duplex-Bench-rev/v3/link.py", Linkname: "/etc/passwd", Typeflag: tar.TypeSymlink})
	writer.Close()
	compressed.Close()
	return buffer.Bytes()
}

func dataArchive(t *testing.T, names map[string]string) []byte {
	t.Helper()
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for name, content := range names {
		file, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		file.Write([]byte(content))
	}
	writer.Close()
	return buffer.Bytes()
}

func digest(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

func TestSetupVerifiesPinsBeforeExtracting(t *testing.T) {
	code := codeArchive(t, nil)
	data := dataArchive(t, map[string]string{
		"fdb_v3_data_released/" + testFolder + "/input.wav":     string(wavBytes(16000, 1, 16, 160, 1)),
		"fdb_v3_data_released/" + testFolder + "/metadata.json": string(testMetadata(testExample)),
		"fdb_v3_data_released/.DS_Store":                        "junk",
		"__MACOSX/fdb_v3_data_released/._x":                     "junk",
	})
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/code.tar.gz":
			w.Write(code)
		case "/data.zip":
			w.Write(data)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	defer func(client *http.Client) { httpClient = client }(httpClient)
	httpClient = server.Client()

	pins := testPins()
	pins.CodeURL, pins.CodeSHA256 = server.URL+"/code.tar.gz", digest(code)
	pins.DataURL, pins.DataSHA256 = server.URL+"/data.zip", digest(data)

	wrong := pins
	wrong.DataSHA256 = strings.Repeat("0", 64)
	root := filepath.Join(t.TempDir(), "fdbv3")
	if err := Setup(context.Background(), root, wrong); err == nil || !strings.Contains(err.Error(), "want pinned") {
		t.Fatalf("wrong data pin error = %v", err)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("a failed setup left %s: %v", root, err)
	}

	if err := Setup(context.Background(), root, pins); err != nil {
		t.Fatal(err)
	}
	loaded, err := readManifest(root, pins)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"code/LICENSE", "code/v3/mock_apis.py", "code/v3/benchmark_data_v2.json", dataDir + "/" + testFolder + "/input.wav", dataDir + "/" + testFolder + "/metadata.json"} {
		if err := loaded.verify(root, name); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, absent := range []string{"code/v1/other.py", "code/v3/link.py", "data/fdb_v3_data_released/.DS_Store", "data/__MACOSX"} {
		if _, err := os.Lstat(filepath.Join(root, absent)); !os.IsNotExist(err) {
			t.Errorf("%s was extracted", absent)
		}
	}
	// Setup is idempotent and the prepared root loads.
	if err := Setup(context.Background(), root, pins); err != nil {
		t.Fatal(err)
	}
	benchmark := newTestBenchmark(t, root, Options{Pins: pins})
	if tasks, err := benchmark.Tasks(context.Background()); err != nil || len(tasks) != 1 {
		t.Fatalf("tasks = %#v, %v", tasks, err)
	}
	specs, err := Images(root, pins)
	if err != nil || len(specs) != 2 || string(specs[0].Files["mock_apis.py"]) != "# mock_apis.py" || specs[1].BuildArgs["ASR_REVISION"] != pins.ASRModelRevision {
		t.Fatalf("image specs = %#v, %v", specs, err)
	}

	// A file changed after setup fails the next setup.
	if err := os.WriteFile(filepath.Join(root, "code", "v3", "mock_apis.py"), []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Setup(context.Background(), root, pins); err == nil || !strings.Contains(err.Error(), "changed since setup") {
		t.Fatalf("tampered setup error = %v", err)
	}
	if changed, err := Images(root, pins); err != nil || changed[0].Image == specs[0].Image || changed[1].Image != specs[1].Image {
		t.Fatalf("a changed tool file must change only the tool image tag: %v", err)
	}
}

func TestDownloadFailsWhenTheServerStopsSending(t *testing.T) {
	defer func(stall time.Duration) { downloadStall = stall }(downloadStall)
	downloadStall = 200 * time.Millisecond
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			// Steady bytes, each within the stall bound: a slow but live link.
			for range 5 {
				w.Write([]byte("x"))
				w.(http.Flusher).Flush()
				time.Sleep(100 * time.Millisecond)
			}
			return
		}
		w.Write([]byte("partial"))
		w.(http.Flusher).Flush()
		<-release
	}))
	defer server.Close()
	defer close(release)
	defer func(client *http.Client) { httpClient = client }(httpClient)
	httpClient = server.Client()

	started := time.Now()
	err := download(context.Background(), server.URL+"/stuck", filepath.Join(t.TempDir(), "stuck"), strings.Repeat("0", 64), 1<<20)
	if !errors.Is(err, errDownloadStalled) || time.Since(started) > 5*time.Second {
		t.Fatalf("stalled download: err = %v after %s", err, time.Since(started))
	}
	if err := download(context.Background(), server.URL+"/slow", filepath.Join(t.TempDir(), "slow"), digest([]byte("xxxxx")), 1<<20); err != nil {
		t.Fatalf("a slow download that kept sending failed: %v", err)
	}
}

func TestSetupRejectsUnsafeArchives(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{}
	if err := writeExtracted(root, "code/../../escape", strings.NewReader("x"), 1, 10, files); err == nil {
		t.Fatal("path traversal accepted")
	}
	if err := writeExtracted(root, "code/big", strings.NewReader("12345"), 5, 4, files); err == nil {
		t.Fatal("oversized member accepted")
	}
	if err := writeExtracted(root, "code/short", strings.NewReader("12"), 5, 10, files); err == nil {
		t.Fatal("member shorter than declared accepted")
	}
	archive := filepath.Join(t.TempDir(), "data.zip")
	os.WriteFile(archive, dataArchive(t, map[string]string{"fdb_v3_data_released/readme.txt": "x"}), 0o600)
	if err := extractData(archive, t.TempDir(), map[string]string{}); err == nil {
		t.Fatal("data archive without examples accepted")
	}
}
