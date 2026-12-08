# F1 native run plan: gates A5 to E4 (revision 3)

Written plan only. Nothing in this file ran on the worker. Kit
`F1-native-746401ef-v2-rerun-glm54`, SHA256SUMS digest
`341992cf35d53a31ef84933565f7b80178406caf15e02bcc9e2fa9524fac0508`. Authority:
`F1-native-v2-gate-addendum.md` sections 2, 3, 4 and 5; RUNBOOK sections 2 to
5; `PLAN.md` line 18 (root rules, 2026-11-30). Phase A results:
`F1-native-phase-a-receipt.md`. Operator tools: the four files of
`F1C-operator-handoff.md`.

**Revision 3.** It corrects items P1 to P9 of `F1C-review-findings-r1.md` and
applies `F1-lead-decisions-f1c.md`: `RUN`, `BACKING` and `MANIFEST` are
literals **[change P1–P9, lead]**. The final review (`F1C-review-findings-r2.md`)
cleared revision 3 with two plan fixes **[change PL1, PL2]** and the user's
acceptance of the shared registry data directory **[change lead]**. The
markers of revision 2 stay.
**Revision 2** corrected review items R1 to R16 and tester items T1 to T5
of `F1-native-run-plan-review-findings.md`. It applied the F1C files to steps
1, 2, 6, 10 and 28. It filled the F1B pins. **[change T5]** No Bash block holds
a placeholder: every block is complete, and every block passed `bash -n`
(`F1C-plan-checks.out`). Every changed place has a marker `[change …]`. The
change list is in `F1C-operator-handoff.md`, section 6.

## 0. Rules for every step

- **Cancellation and timeout (`PLAN.md` line 16).** On any confirmed
  cancellation or timeout of a native call: notify the lead at once, before any
  other action. Do not wait for CLI exit or cleanup. The lead notifies the user.
  Abort the arm. Do not retry. Apply step 29.
- **Watchdog result.** A non-empty `watchdog` file, exit 124, 137, a lost
  stream, or an ambiguous status is a refusal. It is never a tool result.
- **One kit.** Verify the kit again before C1 (step 12) and before D1 (step 20).
- **[change R12] Change files as root.** The workload UID is 0. Each `aenv exec`
  and each `runc exec` without `--user` runs as root in the VM. Steps 14, 15,
  22 (marker removal) and 27 (removal) change files. Each needs the written
  approval of the lead for its exact text before dispatch. A root command
  changes only what its step names. It does not change the OCI config, mounts,
  seccomp, capabilities or namespaces of the workload. Record each root command
  and its result.
- **[change R8] Worker-host root (`PLAN.md` line 18, user permission of
  2026-11-30).** Root through sudo, for one fresh F1 service scope only: start
  it, freeze it, run read-only checks inside its namespaces, stop it. Never
  read, change or signal the stock scope `agentenv-stock-reopen.service` or its
  four VMs. Share no home, netns or store with it. Use only the launcher and
  teardown text that the lead approved in writing: steps 1, 9, 11 and 28.
- **[change R8] Stock scope record.** The launcher records PID, start ticks and
  command name of each stock task from the process table, before and after the
  start (step 1). The operator compares them with the Phase A list: 355422,
  355434, 355435, 355475, and the VMMs 392879, 581641, 583774, 584020. The same
  comparison runs at E2 (step 28) and at E3 (step 29). A difference stops.
- **Stop rule.** A stop condition ends the gate. Write the partial evidence to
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
  Return to the lead.
- **Sensitive fields.** Record hashes or flags only. Never print the API key,
  the envd token, an authenticated URL, or environment values. **[change R6]**
  Raw CLI output that can hold a token (`aenv list --output json`) goes to
  `$SPOOL/raw/` only (mode 0700). The record keeps only the `jq` fields.

## 1. Symbols

| Symbol | Value | Set at | Change |
| --- | --- | --- | --- |
| `AENV` | `/local/zb-study3-stock/cli-bundle/aenv` (digest `66c31fd7…e9d`) | fixed | |
| `SEED` | `01a22655-3ec1-79b1-bdff-6e8f54771b9b` | fixed | |
| `STRACE` | `d8debd7edd4ddbb4d1e7719f261c31865b1df31d9800872721cc845b759faccf` | fixed | |
| `FIXTURE` | `13a4b414f40c6e0a5355852fd04e62182fa8f302cc8a764bb25a4b0c7239da86` | fixed | |
| `VERIFY` | `3648b2e32abdc943faf6b74b26f6181d61baebe98a86cb4c58909d4352716740` | fixed | |
| `JOIN` | `d675d485d684299d37db75898d5f24a1f68c092ffd32fd6c857dbf913ef44b50` (commit `061b257419b6b913c50c05672e734a73678ded51`) | fixed | [change F1B, R14] |
| `JOIN_SRC` | `/home/user/ntu/aries/.worktrees/freight-f1b-native-join/scripts/snapshot-trace/freight-direct/join.py` (local, at `061b2574`) | fixed | [change T3] |
| `SSHW` | `/tmp/opencode/team.52a93U/memory-baseline/replacement-ssh-long` (local wrapper; tar goes through its stdin) | fixed | [change T3] |
| `F1C` | `$SPOOL/f1c` on the worker: the four F1C files, digests in the F1C handoff | step 0 | [change F1C] |
| `SCOPE` | `/local/zb-study3-stock/f1-$RUN` (the fresh service scope, root 0700) | step 1 | [change F1C] |
| `BACKING` | `/local/freight-optimistic-pair.zCxOIi/stock/home/snapshot-store/repository`. Fallback, only if that path is absent: `/local/freight-optimistic-pair.zCxOIi/release-pin/home/snapshot-store/repository` (`F1-lead-decisions-f1c.md` item 4) | step 1 | [change P5] |
| `MANIFEST` | `$SPOOL/parent-seed.json`: the local `/tmp/opencode/team.lQMPNH/freight-optimistic-pair.zCxOIi/parent-seed.json`, digest `7d725507…17170`, transferred in step 0 (item 5) | step 0 | [change P5] |
| `RUN` | `ed181d516037826fd48d7e11b171e236b3b9132ac41c9be89c8be685d71f0b3f` (literal) | fixed | [change P5] |
| `TOOLRC` | the CLI exit status of the fixture call of step 20; the only source of `STATUS` | step 20 | [change P2] |
| `SPOOL` | `$HOME/f1-native-$RUN` on the worker, mode 0700, operator-owned; `raw/` below it | step 0 | [change R6] |
| `KIT` | `$SPOOL/F1-native-746401ef-v2-rerun-glm54` | step 0 | |
| `ROOT` | `/opt/freight-f1-$RUN` (path inside `zb-workload`) | fixed | |
| `GROOT` | `/workload/rootfs$ROOT` (path in the outer namespace of the VM) | fixed | |
| `VM` | the sandbox ID from the B1 launch response only | B1 | |
| `BOOT` | guest boot ID from the VM | step 11 | |
| `PEER`, `PEER_TICKS` | VMM peer PID and its start ticks from `SO_PEERCRED` | step 9, again step 28 | [change F1C, P7] |
| `WUID`, `WGID` | workload UID and GID inside the container (expected 0 and 0) | step 11 | |
| `GEN` | `1` | step 11 | |
| `SEQ`, `NONCE` | fixed sequence number; fresh 64-hex nonce per call | step 20 | |
| `OUT` | `$SPOOL/call-$SEQ`, new, mode 0700 | step 20 | |
| `ARGV` | the exact CLI argv array of a call | each step | |

Shell setup on the worker (operator, after step 0):

```bash
set -uo pipefail        # [change R3] no -e: C5, D1 and D5 end with expected non-zero statuses
AENV=/local/zb-study3-stock/cli-bundle/aenv
SEED=01a22655-3ec1-79b1-bdff-6e8f54771b9b
STRACE=d8debd7edd4ddbb4d1e7719f261c31865b1df31d9800872721cc845b759faccf
FIXTURE=13a4b414f40c6e0a5355852fd04e62182fa8f302cc8a764bb25a4b0c7239da86
VERIFY=3648b2e32abdc943faf6b74b26f6181d61baebe98a86cb4c58909d4352716740
JOIN=d675d485d684299d37db75898d5f24a1f68c092ffd32fd6c857dbf913ef44b50
RUN=ed181d516037826fd48d7e11b171e236b3b9132ac41c9be89c8be685d71f0b3f   # [change P5] literal
SPOOL="$HOME/f1-native-$RUN"; mkdir -m 0700 "$SPOOL/raw"; [ "$(stat -c %a "$SPOOL")" = 700 ] || echo 'stop: SPOOL mode'   # [change PL1] step 0 made $SPOOL
SCOPE=/local/zb-study3-stock/f1-$RUN
ROOT=/opt/freight-f1-$RUN
GROOT=/workload/rootfs$ROOT
```

