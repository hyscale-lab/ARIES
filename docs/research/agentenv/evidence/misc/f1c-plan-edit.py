import sys
p = '/tmp/opencode/freight-direct.eMOTvO/F1-native-run-plan.md'
s = open(p).read()

def rep(old, new):
    global s
    n = s.count(old)
    if n != 1:
        sys.exit("count %d for: %s" % (n, old[:80]))
    s = s.replace(old, new)

# --- header
rep('# F1 native run plan: gates A5 to E4 (revision 2)\n',
    '# F1 native run plan: gates A5 to E4 (revision 3)\n')
rep('''**Revision 2.** It corrects review items R1 to R16 and tester items T1 to T5
of `F1-native-run-plan-review-findings.md`. It applies the F1C files to steps
1, 2, 6, 10 and 28. It fills the F1B pins.''',
'''**Revision 3.** It corrects items P1 to P9 of `F1C-review-findings-r1.md` and
applies `F1-lead-decisions-f1c.md`: `RUN`, `BACKING` and `MANIFEST` are
literals **[change P1–P9, lead]**. The markers of revision 2 stay.
**Revision 2** corrected review items R1 to R16 and tester items T1 to T5
of `F1-native-run-plan-review-findings.md`. It applied the F1C files to steps
1, 2, 6, 10 and 28. It filled the F1B pins.''')

# --- rules
rep('''- **Stop rule.** A stop condition ends the gate. Write the partial evidence to
  the spool. Notify the lead. Do not continue with the next gate.''',
'''- **Stop rule.** A stop condition ends the gate. Write the partial evidence to
  the spool. Notify the lead. Do not continue with the next gate. **[change
  lead]** Stop on the first failure: each stop condition of this plan ends the
  run (`F1-lead-decisions-f1c.md` item 10).
- **[change lead] Permitted calls.** The wrapper permits any `aenv`
  subcommand, but no `push`, `build` or `pack` call is permitted
  (`F1-lead-decisions-f1c.md` item 3). The steps of this plan are the only
  permitted sequence of calls.
- **[change S1, S2] Launcher stops.** The launcher closes its own scope on X1
  (seed copy), X2 (registry does not start with the read-only data bind), X3
  (stock set changed) and X4 (default route). If it stops before the server
  starts, no process of the scope remains and the scope directory stays without
  `server.pid`. Do not run the teardown on such a scope: it refuses by design.
  Return to the lead.''')

# --- symbols
rep('''| `BACKING`, `MANIFEST` | The independent backing with the 23 seed files, and its `parent-seed.json` (digest `7d725507…17170`). The lead supplies both paths. | step 1 | [change F1C] |
| `RUN` | 64 lowercase hex, fresh on the local machine: `openssl rand -hex 32` | step 0 | |''',
'''| `BACKING` | `/local/freight-optimistic-pair.zCxOIi/stock/home/snapshot-store/repository`. Fallback, only if that path is absent: `/local/freight-optimistic-pair.zCxOIi/release-pin/home/snapshot-store/repository` (`F1-lead-decisions-f1c.md` item 4) | step 1 | [change P5] |
| `MANIFEST` | `$SPOOL/parent-seed.json`: the local `/tmp/opencode/team.lQMPNH/freight-optimistic-pair.zCxOIi/parent-seed.json`, digest `7d725507…17170`, transferred in step 0 (item 5) | step 0 | [change P5] |
| `RUN` | `ce4a4a9f7433c55b62ec726567cfc6dd41fa7422f198b0aa8ab5d2ec8873122e` (literal) | fixed | [change P5] |
| `TOOLRC` | the CLI exit status of the fixture call of step 20; the only source of `STATUS` | step 20 | [change P2] |''')
rep('''| `PEER`, `PEER_TICKS` | VMM peer PID and its start ticks from `SO_PEERCRED` | step 9 | [change F1C] |''',
    '''| `PEER`, `PEER_TICKS` | VMM peer PID and its start ticks from `SO_PEERCRED` | step 9, again step 28 | [change F1C, P7] |''')

