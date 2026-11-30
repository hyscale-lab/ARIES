package cube

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hyscale-lab/aries/pkg/core"
	"github.com/hyscale-lab/aries/pkg/deployment"
	"github.com/hyscale-lab/aries/pkg/runner"
)

// fakeCube answers the Cube API and, over TLS, envd's process API. A process
// echoes its stdin to stdout, writes "err" to stderr and exits with the exit
// code in its EXIT variable.
type fakeCube struct {
	t       *testing.T
	mu      sync.Mutex
	created []map[string]any
	boxes   map[string]sandboxDetail
	starts  []startRequest
	inputs  map[int]chan []byte
	nextPID int
	// dropCreate closes the connection after creating, losing the response.
	dropCreate bool
}

type startRequest struct {
	Process struct {
		Cmd  string            `json:"cmd"`
		Args []string          `json:"args"`
		Envs map[string]string `json:"envs"`
	} `json:"process"`
	Stdin bool `json:"stdin"`
}

func newFake(t *testing.T) (*fakeCube, *Manager) {
	fake := &fakeCube{t: t, boxes: map[string]sandboxDetail{}, inputs: map[int]chan []byte{}}
	api := httptest.NewServer(http.HandlerFunc(fake.api))
	envd := httptest.NewTLSServer(http.HandlerFunc(fake.envd))
	t.Cleanup(func() { api.Close(); envd.Close() })
	ca := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: envd.Certificate().Raw})
	manager, err := New(Options{
		APIURL: api.URL, ProxyAddress: envd.Listener.Addr().String(), CA: ca,
		Templates: map[string]string{"python:3.12": "aries-python"}, TimeoutSeconds: 600,
	})
	if err != nil {
		t.Fatal(err)
	}
	// The test server's certificate names example.com, not Cube's domain.
	manager.envdHost = func(id, domain string) string {
		if domain != "cube.test" {
			t.Errorf("envd domain = %q", domain)
		}
		return "example.com"
	}
	t.Cleanup(func() { manager.Close() })
	return fake, manager
}

func (f *fakeCube) api(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	id := strings.TrimPrefix(r.URL.Path, "/sandboxes/")
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/sandboxes":
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.created = append(f.created, body)
		if body["templateID"] != "aries-python" {
			http.Error(w, `{"message":"template not found"}`, http.StatusNotFound)
			return
		}
		id := "box" + string(rune('a'+len(f.created)))
		metadata := map[string]string{"cube.product": "cubebox"}
		for key, value := range body["metadata"].(map[string]any) {
			metadata[key] = value.(string)
		}
		f.boxes[id] = sandboxDetail{SandboxID: id, TemplateID: "tpl-1", Alias: "aries-python", Domain: "cube.test", CPUMilli: 2000, MemoryMB: 4096, Metadata: metadata, State: "running"}
		if f.dropCreate {
			connection, _, _ := w.(http.Hijacker).Hijack()
			connection.Close()
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"sandboxID": id, "domain": "cube.test"})
	case r.Method == http.MethodGet && r.URL.Path == "/sandboxes":
		var list []sandboxDetail
		for _, box := range f.boxes {
			list = append(list, box)
		}
		_ = json.NewEncoder(w).Encode(list)
	case r.Method == http.MethodGet:
		box, ok := f.boxes[id]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(box)
	case r.Method == http.MethodDelete:
		if _, ok := f.boxes[id]; !ok {
			http.NotFound(w, r)
			return
		}
		delete(f.boxes, id)
		w.WriteHeader(http.StatusNoContent)
	default:
		http.Error(w, "unexpected", http.StatusBadRequest)
	}
}

