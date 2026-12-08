# S1 shadow receipt

**Run status: stopped by a stop condition. The replay ended at 11 of 15 calls.
Scope closed by the approved teardown.**

Date: 2026-12-01. `RUN=9d47d097…`. No cancellation or timeout. No second
attempt.

## 1. Kit and staging

- Stock tree assembled as the handoff item 2 says, in
  `/tmp/opencode/s1-shadow.KK1Cdf/stock`: copy of
  `.cache/check-optimistic-census-15s` from `freight-optimistic-live-skip`,
  `git apply scripts/snapshot-trace/freight-direct.patch`, then `classify.py`
  and `live_boundary.py` from `experiment/freight-i2-lite-direct`.
- Runner `.cache/aries-freight-direct-linux-amd64`: SHA-256
  `a14157174c2346239eabf0b7fb8758c51ff6ac3f70101d16a1343ba3c8ffcfbc` (match).
- Kit `/tmp/opencode/s1-shadow.KK1Cdf/kit`, 192 files, `sha256sums` digest
  `0f7b9157e716568329a980ad0a06585764900972b63b4fe43764547ff1cc1508`:
  runner, kit `strace` `d8debd7e…` and `verify.py` `3648b2e3…`, the patched
  `scripts/zb-trace`, the five probe modules of the earlier kit
  (`probe_adapter.py`, `host_cut.py`, `callback.py`, `check_point.py`,
  `stage_receipt.py`; digests equal to its `freeze.sha256`), `guest-point`
  `9ebfa528…`, `live-export` `6ed5815c…`, `pair_cleanup.py`, `pilot.py`
  `a9a96cda…`. Verified on the worker with `sha256sum -c`.
- Scope: `F1C-scope-serve.sh` `d645d682…` (approved), fresh, seed only. A5
  checks as in F1: pass. Server `pid=803982`, `ublk pid=804033`.
- Staging in the VM: `/run/aries-freight-live` tmpfs with `guest-point` and
  `live-export` (earlier kits); `/workload/rootfs/opt/aries-freight-direct`
  with `strace` (0500) and `verify.py` (0400), owner `0:0` = workload UID,
  directory 0700 writable (C1b pattern).
- Root text used for the pilot (not an F1 text):
  `sudo -n nsenter -t <server pid> -n -m -- python3 -B kit/pilot.py kit <scope> <run>`.
  The pilot follows `optimistic-real-freight-pair-v2/pilot.py` and hands the
  prepared tree to the operator at the end.

## 2. Run

`run-pilot.py <prep> <out> --base /local/zb-study3-stock --service f1-<RUN>
--tb41-dir /local/zb-study3-stock/freight-dispatch-shift --checkpoint
--freight-disposable-arm stock --freight-live-trace direct-shadow`.

| Item | Value |
| --- | --- |
| VM from the launch response | `01a23074-e9eb-7c92-ac25-e7ef7a7e7f85` (seed) |
| Tool calls dispatched / replies | 11 / 11 of 15 |
| Waits started | 34 of 61 |
| Boundaries with a decision | 10 (steps 4, 5, 6, 7, 8, 9, 11, 13, 14, 16) |
| Candidates (`candidate=true`) | **2 of 15**: sequence 1 (step 4), sequence 7 (step 11) |
| Verifier pass | **9 of 10**; refusal at sequence 11 (step 16): `Malformed syscall delimiter` |
| Decision status | `trace_received` 9, `trace_unknown` 1 |
| Veto histogram (`candidate_reason`) | `carried_live_effects` 4; `unqualified_observation` 3 (one is the refused call); `no_concrete_effect_observed` 2; `concrete_effect` 1. All 10 rows carry `effect_scope=unverified-capture`. |
| Tool gaps | 12 distinct, **93** in total over 10 rows (10 or 11 per row; 1 for the refused row). The nine standard gaps on 9 rows; `unsupported-trace-record` on 2 rows; `unverified-tool-start` on 1 row. |
| Syscalls exported | 46859 to 906135 bytes, median 72120 |
| Duration | total 533 s: staging 1.2 s, 31.6 s before the runner, replay 500 s |
| Memory points | 37 guest memory points, 37 checked points, 498 host samples, 35 host cuts |
| Publications / restores | 4 published, 4 restore-ready; catalog 1 → 5 records |
| Oracles | not reached |

## 3. Stop condition

Sequence 11 (step 16, `exec_command`, exit 0, 6.6 s): `verify.py` refused
with `Malformed syscall delimiter`. The decision became `trace_unknown`
(`unqualified_observation`, `observer_drained=false`). The next stock
checkpoint then ended with `native_error: "stock checkpoint: EOF / exit
status 1"` and the replay exited 1. Not in the fix classes: a real trace row
shape that the verifier refuses, and the prototype path after a refused
verifier (the publication helper exits 1 instead of carrying the call).

## 4. Close and stock scope

Cleanup in the pilot (lineage-verified, earlier kit rule): deleted the owned
VM `01a2307c-dc7f-…` (source and its restored replacements), `empty_after:
true`. Roster at the end: empty. Owner checks: server PID and start ticks
equal to the freeze record. Teardown `--check`: CHECK-PASS. Close:
`closed: server, registry, ublk daemon and serve script exited; stock set
unchanged (8 tasks)`. Serve log `exit=0`. No F1 process remains.

Stock scope: the same 8 tasks and start ticks before, during and after
(355422 bash 718745; 355434 docker-registry 718760; 355435 server 718760;
355475 uvm-ublk-daemon 718765; 392879, 581641, 583774, 584020 firecracker).
No file of the stock scope was read, none changed, none signalled.

## 5. Decisions for the lead

1. The `Malformed syscall delimiter` row at step 16: the real tracer output
   has a row shape that `verify.py` refuses. The raw trace is in the spool
   (`freight-direct-11-….syscalls`), by design.
2. The prototype after a refused verifier: carry the call as unqualified and
   continue the stock publication, or stop the replay by design.
3. Candidates so far: 2 of 11 observed calls, both with
   `no_concrete_effect_observed`. Four calls (steps 18 to 20) were not
   reached.