**[change F1C]** `F1C-f1cli.sh` is the one entry point for every call into the
scope. It holds the watchdog chain of RUNBOOK section 5 verbatim (structural
check in the F1C handoff), enters the scope namespaces with the stock
`nsenter -t <server pid> -n -m --` (`tb41-service.sh:49`), and sets
`XDG_CONFIG_HOME` to the scope (`tb41-arm.sh:8`). The operator never sees the
key. The functions:

```bash
f1cli()        { local OUT=$1; "$SPOOL/f1c/F1C-f1cli.sh" "$SCOPE" "$OUT" cli "${ARGV[@]}"; }
f1cli_detail() { "$SPOOL/f1c/F1C-f1cli.sh" "$SCOPE" "$1" detail "$2"; }
f1cli_code()   { "$SPOOL/f1c/F1C-f1cli.sh" "$SCOPE" "$1" code "$2"; }
f1cli_manifest() { "$SPOOL/f1c/F1C-f1cli.sh" "$SCOPE" "$1" manifest "$2" "sha256:$3"; }
```

**[change R3]** Capture pattern for every call: `f1cli "$OUT" && crc=0 || crc=$?`.
**[change P2]** `rc` belongs to the fixture call of step 20 only. Every other
capture uses `crc`. At the end of step 20, `TOOLRC=$rc`; step 24 uses
`STATUS=$TOOLRC`; step 26 tests `$TOOLRC`.
**[change R5]** Watchdog watch: in the second host session, at each dispatch,
`tail -F "$OUT/cli/watchdog"`; stop it after the exit. The operator is present
for the full call.

After each call, record: the status (`crc`; `rc` for the fixture call of step 20), `wc -c` and `sha256sum` of `stdout` and
`stderr`, `test -s "$OUT/watchdog"` (must be empty), the argv hash
(`printf '%s\0' "${ARGV[@]}" | sha256sum`), and `time.monotonic_ns()` at issue
and at exit. Label "first data" and "running reply" as unavailable: the CLI
exposes no such event.

## 2. Transfer (before Phase A)

**0. Kit, F1C files and `join.py` to the worker.** Actor: operator. Host-side
write into the operator spool only. **[change T3]** Route: tar through the
stdin of the existing wrapper. Local machine first, with `RUN` set:

```bash
RUN=ed181d516037826fd48d7e11b171e236b3b9132ac41c9be89c8be685d71f0b3f   # [change P5] literal
SSHW=/tmp/opencode/team.52a93U/memory-baseline/replacement-ssh-long
sha256sum /tmp/opencode/team.lQMPNH/freight-optimistic-pair.zCxOIi/parent-seed.json   # [change P5] must be 7d725507213d97ff469c3c1d8d9a9b7f596ccae98a30ec995ead5011ce177170
"$SSHW" "umask 077; mkdir -p \$HOME/f1-native-$RUN/f1c"
tar -C /tmp/opencode/freight-direct.eMOTvO -cf - F1-native-746401ef-v2-rerun-glm54 | "$SSHW" "tar -C \$HOME/f1-native-$RUN -xf -"
tar -C /tmp/opencode/freight-direct.eMOTvO -cf - F1C-scope-serve.sh F1C-f1cli.sh F1C-vmm-holder.py F1C-scope-teardown.sh | "$SSHW" "tar -C \$HOME/f1-native-$RUN/f1c -xf -"
tar -C "$(dirname "$JOIN_SRC")" -cf - join.py | "$SSHW" "tar -C \$HOME/f1-native-$RUN -xf -"
tar -C /tmp/opencode/team.lQMPNH/freight-optimistic-pair.zCxOIi -cf - parent-seed.json | "$SSHW" "tar -C \$HOME/f1-native-$RUN -xf -"   # [change P5]
"$SSHW" "cd \$HOME/f1-native-$RUN && sha256sum F1C-scope-serve.sh F1C-f1cli.sh F1C-vmm-holder.py F1C-scope-teardown.sh join.py parent-seed.json && ( cd F1-native-746401ef-v2-rerun-glm54 && sha256sum -c SHA256SUMS && sha256sum SHA256SUMS )"
```

Stop if: the kit digest is not `341992cf…0508`, `join.py` is not `$JOIN`,
`parent-seed.json` is not `7d725507…17170`, or any F1C digest differs from the
F1C handoff. The worker setup block of section 1 then sets `SPOOL` and `SCOPE`
from the literal `RUN` **[change P5]**; it makes `raw/` and tests the mode of
`$SPOOL` **[change PL1]**.

## 3. Phase A: A5, fresh service scope

**1. Scope launcher.** **[change F1C, R8]** Actor: the operator types the
command; the launcher elevates itself with `sudo -n` and `unshare --mount
--net --propagation private` (stock design `smoke.sh serve`,
`tb41-service.sh:31–42`). The user permission of `PLAN.md` line 18 covers it.
**The lead approves the exact launcher text in writing before execution: the
digest of `F1C-scope-serve.sh` and the two command lines below.**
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
nohup "$SPOOL/f1c/F1C-scope-serve.sh" "$SCOPE" "$BACKING" "$MANIFEST" >>"$SPOOL/scope-serve.log" 2>&1 &
LAUNCHER=$!
for i in $(seq 300); do grep -q ' serving$' "$SPOOL/scope-serve.log" && break; kill -0 "$LAUNCHER" 2>/dev/null || break; sleep 1; done
grep -E 'REFUSED|STOP|CHECK-PASS| serving$|stock-before: [0-9]' "$SPOOL/scope-serve.log"
```

The launcher refuses before any change on: not root or wrong namespaces (R1),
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
answer `/v2/` within 30 s or dies. **[change L2, lead]** The user accepted the
shared registry data directory with the read-only bind
(`F1-lead-decisions-f1c.md` item 6): no private copy. R1 refuses any shared
mount in the new namespace. The lead approval names that `realpath -e
"$STOCK_HOME"` is a path lookup of the stock home entry, not a file read.
**[change ublk fix]** The server sees the scope directory through a short
bind on `/mnt` in the private mount namespace (`AENV_HOME_PATH=/mnt/home`,
`AENV_RUNTIME_PATH=/mnt/run`). The ublk socket path and the Firecracker API
socket path of a 64-hex scope directory are 111 and 150 bytes, over the Unix
socket limit of 107. The `RUN` literal was set again after the ublk block
(`db2bab2c…` → `5c3f82fd…`). Stop if: any `REFUSED` or `STOP` line
appears, no `serving` line appears within 300 s, or a `stock-before:` line
differs from the Phase A list **[change R8]**. The launcher opens no file of
the stock scope and signals none.

**2. Freeze the scope.** **[change F1C]** Actor: operator. Read the freeze
record from the launcher log. No separate root command.

```bash
grep -E 'freeze:|seed: 23 files' "$SPOOL/scope-serve.log" >"$SPOOL/freeze-record.txt"
cat "$SPOOL/freeze-record.txt"
grep -q "freeze: server pid=[0-9]* start=[0-9]* exe=/local/zb-study3-stock/server-bundle/server sha256=19b402c82e4ef16c12f2434d579448d933ac943f099c993581226d8b6d8f30ea" "$SPOOL/freeze-record.txt" || echo 'stop: server digest'
grep -q 'vmm sha256=cad0cd9291e7364dff7270981b277e0094b2d5ab76dbd17e16bbe9e41def9875 kernel sha256=59397f31cef27fba763b67d614ac9c555ea6ed5065f0fa1b175ad00a300e81a9' "$SPOOL/freeze-record.txt" || echo 'stop: vmm or kernel digest'
grep -q 'config-sha256=518a0fbec8569d4adbc840ae83d14d96b3a945f51891f1a07d0015de01506e64' "$SPOOL/freeze-record.txt" || echo 'stop: config digest'
grep -Eq 'credential sha256=[0-9a-f]{64} mode=600 owner=0' "$SPOOL/freeze-record.txt" || echo 'stop: credential mode or owner'
grep -Eq 'data=/local/zb-study3-stock/registry/data data-mount=ro' "$SPOOL/freeze-record.txt" && echo 'registry data bound read-only' || echo 'stop: registry data mount is not ro'   # [change S2]
```

Record `PEER`-independent values: server PID and start ticks, namespaces,
cgroup, registry PID, ublk PID, the credential hash and the mode flag, the
config hash. Stop on any `stop:` line. Closes O1.

**3. Empty roster.** Actor: operator. Stock facility `tb41-arm.sh:25`.
**[change R6, F1C]** Through the wrapper; raw output stays in `raw/`.

```bash
O="$SPOOL/raw/roster-a5"; mkdir -m 0700 "$O"; ARGV=("$AENV" list --output json); f1cli "$O" && crc=0 || crc=$?
jq -e 'length==0' "$O/stdout" && echo 'roster empty' || echo 'stop: roster not empty'
```

**4. Seed hashes.** **[change F1C]** The launcher did the check before any
change and again on the copy. Require the line
`seed: 23 files copied and verified; catalog record 01a22655-….json`. Closes O3.

**5. Seed-only catalog.** **[change F1C]** Require
`freeze: catalog 01a22655-3ec1-79b1-bdff-6e8f54771b9b.json sha256=<64 hex> store-files=23`.

**5b. Image manifests from the fresh scope registry.** **[change R15, lead]**
Actor: operator. Closes O4. The scope registry has no authentication (stock
`registry/config.yml`). Content addressing: the body digest is the image digest.

```bash
for spec in 'freight-dispatch-shift f9ffe49f11bcc6e77e33fd1bacd0a60027547526d716575c71e52517ac96daf8' 'event-feed f5975c403f3d3edc43e926ac49a63ea8561f9731ea63366180424380ad952782'; do
  set -- $spec; O="$SPOOL/a5-manifest-$1"; mkdir -m 0700 "$O"
  f1cli_manifest "$O" "$1" "$2" && crc=0 || crc=$?
  [ "$(cat "$O/stdout")" = 200 ] && [ "$(sha256sum "$O/manifest.json" | cut -d' ' -f1)" = "$2" ] && echo "manifest $1 ok" || echo "stop: manifest $1 (crc=$crc status=$(cat "$O/stdout") digest=$(sha256sum "$O/manifest.json" | cut -d' ' -f1))"
