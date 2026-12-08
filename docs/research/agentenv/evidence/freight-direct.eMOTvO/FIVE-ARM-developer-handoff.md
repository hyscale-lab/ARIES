# Five-arm kit: developer handoff

Version 5 after four lead follow-ups: section 15 has the current digests of `checkpoint.py` and `sha256sums` and corrects the cause in 14.1.3 and 14.5.2; section 14 has the digests of `pilot.py` and `trace-wrap` and supersedes deviation 12 of section 9 and notes 12.5.3 and 12.5.4; section 13 supersedes notes 12.5.1 and 12.5.2; section 12 supersedes deviations 8 and 9 of section 9. Sections 1 to 11 describe version 1 except where sections 12, 13 and 14 say otherwise.

Status: development complete, local checks only. One new kit, built from a copy of the control kit. Changed files: `pilot.py`, `scripts/zb-trace/stock/checkpoint.py`, new `trace-wrap`, and their lines in `sha256sums`. No native run, no worker access, no SSH, no staging, no launch, no commit, no push, no delegation. No repository was written. The control kit, the X2 kit and the X1 kit were not modified (section 3).

## 1. New kit

- Path: `/tmp/opencode/x3-five-arm-kit.oblwix/kit`. Built with `mktemp -d /tmp/opencode/x3-five-arm-kit.XXXXXX` and `cp -a` from `/tmp/opencode/x2-off-kit.aiuGtx/kit`.
- `diff -rq` control kit against new kit: `pilot.py` differs, `scripts/zb-trace/stock/checkpoint.py` differs, `sha256sums` differs, `Only in new: trace-wrap`. Nothing else.
- Patch: `/tmp/opencode/freight-direct.eMOTvO/five-arm.patch` (`diff -u` of `pilot.py` and `checkpoint.py` against the control kit, one file). `patch --fuzz=0 -p5` on scratch copies of the two control files reproduces both new files byte for byte. With `-p0` the absolute header paths point at the control kit, so do not use `-p0`.
- Wrapper source: `/tmp/opencode/freight-direct.eMOTvO/trace-wrap` (byte copy of the kit file, mode 0500).
- Line counts: `pilot.py` 146 (control 105), `checkpoint.py` 990 (control 942), `trace-wrap` 112.

## 2. Digests (SHA-256)

| File | Control kit | New kit |
|---|---|---|
| `pilot.py` | `fd7e8a12332fcf7aec82fb3dff5763270653cbb3609c087cc2f154560a381adc` | `56556573945d3100ceab34a118a2a15f566e5b885b8fd1c4ce628b9769dbc448` |
| `scripts/zb-trace/stock/checkpoint.py` | `a56492287b6747d155140de9c8498c2a3df5c04fb0fb04abb2dd43003a196811` | `da4dac308bbfbc4617c02ef85f38836c8304af5c05aaa4eb3a04e6363bc339c9` |
| `trace-wrap` (new, mode 0500) | none | `f4f3cf4886880e9caff709ef6853f1099720acf3c53a93055ab2a7ceedcc74a1` |
| `sha256sums` | `b8c4620cf08447507245dbff71f2023e9575347be7e0142bb25d60aa9a44ed01` | `8fd92cf37202615583baa89b50ac83854850318c47d8aa9f0933d40abf465306` |

`sha256sums` of the new kit: line 4 (`pilot.py`), line 42 (`checkpoint.py`) and one new line 192 (`./trace-wrap`, after `./strace`) change. The other 190 lines are the same. The file has 193 lines and ends with a newline.

Unchanged in the new kit, equal to the control kit and to the pins of the ticket:

| File | Digest |
|---|---|
| `runner` | `a14157174c2346239eabf0b7fb8758c51ff6ac3f70101d16a1343ba3c8ffcfbc` |
| `scripts/zb-trace/stock/run-pilot.py` | `8baf871adfe77e089e352b20242caa8a7e52f4484aacedb08a9cc33e9ec6a695` |
| `pair_cleanup.py` | `e41425d9646be9d4fd0199b24f02ddd20f478ec7811a6559e7461ec6885a070e` |
| `guest-point` | `9ebfa528c6f82467cd7e6d3e121005f53fe58d784e6aad83de899cc29f49659a` |
| `live-export` | `6ed5815c711c58af745a4bd02d9937af6e6c0636061cd40a2f3bab0ca304510e` |
| `strace` (kit tracer) | `d8debd7edd4ddbb4d1e7719f261c31865b1df31d9800872721cc845b759faccf` |
| `verify.py` | `c7c7eb0638cdf8d6caa1fb7977349e761513a0d5aec426529fdeb95420381bc9` |
| `scripts/zb-trace/stock/callback.py` | `18d4bb0062d5582b885fbdba57e6527625497ab4959f61d4aa1386e993593a8a` |
| `scripts/zb-trace/stock/probe_adapter.py` | `34d3c4ecaa107406c9d483e8868495c8fc537a19fcc1bed55450e5d9e802f253` |
| `scripts/zb-trace/stock/check_point.py` | `4dde05b2db680192ede90739451aa602c711c9d003a6fcdd4af3678ac7b38fca` |
| `scripts/zb-trace/stock/host_cut.py` | `d101720b21028afbc9169f20a7928dd7396710ca397db26d619a3716803c5e12` |
| `scripts/zb-trace/stock/host_sample.py` | `62a6cbb025839f95465c89646dc86fbbaada865f611676a51e25f0014e8e5d16` |
| `scripts/zb-trace/stock/live_boundary.py` | `7d15420924ca61f8e448427d5deb29572708adc907b3223e24b0f2ceea2bb025` |

Work-directory artifacts (`/tmp/opencode/freight-direct.eMOTvO`):

| File | Digest |
|---|---|
| `five-arm.patch` | `b7d451d754726b26742ae9e24e8d8cfc6ad685c6daf25e0ed53b690cafb34ba4` |
| `trace-wrap` (copy) | `f4f3cf4886880e9caff709ef6853f1099720acf3c53a93055ab2a7ceedcc74a1` |
| `five-arm-pilot.py` (copy) | `56556573945d3100ceab34a118a2a15f566e5b885b8fd1c4ce628b9769dbc448` |
| `five-arm-checkpoint.py` (copy) | `da4dac308bbfbc4617c02ef85f38836c8304af5c05aaa4eb3a04e6363bc339c9` |
| `FIVE-ARM-check.py` (focused checks) | `6a25ede1f8c287cb55ab1afef204c6efda5980758520e08820bb5edeb5df926b` |
| `FIVE-ARM-sh-probe.sh` (sh feasibility probe) | `7dadef48c4c55f306a9a57fe3a96210a7167a731072f125fe58a574f6945d7a0` |
| `FIVE-ARM-sh-probe.out` (its output) | `3699783863d763dd42aad36e586ece4d3e97a152be82f5d49ba28e0915582cd2` |
| `FIVE-ARM-acceptance.log` (output of the last run of every check) | `68ce49c7882a0443a2b6c44a6cc0e634b3936be1a19c091be0f3c7d82f4e6179` |
| `FIVE-ARM-subcount.py` (subtest counter) | `f359030f16ec963ce15421d06c6154e7d55f6608e6caac07a8beecdac9384be8` |

## 3. Frozen kits after the work

Control kit `/tmp/opencode/x2-off-kit.aiuGtx/kit`: `sha256sum --strict --quiet -c sha256sums` passes; `sha256sums` still `b8c4620c…ed01`. X1 kit `/tmp/opencode/x1-execute.yd81T2/kit`: `sha256sum --strict --quiet -c sha256sums` passes. No file of the control kit changed during the work (`find -newer` empty). No `__pycache__`, no `prepared/`, no `*.orig` and no `*.rej` in the new kit, the control kit or the X1 kit. The new kit contains only the four listed differences. No file below `/home/user/ntu/aries` or its worktrees changed after 19:00 today; the 12 untracked entries of that repository (`CLAUDE.md`, `docs/design/*`, `docs/research/*`, `kubernetes_notes/`) are from August to October 2026 and are not from this work.

## 4. What changed

### 4.1 `pilot.py`

- The mode line (line 14) admits the four new arms: `resident`, `stock-all`, `machinery`, `direct-execute-clean`. The default arm stays `direct-shadow`.
- New module-level block after `LIVE` (lines 26 to 48): `WRAPPER` (digest of `trace-wrap`), the table `FIVE` (arm to trace mode, policy, removal variable), `ARM = MODE; MODE, POLICY, REMOVE = FIVE.get(MODE, (MODE, None, None))`, and the guest measurement script `STARTUP`. `MODE` is the runner `--freight-live-trace` value from here on. For the three existing arms `MODE` does not change.
- New block after `r = dict(...)` (lines 63 to 68), only for the four new arms: the two variables are removed from the environment, then set when the arm needs them; `result.json` gets `arm` (the arm name), `policy` and `freight_env` (the two variables as the runner gets them; only the set ones).
- New `elif ARM == 'machinery':` branch in the staging `if` (lines 91 to 102): the same statements as the direct branch, with `kit/trace-wrap` uploaded to `/opt/aries-freight-direct/strace` (mode 500, digest `WRAPPER`) and `verify.py` (mode 400), the same `chown` statement, then the measurement call; `direct-staging.txt` gets the `ls -lan` output and one line `wrapper-startup {json}`.
- The `off` body, the `else` body (direct arms) and every other statement of the `try` block are textually the same as in the control kit (check 10). `'--freight-live-trace', MODE]` does not change.

Arm mapping as the kit applies it:

| Arm | Runner `--freight-live-trace` | `FREIGHT_POLICY` | `FREIGHT_REMOVE_CALL_DIR` | Staged at `/opt/aries-freight-direct/strace` |
|---|---|---|---|---|
| `resident` | `off` | `resident` | removed | nothing; `freight-live-pins.json` written |
| `stock-all` | `off` | `no-deadline` | removed | nothing; `freight-live-pins.json` written |
| `machinery` | `direct-execute` | `resident` | removed | `kit/trace-wrap` and `kit/verify.py` |
| `direct-execute` | `direct-execute` | not touched | not touched | `kit/strace` and `kit/verify.py` |
| `direct-execute-clean` | `direct-execute` | removed | `1` | `kit/strace` and `kit/verify.py` |

### 4.2 `checkpoint.py`

- `Pilot.consider`: reads `FREIGHT_POLICY`. `resident`: after the binding checks and the first-reply probe and host cut, a direct mode with a complete first reply runs `direct_boundary` exactly as the traced branch does; then the action is `live` with reason `resident_policy`. No pre-publish probe, no pause census. `no-deadline`: the elapsed-deadline veto (now line 353) does not apply. `FREIGHT_REMOVE_CALL_DIR=1` with a direct mode: after `direct_boundary`, `remove_call_dirs` runs. The `freight_boundary` event gets `call_dirs_removed` only when the variable is `1`.
- New `Pilot.remove_call_dirs` (lines 390 to 416): (a) the current call directory only when `syscalls_export` of the decision JSON has `bytes`; (b) every earlier bound call (from `freight_trace_bound` lifecycle events) whose first reply or passive completion in `events.jsonl` has an integer `exit_code >= 0`. Each removal is one `guest_exec(pilot, 'rm', '-rf', call_dir)` and one event `freight_call_dir_removed`. A directory with a recorded removal is not removed again.
- `__main__` (lines 967 to 972): the two variables are validated before `provider_lock` and `Pilot()`. Unknown values, and `FREIGHT_REMOVE_CALL_DIR=1` with a mode that is not a direct mode, give `p.error` (exit 2). With `FREIGHT_POLICY=resident`, the phases `checkpoint`, `restore`, `inspection`, `skip` and `prefix-audit` give `p.error` (exit 2) before `Pilot()` is constructed. `trace-probe`, `trace-before`, `consider` and `audit` continue.
- Every other function is byte-identical (check 10).

### 4.3 `trace-wrap`

Python 3, `#!/usr/bin/python3 -ISB` (isolated, no `site`, no bytecode). Same argv contract and the same refusals as the kit tracer (exit 125). It creates `CALL_DIR` (0700) and the empty files `diagnostics` and `syscalls` (0600), forks, and the child execs the tool with the same arguments, cwd, environment and standard streams (SIGPIPE back to its default, because Python ignores it). The parent reads the start ticks of both tasks (field 22 of `/proc/<pid>/stat`) and the boot id, forwards SIGTERM and SIGINT to the tool, waits, writes `receipt` (0600), and exits with the exit status of the tool or 128 plus the signal number.

Receipt of the wrapper (the receipt of the kit tracer has the same five lines):

```
F1A1 <nonce> <seq> <gen> <boot id>
fork <wrapper pid> <wrapper start ticks> <tool pid> <tool start ticks>
exec 0 0 0
terminal -1 0 0
drain 0 0 0 0 0 0 0
```

The kit `verify.py` refuses this receipt with `Invalid receipt or incomplete capture` (exit 1). D14 expects this refusal.

## 5. Exact diff (`five-arm.patch`)

