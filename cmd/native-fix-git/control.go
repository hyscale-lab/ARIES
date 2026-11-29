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

// The file is the only task object on a fresh private noatime tmpfs.
// Read a bounded regular file through a pinned directory descriptor. Fail closed
// on fanotify or an inotify mark for the directory or file. Census is additional
// evidence, not an exclusion contract for arbitrary workloads.
const fixtureProbe = `import os,stat,sys
p=sys.argv[1]
assert os.geteuid()==0 and os.path.realpath(p)==p
d=os.open(p, os.O_DIRECTORY|os.O_NOFOLLOW)
f=os.open("value",os.O_RDONLY|os.O_NONBLOCK|os.O_NOFOLLOW,dir_fd=d)
s=os.fstat(f); ds=os.fstat(d)
assert stat.S_ISREG(s.st_mode) and stat.S_IMODE(s.st_mode)==0o600 and s.st_uid==0 and s.st_nlink==1 and s.st_size<=16
assert ds.st_uid==0 and stat.S_IMODE(ds.st_mode)==0o700 and s.st_dev==ds.st_dev
m=[l.split() for l in open("/proc/self/mountinfo") if l.split()[4]==p]
assert len(m)==1 and "noatime" in m[0][5].split(",") and m[0][m[0].index("-")+1]=="tmpfs"
for pid in os.listdir("/proc"):
 if not pid.isdecimal(): continue
 try:
  for name in os.listdir("/proc/"+pid+"/fdinfo"):
   try: text=open("/proc/"+pid+"/fdinfo/"+name).read()
   except FileNotFoundError: continue
   for line in text.splitlines():
    assert not line.startswith("fanotify ")
    if line.startswith("inotify "):
     fields=dict(x.split(":",1) for x in line.split()[1:] if ":" in x)
     assert int(fields["ino"],16) not in (ds.st_ino,s.st_ino) or int(fields["sdev"],16)!=((os.major(s.st_dev)<<20)|os.minor(s.st_dev))
 except FileNotFoundError: continue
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

func (l *lifecycle) inspect(ctx context.Context, id string, want string) (*immutableFile, error) {
	if err := l.restore(ctx, id); err != nil {
		return nil, err
	}
	data, probeErr := l.command(ctx, "python3", "-I", "-c", fixtureProbe, fixtureDir)
	err := exec.CommandContext(ctx, "python3", "-I", "-c", discardFork, l.helper, l.service, l.dir, l.url, l.g.sandbox, id).Run()
	if err != nil || probeErr != nil || string(data) != want {
		return nil, errors.Join(errors.New("fixture fork value, observer check or exit differs"), err, probeErr)
	}
	v, err := validatedFile(viewKey{l.dir, id, "root", fixturePath}, 0600, data, sha256.Sum256([]byte(want)), true)
	if err != nil {
		return nil, err
	}
	record, err := json.Marshal(map[string]any{"branch": l.dir, "snapshot": id, "inspection_sandbox": l.g.sandbox, "confirmed_exit": true, "caller": "root", "path": fixturePath, "mode": "0600", "size": len(data), "sha256": fmt.Sprintf("%x", sha256.Sum256(data)), "boot_id": l.identity, "contract": "isolated-noatime-single-caller", "captured_unix_ns": time.Now().UnixNano()})
	if err != nil {
		return nil, err
	}
	return v, os.WriteFile(filepath.Join(l.dir, "view-"+id+".json"), record, 0600)
}

func (l *lifecycle) control(ctx context.Context, failBeforeS2 bool) error {
	// The enclosing experiment must enforce sole admission and no external peers.
	// This is a fixed workload: no user commands, background work or watchers.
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
	if err = enc.Encode(map[string]any{"fixture": "private-noatime", "S0": id, "input": base}); err != nil {
		return err
	}
	s := session{latest: id, branch: l.dir, caller: "root", restore: l.restore, publish: func(ctx context.Context, parent string, step int) (string, error) {
		if failBeforeS2 && step == 2 {
			return "", errLivePreserved
		}
		child, err := l.publish(ctx, parent, step)
		if err != nil {
			return "", err
		}
		next, err := l.inspect(ctx, child, map[int]string{2: "new", 4: "end"}[step])
		if err == nil {
			view = next
		}
		return child, err
	}}
	for step := 1; step <= 4; step++ {
		var candidate *immutableFile
		if step%2 == 1 {
			candidate = view
		}
		gen, chosen, err := s.begin(ctx, fixturePath, candidate)
		if err != nil {
			return err
		}
		var reply []byte
		if chosen != nil {
			r, _, ok := chosen.open(viewKey{l.dir, gen, "root", fixturePath})
			if !ok {
				return errors.New("immutable binding differs")
			}
			reply, err = io.ReadAll(r)
			r.Close()
		} else if candidate == nil {
			reply, err = l.command(ctx, "/bin/sh", "-ec", `cat "$1"; printf '%s' "$2" > "$1"`, "fixture", fixturePath, map[int]string{2: "new", 4: "end"}[step])
		} else {
			return errors.New("qualified read woke the guest")
		}
		s.end()
		if err != nil || string(reply) != []string{"old", "old", "new", "new"}[step-1] {
			return errors.Join(errors.New("wrong four-step continuation"), err)
		}
		r, saveErr := s.boundary(ctx, step, true)
		if err = enc.Encode(map[string]any{"boundary": r, "start": gen, "immutable": chosen != nil, "reply": string(reply), "reply_sha256": fmt.Sprintf("%x", sha256.Sum256(reply))}); err != nil {
			return err
		}
		if saveErr != nil {
			if failBeforeS2 && step == 2 && errors.Is(saveErr, errLivePreserved) && r.Latest == id && r.Action == "publish-failed-live" {
				gen, stale, err := s.begin(ctx, fixturePath, view)
				if err != nil || stale != nil || gen != id {
					return errors.New("failed publication admitted stale read")
				}
				live, err := l.command(ctx, "python3", "-I", "-c", fixtureProbe, fixtureDir)
				s.end()
				if err != nil || string(live) != "new" {
					return errors.New("failed publication lost live state")
				}
				if err := enc.Encode(map[string]any{"injected_before_publish": true, "latest": gen, "read_source": "retained-live", "reply": string(live)}); err != nil {
					return err
				}
				// Leave the live guest in operator custody; do not issue a release receipt.
				return f.Sync()
			}
			return saveErr
		}
	}
	return f.Sync()
}
