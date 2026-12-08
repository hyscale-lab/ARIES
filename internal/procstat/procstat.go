// Package procstat reads processes from /proc: a process's start time, which
// tells it apart from a later one that reuses its PID, its process group, and
// the environment it started with.
package procstat

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// StartTime returns a live process's start time in clock ticks after boot. A
// process that is gone, or a zombie, which has exited, is reported as not alive.
func StartTime(pid int) (uint64, bool, error) {
	fields, alive, err := statFields(pid)
	if err != nil || !alive {
		return 0, false, err
	}
	started, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil {
		return 0, false, fmt.Errorf("parse process start time: %w", err)
	}
	return started, true, nil
}

// ProcessGroup returns a live process's process group ID. A process that is
// gone, or a zombie, is reported as not alive.
func ProcessGroup(pid int) (int, bool, error) {
	fields, alive, err := statFields(pid)
	if err != nil || !alive {
		return 0, false, err
	}
	group, err := strconv.Atoi(fields[2])
	if err != nil {
		return 0, false, fmt.Errorf("parse process group: %w", err)
	}
	return group, true, nil
}

// Environment returns the environment a process started with. Linux shows it
// only to the process's own user; for another user's process, or one that has
// exited, it returns an error.
func Environment(pid int) ([]string, error) {
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/environ")
	if err != nil {
		return nil, err
	}
	var environment []string
	for _, entry := range bytes.Split(raw, []byte{0}) {
		if len(entry) != 0 {
			environment = append(environment, string(entry))
		}
	}
	return environment, nil
}

// PIDs lists the processes in /proc.
func PIDs() ([]int, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, fmt.Errorf("list processes: %w", err)
	}
	pids := make([]int, 0, len(entries))
	for _, entry := range entries {
		if pid, err := strconv.Atoi(entry.Name()); err == nil && pid > 0 {
			pids = append(pids, pid)
		}
	}
	return pids, nil
}

// statFields returns the fields of /proc/PID/stat after the command name, so
// fields[0] is the state (field 3), fields[2] the process group (field 5) and
// fields[19] the start time (field 22). A process that is gone, or a zombie,
// which has exited, is reported as not alive.
func statFields(pid int) ([]string, bool, error) {
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ESRCH) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	// The command name may contain spaces and parentheses; fields follow the
	// last ')'.
	end := bytes.LastIndexByte(raw, ')')
	if end < 0 {
		return nil, false, errors.New("unexpected /proc stat format")
	}
	fields := strings.Fields(string(raw[end+1:]))
	if len(fields) < 20 {
		return nil, false, errors.New("unexpected /proc stat format")
	}
	if fields[0] == "Z" || fields[0] == "X" {
		return nil, false, nil
	}
	return fields, true, nil
}