```diff
--- /tmp/opencode/x2-off-kit.aiuGtx/kit/pilot.py	2026-12-01 13:15:27.119505259 +0000
+++ /tmp/opencode/x3-five-arm-kit.oblwix/kit/pilot.py	2026-12-01 19:46:01.313926247 +0000
@@ -3,7 +3,7 @@
 
 Runs as root inside the namespaces of the F1 scope (the way the earlier kits ran
 inside their service). Model: optimistic-real-freight-pair-v2/pilot.py.
-Usage: pilot.py KIT SCOPE RUN [off|direct-shadow|direct-execute]
+Usage: pilot.py KIT SCOPE RUN [off|direct-shadow|direct-execute|resident|stock-all|machinery|direct-execute-clean]
 """
 import ast, hashlib, json, os, pwd, subprocess as sp, sys, time
 from pathlib import Path as P
@@ -11,7 +11,7 @@
 
 os.umask(0o077)
 kit, scope, run = P(sys.argv[1]).resolve(), P(sys.argv[2]), sys.argv[3]
-MODE = sys.argv[4] if len(sys.argv) > 4 else 'direct-shadow'; assert MODE in ('off', 'direct-shadow', 'direct-execute')
+MODE = sys.argv[4] if len(sys.argv) > 4 else 'direct-shadow'; assert MODE in ('off', 'direct-shadow', 'direct-execute', 'resident', 'stock-all', 'machinery', 'direct-execute-clean')
 base = P('/local/zb-study3-stock'); src = base/'freight-dispatch-shift'
 snap = '01a22655-3ec1-79b1-bdff-6e8f54771b9b'
 ARTIFACT = 'c9b3af973c3ae78b1f16e9a84066676136d6c62a6d1206ee260cabded38f6363  /workspace/dispatch'
@@ -23,6 +23,29 @@
           'live-export': '6ed5815c711c58af745a4bd02d9937af6e6c0636061cd40a2f3bab0ca304510e'}
 DROOT = '/workload/rootfs/opt/aries-freight-direct'   # inside the container: /opt/aries-freight-direct
 LIVE = '/run/aries-freight-live'                        # the existing guest probes of the earlier kits
+WRAPPER = 'f4f3cf4886880e9caff709ef6853f1099720acf3c53a93055ab2a7ceedcc74a1'   # kit trace-wrap, staged as the tracer of arm machinery
+# Five-arm set: arm -> (runner --freight-live-trace, FREIGHT_POLICY, FREIGHT_REMOVE_CALL_DIR); None is unset.
+# The existing arms do not change: their name is the trace mode and the two variables are not touched.
+FIVE = {'resident': ('off', 'resident', None), 'stock-all': ('off', 'no-deadline', None),
+        'machinery': ('direct-execute', 'resident', None), 'direct-execute-clean': ('direct-execute', None, '1')}
+ARM = MODE; MODE, POLICY, REMOVE = FIVE.get(MODE, (MODE, None, None))
+# The wrapper's startup cost in the guest: 20 runs around a no-op tool, then 20 runs of the bare tool.
+STARTUP = r'''import json, shutil, statistics, subprocess, time
+root, tracer = '/opt/aries-freight-direct/startup-%d', '/opt/aries-freight-direct/strace'
+def elapsed(cmd):
+    begin = time.monotonic_ns()
+    done = subprocess.run(cmd, stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
+    return time.monotonic_ns() - begin, done.returncode
+def series(wrapped):
+    rows, codes = [], []
+    for n in range(20):
+        call = root % n
+        cmd = [tracer, '--freight-evidence', call, '0' * 64, '0', '0', '--', '/bin/true'] if wrapped else ['/bin/true']
+        ns, code = elapsed(cmd); rows.append(ns); codes.append(code)
+        if wrapped:
+            shutil.rmtree(call, ignore_errors=True)
+    return dict(ns=rows, exit_codes=codes, median_ns=statistics.median(rows))
+print(json.dumps(dict(wrapped=series(True), bare=series(False))))'''
 
 prep = kit/'prepared'; assert not prep.exists(); prep.mkdir(mode=0o700); out = prep/'out'
 cli = str(base/'cli-bundle/aenv'); env = dict(os.environ, XDG_CONFIG_HOME=str(scope/'xdg'))
@@ -37,6 +60,12 @@
 assert sha(src/'metadata.json') == META and sha(kit/'runner') == 'a14157174c2346239eabf0b7fb8758c51ff6ac3f70101d16a1343ba3c8ffcfbc'
 assert [sha(src/f) for f in ('trajectory', 'rollout')] == ['9608586b29c936f380fcf5fe0c794e9c3d50065b81ef3af58ad922414ff16cc5', '4d7eceddbb8536243ea37d17d60fb4feb0c69039f07cca1c608c97b157b82d84']
 r = dict(arm=MODE, mode=MODE, catalog_before=records(), started_ns=time.monotonic_ns(), scope=str(scope), run=run)
+if ARM in FIVE:
+    # The runner inherits the two variables. Unset is enforced, not assumed.
+    for name, value in (('FREIGHT_POLICY', POLICY), ('FREIGHT_REMOVE_CALL_DIR', REMOVE)):
+        os.environ.pop(name, None)
+        if value is not None: os.environ[name] = value
+    r.update(arm=ARM, policy=POLICY, freight_env={n: os.environ[n] for n in ('FREIGHT_POLICY', 'FREIGHT_REMOVE_CALL_DIR') if n in os.environ})
 def dump():
     tmp = prep/'result.tmp'; tmp.write_text(json.dumps(r, indent=2)); tmp.replace(prep/'result.json')
 dump(); vm = None; issued = False; stage = 'initial-start'; failed = False
@@ -59,6 +88,18 @@
     if MODE == 'off':
         # run-pilot.py copies this document for every non-direct mode, and off never reads it (the only reader is live_boundary.py:208, inside identity(), which only Pilot.audit calls, in the optimistic modes).
         (prep/'freight-live-pins.json').write_text(json.dumps({'live-export': POINTS['live-export'], 'strace': TRACER}))
+    elif ARM == 'machinery':
+        # The pass-through wrapper takes the tracer path; verify.py is the kit file. No ptrace runs in this arm.
+        call('exec', vm, 'sh', '-ec', f'test -d /workload/rootfs/opt && test ! -e {DROOT} && mkdir -m 700 {DROOT}')
+        for name, mode, h, source in (('strace', '500', WRAPPER, 'trace-wrap'), ('verify.py', '400', VERIFIER, 'verify.py')):
+            call('upload', vm, kit/source, DROOT + '/' + name); call('exec', vm, 'chmod', mode, DROOT + '/' + name)
+            assert call('exec', vm, 'sha256sum', DROOT + '/' + name).decode().split()[0] == h
+        # C1b pattern: owner equal to the workload UID, so the tracer can create call directories.
+        staged = call('exec', vm, 'runc', 'exec', '--user', '0:0', 'zb-workload', 'sh', '-ec',
+                      f'[ "$(id -u)" = 0 ] && [ ! -L /opt/aries-freight-direct ] && chown 0:0 /opt/aries-freight-direct /opt/aries-freight-direct/strace /opt/aries-freight-direct/verify.py && chmod 700 /opt/aries-freight-direct && ls -lan /opt/aries-freight-direct && test -w /opt/aries-freight-direct')
+        # D14: the wrapper's startup cost, measured in the guest as the same user that runs the tracer.
+        measured = call('exec', vm, 'runc', 'exec', 'zb-workload', '/usr/bin/python3', '-I', '-B', '-c', STARTUP)
+        (prep/'direct-staging.txt').write_bytes(staged + b'wrapper-startup ' + measured); r['direct_staged_ns'] = time.monotonic_ns(); dump()
     else:
         call('exec', vm, 'sh', '-ec', f'test -d /workload/rootfs/opt && test ! -e {DROOT} && mkdir -m 700 {DROOT}')
         for name, mode, h in (('strace', '500', TRACER), ('verify.py', '400', VERIFIER)):
--- /tmp/opencode/x2-off-kit.aiuGtx/kit/scripts/zb-trace/stock/checkpoint.py	2026-12-01 11:37:28.772188951 +0000
+++ /tmp/opencode/x3-five-arm-kit.oblwix/kit/scripts/zb-trace/stock/checkpoint.py	2026-12-01 19:28:34.746909691 +0000
@@ -290,6 +290,7 @@
     def consider(self, *, sentinel=None):
         a = self.a
         live_trace = getattr(a, 'freight_live_trace', None)
+        policy = os.environ.get('FREIGHT_POLICY')  # five-arm set: 'resident' or 'no-deadline'; unset changes nothing
         optimistic = live_trace in OPTIMISTIC_MODES
         traced = live_trace == 'on' or optimistic
         start = now()
@@ -299,6 +300,7 @@
         action, current, reason = 'live', None, a.progress
         trace_status = 'off' if live_trace == 'off' else None
         trace = {}
+        removed = None  # FREIGHT_REMOVE_CALL_DIR=1: the guest call directories deleted after this decision
         ok = False
         try:
             rows = [json.loads(line) for line in (a.output/'events.jsonl').read_text().splitlines()]
@@ -310,7 +312,17 @@
             if live_trace:
                 self.live_probe('first-reply')
                 self.host_cut('first-reply')
-            if a.progress == 'eligible' or (traced and a.progress == 'no_following_work'):
+            if policy == 'resident':
+                # The observation work before any transition, then live: no pre-publish probe, no pause census.
+                if live_trace in DIRECT_MODES and replies[-1]['exit_code'] >= 0:
+                    from live_boundary import direct_boundary
+                    dispatch, = [r for r in rows if r['event'] == 'tool_dispatch' and r['sequence'] == sequence]
+                    trace = direct_boundary(self, bind, dispatch, replies[-1], carried=a.carried_trace)
+                    trace_status = trace['status']
+                    if os.environ.get('FREIGHT_REMOVE_CALL_DIR') == '1':
+                        removed = self.remove_call_dirs(rows, sequence, trace)
+                reason = 'resident_policy'
+            elif a.progress == 'eligible' or (traced and a.progress == 'no_following_work'):
                 if (a.proposed not in ('checkpoint', 'skip') or
                         a.proposed == 'skip' and (not nominated or a.freight_disposable_arm != 'release-pin-unsafe')) and a.progress == 'eligible':
                     raise ValueError('invalid Freight boundary action')
@@ -329,6 +341,8 @@
                             trace = boundary(self, bind, dispatch, replies[-1], carried=a.carried_trace,
                                              optimistic=optimistic, sentinel=sentinel)
                         trace_status = trace['status']
+                        if live_trace in DIRECT_MODES and os.environ.get('FREIGHT_REMOVE_CALL_DIR') == '1':
+                            removed = self.remove_call_dirs(rows, sequence, trace)
                         current = self.census()
                         allowed = progress_allows_pause(current, expected)
                     if live_trace and allowed and a.progress == 'eligible':
@@ -336,7 +350,7 @@
                         if os.environ.get('FREIGHT_LIVE_PROBE'):
                             current = self.census()
                             allowed = progress_allows_pause(current, expected)
-                    if live_trace and live_trace not in DIRECT_MODES and a.next_request_ns and now() >= a.next_request_ns:
+                    if live_trace and live_trace not in DIRECT_MODES and a.next_request_ns and now() >= a.next_request_ns and policy != 'no-deadline':
                         reason = 'next_request_already_due'
                     elif allowed and a.progress == 'eligible':
                         action = a.proposed
@@ -370,8 +384,36 @@
                         trace_status=trace_status if trace_status or not traced else 'not_acquired',
                         **(dict(mode=live_trace, next_request_ns=a.next_request_ns, trace_nonce=trace.get('nonce'))
                            if optimistic else {}),
+                        **(dict(call_dirs_removed=removed) if removed is not None else {}),
                        begin_ns=start, source_sandbox_id=a.sandbox, parent_snapshot_id=a.snapshot)
 
+    def remove_call_dirs(self, rows, sequence, trace):
+        """FREIGHT_REMOVE_CALL_DIR=1: after the decision, delete the guest call directories that are complete. The host copies stay."""
+        from live_boundary import DIRECT_CALL, guest_exec
+        a = self.a
+        row = json.loads((a.output/f'freight-direct-{sequence}-{trace["nonce"]}.json').read_bytes())
+        # (a) The current call, only when its syscalls file reached the host.
+        targets = {sequence: row['call_dir']} if 'bytes' in row.get('syscalls_export', {}) else {}
+        # (b) An earlier bound call with a recorded normal completion: the first reply or the passive completion.
+        life = [json.loads(line) for line in self.events.read_text().splitlines()]
+        for r in life:
+            if r['event'] != 'freight_trace_bound':
+                continue
+            earlier = FREIGHT_STEPS.index(r['step']) + 1
+            if earlier < sequence and any(x['event'] in ('tool_reply', 'passive_process_completion')
+                                          and x.get('sequence') == earlier and type(x.get('exit_code')) is int
+                                          and x['exit_code'] >= 0 for x in rows):
+                targets.setdefault(earlier, DIRECT_CALL.format(sequence=earlier, nonce=r['nonce']))
+        done = {r['call_dir'] for r in life if r['event'] == 'freight_call_dir_removed'}
+        deleted = []
+        for call, call_dir in sorted(targets.items()):
+            if call_dir not in done:
+                if guest_exec(self, 'rm', '-rf', call_dir).returncode != 0:
+                    raise ValueError('guest call directory was not removed')
+                self.event('freight_call_dir_removed', sequence=call, call_dir=call_dir)
+                deleted.append(call_dir)
+        return deleted
+
     def live_probe(self, phase):
         if self.a.freight_live_trace and os.environ.get('FREIGHT_LIVE_PROBE'):
             if os.environ.get('POINT_BINDINGS'):
@@ -922,6 +964,12 @@
             or not re.fullmatch(r'[0-9a-f]{64}', a.trace_argv_sha256 or '')
             or a.freight_live_trace in DIRECT_MODES and not re.fullmatch(r'/[a-zA-Z0-9_./+-]+', a.trace_tool or '')):
         p.error('invalid current trace call binding')
+    # Five-arm set: FREIGHT_POLICY selects the helper policy; FREIGHT_REMOVE_CALL_DIR is for the direct modes only.
+    policy, remove = os.environ.get('FREIGHT_POLICY') or None, os.environ.get('FREIGHT_REMOVE_CALL_DIR') or None
+    if policy not in (None, 'resident', 'no-deadline') or remove not in (None, '1') or remove and a.freight_live_trace not in DIRECT_MODES:
+        p.error('invalid FREIGHT_POLICY or FREIGHT_REMOVE_CALL_DIR for this mode')
+    if policy == 'resident' and a.phase not in ('trace-probe', 'trace-before', 'consider', 'audit'):
+        p.error('the resident policy refuses a mutating phase')  # before Pilot(): no file, guest or provider access
     with provider_lock(a):
         pilot = Pilot(a)
         action = {'checkpoint': pilot.checkpoint, 'restore': pilot.restore, 'inspection': pilot.restore,
```

## 6. Checks and results

All Python runs used `python3 -B`. Every check ran on scratch copies under `/tmp/opencode/x3-*`; the copies are now removed. The complete output of the last run is `FIVE-ARM-acceptance.log` in the work directory. `pilot.py` never ran inside the control, X2, X1 or new kit directories. The two variables were unset unless a check says differently.

