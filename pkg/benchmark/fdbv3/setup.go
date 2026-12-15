package fdbv3

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/hyscale-lab/aries/pkg/containerimage"
)

const (
	// codeDir holds the pinned upstream tree's v3 folder and licence; dataDir
	// the released examples, both relative to the root.
	codeDir      = "code"
	dataDir      = "data/fdb_v3_data_released"
	manifestName = "aries-manifest.json"

	maxCodeArchiveBytes = 256 << 20
	maxDataArchiveBytes = 4 << 30
	maxCodeFileBytes    = 32 << 20
	maxExampleFileBytes = 256 << 20
)

// httpClient fetches the pinned archives; tests replace it.
var httpClient = http.DefaultClient

// downloadStall bounds how long a download may wait for its response or for
// the next bytes of its body. It is not a total deadline, so the multi-GiB
// data archive can take as long as a slow link needs while it keeps moving;
// a server that stops sending fails setup instead of hanging it. Tests
// shorten it.
var downloadStall = 2 * time.Minute

// errDownloadStalled is the cause recorded when downloadStall elapses.
var errDownloadStalled = errors.New("download stalled")

// Pins are the configs/versions.json fdbv3 entry.
type Pins struct {
	CodeURL, CodeRevision, CodeSHA256          string
	DataURL, DataSHA256                        string
	BaseImage                                  string
	MCP, Torch, NeMoToolkit, OpenAI            string
	Pydub, PythonDotenv                        string
	ASRModel, ASRModelRevision, ASRModelSHA256 string
}

// Validate checks the fields this package relies on; pkg/config validates
// the catalog entry fully.
func (p Pins) Validate() error {
	for name, value := range map[string]string{"code_sha256": p.CodeSHA256, "data_sha256": p.DataSHA256, "asr_model_sha256": p.ASRModelSHA256} {
		if !lowerHex(value, 64) {
			return fmt.Errorf("fdbv3 pin %s must be a lowercase SHA-256 digest", name)
		}
	}
	for name, value := range map[string]string{"code_revision": p.CodeRevision, "asr_model_revision": p.ASRModelRevision} {
		if !lowerHex(value, 40) {
			return fmt.Errorf("fdbv3 pin %s must be a full commit SHA", name)
		}
	}
	for name, value := range map[string]string{"code_url": p.CodeURL, "data_url": p.DataURL} {
		parsed, err := url.Parse(value)
		if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
			return fmt.Errorf("fdbv3 pin %s must be an HTTPS URL", name)
		}
	}
	if err := containerimage.ValidatePinnedTagOnly(p.BaseImage); err != nil {
		return fmt.Errorf("fdbv3 pin base_image: %w", err)
	}
	for name, value := range map[string]string{"mcp": p.MCP, "torch": p.Torch, "nemo_toolkit": p.NeMoToolkit, "openai": p.OpenAI, "pydub": p.Pydub, "python_dotenv": p.PythonDotenv, "asr_model": p.ASRModel} {
		if value == "" || strings.ContainsAny(value, " \t\r\n\x00\"'") {
			return fmt.Errorf("fdbv3 pin %s is required", name)
		}
	}
	return nil
}

// manifest records what Setup installed: the archive pins it came from and
// the SHA-256 of every extracted file, so Tasks can confirm the files it
// hands out are the pinned ones.
type manifest struct {
	CodeRevision string            `json:"code_revision"`
	CodeSHA256   string            `json:"code_sha256"`
	DataSHA256   string            `json:"data_sha256"`
	Files        map[string]string `json:"files"`
}

// readManifest loads the root's manifest and requires it to match pins.
func readManifest(root string, pins Pins) (manifest, error) {
	content, err := os.ReadFile(filepath.Join(root, manifestName))
	if err != nil {
		return manifest{}, fmt.Errorf("read fdbv3 setup manifest (run `aries setup` for this profile): %w", err)
	}
	var loaded manifest
	if err := json.Unmarshal(content, &loaded); err != nil {
		return manifest{}, fmt.Errorf("decode fdbv3 setup manifest: %w", err)
	}
	if loaded.CodeRevision != pins.CodeRevision || loaded.CodeSHA256 != pins.CodeSHA256 || loaded.DataSHA256 != pins.DataSHA256 {
		return manifest{}, fmt.Errorf("fdbv3 root %q was prepared from different pins; remove it and run `aries setup` again", root)
	}
	if len(loaded.Files) == 0 {
		return manifest{}, errors.New("fdbv3 setup manifest lists no files")
	}
	return loaded, nil
}