# --- setup block
rep('''JOIN=d675d485d684299d37db75898d5f24a1f68c092ffd32fd6c857dbf913ef44b50
ROOT=/opt/freight-f1-$RUN
GROOT=/workload/rootfs$ROOT
```''',
'''JOIN=d675d485d684299d37db75898d5f24a1f68c092ffd32fd6c857dbf913ef44b50
RUN=ce4a4a9f7433c55b62ec726567cfc6dd41fa7422f198b0aa8ab5d2ec8873122e   # [change P5] literal
SPOOL="$HOME/f1-native-$RUN"; mkdir -m 0700 "$SPOOL" "$SPOOL/raw"
SCOPE=/local/zb-study3-stock/f1-$RUN
ROOT=/opt/freight-f1-$RUN
GROOT=/workload/rootfs$ROOT
```''')
rep('''**[change R3]** Capture pattern for every call: `f1cli "$OUT" && rc=0 || rc=$?`.
**[change R5]** Watchdog watch:''',
'''**[change R3]** Capture pattern for every call: `f1cli "$OUT" && crc=0 || crc=$?`.
**[change P2]** `rc` belongs to the fixture call of step 20 only. Every other
capture uses `crc`. At the end of step 20, `TOOLRC=$rc`; step 24 uses
`STATUS=$TOOLRC`; step 26 tests `$TOOLRC`.
**[change R5]** Watchdog watch:''')

# --- step 0 block
rep('''```bash
RUN=$(openssl rand -hex 32)
SSHW=/tmp/opencode/team.52a93U/memory-baseline/replacement-ssh-long
''', '''```bash
RUN=ce4a4a9f7433c55b62ec726567cfc6dd41fa7422f198b0aa8ab5d2ec8873122e   # [change P5] literal
SSHW=/tmp/opencode/team.52a93U/memory-baseline/replacement-ssh-long
sha256sum /tmp/opencode/team.lQMPNH/freight-optimistic-pair.zCxOIi/parent-seed.json   # [change P5] must be 7d725507213d97ff469c3c1d8d9a9b7f596ccae98a30ec995ead5011ce177170
''')
rep('''tar -C "$(dirname "$JOIN_SRC")" -cf - join.py | "$SSHW" "tar -C \\$HOME/f1-native-$RUN -xf -"
"$SSHW" "cd \\$HOME/f1-native-$RUN && sha256sum F1C-scope-serve.sh F1C-f1cli.sh F1C-vmm-holder.py F1C-scope-teardown.sh join.py && ( cd F1-native-746401ef-v2-rerun-glm54 && sha256sum -c SHA256SUMS && sha256sum SHA256SUMS )"
```

Stop if: the kit digest is not `341992cf…0508`, `join.py` is not `$JOIN`, or
any F1C digest differs from the F1C handoff.

Then on the worker: `SPOOL="$HOME/f1-native-$RUN"; mkdir -m 0700 "$SPOOL/raw"`.''',
'''tar -C "$(dirname "$JOIN_SRC")" -cf - join.py | "$SSHW" "tar -C \\$HOME/f1-native-$RUN -xf -"
tar -C /tmp/opencode/team.lQMPNH/freight-optimistic-pair.zCxOIi -cf - parent-seed.json | "$SSHW" "tar -C \\$HOME/f1-native-$RUN -xf -"   # [change P5]
"$SSHW" "cd \\$HOME/f1-native-$RUN && sha256sum F1C-scope-serve.sh F1C-f1cli.sh F1C-vmm-holder.py F1C-scope-teardown.sh join.py parent-seed.json && ( cd F1-native-746401ef-v2-rerun-glm54 && sha256sum -c SHA256SUMS && sha256sum SHA256SUMS )"
```

Stop if: the kit digest is not `341992cf…0508`, `join.py` is not `$JOIN`,
`parent-seed.json` is not `7d725507…17170`, or any F1C digest differs from the
F1C handoff. The worker setup block of section 1 then sets `SPOOL` and `SCOPE`
from the literal `RUN` **[change P5]**.''')