| # | Check | Result |
|---|---|---|
| 1 | `sha256sum --strict --quiet -c sha256sums` in the new kit | PASS |
| 2 | `diff -rq` control kit against new kit | PASS: only `pilot.py`, `checkpoint.py`, `sha256sums` differ; only in new: `trace-wrap` |
| 3 | Digests of `runner`, `run-pilot.py`, `pair_cleanup.py`, probes (`guest-point`, `live-export`, `callback.py`, `probe_adapter.py`, `check_point.py`, `host_cut.py`, `host_sample.py`), `strace`, `verify.py`, `live_boundary.py` | PASS: equal to the control kit |
| 4 | `python3 -B -m unittest -v test_checkpoint test_freight_release` | PASS: 12 tests |
| 5 | `/tmp/opencode/x2-no-deadline.OzisCX/check_x2.py -v` with `PYTHONPATH` to the scratch copy | PASS: 1 test, 20 subtests entered, 0 failures, 0 errors |
| 6 | `X2-untraced-control-off-policy-check.py -v` | PASS: 1 test, 6 subtests entered, 0 failures, 0 errors |
| 7 | `FIVE-ARM-check.py -v`: item 1, `FREIGHT_POLICY=resident` with `off` | PASS: `consider` returns `live` with `resident_policy` for 18 combinations (before, at, no deadline; three progress states; with and without the probe environment); `live_probe` got `first-reply` only, `host_cut` got `first-reply` only, `probe_adapter.measured` and `host_cut.edge` got `first-reply`; `census` and the two boundary functions were not called. The five mutating phases give exit 2 with `the resident policy refuses a mutating phase` and no `FileNotFoundError`, for `off` and for `direct-execute` (8 cases); with a service directory that does not exist, so no file, guest or provider access was possible. The allowed phases `audit`, `trace-probe`, `consider`, `trace-before` pass the guard and stop at the first file read of `Pilot()` (5 cases). `audit()` returns `{}`, makes no API call with `off` and one `GET /sandboxes/vm` with `direct-execute`, writes no publication event, and `freight_oracle_ready` names the live VM. |
| 8 | Item 2, `FREIGHT_POLICY=resident` with `direct-execute` | PASS: the real `trace_before` then `consider` with `live_boundary.guest_exec` mocked: `cat <call_dir>/syscalls` and `/usr/bin/python3 -B /opt/aries-freight-direct/verify.py …` run exactly as in `direct_boundary`; the four files `freight-trace-before-4.json`, `freight-trace-boundary-4.json`, `freight-direct-1-<nonce>.json` and `.syscalls` exist; events `freight_trace_bound`, `freight_trace_decision`, `freight_boundary`; the receipt has `action live`, `reason resident_policy`, `mode direct-execute`, `trace_nonce`, `trace_status trace_unknown`. A running first reply (exit code below 0) skips the boundary; `trace_status` is `not_acquired`. |
| 9 | Item 3, `FREIGHT_POLICY=no-deadline` with `off` | PASS: at and after `next_request_ns` the action is `checkpoint` with `stock_checkpoint` (6 cases); with the variable unset the same boundaries are `live` with `next_request_already_due`; before the deadline both give `checkpoint`; the probes are `first-reply` and `pre-publish` in all cases; `next_request_ns` stays on the arguments of the helper. |
| 10 | Item 4, `FREIGHT_REMOVE_CALL_DIR=1` | PASS: 10 cases plus one failure case (section 4.2 gives the rules). With the variable unset, `Pilot.remove_call_dirs` is not called, `guest_exec` is not called and the receipt has no `call_dirs_removed`. |
| 11 | Item 5, wrapper | PASS: arguments, environment, cwd, stdin, stdout and stderr pass through; exit 23; the three files exist with 0700 and 0600 under three umasks; the receipt equals the expected bytes with the real pids, start ticks and boot id; `verify.py` refuses it; the tool killed with SIGKILL gives 137; TERM and INT sent to the wrapper give 143 and 130; a tool that handles TERM or INT ends with its own status 3 or 4 and the wrapper waits for it; 12 bad argv forms, an existing directory and three closed standard descriptors give exit 125 with no file; an exec failure goes to `diagnostics` and the wrapper exits 1; SIGPIPE has its default disposition in the tool. |
| 12 | Item 6, arm mapping | PASS: each arm of the table gives the trace flag, the two variables, the staged tracer and the `result.json` keys (section 4.1). The three existing arms give the same recorded path as the control kit: every CLI call with its result, the `sha256sum` call, the runner argv and environment, the `prepared/` tree, `direct-staging.txt` and `result.json` without the time keys (6 cases, also with stray values of the two variables in the environment). `direct-execute-clean` makes exactly the calls of `direct-execute`. `machinery` uploads `trace-wrap` to the tracer path, makes the same `chown` call and one measurement call `runc exec zb-workload /usr/bin/python3 -I -B -c STARTUP`. |
| 13 | Item 6, `direct-execute` statements identical | PASS: the `off` body and the `else` body (direct arms) have the same `ast.dump` and the same source text as the control kit; every other statement of the `try` block has the same source text; at module level the control statements are all present, unchanged and in order; the line diff is two replaced lines (6 and 14) and three inserted blocks; `checkpoint.py`: only `Pilot.consider` and `__main__` changed, `Pilot.remove_call_dirs` is new, the other 10 module functions, the other 19 `Pilot` methods and the 29 module statements are identical, 8 hunks with `diff -U0`. |
| 14 | `STARTUP` script of `pilot.py` on this host (paths replaced) | PASS: JSON with `wrapped` and `bare`, 20 values each, all exit codes 0, medians correct, call directories removed |
| 15 | Scratch pilot runs | PASS: `resident`, `stock-all`, `machinery`, `direct-execute`, `direct-execute-clean` pass the mode line (no `AssertionError`), `prepared/` exists (mode 0700), then `FileNotFoundError` for `/local/zb-study3-stock/cli-bundle/aenv` at line 53 (`call`); `off`, `direct-shadow` and no argument (default `direct-shadow`) the same; `bogus` and `Resident`: `AssertionError` at line 14, no `prepared/`; the control kit copy rejects `resident` at line 14 |
| 16 | Negative controls (section 7) | PASS: 17 mutations of scratch copies, each one detected |

Totals of `FIVE-ARM-check.py`: 23 tests, 93 subtests entered, 0 failures, 0 errors; four runs gave the same result. No `ResourceWarning`.

## 7. Negative controls

Each row: a scratch copy of the new kit with one change, then the named checks. Every row failed as intended. The unmodified kit passes the same checks.

| Change | Checks | Result |
|---|---|---|
| `consider`: `if policy == 'resident':` changed to `'never'` | item 1, item 2 | FAILED (20) |
| `consider`: resident boundary condition made false | item 2 | FAILED (1) |
| Line 353: `and policy != 'no-deadline'` removed | item 3 | FAILED (2) |
| Removal call made unconditional in the traced branch | item 4 | FAILED (3) |
| `remove_call_dirs`: export check removed | item 4 | FAILED (1) |
| `remove_call_dirs`: exit code check removed (a running call is deleted) | item 4 | FAILED (1) |
| `__main__`: resident phase guard disabled | item 1 | FAILED (8) |
| `__main__`: value validation disabled | item 3 | FAILED (5) |
| `pilot.py`: machinery trace mode `off` | item 6 | FAILED (1) |
| `pilot.py`: direct branch stages the wrapper digest | item 6 | FAILED (5, 3 errors) |
| `pilot.py`: clean arm loses `FREIGHT_REMOVE_CALL_DIR` | item 6 | FAILED (1) |
| `trace-wrap`: last drain field 1 | item 5 | FAILED (1) |
| `trace-wrap`: `os.kill(pid, signum)` removed | item 5 | FAILED (4) |
| `trace-wrap`: SIGTERM handler removed | item 5 | FAILED (2) |
| `trace-wrap`: `waitpid` with `WNOHANG` | item 5 | FAILED (2) |
| `trace-wrap`: SIGPIPE left ignored | item 5 | FAILED (1) |
| `trace-wrap`: existing call directory accepted | item 5 | FAILED (1) |

## 8. Wrapper startup measurement

Method in the guest (arm `machinery` only, during staging, before the 30 s wait and the replay):

1. `pilot.py` runs `runc exec zb-workload /usr/bin/python3 -I -B -c STARTUP` through the stock CLI, as the default user of the container. This is the user that runs the tracer in the replay.
2. The script runs 20 times `/opt/aries-freight-direct/strace --freight-evidence /opt/aries-freight-direct/startup-<n> 000…000 0 0 -- /bin/true`, then 20 times `/bin/true` alone. Each time is `time.monotonic_ns()` around `subprocess.run` with the three standard streams on `/dev/null`. Each call directory is removed after its run.
3. The script prints one JSON document: for each series the 20 values in ns, the 20 exit codes and the median. `pilot.py` writes it as the line `wrapper-startup {json}` after the `ls -lan` output in `direct-staging.txt`.
4. The startup cost of the wrapper for the table is the median of `wrapped` minus the median of `bare`.

Values on the development host (arm64, Python 3.12.3, load average 0.8 to 1.6), not the guest: five runs of the same script gave `wrapped` medians 18.10, 15.17, 14.01, 15.28 and 15.52 ms (median 15.28 ms) and `bare` medians 0.62, 0.40, 0.41, 0.42 and 0.37 ms (median 0.41 ms). Difference 14.87 ms per call, about 0.22 s for 15 calls. Microbenchmarks on the same host: `python3 -ISB -c pass` 6.76 ms, with `import signal` 10.72 ms, `/bin/true` 0.37 ms, the wrapper around `/bin/true` 10.61 ms. The guest values come from the native run.

## 9. Did not match the ticket

1. **The wrapper is Python, not POSIX sh.** The ticket prefers `sh` and permits Python when `sh` cannot meet the contract. `sh` cannot: `FIVE-ARM-sh-probe.out` shows, for dash, bash and busybox ash, that a background child (necessary for the pid of the tool and for signal forwarding) gets an empty stdin in dash and busybox ash, also with `<&0`; that INT and QUIT stay ignored in that child in dash and busybox ash, also after `trap - INT QUIT`; that `set -m` fails without a terminal in dash and busybox ash and gives the tool its own process group in bash; and that dash and bash run a trap only when a foreground tool ends, while `sh` has no pid of a foreground tool (`$!` is empty). The guest has bash (the oracle uses `bash -lc`), but the three behaviors above are not POSIX and the guest `sh` is unknown. The cost is the interpreter start (section 8).
2. **Receipt lines.** "An empty drain line" is `drain 0 0 0 0 0 0 0`: the drain line of the kit tracer with drained 0, signal 0, valid 0, 0 bytes, 0 diagnostic bytes, no loss. The `exec` line is `exec 0 0 0` and the `terminal` line is `terminal -1 0 0`: the values of the kit tracer when it has no exec witness and no terminal witness. The wrapper records no syscall, so it has neither. The receipt does not contain the exit status of the tool. The verifier refuses the receipt, as D14 expects.
3. **Signal behavior.** The wrapper does what the ticket says: it forwards TERM and INT and keeps waiting. The kit tracer does something else: with `-I 2` it catches INT and TERM, sends the signal to the tracee, and ends. The tool of the wrapper gets SIGPIPE at its default (Python ignores SIGPIPE; the child sets the default before `exec`). The tracee of the kit tracer inherits SIG_IGN for SIGTTIN and SIGTTOU from strace; the tool of the wrapper keeps the dispositions of `runc exec`. `runc exec` has no terminal, so no effect is expected.
4. **Refusals of the wrapper.** The wrapper also refuses what the kit tracer refuses, with the exit status 125 of the tracer: a setuid or setgid start, a bad nonce, sequence or generation, a tool path that is not absolute, an existing call directory, a closed standard descriptor. An `exec` failure of the tool goes to `diagnostics` and the wrapper exits 1 (the tracer also exits 1).
5. **Measurement additions.** The guest measurement also runs `/bin/true` 20 times alone (a baseline for the subtraction) and records each exit code. The ticket asks for 20 runs of a no-op tool only. The measurement uses `/bin/true` and `/usr/bin/python3`, two paths that the kit does not use elsewhere in the container.
6. **Where a deletion is recorded.** Each deletion is in the `freight_boundary` event of `consider` (`call_dirs_removed`, a list) and in one event `freight_call_dir_removed`. The file `freight-trace-boundary-<step>.json` (the trace decision) is not rewritten, because `live_boundary.py` stays byte-identical. `call_dirs_removed` is also `[]` when the variable is `1` and nothing was deleted.
7. **Which earlier calls rule (b) covers.** Earlier calls come from all `freight_trace_bound` lifecycle events, not only from earlier trace decisions. So a call that was running at its boundary, or whose boundary found a busy guest, is also deleted at a later boundary when its completion is recorded. A directory with a recorded removal is not removed again: one `rm` for each directory, not one for each earlier boundary.
8. **A failed removal stops the boundary.** When `rm -rf` returns a status other than 0, `consider` raises `guest call directory was not removed`; the receipt has `action stop`, `reason unverified_guard`, and the runner stops the replay. The ticket does not say what a failed removal does. The alternative is to record the failure and continue.
9. **Resident with a running first reply.** With a direct mode and a first reply that has an exit code below 0, `consider` does not run the boundary (the tracer still runs), as in the control kit. The reason is `resident_policy`, not `first_reply_running`. With a complete first reply, the boundary runs without the pause census, also when the guest is busy (the ticket: "no pause census").
10. **How a mutating phase is refused.** `argparse` `p.error`: exit status 2 and one line on stderr. The old resident helper raised `ValueError` and exited 1. The refusal is before `provider_lock` and `Pilot()`, so no file of the service is read and no guest or provider call is possible.
11. **Value validation (addition).** `__main__` refuses an unknown value of `FREIGHT_POLICY`, any value of `FREIGHT_REMOVE_CALL_DIR` other than `1`, and `FREIGHT_REMOVE_CALL_DIR=1` with a mode that is not a direct mode (exit 2). An empty value is unset. The ticket does not ask for this. The reason: a misspelled policy would run the arm as stock without a sign.
12. **Stray values in the environment of the operator.** For the three existing arms the new kit passes the two variables to the runner as the control kit does, even when they are set. For the four new arms `pilot.py` removes them, then sets the ones the arm needs, so "Unset" in the table is enforced. `result.json` of the existing arms has no new key.
13. **Scope of `no-deadline`.** Only the veto at the old line 339 (now 353) is off. `optimistic_transition` is byte-identical, so a traced mode that is not a direct mode keeps the veto at the transition. The table uses `no-deadline` with `off` only, and `off` has no transition of its own.
14. **The audit checks of the old resident helper are not in the kit.** `audit()` is byte-identical (ticket item 3). Under `resident` the stock read-only audit runs: with `off` it reads events only; with a direct mode it does one `GET` of the sandbox, one census, and writes `freight_oracle_ready`. The old helper also verified the reply joins, the 61 waits, the seed catalog digest and the live VMM identity. The ticket says only "read-only, zero publications". The tester and the reviewer decide if the old checks are necessary.
15. **The `if` statement of the staging gained one `elif` clause.** The `off` body, the direct `else` body and every other statement of the `try` block are textually identical to the control kit. The `if` statement as a whole is not identical, because the `machinery` branch is its `elif`.
16. **Line of the stop in the scratch pilot runs.** The traceback ends at line 53 (inside `call`); the earlier handoff named line 34, the line that calls `ls()`.
17. **Subtest counts.** `check_x2.py -v` and the off-policy check print one test line each. The 20 and the 6 subtests were counted with a `TextTestResult` subclass (`FIVE-ARM-subcount.py` in the work directory), not with `-v` alone.
18. **The startup values in section 8** are from the development host, not from the guest.

