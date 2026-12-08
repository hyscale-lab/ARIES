# Five-arm set: arm 5 `direct-execute-clean` result

**Status: completed, with one finding for the lead.** One native Freight Dispatch replay ran in arm `direct-execute-clean` (kit version 5, cold seed) inside the X2 measurement setup. The pilot completed 15 requests, dispatches and replies, and 61 wait start/end pairs. There were 7 publications, 6 skips, 13 restores and 13 guest call-directory removals. Every skip has its no-publication proof, its source exit, HTTP 404 and an unchanged catalog. All 13 exported traces passed the verifier. Both final oracles passed. The approved teardown closed the scope. The stock scope did not change.

**Finding.** D4 says: "A call that still runs at its boundary is deleted at the next boundary." This did not occur for calls 8 and 12. Their first reply has status `-1` (the process was still running), no export was attempted for them, and their passive completion (exit `0`) was recorded only after `session_end`, after the last boundary. The kit rule deletes such a directory at a later boundary only after a recorded normal completion (`checkpoint.py:412–431`). No removal event exists for calls 8 and 12. The safety rule of the lead (no removal of a directory of a call without a recorded normal completion) held for all 13 removals. Section 4 gives the evidence.

**Answer.** Arm 5 is arm 4 plus the removal of the guest call directory after each decision. Against arm 4 the session is 5.1 s shorter, host CPU is 12.9 CPU seconds lower, the service charge is 103.9 MiB lower and the seven publications are 165.0 MB smaller in sum. These differences have the sign of "faster" and are too large to come from the removal of 12.5 MB of guest trace files; the two runs differ in their cold start and in their page cache. The only direct measure of the removal is the Consider phase, where `rm -rf` runs: its sum is 1.03 s longer than in arm 4 (median 0.17 s longer) over 13 removals. The removal has no measurable cost outside that.

## 1. Run record

| Item | Value |
|---|---|
| Arm | 5 `direct-execute-clean`: pilot argument `direct-execute-clean`; the pilot sets `FREIGHT_REMOVE_CALL_DIR=1` for the runner; `FREIGHT_POLICY` unset (the operator shell held no `FREIGHT_*` variable) |
| Run ID | `ce8712e8a386d37a1c025c8888037900c8d475b04932a796a7fdcc5c171a9508` |
| Worker spool | `/users/vvtrunov/f1-native-ce8712e8a386d37a1c025c8888037900c8d475b04932a796a7fdcc5c171a9508` |
| Scope | `/local/zb-study3-stock/f1-ce8712e8a386d37a1c025c8888037900c8d475b04932a796a7fdcc5c171a9508` |
| Unit | `x2-freight-ce8712e8….service`, cgroup `/system.slice/x2-freight-ce8712e8….service` |
| Kit version 5 | `sha256sums` `d8cba41f…819ef`, `pilot.py` `4559fa61…f75cec`, `checkpoint.py` `1c23f6fb…cdeabf`, `strace` `d8debd7e…accf` (2,699,824 bytes), `trace-wrap` `15ee17c6…`, `runner` `a1415717…`, `run-pilot.py` `8baf871a…` |
| Launcher, teardown, CLI wrapper, seed manifest, meter | `d645d682…`, `92ce1076…`, `e9e013d7…`, `7d725507…`, `bfda3029…` |
| Pilot command | approved X2 join form, `… /usr/bin/python3 -B "$KIT/pilot.py" "$KIT" "$SCOPE" "$RUN" direct-execute-clean` |

Kit transferred, manifest passed on the worker, no `prepared/`, no `__pycache__`.

Timeline (UTC, worker clock):

| Time | Step |
|---|---|
| 00:51:10Z | Read-only preflight: cgroup v2, `sudo -n`, the same eight stock tasks, four `firecracker` processes all stock, no live unit, meter digest matched |
| 00:51:30Z | Launcher `--check` printed `CHECK-PASS`; `systemd-run` (same properties as the earlier cold-seed runs) |
| 00:52:12Z | Launcher copied and verified 23 seed files; catalog seed-only |
| 00:52:39Z | `serving`. Server PID `919449`, start ticks `26937545`. Registry data bind `ro,relatime`. No default route. `stock-after: 8 tasks, 4 firecracker` |
| 00:52:40Z | Membership: serve `918906/26933223`, server `919449/26937545`, registry `919418/26937440`, ublk `919483/26937550` in the unit cgroup; pool VMMs `919531`, `919532`; observer PID `920202` outside (session `1882`); `MainPID` = `serve.pid`; zero stock PIDs in the unit cgroup; `memory.current` 3,300,892,672 |
| 00:52:40–00:52:43Z | Seed-evict step (section 2) |
| 00:53:10Z | Pilot launched and joined the service cgroup |
| ≈00:54:05Z | `session_start`, monotonic `269487585936947` (UTC derived from the monotonic clock, ±1 s) |
| ≈01:07:01Z | `session_end`, monotonic `270263768874950` |
| 01:07:37Z | Pilot exit `0`; meter loop ended after the pilot |
| 01:10:34–01:10:36Z | Teardown `--check` passed, then `closed: … stock set unchanged (8 tasks)` |

