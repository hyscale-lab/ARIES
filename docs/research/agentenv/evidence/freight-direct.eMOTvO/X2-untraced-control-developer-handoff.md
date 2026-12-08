# X2 untraced control: developer handoff

Status: done, local checks only. One file changed in a private copy of the frozen X2 kit: `pilot.py`, plus its one line in `sha256sums`. No native run, no worker access, no repository change.

## New kit

- Path: `/tmp/opencode/x2-off-kit.aiuGtx/kit`. Built with `mktemp -d /tmp/opencode/x2-off-kit.XXXXXX` and `cp -a` from `/tmp/opencode/x2-no-deadline.OzisCX/kit-build.QwYGOh/kit`.
- `diff -rq` against the frozen X2 kit lists only `pilot.py` and `sha256sums`.
- Patch: `/tmp/opencode/freight-direct.eMOTvO/pilot-off.patch` (`diff -u` of the two `pilot.py` files). `patch --fuzz=0 -p0` on a scratch copy of the X2 `pilot.py` reproduces the new file byte for byte.

## Digests (SHA-256)

| File | Frozen X2 | New kit |
|---|---|---|
| `pilot.py` | `a99d42d2d1fc7c4e62913771a2bc90a3a627a988b801e141ea7d82b54899ece8` | `fd7e8a12332fcf7aec82fb3dff5763270653cbb3609c087cc2f154560a381adc` |
| `sha256sums` | `8c038a91f3dcc758931e40f4e437e9a043531827468575c8bb1cd2fcbb04072c` | `b8c4620cf08447507245dbff71f2023e9575347be7e0142bb25d60aa9a44ed01` |

Unchanged in the new kit, equal to the ticket: `scripts/zb-trace/stock/checkpoint.py` `a56492287b6747d155140de9c8498c2a3df5c04fb0fb04abb2dd43003a196811`; `runner` `a14157174c2346239eabf0b7fb8758c51ff6ac3f70101d16a1343ba3c8ffcfbc`; `scripts/zb-trace/stock/run-pilot.py` `8baf871adfe77e089e352b20242caa8a7e52f4484aacedb08a9cc33e9ec6a695`; `pair_cleanup.py` `e41425d9646be9d4fd0199b24f02ddd20f478ec7811a6559e7461ec6885a070e`.

Work-directory artifacts: `pilot-off.patch` `2d6ca5b71cd14266ee5f1ce64b279a4001e95a75151a74e1b1e0cc51fd784f8f`; `X2-untraced-control-ast-check.py` `f3f7557bc96bbb3e01e684dd1fa02de8917cc895ab7a8f46e24c6b2d1ebe6c54`; `X2-untraced-control-off-policy-check.py` `42f8c4ebdcc31baeb865e0ad823f8228ecab80e74c6212766089b9a36635d81a`.

Frozen kits after the work, unchanged: X2 `sha256sums` `8c038a91…4072c`, X2 `pilot.py` `a99d42d2…99ece8`, X2 `sha256sum -c` passes. X1 (`/tmp/opencode/x1-execute.yd81T2/kit`) `sha256sums` `e25fd422ec80ba9952ef88e0c446f99b73fa5d722466f2a24dafa7d2645ae9da`, X1 `sha256sum -c` passes. No `__pycache__` and no `prepared/` in either frozen kit. The aries repository was not written: status clean, HEAD `194acee649ccc2e2b98b47237c013c3ac638c0a6`.

## Exact diff (`pilot-off.patch`)