# --- step 1
rep('''digest of `F1C-scope-serve.sh` and the two command lines below.**
`BACKING` and `MANIFEST` are the two arguments that the lead supplies.

```bash
SCOPE=/local/zb-study3-stock/f1-$RUN
BACKING=$1; MANIFEST=$2            # the two paths from the lead
"$SPOOL/f1c/F1C-scope-serve.sh" --check "$SCOPE" "$BACKING" "$MANIFEST" >>"$SPOOL/scope-serve.log" 2>&1 && rc=0 || rc=$?
tail -n 3 "$SPOOL/scope-serve.log" | grep -q 'CHECK-PASS' && echo 'refusal tests pass' || echo 'stop: the refusal tests did not pass (rc='"$rc"')'
nohup''',
'''digest of `F1C-scope-serve.sh` and the two command lines below.**
**[change P5]** `BACKING` and `MANIFEST` are literals
(`F1-lead-decisions-f1c.md` items 4 and 5). The fallback backing is used only
when the `--check` refuses with `R2 backing is not a directory`.

```bash
BACKING=/local/freight-optimistic-pair.zCxOIi/stock/home/snapshot-store/repository      # [change P5] literal
MANIFEST=$SPOOL/parent-seed.json                                                           # [change P5] literal
"$SPOOL/f1c/F1C-scope-serve.sh" --check "$SCOPE" "$BACKING" "$MANIFEST" >>"$SPOOL/scope-serve.log" 2>&1 && crc=0 || crc=$?
if tail -n 3 "$SPOOL/scope-serve.log" | grep -q 'REFUSED R2 backing is not a directory'; then
  BACKING=/local/freight-optimistic-pair.zCxOIi/release-pin/home/snapshot-store/repository   # [change P5] fallback literal
  "$SPOOL/f1c/F1C-scope-serve.sh" --check "$SCOPE" "$BACKING" "$MANIFEST" >>"$SPOOL/scope-serve.log" 2>&1 && crc=0 || crc=$?
fi
tail -n 3 "$SPOOL/scope-serve.log" | grep -q 'CHECK-PASS' && echo "refusal tests pass (backing $BACKING)" || echo "stop: the refusal tests did not pass (crc=$crc)"
nohup''')
rep('''The launcher refuses before any change on: not root or wrong namespaces (R1),
scope path or existing path (R2), a pinned digest (R3), the seed manifest or
any seed hash (R4), a port in use (R5). It copies the 23 seed files into a
private store under the scope home, from the backing, read only. Stop if: any
`REFUSED` or `STOP` line appears, no `serving` line appears within 90 s, or a
`stock-before:` line differs from the Phase A list **[change R8]**. The
launcher opens no file of the stock scope and signals none.''',
'''The launcher refuses before any change on: not root or wrong namespaces (R1),
scope path, existing path, a symlink as scope parent, a missing backing or
manifest, or a backing whose canonical path is inside the stock home (R2),
a pinned digest or a missing registry data directory (R3), the seed manifest
or any seed hash (R4), a port in use (R5). **[change S3]** The backing is
reduced to its canonical path (`realpath -e`) before the stock-home test. It
copies the 23 seed files into a private store under the scope home, from the
backing, read only, with the backing as the working directory of the copy
**[change S1]**. **[change S2]** In the private mount namespace it binds the
registry data directory read-only (`--bind`, then `remount,bind,ro`) and binds
`/etc/overlaybd` with `-o ro`. It closes the scope when the registry does not
answer `/v2/` within 30 s or dies. Stop if: any `REFUSED` or `STOP` line
appears, no `serving` line appears within 90 s, or a `stock-before:` line
differs from the Phase A list **[change R8]**. The launcher opens no file of
the stock scope and signals none.''')

# --- step 2: data mount ro
rep('''grep -Eq 'credential sha256=[0-9a-f]{64} mode=600 owner=0' "$SPOOL/freeze-record.txt" || echo 'stop: credential mode or owner'
```''',
'''grep -Eq 'credential sha256=[0-9a-f]{64} mode=600 owner=0' "$SPOOL/freeze-record.txt" || echo 'stop: credential mode or owner'
grep -Eq 'data=/local/zb-study3-stock/registry/data data-mount=ro' "$SPOOL/freeze-record.txt" && echo 'registry data bound read-only' || echo 'stop: registry data mount is not ro'   # [change S2]
```''')