// verify confirms one manifest file is a regular file with its recorded
// digest.
func (m manifest) verify(root, relative string) error {
	want, ok := m.Files[relative]
	if !ok {
		return fmt.Errorf("fdbv3 file %q is not in the setup manifest", relative)
	}
	got, err := fileSHA256(filepath.Join(root, filepath.FromSlash(relative)))
	if err != nil {
		return err
	}
	if got != want {
		return fmt.Errorf("fdbv3 file %q changed since setup", relative)
	}
	return nil
}

func (m manifest) verifyAll(root string) error {
	for _, name := range slices.Sorted(maps.Keys(m.Files)) {
		if err := m.verify(root, name); err != nil {
			return err
		}
	}
	return nil
}

// Setup prepares root from the pinned upstream code archive and data
// archive, verifying both digests before extracting anything. An existing
// root is accepted only when its manifest matches the pins and every file
// still matches the manifest. The data is never copied into the repository.
func Setup(ctx context.Context, root string, pins Pins) error {
	if err := pins.Validate(); err != nil {
		return err
	}
	root = filepath.Clean(root)
	if root == "." || root == string(filepath.Separator) {
		return fmt.Errorf("unsafe fdbv3 setup root %q", root)
	}
	if info, err := os.Stat(root); err == nil {
		if !info.IsDir() {
			return fmt.Errorf("fdbv3 setup root %q is not a directory", root)
		}
		existing, err := readManifest(root, pins)
		if err != nil {
			return err
		}
		return existing.verifyAll(root)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("inspect fdbv3 setup root %q: %w", root, err)
	}

	parent := filepath.Dir(root)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return fmt.Errorf("create fdbv3 cache parent: %w", err)
	}
	temporary, err := os.MkdirTemp(parent, ".fdbv3-setup-")
	if err != nil {
		return fmt.Errorf("create temporary fdbv3 root: %w", err)
	}
	defer os.RemoveAll(temporary)
	downloads, err := os.MkdirTemp(parent, ".fdbv3-download-")
	if err != nil {
		return fmt.Errorf("create fdbv3 download directory: %w", err)
	}
	defer os.RemoveAll(downloads)

	codeArchive := filepath.Join(downloads, "code.tar.gz")
	if err := download(ctx, pins.CodeURL, codeArchive, pins.CodeSHA256, maxCodeArchiveBytes); err != nil {
		return fmt.Errorf("download fdbv3 code archive: %w", err)
	}
	dataArchive := filepath.Join(downloads, "data.zip")
	if err := download(ctx, pins.DataURL, dataArchive, pins.DataSHA256, maxDataArchiveBytes); err != nil {
		return fmt.Errorf("download fdbv3 data archive: %w", err)
	}
	files := make(map[string]string)
	if err := extractCode(codeArchive, temporary, files); err != nil {
		return fmt.Errorf("extract fdbv3 code archive: %w", err)
	}
	if err := extractData(dataArchive, temporary, files); err != nil {
		return fmt.Errorf("extract fdbv3 data archive: %w", err)
	}
	for _, required := range append(slices.Clone(toolImageUpstreamFiles), evalImageUpstreamFiles...) {
		if _, ok := files[codeDir+"/v3/"+required]; !ok {
			return fmt.Errorf("fdbv3 code archive lacks v3/%s", required)
		}
	}
	content, err := json.MarshalIndent(manifest{CodeRevision: pins.CodeRevision, CodeSHA256: pins.CodeSHA256, DataSHA256: pins.DataSHA256, Files: files}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(temporary, manifestName), append(content, '\n'), 0o644); err != nil {
		return fmt.Errorf("write fdbv3 setup manifest: %w", err)
	}
	if err := os.Rename(temporary, root); err != nil {
		// Another setup may have installed the same pins meanwhile.
		if existing, readErr := readManifest(root, pins); readErr == nil {
			return existing.verifyAll(root)
		}
		return fmt.Errorf("install fdbv3 root at %q: %w", root, err)
	}
	return nil
}

// download fetches source to destination, refusing more than limit bytes
// and any digest other than want.
func download(ctx context.Context, source, destination, want string, limit int64) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	stalled := time.AfterFunc(downloadStall, func() { cancel(fmt.Errorf("%w: no data from %s for %s", errDownloadStalled, source, downloadStall)) })
	defer stalled.Stop()
	err := downloadWithin(ctx, source, destination, want, limit, func() { stalled.Reset(downloadStall) })
	if cause := context.Cause(ctx); err != nil && errors.Is(cause, errDownloadStalled) {
		return cause
	}
	return err
}