```diff
--- /tmp/opencode/x2-no-deadline.OzisCX/kit-build.QwYGOh/kit/pilot.py	2026-12-01 08:16:12.320660435 +0000
+++ /tmp/opencode/x2-off-kit.aiuGtx/kit/pilot.py	2026-12-01 13:15:27.119505259 +0000
@@ -3,7 +3,7 @@
 
 Runs as root inside the namespaces of the F1 scope (the way the earlier kits ran
 inside their service). Model: optimistic-real-freight-pair-v2/pilot.py.
-Usage: pilot.py KIT SCOPE RUN [direct-shadow|direct-execute]
+Usage: pilot.py KIT SCOPE RUN [off|direct-shadow|direct-execute]
 """
 import ast, hashlib, json, os, pwd, subprocess as sp, sys, time
 from pathlib import Path as P
@@ -11,7 +11,7 @@
 
 os.umask(0o077)
 kit, scope, run = P(sys.argv[1]).resolve(), P(sys.argv[2]), sys.argv[3]
-MODE = sys.argv[4] if len(sys.argv) > 4 else 'direct-shadow'; assert MODE in ('direct-shadow', 'direct-execute')
+MODE = sys.argv[4] if len(sys.argv) > 4 else 'direct-shadow'; assert MODE in ('off', 'direct-shadow', 'direct-execute')
 base = P('/local/zb-study3-stock'); src = base/'freight-dispatch-shift'
 snap = '01a22655-3ec1-79b1-bdff-6e8f54771b9b'
 ARTIFACT = 'c9b3af973c3ae78b1f16e9a84066676136d6c62a6d1206ee260cabded38f6363  /workspace/dispatch'
@@ -56,14 +56,18 @@
         assert sha(kit/name) == h; call('upload', vm, kit/name, LIVE + '/' + name); call('exec', vm, 'chmod', '500', LIVE + '/' + name)
         assert call('exec', vm, 'sha256sum', LIVE + '/' + name).decode().split()[0] == h
     stage = 'stage-direct'
-    call('exec', vm, 'sh', '-ec', f'test -d /workload/rootfs/opt && test ! -e {DROOT} && mkdir -m 700 {DROOT}')
-    for name, mode, h in (('strace', '500', TRACER), ('verify.py', '400', VERIFIER)):
-        call('upload', vm, kit/name, DROOT + '/' + name); call('exec', vm, 'chmod', mode, DROOT + '/' + name)
-        assert call('exec', vm, 'sha256sum', DROOT + '/' + name).decode().split()[0] == h
-    # C1b pattern: owner equal to the workload UID, so the tracer can create call directories.
-    staged = call('exec', vm, 'runc', 'exec', '--user', '0:0', 'zb-workload', 'sh', '-ec',
-                  f'[ "$(id -u)" = 0 ] && [ ! -L /opt/aries-freight-direct ] && chown 0:0 /opt/aries-freight-direct /opt/aries-freight-direct/strace /opt/aries-freight-direct/verify.py && chmod 700 /opt/aries-freight-direct && ls -lan /opt/aries-freight-direct && test -w /opt/aries-freight-direct')
-    (prep/'direct-staging.txt').write_bytes(staged); r['direct_staged_ns'] = time.monotonic_ns(); dump()
+    if MODE == 'off':
+        # run-pilot.py copies this document for every non-direct mode, and off never reads it (the only reader is live_boundary.py:208, inside identity(), which only Pilot.audit calls, in the optimistic modes).
+        (prep/'freight-live-pins.json').write_text(json.dumps({'live-export': POINTS['live-export'], 'strace': TRACER}))
+    else:
+        call('exec', vm, 'sh', '-ec', f'test -d /workload/rootfs/opt && test ! -e {DROOT} && mkdir -m 700 {DROOT}')
+        for name, mode, h in (('strace', '500', TRACER), ('verify.py', '400', VERIFIER)):
+            call('upload', vm, kit/name, DROOT + '/' + name); call('exec', vm, 'chmod', mode, DROOT + '/' + name)
+            assert call('exec', vm, 'sha256sum', DROOT + '/' + name).decode().split()[0] == h
+        # C1b pattern: owner equal to the workload UID, so the tracer can create call directories.
+        staged = call('exec', vm, 'runc', 'exec', '--user', '0:0', 'zb-workload', 'sh', '-ec',
+                      f'[ "$(id -u)" = 0 ] && [ ! -L /opt/aries-freight-direct ] && chown 0:0 /opt/aries-freight-direct /opt/aries-freight-direct/strace /opt/aries-freight-direct/verify.py && chmod 700 /opt/aries-freight-direct && ls -lan /opt/aries-freight-direct && test -w /opt/aries-freight-direct')
+        (prep/'direct-staging.txt').write_bytes(staged); r['direct_staged_ns'] = time.monotonic_ns(); dump()
     (prep/'role-bindings').mkdir(mode=0o700)
     os.environ.update(STOCK_REPLAY_BINARY=str(kit/'runner'), POINT_BINDINGS=str(prep/'role-bindings'),
                       FREIGHT_LIVE_PROBE=str(kit/'scripts/zb-trace/stock/callback.py'))
```