## 10. Not verified here

- No native run. The guest was not reached: the version of `/usr/bin/python3` (3.4 or later for `-I`), the presence of `/bin/true`, the default user of the container and the behavior of the frozen runner with the wrapper are open.
- The phase contract of the frozen runner (`trace-probe`, `trace-before`, `consider`, `audit`; `inspection` only when a checkpoint is pending; `final-sandbox-id` written after `audit`) comes from the I2-lite source (`freight_lifecycle.go`, `lifecycle.go`, `main.go` in `.cache/check-direct`) and from the handoff of the old resident helper. The runner `a1415717…` was not executed.
- Under `resident`, the receipt `freight_boundary` keeps `nominated: true` at call 2 with `off` (the retrospective schedule label of the control kit). The action stays `live`.

## 11. Repeat the local checks

```sh
new=/tmp/opencode/x3-five-arm-kit.oblwix/kit
ctl=/tmp/opencode/x2-off-kit.aiuGtx/kit
work=/tmp/opencode/freight-direct.eMOTvO
c=$(mktemp -d /tmp/opencode/x3-check.XXXXXX); cp -a "$new" "$c/new"; cp -a "$ctl" "$c/ctl"
s=$(mktemp -d /tmp/opencode/x3-pilot.XXXXXX); cp -a "$new" "$s/kit"; mkdir -p "$s/scope"

(cd "$new" && sha256sum --strict --quiet -c sha256sums)
diff -rq "$ctl" "$new"
(cd "$c/new/scripts/zb-trace/stock" && python3 -B -m unittest -v test_checkpoint test_freight_release)
PYTHONPATH="$c/new/scripts/zb-trace/stock" python3 -B /tmp/opencode/x2-no-deadline.OzisCX/check_x2.py -v
PYTHONPATH="$c/new/scripts/zb-trace/stock" python3 -B "$work/X2-untraced-control-off-policy-check.py" -v
FIVE_ARM_KIT="$c/new" FIVE_ARM_CONTROL="$c/ctl" PYTHONPATH="$c/new/scripts/zb-trace/stock" python3 -B "$work/FIVE-ARM-check.py" -v
for arm in resident stock-all machinery direct-execute direct-execute-clean bogus; do rm -rf "$s/kit/prepared"; (cd "$s/kit" && python3 -B pilot.py "$s/kit" "$s/scope" r1 "$arm"); ls -d "$s/kit/prepared"; done
sh "$work/FIVE-ARM-sh-probe.sh"
# the patch reproduces the two files:
mkdir -p "$c/p/scripts/zb-trace/stock"; cp "$ctl/pilot.py" "$c/p/"; cp "$ctl/scripts/zb-trace/stock/checkpoint.py" "$c/p/scripts/zb-trace/stock/"
(cd "$c/p" && patch --fuzz=0 -p5 < "$work/five-arm.patch" && cmp pilot.py "$new/pilot.py" && cmp scripts/zb-trace/stock/checkpoint.py "$new/scripts/zb-trace/stock/checkpoint.py")
```

The local checks do not qualify a native run. The native five-arm set waits for the tester and reviewer decisions and for lead approval.

## 12. Lead follow-up: version 2 of the kit

Three lead decisions on section 9. Two changes in `checkpoint.py` of the same kit `/tmp/opencode/x3-five-arm-kit.oblwix/kit`. `pilot.py` and `trace-wrap` did not change. The full acceptance set ran again on scratch copies only. The complete output is `FIVE-ARM-acceptance-2.log` in the work directory. The version-1 files are in `FIVE-ARM-v1/`.

### 12.1 Decisions and changes

1. **Deviation 8, failed removal.** `Pilot.remove_call_dirs` does not raise. A non-zero status of `rm -rf` gives one event `freight_call_dir_remove_failed` with `sequence` (the call), `call_dir` (the directory) and `status` (the exit status of `rm`), also `step`, `phase` and `time_ns` as every event has. The loop then continues with the next directory. The boundary keeps the action and the reason that the decision already has. The directory is not in `call_dirs_removed` and is not recorded as removed, so a later boundary tries it again under rule (b) when its call is complete. A removal failure is a recorded gap of arm 5; the operator reads it from `lifecycle.jsonl` after the run.
2. **Deviation 9, running first reply under `resident` with a direct mode.** `consider` gives reason `first_reply_running` when the first reply has an exit code below 0. The action stays `live`; the boundary does not run; `trace_status` is `not_acquired`. With a complete first reply the reason stays `resident_policy`. With `off` (no tracer) the reason stays `resident_policy` for every first reply: the decision names the direct mode only (note 12.5.2).
3. **Deviation 14 accepted as is.** `audit()` is byte-identical. The integrity checks of the old resident helper (reply joins, 61 waits, seed catalog digest, live VM identity) are done by the operator after the run, from the receipts.

Everything else is as in sections 1 to 11.

### 12.2 Changed digests (SHA-256)

| File | Version 1 (sections 1 to 11) | Version 2 (now) |
|---|---|---|
| `scripts/zb-trace/stock/checkpoint.py` | `da4dac308bbfbc4617c02ef85f38836c8304af5c05aaa4eb3a04e6363bc339c9` | `e59eadc3fad47fdb75005fcb994d943b2f10aa474d51887195c6caa02ce3b0a7` |
| `sha256sums` | `8fd92cf37202615583baa89b50ac83854850318c47d8aa9f0933d40abf465306` | `dcd86a2240185754e236a18bb5457bd3c9e93eb6f00bad4b8e95672850687168` |
| `five-arm.patch` (work directory) | `b7d451d754726b26742ae9e24e8d8cfc6ad685c6daf25e0ed53b690cafb34ba4` | `a62b49417dfe6217c2519d1d5ef58edd14144e3b26bce388a0f7d61ba867830d` |
| `five-arm-checkpoint.py` (work copy) | `da4dac30…339c9` | `e59eadc3…3b0a7` |
| `FIVE-ARM-check.py` | `6a25ede1f8c287cb55ab1afef204c6efda5980758520e08820bb5edeb5df926b` | `356e47a50bd05ccceac2067303583068430e846fae587c64b85000123ff9b9bd` |

Not changed from section 2: `pilot.py` `56556573…`, `trace-wrap` `f4f3cf48…`, `five-arm-pilot.py` and `trace-wrap` copies, `runner`, `run-pilot.py`, `pair_cleanup.py`, the probes, `strace`, `verify.py`, `live_boundary.py`. In `sha256sums` only line 42 (`checkpoint.py`) changed again. `checkpoint.py` has 995 lines (version 1: 990). `patch --fuzz=0 -p5` of `five-arm.patch` on scratch copies of the two control files reproduces both files byte for byte.

New files in the work directory:

| File | Digest |
|---|---|
| `FIVE-ARM-acceptance-2.log` (output of the version-2 run of every check) | `e79915067695ee3688dc6ed15ed7cb152a9f2fea0169a3ef4cd91d63399c35c7` |
| `FIVE-ARM-v1-to-v2.diff` (the diff of 12.3) | `1954bce740303918e63384ec55d4a4b9bf5e1428366a43b7618d20b735e48aa4` |
| `FIVE-ARM-v1/checkpoint.py` | `da4dac308bbfbc4617c02ef85f38836c8304af5c05aaa4eb3a04e6363bc339c9` |
| `FIVE-ARM-v1/five-arm.patch` | `b7d451d754726b26742ae9e24e8d8cfc6ad685c6daf25e0ed53b690cafb34ba4` |
| `FIVE-ARM-v1/FIVE-ARM-check.py` | `6a25ede1f8c287cb55ab1afef204c6efda5980758520e08820bb5edeb5df926b` |
| `FIVE-ARM-v1/FIVE-ARM-developer-handoff.md` (handoff before section 12) | `6e2c933e5c0293012fadadcaef6008c1e109c9799155a1f6cf20a27ed4a95b00` |

`FIVE-ARM-v1/pilot.py` and `FIVE-ARM-v1/trace-wrap` are the unchanged files. `FIVE-ARM-acceptance.log` (section 6) stays as the output of version 1.

### 12.3 Diff of the change (`checkpoint.py`, version 1 to version 2)

```diff
--- /tmp/opencode/freight-direct.eMOTvO/FIVE-ARM-v1/checkpoint.py	2026-12-01 19:55:44.801379656 +0000
+++ /tmp/opencode/x3-five-arm-kit.oblwix/kit/scripts/zb-trace/stock/checkpoint.py	2026-12-01 19:55:33.809335158 +0000
@@ -314,6 +314,8 @@
                 self.host_cut('first-reply')
             if policy == 'resident':
                 # The observation work before any transition, then live: no pre-publish probe, no pause census.
+                # A tracer that still runs keeps the reason of the control kit, so reports can tell the two apart.
+                reason = 'first_reply_running' if live_trace in DIRECT_MODES and replies[-1]['exit_code'] < 0 else 'resident_policy'
                 if live_trace in DIRECT_MODES and replies[-1]['exit_code'] >= 0:
                     from live_boundary import direct_boundary
                     dispatch, = [r for r in rows if r['event'] == 'tool_dispatch' and r['sequence'] == sequence]
@@ -321,7 +323,6 @@
                     trace_status = trace['status']
                     if os.environ.get('FREIGHT_REMOVE_CALL_DIR') == '1':
                         removed = self.remove_call_dirs(rows, sequence, trace)
-                reason = 'resident_policy'
             elif a.progress == 'eligible' or (traced and a.progress == 'no_following_work'):
                 if (a.proposed not in ('checkpoint', 'skip') or
                         a.proposed == 'skip' and (not nominated or a.freight_disposable_arm != 'release-pin-unsafe')) and a.progress == 'eligible':
@@ -388,7 +389,8 @@
                        begin_ns=start, source_sandbox_id=a.sandbox, parent_snapshot_id=a.snapshot)
 
     def remove_call_dirs(self, rows, sequence, trace):
-        """FREIGHT_REMOVE_CALL_DIR=1: after the decision, delete the guest call directories that are complete. The host copies stay."""
+        """FREIGHT_REMOVE_CALL_DIR=1: after the decision, delete the guest call directories that are complete. The host copies stay.
+        A failed removal is an event; the decision of the boundary does not change."""
         from live_boundary import DIRECT_CALL, guest_exec
         a = self.a
         row = json.loads((a.output/f'freight-direct-{sequence}-{trace["nonce"]}.json').read_bytes())
@@ -407,11 +409,14 @@
         done = {r['call_dir'] for r in life if r['event'] == 'freight_call_dir_removed'}
         deleted = []
         for call, call_dir in sorted(targets.items()):
-            if call_dir not in done:
-                if guest_exec(self, 'rm', '-rf', call_dir).returncode != 0:
-                    raise ValueError('guest call directory was not removed')
-                self.event('freight_call_dir_removed', sequence=call, call_dir=call_dir)
-                deleted.append(call_dir)
+            if call_dir in done:
+                continue
+            status = guest_exec(self, 'rm', '-rf', call_dir).returncode
+            if status != 0:
+                self.event('freight_call_dir_remove_failed', sequence=call, call_dir=call_dir, status=status)
+                continue
+            self.event('freight_call_dir_removed', sequence=call, call_dir=call_dir)
+            deleted.append(call_dir)
         return deleted
 
     def live_probe(self, phase):
```

### 12.4 Check results of version 2

All checks ran on scratch copies under `/tmp/opencode/x3-check.*` and `/tmp/opencode/x3-pilot.*`; the copies are removed. `pilot.py` never ran inside the control, X2, X1 or new kit directories. The two variables were unset.

| # | Check | Result |
|---|---|---|
| A1 | `sha256sum --strict --quiet -c sha256sums` in the new kit | PASS |
| A2 | `diff -rq` control kit against new kit | PASS: only `pilot.py`, `checkpoint.py`, `sha256sums` differ; only in new: `trace-wrap` |
| A3 | Digests of `runner`, `run-pilot.py`, `pair_cleanup.py`, the probes, `strace`, `verify.py`, `live_boundary.py` | PASS: equal to section 2 |
| A4 | Control, X2 and X1 kits | PASS: `sha256sum --strict --quiet -c sha256sums` passes in each; 0 files changed in them after 19:50 today; no `__pycache__`, no `prepared/` |
| B1 | `python3 -B -m unittest -v test_checkpoint test_freight_release` | PASS: 12 tests |
| B2 | `check_x2.py -v` | PASS: 1 test, 20 subtests entered, 0 failures, 0 errors |
| B3 | `X2-untraced-control-off-policy-check.py -v` | PASS: 1 test, 6 subtests entered, 0 failures, 0 errors |
| C1 | `FIVE-ARM-check.py -v`, all items | PASS: 23 tests |
| C2 | Subtests of `FIVE-ARM-check.py` | PASS: 93 subtests entered, 0 failures, 0 errors; three runs gave the same result |
| C3 | Item 1 to 6 with the changed tests | PASS. Item 4, `rm fails`: the same two removals are attempted with exit status 0 and 1; the two `freight_call_dir_remove_failed` events have `(sequence, call_dir, status, phase, step)` equal to `(1, dir, 1, consider, 20)` and `(3, dir, 1, consider, 20)`; no `freight_call_dir_removed`; the `freight_boundary` receipt is the same with and without the failure except `call_dirs_removed` (`[]` with the failure, the two directories without); action `checkpoint`, reason `final_oracle_stock`. Item 2, running first reply with `direct-execute`: reason `first_reply_running`, action `live`, `trace_status not_acquired`; with `off`: reason `resident_policy`. |
| D | Scratch pilot runs | PASS: `resident`, `stock-all`, `machinery`, `direct-execute`, `direct-execute-clean` pass the mode line, `prepared/` exists, stop at line 53 (`FileNotFoundError` for `aenv`); `off`, `direct-shadow` and no argument the same; `bogus` and `Resident`: `AssertionError` at line 14, no `prepared/`; the control kit copy rejects `resident` at line 14 |
| E | Work copies | PASS: `five-arm-pilot.py`, `five-arm-checkpoint.py`, `trace-wrap` in the work directory are byte-identical to the kit files |
| F | Negative controls | PASS: 21 mutations of scratch copies, each one detected (table below) |

