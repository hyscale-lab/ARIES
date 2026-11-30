//go:build linux

// Command live-export emits one bounded receipt from the stock outer guest.
package main

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const fileLimit = 8 * 1024 * 1024

var nonceFormat = regexp.MustCompile(`^[0-9a-f]{64}$`)
var files = []string{"observer.json", "terminal.json", "diagnostics", "syscalls"}
var cleanupFiles = append([]string{"observer.pending", "terminal.pending"}, files...)
var errLimit = errors.New("evidence file exceeds limit")

type receipt struct {
	Nonce   string            `json:"nonce,omitempty"`
	Boot    string            `json:"boot_id"`
	Status  string            `json:"status,omitempty"`
	Drained bool              `json:"observer_drained"`
	Removed bool              `json:"residue_removed"`
	Carried int               `json:"carried_removed"`
	Elapsed int64             `json:"guest_elapsed_ns"`
	Pins    map[string]string `json:"pins,omitempty"`
	Sizes   []int             `json:"sizes,omitempty"`
	Limited bool              `json:"evidence_limited,omitempty"`
}

func open(path string, directory bool) (*os.File, error) {
	flags := syscall.O_NOFOLLOW | syscall.O_NONBLOCK
	if directory {
		flags |= syscall.O_DIRECTORY
	}
	f, err := os.OpenFile(path, flags, 0)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil || (directory && !info.IsDir()) || (!directory && !info.Mode().IsRegular()) {
		f.Close()
		return nil, errors.New("unexpected file type")
	}
	return f, nil
}

func link(f *os.File, child string) string {
	return fmt.Sprintf("/proc/self/fd/%d/%s", f.Fd(), child)
}

func privateDir(f *os.File) bool {
	info, err := f.Stat()
	return err == nil && info.Mode().Perm() == 0700 && info.Sys().(*syscall.Stat_t).Uid == uint32(os.Geteuid())
}

func bounded(path string, max int) ([]byte, error) {
	f, err := open(path, false)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() > int64(max) {
		return nil, errLimit
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(max)+1))
	if len(data) > max {
		return nil, errLimit
	}
	return data, err
}

func mayBeUserTask(stat string) bool {
	// A missing exe is conclusive only for an exited task or a kernel thread.
	end := strings.LastIndexByte(stat, ')')
	if end < 0 {
		return true
	}
	fields := strings.Fields(stat[end+1:])
	if len(fields) < 7 {
		return true
	}
	flags, err := strconv.ParseUint(fields[6], 10, 64)
	return err != nil || !(fields[0] == "Z" || fields[0] == "X" || flags&0x00200000 != 0)
}

func visibility(root *os.File, proc string, stat func(string) (os.FileInfo, error)) string {
	var expected []os.FileInfo
	for _, name := range []string{"guest-trace", "strace"} {
		f, err := open(link(root, name), false)
		if err != nil {
			return "observer_unverified"
		}
		info, err := f.Stat()
		f.Close()
		if err != nil {
			return "observer_unverified"
		}
		expected = append(expected, info)
	}
	entries, err := os.ReadDir(proc)
	if err != nil {
		return "observer_unverified"
	}
	for _, entry := range entries {
		if _, err := strconv.ParseUint(entry.Name(), 10, 32); err != nil {
			continue
		}
		path := filepath.Join(proc, entry.Name())
		info, err := stat(filepath.Join(path, "exe"))
		if errors.Is(err, os.ErrNotExist) {
			data, statErr := bounded(filepath.Join(path, "stat"), 4096)
			if errors.Is(statErr, os.ErrNotExist) || (statErr == nil && !mayBeUserTask(string(data))) {
				continue
			}
		}
		if err != nil {
			return "observer_unverified"
		}
		for _, pin := range expected {
			if os.SameFile(pin, info) {
				return "observer_active"
			}
		}
	}
	return ""
}