`sha256sums` line 4 changes from `a99d42d2…  ./pilot.py` to `fd7e8a12…  ./pilot.py`. No other line changes. The new `pilot.py` has 105 lines (X2: 101). The `off` branch writes this document (161 bytes, below the 4096 limit of `run-pilot.py:110`):

```json
{"live-export": "6ed5815c711c58af745a4bd02d9937af6e6c0636061cd40a2f3bab0ca304510e", "strace": "d8debd7edd4ddbb4d1e7719f261c31865b1df31d9800872721cc845b759faccf"}
```

## Checks and results

All Python runs used `python3 -B`. The pilot runs and the test runs used scratch copies under `/tmp/opencode/x2-off-scratch.*`, now removed.

| # | Check | Result |
|---|---|---|
| 1 | `sha256sum --strict --quiet -c sha256sums` in the new kit | PASS |
| 2 | `diff -rq` frozen X2 kit against new kit | PASS: only `pilot.py` and `sha256sums` |
| 3 | Unchanged digests `checkpoint.py`, `runner`, `run-pilot.py` equal to the ticket | PASS |
| 4 | AST check, `X2-untraced-control-ast-check.py` (see notes 2 and 3) | PASS; 8 negative controls fail as intended |
| 5 | Scratch X2 copy, `python3 -B pilot.py KIT SCOPE RUN off` | PASS: `AssertionError` at line 14, exit 1, no `prepared/` |
| 6 | Scratch new copy, `off` | PASS with note 4: no `AssertionError`; `prepared/` created (mode 700); stops at line 34 with `FileNotFoundError: [Errno 2] No such file or directory: '/local/zb-study3-stock/cli-bundle/aenv'` |
| 7 | Scratch new copy, unknown mode `bogus` | PASS: `AssertionError` at line 14, no `prepared/` |
| 8 | Scratch new copy, no mode argument | default `direct-shadow` admitted, stops at line 34 (extra check) |
| 9 | Synthetic `off` policy check, `X2-untraced-control-off-policy-check.py` | PASS: 6 subtests (before, at, after `next_request_ns`; with and without the probe environment) |
| 10 | `python3 -B -m unittest -v test_checkpoint test_freight_release` | PASS: 12 tests |
| 11 | `/tmp/opencode/x2-no-deadline.OzisCX/check_x2.py -v` against the new kit | PASS: 20 subtests entered, 0 failures, 0 errors |
| 12 | Reading check: `prep/` files that `run-pilot.py` reads for `off` | PASS: `restored-id` (line 59), `roster.json` (81), `snapshot.txt` (99–100), `freight-live-pins.json` (109) |

Details for checks 4, 9 and 12:

- Check 4. The `If` node with test `MODE == 'off'` has a one-statement body: one `write_text` call on `freight-live-pins.json`. The statement, when executed with the file constants, writes the document above. The `orelse` has six statements (X2 lines 59, 60, 64, and three on line 66). Their `ast.dump` equals the X2 `ast.dump`, in order. Their source text equals the X2 text with 4 spaces added after each newline. Lines 1–58 differ only at lines 6 and 14. X2 lines 67–101 equal new lines 71–105. At module level only the docstring, the line 14 `assert` and the `try` block differ. The `MODE` assignment (default `direct-shadow`) is unchanged. Negative controls: X2 file as input, one moved token changed, one later line changed, one continuation line shifted, the document content changed, the usage line reverted, the default changed, a second body statement. All fail.
- Check 9. With `freight_live_trace='off'`: (a) `now()` 100 before `next_request_ns` 101: `consider` returns `{'action': 'checkpoint'}`, receipt reason `stock_checkpoint`; (b) `now()` 101 and 102: `consider` returns `{'action': 'live'}`, receipt reason `next_request_already_due`. `live_boundary.boundary` and `direct_boundary` are never called in any case. In all cases `Pilot.live_probe` is called with `first-reply` and `pre-publish`, and `Pilot.host_cut` with `first-reply`. With `FREIGHT_LIVE_PROBE` and `POINT_BINDINGS` set, `probe_adapter.measured` receives `first-reply` and `pre-publish`, and `host_cut.edge` receives `first-reply`. Receipt `trace_status` is `off`. Negative controls on scratch copies of `checkpoint.py`: `traced` true for `off` makes 6 subtests fail; the deadline veto removed for `off` makes the 4 at-or-after subtests fail. The check also passes against the frozen X2 copy, because `checkpoint.py` is the same file.
- Check 12. `run-pilot.py:85` reads `restored-workload-state.json` only without `--freight-disposable-arm`. Line 62 compares paths and reads no file content. Nothing else in the kit reads `direct-staging.txt`, `direct_staged_ns` or `stage-direct`; `off` does not write them.

