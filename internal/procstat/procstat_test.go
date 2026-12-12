package procstat

import (
	"os"
	"os/exec"
	"slices"
	"syscall"
	"testing"
	"time"
)

func TestStartTimeTellsALiveProcessFromAnExitedOne(t *testing.T) {
	start, alive, err := StartTime(os.Getpid())
	if err != nil || !alive || start == 0 {
		t.Fatalf("this process: start=%d alive=%v err=%v", start, alive, err)
	}
	again, _, _ := StartTime(os.Getpid())
	if again != start {
		t.Fatalf("start time changed: %d then %d", start, again)
	}
	command := exec.Command("true")
	if err := command.Run(); err != nil {
		t.Fatal(err)
	}
	if _, alive, err := StartTime(command.Process.Pid); err != nil || alive {
		t.Fatalf("an exited process: alive=%v err=%v", alive, err)
	}
}

func TestProcessGroupAndEnvironmentOfAChild(t *testing.T) {
	command := exec.Command("sleep", "60")
	command.Env = []string{"PROCSTAT_MARK=child", "PATH=/usr/bin:/bin"}
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = command.Process.Kill(); _ = command.Wait() })
	pid := command.Process.Pid
	group, alive, err := ProcessGroup(pid)
	if err != nil || !alive || group != pid {
		t.Fatalf("group=%d alive=%v err=%v; the child leads its own group %d", group, alive, err, pid)
	}
	if own, _, err := ProcessGroup(os.Getpid()); err != nil || own != syscall.Getpgrp() {
		t.Fatalf("this process's group=%d err=%v, want %d", own, err, syscall.Getpgrp())
	}
	environment, err := waitForEnvironment(pid)
	if err != nil || !slices.Equal(environment, []string{"PROCSTAT_MARK=child", "PATH=/usr/bin:/bin"}) {
		t.Fatalf("environment=%q err=%v", environment, err)
	}
	pids, err := PIDs()
	if err != nil || !slices.Contains(pids, pid) || !slices.Contains(pids, os.Getpid()) {
		t.Fatalf("PIDs lack the child %d or this process: err=%v", pid, err)
	}
	_ = command.Process.Kill()
	_ = command.Wait()
	if _, alive, err := ProcessGroup(pid); err != nil || alive {
		t.Fatalf("an exited process: alive=%v err=%v", alive, err)
	}
	if _, err := Environment(pid); err == nil {
		t.Fatal("an exited process has no environment to read")
	}
}

// waitForEnvironment reads a started process's environment, which is empty
// until the kernel has set up the program the process executed: Start can
// return before that.
func waitForEnvironment(pid int) ([]string, error) {
	deadline := time.Now().Add(5 * time.Second)
	for {
		environment, err := Environment(pid)
		if err != nil || len(environment) != 0 || time.Now().After(deadline) {
			return environment, err
		}
		time.Sleep(10 * time.Millisecond)
	}
}