# --- step 6: listener filter (P4)
rep('''sed -n '/freeze: listeners-begin/,/freeze: listeners-end/p' "$SPOOL/freeze-record.txt" | grep -vE 'listeners-(begin|end)|127\\.0\\.0\\.1:1876[23] |0\\.0\\.0\\.0:9103 ' || echo 'stop: unexpected listener'
```''',
'''if sed -n '/freeze: listeners-begin/,/freeze: listeners-end/p' "$SPOOL/freeze-record.txt" | grep -vE 'listeners-(begin|end)|State |127\\.0\\.0\\.1:1876[23] |0\\.0\\.0\\.0:9103 '; then echo 'stop: unexpected listener'; else echo 'listeners as expected'; fi   # [change P4]
```''')

# --- step 9: function peer_bind (P7), start ticks (P8)
rep('''```bash
sudo -n python3 -B - "$VM" "$SCOPE" <<'PY' | tee "$SPOOL/b2-peer.txt"
import json, os, socket, struct, sys''',
'''```bash
peer_bind() { local out=$1    # [change P7] the step 9 text; step 9 and step 28 call it
sudo -n python3 -B - "$VM" "$SCOPE" <<'PY' | tee "$out"
import json, os, socket, struct, sys''')
rep('''spid = int(Path(scope + "/server.pid").read_text())
vmms = []''',
'''spid = int(Path(scope + "/server.pid").read_text())
# [change P8] Start ticks of the scope server must equal server.start (PID reuse guard).
want = int(Path(scope + "/server.start").read_text())
if int(open("/proc/%d/stat" % spid).read().rsplit(")", 1)[1].split()[19]) != want:
    raise SystemExit("stop: the scope server start ticks differ from server.start")
if os.readlink("/proc/%d/exe" % spid) != "/local/zb-study3-stock/server-bundle/server":
    raise SystemExit("stop: the scope server executable differs")
vmms = []''')
rep('''print("cgroup", open("/proc/%d/cgroup" % pid).read().strip())
PY
PEER=$(awk '/^PEER /{print $2}' "$SPOOL/b2-peer.txt"); PEER_TICKS=$(awk '/^PEER /{print $4}' "$SPOOL/b2-peer.txt")
```''',
'''print("cgroup", open("/proc/%d/cgroup" % pid).read().strip())
PY
PEER=$(awk '/^PEER /{print $2}' "$out"); PEER_TICKS=$(awk '/^PEER /{print $4}' "$out")
}
peer_bind "$SPOOL/b2-peer.txt"
```''')
rep('''`tb41-arm.sh:47–51`. **[change R7]** A relative `--api-sock` argument is
resolved against `/proc/<peer>/cwd` before the comparison.''',
'''`tb41-arm.sh:47–51`. **[change R7]** A relative `--api-sock` argument is
resolved against `/proc/<peer>/cwd` before the comparison. **[change P8]** The
start ticks of the scope server must equal `server.start`, and its executable
must be the pinned server, before the VMM cross-check. **[change P7]** The
block is the function `peer_bind`; step 28 calls it again before the delete.''')

# --- step 11: P9
rep('''`6.18.0-agentenv-nestedvirt`, `BOOT` differs from the boot of the seed record,
`NoNewPrivs` is not 1,''',
'''`6.18.0-agentenv-nestedvirt`, `NoNewPrivs` is not 1,''')
rep('''Record `WUID` and `WGID` from the `Uid:` and `Gid:` lines of
`/proc/1/status` (expected 0 and 0).''',
'''**[change P9]** `BOOT` is the boot ID of this launch. It is the reference for
every later boot check; the seed record has no boot value in this plan.
Record `WUID` and `WGID` from the `Uid:` and `Gid:` lines of
`/proc/1/status` (expected 0 and 0).''')

