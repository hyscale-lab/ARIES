package main

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestObserverVisibilityIsRequiredBeforeReadingOrCleaning(t *testing.T) {
	for _, tc := range []struct {
		name string
		stat func(string) (os.FileInfo, error)
		want string
	}{
		{"unreadable actor", func(string) (os.FileInfo, error) { return nil, os.ErrPermission }, "observer_unverified"},
		{"active actor", os.Stat, "observer_active"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, proc := t.TempDir(), t.TempDir()
			if err := os.Chmod(root, 0700); err != nil {
				t.Fatal(err)
			}
			nonce := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
			call := filepath.Join(root, "calls", nonce)
			if err := os.MkdirAll(call, 0700); err != nil {
				t.Fatal(err)
			}
			for _, p := range []string{"activity", "guest-trace", "strace", "calls/" + nonce + "/terminal.json"} {
				if err := os.WriteFile(filepath.Join(root, p), []byte("{}"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			actor := filepath.Join(proc, "88")
			if err := os.Mkdir(actor, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(root, "strace"), filepath.Join(actor, "exe")); err != nil {
				t.Fatal(err)
			}
			report, blobs, err := collect(root, proc, nonce, tc.stat)
			if err != nil || report.Status != tc.want || report.Drained || report.Removed || len(blobs) != 0 {
				t.Fatalf("collector reached export with a possibly live observer: %+v, %v", report, err)
			}
			if _, err := os.Stat(filepath.Join(call, "terminal.json")); errors.Is(err, os.ErrNotExist) {
				t.Fatal("unverified collection removed the terminal seal")
			}
		})
	}
}

func TestExporterRetainsSealedEvidenceUntilLockIsFreeAndRejectsSymlink(t *testing.T) {
	root, proc := t.TempDir(), t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	nonce := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	call := filepath.Join(root, "calls", nonce)
	if err := os.MkdirAll(call, 0700); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"activity", "guest-trace", "strace", "calls/" + nonce + "/terminal.json"} {
		if err := os.WriteFile(filepath.Join(root, p), []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	lock, err := os.Open(filepath.Join(root, "activity"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_SH); err != nil {
		t.Fatal(err)
	}
	row, blobs, err := collect(root, proc, nonce, os.Stat)
	if err != nil || row.Status != "observer_active" || row.Drained || row.Removed || len(blobs) != 0 {
		t.Fatalf("sealed but active witness was admitted: %+v %v", row, err)
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	unknown := filepath.Join(call, "unexpected")
	if err := os.Symlink(filepath.Join(root, "activity"), unknown); err != nil {
		t.Fatal(err)
	}
	row, _, err = collect(root, proc, nonce, os.Stat)
	if err == nil || row.Removed {
		t.Fatalf("invalid cleanup tree was accepted: %+v", row)
	}
	if _, err := os.Stat(filepath.Join(call, "terminal.json")); err != nil {
		t.Fatalf("invalid cleanup tree removed its evidence: %v", err)
	}
	if err := os.Remove(unknown); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(call, 0755); err != nil {
		t.Fatal(err)
	}
	if _, _, err := collect(root, proc, nonce, os.Stat); err == nil {
		t.Fatal("accepted an observer directory with open permissions")
	}
	if err := os.Chmod(call, 0700); err != nil {
		t.Fatal(err)
	}
	row, blobs, err = collect(root, proc, nonce, os.Stat)
	if err != nil || !row.Drained || !row.Removed || row.Status != "trace_exported" ||
		len(blobs) != 4 || row.Sizes[0] != -1 || string(blobs[1]) != "{}" {
		t.Fatalf("valid drain did not export exactly one sealed frame: %+v %v", row, err)
	}
	if _, err := os.Stat(call); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("valid drain left evidence in guest: %v", err)
	}
}
