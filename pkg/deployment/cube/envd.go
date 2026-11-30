package cube

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/hyscale-lab/aries/pkg/core"
)

const (
	maxExecInput        = 16 << 20
	maxExecOutput       = 16 << 20
	maxConfiguredOutput = 1 << 30
	// stdinChunk is how much stdin one SendInput call carries.
	stdinChunk = 64 << 10
	// maxEnvelope bounds one Connect stream message from envd.
	maxEnvelope = 8 << 20
)

// envd runs every command as root, the only user it can switch to by name
// for every image; a numeric command user is applied with setpriv, as on
// Kubernetes.
var rootAuthorization = "Basic " + base64.StdEncoding.EncodeToString([]byte("root:"))

// Exec runs one argv to completion with buffered output. Nonzero exits are
// returned as results, not transport errors.
func (manager *Manager) Exec(ctx context.Context, id string, command core.Command) (core.CommandResult, error) {
	started := time.Now()
	if len(command.Stdin) > maxExecInput {
		return core.CommandResult{ExitCode: -1, Duration: time.Since(started)}, fmt.Errorf("Cube exec stdin exceeds %d bytes", maxExecInput)
	}
	var stdout, stderr bytes.Buffer
	var stdin io.Reader
	if len(command.Stdin) > 0 {
		stdin = bytes.NewReader(command.Stdin)
	}
	result, err := manager.ExecStream(ctx, id, command, stdin, &stdout, &stderr)
	result.Stdout = stdout.String()
	result.Stderr = stderr.String()
	return result, err
}

// ExecStream runs argv through envd's process API, streaming stdin with
// SendInput and stdout and stderr from the process's event stream.
// Cancellation closes the stream; the command may continue running.
func (manager *Manager) ExecStream(ctx context.Context, id string, command core.Command, stdin io.Reader, stdout, stderr io.Writer) (core.CommandResult, error) {
	started := time.Now()
	failure := func() core.CommandResult { return core.CommandResult{ExitCode: -1, Duration: time.Since(started)} }
	if err := validateCommand(command); err != nil {
		return failure(), err
	}
	outputLimit := command.OutputLimitBytes
	if outputLimit == 0 {
		outputLimit = maxExecOutput
	}
	if stdout == nil {
		stdout = io.Discard
	}
	if stderr == nil {
		stderr = io.Discard
	}
	access, err := manager.access(ctx, id)
	if err != nil {
		return failure(), err
	}
	execCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	if command.Timeout > 0 {
		var cancelTimeout context.CancelFunc
		execCtx, cancelTimeout = context.WithTimeout(execCtx, command.Timeout)
		defer cancelTimeout()
	}
	exceeded := func() { cancel(fmt.Errorf("Cube exec output exceeds %d bytes", outputLimit)) }
	out := &limitedWriter{writer: stdout, limit: outputLimit, onExceed: exceeded}
	errOut := &limitedWriter{writer: stderr, limit: outputLimit, onExceed: exceeded}

	argv, env := wrap(command, access.env)
	end, err := manager.runProcess(execCtx, id, access.domain, argv, env, stdin, out, errOut, cancel)
	if execCtx.Err() != nil {
		return failure(), context.Cause(execCtx)
	}
	if err != nil {
		return failure(), err
	}
	if !end.Exited {
		// envd reports a process ended by a signal as not exited; the shell
		// convention, 128 plus the signal, is what Docker reports.
		if signal, ok := signals[strings.TrimPrefix(end.Status, "signal: ")]; ok {
			return core.CommandResult{ExitCode: 128 + signal, Duration: time.Since(started)}, nil
		}
		return failure(), fmt.Errorf("Cube exec ended without an exit status: %s", end.Status)
	}
	return core.CommandResult{ExitCode: end.ExitCode, Duration: time.Since(started)}, nil
}

var signals = map[string]int{"hangup": 1, "interrupt": 2, "quit": 3, "aborted": 6, "killed": 9, "segmentation fault": 11, "broken pipe": 13, "alarm clock": 14, "terminated": 15}

