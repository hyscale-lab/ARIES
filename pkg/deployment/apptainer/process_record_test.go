package apptainer

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/hyscale-lab/aries/pkg/deployment"
)

// A later ARIES process: it shares the state directory and nothing in memory.
func laterProcessRuntime(t *testing.T, earlier *ProcessRuntime, fake *fakeProgram) *ProcessRuntime {
	t.Helper()
	later, err := NewProcessRuntime(earlier.stateDir, earlier.executables)
	if err != nil {
		t.Fatal(err)
	}
	later.start, later.processStart, later.signalGroup = fake.start, fake.processStart, fake.signal
	return later
}

func assertRuntimeFilesGone(t *testing.T, workdir string) {
	t.Helper()
	for _, path := range []string{workdir, workdir + ".stdout.log", workdir + ".stderr.log", processRecordPath(workdir)} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s remains: %v", path, err)
		}
	}
}

func TestProcessRuntimeStopsWhatAnEarlierProcessStarted(t *testing.T) {
	earlier, fake, request := newTestProcessRuntime(t)
	ctx := context.Background()
	id, err := earlier.Create(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	if err := earlier.Start(ctx, id); err != nil {
		t.Fatal(err)
	}
	later := laterProcessRuntime(t, earlier, fake)
	if running, err := later.Running(ctx, id); err != nil || !running {
		t.Fatalf("Running in a later process = %v, %v", running, err)
	}
	if err := later.Stop(ctx, id); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(fake.signals, []syscall.Signal{syscall.SIGTERM}) || fake.alive[7001] {
		t.Fatalf("signals = %v, alive = %v", fake.signals, fake.alive)
	}
	assertRuntimeFilesGone(t, request.Workdir)
	if err := later.Stop(ctx, id); err != nil {
		t.Fatalf("repeated Stop = %v", err)
	}
	if err := laterProcessRuntime(t, earlier, fake).Stop(ctx, id); err != nil {
		t.Fatalf("Stop with no record left = %v", err)
	}
}

// Start has not run, so there is no process, but the workdir must still go.
func TestProcessRuntimeRemovesACreatedRuntimeAnEarlierProcessLeft(t *testing.T) {
	earlier, fake, request := newTestProcessRuntime(t)
	ctx := context.Background()
	id, err := earlier.Create(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	later := laterProcessRuntime(t, earlier, fake)
	if running, err := later.Running(ctx, id); err != nil || running {
		t.Fatalf("Running = %v, %v", running, err)
	}
	if err := later.Stop(ctx, id); err != nil {
		t.Fatal(err)
	}
	if len(fake.signals) != 0 {
		t.Fatalf("signals = %v", fake.signals)
	}
	assertRuntimeFilesGone(t, request.Workdir)
}

// The PID now names another process: it must not be signaled, and the record's
// files are still removed.
func TestProcessRuntimeLeavesAPIDItNoLongerOwns(t *testing.T) {
	earlier, fake, request := newTestProcessRuntime(t)
	ctx := context.Background()
	id, err := earlier.Create(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	if err := earlier.Start(ctx, id); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(processRecordPath(request.Workdir))
	if err != nil {
		t.Fatal(err)
	}
	var file processFile
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	file.Start++
	raw, err = json.Marshal(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePrivate(processRecordPath(request.Workdir), raw); err != nil {
		t.Fatal(err)
	}
	later := laterProcessRuntime(t, earlier, fake)
	if running, err := later.Running(ctx, id); err != nil || running {
		t.Fatalf("Running = %v, %v", running, err)
	}
	if err := later.Stop(ctx, id); err != nil {
		t.Fatal(err)
	}
	if len(fake.signals) != 0 || !fake.alive[7001] {
		t.Fatalf("signals = %v, alive = %v", fake.signals, fake.alive)
	}
	assertRuntimeFilesGone(t, request.Workdir)
}

func TestProcessRuntimeStopReportsARecordItCannotTrust(t *testing.T) {
	for name, content := range map[string]func(request deployment.Request) string{
		"unreadable": func(deployment.Request) string { return "{" },
		"another workdir": func(request deployment.Request) string {
			return `{"name":"` + request.Name + `","workdir":"/home/someone","pid":1,"start":1}`
		},
		"no workdir": func(request deployment.Request) string { return `{"name":"` + request.Name + `","pid":1,"start":1}` },
	} {
		t.Run(name, func(t *testing.T) {
			earlier, fake, request := newTestProcessRuntime(t)
			ctx := context.Background()
			id, err := earlier.Create(ctx, request)
			if err != nil {
				t.Fatal(err)
			}
			if err := writePrivate(processRecordPath(request.Workdir), []byte(content(request))); err != nil {
				t.Fatal(err)
			}
			later := laterProcessRuntime(t, earlier, fake)
			if err := later.Stop(ctx, id); err == nil || !strings.Contains(err.Error(), "process runtime record") {
				t.Fatalf("Stop = %v", err)
			}
			if len(fake.signals) != 0 {
				t.Fatalf("signals = %v", fake.signals)
			}
			if _, err := os.Stat(request.Workdir); err != nil {
				t.Fatalf("workdir removed on a failed lookup: %v", err)
			}
		})
	}
}

func TestProcessRuntimeRefusesAWorkdirOutsideItsStateDirectory(t *testing.T) {
	runtime, _, request := newTestProcessRuntime(t)
	request.Workdir = filepath.Join(t.TempDir(), "bridge-run-1")
	if _, err := runtime.Create(context.Background(), request); err == nil || !strings.Contains(err.Error(), "state directory") {
		t.Fatalf("Create = %v", err)
	}
	if _, err := NewProcessRuntime("relative/state", nil); err == nil {
		t.Fatal("a relative state directory was accepted")
	}
}

// The same with a real process and real signals.
func TestProcessRuntimeStopEndsARealProcessFromItsRecord(t *testing.T) {
	program, err := sleepProgram()
	if err != nil {
		t.Skip(err)
	}
	state := filepath.Join(t.TempDir(), "state")
	const entrypoint = "/usr/local/bin/aries-bridge"
	earlier, err := NewProcessRuntime(state, map[string]string{entrypoint: program})
	if err != nil {
		t.Fatal(err)
	}
	request := deployment.Request{Name: "aries-bridge-real", Workdir: filepath.Join(state, "bridge-run-1"), Entrypoint: []string{entrypoint}, Args: []string{"300"}, ServicePort: 8443}
	ctx := context.Background()
	id, err := earlier.Create(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	if err := earlier.Start(ctx, id); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(processRecordPath(request.Workdir))
	if err != nil {
		t.Fatal(err)
	}
	var file processFile
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(-file.PID, syscall.SIGKILL) })

	later, err := NewProcessRuntime(state, map[string]string{entrypoint: program})
	if err != nil {
		t.Fatal(err)
	}
	if running, err := later.Running(ctx, id); err != nil || !running {
		t.Fatalf("Running in a later process = %v, %v", running, err)
	}
	if err := later.Stop(ctx, id); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for syscall.Kill(file.PID, 0) == nil {
		if time.Now().After(deadline) {
			t.Fatalf("process %d remains after Stop", file.PID)
		}
		time.Sleep(20 * time.Millisecond)
	}
	assertRuntimeFilesGone(t, request.Workdir)
}

func sleepProgram() (string, error) {
	for _, path := range []string{"/bin/sleep", "/usr/bin/sleep"} {
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return path, nil
		}
	}
	return "", errors.New("no sleep program")
}

func readProcessFile(t *testing.T, workdir string) processFile {
	t.Helper()
	raw, err := os.ReadFile(processRecordPath(workdir))
	if err != nil {
		t.Fatal(err)
	}
	var file processFile
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	return file
}

// forgetPID is the crash window: Start saves the PID once the process is up,
// so a Runner killed in between leaves a record that names no process.
func forgetPID(t *testing.T, workdir string) int {
	t.Helper()
	file := readProcessFile(t, workdir)
	pid := file.PID
	if pid <= 0 {
		t.Fatalf("record names no process to forget")
	}
	file.PID, file.Start = 0, 0
	raw, err := json.Marshal(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(processRecordPath(workdir), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return pid
}

func startedRuntime(t *testing.T, state, name, workdir, seconds string) (*ProcessRuntime, deployment.Request, string) {
	t.Helper()
	program, err := sleepProgram()
	if err != nil {
		t.Skip(err)
	}
	const entrypoint = "/usr/local/bin/aries-bridge"
	runtime, err := NewProcessRuntime(state, map[string]string{entrypoint: program})
	if err != nil {
		t.Fatal(err)
	}
	request := deployment.Request{Name: name, Workdir: filepath.Join(state, workdir), Entrypoint: []string{entrypoint}, Args: []string{seconds}, ServicePort: 8443}
	id, err := runtime.Create(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	return runtime, request, id
}

func TestProcessRuntimeStopEndsAProcessItsRecordDoesNotName(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	ctx := context.Background()
	runtime, request, id := startedRuntime(t, state, "aries-bridge-unnamed", "bridge-run-unnamed", "301")
	if err := runtime.Start(ctx, id); err != nil {
		t.Fatal(err)
	}
	pid := forgetPID(t, request.Workdir)
	t.Cleanup(func() { _ = syscall.Kill(-pid, syscall.SIGKILL) })

	// Cleanup reads the records in a later process and maps no executables.
	later, err := NewProcessRuntime(state, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := later.Stop(ctx, id); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for syscall.Kill(pid, 0) == nil {
		if time.Now().After(deadline) {
			t.Fatalf("process %d remains after Stop reported it removed", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
	assertRuntimeFilesGone(t, request.Workdir)
}

func TestProcessRuntimeStopRemovesARecordNoProcessAnswers(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	ctx := context.Background()
	_, request, id := startedRuntime(t, state, "aries-bridge-never", "bridge-run-never", "302")
	if file := readProcessFile(t, request.Workdir); file.PID != 0 {
		t.Fatalf("a runtime that never started names process %d", file.PID)
	}
	later, err := NewProcessRuntime(state, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := later.Stop(ctx, id); err != nil {
		t.Fatal(err)
	}
	assertRuntimeFilesGone(t, request.Workdir)
}

func TestProcessRuntimeStopLeavesAnotherRunsProcessAlone(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	ctx := context.Background()
	running, theirs, theirID := startedRuntime(t, state, "aries-bridge-theirs", "bridge-run-theirs", "303")
	if err := running.Start(ctx, theirID); err != nil {
		t.Fatal(err)
	}
	pid := readProcessFile(t, theirs.Workdir).PID
	t.Cleanup(func() { _ = syscall.Kill(-pid, syscall.SIGKILL) })
	// The same bridge command, in another run's workdir, with no process of its own.
	_, ours, ourID := startedRuntime(t, state, "aries-bridge-ours", "bridge-run-ours", "303")

	later, err := NewProcessRuntime(state, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := later.Stop(ctx, ourID); err != nil {
		t.Fatal(err)
	}
	assertRuntimeFilesGone(t, ours.Workdir)
	if err := syscall.Kill(pid, 0); err != nil {
		t.Fatalf("stopping another runtime ended process %d: %v", pid, err)
	}
	if running.Stop(ctx, theirID) != nil {
		t.Fatal("stop the running runtime")
	}
}

// forgetCommand writes the record back as ARIES wrote it before it kept the
// command the runtime started, which is what an upgrade finds on disk.
func forgetCommand(t *testing.T, workdir string) {
	t.Helper()
	file := readProcessFile(t, workdir)
	file.Command = nil
	raw, err := json.Marshal(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(processRecordPath(workdir), raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestProcessRuntimeStopRefusesARecordThatCannotNameWhatHoldsItsWorkdir(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	ctx := context.Background()
	runtime, request, id := startedRuntime(t, state, "aries-bridge-upgrade", "bridge-run-upgrade", "304")
	if err := runtime.Start(ctx, id); err != nil {
		t.Fatal(err)
	}
	pid := forgetPID(t, request.Workdir)
	forgetCommand(t, request.Workdir)
	t.Cleanup(func() { _ = syscall.Kill(-pid, syscall.SIGKILL) })

	later, err := NewProcessRuntime(state, nil)
	if err != nil {
		t.Fatal(err)
	}
	err = later.Stop(ctx, id)
	if err == nil {
		t.Fatal("Stop reported a removal it could not confirm")
	}
	if !strings.Contains(err.Error(), request.Workdir) {
		t.Fatalf("the error does not name the workdir: %v", err)
	}
	if syscall.Kill(pid, 0) != nil {
		t.Fatalf("process %d is gone, so there was nothing to refuse", pid)
	}
	if _, err := os.Stat(processRecordPath(request.Workdir)); err != nil {
		t.Fatalf("the record was removed anyway: %v", err)
	}
}

func TestProcessRuntimeStopRemovesAnOldRecordWhoseProcessIsGone(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	ctx := context.Background()
	_, request, id := startedRuntime(t, state, "aries-bridge-upgrade-gone", "bridge-run-upgrade-gone", "305")
	forgetCommand(t, request.Workdir)
	later, err := NewProcessRuntime(state, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := later.Stop(ctx, id); err != nil {
		t.Fatal(err)
	}
	assertRuntimeFilesGone(t, request.Workdir)
}

// A state directory reached through a symbolic link: /proc gives a process's
// directory resolved, so the record's path has to be resolved to match it.
func TestProcessRuntimeStopEndsAProcessUnderASymlinkedStateDir(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "real")
	if err := os.Mkdir(real, 0o700); err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(root, "linked")
	if err := os.Symlink(real, linked); err != nil {
		t.Skip(err)
	}
	state := filepath.Join(linked, "state")
	ctx := context.Background()
	runtime, request, id := startedRuntime(t, state, "aries-bridge-linked", "bridge-run-linked", "306")
	if err := runtime.Start(ctx, id); err != nil {
		t.Fatal(err)
	}
	pid := forgetPID(t, request.Workdir)
	t.Cleanup(func() { _ = syscall.Kill(-pid, syscall.SIGKILL) })

	later, err := NewProcessRuntime(state, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := later.Stop(ctx, id); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if err := syscall.Kill(pid, 0); err == nil {
		t.Fatalf("process %d still runs after Stop under a symlinked state directory", pid)
	}
}

// A process running the recorded command in the recorded directory that the
// runtime did not start, so it leads no process group of its own: Stop must
// not signal another group, and must not report a removal either.
func TestProcessRuntimeStopRefusesAProcessThatLeadsNoProcessGroup(t *testing.T) {
	program, err := sleepProgram()
	if err != nil {
		t.Skip(err)
	}
	state := filepath.Join(t.TempDir(), "state")
	ctx := context.Background()
	_, request, id := startedRuntime(t, state, "aries-bridge-foreign", "bridge-run-foreign", "307")

	foreign := exec.Command(program, "307")
	foreign.Dir = request.Workdir
	if err := foreign.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = foreign.Process.Kill()
		_, _ = foreign.Process.Wait()
	})

	later, err := NewProcessRuntime(state, nil)
	if err != nil {
		t.Fatal(err)
	}
	err = later.Stop(ctx, id)
	if err == nil {
		t.Fatal("Stop reported a removal with a process of another group running the command in the workdir")
	}
	if !strings.Contains(err.Error(), "process group") {
		t.Fatalf("Stop: %v", err)
	}
	if err := foreign.Process.Signal(syscall.Signal(0)); err != nil {
		t.Fatalf("Stop ended a process it did not start: %v", err)
	}
	if _, err := os.Stat(processRecordPath(request.Workdir)); err != nil {
		t.Fatalf("Stop removed the record it refused: %v", err)
	}
}

// /proc keeps every argument, an empty one included, which Create accepts.
func TestProcCommandKeepsAnEmptyArgument(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip(err)
	}
	const sleeping = "import time; time.sleep(308)"
	running := exec.Command(python, "-c", sleeping, "")
	if err := running.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = running.Process.Kill()
		_, _ = running.Process.Wait()
	})

	// Start returns before the child has replaced this test binary with
	// python, and until it does /proc shows it no command at all.
	var command []string
	for i := 0; i < 100 && len(command) == 0; i++ {
		if i > 0 {
			time.Sleep(20 * time.Millisecond)
		}
		found, err := procCommand(running.Process.Pid)
		if err != nil {
			t.Fatal(err)
		}
		command = found
	}
	want := []string{python, "-c", sleeping, ""}
	if !slices.Equal(command, want) {
		t.Fatalf("procCommand = %q, want %q", command, want)
	}
}

// The owner tells this user's processes from another's, which matters because
// Linux refuses a process's directory to anyone who may not trace it.
func TestProcUserReadsTheOwnerOfAProcess(t *testing.T) {
	owner, alive, err := procUser(os.Getpid())
	if err != nil || !alive || owner != os.Getuid() {
		t.Fatalf("procUser(self) = %d, %v, %v, want %d, true, nil", owner, alive, err, os.Getuid())
	}
	if _, alive, err := procUser(1 << 22); err != nil || alive {
		t.Fatalf("procUser(a pid that is not running) = %v, %v, want false, nil", alive, err)
	}
	if os.Getuid() == 0 {
		t.Skip("running as root, so every process is this user's")
	}
	owner, alive, err = procUser(1)
	if err != nil || !alive {
		t.Fatalf("procUser(1) = %d, %v, %v", owner, alive, err)
	}
	if owner == os.Getuid() {
		t.Fatalf("procUser(1) = %d, this user, so another user's process cannot be told apart", owner)
	}
}