Pilot and VMM identity: pilot PID `920662`, start ticks `26943183`, cgroup `0::/system.slice/x2-freight-ce8712e8….service`, comm `python3`. Source VM `01a2343d-bdc9-7aa1-b4cb-5d5e97f245c7`. Socket attribution and `SO_PEERCRED` binding gave workload VMM PID `919531`, start ticks `26937563`, a service member (PSS 142,132,224 bytes at the witness). The cold first restore took 9 s. Membership witness at monotonic `269441835438471`: VMM and pilot in the unit cgroup, zero stock members, observer not a member, stable roster, 11 member PIDs (the six service processes, the pilot, five `firecracker` VMMs and one `aenv` process). Whole series: 869 meter rows, zero meter failures, zero member rows with the stock cgroup, zero member rows outside the unit cgroup, zero workload-identity mismatches against the internal PSS sampler.

## 2. Seed-evict step (before and after evidence)

Actor: the root observer outside the unit (`session-1882.scope`). Command at 00:52:42Z, 1,171.6 ms: for each of the 23 keys of the frozen manifest, open read-only, `os.fsync(fd)`, `os.posix_fadvise(fd, 0, 0, os.POSIX_FADV_DONTNEED)`, close. It changed no file content.

| Measure | Before | After |
|---|---:|---:|
| Unit `memory.current`, bytes | 3,300,270,080 | 245,075,968 |
| `memory.stat file`, bytes | 3,205,529,600 | 208,818,176 |
| `memory.stat anon`, bytes | 21,393,408 | 21,393,408 |
| `memory.stat kernel`, bytes | 73,342,976 | 14,864,384 |
| `memory.stat file_dirty`, bytes | 77,824 | 61,440 |
| Resident bytes in the 23 seed files (mincore) | 2,996,711,424 of 2,996,656,708 | 0 |
| File probe: selected seed files resident bytes | 57,344 (3 files) | 0 (3 files) |
| Members | bash, docker-registry, server, uvm-ublk-daemon, 2 firecracker | the same six |

Unit charge fell by 2,913.66 MiB. All 23 files show 0 resident bytes after the command. Both required conditions held. Member PSS after the eviction: 56,755,200 bytes together (server 27,317,248; registry 16,684,032; ublk daemon 9,162,752; bash 1,436,672; two pool VMMs 1,079,296 and 1,075,200). Receipts: `accounting/seed-evict-{before,after}-{service,files}.json`, `accounting/seed-evict-command.json`, `accounting/seed-evict-check.json`.

## 3. Mode evidence (`direct-execute` with `FREIGHT_REMOVE_CALL_DIR=1`)

- `result.json`: `arm: direct-execute-clean`, `mode: direct-execute`, `policy: null`, `freight_env: {"FREIGHT_REMOVE_CALL_DIR": "1"}`; `direct_staged_ns = 269452601095436`. `freight_experiment_configuration`: `freight_live_trace_mode: direct-execute`, `live_tracing_enabled: true`, `selection: optimistic_live`.
- Kit tracer staged: `prepared/direct-staging.txt` holds `-r-x------ 1 0 0 2699824 strace` and `-r-------- 1 0 0 9004 verify.py`. The pilot compares the guest `sha256sum` of both staged files with `d8debd7e…` (kit tracer) and `c7c7eb06…` (verifier) before the replay (`pilot.py:106–108`). `freight-live-pins.json` is absent, as in every direct mode. No startup measurement line, as the arm does not use the wrapper.
- Removal events: 13 `freight_call_dir_removed`, zero `freight_call_dir_remove_skipped`, zero `freight_call_dir_remove_failed`. Section 4 gives the rule check.
- Trace-bound events: 15, one per call. Decisions: 13 `freight_trace_decision`, all `status: trace_received`, `verifier_exit: 0`, `observer_drained: true`, `residue_removed: true`. 8 candidates (`no_concrete_effect_observed`: calls 1–7, 15); 5 non-candidates published on the stock path (calls 9 and 10 `concrete_effect`; calls 11, 13 and 14 `unqualified_observation`). No decision for calls 8 and 12 (`tool_progress`, VM stayed live, `trace_status: not_acquired`). 13 `freight-direct-*.json` and 13 `freight-direct-*.syscalls` host copies, 46,700 to 3,470,823 bytes each, 12,546,942 bytes together.
- Classification time per decision: median 505.8 ms, 317.1 to 2,335.4 ms, sum 12,291.9 ms over 13 calls (arm 4: median 454.2 ms, sum 12,084 ms).
- Boundaries: 15. 7 `checkpoint` (1 `no_own_publication`, 5 `stock_checkpoint`, 1 `final_oracle_stock`), 6 `skip` (`optimistic_candidate`, calls 2–7), 2 `live` (`tool_progress`, calls 8 and 12). Deadlines: 3 boundaries due at Consider (calls 1, 2, 3); 6 of 13 rechecks due; no deferral.
- No tool or lifecycle cancellation or timeout: 15 replies, none with `native_error`; 57 `freight_operation_end` events, all `ok`; no trace export or verifier timeout.

## 4. Removal rule check

Rule in the kit (`checkpoint.py:389–447`): after the decision, in the Consider phase of the boundary, the pilot runs `rm -rf` in the guest on the call directory of (a) the current call, only when its syscalls file reached the host, and (b) an earlier bound call with a recorded normal completion (first reply or passive completion with exit status 0 or higher). A failed export gives `freight_call_dir_remove_skipped`; a failed `rm` gives `freight_call_dir_remove_failed`. The host copies stay.

Result: 13 removals, one for each of the 13 exported calls (1–7, 9, 10, 11, 13, 14, 15). For each removal the receipts show:

1. a `tool_reply` of the same call with an integer exit status of 0 or higher, recorded before the removal (calls 1–6, 9–15: `0`; call 7: `1`);
2. the decision file of the call with its syscalls export (byte count in the table);
3. the event time after the decision time of the same call (13 of 13);
4. a path equal to `/opt/aries-freight-direct/call-<sequence>-<nonce>` with the nonce of the call's `freight_trace_bound`;
5. the path in `call_dirs_removed` of the boundary receipt of the same call;
6. the event time before the transition of that boundary (`published` or `freight_skip_begin`).