func (f *fakeCube) envd(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Authorization") != rootAuthorization || r.Header.Get("Connect-Protocol-Version") != "1" {
		http.Error(w, "unauthenticated", http.StatusUnauthorized)
		return
	}
	switch r.URL.Path {
	case "/process.Process/SendInput", "/process.Process/CloseStdin":
		var body struct {
			Process struct{ PID int }      `json:"process"`
			Input   struct{ Stdin []byte } `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		input := f.inputs[body.Process.PID]
		f.mu.Unlock()
		if strings.HasSuffix(r.URL.Path, "SendInput") {
			input <- body.Input.Stdin
		} else {
			close(input)
		}
		_, _ = io.WriteString(w, "{}")
	case "/process.Process/Start":
		reader := bufio.NewReader(r.Body)
		_, payload, err := readEnvelope(reader)
		if err != nil {
			f.t.Errorf("start envelope: %v", err)
			return
		}
		var start startRequest
		_ = json.Unmarshal(payload, &start)
		f.mu.Lock()
		f.starts = append(f.starts, start)
		f.nextPID++
		pid := f.nextPID
		input := make(chan []byte, 64)
		f.inputs[pid] = input
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/connect+json")
		send := func(flags byte, message any) {
			content, _ := json.Marshal(message)
			header := make([]byte, 5)
			header[0] = flags
			binary.BigEndian.PutUint32(header[1:], uint32(len(content)))
			_, _ = w.Write(append(header, content...))
			w.(http.Flusher).Flush()
		}
		data := func(stream string, content []byte) {
			send(0, map[string]any{"event": map[string]any{"data": map[string]string{stream: base64.StdEncoding.EncodeToString(content)}}})
		}
		send(0, map[string]any{"event": map[string]any{"start": map[string]int{"pid": pid}}})
		argv := append([]string{start.Process.Cmd}, start.Process.Args...)
		switch {
		case slices.Equal(argv, []string{"cat", "/proc/1/environ"}):
			data("stdout", []byte("LANG=C.UTF-8\x00PWD=/\x00CUBE_CONTAINER=x\x00PATH=/usr/bin:/bin\x00"))
		case slices.Contains(argv, "SIGNAL"):
			send(0, map[string]any{"event": map[string]any{"end": map[string]any{"exited": false, "status": "signal: killed"}}})
			send(2, map[string]any{})
			return
		case slices.Contains(argv, "NOWAIT"):
			// The process ends without reading its stdin.
			send(0, map[string]any{"event": map[string]any{"end": map[string]any{"exitCode": 0, "exited": true, "status": "exit status 0"}}})
			send(2, map[string]any{})
			return
		case slices.Contains(argv, "FAIL"):
			send(2, map[string]any{"error": map[string]string{"code": "invalid_argument", "message": "bad"}})
			return
		default:
			if start.Stdin {
				for chunk := range input {
					data("stdout", chunk)
				}
			}
			data("stderr", []byte("err"))
		}
		exit := 0
		if start.Process.Envs["EXIT"] == "3" {
			exit = 3
		}
		send(0, map[string]any{"event": map[string]any{"end": map[string]any{"exitCode": exit, "exited": true, "status": "exit status"}}})
		send(2, map[string]any{})
	default:
		http.NotFound(w, r)
	}
}

func request() deployment.Request {
	cpu, memory := 2.0, 4096
	return deployment.Request{
		Name: "aries-sandbox-abc", Image: "python:3.12", Entrypoint: []string{"/bin/sleep"}, Args: []string{"infinity"},
		Env:    []string{"A=b=c"},
		Labels: map[string]string{"aries.managed": "true", "aries.run": "run-1", "aries.task": "task-1", "aries.component": "sandbox"},
		CPU:    &cpu, MemoryMB: &memory, Init: true, AllowImageVolumes: true,
	}
}

func TestLifecycle(t *testing.T) {
	fake, manager := newFake(t)
	ctx := context.Background()
	id, err := manager.Create(ctx, request())
	if err != nil {
		t.Fatal(err)
	}
	body := fake.created[0]
	metadata := body["metadata"].(map[string]any)
	if body["templateID"] != "aries-python" || body["timeout"] != float64(600) || metadata[nameKey] != "aries-sandbox-abc" || metadata["aries.run"] != "run-1" || body["envVars"].(map[string]any)["A"] != "b=c" {
		t.Fatalf("create = %v", body)
	}
	if err := manager.Validate(ctx, id, request(), [][]byte{[]byte("secret")}); err != nil {
		t.Fatalf("Validate = %v", err)
	}
	if err := manager.Start(ctx, id); err != nil {
		t.Fatalf("Start = %v", err)
	}
	for name, change := range map[string]func(*deployment.Request){
		"cpu":    func(r *deployment.Request) { cpu := 1.0; r.CPU = &cpu },
		"memory": func(r *deployment.Request) { memory := 1024; r.MemoryMB = &memory },
		"name":   func(r *deployment.Request) { r.Name = "other" },
		"labels": func(r *deployment.Request) { r.Labels = map[string]string{"aries.task": "task-2"} },
		"secret": func(r *deployment.Request) { r.Env = []string{"TOKEN=secret"} },
	} {
		changed := request()
		change(&changed)
		if err := manager.Validate(ctx, id, changed, [][]byte{[]byte("secret")}); err == nil {
			t.Errorf("Validate accepted a different %s", name)
		}
	}
	if err := manager.Stop(ctx, id); err != nil {
		t.Fatalf("Stop = %v", err)
	}
	if running, err := manager.Running(ctx, id); err != nil || running {
		t.Fatalf("Running after Stop = %v, %v", running, err)
	}
	if err := manager.Stop(ctx, id); err != nil {
		t.Fatalf("second Stop = %v", err)
	}
	if err := manager.LogsStream(ctx, id, io.Discard, io.Discard); !errors.Is(err, runner.ErrNotFound) {
		t.Fatalf("LogsStream of an absent sandbox = %v", err)
	}
}

func TestCreateRejectsWhatCubeCannotHonor(t *testing.T) {
	fake, manager := newFake(t)
	for name, change := range map[string]func(*deployment.Request){
		"no template": func(r *deployment.Request) { r.Image = "other:1" },
		"service":     func(r *deployment.Request) { r.ServicePort = 8443 },
		"gpu":         func(r *deployment.Request) { r.GPUs = 1 },
		"mount":       func(r *deployment.Request) { r.Mounts = []deployment.Mount{{Source: "/a", Target: "/b"}} },
		"storage":     func(r *deployment.Request) { r.StorageMB = 1024 },
		"entrypoint":  func(r *deployment.Request) { r.Entrypoint = []string{"/bin/sh"} },
	} {
		changed := request()
		change(&changed)
		if id, err := manager.Create(context.Background(), changed); err == nil || id != "" {
			t.Errorf("%s: Create = %q, %v", name, id, err)
		}
	}
	if len(fake.created) != 0 {
		t.Fatalf("a rejected request reached Cube: %v", fake.created)
	}
}

func TestCreateFindsTheSandboxOfALostResponse(t *testing.T) {
	fake, manager := newFake(t)
	fake.dropCreate = true
	id, err := manager.Create(context.Background(), request())
	if id == "" || err == nil {
		t.Fatalf("Create = %q, %v; want the created sandbox and the error", id, err)
	}
	if _, ok := fake.boxes[id]; !ok {
		t.Fatalf("recovered %q, not a created sandbox", id)
	}
}

func TestExecStream(t *testing.T) {
	fake, manager := newFake(t)
	ctx := context.Background()
	id, err := manager.Create(ctx, request())
	if err != nil {
		t.Fatal(err)
	}
	stdin := bytes.Repeat([]byte{0, 1, 0xff, 'x'}, stdinChunk/2)
	var stdout, stderr bytes.Buffer
	result, err := manager.ExecStream(ctx, id, core.Command{Path: "/bin/echo", Args: []string{"a b"}, Dir: "/work", User: "1000:1000", Env: map[string]string{"EXIT": "3", "LANG": "C"}}, bytes.NewReader(stdin), &stdout, &stderr)
	if err != nil || result.ExitCode != 3 {
		t.Fatalf("ExecStream = %+v, %v", result, err)
	}
	if !bytes.Equal(stdout.Bytes(), stdin) || stderr.String() != "err" {
		t.Fatalf("stdout %d bytes, stderr %q", stdout.Len(), stderr.String())
	}
	// The image environment is read once, then every command carries it.
	if len(fake.starts) != 2 || fake.starts[0].Process.Cmd != "cat" {
		t.Fatalf("starts = %+v", fake.starts)
	}
	start := fake.starts[1]
	want := []string{"-c", `cd "$1" || exit 126; shift; exec "$@"`, "aries-exec", "/work", "setpriv", "--reuid=1000", "--regid=1000", "--clear-groups", "--no-new-privs", "--", "/bin/echo", "a b"}
	if start.Process.Cmd != "/bin/sh" || !slices.Equal(start.Process.Args, want) || !start.Stdin {
		t.Fatalf("start = %+v", start)
	}
	env := start.Process.Envs
	if env["LANG"] != "C" || env["PATH"] != "/usr/bin:/bin" || env["HOME"] != "/" || env["PWD"] != "" || env["CUBE_CONTAINER"] != "" {
		t.Fatalf("env = %v", env)
	}

	// Without a directory, the command starts in the image's working directory.
	result, err = manager.Exec(ctx, id, core.Command{Path: "true"})
	if err != nil || result.ExitCode != 0 || result.Stderr != "err" {
		t.Fatalf("Exec = %+v, %v", result, err)
	}
	if args := fake.starts[2].Process.Args; args[1] != `cd -P /proc/1/cwd || exit 126; exec "$@"` || fake.starts[2].Stdin {
		t.Fatalf("start without a directory = %+v", fake.starts[2])
	}

	if result, err := manager.Exec(ctx, id, core.Command{Path: "SIGNAL"}); err != nil || result.ExitCode != 137 {
		t.Fatalf("signalled = %+v, %v", result, err)
	}
	if _, err := manager.Exec(ctx, id, core.Command{Path: "FAIL"}); err == nil || !strings.Contains(err.Error(), "invalid_argument") {
		t.Fatalf("stream error = %v", err)
	}
	if _, err := manager.Exec(ctx, id, core.Command{Path: "true", OutputLimitBytes: 2}); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("output limit = %v", err)
	}
	for name, command := range map[string]core.Command{
		"user":    {Path: "true", User: "root"},
		"dir":     {Path: "true", Dir: "relative"},
		"timeout": {Path: "true", Timeout: -time.Second},
	} {
		if _, err := manager.Exec(ctx, id, command); err == nil {
			t.Errorf("%s: invalid command accepted", name)
		}
	}
}

// An SSH client may keep a command's stdin open after the command ends; the
// exec still returns when the process does.
func TestExecReturnsWhenTheProcessEndsWithStdinOpen(t *testing.T) {
	_, manager := newFake(t)
	ctx := context.Background()
	id, err := manager.Create(ctx, request())
	if err != nil {
		t.Fatal(err)
	}
	stdin, writer := io.Pipe()
	defer writer.Close()
	done := make(chan error, 1)
	go func() {
		_, err := manager.ExecStream(ctx, id, core.Command{Path: "NOWAIT"}, stdin, io.Discard, io.Discard)
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("ExecStream = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ExecStream waited for stdin after the process ended")
	}
}

func TestBridgeTargetMustBeTheTasksSandbox(t *testing.T) {
	_, manager := newFake(t)
	ctx := context.Background()
	id, err := manager.Create(ctx, request())
	if err != nil {
		t.Fatal(err)
	}
	target := core.BridgeTarget{RunID: "run-1", TaskID: "task-1", SandboxID: "aries-sandbox-abc", Backend: "cube", RuntimeID: id}
	if err := manager.ValidateBridgeTarget(ctx, target); err != nil {
		t.Fatalf("ValidateBridgeTarget = %v", err)
	}
	for name, change := range map[string]func(*core.BridgeTarget){
		"run":     func(t *core.BridgeTarget) { t.RunID = "run-2" },
		"task":    func(t *core.BridgeTarget) { t.TaskID = "task-2" },
		"sandbox": func(t *core.BridgeTarget) { t.SandboxID = "other" },
		"runtime": func(t *core.BridgeTarget) { t.RuntimeID = "boxz" },
		"backend": func(t *core.BridgeTarget) { t.Backend = "docker" },
	} {
		changed := target
		change(&changed)
		if err := manager.ValidateBridgeTarget(ctx, changed); err == nil {
			t.Errorf("%s: a foreign target was accepted", name)
		}
	}
}