Negative controls of version 2 (the 17 of section 7 and 4 new rows; every row failed as intended, the unmodified kit passes):

| Change | Result |
|---|---|
| `consider`: `if policy == 'resident':` changed to `'never'` | FAILED (20) |
| `consider`: resident boundary condition made false | FAILED (1) |
| Line 353: `and policy != 'no-deadline'` removed | FAILED (2) |
| Removal call made unconditional in the traced branch | FAILED (3) |
| `remove_call_dirs`: export check removed | FAILED (1) |
| `remove_call_dirs`: exit code check removed | FAILED (1) |
| `__main__`: resident phase guard disabled | FAILED (8) |
| `__main__`: value validation disabled | FAILED (5) |
| `pilot.py`: machinery trace mode `off` | FAILED (1) |
| `pilot.py`: direct branch stages the wrapper digest | FAILED (5, 3 errors) |
| `pilot.py`: clean arm loses `FREIGHT_REMOVE_CALL_DIR` | FAILED (1) |
| `trace-wrap`: last drain field 1 | FAILED (1) |
| `trace-wrap`: `os.kill(pid, signum)` removed | FAILED (4) |
| `trace-wrap`: SIGTERM handler removed | FAILED (2) |
| `trace-wrap`: `waitpid` with `WNOHANG` | FAILED (2) |
| `trace-wrap`: SIGPIPE left ignored | FAILED (1) |
| `trace-wrap`: existing call directory accepted | FAILED (1) |
| New: `remove_call_dirs` raises again on a failed `rm` (version 1 behavior) | FAILED (1 error) |
| New: `freight_call_dir_remove_failed` not written | FAILED (1) |
| New: running first reply gives `resident_policy` again (version 1 behavior) | FAILED (1) |
| New: running first reply gives `first_reply_running` also with `off` | FAILED (1) |

### 12.5 Notes

1. A directory whose removal failed is tried again at each later boundary under rule (b), because only a successful removal is recorded. The lead decision does not say if a second attempt is wanted. One line in `remove_call_dirs` (a set of failed directories, or an event lookup) ends the retries if not.
2. With `off` under `resident`, a first reply that still runs gives `resident_policy`, as the ticket says. The lead decision names the direct mode only. If the control-kit reason is also wanted for `off`, one condition changes (`replies[-1]['exit_code'] < 0` without the direct-mode part); the last negative control shows the line.
3. The `freight_call_dir_remove_failed` event has the exit status of `rm -rf` as `status`. It does not contain the stderr of `rm`; `guest_exec` returns it, but the event keeps the three fields of the decision.
4. Nothing of section 10 changes: no native run; the guest and the frozen runner are not exercised.

## 13. Lead follow-up: version 3 of the kit

Two lead decisions on the notes of 12.5. One condition changed in `checkpoint.py` of the same kit `/tmp/opencode/x3-five-arm-kit.oblwix/kit`. `pilot.py` and `trace-wrap` did not change. The full acceptance set ran again on scratch copies only. The complete output is `FIVE-ARM-acceptance-3.log`. The version-2 files are in `FIVE-ARM-v2/`.

### 13.1 Decisions

1. **Retries stay (12.5.1).** Confirmed, no change in the kit: `remove_call_dirs` records only a successful removal in its set of done directories. A directory with a failed removal is therefore a target again at each later boundary under rule (b), and each failed retry writes `freight_call_dir_remove_failed` again with the call, the directory and the status of `rm`. The receipts show every attempt. A directory is not tried again after one success. The new check `test_failed_removal_is_tried_again_and_recorded_again` proves this with four boundaries: two with every `rm` failing, one with success, one after (table 13.4, row C3). The negative control `rm-failure-not-retried` (a failed directory counted as done) fails the check.
2. **One reason label in every mode (12.5.2).** Under `resident`, a first reply with an exit code below 0 gives reason `first_reply_running` and action `live` in every mode, `off` included. The condition lost its direct-mode part. With a complete first reply the reason stays `resident_policy`. The negative control for `off` is `running-reply-direct-mode-only`: the version-2 line; it fails the check on the `off` case.

Notes 12.5.3 and 12.5.4 do not change. Everything else is as in sections 1 to 12.

### 13.2 Changed digests (SHA-256)

| File | Version 2 (section 12) | Version 3 (now) |
|---|---|---|
| `scripts/zb-trace/stock/checkpoint.py` | `e59eadc3fad47fdb75005fcb994d943b2f10aa474d51887195c6caa02ce3b0a7` | `2b34e277cf2433d707e3c6ef7a8fd58768518932a920563b03b91e8adbc5c753` |
| `sha256sums` | `dcd86a2240185754e236a18bb5457bd3c9e93eb6f00bad4b8e95672850687168` | `6fb880a95a81141bd5fd6433fc567d442542342114476851112413419a61403c` |
| `five-arm.patch` (work directory) | `a62b49417dfe6217c2519d1d5ef58edd14144e3b26bce388a0f7d61ba867830d` | `00e12b3c7157d8994e8724956e2aaca4047f463d20231a100a30dc30c6caac60` |
| `five-arm-checkpoint.py` (work copy) | `e59eadc3…3b0a7` | `2b34e277…c753` |
| `FIVE-ARM-check.py` | `356e47a50bd05ccceac2067303583068430e846fae587c64b85000123ff9b9bd` | `fd0bc3ad1f7ee873e6f20befcf292a149a5561265d273cf8544bd539010738bd` |

Not changed from section 2: `pilot.py` `56556573…`, `trace-wrap` `f4f3cf48…`, the work copies of both, `runner`, `run-pilot.py`, `pair_cleanup.py`, the probes, `strace`, `verify.py`, `live_boundary.py`. In `sha256sums` only line 42 (`checkpoint.py`) changed again. `checkpoint.py` has 995 lines. `patch --fuzz=0 -p5` of `five-arm.patch` on scratch copies of the two control files reproduces both files byte for byte.

New files in the work directory:

| File | Digest |
|---|---|
| `FIVE-ARM-acceptance-3.log` (output of the version-3 run of every check) | `c81519330cfa1133cbe0d5fe2b0a5e4ae71148e6d9143b25886074937cfc59f3` |
| `FIVE-ARM-v2-to-v3.diff` (the diff of 13.3) | `b25ee06f7a4d6610a30af525996c84ab81e87183baf508654d126de78eb85034` |
| `FIVE-ARM-v2/checkpoint.py` | `e59eadc3fad47fdb75005fcb994d943b2f10aa474d51887195c6caa02ce3b0a7` |
| `FIVE-ARM-v2/five-arm.patch` | `a62b49417dfe6217c2519d1d5ef58edd14144e3b26bce388a0f7d61ba867830d` |
| `FIVE-ARM-v2/FIVE-ARM-check.py` | `356e47a50bd05ccceac2067303583068430e846fae587c64b85000123ff9b9bd` |
| `FIVE-ARM-v2/FIVE-ARM-developer-handoff.md` (handoff before section 13) | `604cb53690b994c03da74a859fdb261405f63f92eb366ae995215a848b936611` |

`FIVE-ARM-acceptance.log` and `FIVE-ARM-acceptance-2.log` stay as the outputs of versions 1 and 2.

### 13.3 Diff of the change (`checkpoint.py`, version 2 to version 3)

```diff
--- /tmp/opencode/freight-direct.eMOTvO/FIVE-ARM-v2/checkpoint.py	2026-12-01 20:03:11.197791532 +0000
+++ /tmp/opencode/x3-five-arm-kit.oblwix/kit/scripts/zb-trace/stock/checkpoint.py	2026-12-01 20:03:11.093789459 +0000
@@ -314,8 +314,8 @@
                 self.host_cut('first-reply')
             if policy == 'resident':
                 # The observation work before any transition, then live: no pre-publish probe, no pause census.
-                # A tracer that still runs keeps the reason of the control kit, so reports can tell the two apart.
-                reason = 'first_reply_running' if live_trace in DIRECT_MODES and replies[-1]['exit_code'] < 0 else 'resident_policy'
+                # A first reply that still runs keeps the reason of the control kit, in every mode, so reports can tell the two apart.
+                reason = 'first_reply_running' if replies[-1]['exit_code'] < 0 else 'resident_policy'
                 if live_trace in DIRECT_MODES and replies[-1]['exit_code'] >= 0:
                     from live_boundary import direct_boundary
                     dispatch, = [r for r in rows if r['event'] == 'tool_dispatch' and r['sequence'] == sequence]
```

### 13.4 Check results of version 3

All checks ran on scratch copies under `/tmp/opencode/x3-check.*`, `/tmp/opencode/x3-pilot.*` and `/tmp/opencode/x3-neg.*`; the copies are removed. `pilot.py` never ran inside the control, X2, X1 or new kit directories. The two variables were unset.

| # | Check | Result |
|---|---|---|
| A1 | `sha256sum --strict --quiet -c sha256sums` in the new kit | PASS |
| A2 | `diff -rq` control kit against new kit | PASS: only `pilot.py`, `checkpoint.py`, `sha256sums` differ; only in new: `trace-wrap` |
| A3 | Digests of `runner`, `run-pilot.py`, `pair_cleanup.py`, the probes, `strace`, `verify.py`, `live_boundary.py` | PASS: equal to section 2 |
| A4 | Control, X2 and X1 kits | PASS: `sha256sum --strict --quiet -c sha256sums` passes in each; 0 files changed in them after 20:00 today; no `__pycache__`, no `prepared/` |
| B1 | `python3 -B -m unittest -v test_checkpoint test_freight_release` | PASS: 12 tests |
| B2 | `check_x2.py -v` | PASS: 1 test, 20 subtests entered, 0 failures, 0 errors |
| B3 | `X2-untraced-control-off-policy-check.py -v` | PASS: 1 test, 6 subtests entered, 0 failures, 0 errors |
| C1 | `FIVE-ARM-check.py -v`, all items | PASS: 24 tests |
| C2 | Subtests of `FIVE-ARM-check.py` | PASS: 95 subtests entered, 0 failures, 0 errors; three runs gave the same result |
| C3 | Item 2, running first reply under `resident` | PASS for `direct-execute` and for `off` (2 subtests): action `live`, reason `first_reply_running`; `trace_status` `not_acquired` with the direct mode and `off` with `off`; no boundary, no guest call, no pause census; no `call_dirs_removed` |
| C4 | Item 4, retries (new check) | PASS. Boundary 2: `rm` on `call-1` and `call-2`, both fail, two events, `call_dirs_removed []`. Boundary 3: `rm` on `call-1`, `call-2`, `call-3`, all fail, three events, two of them retries, `call_dirs_removed []`. Boundary 4 with success: `rm` on `call-1` to `call-4`, four `freight_call_dir_removed`, `call_dirs_removed` lists the four. Boundary 5: `rm` on `call-5` only; nothing that was removed is tried again. The five `freight_call_dir_remove_failed` events are `(1, dir, 1), (2, dir, 1), (1, dir, 1), (2, dir, 1), (3, dir, 1)`: every attempt, also each retry. |
| C5 | Items 1, 3, 5, 6 and the `STARTUP` script | PASS: same results as section 6, rows 7, 9, 11, 12, 13 and 14 |
| D | Scratch pilot runs | PASS: `resident`, `stock-all`, `machinery`, `direct-execute`, `direct-execute-clean` pass the mode line, `prepared/` exists, stop at line 53 (`FileNotFoundError` for `aenv`); `off`, `direct-shadow` and no argument the same; `bogus` and `Resident`: `AssertionError` at line 14, no `prepared/`; the control kit copy rejects `resident` at line 14 |
| E | Work copies | PASS: `five-arm-pilot.py`, `five-arm-checkpoint.py`, `trace-wrap` in the work directory are byte-identical to the kit files |
| F | Negative controls | PASS: 22 mutations of scratch copies, each one detected (table below) |

Negative controls of version 3 (every row failed as intended; the unmodified kit passes all checks):

| Change | Result |
|---|---|
| `consider`: `if policy == 'resident':` changed to `'never'` | FAILED (21) |
| `consider`: resident boundary condition made false | FAILED (1) |
| Line 353: `and policy != 'no-deadline'` removed | FAILED (2) |
| Removal call made unconditional in the traced branch | FAILED (3) |
| `remove_call_dirs`: export check removed | FAILED (1) |
| `remove_call_dirs`: exit code check removed | FAILED (1) |
| `__main__`: resident phase guard disabled | FAILED (8) |
| `__main__`: value validation disabled | FAILED (5) |
| `pilot.py`: machinery trace mode `off` | FAILED (1) |
| `pilot.py`: direct branch stages the wrapper digest | FAILED (5, 3 errors) |
| `pilot.py`: clean arm loses `FREIGHT_REMOVE_CALL_DIR` | FAILED (1) |
| `trace-wrap`: last drain field 1 | FAILED (1) |
| `trace-wrap`: `os.kill(pid, signum)` removed | FAILED (4) |
| `trace-wrap`: SIGTERM handler removed | FAILED (2) |
| `trace-wrap`: `waitpid` with `WNOHANG` | FAILED (2) |
| `trace-wrap`: SIGPIPE left ignored | FAILED (1) |
| `trace-wrap`: existing call directory accepted | FAILED (1) |
| `remove_call_dirs` raises again on a failed `rm` (version 1 behavior) | FAILED (2 errors) |
| `freight_call_dir_remove_failed` not written | FAILED (2) |
| New: a failed directory is counted as done, so it is not tried again | FAILED (1) |
| Running first reply gives `resident_policy` again (version 1 behavior) | FAILED (2) |
| New: running first reply gives `first_reply_running` only in a direct mode (version 2 behavior; the `off` case) | FAILED (1) |

### 13.5 Repeat the local checks of version 3

The commands of section 11 are the same. `FIVE-ARM-check.py` is the version of digest `fd0bc3ad…`.