| Call | Step | Exported bytes | Removal after Consider begin, ms | Removal before Consider end, ms | Removal before `published` of the step, ms |
|---:|---:|---:|---:|---:|---:|
| 1 | 4 | 100,865 | 2,147.9 | 468.3 | 7,710.5 |
| 2 | 5 | 68,658 | 1,496.6 | 418.1 | skip transition |
| 3 | 6 | 46,700 | 1,659.2 | 411.8 | skip transition |
| 4 | 7 | 95,010 | 1,516.7 | 454.1 | skip transition |
| 5 | 8 | 73,028 | 1,449.9 | 474.9 | skip transition |
| 6 | 9 | 180,453 | 1,608.6 | 405.3 | skip transition |
| 7 | 11 | 48,998 | 1,452.9 | 450.0 | skip transition |
| 9 | 13 | 57,314 | 1,619.2 | 464.2 | 5,717.4 |
| 10 | 14 | 905,004 | 1,931.0 | 396.9 | 3,966.2 |
| 11 | 16 | 3,470,823 | 3,378.3 | 475.9 | 5,218.7 |
| 13 | 18 | 3,422,457 | 3,534.4 | 427.4 | 6,630.3 |
| 14 | 19 | 3,422,728 | 3,421.2 | 435.7 | 5,522.6 |
| 15 | 20 | 654,904 | 1,796.7 | 462.6 | 3,642.9 |

`removal.all_rules_ok` is true in `accounting/session-summary.json`. No removal of a directory of a call without a recorded normal completion occurred.

**Calls 8 and 12 (D4, second sentence).** Both calls were still running at their boundary: `tool_reply` exit status `-1`, `diagnostic_process_observation` with `status_basis: real_process_running_at_source_terminal_reply` (`source_yield_ms` 10,000 for call 8 and 1,000 for call 12), boundary action `live`, no decision file, no export. Their `passive_process_completion` events (exit status `0`) are the last two records of `events.jsonl`, after `session_end`. No boundary after theirs saw a recorded normal completion, so rule (b) did not select them and no removal event exists. The VM of call 8 exited at the checkpoint of step 13 (VMM PID `921291`, `269644015675368`); the VM of call 12 exited at the checkpoint of step 18 (VMM PID `922125`, `270134459068178`). Their directories were not deleted by the pilot. At the decisions of calls 9 to 15 (call 8) and of calls 13 to 15 (call 12), a directory older than the running call had no removal event. Arm 4 shows the same two statuses `-1` for calls 8 and 12, and the same two passive completions after `session_end`.

**What the receipts cannot show.**

- No listing of `/opt/aries-freight-direct/` in the guest exists. The receipts show the `rm -rf` exit status 0 (the event is written only for status 0) and the path.
- The duration of `rm -rf` is not a separate record. Only its position in the Consider phase is known.
- The receipts do not show if the directories of calls 8 and 12, or their trace files, are part of the later publications. The page census is off for this replay (`pack_composition`: `page census disabled for this replay`).
- The receipts do not show the size of the guest file before the removal, only the exported byte count.

## 5. Skip lineage and publication lineage

Each skip released a candidate VM on live evidence after a prior same-arm publication (call 1). For each skip the catalog hashes in `freight_transition_checked`, `freight_skip_begin` and `freight_skip_complete` are equal, the `source_exit` has phase `skip` with the same PID and start ticks, the restore used the arm's own last publication `01a2343e-ba26-7070-8eee-6d1711626568`, no publication names the released VM later, host cuts show the source VMM absent after exit and before restore, and the approved wrapper returned HTTP 404 after the replay. `skips_all_proved` is true.

| Call | Step | Released VM | VMM PID / start | Gen | Deadline due at transition | Release ms | Restore op ms | 404 |
|---:|---:|---|---|---:|---|---:|---:|---|
| 2 | 5 | `01a2343e-cff3-7ff1-9891-fcb10f7e588a` | 920697 / 26943275 | 2 | yes | 135.4 | 231.4 | 404 |
| 3 | 6 | `01a2343e-e92e-7d20-8139-bb39f9c8fdae` | 920699 / 26943275 | 3 | yes | 263.2 | 242.2 | 404 |
| 4 | 7 | `01a2343f-0167-7232-a705-d58337744b81` | 920700 / 26943275 | 4 | yes | 325.6 | 258.2 | 404 |
| 5 | 8 | `01a2343f-1a09-7843-b95f-4f081dd42677` | 921091 / 26949735 | 5 | no | 295.8 | 266.7 | 404 |
| 6 | 9 | `01a2343f-3a04-7d63-b3f9-ddb5cda0f23b` | 921170 / 26950293 | 6 | no | 173.5 | 265.8 | 404 |
| 7 | 11 | `01a23440-5fbc-7190-b47c-e9ee0b9ef238` | 921232 / 26950939 | 7 | yes | 259.6 | 239.2 | 404 |

The skip phase operation (`freight_operation_begin` to `end`, phase `skip`, which includes the transition recheck) has a median of 1,096.3 ms (950.1 to 1,170.0). Each restored VM has a new identity and a new VMM PID.