// wrap applies the command's directory, user and environment the way the
// Kubernetes exec does, since envd runs everything as root. With no directory
// the command starts where the sandbox's main process runs, the image's
// working directory, as a Docker exec does.
func wrap(command core.Command, image map[string]string) ([]string, map[string]string) {
	args := append([]string{command.Path}, command.Args...)
	env := maps.Clone(image)
	if env == nil {
		env = map[string]string{}
	}
	maps.Copy(env, command.Env)
	if command.User != "" && command.User != "0:0" {
		uid, gid, _ := strings.Cut(command.User, ":")
		env["HOME"] = "/"
		args = append([]string{"setpriv", "--reuid=" + uid, "--regid=" + gid, "--clear-groups", "--no-new-privs", "--"}, args...)
	}
	if command.Dir != "" {
		args = append([]string{"/bin/sh", "-c", `cd "$1" || exit 126; shift; exec "$@"`, "aries-exec", command.Dir}, args...)
	} else {
		args = append([]string{"/bin/sh", "-c", `cd -P /proc/1/cwd || exit 126; exec "$@"`, "aries-exec"}, args...)
	}
	return args, env
}

// access returns the sandbox's envd domain and image environment, reading
// them once per sandbox.
func (manager *Manager) access(ctx context.Context, id string) (sandboxAccess, error) {
	manager.mu.Lock()
	cached := manager.sandbox[id]
	manager.mu.Unlock()
	if cached != nil && cached.domain != "" && cached.env != nil {
		return *cached, nil
	}
	domain := ""
	if cached != nil {
		domain = cached.domain
	}
	if domain == "" {
		detail, found, err := manager.detail(ctx, id)
		if err != nil {
			return sandboxAccess{}, err
		}
		if !found {
			return sandboxAccess{}, fmt.Errorf("Cube sandbox %s is absent", id)
		}
		if detail.Domain == "" {
			return sandboxAccess{}, fmt.Errorf("Cube sandbox %s has no envd domain", id)
		}
		domain = detail.Domain
	}
	// envd starts commands with its own environment, not the image's; the
	// sandbox's main process holds the image's.
	var environ bytes.Buffer
	end, err := manager.runProcess(ctx, id, domain, []string{"cat", "/proc/1/environ"}, nil, nil,
		&limitedWriter{writer: &environ, limit: 1 << 20, onExceed: func() {}}, io.Discard, func(error) {})
	if err != nil {
		return sandboxAccess{}, fmt.Errorf("read Cube sandbox %s image environment: %w", id, err)
	}
	if !end.Exited || end.ExitCode != 0 {
		return sandboxAccess{}, fmt.Errorf("read Cube sandbox %s image environment: %s", id, end.Status)
	}
	env := map[string]string{}
	for _, entry := range strings.Split(environ.String(), "\x00") {
		key, value, ok := strings.Cut(entry, "=")
		// The sandbox's working directory and Cube's own variables are not the
		// image's environment.
		if !ok || !validEnvName(key) || key == "PWD" || strings.HasPrefix(key, "CUBE_") {
			continue
		}
		env[key] = value
	}
	access := sandboxAccess{domain: domain, env: env}
	manager.mu.Lock()
	manager.sandbox[id] = &access
	manager.mu.Unlock()
	return access, nil
}

type processEnd struct {
	ExitCode int    `json:"exitCode"`
	Exited   bool   `json:"exited"`
	Status   string `json:"status"`
	Error    string `json:"error"`
}

type processEvent struct {
	Event struct {
		Start *struct {
			PID int `json:"pid"`
		} `json:"start"`
		Data *struct {
			Stdout string `json:"stdout"`
			Stderr string `json:"stderr"`
		} `json:"data"`
		End *processEnd `json:"end"`
	} `json:"event"`
}