## 14. Lead follow-up: version 4 of the kit

The independent reviewer found no blocker and five points; the lead decided all five. The five changes are in the same kit `/tmp/opencode/x3-five-arm-kit.oblwix/kit`. `pilot.py`, `scripts/zb-trace/stock/checkpoint.py` and `trace-wrap` changed. The full acceptance set ran again on scratch copies only. The complete output is `FIVE-ARM-acceptance-4.log`. The version-3 files are in `FIVE-ARM-v3/`.

### 14.1 Decisions and changes

1. **`pilot.py`, deviation 12: a stray value never changes an arm.** `pilot.py` removes `FREIGHT_POLICY` and `FREIGHT_REMOVE_CALL_DIR` from the environment for every arm, the three existing arms included, then sets what the arm needs: nothing for `off`, `direct-shadow` and `direct-execute`. `result.json` of the existing arms does not change. With the two variables unset, the three existing arms give the same recorded path as the control kit. With stray values in the operator shell, the control kit passed them to the runner; the new kit does not (check C3).
2. **`checkpoint.py`, removal: a step that raises is an event.** `remove_call_dirs` runs the guest command inside `try`. `subprocess.SubprocessError` (with `TimeoutExpired`), `OSError` and `ValueError` give one event `freight_call_dir_remove_failed` with `sequence`, `call_dir` and `error` (the class name); the loop continues with the next directory; the boundary keeps its action and reason; the directory is not in `done`, so a later boundary tries it again. A non-zero status of `rm` gives the same event with `status` and without `error`. Arm 5 stops nowhere where arm 4 continues.
3. **`checkpoint.py`, rule (b): a directory with a failed export stays.** The helper reads the decision JSON of each earlier call (`freight-direct-<sequence>-<nonce>.json`). When `syscalls_export` has `error`, an export was attempted and failed: the directory is the only evidence, it is never deleted, and `freight_call_dir_remove_skipped` with `sequence`, `call_dir` and `reason export_failed` is written once for that directory. A call without a decision file is deleted at a later boundary after its recorded normal completion, as D4 says. *(Corrected in version 5, section 15: version 4 also deleted the directory of a call whose decision file had no `syscalls_export` key, and read that as "no export attempted". That file is what `direct_boundary` writes when the export step raises. A first reply that still runs at its boundary gets no decision file at all, because the stock `consider` runs no boundary for it.)* A call whose export succeeded is deleted; the host copy exists. The current call with a failed export also gets `freight_call_dir_remove_skipped` at its own boundary (one event; later boundaries do not repeat it), so every directory that stays has one reason in the receipts.
4. **`checkpoint.py`, validator.** `FREIGHT_POLICY=resident` together with `FREIGHT_REMOVE_CALL_DIR=1` gives exit 2 before `provider_lock` and `Pilot()`, also with a direct mode. The message is `FREIGHT_REMOVE_CALL_DIR=1 requires a direct mode and no resident policy`; it is also the message for `FREIGHT_REMOVE_CALL_DIR=1` with a mode that is not a direct mode. Unknown values keep the message `invalid FREIGHT_POLICY or FREIGHT_REMOVE_CALL_DIR`. The call of `remove_call_dirs` in the resident branch of `consider` is removed: the validator makes it unreachable.
5. **`trace-wrap`: the handlers exist before the fork.** `main` reads the start dispositions of SIGTERM and SIGINT (`original`), defines `forward`, blocks both signals with `pthread_sigmask`, installs both handlers, forks, and unblocks. A signal in the window stays pending until the pid of the tool is known; it cannot kill the wrapper and orphan the tool. The child restores the start dispositions and the mask before `exec`, so the tool gets what the wrapper got at its start: a signal that was ignored stays ignored, a default stays default. `forward` does nothing before the fork (`pid` is `None`). The `WRAPPER` digest in `pilot.py` follows the new file.

### 14.2 Changed digests (SHA-256)

| File | Version 3 (section 13) | Version 4 (now) |
|---|---|---|
| `pilot.py` | `56556573945d3100ceab34a118a2a15f566e5b885b8fd1c4ce628b9769dbc448` | `4559fa61b2e9b438c078938e63351b52a10e61e90b99efb177d52f09a0f75cec` |
| `scripts/zb-trace/stock/checkpoint.py` | `2b34e277cf2433d707e3c6ef7a8fd58768518932a920563b03b91e8adbc5c753` | `bef964997e9a366907343ed1dbfffa0615fc3e71092210fcba9c238f461a3d94` |
| `trace-wrap` | `f4f3cf4886880e9caff709ef6853f1099720acf3c53a93055ab2a7ceedcc74a1` | `15ee17c623c61e3ed341e313b0637a02ba14e03a9cd2deb47d32eed5ad118995` |
| `sha256sums` | `6fb880a95a81141bd5fd6433fc567d442542342114476851112413419a61403c` | `e3007f52d89058201bcc35b4b1babe5fcae1f04e0d775ab61ce474368201d867` |
| `five-arm.patch` (work directory) | `00e12b3c7157d8994e8724956e2aaca4047f463d20231a100a30dc30c6caac60` | `4927a139f96b7fc38b68f1dc73ee8fb59d149e630aa973af1bb0e35189c1a6ac` |
| `five-arm-pilot.py` (work copy) | `56556573…` | `4559fa61…` |
| `five-arm-checkpoint.py` (work copy) | `2b34e277…` | `bef96499…` |
| `trace-wrap` (work copy) | `f4f3cf48…` | `15ee17c6…` |
| `FIVE-ARM-check.py` | `fd0bc3ad1f7ee873e6f20befcf292a149a5561265d273cf8544bd539010738bd` | `0370d28c444b844adf3ec579778a74a19940bcc7aa86e77b4ac72452729a925d` |

In `sha256sums` three lines change again: line 4 (`pilot.py`), line 42 (`checkpoint.py`) and line 192 (`trace-wrap`). Line counts: `pilot.py` 147 (version 3: 146), `checkpoint.py` 1022 (995), `trace-wrap` 124 (112). `patch --fuzz=0 -p5` of `five-arm.patch` on scratch copies of the two control files reproduces both files byte for byte. Not changed: `runner`, `run-pilot.py`, `pair_cleanup.py`, the probes, `strace`, `verify.py`, `live_boundary.py` (section 2).

New files in the work directory:

| File | Digest |
|---|---|
| `FIVE-ARM-acceptance-4.log` (output of the version-4 run of every check) | `2247bf74bea9e0c89cfcbab75197b455b6fb46413c20b962d8b3cecdbb1f0b95` |
| `FIVE-ARM-v3-to-v4.diff` (the diff of 14.3) | `57bae438011f0e88a0531227bceb7feca5af102f37a4de4505180684e84a7a4a` |
| `FIVE-ARM-v3/pilot.py` | `56556573945d3100ceab34a118a2a15f566e5b885b8fd1c4ce628b9769dbc448` |
| `FIVE-ARM-v3/checkpoint.py` | `2b34e277cf2433d707e3c6ef7a8fd58768518932a920563b03b91e8adbc5c753` |
| `FIVE-ARM-v3/trace-wrap` | `f4f3cf4886880e9caff709ef6853f1099720acf3c53a93055ab2a7ceedcc74a1` |
| `FIVE-ARM-v3/five-arm.patch` | `00e12b3c7157d8994e8724956e2aaca4047f463d20231a100a30dc30c6caac60` |
| `FIVE-ARM-v3/FIVE-ARM-check.py` | `fd0bc3ad1f7ee873e6f20befcf292a149a5561265d273cf8544bd539010738bd` |
| `FIVE-ARM-v3/FIVE-ARM-developer-handoff.md` (handoff before section 14) | `95d2696fb8a498882129cd8368b62c19c80df536d2cd2636d11b362e899e408d` |

### 14.3 Diff of the change (`pilot.py`, `checkpoint.py`, `trace-wrap`; version 3 to version 4)