| Call | Step | Publication | Parent | Source VM | Gen | Restored as | Snapshot bytes | Arm 4 snapshot bytes |
|---:|---:|---|---|---|---:|---|---:|---:|
| 1 | 4 | `01a2343e-ba26-7070-8eee-6d1711626568` | seed | `01a2343d-bdc9-…` | 1 | `01a2343e-cff3-…` | 382,379,121 | 398,812,273 |
| 9 | 13 | `01a23440-ee03-7750-a027-82e3f541f790` | `01a2343e-ba26-…` | `01a23440-77d6-…` | 8 | `01a23444-cb89-…` | 148,468,849 | 150,611,057 |
| 10 | 14 | `01a23444-efce-7933-ab10-0e49696bc4e0` | `01a23440-ee03-…` | `01a23444-cb89-…` | 9 | `01a23446-3d9a-…` | 66,380,913 | 79,856,753 |
| 11 | 16 | `01a23446-7e7a-7450-926b-03a699227c55` | `01a23444-efce-…` | `01a23446-3d9a-…` | 10 | `01a23447-4694-…` | 127,825,009 | 178,922,609 |
| 13 | 18 | `01a23448-686f-7e62-b45b-d7c9038b5d1c` | `01a23446-7e7a-…` | `01a23447-4694-…` | 11 | `01a23449-5ac4-…` | 181,498,993 | 205,911,153 |
| 14 | 19 | `01a23449-980d-7212-9231-5625862a6eb8` | `01a23448-686f-…` | `01a23449-5ac4-…` | 12 | `01a2344a-1bd4-…` | 130,438,257 | 138,986,609 |
| 15 | 20 | `01a2344a-3bd1-7aa1-8e2a-b9d12cf2e676` | `01a23449-980d-…` | `01a2344a-1bd4-…` | 13 | `01a2344a-6e96-…` (final inspection) | 58,176,625 | 107,066,481 |
| Sum | | | | | | | **1,095,167,767** | 1,260,166,935 |

The publication chain runs from the seed through seven children with no gap; each publication was restored before the next tool. Call 15 used the final oracle checkpoint. Catalog from one record to 8. Differential layer bytes 1,094,873,088 of 1,095,167,767 logical snapshot bytes (arm 4: 1,259,872,256 of 1,260,166,935). All seven publications are smaller than in arm 4: 164,999,168 bytes (13.1%) less in sum. The publish API call per publication: 6,576.2, 4,535.7, 2,869.3, 4,032.9, 5,486.2, 4,314.5, 2,429.5 ms (arm 4: 7,960.3, 4,735.1, 3,250.8, 5,219.4, 6,337.6, 4,226.7, 3,594.2 ms). Prefetch read equals requested for all 13 restores (124,149,760 bytes for the first seven, 135,344,128 to 167,387,136 for the later six; sum 1,764,888,576 against 1,972,850,688 in arm 4).

Both oracles: `freight_oracle_end` `ok`, `execution_ok`, `artifact_matches`; artifact `c9b3af97…f6363`; independent script hash `b043a495…be95` on the final inspection VM `01a2344a-6e96-7bc3-88ea-d40ddf13c38c`; `pilot_exit=0`; `empty_after` true; the independent wrapper read an empty roster.

## 6. Reply parity against arm 1

Fourteen of the 15 first statuses are equal to arm 1 (call 7 `1`, call 12 `-1`, the other twelve `0`). Call 8 has status `-1` in arm 5 and in arm 4, and status `0` in arms 1, 2 and 3. Eleven replies match arm 1 on both stream hashes (calls 1–10, 12). Calls 11, 13 and 14 differ on stderr; call 15 differs on stdout; each of these streams has a different hash in each of the five arms. The stdout of call 15 has the same text in arm 1 and arm 5 except the modification time of `/workspace/dispatch` (`Dec  1 23:33` against `Dec  2 01:05`). The stderr text is not stored, only its hash. These observations do not establish equal work or a cause. Against arm 4 all 15 statuses are equal and the same four streams differ.

Dispatch to first reply medians: arm 5 0.440 s, arm 1 0.365 s, arm 2 0.584 s, arm 3 0.419 s, arm 4 1.159 s. Request to first reply medians: 4.270, 0.851, 4.040, 1.501, 4.429 s. Sums: request to first reply 86.141 s (arm 1 29.271; arm 4 91.389); dispatch to first reply 35.680 s (arm 1 22.602; arm 4 38.945). The excess against arm 1 in dispatch to first reply is in calls 8 (10.166 against 9.073 s), 10 (2.127 against 1.565), 11 (7.176 against 3.430), 13 (5.878 against 2.601), 14 (5.998 against 2.682) and 15 (1.345 against 0.575). First-reply guest medians (guest / workload / feed MiB): arm 5 275.20 / 61.22 / 17.49; the per-step table is in `accounting/session-summary.json`.

## 7. Accounting

Method: the baseline method of `X2-memory-operator-plan.md` and `DERIVATION.md`; the split, role, pressure and CPU rules of `X2-service-charge-breakdown.md`. All steps ran as inline commands; no script file was created.

### 7.1 Like-for-like table

Host cells give covered mean MiB; covered GiB·s; coverage.