# --- step 20: P1, P2
rep('''A="$OUT/absent"; mkdir -m 0700 "$A"; ARGV=("$AENV" exec "$VM" test ! -e "$GROOT/call-$SEQ-$NONCE"); f1cli "$A" && rc=0 || rc=$?; [ "$rc" = 0 ] || echo "stop: call path present or check failed (rc=$rc)"
R="$OUT/roster-pre"; mkdir -m 0700 "$R"; ARGV=("$AENV" exec "$VM" runc ps --format json zb-workload); f1cli "$R" && rc=0 || rc=$?   # pre-call scoped roster''',
'''A="$OUT/absent"; mkdir -m 0700 "$A"; ARGV=("$AENV" exec "$VM" test ! -e "$GROOT/call-$SEQ-$NONCE"); f1cli "$A" && crc=0 || crc=$?; [ "$crc" = 0 ] || echo "stop: call path present or check failed (crc=$crc)"
R="$OUT/roster-pre"; mkdir -m 0700 "$R"; ARGV=("$AENV" exec "$VM" runc ps --format json zb-workload); f1cli "$R" && crc=0 || crc=$?   # pre-call scoped roster''')
rep('''if [ "$SEQ" = 5 ] || [ "$SEQ" = 6 ]; then
  ( OUT="$OUT/cli"; f1cli "$OUT"; echo "$?" > "$OUT/rc.txt" ) &
  CLIJOB=$!
  sleep 3
  :   # step 21 runs here, in this shell, while the call runs
  wait "$CLIJOB" 2>/dev/null || true
  rc=$(cat "$OUT/rc.txt")
else
  OUTCLI="$OUT/cli"; f1cli "$OUTCLI" && rc=0 || rc=$?
fi
python3 -c 'import time; print("exit", time.monotonic_ns())' >>"$OUT/binding.txt"
[ -s "$OUT/cli/watchdog" ] && echo 'stop: watchdog file not empty (E3)'
case "$rc" in 124|137) echo "stop: rc=$rc (E3)";; esac
```''',
'''if [ "$SEQ" = 5 ] || [ "$SEQ" = 6 ]; then
  ( OUTCLI="$OUT/cli"; f1cli "$OUTCLI"; echo "$?" > "$OUT/cli/rc.txt" ) &   # [change P1] one path: $OUT/cli/rc.txt
  CLIJOB=$!
  sleep 3
  :   # step 21 runs here, in this shell, while the call runs (its captures use crc)
  wait "$CLIJOB" 2>/dev/null || true
  rc=$(cat "$OUT/cli/rc.txt")                                                # [change P1]
else
  OUTCLI="$OUT/cli"; f1cli "$OUTCLI" && rc=0 || rc=$?
fi
TOOLRC=$rc                                                                   # [change P2] the only source of STATUS
python3 -c 'import time; print("exit", time.monotonic_ns())' >>"$OUT/binding.txt"
[ -s "$OUT/cli/watchdog" ] && echo 'stop: watchdog file not empty (E3)'
case "$TOOLRC" in 124|137) echo "stop: rc=$TOOLRC (E3)";; esac
```''')

# --- step 21: crc (P2)
rep('''ARGV=("$AENV" exec "$VM" runc ps --format json zb-workload); f1cli "$L" && rc=0 || rc=$?
PIDS=$(jq -r '.processes[].pid' "$L/stdout" | tr '\\n' ' ')''',
'''ARGV=("$AENV" exec "$VM" runc ps --format json zb-workload); f1cli "$L" && crc=0 || crc=$?   # [change P2]
PIDS=$(jq -r '.processes[].pid' "$L/stdout" | tr '\\n' ' ')''')
rep('''tr "\\0" "\\n" < /proc/$p/cmdline; done' f1-proc $PIDS)
f1cli "$L" && rc=0 || rc=$?
```''',
'''tr "\\0" "\\n" < /proc/$p/cmdline; done' f1-proc $PIDS)
f1cli "$L" && crc=0 || crc=$?
```''')

