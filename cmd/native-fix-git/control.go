package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/hyscale-lab/aries/pkg/core"
)

const fixtureDir = "/run/aries-e1-control"
const fixturePath = fixtureDir + "/value"
const artifactName = "fixture-value"
const artifactOwner = "fixed-fixture-sequencer"

var errInjectedAfterSave = errors.New("injected after provider save before artifact publication")

// The file is the only task object on a fresh private noatime tmpfs.
// Read a bounded regular file through a pinned directory descriptor. Fail closed
// on fanotify or an inotify mark for the directory or file. Census is additional
// evidence, not an exclusion contract for arbitrary workloads.
const fixtureObserverCheck = `import os,stat,sys
def check_observers(pids):
 for pid in pids:
  for name in os.listdir("/proc/%s/fdinfo"%pid):
   try:
    with open("/proc/%s/fdinfo/%s"%(pid,name)) as src: text=src.read()
    link=os.readlink("/proc/%s/fd/%s"%(pid,name))
   except FileNotFoundError: continue
   if "inotify" in link or "fanotify" in link or any(x.startswith(("inotify ","fanotify ")) for x in text.splitlines()):
    raise RuntimeError("filesystem observer present")
`

const fixtureProbe = fixtureObserverCheck + "\ncheck_observers([pid for pid in os.listdir(\"/proc\") if pid.isdecimal()])\n" + artifactProbe

const artifactProbe = `import os,stat,sys
p=sys.argv[1]
assert os.geteuid()==0 and os.path.realpath(p)==p
d=os.open(p, os.O_DIRECTORY|os.O_NOFOLLOW)
f=os.open("value",os.O_RDONLY|os.O_NONBLOCK|os.O_NOFOLLOW,dir_fd=d)
s=os.fstat(f); ds=os.fstat(d)
assert stat.S_ISREG(s.st_mode) and stat.S_IMODE(s.st_mode)==0o600 and s.st_uid==0 and s.st_nlink==1 and s.st_size<=16
assert ds.st_uid==0 and stat.S_IMODE(ds.st_mode)==0o700 and s.st_dev==ds.st_dev
m=[l.split() for l in open("/proc/self/mountinfo") if l.split()[4]==p]
assert len(m)==1 and "noatime" in m[0][5].split(",") and m[0][m[0].index("-")+1]=="tmpfs"
sys.stdout.buffer.write(os.read(f,17))`

const discardFork = `import os,sys,select
from pathlib import Path
from types import SimpleNamespace
helper,service,out,url,sandbox,snapshot=sys.argv[1:]
sys.path.insert(0,str(Path(helper).parent))
from checkpoint import Pilot,bind,atomic
p=Pilot(SimpleNamespace(service=Path(service),output=Path(out),url=url))
assert p.work["sandbox_id"]==sandbox
p.detail(sandbox,snapshot)
proc,fd,pid,ticks=bind(Path(p.work["socket"]))
pidfd=os.pidfd_open(pid)
from checkpoint import process_status
assert process_status(proc)[1]==ticks
p.api("DELETE","/sandboxes/"+sandbox)
assert select.select([pidfd],[],[],15)[0]
p.work.update(allow_zero=True)
atomic(p.bindings,p.roles)`

func (l *lifecycle) command(ctx context.Context, program string, args ...string) ([]byte, error) {
	var out bytes.Buffer
	r, err := l.g.ExecStream(ctx, core.Command{Path: program, Args: args, Dir: l.g.Workdir()}, nil, &out, io.Discard)
	if err != nil || r.ExitCode != 0 {
		return nil, errors.New("fixture guest command failed")
	}
	return out.Bytes(), nil
}

func (l *lifecycle) inspect(ctx context.Context, id string, want string) (*snapshotArtifact, error) {
	start := time.Now()
	path := filepath.Join(l.service, "home/snapshot-store/repository/catalog/records", id+".json")
	before, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var catalog struct {
		ID        string `json:"id"`
		Deleting  bool   `json:"deleting"`
		Committed struct {
			Root   []json.RawMessage `json:"rootfs_layers"`
			Memory []json.RawMessage `json:"memory_layers"`
		} `json:"committed"`
	}
	if !uuid.MatchString(id) || json.Unmarshal(before, &catalog) != nil || catalog.ID != id || catalog.Deleting || len(catalog.Committed.Root) == 0 || len(catalog.Committed.Memory) == 0 {
		return nil, errors.New("invalid stopped snapshot catalog")
	}
	if err := l.restore(ctx, id); err != nil {
		return nil, err
	}
	data, probeErr := l.command(ctx, "python3", "-I", "-c", artifactProbe, fixtureDir)
	err = exec.CommandContext(ctx, "python3", "-I", "-c", discardFork, l.helper, l.service, l.dir, l.url, l.g.sandbox, id).Run()
	after, readErr := os.ReadFile(path)
	if err != nil || probeErr != nil || string(data) != want || readErr != nil || !bytes.Equal(before, after) {
		return nil, errors.Join(errors.New("artifact validation clone value or exit differs"), err, probeErr)
	}
	v := &snapshotArtifact{viewKey{l.dir, id, artifactOwner, artifactName}, bytes.Clone(data), sha256.Sum256([]byte(want))}
	record, err := json.Marshal(map[string]any{"branch": l.dir, "snapshot": id, "inspection_sandbox": l.g.sandbox, "confirmed_exit": true, "caller": artifactOwner, "object": artifactName, "validation_clone_path": fixturePath, "mode": "0600", "size": len(data), "sha256": fmt.Sprintf("%x", sha256.Sum256(data)), "boot_id": l.identity, "contract": "session-artifact-v1", "captured_unix_ns": time.Now().UnixNano(), "validation_ns": time.Since(start).Nanoseconds(), "catalog_sha256": fmt.Sprintf("%x", sha256.Sum256(before)), "rootfs_layers": catalog.Committed.Root, "memory_layers": catalog.Committed.Memory})
	if err != nil {
		return nil, err
	}
	return v, os.WriteFile(filepath.Join(l.dir, "view-"+id+".json"), record, 0600)
}