| Measure | **Arm 5 direct-execute-clean** | Arm 1 resident | Arm 2 stock-all | Arm 3 machinery | Arm 4 direct-execute |
|---|---:|---:|---:|---:|---:|
| Replay session, s | **776.183** | 717.830 | 765.198 | 724.802 | 781.239 |
| Session minus total wait, s | **85.7** | 29.0 | 76.4 | 36.0 | 90.9 |
| Median request to first reply, s | **4.270** | 0.851 | 4.040 | 1.501 | 4.429 |
| Median dispatch to first reply, s | **0.440** | 0.365 | 0.584 | 0.419 | 1.159 |
| Total wait, s | **690.527** | 688.801 | 688.813 | 688.801 | 690.316 |
| Publications / skips / restores | **7 / 6 / 13** | 0 / 0 / 0 | 14 / 0 / 14 | 0 / 0 / 0 | 7 / 6 / 13 |
| Trace-bound / decisions / verifier exit 0 | **15 / 13 / 13** | none | none | 15 / 14 / 0 (exit 1, expected) | 15 / 13 / 13 |
| Call directories removed / skipped / failed | **13 / 0 / 0** | not applicable | not applicable | not applicable | 0 / 0 / 0 (not configured) |
| First-reply guest Linux use, MiB | **275.20** | 242.24 | 257.77 | 256.00 | 250.84 |
| First-reply workload charge, MiB | **61.22** | 33.98 | 46.10 | 42.28 | 40.35 |
| First-reply feed charge, MiB | **17.49** | 15.76 | 16.05 | 14.62 | 16.47 |
| Host service charge | **1,811.96; 1,371.593; 99.86%** | 1,957.69; 1,371.086; 99.91% | 1,933.76; 1,443.083; 99.87% | 1,979.74; 1,400.042; 99.91% | 1,915.86; 1,459.607; 99.86% |
| Workload VMM PSS | **66.75; 48.562; 95.98%** | 285.04; 199.583; 99.88% | 49.07; 35.176; 95.92% | 280.03; 197.993; 99.89% | 66.67; 48.568; 95.49% |
| Selected file residency | **1,281.29; 954.994; 98.33%** | 695.65; 487.212; 99.91% | 1,388.54; 995.629; 95.95% | 714.80; 504.783; 99.77% | 1,331.71; 999.092; 98.34% |
| First in-session service charge, bytes | **1,928,941,568** | 1,849,536,512 | 1,985,826,816 | 1,873,227,776 | 1,526,730,752 |
| First selected-file residency, bytes | **624,680,960** | 638,599,168 | 636,665,856 | 658,247,680 | 500,867,072 |
| Device `8:0` read / write, bytes | **139,878,400 / 7,458,816** | 110,546,944 / 4,562,944 | 125,526,016 / 11,554,816 | 106,254,336 / 5,017,600 | 268,644,352 / 7,352,320 |
| `8:0` read counter at first in-session sample, bytes | **624,914,432** | 706,625,536 | 672,022,528 | 725,278,720 | 547,553,280 |
| Logical differential snapshot bytes | **1,095,167,767** | unavailable | 1,070,083,629 | unavailable | 1,260,166,935 |
| Startup prefetch bytes read | **1,764,888,576** | unavailable | 1,989,017,600 | unavailable | 1,972,850,688 |
| Host CPU, `usage_usec` CPU seconds | **443.08** | 262.71 | 385.07 | 280.38 | 456.00 |
| Host CPU, `user_usec` / `system_usec` | **343.97 / 99.11** | 211.98 / 50.74 | 302.72 / 82.35 | 230.16 / 50.21 | 349.90 / 106.10 |
| Mean cores over the session | **0.571** | 0.366 | 0.503 | 0.387 | 0.584 |
| Memory stall, some / full, s | **0.000 / 0.000** | 0.000 / 0.000 | 0.000 / 0.000 | 0.000 / 0.000 | 0.000 / 0.000 |
| I/O stall, some / full, s | **0.267 / 0.266** | 0.077 / 0.076 | 0.352 / 0.351 | 0.099 / 0.099 | 2.268 / 2.260 |
| CPU stall, some / full, s | **0.252 / 0.252** | 0.359 / 0.359 | 0.178 / 0.178 | 0.490 / 0.490 | 0.287 / 0.287 |
| Median checkpoint / restore / release time | **5,934.9 / 1,796.1 / 261.4 ms** | unavailable | 3,798.4 / 1,890.6 / 567.5 ms | unavailable | 6,224.6 / 1,795.6 / 224.1 ms |

Sources: `FIVE-ARM-resident-result.md`, `FIVE-ARM-stock-all-result.md`, `FIVE-ARM-machinery-result.md`, `FIVE-ARM-direct-execute-result.md`. Stall shares of the arm 5 session: memory 0.000%; I/O 0.034%; CPU 0.032%.

### 7.2 Snapshot machinery durations (decision D12)

| Measure | Definition (lifecycle events) | n | Median ms | Min / max ms | Sum s |
|---|---|---:|---:|---:|---:|
| Checkpoint time | `freight_operation_end.time_ns − freight_operation_begin.begin_ns`, phase `checkpoint` | 7 | **5,934.9** | 4,539.6 / 7,898.1 | 41.6 |
| Restore time | same, phase `restore` (in-session restores) | 12 | **1,796.1** | 1,673.3 / 2,019.2 | 21.7 |
| Final inspection restore | same, phase `inspection` | 1 | 2,030.5 | — | 2.0 |
| Release time | `source_exit.time_ns − freight_skip_begin.time_ns` (release without publication) | 6 | **261.4** | 135.4 / 325.6 | — |
| Skip phase operation | `freight_operation_end − freight_operation_begin`, phase `skip` (transition recheck, release, 404 proof) | 6 | 1,096.3 | 950.1 / 1,170.0 | 6.5 |
| Release inside a checkpoint | `source_exit.time_ns − published.time_ns` | 7 | 552.9 | 521.0 / 648.6 | — |
| Publish API call | `pack_built.publish_end_ns − publish_begin_ns` | 7 | 4,314.5 | 2,429.5 / 6,576.2 | — |
| Restore created to ready | `freight_restore_audited.elapsed_ns` | 13 | 286.8 | 231.4 / 355.0 | — |
| Consider phase | replay events `checkpoint_consider_end − checkpoint_consider_begin` (classification, boundary decision, removal) | 15 | 2,071.0 | 793.6 / 3,961.8 | 34.4 |