Ticket claims that I confirmed: `run-pilot.py:107–112` reads `prepared/freight-live-pins.json` for `off`; `run-pilot.py:265` accepts `off`; `checkpoint.py:323` calls the trace boundary only when `traced`; `checkpoint.py:339–340` keeps the elapsed veto for `off`; Go `main.go:175–181` sends `trace-probe` for `off` and `trace-before` only for `on` or the optimistic modes; `freight_lifecycle.go:69–74` accepts `off`; `freight_lifecycle.go:144–153` sets `traceNonce` only after `trace-before`.

## Did not match the ticket

1. **Reader location.** `live_boundary.py:208` is inside `identity()` (def at line 193), not inside `boundary()` (def at line 330). `boundary()` does not call `identity()`. The only caller on the runner path is `Pilot.audit` at `checkpoint.py:750`, inside its `OPTIMISTIC_MODES` block. `live_native_fixture.py:153,260` (a fixture) also calls it. The conclusion of the ticket holds: `off` never reads the document. I wrote the comment line with this corrected fact, so the comment text differs from the ticket parenthetical.
2. **`ast.get_source_segment` equality.** It holds for the four single-line statements. For the two multi-line statements (X2 lines 60–62 and 64–65) the segment includes the indentation of the continuation lines, and the move adds 4 spaces there. A literal comparison cannot pass for a correct move. I checked `ast.dump` equality and the "+4 spaces after each newline" text equality instead (check 4).
3. **Line numbers 67–101.** The new file has 4 more lines, so X2 lines 67–101 are new lines 71–105. I compared with that shift.
4. **`prepared/result.json` in the scratch run.** The ticket expects the new copy to create `prepared/result.json` before it stops at line 34. The code cannot do this: line 27 creates `prepared/`, the stop is at line 34, and the first `dump()` is at line 42. Observed: `prepared/` exists, `result.json` does not exist. I did not move `dump()`, because the ticket permits no other change.
5. **`check_x2.py` has no kit argument.** I set `PYTHONPATH` to the scratch copy of `scripts/zb-trace/stock` in the new kit (the way of the X2 handoff) and confirmed that `checkpoint.__file__` is in that copy.

## Repeat the local checks

```sh
new=/tmp/opencode/x2-off-kit.aiuGtx/kit
x2=/tmp/opencode/x2-no-deadline.OzisCX/kit-build.QwYGOh/kit
work=/tmp/opencode/freight-direct.eMOTvO
s=$(mktemp -d /tmp/opencode/x2-off-scratch.XXXXXX); cp -a "$x2" "$s/x2"; cp -a "$new" "$s/new"

(cd "$new" && sha256sum --strict --quiet -c sha256sums)
diff -rq "$x2" "$new"
python3 -B "$work/X2-untraced-control-ast-check.py" "$s/x2/pilot.py" "$s/new/pilot.py"
(cd "$s/x2" && python3 -B pilot.py "$s/x2" "$s/scope" r1 off)        # AssertionError, line 14
(cd "$s/new" && python3 -B pilot.py "$s/new" "$s/scope" r1 off)      # stops at line 34, FileNotFoundError for aenv
(cd "$s/new" && python3 -B pilot.py "$s/new" "$s/scope" r1 bogus)    # AssertionError, line 14
PYTHONPATH="$s/new/scripts/zb-trace/stock" python3 -B "$work/X2-untraced-control-off-policy-check.py" -v
(cd "$s/new/scripts/zb-trace/stock" && python3 -B -m unittest -v test_checkpoint test_freight_release)
PYTHONPATH="$s/new/scripts/zb-trace/stock" python3 -B /tmp/opencode/x2-no-deadline.OzisCX/check_x2.py -v
mkdir -p "$s/patch" && cp "$x2/pilot.py" "$s/patch/pilot.py" && (cd "$s/patch" && patch --fuzz=0 -p0 pilot.py < "$work/pilot-off.patch" && cmp pilot.py "$new/pilot.py")
```

The local checks do not qualify a native run. The native `off` run waits for the tester and reviewer decisions and for lead approval.