type connectError struct {
	Error *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// runProcess starts argv through envd and copies its output until it ends.
// With stdin, a second goroutine sends it in chunks and then closes it; a
// failure to send stops the command with cancel.
func (manager *Manager) runProcess(ctx context.Context, id, domain string, argv []string, env map[string]string, stdin io.Reader, stdout, stderr io.Writer, cancel context.CancelCauseFunc) (processEnd, error) {
	host := manager.envdHost(id, domain)
	message, err := json.Marshal(map[string]any{
		"process": map[string]any{"cmd": argv[0], "args": argv[1:], "envs": env},
		"stdin":   stdin != nil,
	})
	if err != nil {
		return processEnd{}, err
	}
	envelope := make([]byte, 5, 5+len(message))
	binary.BigEndian.PutUint32(envelope[1:], uint32(len(message)))
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+host+"/process.Process/Start", bytes.NewReader(append(envelope, message...)))
	if err != nil {
		return processEnd{}, err
	}
	request.Header.Set("Content-Type", "application/connect+json")
	request.Header.Set("Connect-Protocol-Version", "1")
	request.Header.Set("Authorization", rootAuthorization)
	// envd sends keepalive events on a silent stream, which keeps CubeProxy
	// from closing a long command's connection.
	request.Header.Set("Keepalive-Ping-Interval", "50")
	response, err := manager.envd.Do(request)
	if err != nil {
		return processEnd{}, fmt.Errorf("start Cube process: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		return processEnd{}, fmt.Errorf("start Cube process: status %d: %s", response.StatusCode, strings.TrimSpace(string(body)))
	}

	// The stdin goroutine is not waited for: a client such as an SSH session
	// may keep stdin open after the process ends, and the exec returns when
	// the process does. Closing stopPump then drops what is left.
	stopPump := make(chan struct{})
	defer close(stopPump)
	reader := bufio.NewReader(response.Body)
	var end *processEnd
	for {
		flags, payload, err := readEnvelope(reader)
		if err != nil {
			return processEnd{}, fmt.Errorf("read Cube process stream: %w", err)
		}
		if flags&0x02 != 0 {
			var trailer connectError
			if len(payload) != 0 {
				if err := json.Unmarshal(payload, &trailer); err != nil {
					return processEnd{}, fmt.Errorf("decode Cube process stream end: %w", err)
				}
			}
			if trailer.Error != nil {
				return processEnd{}, fmt.Errorf("Cube process: %s: %s", trailer.Error.Code, trailer.Error.Message)
			}
			if end == nil {
				return processEnd{}, errors.New("Cube process stream ended before the process")
			}
			return *end, nil
		}
		var event processEvent
		if err := json.Unmarshal(payload, &event); err != nil {
			return processEnd{}, fmt.Errorf("decode Cube process event: %w", err)
		}
		switch {
		case event.Event.Start != nil:
			if stdin != nil {
				pid := event.Event.Start.PID
				go func() {
					if err := manager.sendStdin(ctx, host, pid, stdin, stopPump); err != nil {
						cancel(err)
					}
				}()
			}
		case event.Event.Data != nil:
			for _, stream := range []struct {
				data   string
				writer io.Writer
			}{{event.Event.Data.Stdout, stdout}, {event.Event.Data.Stderr, stderr}} {
				if stream.data == "" {
					continue
				}
				content, err := base64.StdEncoding.DecodeString(stream.data)
				if err != nil {
					return processEnd{}, fmt.Errorf("decode Cube process output: %w", err)
				}
				if _, err := stream.writer.Write(content); err != nil {
					return processEnd{}, err
				}
			}
		case event.Event.End != nil:
			end = event.Event.End
		}
	}
}

func readEnvelope(reader *bufio.Reader) (byte, []byte, error) {
	var header [5]byte
	if _, err := io.ReadFull(reader, header[:]); err != nil {
		return 0, nil, err
	}
	size := binary.BigEndian.Uint32(header[1:])
	if size > maxEnvelope {
		return 0, nil, fmt.Errorf("stream message of %d bytes exceeds %d", size, maxEnvelope)
	}
	payload := make([]byte, size)
	if _, err := io.ReadFull(reader, payload); err != nil {
		return 0, nil, err
	}
	return header[0], payload, nil
}

// sendStdin copies stdin to the process in chunks, then closes its stdin.
// Once the process has ended, stop is closed and the rest is dropped.
func (manager *Manager) sendStdin(ctx context.Context, host string, pid int, stdin io.Reader, stop <-chan struct{}) error {
	process := map[string]int{"pid": pid}
	buffer := make([]byte, stdinChunk)
	for {
		count, readErr := stdin.Read(buffer)
		select {
		case <-stop:
			return nil
		default:
		}
		if count > 0 {
			err := manager.unary(ctx, host, "SendInput", map[string]any{
				"process": process, "input": map[string]string{"stdin": base64.StdEncoding.EncodeToString(buffer[:count])},
			})
			if err != nil {
				select {
				case <-stop:
					return nil
				default:
					return fmt.Errorf("send stdin to Cube process: %w", err)
				}
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return fmt.Errorf("read stdin for Cube process: %w", readErr)
		}
	}
	if err := manager.unary(ctx, host, "CloseStdin", map[string]any{"process": process}); err != nil {
		select {
		case <-stop:
			return nil
		default:
			return fmt.Errorf("close Cube process stdin: %w", err)
		}
	}
	return nil
}

func (manager *Manager) unary(ctx context.Context, host, method string, message any) error {
	body, err := json.Marshal(message)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://"+host+"/process.Process/"+method, bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Connect-Protocol-Version", "1")
	request.Header.Set("Authorization", rootAuthorization)
	response, err := manager.envd.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	content, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("status %d: %s", response.StatusCode, strings.TrimSpace(string(content)))
	}
	return nil
}

type limitedWriter struct {
	writer   io.Writer
	wrote    int
	limit    int
	once     sync.Once
	onExceed func()
}

func (w *limitedWriter) Write(content []byte) (int, error) {
	if len(content) > w.limit-w.wrote {
		w.once.Do(w.onExceed)
		return 0, fmt.Errorf("Cube exec output exceeds %d bytes", w.limit)
	}
	written, err := w.writer.Write(content)
	w.wrote += written
	return written, err
}

func validateCommand(command core.Command) error {
	if command.Path == "" || strings.ContainsRune(command.Path, 0) {
		return errors.New("command path must be nonempty and NUL-free")
	}
	if command.Dir != "" {
		if !strings.HasPrefix(command.Dir, "/") || strings.ContainsRune(command.Dir, 0) || path.Clean(command.Dir) != command.Dir {
			return errors.New("invalid command workdir: path must be absolute, clean, and NUL-free")
		}
	}
	if command.User != "" {
		if err := validateNumericUser(command.User); err != nil {
			return fmt.Errorf("invalid command user: %w", err)
		}
	}
	if command.Timeout < 0 {
		return errors.New("command timeout must be nonnegative")
	}
	if command.OutputLimitBytes < 0 || command.OutputLimitBytes > maxConfiguredOutput {
		return fmt.Errorf("command output limit must be between 0 and %d bytes", maxConfiguredOutput)
	}
	for _, argument := range command.Args {
		if strings.ContainsRune(argument, 0) {
			return errors.New("command argument contains NUL")
		}
	}
	for key, value := range command.Env {
		if !validEnvName(key) || strings.ContainsRune(value, 0) {
			return fmt.Errorf("invalid command environment %q", key)
		}
	}
	return nil
}

func validEnvName(value string) bool {
	for index, r := range value {
		if r == '_' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || index > 0 && r >= '0' && r <= '9' {
			continue
		}
		return false
	}
	return value != ""
}

func validateNumericUser(value string) error {
	uid, gid, found := strings.Cut(value, ":")
	if !found || !decimalDigits(uid) || !decimalDigits(gid) {
		return errors.New("user must be a numeric UID:GID pair")
	}
	return nil
}

func decimalDigits(value string) bool {
	if value == "" {
		return false
	}
	for _, character := range value {
		if character < '0' || character > '9' {
			return false
		}
	}
	return true
}