The snapshot operations in total (checkpoint, restore, inspection, skip, final audit) sum to 72.3 s (arm 4: 77.3 s; arm 2: 85.3 s). The Consider phase sum is 34.36 s against 33.33 s in arm 4 and 18.38 s in arm 2 (no tracer); its median is 2,071.0 ms against 1,901.2 and 1,239.4 ms. The Consider phase of the two boundaries without removal (calls 8 and 12) is 36.8 and 13.5 ms shorter than in arm 4. The per-call difference against arm 4 at the 13 boundaries with removal is −44.7 to +282.1 ms. The classification time in sum is 207.9 ms longer than in arm 4. The remainder, approximately 0.8 s over 13 removals, is an upper estimate of the cost of the removal in this pair of runs.

### 7.3 Service charge split (`memory.stat`, covered mean MiB; coverage 99.86%)

| Series | Arm 5 | Arm 1 | Arm 2 | Arm 3 | Arm 4 |
|---|---:|---:|---:|---:|---:|
| `memory.current` | 1,811.96 | 1,957.69 | 1,933.76 | 1,979.74 | 1,915.86 |
| `anon` | 138.84 | 255.33 | 138.62 | 263.90 | 141.97 |
| `file` | 1,630.52 | 1,670.22 | 1,749.34 | 1,684.02 | 1,729.93 |
| `kernel` | 41.75 | 31.15 | 44.90 | 30.86 | 43.07 |
| `memory.current − anon − file` | 42.59 | 32.14 | 45.80 | 31.83 | 43.96 |
| `anon + file + kernel` | 1,811.12 | 1,956.70 | 1,932.86 | 1,978.77 | 1,914.97 |
| Residual per sample, mean / largest bytes | 884,335 / 4,161,536 | 1,038,273 / 8,830,976 | 943,012 / 18,120,704 | 1,014,859 / 3,411,968 | 929,367 / 20,619,264 |
| `shmem` (inside file) | 0.00 | 0.01 | 0.00 | 0.01 | 0.00 |
| `file_mapped` (inside file) | 63.19 | 138.53 | 55.13 | 126.17 | 60.44 |
| `file_dirty` (inside file) | 1.21 | 0.18 | 0.67 | 0.18 | 2.17 |
| `inactive_file` / `active_file` | 1,568.73 / 61.76 | 1,151.59 / 518.60 | 1,701.58 / 47.72 | 1,165.55 / 518.43 | 1,671.43 / 58.47 |
| `slab_reclaimable` / `slab_unreclaimable` (inside kernel) | 28.27 / 7.58 | 14.18 / 7.99 | 31.41 / 7.58 | 13.97 / 7.99 | 29.53 / 7.59 |
| `kernel_stack`, `pagetables`, `sec_pagetables`, `sock`, `percpu`, `vmalloc` (inside kernel) | 1.53, 2.31, 0.31, 0.00, 0.39, 0.70 | 1.46, 2.82, 1.16, 0.00, 0.36, 2.33 | 1.54, 2.45, 0.26, 0.00, 0.39, 0.62 | 1.44, 2.77, 1.16, 0.00, 0.36, 2.33 | 1.53, 2.32, 0.33, 0.00, 0.39, 0.71 |
| `file` share of the charge | 90.0% | 85.3% | 90.5% | 85.1% | 90.3% |

The partition `anon + file + kernel` holds within a mean residual of 0.88 MB per sample (0.05%). Parts marked "inside" overlap their total.

### 7.4 Per-role PSS (covered mean MiB; presence = share of in-session meter rows with the role)

| Role | Arm 5 | Presence | Arm 1 | Arm 2 | Arm 3 | Arm 4 |
|---|---:|---:|---:|---:|---:|---:|
| Provider server | **39.91** | 100% | 35.57 | 41.48 | 36.62 | 39.37 |
| docker-registry | **14.82** | 100% | 14.71 | 15.03 | 14.80 | 14.69 |
| uvm-ublk-daemon | **51.81** | 100% | 32.45 | 56.83 | 32.65 | 51.79 |
| Workload VMM | **252.14** (248.5 when present; max 441.1) | 26.7% | 285.05 (100%) | 237.00 (21.7%) | 280.03 (100%) | 245.63 (27.8%) |
| Recorder VMM | **2.68** (max 105.3) | 95.9% | unavailable | 4.02 | unavailable | 2.43 |
| Other firecracker (pool) | **1.35** | 100% | 2.05 | 1.34 | 2.03 | 1.33 |
| Replay runner | **12.04** | 100% | 11.94 | 11.89 | 12.10 | 11.87 |
| Pilot | **16.49** | 100% | 16.47 | 16.46 | 16.49 | 16.49 |
| Python helpers | **31.06** | 100% | 28.38 | 30.63 | 28.72 | 31.00 |
| Launcher bash | **1.23** | 100% | 1.22 | 1.25 | 1.24 | 1.24 |
| Other (aenv) | **12.90** (15.0 s covered) | 3.5% | unavailable: 2 rows | 12.83 | 12.77 | 13.08 |
| All members together | **238.00** | 100% | 427.86 | 229.26 | 424.89 | 237.79 |

PSS overlaps `anon` and `file_mapped`; it is a view of the processes, not a partition of the charge. The tracer runs inside the guest and is not a host process.

