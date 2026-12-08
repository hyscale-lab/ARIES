# S1 shadow receipt 2

**Run status: complete. 15 calls, 61 waits, both oracles pass. Scope closed
by the approved teardown.**

Date: 2026-12-01. Prototype `fa62b4d` (`f876001`, `6e36687`, `fa62b4d` on top
of `0aebdb7`). `RUN=5f319cdf…`. No cancellation or timeout. No second
attempt.

## 1. Kit

Tree re-assembled in `/tmp/opencode/s1-shadow2.*/stock` as the handoff says:
copy of the base `.cache/check-optimistic-census-15s`, patch from the branch
head, `classify.py` (`d3eba5b5…`) and `live_boundary.py` (`7d154209…`) from
`fa62b4d`. Runner `a1415717…` (match). Kit 192 files, `sha256sums` digest
`14d48b60c2bad89be7d829e8edbb50a6cdb414917fead755b8b24dc43d5a763a`; same
recipe as run 1 (kit `strace` `d8debd7e…`, `verify.py` `3648b2e3…`, the five
probe modules, `guest-point`, `live-export`, `pair_cleanup.py`, `pilot.py`
`a9a96cda…`). Verified on the worker.

## 2. Run

Scope: approved launcher `d645d682…`, fresh, seed only; A5 pass; server
`pid=808829`, `ublk pid=808863`. Staging and the root pilot text as in run 1.
Command: `run-pilot.py … --service f1-<RUN> --checkpoint
--freight-disposable-arm stock --freight-live-trace direct-shadow`.

| Item | Value |
| --- | --- |
| VM from the launch response | `01a23091-c63f-7311-a092-1966f3dc13ff` (seed) |
| Tool calls dispatched / replies | **15 / 15** |
| Waits started | **61 / 61** |
| Decisions (`freight_trace_decision`) | 13: steps 4 to 9, 11, 13, 14, 16, 18, 19, 20. Steps 12 (`tool_progress`) and 17 (restore boundary) had no traced Consider. |
| Candidates | **4 of 15**: sequence 1 (step 4), 6 (step 9), 7 (step 11), 15 (step 20) |
| Verifier pass | **10 of 13**. Refusals: sequences 11, 13, 14, all `Malformed syscall delimiter` |
| Veto histogram (`candidate_reason`) | `no_concrete_effect_observed` 4 (the candidates); `carried_live_effects` 4; `unqualified_observation` 3 (the refused calls); `concrete_effect` 2. All 13 rows `effect_scope=unverified-capture`. |
| Tool gaps | 11 distinct, **103** in total over 13 rows (10 per received row, 1 per refused row) |
| Syscalls exported | 13 files, 46876 to 3473823 bytes, median 99575 |
| Duration | total 831 s: replay 768 s, 31.6 s before the runner, oracle 0.2 s |
| Memory points | 53 guest memory points, 53 checked points, 766 host samples, 59 host cuts |
| Publications / restores | 8 published, 8 restore-ready; catalog 1 → 9 |
| Oracles | artifact `c9b3af97… /workspace/dispatch` match; independent final script `b043a495…` match |

## 3. Verifier refusals: first failing row

Same shape in all three: 9 rows fail per file, all `Malformed syscall delimiter`.

- Sequence 11 (27304 rows), row 4126:
  `371   1796111714.876966 clone3({flags=CLONE_VM|CLONE_FS|CLONE_FILES|CLONE_SIGHAND|CLONE_THREAD|CLONE_SYSVSEM|CLONE_SETTLS|CLONE_PARENT_SETTID|CLONE_CHILD_CLEARTID, child_tid=0x7f98f5608990, parent_tid=0x7f98f5608990, exit_signal=0, stack=0x7f98f4e08000, stack_size=0x7fff40, tls=0x7f98f56086c0} => {parent_tid=[375]}, 88) = 375`
  Second kind, row 8044:
  `375   1796111715.772833 <... getsockname resumed>{sa_family=AF_INET, sin_port=htons(42221), sin_addr=inet_addr("127.0.0.1")}, [128 => 16]) = 0`
- Sequence 13 (26940 rows), row 3750: the same `clone3({…} => {parent_tid=[438]}, 88) = 438`; row 7673: the same `getsockname resumed>{…}, [128 => 16]) = 0`.
- Sequence 14 (26982 rows), row 3752: `clone3({…} => {parent_tid=[485]}, 88) = 485`; row 7684: `getsockname resumed>{…}, [128 => 16]) = 0`.

The tokenizer of `verify.py` does not accept the `=> {…}` structure of a
`clone3` row and the `[128 => 16]` bracket of a resumed `getsockname` row.
The prototype fix worked: the syscalls files were exported and kept, and the
replay continued.

## 4. Close and stock scope

Pilot cleanup (lineage rule of the earlier kit): deleted the owned VM
`01a2309d-ee5e-…` and its lineage, `empty_after: true`. Roster at the end:
empty. Owner checks: server PID and start ticks equal to the freeze record.
Teardown `--check`: CHECK-PASS. Close: `closed: server, registry, ublk daemon
and serve script exited; stock set unchanged (8 tasks)`. Serve log `exit=0`.
No F1 process remains.

Stock scope: the same 8 tasks and start ticks before, during and after
(355422 bash 718745; 355434 docker-registry 718760; 355435 server 718760;
355475 uvm-ublk-daemon 718765; 392879, 581641, 583774, 584020 firecracker).
No file of the stock scope was read, none changed, none signalled.