func collect(root, proc, nonce string, stat func(string) (os.FileInfo, error)) (receipt, [][]byte, error) {
	row := receipt{Nonce: nonce, Status: "observer_unverified"}
	fd, err := open(root, true)
	if err != nil {
		return row, nil, err
	}
	defer fd.Close()
	if !privateDir(fd) {
		return row, nil, errors.New("trace root is not private")
	}
	lock, err := open(link(fd, "activity"), false)
	if err != nil {
		return row, nil, err
	}
	defer lock.Close()
	lockInfo, err := lock.Stat()
	if err != nil || lockInfo.Mode().Perm() != 0600 ||
		lockInfo.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) ||
		lockInfo.Sys().(*syscall.Stat_t).Nlink != 1 {
		return row, nil, errors.New("activity lock is not private")
	}
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			row.Status = "observer_active"
			return row, nil, nil
		}
		return row, nil, err
	}
	if status := visibility(fd, proc, stat); status != "" {
		row.Status = status
		return row, nil, nil
	}
	row.Drained = true
	calls, err := open(link(fd, "calls"), true)
	if err != nil {
		return row, nil, err
	}
	defer calls.Close()
	if !privateDir(calls) {
		return row, nil, errors.New("trace call root is not private")
	}
	call, err := open(link(calls, nonce), true)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return row, nil, err
	}
	row.Status = "trace_missing"
	var blobs [][]byte
	if call != nil {
		defer call.Close()
		if !privateDir(call) {
			return row, nil, errors.New("trace call directory is not private")
		}
		row.Status = "trace_exported"
		for i, name := range files {
			limit := fileLimit
			if i < 2 {
				limit = 4096
			}
			data, err := bounded(link(call, name), limit)
			switch {
			case errors.Is(err, errLimit):
				row.Limited = true
				fallthrough
			case errors.Is(err, os.ErrNotExist):
				row.Sizes = append(row.Sizes, -1)
				data = nil
			case err != nil:
				return row, nil, err
			default:
				row.Sizes = append(row.Sizes, len(data))
			}
			blobs = append(blobs, data)
		}
	}
	dirs, err := calls.ReadDir(16)
	if (err != nil && err != io.EOF) || len(dirs) > 15 {
		return row, nil, errors.New("unexpected trace cleanup scope")
	}
	var oldDirs []*os.File
	for _, entry := range dirs {
		if !entry.IsDir() || !nonceFormat.MatchString(entry.Name()) {
			return row, nil, errors.New("unexpected trace directory")
		}
		path := link(calls, entry.Name())
		old, err := open(path, true)
		if err != nil {
			return row, nil, err
		}
		defer old.Close()
		items, err := old.ReadDir(len(cleanupFiles) + 1)
		if !privateDir(old) || (err != nil && err != io.EOF) || len(items) > len(cleanupFiles) {
			return row, nil, errors.New("unexpected trace cleanup contents")
		}
		for _, item := range items {
			if !item.Type().IsRegular() || !slices.Contains(cleanupFiles, item.Name()) {
				return row, nil, errors.New("unexpected trace cleanup file")
			}
			info, err := item.Info()
			if err != nil || info.Mode().Perm()&0077 != 0 ||
				info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) ||
				info.Sys().(*syscall.Stat_t).Nlink != 1 {
				return row, nil, errors.New("trace cleanup file is not private")
			}
		}
		oldDirs = append(oldDirs, old)
	}
	// Validate the whole tree before any unlink. The activity lock remains held.
	for i, old := range oldDirs {
		for _, name := range cleanupFiles {
			if err = syscall.Unlinkat(int(old.Fd()), name); err != nil && !errors.Is(err, os.ErrNotExist) {
				return row, nil, err
			}
		}
		name := dirs[i].Name()
		if err = os.Remove(link(calls, name)); err != nil {
			return row, nil, err
		}
		if name != nonce {
			row.Carried++
		}
	}
	row.Removed = true
	return row, blobs, nil
}

func fullProc() bool {
	mounts, err := bounded("/proc/self/mountinfo", 1024*1024)
	if err != nil {
		return false
	}
	var count int
	for _, line := range strings.Split(string(mounts), "\n") {
		f := strings.Fields(line)
		if len(f) < 10 || f[4] != "/proc" {
			continue
		}
		count++
		if f[3] != "/" || f[len(f)-3] != "proc" {
			return false
		}
		for _, option := range strings.Split(f[len(f)-1], ",") {
			if strings.HasPrefix(option, "hidepid=") && option != "hidepid=0" && option != "hidepid=off" {
				return false
			}
		}
	}
	pid, err := os.Readlink("/proc/self")
	return count == 1 && err == nil && pid == strconv.Itoa(os.Getpid())
}

func run(args []string, out io.Writer) error {
	begin := time.Now()
	if len(args) < 1 || len(args) > 2 || !filepath.IsAbs(args[0]) {
		return errors.New("expected a root and optional nonce")
	}
	root := args[0]
	var row receipt
	var blobs [][]byte
	var err error
	if len(args) == 2 {
		if !nonceFormat.MatchString(args[1]) {
			return errors.New("invalid nonce")
		}
		if fullProc() {
			row, blobs, err = collect(root, "/proc", args[1], os.Stat)
		} else {
			row = receipt{Nonce: args[1], Status: "observer_unverified"}
		}
		if err != nil {
			return err
		}
	} else {
		row.Pins = map[string]string{}
		for _, name := range []string{"guest-trace", "strace", "live-export"} {
			data, err := bounded(filepath.Join(root, name), 16*1024*1024)
			if err != nil {
				return err
			}
			row.Pins[name] = fmt.Sprintf("%x", sha256.Sum256(data))
		}
	}
	boot, err := bounded("/proc/sys/kernel/random/boot_id", 64)
	if err != nil {
		return err
	}
	row.Boot, row.Elapsed = strings.TrimSpace(string(boot)), time.Since(begin).Nanoseconds()
	if err := json.NewEncoder(out).Encode(row); err != nil {
		return err
	}
	for _, blob := range blobs {
		if _, err := out.Write(blob); err != nil {
			return err
		}
	}
	return nil
}

func main() {
	args := os.Args[1:]
	watchdog := time.Second
	if len(args) == 2 && args[1] == "--diagnostic-identity" {
		args = args[:1]
		watchdog = 5 * time.Second
	} else if len(args) == 3 && args[2] == "--diagnostic-collection" && nonceFormat.MatchString(args[1]) {
		args = args[:2]
		watchdog = 5 * time.Second
	}
	time.AfterFunc(watchdog, func() { os.Exit(124) })
	if err := run(args, os.Stdout); err != nil {
		// No paths, trace strings, or tool data on stderr.
		os.Exit(1)
	}
}