### 7.5 Session details

- Session window `[269487585936947, 270263768874950]`, 776.183 s. Service series 776 points; file series 771 points, 4 rows without complete file residency, 13 selected inode sets. The selected set had three seed files with 0 resident bytes until `checkpoint-cache-paths.json` appeared 4.1 s before `session_start`; it then held 22 files with 528,601,088 resident bytes read back by the cold first restore (500,736,000 in arm 4; 576 to 650 MB in arms 1 to 3).
- Device `8:0` endpoints `[269488480838605, 269488505448894]` and `[270263618531370, 270263636272923]` (775.134 s). Counters: read 624,914,432 → 764,792,832; write 803,528,704 → 810,987,520. Device `259:17` lacks a complete delta (625 samples); the largest other read delta is `259:14` with 4,093,317,120 bytes; devices are not summed. These are service-accounted counters, not physical media traffic.
- Differential layer bytes 1,094,873,088 of 1,095,167,767 logical snapshot bytes. Prefetch read equals requested for all 13 restores.
- Meter: 869 rows in `accounting/cgroup.jsonl`, zero failures, `cgroup.stderr` empty.
- Guest points: 58 (staged-ready 1, pre-tool 15, first-reply 15, pre-publish 13, restore-ready 13, post-artifact-oracle 1), all ACK, nonce, role, boot and final-provider checks passed. Phase medians (guest / workload / feed MiB): pre-tool 275.20 / 61.10 / 20.54; pre-publish 278.55 / 60.95 / 19.92; restore-ready 277.12 / 61.10 / 20.54; staged-ready 271.66 / 43.14 / 20.57; post-artifact-oracle 248.56 / 38.09 / 14.53.
- `cpu.stat`: `nr_periods`, `nr_throttled`, `throttled_usec` are 0 because the unit has no CPU quota; they are not applicable.

## 8. What the arm shows

1. Against arm 4 (same mode; the only change is the removal): session −5.1 s, host CPU −12.9 CPU seconds, I/O stall −2.001 s, service charge −103.9 MiB (`file` −99.4 MiB), selected file residency −50.4 MiB, device `8:0` read −128.8 MB, logical snapshot bytes −165.0 MB (each of the seven publications is smaller), snapshot operations 72.3 s against 77.3 s. The removal of 12.5 MB of guest files cannot make a run faster by these amounts. The two runs differ in their cold start: arm 5 began the session with 624.7 MB of the seed read back against 500.7 MB in arm 4, and read 128.8 MB less from device `8:0` during the session. One run each; the differences are observations, not effects.
2. The direct measure of the removal is the Consider phase: sum +1.03 s, median +0.17 s over 13 boundaries, of which the classification time explains +0.21 s. No boundary shows an outlier (per-call difference −44.7 to +282.1 ms).
3. The removal rule held in all 13 removals. Calls 8 and 12 were not removed, because their normal completion was recorded after the last boundary. This is the one difference from D4's second sentence.
4. The host roles are equal to arm 4 within 0.4 MiB for registry, runner, pilot and launcher, within 2.0 MiB for the server and within 6.6 MiB for the workload VMM (26.7% against 27.8% presence). The removal runs in the guest and has no host process.
5. Guest memory: the first-reply workload charge is 61.22 MiB against 40.35 MiB in arm 4, but the `staged-ready` point of arm 5, before the first tool and the first removal, already shows 43.14 MiB against 4.41 MiB in arm 4, with the same guest total (271.66 against 274.04 MiB). Arms 1, 2 and 3 show 33.6 to 44.9 MiB at `staged-ready`. The cgroup split of the guest at the start differs between runs; it is not a result of the removal.

## 9. Residual differences from the original setup

- The `home/deps` and `home/ublk` copies stay charged inside the unit (177,286,020 and 27,151,056 bytes on disk, 204,437,076 together). After the eviction the unit carried 208,818,176 bytes of `file` charge.
- The original setup dropped the seed before the service started. This run dropped it after `serving`, with the service processes and two pool VMMs running (PSS 56,755,200 bytes together after the eviction).
- The cold first restore read the seed back inside the unit before the session: 528,601,088 resident bytes in the 22 selected files 4.1 s before `session_start`, and a device `8:0` read counter of 624,914,432 bytes at the first in-session sample (155,189,248 in the warm control).
- The systemd unit, the F1C launcher and the stock read-only registry bind are the X2 forms. No historical reference exists for this arm.
- The pilot does not delete the directory of a call whose normal completion is recorded after the last boundary (calls 8 and 12 here). D4 did not have this case.

## 10. What the arm does not show

- One run. No variance. The differences against arm 4 are single observations.
- Equal work is not established: reply streams differ at calls 11, 13, 14 and 15 against every arm; call 8 has status `-1` in the two `direct-execute` arms and `0` in the others.
- The cause of the smaller publications is not shown: the page census is off, and the differences are larger than the removed directories' exported sizes.
- The skip path is a prototype rule on live evidence. A candidate is not proof of safe reuse; the PLAN.md limits apply.
- The guest directory state is known only from the removal events. No listing exists.
- Device attribution does not show physical media traffic. Service charge, VMM PSS and file residency are separate series and must not be summed or subtracted.

## 11. Receipts

Worker spool `$HOME/f1-native-ce8712e8a386d37a1c025c8888037900c8d475b04932a796a7fdcc5c171a9508`. Full list `accounting/SHA256SUMS` (`5aa86ab6fa45f7a510c2b8f2e1a33af62a985f0bfbdc913af7015aa4369efcc4`), including the 26 `freight-direct-*` files. SHA-256:

