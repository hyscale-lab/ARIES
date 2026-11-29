package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestUnqualifiedControlRefusesBeforeGuestStart(t *testing.T) {
	if os.Getenv("ARIES_CONTROL_PREFLIGHT_TEST") == "1" {
		os.Args = []string{"native-fix-git", "-positive-control", "isolated-noatime-single-caller"}
		err := run(context.Background())
		if err == nil || !strings.Contains(err.Error(), "no enforced fixture admission and observer guard") {
			os.Exit(2)
		}
		os.Exit(0)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestUnqualifiedControlRefusesBeforeGuestStart$")
	cmd.Env = append(os.Environ(), "ARIES_CONTROL_PREFLIGHT_TEST=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
}

func TestStockHelperArguments(t *testing.T) {
	dir := t.TempDir()
	helper := filepath.Join(dir, "helper.py")
	err := os.WriteFile(helper, []byte(`import pathlib,sys,json
pathlib.Path(sys.argv[3],"argv").write_text("\n".join(sys.argv[1:]))
if sys.argv[1]=="checkpoint":print('{"suspended":true}')
print('{}')`), 0600)
	if err != nil {
		t.Fatal(err)
	}
	l := lifecycle{helper: helper, service: "service", dir: dir, url: "url", snapshot: base, g: &guest{sandbox: "sandbox"}, step: 100}
	for _, phase := range []string{"checkpoint", "restore"} {
		if _, err := l.invoke(context.Background(), phase); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(filepath.Join(dir, "argv"))
		if err != nil || string(b) != strings.Join([]string{phase, "service", dir, "url", "sandbox", base, "100"}, "\n") {
			t.Fatal(phase, string(b), err)
		}
	}
}

func TestInspectorPreservesOneShotOpen(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "value")
	if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	fd, err := unix.InotifyInit1(unix.IN_NONBLOCK | unix.IN_CLOEXEC)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	if _, err = unix.InotifyAddWatch(fd, path, unix.IN_OPEN|unix.IN_ONESHOT); err != nil {
		t.Fatal(err)
	}
	// Put the real observer in the inspector's PID scope. Keep the independent
	// queue reader in this parent process. Rejection must precede any path open.
	// Use this PID alone because unprivileged local tests cannot inspect all
	// host PIDs. Run the rest of the production probe, including its file open.
	probe := strings.Replace(fixtureProbe, `[pid for pid in os.listdir("/proc") if pid.isdecimal()]`, `[os.getpid()]`, 1)
	cmd := exec.Command("python3", "-I", "-c", probe, dir)
	dup, err := unix.Dup(fd)
	if err != nil {
		t.Fatal(err)
	}
	file := os.NewFile(uintptr(dup), "watch")
	defer file.Close()
	cmd.ExtraFiles = []*os.File{file}
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "filesystem observer present") {
		t.Fatalf("inspector failed to identify watcher: %s %v", out, err)
	}
	var buf [64]byte
	if _, err = unix.Read(fd, buf[:]); err != unix.EAGAIN {
		t.Fatal("inspector consumed watch", err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if n, err := unix.Read(fd, buf[:]); err != nil || n < unix.SizeofInotifyEvent {
		t.Fatal("watch did not survive", n, err)
	}
}

func TestStagedPublicationCannotRestoreParent(t *testing.T) {
	dir := t.TempDir()
	helper := filepath.Join(dir, "helper.py")
	if err := os.WriteFile(helper, []byte(`import pathlib,sys
assert sys.argv[1]=="checkpoint"
pathlib.Path(sys.argv[3],"staged").touch()
print('{"suspended":true}',flush=True)
sys.exit(1)`), 0600); err != nil {
		t.Fatal(err)
	}
	l := lifecycle{helper: helper, dir: dir, snapshot: base, g: &guest{sandbox: "guest"}}
	restores := 0
	s := session{latest: base, live: true, dirty: true, publish: l.publish, restore: func(context.Context, string) error { restores++; return nil }}
	r, err := s.boundary(context.Background(), 2, true)
	if _, e := os.Stat(filepath.Join(dir, "staged")); e != nil {
		t.Fatal(e)
	}
	if err == nil || r.Action != "recovery-failed" || r.Latest != base {
		t.Fatal(r, err)
	}
	if _, _, err := s.begin(context.Background(), fixturePath, nil); err == nil || restores != 0 {
		t.Fatal("uncertain publication admitted fallback", restores, err)
	}
}