done
```

Stop if the status is not 200 or the body digest differs.

**6. No default route, no external event feed.** **[change F1C, R16]** Actor:
operator. Read the launcher record. No `nsenter` by the operator.

```bash
grep -q 'freeze: default-routes v4=0 v6=0' "$SPOOL/freeze-record.txt" && echo 'no default route' || echo 'stop: default route'
if sed -n '/freeze: listeners-begin/,/freeze: listeners-end/p' "$SPOOL/freeze-record.txt" | grep -vE 'listeners-(begin|end)|State |127\.0\.0\.1:1876[23] |0\.0\.0\.0:9103 '; then echo 'stop: unexpected listener'; else echo 'listeners as expected'; fi   # [change P4]
```

No default route (v4 and v6) is the proof of no external event feed: the scope
netns has no path out **[change R16]**. Expected listeners: `127.0.0.1:18762`
(registry), `127.0.0.1:18763` (provider API), `0.0.0.0:9103` (ublk metrics,
`pack.toml` `daemon_metrics_listen_addr`). Any other listener: stop.

## 4. Phase B: ownership

**7. B1 journal and launch.** Actor: operator.

```bash
printf 'intent %s seed=%s ttl=10800 run=%s scope=%s\n' "$(date -u +%FT%T.%NZ)" "$SEED" "$RUN" "$SCOPE" >>"$SPOOL/create-intent.txt"
OUT="$SPOOL/b1-start"; mkdir -m 0700 "$OUT"
ARGV=("$AENV" start -d --timeout 10800 "$SEED"); f1cli "$OUT" && crc=0 || crc=$?
VM=$(cat "$OUT/stdout")
```

Stop (no ownership) if: `crc` is not 0 **[change P2]**, the watchdog file is not empty, stderr
is not empty, stdout is not exactly one line that matches
`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`, or step 8 fails. A timed-out
create, lost response, invalid ID, or different roster is not ownership. Do not
choose a VM by its template. **[change R16]** If the provider or the CLI
refuses the 10,800 s lifetime option, stop and return to the lead. If the CLI
rejects the raw seed ID as `TARGET`, stop and return to the lead.

**8. B2 detail and roster.** **[change R6, F1C]** Actor: operator. The
`detail` verb runs the GET inside the scope netns as root, with the key from a
pipe. The spool holds only the filtered fields: no `envdAccessToken`, no key.
The seed field is read from the detail.

```bash
O="$SPOOL/b2-detail"; mkdir -m 0700 "$O"; f1cli_detail "$O" "$VM" && crc=0 || crc=$?
jq -e '.state == "running" and .envd_token_flag == true' "$O/stdout" && echo 'running, token present' || echo 'stop: state or token'
jq -r '.template' "$O/stdout"     # one field must equal "$SEED"
jq -c '.auto' "$O/stdout"          # {}: auto-resume is not exposed by the detail (recorded)
O="$SPOOL/raw/roster-b2"; mkdir -m 0700 "$O"; ARGV=("$AENV" list --output json); f1cli "$O" && crc=0 || crc=$?
jq -e --arg id "$VM" --arg seed "$SEED" 'length==1 and .[0].sandboxID==$id and .[0].templateID==$seed' "$O/stdout" && echo 'singleton roster' || echo 'stop: roster'
```

Stop if: `state` is not `running`, the token flag is false, the template field
of the detail differs from `$SEED`, the roster is not the singleton with
`sandboxID == $VM` and `templateID == $SEED`, or `crc` is not 0 **[change P2]**.
**[change lead, class c]** The detail has no auto-resume field. Record:
"auto-resume: not exposed by the detail; the VM lifetime is set by the start
option". From now on, when a check names a JSON field or a command option
that the worker does not expose, the operator uses the equivalent field or
records "not exposed" and continues.

**9. B2 socket binding by `SO_PEERCRED`.** Actor: root through sudo, read-only,
on the worker host: the scope `server.log` and `server.pid` of this scope, the
process table, and one `connect` to the API socket. **[change R8]** Needs the
written approval of the lead for this exact text (user permission, read-only
checks). Logic:
`run-pilot.py:31–46` of the worker copy (the reference, addendum correction 4)
for the socket path, `host_sample.py:71–93` for the peer, cross-check
`tb41-arm.sh:47–51`. **[change R7]** A relative `--api-sock` argument is
resolved against `/proc/<peer>/cwd` before the comparison. **[change P8]** The
start ticks of the scope server must equal `server.start`, and its executable
must be the pinned server, before the VMM cross-check. **[change class c]** The server logs `fc_cwd` in its own mount
namespace (`/mnt/home/...`, the short bind of the launcher). `peer_bind` maps
that prefix to `$SCOPE` for the host read. **[change P7]** The
block is the function `peer_bind`; step 28 calls it again before the delete.

```bash
peer_bind() { local out=$1    # [change P7] the step 9 text; step 9 and step 28 call it
sudo -n python3 -B - "$VM" "$SCOPE" <<'PY' | tee "$out"
import json, os, socket, struct, sys
from pathlib import Path
vm, scope = sys.argv[1], sys.argv[2]
# Socket path from the provider log span of this launch (run-pilot.py:31-46, worker copy).
paths = set()
for line in open(scope + "/server.log", encoding="utf-8", errors="replace"):
    try:
        d = json.loads(line)
    except ValueError:
        continue
    spans = [*d.get("spans", []), d.get("span", {})]
    if not any(isinstance(s, dict) and s.get("sandbox_id") == vm for s in spans):
        continue
    if d.get("fields", {}).get("message") == "starting sandbox from snapshot config":
        paths.add(str(Path(d["fields"]["fc_cwd"]) / "firecracker.socket"))
if len(paths) != 1:
    raise SystemExit("stop: expected one attributed restored Firecracker socket, found %d" % len(paths))
logged = Path(paths.pop()).resolve()   # the form in the server namespace (/mnt/...)
path = logged
# class c: /mnt is the short bind of the launcher. The host read uses the scope path.
if str(path).startswith("/mnt/"):
    path = Path(scope + str(path)[len("/mnt"):])
# Cross-check (tb41-arm.sh:47-51): one firecracker child of the scope server, with a kvm-vcpu fd.
spid = int(Path(scope + "/server.pid").read_text())
# [change P8] Start ticks of the scope server must equal server.start (PID reuse guard).
want = int(Path(scope + "/server.start").read_text())
if int(open("/proc/%d/stat" % spid).read().rsplit(")", 1)[1].split()[19]) != want:
    raise SystemExit("stop: the scope server start ticks differ from server.start")
if os.readlink("/proc/%d/exe" % spid) != "/local/zb-study3-stock/server-bundle/server":
    raise SystemExit("stop: the scope server executable differs")
vmms = []
for p in os.listdir("/proc"):
    if not p.isdigit():
        continue
    try:
        if open("/proc/" + p + "/comm").read().strip() != "firecracker":
            continue
        if int(open("/proc/" + p + "/stat").read().rsplit(")", 1)[1].split()[1]) != spid:
            continue
        if not any("kvm-vcpu" in os.readlink("/proc/" + p + "/fd/" + fd) for fd in os.listdir("/proc/" + p + "/fd")):
            continue
    except OSError:
        continue
    vmms.append(int(p))
if len(vmms) != 1:
    raise SystemExit("stop: expected one firecracker child of the scope server, found %d" % len(vmms))
# Peer binding (host_sample.py:71-93).
with socket.socket(socket.AF_UNIX, socket.SOCK_STREAM) as peer:
    peer.settimeout(0.1)
    directory = os.open(path.parent, os.O_DIRECTORY)
    try:
        peer.connect("/proc/self/fd/%d/%s" % (directory, path.name))
    finally:
        os.close(directory)
    pid, _, _ = struct.unpack("3i", peer.getsockopt(socket.SOL_SOCKET, socket.SO_PEERCRED, 12))
if pid != vmms[0]:
    raise SystemExit("stop: the peer differs from the cross-check VMM")
procfd = os.open("/proc/%d" % pid, os.O_DIRECTORY)
proc = Path("/proc/self/fd") / str(procfd)
fields = (proc / "stat").read_text().rsplit(")", 1)[1].split()
args = (proc / "cmdline").read_bytes().split(b"\0")
if args.count(b"--api-sock") != 1:
    raise SystemExit("stop: --api-sock count")
arg = args[args.index(b"--api-sock") + 1]
if not arg.startswith(b"/"):
    # A relative argument is resolved against the peer cwd (review R7).
    arg = os.readlink("/proc/%d/cwd" % pid).encode() + b"/" + arg
if os.path.normpath(os.fsdecode(arg)) != str(logged):
    raise SystemExit("stop: the peer does not have the bound --api-sock argument")
print("PEER", pid, "PEER_TICKS", int(fields[19]), "state", fields[0])
print("ns", os.readlink(proc / "ns/net"), os.readlink(proc / "ns/mnt"))
print("cgroup", open("/proc/%d/cgroup" % pid).read().strip())
PY
PEER=$(awk '/^PEER /{print $2}' "$out"); PEER_TICKS=$(awk '/^PEER /{print $4}' "$out")
}
peer_bind "$SPOOL/b2-peer.txt"
```

Stop if: the log gives no span or more than one `fc_cwd` (F1 is a snapshot
restore; the message must appear), the cross-check finds more than one VMM,
the `--api-sock` count is not 1, the resolved argument differs, or `PEER` is
empty. Record `PEER`, `PEER_TICKS`, namespaces, cgroup.

**10. B2 held handle.** **[change F1C]** Actor: operator, unprivileged
(`os.pidfd_open` has no permission check on this kernel; shown locally, needs
native proof). Read-only. No signal, no wait.

```bash
: > "$SPOOL/vmm-holder.txt"
python3 -B "$SPOOL/f1c/F1C-vmm-holder.py" "$PEER" "$PEER_TICKS" "$SPOOL/vmm-holder.txt" >>"$SPOOL/vmm-holder.txt" 2>&1 &
HOLDER=$!
for i in $(seq 50); do grep -q "^held $PEER $PEER_TICKS " "$SPOOL/vmm-holder.txt" && break; kill -0 "$HOLDER" 2>/dev/null || break; sleep 0.1; done
grep "^held $PEER $PEER_TICKS " "$SPOOL/vmm-holder.txt" && echo "holder pid $HOLDER" || echo 'stop: holder refused'
```

Stop if the `held` line is absent or the holder refused (PID reuse or task
gone). Keep `HOLDER` until E2. It writes `exited <monotonic_ns>` when the VMM
exits.

**11. B2 guest identities, B3 live policy, O2 envd hash.** Actor: operator
(read-only). Facilities: `guest` pattern (`prepare-pilot.sh:82`), `runc state`
(`prepare-pilot.sh:186`, `freight-companion.sh:36`). **[change R15, lead]** The
guest executor hash is bound to this boot; its comparison value is unavailable;
the lead accepts the limit (closes O2).

```bash
OUT="$SPOOL/b2-guest"; mkdir -m 0700 "$OUT"
ARGV=("$AENV" exec "$VM" sh -c 'cat /proc/sys/kernel/random/boot_id; uname -r; sha256sum /usr/local/bin/runc /workload/config.json /event-feed/config.json; runc state zb-workload; runc state zb-event-feed; for d in /proc/[0-9]*; do p=${d#/proc/}; [ "$(cat $d/comm 2>/dev/null)" = envd ] || case "$(readlink $d/exe 2>/dev/null)" in */envd) ;; *) continue;; esac; echo "envd pid=$p exe=$(readlink $d/exe) start=$(sed "s/.*) //" $d/stat | cut -d" " -f20)"; sha256sum "$d/exe"; done; for p in $(runc state zb-workload | sed -n "s/.*\"pid\": *\([0-9]*\).*/\1/p"); do sed "s/.*) //" /proc/$p/stat | cut -d" " -f1,20; readlink /proc/$p/ns/*; cat /proc/$p/cgroup; done')
f1cli "$OUT" && crc=0 || crc=$?
BOOT=$(head -1 "$OUT/stdout")
OUT="$SPOOL/b3-live"; mkdir -m 0700 "$OUT"
ARGV=("$AENV" exec "$VM" runc exec zb-workload sh -c 'id; grep -E "^(Name|Uid|Gid|CapInh|CapPrm|CapEff|CapBnd|CapAmb|NoNewPrivs|Seccomp|Seccomp_filters):" /proc/1/status /proc/self/status; readlink /proc/1/ns/* /proc/self/ns/*; cat /proc/1/cgroup /proc/self/cgroup; grep -E " / " /proc/1/mounts | cut -d" " -f1-6')
f1cli "$OUT" && crc=0 || crc=$?
OUT="$SPOOL/b3-outer-ns"; mkdir -m 0700 "$OUT"
ARGV=("$AENV" exec "$VM" readlink /proc/self/ns/user)
f1cli "$OUT" && crc=0 || crc=$?
```

Stop if: the runc digest is not `50dcc0b2…223e`, the kernel banner is not
`6.18.0-agentenv-nestedvirt`, `NoNewPrivs` is not 1, `Seccomp` is not 0, `CapEff` or `CapBnd` is not
`00000000a80425fb`, `CapAmb` is not 0, the namespaces differ from section 7.1
of the receipt, or the user namespace of the container differs from the outer
one (a remap). **[change P9]** `BOOT` is the boot ID of this launch. It is the reference for
every later boot check; the seed record has no boot value in this plan.
Record `WUID` and `WGID` from the `Uid:` and `Gid:` lines of
`/proc/1/status` (expected 0 and 0). Record the two OCI config digests as
hashes only. Record the envd PID, start ticks, executable path and SHA-256 with
`BOOT`; comparison value: unavailable. Closes O6, O9, O10, O12, O2.

## 5. Phase C: staging and readiness

**12. Kit on the worker.** Actor: operator. Already transferred in step 0.

```bash
( cd "$KIT" && sha256sum -c SHA256SUMS && sha256sum SHA256SUMS )
sha256sum "$SPOOL/join.py"      # must equal "$JOIN"
```

Stop if the kit digest is not `341992cf…0508` or `join.py` differs. **[change R14, T3]**

**13. C1 pre-check and upload.** Actor: operator. The provider upload route
creates the target directory for a directory upload (`client/files.rs:204`,
`commands/upload.rs:77–80`; `--user` is refused for directories).

```bash
OUT="$SPOOL/c1-pre"; mkdir -m 0700 "$OUT"
ARGV=("$AENV" exec "$VM" sh -ec "test -d /workload/rootfs/opt && test ! -e $GROOT"); f1cli "$OUT" && crc=0 || crc=$?
STAGE="$SPOOL/stage/freight-f1-$RUN"; mkdir -m 0700 "$SPOOL/stage" "$STAGE"
cp "$KIT"/strace "$KIT"/fixture "$KIT"/verify.py "$SPOOL/join.py" "$STAGE/"
chmod 0500 "$STAGE"/strace "$STAGE"/fixture; chmod 0400 "$STAGE"/verify.py "$STAGE"/join.py
( cd "$STAGE" && echo "$STRACE  strace" | sha256sum -c --quiet - && echo "$FIXTURE  fixture" | sha256sum -c --quiet - && echo "$VERIFY  verify.py" | sha256sum -c --quiet - && echo "$JOIN  join.py" | sha256sum -c --quiet - ) && echo 'staged four files verified' || echo 'stop: staged files'
OUT="$SPOOL/c1-upload"; mkdir -m 0700 "$OUT"
ARGV=("$AENV" upload "$VM" "$STAGE" /workload/rootfs/opt/); f1cli "$OUT" && crc=0 || crc=$?
OUT="$SPOOL/c1-post"; mkdir -m 0700 "$OUT"
ARGV=("$AENV" exec "$VM" ls -lan "$GROOT"); f1cli "$OUT" && crc=0 || crc=$?
```

Stop if: the pre-check fails (path exists), a staged hash differs, the upload
exits non-zero, or the listing shows other names than the four files.

**14. C1b, container root.** Actor: operator, one root command on the owned VM.
**[change R12]** It changes files as root. **Needs the written approval of the
lead for the exact expanded text before dispatch.** Expand `$ROOT`, `$RUN`,
`$WUID`, `$WGID`, `$STRACE`, `$FIXTURE` on the host and send the expanded text
for approval. All refusal tests come before the first change. A missing tool
fails a refusal test, so the command changes nothing.

```bash
OUT="$SPOOL/c1b"; mkdir -m 0700 "$OUT"
ARGV=("$AENV" exec "$VM" runc exec --user 0:0 zb-workload /bin/sh -ec '
ROOT='"$ROOT"'; RUN='"$RUN"'; WUID='"$WUID"'; WGID='"$WGID"'
[ "$ROOT" = "/opt/freight-f1-$RUN" ] || exit 90
printf %s "$RUN" | grep -Eqx "[0-9a-f]{64}" || exit 91
[ -d "$ROOT" ] && [ ! -L "$ROOT" ] || exit 92
cd "$ROOT" || exit 93
printf "%s\n" "'"$STRACE"'  strace" "'"$FIXTURE"'  fixture" | sha256sum -c - || exit 94
[ ! -e nonexec ] && [ ! -e late-out ] && [ ! -e deny ] || exit 95
[ "$(ls -A | sort | tr "\n" " ")" = "fixture join.py strace verify.py " ] || exit 96
cp -p fixture nonexec || exit 97
mkdir -m 0700 late-out deny || exit 98
chown -R "$WUID:$WGID" "$ROOT" || exit 99
chmod 0700 "$ROOT" late-out deny; chmod 0500 strace fixture; chmod 0400 verify.py join.py; chmod 0600 nonexec
ls -lan "$ROOT"; sha256sum strace fixture verify.py join.py nonexec
'); f1cli "$OUT" && crc=0 || crc=$?
```

Stop if: `crc` is not 0 **[change PL2]**, any exit code 90 to 99 appears, or
the listing at the end differs from the table in the addendum C1b. Record the
command and the result.

**15. C1b fallback, outer namespace.** Only if step 14 is refused or fails.
Actor: operator, through the stock `guest()` pattern (`prepare-pilot.sh:82`,
`chmod`, `mkdir`, `chown` at lines 93, 142, 149). **[change R12]** It changes
files as root. **Needs separate written approval for the exact expanded text.**
Precondition (read-only, 15a): the outer guest has `sha256sum`, `grep`, `cp`,
`mkdir`, `chown`, `chmod`, `ls`. If not, stop and return to the lead. Outer IDs
from the B2 `runc state` mapping.

```bash
OUT="$SPOOL/c1b-pre"; mkdir -m 0700 "$OUT"
ARGV=("$AENV" exec "$VM" sh -ec 'command -v sha256sum grep cp mkdir chown chmod ls'); f1cli "$OUT" && crc=0 || crc=$?
OUT="$SPOOL/c1b-fallback"; mkdir -m 0700 "$OUT"
ARGV=("$AENV" exec "$VM" /bin/sh -ec '
ROOT='"$GROOT"'; RUN='"$RUN"'; WUID='"$WUID"'; WGID='"$WGID"'
[ "$ROOT" = "/workload/rootfs/opt/freight-f1-$RUN" ] || exit 90
printf %s "$RUN" | grep -Eqx "[0-9a-f]{64}" || exit 91
[ -d "$ROOT" ] && [ ! -L "$ROOT" ] || exit 92
cd "$ROOT" || exit 93
printf "%s\n" "'"$STRACE"'  strace" "'"$FIXTURE"'  fixture" | sha256sum -c - || exit 94
[ ! -e nonexec ] && [ ! -e late-out ] && [ ! -e deny ] || exit 95
[ "$(ls -A | sort | tr "\n" " ")" = "fixture join.py strace verify.py " ] || exit 96
cp -p fixture nonexec || exit 97
mkdir -m 0700 late-out deny || exit 98
chown -R "$WUID:$WGID" "$ROOT" || exit 99
chmod 0700 "$ROOT" late-out deny; chmod 0500 strace fixture; chmod 0400 verify.py join.py; chmod 0600 nonexec
ls -lan "$ROOT"; sha256sum strace fixture verify.py join.py nonexec
'); f1cli "$OUT" && crc=0 || crc=$?
```

No host-side change on `/workload/rootfs`. No `chmod 777` or "other" bit. No new
mount. If the fallback also fails, stop and return to the lead.

**16. C2 ptrace admission.** Actor: operator (read-only).

```bash
OUT="$SPOOL/c2"; mkdir -m 0700 "$OUT"
ARGV=("$AENV" exec "$VM" runc exec zb-workload sh -c 'id; grep -E "^(Uid|Gid|CapEff|CapBnd|CapAmb|NoNewPrivs|Seccomp|Seccomp_filters):" /proc/self/status; cat /proc/self/attr/current 2>&1; if [ -e /proc/sys/kernel/yama/ptrace_scope ]; then cat /proc/sys/kernel/yama/ptrace_scope; else echo yama-scope-file-absent; fi')
f1cli "$OUT" && crc=0 || crc=$?
```

Expected: `Seccomp: 0`, `NoNewPrivs: 1`, `CapEff 00000000a80425fb`, the Yama file
absent (the kernel has no Yama), or scope 0 or 1. Stop on: `Seccomp: 2` (a
filter exists that the original config does not have), scope 2 or 3, or an LSM
label other than unconfined. The native denial signature is: a tracer
diagnostic, a non-empty diagnostics file, and a verifier refusal at step 26.

**17. C3 path access.** Actor: operator (read-only).

```bash
OUT="$SPOOL/c3"; mkdir -m 0700 "$OUT"
ARGV=("$AENV" exec "$VM" runc exec --cwd /workspace zb-workload sh -c 'for f in /bin/bash /bin/sleep /proc/self/status /usr/bin/python3 '"$ROOT"'/strace '"$ROOT"'/fixture '"$ROOT"'/verify.py '"$ROOT"'/join.py; do [ -e "$f" ] && echo "ok $f" || echo "MISSING $f"; done; [ -x /bin/bash ] && [ -x /bin/sleep ] && [ -x /usr/bin/python3 ] && echo exec-bit-ok; /usr/bin/python3 --version; ls -l /proc/self/fd/0 /proc/self/fd/1 /proc/self/fd/2; [ ! -t 0 ] && [ ! -t 1 ] && echo no-tty; pwd; test -w '"$ROOT"' && test -w '"$ROOT"'/late-out && echo writable; env | sort | sha256sum; env | grep -c "^DISPATCH_EVENT_API_URL="')
f1cli "$OUT" && crc=0 || crc=$?
```

**[change class d]** Native: the `sh -c` text had a quote in the wrong order
(`test -w '"$ROOT"'" &&`); the guest reported `Unterminated quoted string`.
Fixed to `test -w '"$ROOT"' && test -w '"$ROOT"'/late-out`.
Stop if: any path is missing, Python is older than 3.9, a standard descriptor is
closed, a TTY is present, `pwd` is not `/workspace`, `$ROOT` or `late-out` is
not writable by the workload UID. Record the environment hash and the flag only.

**18. C4 staged entries.** Actor: operator. Facility: the workload Python,
read-only (RUNBOOK line 44).

```bash
OUT="$SPOOL/c4"; mkdir -m 0700 "$OUT"
ARGV=("$AENV" exec "$VM" runc exec --cwd /workspace zb-workload /usr/bin/python3 -B -c '
import hashlib, os, stat, sys
root = sys.argv[2]
st = os.lstat(root)
assert stat.S_ISDIR(st.st_mode) and stat.S_IMODE(st.st_mode) == 0o700, "root mode"
print("root", oct(st.st_mode & 0o7777), st.st_uid, st.st_gid)
names = []
for item in sys.argv[3:]:
    name, mode, digest = item.split(":")
    s = os.lstat(os.path.join(root, name))
    assert stat.S_IMODE(s.st_mode) == int(mode, 8), (name, oct(s.st_mode))
    if digest == "dir":
        assert stat.S_ISDIR(s.st_mode) and not os.listdir(os.path.join(root, name)), name
    else:
        assert stat.S_ISREG(s.st_mode), name
        assert hashlib.sha256(open(os.path.join(root, name), "rb").read()).hexdigest() == digest, name
    names.append(name)
    print(name, oct(s.st_mode & 0o7777), s.st_uid, s.st_gid, digest[:12])
assert sorted(os.listdir(root)) == sorted(names), "entry set"
' f1-c4 "$ROOT" "strace:0500:$STRACE" "fixture:0500:$FIXTURE" "verify.py:0400:$VERIFY" "join.py:0400:$JOIN" "nonexec:0600:$FIXTURE" "late-out:0700:dir" "deny:0700:dir")
f1cli "$OUT" && crc=0 || crc=$?
```

Stop if: the exit is not 0, stderr is not empty, or any owner differs from
`WUID:WGID`.

**19. C5 preflight.** Actor: operator. **Needs the written approval of the lead
for the exact command before dispatch.** Same non-PTY path, `/workspace`,
original UID/GID and environment. Single backslashes in the `printf` text
(addendum correction 3).

```bash
OUT="$SPOOL/c5-preflight"; mkdir -m 0700 "$OUT"
ARGV=("$AENV" exec "$VM" runc exec --cwd /workspace zb-workload /bin/bash -c "printf 'A\000B\n'; printf 'strace: tool\000stderr\n' >&2; exit 23")
f1cli "$OUT" && crc=0 || crc=$?
cmp "$OUT/stdout" <(printf 'A\000B\n') && cmp "$OUT/stderr" <(printf 'strace: tool\000stderr\n') && [ "$crc" = 23 ] && [ ! -s "$OUT/watchdog" ] && echo 'preflight ok' || echo 'stop: preflight'
```

Require: `crc` 23 **[change P2]**, stdout 4 bytes `4100420a`, SHA-256
`a2e9768fee6bf5a0338f228bb28865c7eedd0345e5f104066c475442a1e31faa`; stderr 20
bytes `7374726163653a20746f6f6c007374646572720a`, SHA-256
`8a089f105ec782e08ab8b43100a542bcda7d591eea85447ecc62f10db91474cf`; watchdog
file empty. An RPC error or an early EOF is not an exit. Stop on any
difference. Matching output alone does not prove the route: the route is
proved by the A4 source review and the C5 independent status.

## 6. Phase D: fixture, seven calls

**20. D1 per call.** Actor: operator. Fixed sequence numbers. No repeated call.
**[change R3]** `set -uo pipefail` and the capture pattern. **[change R4]** The
background branch writes and reads `$OUT/rc.txt`. **[change R11]** A pre-call
scoped roster precedes every dispatch.

```bash
SEQ=5                              # set per the table before the block
NONCE=$(openssl rand -hex 32); OUT="$SPOOL/call-$SEQ"; mkdir -m 0700 "$OUT"
BODY=$(<"$KIT/late.bash")                                  # no final LF
fixture=("$ROOT/fixture"); late=(/bin/bash -c "$BODY" f1-late)
STOCK=("$AENV" exec "$VM" runc exec --cwd /workspace zb-workload)
WRAPPED=("${STOCK[@]}" "$ROOT/strace" --freight-evidence "$ROOT/call-$SEQ-$NONCE" "$NONCE" "$SEQ" 1 --)
DENIED=("$AENV" exec "$VM" runc exec --cwd "$ROOT/deny" zb-workload "$ROOT/strace" --freight-evidence "$ROOT/call-7-$NONCE" "$NONCE" 7 1 -- "$ROOT/nonexec" mark)
A="$OUT/absent"; mkdir -m 0700 "$A"; ARGV=("$AENV" exec "$VM" test ! -e "$GROOT/call-$SEQ-$NONCE"); f1cli "$A" && crc=0 || crc=$?; [ "$crc" = 0 ] || echo "stop: call path present or check failed (crc=$crc)"
R="$OUT/roster-pre"; mkdir -m 0700 "$R"; ARGV=("$AENV" exec "$VM" runc ps --format json zb-workload); f1cli "$R" && crc=0 || crc=$?   # pre-call scoped roster
printf 'vm=%s boot=%s gen=%s seq=%s nonce=%s run=%s\n' "$VM" "$BOOT" "$GEN" "$SEQ" "$NONCE" "$RUN" >"$OUT/binding.txt"
```

| Seq | `ARGV` | Expect |
| --- | --- | --- |
| 1 | `"${STOCK[@]}" "${fixture[@]}" zero` | empty streams, exit 0 |
| 2 | `"${WRAPPED[@]}" "${fixture[@]}" zero` | same; valid capture |
| 3 | `"${STOCK[@]}" "${fixture[@]}" again` | empty streams, exit 23 |
| 4 | `"${WRAPPED[@]}" "${fixture[@]}" again` | same; valid capture |
| 5 | `"${STOCK[@]}" "${late[@]}" "$ROOT/late-out"` | exact streams, exit 23, late marker `x` |
| 6 | `"${WRAPPED[@]}" "${late[@]}" "$ROOT/late-out"` | same; capture with the late writer |
| 7 | `"${DENIED[@]}"` | denial, step 26 |

Set `ARGV` per the table (for example, sequence 6:
`ARGV=("${WRAPPED[@]}" "${late[@]}" "$ROOT/late-out")`), then dispatch.
Sequences 5 and 6 run in the background so that step 21 can sample during the
12 s interval **[change R4]**. The background branch writes `$OUT/cli/rc.txt`
**[change PL2]**:

```bash
printf '%s\0' "${ARGV[@]}" | sha256sum >>"$OUT/binding.txt"
python3 -c 'import time; print("issue", time.monotonic_ns())' >>"$OUT/binding.txt"
mkdir -m 0700 "$OUT/cli"
if [ "$SEQ" = 5 ] || [ "$SEQ" = 6 ]; then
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
```

Stop (E3) if the watchdog file is not empty or `rc` is 124 or 137. Stop if the
call path existed before dispatch or the pre-call roster shows a task other
than the container init `/bin/sleep infinity` (the `runc ps` process of the
sample itself is identified by its argv).

**21. D2b live identity sample, sequences 5 and 6.** Actor: operator, in the
same shell, while the call runs (root task sleeps 12 s; the late write comes at
about 16 s). Facility: `runc ps --format json zb-workload` and `/proc` of the
outer namespace, through the wrapper. This is the facility that the addendum
names. It meets the check because: it is read-only; it runs in the owned VM and
boot; `runc ps` reads the container cgroup, so the roster is scoped to
`zb-workload`; `runc ps` reports outer PIDs and argv; `/proc/<pid>/status`
gives `NSpid` (outer and namespace-local PID), `/proc/<pid>/stat` gives PPID
and start ticks (field 22); `/proc/<pid>/exe` gives the executable and its
hash; it never uses the VMM PID; it does not attach, signal, or wait.
**[change class c]** Native: `runc ps --format json` gives a plain PID
array (`[614]`). The block reads `.[]`.
**[change T4]** The `runc ps --format json` schema is not fixed. Confirm the
field names (`processes`, `pid`, `cmd`) from the pre-call roster of call 1
(step 20) before any fixture call. A different schema is a stop; do not guess a
key.

```bash
L="$OUT/live"; mkdir -m 0700 "$L"
ARGV=("$AENV" exec "$VM" runc ps --format json zb-workload); f1cli "$L" && crc=0 || crc=$?   # [change P2]
PIDS=$(jq -r '.[]' "$L/stdout" | tr '\n' ' ')   # class c: runc ps --format json gives a PID array
L="$OUT/live-proc"; mkdir -m 0700 "$L"
ARGV=("$AENV" exec "$VM" sh -c 'for p in "$@"; do echo "== $p"; sed "s/.*) //" /proc/$p/stat | cut -d" " -f1-2,20; grep -E "^(Name|PPid|NSpid|Uid|Gid):" /proc/$p/status; readlink /proc/$p/exe; sha256sum /proc/$p/exe; tr "\0" "\n" < /proc/$p/cmdline; done' f1-proc $PIDS)
f1cli "$L" && crc=0 || crc=$?
```

Identify and record, from the two outputs:

- Tool: argv `bash -c <BODY> f1-late $ROOT/late-out` (sequence 5 and 6),
  executable `/bin/bash`. Namespace-local PID from `NSpid`, start ticks from
  field 22, outer PID from `runc ps`.
- Tracer (sequence 6): argv holds `--freight-evidence` and the unique `NONCE`;
  `/proc/<pid>/exe` digest is `$STRACE`. The tool `PPid` equals the tracer outer
  PID: the tool is the direct child of the tracer.
- The sampler's own processes (`runc ps`, `sh`, `sed`, `cut`, `grep`,
  `readlink`, `sha256sum`, `tr`) are excluded by argv. Any other unknown task:
  stop.
- **[change R11]** Compare tracer and root namespace-local PID and start ticks
  with `tracer` and `root` of the step 24 JSON (sequence 6):
  `jq -c '.tracer, .root' "$SPOOL/call-6/verifier/stdout"`. Stop on a
  difference.
- Recheck the owner binding after the call: boot ID equals `$BOOT`, roster
  singleton, peer PID and start ticks equal step 9.
- Stock (sequence 5): the pre-call roster of step 20 (only the container init),
  the roster during the call, and a final roster after the marker with no
  additional task. Do not claim a stock child wait status.
- If the live identity is missed or ambiguous: stop. No wait gate, no retry, no
  outer attach.

**22. D2b marker and order.** Actor: operator. In each arm, poll (read-only,
bounded 60 s) until `late-out/late` exists, and record the order of the CLI
reply and the marker.

```bash
L="$SPOOL/call-$SEQ/marker"; mkdir -m 0700 "$L"
ARGV=("$AENV" exec "$VM" sh -c 'for i in $(seq 60); do [ -f '"$GROOT"'/late-out/late ] && break; sleep 1; done; ls -lan '"$GROOT"'/late-out; [ -f '"$GROOT"'/late-out/late ] && od -An -tx1 '"$GROOT"'/late-out/late'); f1cli "$L" && crc=0 || crc=$?
```

Require the file `late` with one byte `78`. Sequence 5 (stock): after the reply
and the marker, save the host receipt, then remove only that owned marker.
**[change R12]** This `runc exec` without `--user` runs as root and changes a
file. **It needs the written approval of the lead for its exact text before
dispatch.**

```bash
ARGV=("$AENV" exec "$VM" runc exec zb-workload rm "$ROOT/late-out/late"); L="$SPOOL/call-5/rm-marker"; mkdir -m 0700 "$L"; f1cli "$L" && crc=0 || crc=$?
ARGV=("$AENV" exec "$VM" ls -A "$GROOT/late-out"); L="$SPOOL/call-5/empty-check"; mkdir -m 0700 "$L"; f1cli "$L" && crc=0 || crc=$?
```

Require an empty listing before sequence 6.

**23. D6 contamination rule, before each verifier call (2, 4, 6, and 7 in step
26).** **[change R9]** Actor: operator. Expected: the call directory `drwx------`
(0700); exactly `diagnostics`, `receipt`, `syscalls`, each a regular file
`-rw-------` (0600) (`freight_evidence.h:58,116`); owner `WUID:WGID`; the
`stat` sizes equal the counts in the bounded receipt read.

```bash
L="$SPOOL/call-$SEQ/d6"; mkdir -m 0700 "$L"
ARGV=("$AENV" exec "$VM" runc exec zb-workload sh -c 'ls -land "$1"; ls -lan "$1"; head -c 16384 "$1/receipt"; echo; stat -c "%s %a %U:%G %n" "$1"/*; echo "permission-denied-count=$(head -c 4096 "$1/diagnostics" | grep -c "Permission denied")"' sh "$ROOT/call-$SEQ-$NONCE"); f1cli "$L" && crc=0 || crc=$?   # [change P6] 0 for a valid capture, 1 or more for the denial
```

Require the entry set, the modes, the owner, and: the `stat` size of `syscalls`
equals the trace count of the `terminal` and `drain` lines, the size of
`diagnostics` equals the diagnostic count (0 for a valid capture), and the
receipt holds exactly five `F1A1`-prefixed lines. Stop on a mismatch.

**24. D3 verifier, sequences 2, 4, 6.** Actor: operator. **[change R10]**
`STATUS` is `TOOLRC`, the CLI exit status of step 20 **[change P2]**. `STATUS`
is valid only if the watchdog file is empty and `TOOLRC` is not 124, 125, 126,
127 or 137. The End
`ExitCode` is the same value (`exec.rs:21`, `grpc/mod.rs:453`). The real
cross-check is inside `verify.py`: `status == normal_exit << 8` against the
receipt. Never pass a value from the tracer. Re-read the boot ID first; require
`$BOOT`.

```bash
ORIGINAL="$ROOT/fixture"      # sequences 2 and 4;  ORIGINAL=/bin/bash  for sequence 6
STATUS=$TOOLRC                # [change P2] the fixture result of step 20, not a later capture
OUT="$SPOOL/boot-$SEQ"; mkdir -m 0700 "$OUT"; ARGV=("$AENV" exec "$VM" cat /proc/sys/kernel/random/boot_id); f1cli "$OUT" && crc=0 || crc=$?; [ "$(cat "$OUT/stdout")" = "$BOOT" ] || echo 'stop: boot changed'
L="$SPOOL/call-$SEQ/verifier"; mkdir -m 0700 "$L"
ARGV=("$AENV" exec "$VM" runc exec --cwd /workspace zb-workload \
     /usr/bin/python3 -B "$ROOT/verify.py" "$ROOT/call-$SEQ-$NONCE" \
     "$NONCE" "$SEQ" 1 "$BOOT" "$ORIGINAL" "$STATUS")
f1cli "$L" && vrc=0 || vrc=$?
```

Require: `vrc` 0, one receipt of at most 16 KiB on stdout (`wc -c`), stderr 0
bytes. Refuse if the verifier refuses. A valid receipt with no independent CLI
completion is a refusal.

**25. D4 join, sequence 6.** **[change R1, T2, R14]** Actor: operator, after
step 24 passes, same boot and generation. The command line is
`F1B-developer-handoff.md` section 7, line 230. `$DIGEST` is
`files.syscalls.sha256` of the step 24 JSON, not the receipt digest.
`$ORIGINAL` is `/bin/bash`, `$STATUS` the step 24 value, `$BOOT` the same boot.

```bash
DIGEST=$(jq -r '.files.syscalls.sha256' "$SPOOL/call-6/verifier/stdout")
[ "$(printf '%s' "$DIGEST" | grep -Ec '^[0-9a-f]{64}$')" -eq 1 ] || echo 'stop: digest'
L="$SPOOL/call-6/join"; mkdir -m 0700 "$L"
ARGV=("$AENV" exec "$VM" runc exec --cwd /workspace zb-workload \
     /usr/bin/python3 -B "$ROOT/join.py" "$ROOT/call-6-$NONCE" "$NONCE" 6 1 "$BOOT" /bin/bash "$STATUS" "$ROOT/late-out/late" "$DIGEST")
f1cli "$L" && jrc=0 || jrc=$?
```

Require: `jrc` 0, one JSON object of at most 16 KiB on stdout, **stderr 0
bytes**. Any other outcome is a refusal. Record the receipt and the counts
only. Do not export trace text. If `join.py` refuses with `Writer is not a
direct child of the root task`, record the x86 fork row risk of the F1B
handoff section 9 and return to the lead.

**26. D5 denial, sequence 7.** Actor: operator. `ARGV` is `DENIED` only (step
20). **[change R9]** D6 (step 23) runs first.
**[change P6]** Its output must show `permission-denied-count=` 1 or more.
**[change R2]** On a denial the validity field is 0. Require all:
**[change P3]** `TOOLRC` 1; stdout 0 bytes; stderr 0 bytes; `deny` empty (no
`started`); the verifier refuses with `STATUS` 1 and with `none`:

```bash
L="$SPOOL/call-7/deny-ls"; mkdir -m 0700 "$L"
ARGV=("$AENV" exec "$VM" ls -A "$GROOT/deny"); f1cli "$L" && crc=0 || crc=$?
echo "tool exit: $TOOLRC"     # [change P3] must be 1
for st in 1 none; do L="$SPOOL/call-7/verifier-$st"; mkdir -m 0700 "$L"
  ARGV=("$AENV" exec "$VM" runc exec --cwd /workspace zb-workload /usr/bin/python3 -B "$ROOT/verify.py" "$ROOT/call-7-$NONCE" "$NONCE" 7 1 "$BOOT" "$ROOT/nonexec" "$st"); f1cli "$L" && vrc=0 || vrc=$?; echo "verifier status=$st rc=$vrc"; [ -s "$L/stderr" ] && echo "reason: $(cat "$L/stderr")"
done
echo "expected diagnostic length: $(( ${#ROOT} + 7 + 26 ))"     # len(argv[0]) + 26 = 113
```

Require from the D6 receipt read (step 23 output for call 7): `exec 0 0 0`,
`terminal 256 …`, **`drain 1 0 0 <trace> <diag> 0 0`**. The `syscalls` size
equals `<trace>`, the `diagnostics` size equals `<diag>`, `<diag>` equals 113,
and the diagnostics hold `Permission denied` (count only, from a bounded read
`grep -c`). Do not compare with 131, 192 or 189. Both verifier calls refuse
(non-zero `vrc`, 0 bytes on stdout). Verify tracer exit and absence with a
final `runc ps` roster. Store counts, hashes and refusal reasons only. Record
the denial as a negative control, never as a capture or a ptrace-admission
result.

## 7. Phase E

**27. E1 normal completion.** Actor: operator. After call 7.

```bash
L="$SPOOL/e1-roster"; mkdir -m 0700 "$L"
ARGV=("$AENV" exec "$VM" runc ps --format json zb-workload); f1cli "$L" && crc=0 || crc=$?      # only the container init; if legitimate descendants remain, wait for them
L="$SPOOL/e1-rehash"; mkdir -m 0700 "$L"
ARGV=("$AENV" exec "$VM" runc exec --cwd /workspace zb-workload /usr/bin/python3 -B -c '
import hashlib, os, re, stat, sys
root = sys.argv[2]; names = []
def l(n): return os.lstat(os.path.join(root, n))
s = l(""); assert stat.S_ISDIR(s.st_mode) and stat.S_IMODE(s.st_mode) == 0o700
for item in sys.argv[3:]:
    name, mode, digest = item.split(":"); s = l(name)
    assert stat.S_IMODE(s.st_mode) == int(mode, 8), name
    if digest != "dir":
        p = os.path.join(root, name)
        assert stat.S_ISREG(s.st_mode) and hashlib.sha256(open(p, "rb").read()).hexdigest() == digest, name
    names.append(name); print(name, oct(s.st_mode & 0o7777), s.st_uid, s.st_gid)
for e in os.listdir(root):
    if e not in names:
        assert re.fullmatch(r"call-[1-7]-[0-9a-f]{64}", e) and stat.S_ISDIR(l(e).st_mode), e
        names.append(e)
assert sorted(names) == sorted(os.listdir(root))
for d, dirs, fs in os.walk(root):
    assert "__pycache__" not in dirs + fs, d
assert os.listdir(os.path.join(root, "late-out")) == ["late"]
assert open(os.path.join(root, "late-out", "late"), "rb").read() == b"x"
print("residue-clean", len(names))
' f1-e1 "$ROOT" "strace:0500:$STRACE" "fixture:0500:$FIXTURE" "verify.py:0400:$VERIFY" "join.py:0400:$JOIN" "nonexec:0600:$FIXTURE" "late-out:0700:dir" "deny:0700:dir")
f1cli "$L" && crc=0 || crc=$?
```

Stop on any change of hash, mode or owner. Then remove only the owned tree.
**[change R12]** This `runc exec` runs as root and removes files. **It needs
the written approval of the lead for its exact text before dispatch.**
**[change R12, T1]** Path guard inside the guest `sh -c` (no `&&` inside an
array assignment):

```bash
ARGV=("$AENV" exec "$VM" runc exec --user 0:0 zb-workload sh -c '[ "$1" = "/opt/freight-f1-'"$RUN"'" ] && [ -d "$1" ] && [ ! -L "$1" ] && rm -r -- "$1"' sh "$ROOT"); L="$SPOOL/e1-rm"; mkdir -m 0700 "$L"; f1cli "$L" && crc=0 || crc=$?
ARGV=("$AENV" exec "$VM" sh -c 'test ! -e "$1" && test -d /workload/rootfs/opt' sh "$GROOT"); L="$SPOOL/e1-absent"; mkdir -m 0700 "$L"; f1cli "$L" && crc=0 || crc=$?
```

If ownership or drain is uncertain: hold and report the scope. Do not kill a
workload child.

**28. E2 disposal.** Actor: operator for the delete and the checks; the
teardown elevates itself with `sudo -n` (user permission, stop the scope).
**[change F1C]** `F1C-scope-teardown.sh` replaces the manual `kill`.
**The lead approves the exact teardown text in writing before execution: the
digest of `F1C-scope-teardown.sh` and the two command lines below.** Before
the delete, revalidate: the launch response ID (`b1-start/stdout`), the service
(server PID and start ticks of the freeze record), the template (roster
`templateID == $SEED`), boot (`$BOOT`) and generation, the socket peer (step 9
again, same PID and start ticks), and the roster (exactly `$VM`).

```bash
O="$SPOOL/e2-boot"; mkdir -m 0700 "$O"; ARGV=("$AENV" exec "$VM" cat /proc/sys/kernel/random/boot_id); f1cli "$O" && crc=0 || crc=$?   # [change P7]
[ "$(cat "$O/stdout")" = "$BOOT" ] && echo 'boot unchanged' || echo 'stop: boot changed'
PEER9=$PEER; PEER9T=$PEER_TICKS
peer_bind "$SPOOL/b2-peer-e2.txt"      # [change P7] the step 9 text again, before the delete
[ -n "$PEER" ] && [ "$PEER" = "$PEER9" ] && [ "$PEER_TICKS" = "$PEER9T" ] && echo 'peer unchanged' || echo "stop: peer changed ($PEER9/$PEER9T is now $PEER/$PEER_TICKS)"
O="$SPOOL/raw/roster-e2"; mkdir -m 0700 "$O"; ARGV=("$AENV" list --output json); f1cli "$O" && crc=0 || crc=$?
jq -e --arg id "$VM" --arg seed "$SEED" 'length==1 and .[0].sandboxID==$id and .[0].templateID==$seed' "$O/stdout" && echo 'singleton roster' || echo 'stop: roster'
OUT="$SPOOL/e2-delete"; mkdir -m 0700 "$OUT"; ARGV=("$AENV" delete "$VM"); f1cli "$OUT" && crc=0 || crc=$?
O="$SPOOL/raw/roster-after-delete"; mkdir -m 0700 "$O"; ARGV=("$AENV" list --output json); f1cli "$O" && crc=0 || crc=$?
jq -e 'length==0' "$O/stdout" && echo 'roster empty' || echo 'stop: roster not empty'
L="$SPOOL/e2-code"; mkdir -m 0700 "$L"; f1cli_code "$L" "$VM" && crc=0 || crc=$?; [ "$(cat "$L/stdout")" = 404 ] && echo 'GET 404' || echo "stop: GET status $(cat "$L/stdout")"
for i in $(seq 100); do grep -q '^exited ' "$SPOOL/vmm-holder.txt" && break; sleep 0.1; done
grep '^exited ' "$SPOOL/vmm-holder.txt" && echo 'held VMM exit shown by the holder' || echo 'stop: holder shows no exit'
"$SPOOL/f1c/F1C-scope-teardown.sh" --check "$SCOPE" >>"$SPOOL/scope-teardown.log" 2>&1 && crc=0 || crc=$?; [ "$crc" = 0 ] || { echo 'stop: teardown check'; tail -3 "$SPOOL/scope-teardown.log"; }
"$SPOOL/f1c/F1C-scope-teardown.sh" "$SCOPE" >>"$SPOOL/scope-teardown.log" 2>&1 && crc=0 || crc=$?
tail -n 3 "$SPOOL/scope-teardown.log"
grep -q ' closed: ' "$SPOOL/scope-teardown.log" && echo 'closed service scope' || echo 'stop: scope not closed'   # class d: the log line has a timestamp prefix
grep 'stock-before: [0-9]' "$SPOOL/scope-serve.log"     # compare each line with the Phase A list [change R8]
```

**[change P7]** The boot re-read and the step 9 binding (`peer_bind`) come
before the delete: the boot must equal `$BOOT`, and `PEER` and `PEER_TICKS`
must equal the step 9 values. Require: the holder `exited` line, GET 404, empty roster, the `closed:` line
(server, registry, ublk daemon and serve script exited; stock set unchanged
against the launcher record), and the launcher `stock-before:` lines equal to
the Phase A list. Delete only that proven owned VM. An ambiguous create is not
authority to delete.

**29. E3 abort.** Actor: operator, then lead. On any native cancellation or
timeout:

1. Notify the lead at once with arm, sequence or stage, and the known outcome.
   Do this before cleanup, a CLI wait, or another check.
2. The lead notifies the user without waiting for cleanup.
3. Abort the arm. Do not run the next call. Do not retry.
4. Move the partial spool to `$SPOOL/aborted-$SEQ-<monotonic_ns>`; keep it
   separate from accepted evidence.
5. **[change R13]** Isolate: no fixture, verifier or exec call, except the
   read-only owner checks and the bounded read of item 6, each under `f1cli`.
6. Owner checks as in step 28 (read-only). Then a bounded read of guest
   receipts (`head -c 16384` of the receipt files) through `f1cli`.
7. Disposal (step 28) only on proven ownership. Hold and report if ownership or
   drain is uncertain. The watchdog does not prove that the guest stopped.
8. **[change R8]** Record the stock scope process set again (the teardown
   comparison of step 28, or the Phase A list against a new process-table
   read). A difference: notify the lead at once.
9. Wait for the review before any other arm.

**30. E4 handoff.** Actor: operator. Contents: package and policy manifests
(kit digest, A2 table, OCI config hashes, live policy flags); stock and wrapped
pairs (byte counts and hashes of each reply); identity receipts (D2b samples,
`tracer` and `root` of the verifier JSON); the negative control (D5 counts and
refusal reasons); the evidence-protection rationale (addendum section 5);
teardown proof (E1 and E2 records, the holder `held` and `exited` lines);
**[change R15]** the record "envd and runc reaction to a client disconnect:
unverified" (addendum section 3); **[change R15]** O2 closed with the envd
hash bound to the boot and the comparison value unavailable; O4 closed with the
two registry manifest digests; **[change R8]** "stock scope unchanged" with
the three stock records (step 1, step 28, step 29 if run); and the pass or
block matrix.
