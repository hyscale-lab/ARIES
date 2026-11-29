package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/hyscale-lab/aries/pkg/core"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"time"
)

// Use the stock helper's authenticated API, source attribution and pid binding.
const initial = `import json,sys,os
from pathlib import Path
from types import SimpleNamespace
helper,service,out,url,snapshot=sys.argv[1:]
sys.path.insert(0,str(Path(helper).parent))
from checkpoint import Pilot,atomic,uid,rows_after,workload_socket,bind
d=Path(out);atomic(d/"bindings.json",{"workload":{"generation":1,"socket":None,"allow_zero":False}})
p=Pilot(SimpleNamespace(service=Path(service),output=d,url=url))
p.record(uid(snapshot))
offset=p.log.stat().st_size
row=p.api("POST","/v2/sandboxes",{"templateID":snapshot,"timeout":3600,"autoResume":{"enabled":False}})
s=uid(row["sandboxID"])
(d/"initial-sandbox-id").write_text(s+"\n")
detail=p.detail(s,snapshot)
sock=workload_socket(rows_after(p.log,offset),s)
_,fd,_,_=bind(Path(sock));os.close(fd)
p.work.update(socket=sock,sandbox_id=s);atomic(p.bindings,p.roles)
print(json.dumps(dict(snapshot=snapshot,sandbox=s,token=detail["envdAccessToken"])))
`

type lifecycle struct {
	helper, service, dir, url, snapshot string
	g                                   *guest
	identity                            string
	wake                                time.Time
	step                                int
}
type reply struct {
	Snapshot, Sandbox, Token string
	Suspended                bool
}

var uuid = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func (l *lifecycle) invoke(ctx context.Context, phase string) (reply, error) {
	args := []string{l.helper, phase, l.service, l.dir, l.url, l.g.sandbox, l.snapshot, "2"}
	if l.step > 0 {
		args[6] = strconv.Itoa(l.step)
	}
	if phase == "initial" {
		args = []string{"-c", initial, l.helper, l.service, l.dir, l.url, l.snapshot}
	}
	// Neither credentials nor subprocess diagnostics enter the trace.
	out, err := exec.CommandContext(ctx, "python3", args...).Output()
	if err != nil {
		return reply{}, errors.New("stock helper failed: " + phase)
	}
	dec := json.NewDecoder(bytes.NewReader(out))
	if phase == "checkpoint" {
		var exit reply
		if dec.Decode(&exit) != nil || !exit.Suspended {
			return reply{}, errors.New("missing source exit")
		}
	}
	var r reply
	if dec.Decode(&r) != nil || dec.Decode(&struct{}{}) != io.EOF {
		return reply{}, errors.New("invalid stock helper receipt")
	}
	return r, nil
}
func (l *lifecycle) bind(ctx context.Context, r reply) error {
	if !uuid.MatchString(r.Sandbox) || r.Sandbox == l.g.sandbox || r.Snapshot != l.snapshot || r.Token == "" {
		return errors.New("invalid restored identity")
	}
	l.g.sandbox, l.g.token = r.Sandbox, r.Token
	if err := os.WriteFile(filepath.Join(l.dir, "cleanup-sandbox-id"), []byte(r.Sandbox+"\n"), 0600); err != nil {
		return err
	}
	var out bytes.Buffer
	c := core.Command{Path: "/bin/sh", Args: []string{"-ec", `test "$(id -u)" = 0 && test "$(pwd -P)" = /app/personal-site && test "$(git rev-parse --show-toplevel)" = /app/personal-site && test ! -e /tests && test ! -e /logs/verifier && command -v python3 >/dev/null && cat /proc/sys/kernel/random/boot_id`}, Dir: l.g.Workdir()}
	res, err := l.g.ExecStream(ctx, c, nil, &out, io.Discard)
	id := string(bytes.TrimSpace(out.Bytes()))
	if err != nil || res.ExitCode != 0 || !uuid.MatchString(id) || l.identity != "" && l.identity != id {
		return errors.New("guest boot, workdir, user or verifier isolation differs")
	}
	l.identity = id
	return nil
}
func (l *lifecycle) cycle(ctx context.Context) error {
	_, err := l.publish(ctx, l.snapshot, 2)
	if err != nil {
		return err
	}
	timer := time.NewTimer(time.Until(l.wake))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
	}
	return l.restore(ctx, l.snapshot)
}

func (l *lifecycle) publish(ctx context.Context, parent string, step int) (string, error) {
	if l.g.quarantined.Load() {
		return "", errors.New("guest quarantined before checkpoint")
	}
	if l.snapshot != parent {
		return "", errors.New("checkpoint parent differs")
	}
	if err := ctx.Err(); err != nil {
		return "", errors.Join(errLivePreserved, err)
	}
	l.step = step
	r, err := l.invoke(ctx, "checkpoint")
	if err != nil {
		return "", err
	}
	if !uuid.MatchString(r.Snapshot) || r.Snapshot == l.snapshot {
		return "", errors.New("invalid child snapshot")
	}
	l.snapshot = r.Snapshot
	return l.snapshot, nil
}
func (l *lifecycle) restore(ctx context.Context, id string) error {
	if id != l.snapshot {
		return errors.New("restore generation differs")
	}
	r, err := l.invoke(ctx, "restore")
	if err != nil {
		return err
	}
	return l.bind(ctx, r)
}
func newClient() *http.Client {
	return &http.Client{Transport: &http.Transport{}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}