| File | SHA-256 |
|---|---|
| `accounting/cgroup.jsonl` (869 rows) | `4ae75824fe84526a6ac59b63e22888b8c5768d237cf9621bc6bdd1adfa1a62c4` |
| `accounting/session-summary.json` | `41b254fabb8158d39829ded38aaaeb5a53ebf5b7214b22ae14e9beb63d5a5eed` |
| `accounting/final-404.txt` | `7ab3bcc5b84ecc5011655106b06c7515fb215c849d28cbc7cded444057837ef1` |
| `accounting/seed-evict-before-service.json` | `d3beeb8278f6ff2d9e03882b0f14ac6541a34b0c43b8b558f99d778722b84b27` |
| `accounting/seed-evict-before-files.json` | `11ce5c812f275efef70d9119e06e36350054fe1d6891b90ae4b3b380e22fb04b` |
| `accounting/seed-evict-command.json` | `dc7f52a392c848fbbe6e55b52f49cdfe1900ae926279c09773acff4e6993be7b` |
| `accounting/seed-evict-after-service.json` | `a00feb764b53024b4e508150b7fb05989dfecec3936b84e26d4f7541cb0c0697` |
| `accounting/seed-evict-after-files.json` | `99482d5076a3c6005f66f16302958f7094819fae1e62e8c3f92adf71d850bd25` |
| `accounting/seed-evict-check.json` | `f8098d7d0437ce77fd6231e4d12513444ad7687719ddf82c8fa2e9b88ca0c0be` |
| `accounting/initial-membership.json` | `f3b50d6fbe58620381418f079efee37072bbe1ac08406a399b289d5590f1b4f4` |
| `accounting/preflight-service.json` (post-eviction) | `de82b6dfb8fb75bd9efea58b4cf5f0b8a84cb4b9bc4607b371cbb8217a9b0488` |
| `accounting/preflight-files.json` (post-eviction) | `16e99c94df82a3209fa1e61123cab4f64f199ad26541265df50467f8f404fa04` |
| `accounting/preflight.txt` | `436f689920e306760106b22486affc74be0011b94666aea03e66a3e99f849681` |
| `accounting/membership.txt` | `2cc45648d94de5a089143394c70ee3946b1e07fa1e21966703ed1f6dabb6c80c` |
| `accounting/stock-after.txt` | `c5043155d6dfe2b84a1d86d440362ddf2c5a6377e0393448fe69c8b163f94032` |
| `scope-serve.log` | `acbbcf11b11117831c166aa48bcea6f0faf56635d30887b6cc6ebf5574987ab7` |
| `scope-teardown.log` | `898191439f45b0e7d2cb3a222fbf84de232ed891f17b439d4b2ab5f634c36394` |
| `pilot-exit.txt` | `2320dd78dee2dd9ddfd94333e88fd7270c7deb9f95ff973658410719404cd958` |
| `raw/pilot-console.log` | `a8fca43f9ad048bbbcda0e51d97ce93cf28054db5ea2ebe144207aa342946cf0` |
| `raw/final-roster/stdout` (`[]`) | `37517e5f3dc66819f61f5a7bb8ace1921282415f10551d2defa5c3eb0985b570` |
| `kit/prepared/result.json` | `fa4c2afd7b082d51bd909ecc74fec3b4b78f100e24c13a44d72d9a5eff885a47` |
| `kit/prepared/direct-staging.txt` | `56efdcdcf1a0136abedee5b5d33bb30b8f080a1bdc59ee5cc0fb38cfe106246a` |
| `kit/prepared/out/events.jsonl` | `f65662baaf5690f082e51ca25a2b34e96502cbf93a78a39b61b929f4a74acad8` |
| `kit/prepared/out/lifecycle.jsonl` | `51672807f6658e46f702201be695e4469b59f9468b6bed5f3c4ef84a8bc296e7` |
| `kit/prepared/out/host.jsonl` | `fce18f9c65fff1197e0aef4421364abdcbba4df1b8fa9d1d7e8017490721dddd` |
| `kit/prepared/out/host-cuts.jsonl` | `e4a5de91b651849dffc3789a51f0a628e65257b5bc3501d1ae4eea129570db18` |
| `kit/sha256sums`, `kit/pilot.py`, `kit/strace`, `kit/scripts/zb-trace/stock/checkpoint.py` | `d8cba41f…`, `4559fa61…`, `d8debd7e…`, `1c23f6fb…` |

The spool also retains the six `raw/final-404-<vm>/` wrapper records, the 13 decision files and 13 `syscalls` exports, 7 `pack-*.bin` manifests, the 58 checked points with their `memory-*.json` and `point-*.jsonl` files, `bindings.json`, `checkpoint-cache-paths.json` and `freight-roster.json`.

## 12. Closure and limits

- Teardown `--check` passed; TERM went to server `919449` only; the launcher logged `exit=0`. The unit is `not-found`, `inactive (dead)`, `Result=success`, its cgroup disappeared, no `x2-freight-*`, `f1-*` or `*freight*` unit is loaded, no experiment process remains. The scope directory stays as evidence.
- After the run the eight stock tasks are the same as before (PID, start ticks, command name). Four `firecracker` processes run, all in the stock unit.
- No code or executable file was created. The seed-evict command, the meter loop, the pilot exit wrapper and the analysis were inline commands. No permission was relaxed. No push. No delegation.
- Root use: the approved X2 forms, the approved seed-evict command, the CLI wrapper roster read and the six HTTP 404 reads, and one read-only size read of `home/deps` and `home/ublk` in the owned scope after the run.