```diff
--- /tmp/opencode/freight-direct.eMOTvO/FIVE-ARM-v3/pilot.py	2026-12-01 20:21:04.507346472 +0000
+++ /tmp/opencode/x3-five-arm-kit.oblwix/kit/pilot.py	2026-12-01 20:23:47.963532981 +0000
@@ -23,7 +23,7 @@
           'live-export': '6ed5815c711c58af745a4bd02d9937af6e6c0636061cd40a2f3bab0ca304510e'}
 DROOT = '/workload/rootfs/opt/aries-freight-direct'   # inside the container: /opt/aries-freight-direct
 LIVE = '/run/aries-freight-live'                        # the existing guest probes of the earlier kits
-WRAPPER = 'f4f3cf4886880e9caff709ef6853f1099720acf3c53a93055ab2a7ceedcc74a1'   # kit trace-wrap, staged as the tracer of arm machinery
+WRAPPER = '15ee17c623c61e3ed341e313b0637a02ba14e03a9cd2deb47d32eed5ad118995'   # kit trace-wrap, staged as the tracer of arm machinery
 # Five-arm set: arm -> (runner --freight-live-trace, FREIGHT_POLICY, FREIGHT_REMOVE_CALL_DIR); None is unset.
 # The existing arms do not change: their name is the trace mode and the two variables are not touched.
 FIVE = {'resident': ('off', 'resident', None), 'stock-all': ('off', 'no-deadline', None),
@@ -60,11 +60,12 @@
 assert sha(src/'metadata.json') == META and sha(kit/'runner') == 'a14157174c2346239eabf0b7fb8758c51ff6ac3f70101d16a1343ba3c8ffcfbc'
 assert [sha(src/f) for f in ('trajectory', 'rollout')] == ['9608586b29c936f380fcf5fe0c794e9c3d50065b81ef3af58ad922414ff16cc5', '4d7eceddbb8536243ea37d17d60fb4feb0c69039f07cca1c608c97b157b82d84']
 r = dict(arm=MODE, mode=MODE, catalog_before=records(), started_ns=time.monotonic_ns(), scope=str(scope), run=run)
+# The runner inherits the two variables. A stray value in the operator shell must never change an arm: remove both
+# for every arm, then set what the arm needs (nothing for the three existing arms).
+for name, value in (('FREIGHT_POLICY', POLICY), ('FREIGHT_REMOVE_CALL_DIR', REMOVE)):
+    os.environ.pop(name, None)
+    if value is not None: os.environ[name] = value
 if ARM in FIVE:
-    # The runner inherits the two variables. Unset is enforced, not assumed.
-    for name, value in (('FREIGHT_POLICY', POLICY), ('FREIGHT_REMOVE_CALL_DIR', REMOVE)):
-        os.environ.pop(name, None)
-        if value is not None: os.environ[name] = value
     r.update(arm=ARM, policy=POLICY, freight_env={n: os.environ[n] for n in ('FREIGHT_POLICY', 'FREIGHT_REMOVE_CALL_DIR') if n in os.environ})
 def dump():
     tmp = prep/'result.tmp'; tmp.write_text(json.dumps(r, indent=2)); tmp.replace(prep/'result.json')
--- /tmp/opencode/freight-direct.eMOTvO/FIVE-ARM-v3/checkpoint.py	2026-12-01 20:21:04.502346435 +0000
+++ /tmp/opencode/x3-five-arm-kit.oblwix/kit/scripts/zb-trace/stock/checkpoint.py	2026-12-01 20:20:22.189025561 +0000
@@ -321,8 +321,6 @@
                     dispatch, = [r for r in rows if r['event'] == 'tool_dispatch' and r['sequence'] == sequence]
                     trace = direct_boundary(self, bind, dispatch, replies[-1], carried=a.carried_trace)
                     trace_status = trace['status']
-                    if os.environ.get('FREIGHT_REMOVE_CALL_DIR') == '1':
-                        removed = self.remove_call_dirs(rows, sequence, trace)
             elif a.progress == 'eligible' or (traced and a.progress == 'no_following_work'):
                 if (a.proposed not in ('checkpoint', 'skip') or
                         a.proposed == 'skip' and (not nominated or a.freight_disposable_arm != 'release-pin-unsafe')) and a.progress == 'eligible':
@@ -390,28 +388,55 @@
 
     def remove_call_dirs(self, rows, sequence, trace):
         """FREIGHT_REMOVE_CALL_DIR=1: after the decision, delete the guest call directories that are complete. The host copies stay.
-        A failed removal is an event; the decision of the boundary does not change."""
+        A directory stays as evidence when its export failed (freight_call_dir_remove_skipped). A removal that fails or raises
+        is an event (freight_call_dir_remove_failed); the decision of the boundary does not change, and a later boundary tries again."""
         from live_boundary import DIRECT_CALL, guest_exec
         a = self.a
-        row = json.loads((a.output/f'freight-direct-{sequence}-{trace["nonce"]}.json').read_bytes())
-        # (a) The current call, only when its syscalls file reached the host.
-        targets = {sequence: row['call_dir']} if 'bytes' in row.get('syscalls_export', {}) else {}
+
+        def exported(call, nonce):
+            """None: no export was attempted. False: the export failed. True: the syscalls file reached the host."""
+            path = a.output/f'freight-direct-{call}-{nonce}.json'
+            if not path.exists():
+                return None
+            export = json.loads(path.read_bytes()).get('syscalls_export', {})
+            return None if not export else 'bytes' in export
+
+        # (a) The current call, only when its syscalls file reached the host. A failed export keeps the directory as evidence.
+        current_dir = DIRECT_CALL.format(sequence=sequence, nonce=trace['nonce'])
+        current = exported(sequence, trace['nonce'])
+        targets = {sequence: current_dir} if current else {}
+        if current is False:
+            self.event('freight_call_dir_remove_skipped', sequence=sequence, call_dir=current_dir, reason='export_failed')
         # (b) An earlier bound call with a recorded normal completion: the first reply or the passive completion.
+        # The directory of a call whose export failed stays as evidence. A call without an export attempt (it was still
+        # running at its boundary) is deleted here, as D4 says.
         life = [json.loads(line) for line in self.events.read_text().splitlines()]
+        done = {r['call_dir'] for r in life if r['event'] == 'freight_call_dir_removed'}
+        skipped = {r['call_dir'] for r in life if r['event'] == 'freight_call_dir_remove_skipped'}
         for r in life:
             if r['event'] != 'freight_trace_bound':
                 continue
             earlier = FREIGHT_STEPS.index(r['step']) + 1
-            if earlier < sequence and any(x['event'] in ('tool_reply', 'passive_process_completion')
-                                          and x.get('sequence') == earlier and type(x.get('exit_code')) is int
-                                          and x['exit_code'] >= 0 for x in rows):
-                targets.setdefault(earlier, DIRECT_CALL.format(sequence=earlier, nonce=r['nonce']))
-        done = {r['call_dir'] for r in life if r['event'] == 'freight_call_dir_removed'}
+            if earlier >= sequence or not any(x['event'] in ('tool_reply', 'passive_process_completion')
+                                              and x.get('sequence') == earlier and type(x.get('exit_code')) is int
+                                              and x['exit_code'] >= 0 for x in rows):
+                continue
+            call_dir = DIRECT_CALL.format(sequence=earlier, nonce=r['nonce'])
+            if exported(earlier, r['nonce']) is False:
+                if call_dir not in skipped:
+                    self.event('freight_call_dir_remove_skipped', sequence=earlier, call_dir=call_dir, reason='export_failed')
+                continue
+            targets.setdefault(earlier, call_dir)
         deleted = []
         for call, call_dir in sorted(targets.items()):
             if call_dir in done:
                 continue
-            status = guest_exec(self, 'rm', '-rf', call_dir).returncode
+            try:
+                status = guest_exec(self, 'rm', '-rf', call_dir).returncode
+            except (subprocess.SubprocessError, OSError, ValueError) as error:
+                # Arm 5 stops nowhere where arm 4 continues: the guest command failed, the replay does not.
+                self.event('freight_call_dir_remove_failed', sequence=call, call_dir=call_dir, error=type(error).__name__)
+                continue
             if status != 0:
                 self.event('freight_call_dir_remove_failed', sequence=call, call_dir=call_dir, status=status)
                 continue
@@ -971,8 +996,10 @@
         p.error('invalid current trace call binding')
     # Five-arm set: FREIGHT_POLICY selects the helper policy; FREIGHT_REMOVE_CALL_DIR is for the direct modes only.
     policy, remove = os.environ.get('FREIGHT_POLICY') or None, os.environ.get('FREIGHT_REMOVE_CALL_DIR') or None
-    if policy not in (None, 'resident', 'no-deadline') or remove not in (None, '1') or remove and a.freight_live_trace not in DIRECT_MODES:
-        p.error('invalid FREIGHT_POLICY or FREIGHT_REMOVE_CALL_DIR for this mode')
+    if policy not in (None, 'resident', 'no-deadline') or remove not in (None, '1'):
+        p.error('invalid FREIGHT_POLICY or FREIGHT_REMOVE_CALL_DIR')
+    if remove and (a.freight_live_trace not in DIRECT_MODES or policy == 'resident'):
+        p.error('FREIGHT_REMOVE_CALL_DIR=1 requires a direct mode and no resident policy')
     if policy == 'resident' and a.phase not in ('trace-probe', 'trace-before', 'consider', 'audit'):
         p.error('the resident policy refuses a mutating phase')  # before Pilot(): no file, guest or provider access
     with provider_lock(a):
--- /tmp/opencode/freight-direct.eMOTvO/FIVE-ARM-v3/trace-wrap	2026-12-01 20:21:04.509346487 +0000
+++ /tmp/opencode/x3-five-arm-kit.oblwix/kit/trace-wrap	2026-12-01 20:20:46.080207513 +0000
@@ -2,8 +2,8 @@
 """Pass-through tracer for arm machinery: the tracing machinery runs and no syscall is recorded.
 
 Argv contract of the kit tracer: --freight-evidence CALL_DIR NONCE SEQ GEN -- /TOOL [ARGS...].
-The tool runs as a direct child with the same cwd, environment and standard streams. The wrapper
-waits, then writes an empty syscalls file, an empty diagnostics file and a receipt in the F1A
+The tool runs as a direct child with the same cwd, environment, standard streams and signal dispositions.
+The wrapper waits, then writes an empty syscalls file, an empty diagnostics file and a receipt in the F1A
 framing with the real pids, start ticks and boot id. It exits with the tool's status, or with 128
 plus the signal number. TERM and INT go to the tool; the wrapper keeps waiting. Any other argv,
 an existing call directory or a closed standard descriptor: exit 125, as the kit tracer.
@@ -12,6 +12,8 @@
 import signal
 import sys
 
+SIGNALS = {signal.SIGTERM, signal.SIGINT}
+
 
 def ticks(pid):
     """Field 22 of the stat line: the start time of the task in clock ticks."""
@@ -48,10 +50,13 @@
     return 1
 
 
-def run_tool(diagnostics, tool, args):
-    """The child: same cwd, environment and standard streams. Python ignores SIGPIPE; the kit tracer does not."""
+def run_tool(diagnostics, tool, args, original):
+    """The child: same cwd, environment, standard streams and signal dispositions. Python ignores SIGPIPE; the kit tracer does not."""
     try:
+        for signum, disposition in original.items():
+            signal.signal(signum, disposition)
         signal.signal(signal.SIGPIPE, signal.SIG_DFL)
+        signal.pthread_sigmask(signal.SIG_UNBLOCK, SIGNALS)
         os.execv(tool, args)
     except OSError as error:
         os._exit(report(diagnostics, f'exec {tool}: {error.strerror}'))
@@ -81,19 +86,26 @@
         tracer = ticks(os.getpid())
         if len(boot) != 37 or not boot.endswith(b'\n') or not tracer:
             raise ValueError('invalid boot id or missing tracer start ticks')
-        pid = os.fork()
-        if pid == 0:
-            run_tool(diagnostics, argv[6], argv[6:])
+        original = {signum: signal.getsignal(signum) for signum in SIGNALS}   # what the tool must inherit
+        pid = None
 
         def forward(signum, _frame):
-            try:
-                os.kill(pid, signum)
-            except OSError:
-                pass
-
-        root = ticks(pid)
+            if pid:   # the tool runs: the signal goes to it and the wrapper keeps waiting
+                try:
+                    os.kill(pid, signum)
+                except OSError:
+                    pass
+
+        # The handlers exist before the fork, and both signals stay blocked across it: a signal in the window
+        # is pending until the pid of the tool is known. It cannot kill the wrapper and orphan the tool.
+        signal.pthread_sigmask(signal.SIG_BLOCK, SIGNALS)
         signal.signal(signal.SIGTERM, forward)
         signal.signal(signal.SIGINT, forward)
+        pid = os.fork()
+        if pid == 0:
+            run_tool(diagnostics, argv[6], argv[6:], original)
+        signal.pthread_sigmask(signal.SIG_UNBLOCK, SIGNALS)
+        root = ticks(pid)
         _, status = os.waitpid(pid, 0)
         os.close(diagnostics)
         receipt = (f'F1A1 {nonce} {sequence} {generation} {boot[:36].decode()}\n'
```

### 14.4 Check results of version 4

All checks ran on scratch copies under `/tmp/opencode/x3-check.*`, `/tmp/opencode/x3-pilot.*`, `/tmp/opencode/x3-neg.*` and `/tmp/opencode/x3-scratch.*`; the copies are removed. `pilot.py` never ran inside the control, X2, X1 or new kit directories. The two variables were unset.

| # | Check | Result |
|---|---|---|
| A1 | `sha256sum --strict --quiet -c sha256sums` in the new kit | PASS |
| A2 | `diff -rq` control kit against new kit | PASS: only `pilot.py`, `checkpoint.py`, `sha256sums` differ; only in new: `trace-wrap` |
| A3 | Digests of `runner`, `run-pilot.py`, `pair_cleanup.py`, the probes, `strace`, `verify.py`, `live_boundary.py` | PASS: equal to section 2 |
| A4 | Control, X2 and X1 kits | PASS: `sha256sum --strict --quiet -c sha256sums` passes in each; 0 files changed in them after 20:10 today; no `__pycache__`, no `prepared/` |
| B1 | `python3 -B -m unittest -v test_checkpoint test_freight_release` | PASS: 12 tests |
| B2 | `check_x2.py -v` | PASS: 1 test, 20 subtests entered, 0 failures, 0 errors |
| B3 | `X2-untraced-control-off-policy-check.py -v` | PASS: 1 test, 6 subtests entered, 0 failures, 0 errors |
| C1 | `FIVE-ARM-check.py -v`, all items | PASS: 26 tests |
| C2 | Subtests of `FIVE-ARM-check.py` | PASS: 109 subtests entered, 0 failures, 0 errors; three runs gave the same result |
| C3 | Change 1, stray values (item 6) | PASS (6 subtests): with the variables unset, `off`, `direct-shadow` and `direct-execute` give the same recorded path as the control kit; with stray values `resident` and `1` in the environment, the three arms give exactly the path they give without them, and the runner environment has both variables unset; the control kit passed both values through. For all five arms of the table the record with stray values equals the record without |
| C4 | Change 2, a step that raises (item 4) | PASS: `TimeoutExpired`, `FileNotFoundError` and `ValueError` from the guest command give two `freight_call_dir_remove_failed` events with `error` equal to the class name and no `status` key; the same two removals are attempted; the receipt is `action checkpoint`, `reason final_oracle_stock`, `call_dirs_removed []`. Over five boundaries (2: status 1; 3: raises; 4: success; 5 and 6: new calls only) the failed events are `(1, dir, 1), (2, dir, 1), (1, dir, TimeoutExpired), (2, dir, TimeoutExpired), (3, dir, TimeoutExpired)`: every attempt, also each retry; the removed events list each directory once; no removed directory is tried again |
| C5 | Change 3, kept directories (item 4) | PASS: an earlier call with a failed export is never a target and gets `freight_call_dir_remove_skipped` with `reason export_failed`; an earlier call with a successful export is deleted; an earlier call without a decision file and one with a decision file without `syscalls_export` are deleted after the recorded completion; the current call with a failed export gets the skip event at its own boundary. Over three boundaries the skip event for the kept directory is written once and `rm` never names it |
| C6 | Change 4, validator (item 3) | PASS (9 subtests): resident with `FREIGHT_REMOVE_CALL_DIR=1`, also with `direct-execute`, gives exit 2 with `FREIGHT_REMOVE_CALL_DIR=1 requires a direct mode and no resident policy` and no `FileNotFoundError`; `1` with `off` gives the same message; unknown values give `invalid FREIGHT_POLICY or FREIGHT_REMOVE_CALL_DIR`; the admitted combinations (`1` alone, `1` with `no-deadline`, `resident` alone; each with `direct-execute`) pass the guard and stop at the first file read of `Pilot()` |
| C7 | Change 5, handlers before the fork (item 5) | PASS (2 subtests and 30 early signals): in the source of `main` the block and both handlers come before `os.fork()` and the unblock after it; `run_tool` restores the start dispositions and the mask before `exec`. While the tool runs the wrapper has SIGTERM and SIGINT handled (both bits of `SigCgt`). The tool (grep) has neither signal caught, with a default start and with SIGTERM ignored at the start of the wrapper; with SIGTERM ignored at the start, the tool has SIGTERM ignored (the start disposition, as the child of the kit tracer). A SIGTERM sent at the start of the wrapper 30 times gave only two outcomes: the wrapper ends with the status of the tool (4, with the output of the tool) or the signal killed the wrapper before the fork (`-15`, no tool). No run left a tool behind |
| C8 | Items 1, 2, 3, 5, 6 and the `STARTUP` script | PASS: same results as sections 6 and 13, with the changed tests of items 4 and 6 |
| D | Scratch pilot runs | PASS: `resident`, `stock-all`, `machinery`, `direct-execute`, `direct-execute-clean` pass the mode line, `prepared/` exists, stop at line 53 (`FileNotFoundError` for `aenv`); `off`, `direct-shadow` and no argument the same; `bogus` and `Resident`: `AssertionError` at line 14, no `prepared/`; the control kit copy rejects `resident` at line 14 |
| E | Work copies | PASS: `five-arm-pilot.py`, `five-arm-checkpoint.py`, `trace-wrap` in the work directory are byte-identical to the kit files |
| F | Negative controls | PASS: 27 mutations of scratch copies, each one detected; five of them for the five changes of this section |

Negative controls of version 4 (every row failed as intended; the unmodified kit passes all checks):

| Change | Result |
|---|---|
| `consider`: `if policy == 'resident':` changed to `'never'` | FAILED (21) |
| `consider`: resident boundary condition made false | FAILED (1) |
| Line 353: `and policy != 'no-deadline'` removed | FAILED (2) |
| Removal call made unconditional in the traced branch | FAILED (3) |
| `remove_call_dirs`: export check of the current call removed | FAILED (1) |
| `remove_call_dirs`: exit code check removed | FAILED (2) |
| `__main__`: resident phase guard disabled | FAILED (8) |
| `__main__`: value validation disabled | FAILED (3) |
| `pilot.py`: machinery trace mode `off` | FAILED (1) |
| `pilot.py`: direct branch stages the wrapper digest | FAILED (3, 5 errors) |
| `pilot.py`: clean arm loses `FREIGHT_REMOVE_CALL_DIR` | FAILED (1) |
| `trace-wrap`: last drain field 1 | FAILED (1) |
| `trace-wrap`: `os.kill(pid, signum)` removed | FAILED (4) |
| `trace-wrap`: SIGTERM handler removed | FAILED (2) |
| `trace-wrap`: `waitpid` with `WNOHANG` | FAILED (2) |
| `trace-wrap`: SIGPIPE left ignored | FAILED (1) |
| `trace-wrap`: existing call directory accepted | FAILED (1) |
| `remove_call_dirs` raises again on a failed `rm` (version 1 behavior) | FAILED (4 errors) |
| `freight_call_dir_remove_failed` not written for a status | FAILED (2) |
| A failed directory is counted as done, so it is not tried again | FAILED (1) |
| Running first reply gives `resident_policy` again (version 1 behavior) | FAILED (2) |
| Running first reply gives `first_reply_running` only in a direct mode (version 2 behavior) | FAILED (1) |
| New, change 1: `pilot.py` removes the two variables for the new arms only (version 3 behavior) | FAILED (4) |
| New, change 2: the guest command is not inside `try`; an exception stops the boundary (version 3 behavior) | FAILED (4 errors) |
| New, change 3: a directory with a failed export is deleted again (version 3 behavior) | FAILED (3) |
| New, change 4: the validator admits the resident policy with `FREIGHT_REMOVE_CALL_DIR=1` | FAILED (1) |
| New, change 5: `trace-wrap` installs the handlers after the fork (version 3 behavior) | FAILED (1 error) |