// downloadWithin is download under ctx, calling progress whenever body bytes
// arrive.
func downloadWithin(ctx context.Context, source, destination, want string, limit int64, progress func()) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
	if err != nil {
		return err
	}
	request.Header.Set("User-Agent", "aries-setup/1")
	response, err := httpClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: %s", source, response.Status)
	}
	file, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	digest := sha256.New()
	progress()
	written, copyErr := io.Copy(io.MultiWriter(file, digest), io.LimitReader(progressReader{response.Body, progress}, limit+1))
	if closeErr := file.Close(); copyErr == nil {
		copyErr = closeErr
	}
	if copyErr != nil {
		return copyErr
	}
	if written > limit {
		return fmt.Errorf("%s exceeds %d bytes", source, limit)
	}
	if got := hex.EncodeToString(digest.Sum(nil)); got != want {
		return fmt.Errorf("%s has SHA-256 %s, want pinned %s (a Drive interstitial page or a changed archive)", source, got, want)
	}
	return nil
}

// extractCode keeps the regular files under the archive's v3/ folder and its
// LICENSE, below codeDir. The archive's single top-level directory (GitHub's
// <repo>-<revision>/) is stripped.
func extractCode(archive, root string, files map[string]string) error {
	file, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer file.Close()
	compressed, err := gzip.NewReader(file)
	if err != nil {
		return err
	}
	defer compressed.Close()
	reader := tar.NewReader(compressed)
	for {
		header, err := reader.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if header.Typeflag != tar.TypeReg {
			continue
		}
		_, inner, found := strings.Cut(header.Name, "/")
		if !found || !(strings.HasPrefix(inner, "v3/") || inner == "LICENSE") {
			continue
		}
		if err := writeExtracted(root, codeDir+"/"+inner, reader, header.Size, maxCodeFileBytes, files); err != nil {
			return err
		}
	}
}

// extractData keeps input.wav and metadata.json of each released example
// folder, and nothing else (the archive also carries macOS metadata).
func extractData(archive, root string, files map[string]string) error {
	reader, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer reader.Close()
	examples := 0
	for _, entry := range reader.File {
		parts := strings.Split(entry.Name, "/")
		if len(parts) != 3 || parts[0] != "fdb_v3_data_released" || !ValidTaskID(parts[1]) || (parts[2] != "input.wav" && parts[2] != "metadata.json") {
			continue
		}
		if !entry.Mode().IsRegular() {
			return fmt.Errorf("%s is not a regular file", entry.Name)
		}
		content, err := entry.Open()
		if err != nil {
			return err
		}
		err = writeExtracted(root, "data/"+entry.Name, content, int64(entry.UncompressedSize64), maxExampleFileBytes, files)
		content.Close()
		if err != nil {
			return err
		}
		if parts[2] == "input.wav" {
			examples++
		}
	}
	if examples == 0 {
		return errors.New("archive has no fdb_v3_data_released/<example>/input.wav")
	}
	return nil
}

// writeExtracted writes one archive member at a cleaned relative path and
// records its digest.
func writeExtracted(root, relative string, content io.Reader, size, limit int64, files map[string]string) error {
	cleaned := path.Clean(relative)
	if cleaned != relative || strings.HasPrefix(cleaned, "../") || path.IsAbs(cleaned) || strings.Contains(cleaned, "/../") {
		return fmt.Errorf("unsafe archive path %q", relative)
	}
	if size < 0 || size > limit {
		return fmt.Errorf("%s exceeds %d bytes", relative, limit)
	}
	if _, duplicate := files[cleaned]; duplicate {
		return fmt.Errorf("archive repeats %s", relative)
	}
	destination := filepath.Join(root, filepath.FromSlash(cleaned))
	if err := os.MkdirAll(filepath.Dir(destination), 0o755); err != nil {
		return err
	}
	file, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	digest := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(file, digest), io.LimitReader(content, limit+1))
	if closeErr := file.Close(); copyErr == nil {
		copyErr = closeErr
	}
	if copyErr != nil {
		return copyErr
	}
	if written != size {
		return fmt.Errorf("%s: extracted %d bytes, archive declares %d", relative, written, size)
	}
	files[cleaned] = hex.EncodeToString(digest.Sum(nil))
	return nil
}

func fileSHA256(name string) (string, error) {
	info, err := os.Lstat(name)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%s is not a regular file", name)
	}
	file, err := os.Open(name)
	if err != nil {
		return "", err
	}
	defer file.Close()
	digest := sha256.New()
	if _, err := io.Copy(digest, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

func lowerHex(value string, length int) bool {
	if len(value) != length {
		return false
	}
	for _, character := range value {
		if !(character >= '0' && character <= '9' || character >= 'a' && character <= 'f') {
			return false
		}
	}
	return true
}

// progressReader calls progress after every read that returns bytes.
type progressReader struct {
	reader   io.Reader
	progress func()
}

func (r progressReader) Read(buffer []byte) (int, error) {
	n, err := r.reader.Read(buffer)
	if n > 0 {
		r.progress()
	}
	return n, err
}