func (l *lifecycle) artifactControl(ctx context.Context, failure string) error {
	// One in-process owner supplies all requests. There is no bridge or listener.
	_, err := l.command(ctx, "/bin/sh", "-ec", `umask 077; mkdir "$1"; mount -t tmpfs -o size=64k,mode=0700,noatime,nosuid,nodev,noexec tmpfs "$1"; printf old > "$1/value"`, "fixture", fixtureDir)
	if err != nil {
		return err
	}
	id, err := l.publish(ctx, l.snapshot, 100) // Preparation, outside the four steps.
	if err != nil {
		return err
	}
	view, err := l.inspect(ctx, id, "old")
	if err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(l.dir, "control.jsonl"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	enc := json.NewEncoder(f)
	if err = enc.Encode(map[string]any{"fixture": "session-artifact-v1", "S0": id, "input": base, "owner": artifactOwner, "object": artifactName, "branch": l.dir, "pause_permitted": true}); err != nil {
		return err
	}
	s := session{latest: id, branch: l.dir, caller: artifactOwner, artifact: view, artifactPause: true, restore: l.restore}
	s.publish = func(ctx context.Context, parent string, step int) (string, error) {
		if failure == "before-s2" && step == 2 {
			return "", errLivePreserved
		}
		child, err := l.publish(ctx, parent, step)
		if err != nil {
			return "", err
		}
		if failure == "after-save-s2" && step == 2 {
			return "", errInjectedAfterSave
		}
		next, err := l.inspect(ctx, child, map[int]string{2: "new", 4: "end", 20: "new"}[step])
		if err == nil {
			s.artifact = next // boundary holds the admission fence until latest advances.
		}
		return child, err
	}
	requestGen := id
	for step := 1; step <= 4; step++ {
		gen := requestGen
		began := time.Now()
		op := "ReadSnapshotArtifact"
		var reply []byte
		if step%2 == 1 {
			reply, err = s.readArtifact(ctx, viewKey{l.dir, gen, artifactOwner, artifactName}, 0, 3)
		} else {
			op = "ModifyFixture"
			gen, _, err = s.begin(ctx, "", nil)
			if err != nil || gen != requestGen {
				return errors.Join(errors.New("wrong modification parent"), err)
			}
			reply, err = l.command(ctx, "/bin/sh", "-ec", `cat "$1"; printf '%s' "$2" > "$1"`, "fixture", fixturePath, map[int]string{2: "new", 4: "end"}[step])
			s.end()
		}
		if err != nil || string(reply) != []string{"old", "old", "new", "new"}[step-1] {
			return errors.Join(errors.New("wrong four-step continuation"), err)
		}
		operationNS := time.Since(began).Nanoseconds()
		r, saveErr := s.boundary(ctx, step, true)
		if err = enc.Encode(map[string]any{"operation": op, "operation_ns": operationNS, "total_step_ns": time.Since(began).Nanoseconds(), "boundary": r, "start": gen, "immutable": step%2 == 1, "reply": string(reply), "reply_sha256": fmt.Sprintf("%x", sha256.Sum256(reply))}); err != nil {
			return err
		}
		if saveErr != nil {
			if _, err := s.readArtifact(ctx, viewKey{l.dir, id, artifactOwner, artifactName}, 0, 3); err == nil {
				return errors.New("failed publication admitted stale artifact")
			}
			if errors.Is(saveErr, errInjectedAfterSave) && step == 2 && r.Action == "recovery-failed" && r.Latest == id && l.snapshot != id {
				if _, _, err := s.begin(ctx, "", nil); err == nil {
					return errors.New("ambiguous save admitted a restore")
				}
				if err := enc.Encode(map[string]any{"injected_after_provider_save": true, "provider_child": l.snapshot, "latest": r.Latest, "stale_read_rejected": true, "restore_refused": true}); err != nil {
					return err
				}
				return errors.Join(saveErr, f.Sync())
			}
			if failure == "before-s2" && step == 2 && errors.Is(saveErr, errLivePreserved) && r.Latest == id && r.Action == "publish-failed-live" {
				// Prove the retained state without opening the live object: save the
				// retained VM and verify its artifact in a disposable clone.
				recovery, err := s.boundary(ctx, 20, true)
				if err != nil || recovery.Action != "publish" {
					return errors.Join(errors.New("could not preserve changed guest"), err)
				}
				got, err := s.readArtifact(ctx, viewKey{l.dir, recovery.Latest, artifactOwner, artifactName}, 0, 3)
				if err != nil || string(got) != "new" {
					return errors.New("retained VM changed bytes lost")
				}
				if err := enc.Encode(map[string]any{"injected_before_publish": true, "latest_after_failure": gen, "stale_read_rejected": true, "recovery_boundary": recovery, "reply": string(got)}); err != nil {
					return err
				}
				return f.Sync()
			}
			return saveErr
		}
		requestGen = r.Latest
	}
	return f.Sync()
}