### 14.5 Notes

1. **Events of arm 5 in `lifecycle.jsonl`.** `freight_call_dir_removed`: `sequence`, `call_dir`; once for each deleted directory. `freight_call_dir_remove_failed`: `sequence`, `call_dir`, and `status` (exit status of `rm`) or `error` (class name when the step raised); one for each attempt, also each retry. `freight_call_dir_remove_skipped`: `sequence`, `call_dir`, `reason` (`export_failed`); once for each directory that stays. Every event also has `step`, `phase` and `time_ns`. The `freight_boundary` receipt lists the directories deleted at that boundary in `call_dirs_removed`.
2. **Export state of a call.** The helper reads `freight-direct-<sequence>-<nonce>.json`: `syscalls_export` with `bytes` is a successful export; with `error` a failed export (the directory stays); no file means no export was attempted (no boundary ran for the call; the directory is deleted after the recorded completion). *(Corrected in version 5, section 15: version 4 read a missing `syscalls_export` key as "no export attempted". A decision file without the key is what `direct_boundary` writes when its export step raises: the export was attempted and failed, and the directory is the only copy of the trace.)*
3. **A signal before the fork.** `forward` does nothing when the tool does not exist yet. A TERM that arrives at the wrapper in that moment is lost, the tool starts and runs, and the wrapper ends with the status of the tool. The kit tracer dies from such a TERM. The decision of the lead covers the window of the fork; this is the moment before it.
4. **`python3 -ISB` and `pthread_sigmask`.** Both are available in Python 3.3 and later on Linux. The guest Python is not verified (section 10).
5. Nothing else of sections 10, 12.5 and 13.5 changes.

### 14.6 Repeat the local checks of version 4

The commands of section 11 are the same. `FIVE-ARM-check.py` is the version of digest `0370d28c…`.

## 15. Lead follow-up: version 5 of the kit

One blocker of the reviewer in `exported()` of `checkpoint.py`. One function changed in the same kit `/tmp/opencode/x3-five-arm-kit.oblwix/kit`. `pilot.py` and `trace-wrap` did not change. The full acceptance set ran again on scratch copies only. The complete output is `FIVE-ARM-acceptance-5.log`. The version-4 files are in `FIVE-ARM-v4/`.

### 15.1 The blocker and the fix

**Cause.** `direct_boundary` (`live_boundary.py:485-525`) sets `syscalls_export` in its row only after the `cat` export step returned. When that step raises (`TimeoutExpired`, `OSError`, or the `ValueError` of the output limit inside `guest_exec`), the row has no `syscalls_export` key; when `cat` exits with a status or the output is above `FILE_LIMIT`, the row has `syscalls_export` with `error`. In every case `direct_boundary` then writes the decision file `freight-direct-<sequence>-<nonce>.json`. No host copy of the trace exists. `exported()` of version 4 returned `None` ("no export was attempted") for a file without the key, so `remove_call_dirs` deleted the only copy of the trace at a later boundary.

**Fix.** For an existing decision file, the export succeeded only when `syscalls_export` holds `bytes`. A file without the key, or with `error`, is "export attempted and failed": the directory is kept and `freight_call_dir_remove_skipped` with `reason export_failed` is written (once for that directory). The state "no export was attempted" comes only from an absent decision file. That is also what D4 needs: the stock `consider` runs no boundary for a first reply that still runs (`reason first_reply_running`), so such a call has no decision file, and its directory is deleted at a later boundary after its recorded normal completion.

**Handoff sections 14.1.3 and 14.5.2** are corrected in place (marked *Corrected in version 5*): a decision file without `syscalls_export` is not the file of a call that was still running; it is the file of a call whose export step raised.

### 15.2 Changed digests (SHA-256)

| File | Version 4 (section 14) | Version 5 (now) |
|---|---|---|
| `scripts/zb-trace/stock/checkpoint.py` | `bef964997e9a366907343ed1dbfffa0615fc3e71092210fcba9c238f461a3d94` | `1c23f6fbfe69b78ab3bd18f68aefb01f85c0fa53efa0e7a63d22cd74c5cdeabf` |
| `sha256sums` | `e3007f52d89058201bcc35b4b1babe5fcae1f04e0d775ab61ce474368201d867` | `d8cba41f3a9e0f08c5ea1d6e847fbec332c85d204ddf21b0f7f2b756262819ef` |
| `five-arm.patch` (work directory) | `4927a139f96b7fc38b68f1dc73ee8fb59d149e630aa973af1bb0e35189c1a6ac` | `ab10eaf59cc620913095c9f1bb83d2695334d4a1ec8c283d92f62ed9ff50f478` |
| `five-arm-checkpoint.py` (work copy) | `bef96499…` | `1c23f6fb…` |
| `FIVE-ARM-check.py` | `0370d28c444b844adf3ec579778a74a19940bcc7aa86e77b4ac72452729a925d` | `334fe2337b0fa10c09bab403c189a3d1cd96e955d41eda1d425c2eb3bf95916c` |

Not changed from section 14: `pilot.py` `4559fa61…`, `trace-wrap` `15ee17c6…` and their work copies; not changed from section 2: `runner`, `run-pilot.py`, `pair_cleanup.py`, the probes, `strace`, `verify.py`, `live_boundary.py`. In `sha256sums` only line 42 (`checkpoint.py`) changes. `checkpoint.py` has 1024 lines (version 4: 1022). `patch --fuzz=0 -p5` of `five-arm.patch` on scratch copies of the two control files reproduces both files byte for byte.

New files in the work directory:

| File | Digest |
|---|---|
| `FIVE-ARM-acceptance-5.log` (output of the version-5 run of every check) | `4ae0e3e07f6989dc0b78ed691df4465208d4e751fc54db80a60ed818ba11d08e` |
| `FIVE-ARM-v4-to-v5.diff` (the diff of 15.3) | `985655ed0121ed696ccb025111e09234ba18f0a0fc9b982996c0cc32b4aa6afa` |
| `FIVE-ARM-v4/checkpoint.py` | `bef964997e9a366907343ed1dbfffa0615fc3e71092210fcba9c238f461a3d94` |
| `FIVE-ARM-v4/five-arm.patch` | `4927a139f96b7fc38b68f1dc73ee8fb59d149e630aa973af1bb0e35189c1a6ac` |
| `FIVE-ARM-v4/FIVE-ARM-check.py` | `6d729fdf1dc2149b6e9ce13c40ca89f2547fe492aa7c8d907b90155fb68a8bcd` |
| `FIVE-ARM-v4/FIVE-ARM-developer-handoff.md` (handoff before the corrections and section 15) | `a548a71d9c28c692554af9b7d7f9af205be2893a5d56ed55ceca498a84ae31dc` |

`FIVE-ARM-v4/pilot.py` and `FIVE-ARM-v4/trace-wrap` are the unchanged files.

### 15.3 Diff of the change (`checkpoint.py`, version 4 to version 5)

```diff
--- /tmp/opencode/freight-direct.eMOTvO/FIVE-ARM-v4/checkpoint.py	2026-12-01 20:39:38.248417207 +0000
+++ /tmp/opencode/x3-five-arm-kit.oblwix/kit/scripts/zb-trace/stock/checkpoint.py	2026-12-01 20:40:23.490289284 +0000
@@ -394,12 +394,14 @@
         a = self.a
 
         def exported(call, nonce):
-            """None: no export was attempted. False: the export failed. True: the syscalls file reached the host."""
+            """None: no export was attempted. False: the export was attempted and failed. True: the syscalls file reached the host.
+            direct_boundary writes the decision file after the export step. No file: no boundary ran for the call (for example
+            the tracer still ran at its boundary), so no export was attempted. A file without syscalls_export (the export step
+            raised), or with an error in it: the export failed and the directory is the only copy of the trace."""
             path = a.output/f'freight-direct-{call}-{nonce}.json'
             if not path.exists():
                 return None
-            export = json.loads(path.read_bytes()).get('syscalls_export', {})
-            return None if not export else 'bytes' in export
+            return 'bytes' in json.loads(path.read_bytes()).get('syscalls_export', {})
 
         # (a) The current call, only when its syscalls file reached the host. A failed export keeps the directory as evidence.
         current_dir = DIRECT_CALL.format(sequence=sequence, nonce=trace['nonce'])
@@ -408,8 +410,8 @@
         if current is False:
             self.event('freight_call_dir_remove_skipped', sequence=sequence, call_dir=current_dir, reason='export_failed')
         # (b) An earlier bound call with a recorded normal completion: the first reply or the passive completion.
-        # The directory of a call whose export failed stays as evidence. A call without an export attempt (it was still
-        # running at its boundary) is deleted here, as D4 says.
+        # A call whose export failed keeps its directory as evidence. A call without an export attempt (no decision file,
+        # because the tracer still ran at its boundary) is deleted here, as D4 says.
         life = [json.loads(line) for line in self.events.read_text().splitlines()]
         done = {r['call_dir'] for r in life if r['event'] == 'freight_call_dir_removed'}
         skipped = {r['call_dir'] for r in life if r['event'] == 'freight_call_dir_remove_skipped'}
```

### 15.4 Check results of version 5

All checks ran on scratch copies under `/tmp/opencode/x3-check.*`, `/tmp/opencode/x3-pilot.*`, `/tmp/opencode/x3-neg.*` and `/tmp/opencode/x3-scratch.*`; the copies are removed. `pilot.py` never ran inside the control, X2, X1 or new kit directories. The two variables were unset.

| # | Check | Result |
|---|---|---|
| A1 | `sha256sum --strict --quiet -c sha256sums` in the new kit | PASS |
| A2 | `diff -rq` control kit against new kit | PASS: only `pilot.py`, `checkpoint.py`, `sha256sums` differ; only in new: `trace-wrap` |
| A3 | Digests of `runner`, `run-pilot.py`, `pair_cleanup.py`, the probes, `strace`, `verify.py`, `live_boundary.py` | PASS: equal to section 2 |
| A4 | Control, X2 and X1 kits | PASS: `sha256sum --strict --quiet -c sha256sums` passes in each; 0 files changed in them after 20:35 today; no `__pycache__`, no `prepared/` |
| B1 | `python3 -B -m unittest -v test_checkpoint test_freight_release` | PASS: 12 tests |
| B2 | `check_x2.py -v` | PASS: 1 test, 20 subtests entered, 0 failures, 0 errors |
| B3 | `X2-untraced-control-off-policy-check.py -v` | PASS: 1 test, 6 subtests entered, 0 failures, 0 errors |
| C1 | `FIVE-ARM-check.py -v`, all items | PASS: 28 tests |
| C2 | Subtests of `FIVE-ARM-check.py` | PASS: 114 subtests entered, 0 failures, 0 errors; three runs gave the same result |
| C3 | The fix with the real `direct_boundary` (new `RealBoundaryRemovalTest.test_export_failure_keeps_the_directory`, 5 subtests) | PASS: `trace_before` and `consider` run with the real `direct_boundary` of the kit; `live_boundary.guest_exec` is mocked so that the `cat` of `syscalls` raises `TimeoutExpired`, raises `OSError`, raises `ValueError`, returns more than `FILE_LIMIT` bytes, or exits with status 1. In the three raising cases the decision file has no `syscalls_export` key (what the real `direct_boundary` writes) and no host copy exists; in the two other cases the key holds the error. In all five cases: no `rm` call (the directory is kept), one `freight_call_dir_remove_skipped` with `reason export_failed`, `call_dirs_removed []`, the action `checkpoint` |
| C4 | D4 with the real `direct_boundary` (new `RealBoundaryRemovalTest.test_running_at_the_boundary_is_deleted_after_its_completion`) | PASS: a first reply that still runs gets `reason first_reply_running`, no `freight_trace_decision`, no decision file, no export, no removal step (the receipt has no `call_dirs_removed`) and no skip event. After its passive completion, the next boundary runs the real `direct_boundary` for the new call (export copied to the host) and `rm` deletes `call-1` and `call-2`: two `freight_call_dir_removed`, no skip event |
| C5 | Synthetic decision files (item 4) | PASS: the wrong expectation is corrected: a decision file without `syscalls_export` (the export step raised) is kept with the skip event; a file with `error` is kept; a file with `bytes` is deleted; a call without a decision file is deleted after its recorded completion; the other 14 cases of section 14.4 (C4, C5) unchanged |
| C6 | Items 1, 2, 3, 5, 6, the wrapper and the `STARTUP` script | PASS: same results as section 14.4 |
| D | Scratch pilot runs | PASS: `resident`, `stock-all`, `machinery`, `direct-execute`, `direct-execute-clean` pass the mode line, `prepared/` exists, stop at line 53 (`FileNotFoundError` for `aenv`); `off`, `direct-shadow` and no argument the same; `bogus` and `Resident`: `AssertionError` at line 14, no `prepared/`; the control kit copy rejects `resident` at line 14 |
| E | Work copies | PASS: `five-arm-pilot.py`, `five-arm-checkpoint.py`, `trace-wrap` in the work directory are byte-identical to the kit files |
| F | Negative controls | PASS: 28 mutations of scratch copies, each one detected; one new for this fix |

Negative controls of version 5 (the 27 of section 14.4 with the same results, and one new row; every row failed as intended; the unmodified kit passes all checks):

| Change | Result |
|---|---|
| The 27 rows of section 14.4 | each FAILED as before (from 1 to 21 failures, or errors) |
| New: `exported()` of version 4 (no `syscalls_export` key is read as "no export attempted") | FAILED (4): the real `direct_boundary` with a raising `cat` deletes the only copy in the three raising cases, and the synthetic file without the key is deleted |

### 15.5 Notes

1. The export state of a call is now read from its decision file as the real `direct_boundary` writes it (14.5.2, corrected). The `RAISED` state (no key) and the `FAILED` state (`error`) have the same result: the directory is kept, with the same reason `export_failed`.
2. A first reply that still runs at its boundary never produces a decision file in the stock flow (`consider` gives `first_reply_running` and runs no boundary), so D4 holds without a special case in `exported()`. Under the resident policy with a direct mode, `consider` also runs no boundary for a running first reply.
3. The kept directory of a call whose export step raised has no host copy. Its `syscalls` file stays in the guest; the operator can read it after the run if the run directory of the guest is still available. Nothing in the kit exports it later.

### 15.6 Repeat the local checks of version 5

The commands of section 11 are the same. `FIVE-ARM-check.py` is the version of digest `334fe233…`.
