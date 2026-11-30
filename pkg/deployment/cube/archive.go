package cube

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strconv"
	"strings"

	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/deployment"
	"github.com/hyscale-lab/aries/pkg/runner"
)

// UploadArchive extracts a tar stream beneath destination as root, keeping
// the archive's ownership and modes.
func (manager *Manager) UploadArchive(ctx context.Context, id, destination string, archive io.Reader) error {
	if destination == "" || !strings.HasPrefix(destination, "/") || strings.ContainsRune(destination, 0) {
		return errors.New("deployment upload destination must be absolute")
	}
	var stderr bytes.Buffer
	result, err := manager.ExecStream(ctx, id, core.Command{Path: "tar", Args: []string{"-x", "-f", "-", "-C", destination}, OutputLimitBytes: maxExecOutput}, archive, io.Discard, &stderr)
	if err != nil {
		return fmt.Errorf("extract archive in Cube sandbox: %w", err)
	}
	if result.ExitCode != 0 {
		return fmt.Errorf("extract archive in Cube sandbox: exit %d: %s", result.ExitCode, strings.TrimSpace(stderr.String()))
	}
	return nil
}

// DownloadArchive returns a tar stream of source, named by its base, with the
// source's own metadata.
func (manager *Manager) DownloadArchive(ctx context.Context, id, source string) (io.ReadCloser, deployment.FileInfo, error) {
	source, err := cleanContainerPath(source)
	if err != nil {
		return nil, deployment.FileInfo{}, fmt.Errorf("invalid deployment download source: %w", err)
	}
	stat, err := manager.Exec(ctx, id, core.Command{Path: "stat", Args: []string{"-c", "%s %f", source}})
	if err != nil {
		return nil, deployment.FileInfo{}, fmt.Errorf("inspect deployment archive source: %w", err)
	}
	if stat.ExitCode != 0 {
		if strings.Contains(stat.Stderr, "No such file") {
			return nil, deployment.FileInfo{}, fmt.Errorf("deployment archive: %w: %s", runner.ErrNotFound, strings.TrimSpace(stat.Stderr))
		}
		return nil, deployment.FileInfo{}, fmt.Errorf("inspect deployment archive source: %s", strings.TrimSpace(stat.Stderr))
	}
	info, err := parseStat(stat.Stdout)
	if err != nil {
		return nil, deployment.FileInfo{}, err
	}
	streamCtx, cancel := context.WithCancel(ctx)
	reader, writer := io.Pipe()
	go func() {
		var stderr bytes.Buffer
		// An archive is as large as what it holds, so it is not held to the
		// output limit of an ordinary command.
		result, err := manager.ExecStream(streamCtx, id, core.Command{Path: "tar", Args: []string{"-c", "-f", "-", "-C", path.Dir(source), path.Base(source)}, OutputLimitBytes: maxConfiguredOutput}, nil, writer, &stderr)
		if err == nil && result.ExitCode != 0 {
			err = fmt.Errorf("exit %d", result.ExitCode)
		}
		if err != nil {
			err = fmt.Errorf("archive Cube sandbox path: %w: %s", err, strings.TrimSpace(stderr.String()))
		}
		_ = writer.CloseWithError(err)
	}()
	return &archiveStream{PipeReader: reader, cancel: cancel}, info, nil
}

type archiveStream struct {
	*io.PipeReader
	cancel context.CancelFunc
}

func (stream *archiveStream) Close() error {
	stream.cancel()
	return stream.PipeReader.Close()
}

// parseStat reads `stat -c '%s %f'`: a decimal size and the raw mode in hex.
func parseStat(output string) (deployment.FileInfo, error) {
	fields := strings.Fields(output)
	if len(fields) != 2 {
		return deployment.FileInfo{}, fmt.Errorf("unexpected stat output %q", output)
	}
	size, err := strconv.ParseInt(fields[0], 10, 64)
	if err != nil {
		return deployment.FileInfo{}, fmt.Errorf("parse stat size: %w", err)
	}
	raw, err := strconv.ParseUint(fields[1], 16, 32)
	if err != nil {
		return deployment.FileInfo{}, fmt.Errorf("parse stat mode: %w", err)
	}
	mode := fs.FileMode(raw & 0o777)
	switch raw & 0o170000 {
	case 0o100000:
	case 0o040000:
		mode |= fs.ModeDir
	case 0o120000:
		mode |= fs.ModeSymlink
	default:
		mode |= fs.ModeIrregular
	}
	return deployment.FileInfo{Size: size, Mode: mode}, nil
}

func cleanContainerPath(value string) (string, error) {
	if value == "" || strings.ContainsRune(value, 0) || !strings.HasPrefix(value, "/") {
		return "", errors.New("path must be absolute, nonempty, and NUL-free")
	}
	if path.Clean(value) != value {
		return "", errors.New("path must be clean")
	}
	if value == "/" {
		return "", errors.New("path must not be the container root")
	}
	return value, nil
}