# --- step 22: crc (P2)
rep('''od -An -tx1 '"$GROOT"'/late-out/late'); f1cli "$L" && rc=0 || rc=$?
```''',
'''od -An -tx1 '"$GROOT"'/late-out/late'); f1cli "$L" && crc=0 || crc=$?
```''')
rep('''ARGV=("$AENV" exec "$VM" runc exec zb-workload rm "$ROOT/late-out/late"); L="$SPOOL/call-5/rm-marker"; mkdir -m 0700 "$L"; f1cli "$L" && rc=0 || rc=$?
ARGV=("$AENV" exec "$VM" ls -A "$GROOT/late-out"); L="$SPOOL/call-5/empty-check"; mkdir -m 0700 "$L"; f1cli "$L" && rc=0 || rc=$?''',
'''ARGV=("$AENV" exec "$VM" runc exec zb-workload rm "$ROOT/late-out/late"); L="$SPOOL/call-5/rm-marker"; mkdir -m 0700 "$L"; f1cli "$L" && crc=0 || crc=$?
ARGV=("$AENV" exec "$VM" ls -A "$GROOT/late-out"); L="$SPOOL/call-5/empty-check"; mkdir -m 0700 "$L"; f1cli "$L" && crc=0 || crc=$?''')

# --- step 23: P6
rep('''stat -c "%s %a %U:%G %n" "$1"/*' sh "$ROOT/call-$SEQ-$NONCE"); f1cli "$L" && rc=0 || rc=$?
```''',
'''stat -c "%s %a %U:%G %n" "$1"/*; echo "permission-denied-count=$(head -c 4096 "$1/diagnostics" | grep -c "Permission denied")"' sh "$ROOT/call-$SEQ-$NONCE"); f1cli "$L" && crc=0 || crc=$?   # [change P6] 0 for a valid capture, 1 or more for the denial
```''')

# --- step 24: P2
rep('''STATUS=$rc
OUT="$SPOOL/boot-$SEQ"; mkdir -m 0700 "$OUT"; ARGV=("$AENV" exec "$VM" cat /proc/sys/kernel/random/boot_id); f1cli "$OUT" && rc=0 || rc=$?; [ "$(cat "$OUT/stdout")" = "$BOOT" ] || echo 'stop: boot changed\'''',
'''STATUS=$TOOLRC                # [change P2] the fixture result of step 20, not a later capture
OUT="$SPOOL/boot-$SEQ"; mkdir -m 0700 "$OUT"; ARGV=("$AENV" exec "$VM" cat /proc/sys/kernel/random/boot_id); f1cli "$OUT" && crc=0 || crc=$?; [ "$(cat "$OUT/stdout")" = "$BOOT" ] || echo 'stop: boot changed\'''')
rep('''`STATUS` is the CLI exit status `rc` of step 20. `STATUS` is valid only if the
watchdog file is empty and `rc` is not 124, 125, 126, 127 or 137.''',
'''`STATUS` is `TOOLRC`, the CLI exit status of step 20 **[change P2]**. `STATUS`
is valid only if the watchdog file is empty and `TOOLRC` is not 124, 125, 126,
127 or 137.''')

# --- step 26: P3, P6
rep('''20). **[change R9]** D6 (step 23) runs first. **[change R2]** On a denial the
validity field is 0. Require all: `rc` 1; stdout 0 bytes; stderr 0 bytes; `deny`
empty (no `started`); the verifier refuses with `STATUS` 1 and with `none`:''',
'''20). **[change R9]** D6 (step 23) runs first.
**[change P6]** Its output must show `permission-denied-count=` 1 or more.
**[change R2]** On a denial the validity field is 0. Require all:
**[change P3]** `TOOLRC` 1; stdout 0 bytes; stderr 0 bytes; `deny` empty (no
`started`); the verifier refuses with `STATUS` 1 and with `none`:''')
rep('''ARGV=("$AENV" exec "$VM" ls -A "$GROOT/deny"); f1cli "$L" && rc=0 || rc=$?
for st in 1 none; do''',
'''ARGV=("$AENV" exec "$VM" ls -A "$GROOT/deny"); f1cli "$L" && crc=0 || crc=$?
echo "tool exit: $TOOLRC"     # [change P3] must be 1
for st in 1 none; do''')

open(p, 'w').write(s)
print("plan edits applied")
