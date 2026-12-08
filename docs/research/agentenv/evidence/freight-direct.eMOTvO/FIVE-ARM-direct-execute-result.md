# Five-arm set: arm 4 `direct-execute` result

**Status: completed.** One native Freight Dispatch replay ran in mode `direct-execute` (kit version 5, cold seed) inside the X2 measurement setup. The pilot completed 15 requests, dispatches and replies, and 61 wait start/end pairs. There were 7 publications, 6 skips and 13 restores. Every skip has its no-publication proof, its source exit, HTTP 404 and an unchanged catalog. All 13 exported traces passed the verifier. Both final oracles passed. The approved teardown closed the scope. The stock scope did not change.

**Answer.** The cold `direct-execute` arm measures a covered mean service charge of 1,915.86 MiB over a 781.239 s session, with a median checkpoint time of 6,225 ms, a median restore time of 1,796 ms and a median release time of 224 ms. Against arm 2 `stock-all` (publish at every pausable boundary, no tracer) it is 16.0 s longer and uses 70.9 more CPU seconds, with 7 publications against 14 and a service charge 17.9 MiB lower. Against arm 3 `machinery` it is 56.4 s longer and uses 175.6 more CPU seconds, but that difference also contains the snapshot machinery that arm 3 does not have.

## 1. Run record

| Item | Value |
|---|---|
| Arm | 4 `direct-execute`: runner `--freight-live-trace direct-execute`; `FREIGHT_POLICY` and `FREIGHT_REMOVE_CALL_DIR` both unset (the pilot removes both and sets neither for the three existing arms; the operator shell held no `FREIGHT_*` variable) |
| Run ID | `9657fc5afc1ed8a9f8e28a777eddacf17b618b2a894eef3d88d89f974ed3a783` |
| Worker spool | `/users/vvtrunov/f1-native-9657fc5afc1ed8a9f8e28a777eddacf17b618b2a894eef3d88d89f974ed3a783` |
| Scope | `/local/zb-study3-stock/f1-9657fc5afc1ed8a9f8e28a777eddacf17b618b2a894eef3d88d89f974ed3a783` |
| Unit | `x2-freight-9657fc5a….service`, cgroup `/system.slice/x2-freight-9657fc5a….service` |
| Kit version 5 | `sha256sums` `d8cba41f…819ef`, `pilot.py` `4559fa61…f75cec`, `checkpoint.py` `1c23f6fb…cdeabf`, `strace` `d8debd7e…accf` (2,699,824 bytes) |
| Runner, `run-pilot.py`, `pair_cleanup.py` | `a1415717…`, `8baf871a…`, `e41425d9…` |
| Launcher, teardown, CLI wrapper, seed manifest, meter | `d645d682…`, `92ce1076…`, `e9e013d7…`, `7d725507…`, `bfda3029…` |
| Pilot command | approved X2 join form, `… /usr/bin/python3 -B "$KIT/pilot.py" "$KIT" "$SCOPE" "$RUN" direct-execute` |

Kit transferred, manifest passed on the worker, no `prepared/`, no `__pycache__`.

Timeline (UTC, worker clock):

| Time | Step |
|---|---|
| 00:26:56Z | Read-only preflight: cgroup v2, `sudo -n`, the same eight stock tasks, four `firecracker` processes all stock, no live unit, meter digest matched |
| 00:27:17Z | Launcher `--check` printed `CHECK-PASS`; `systemd-run` (same properties as the earlier cold-seed runs) |
| 00:28:00Z | Launcher copied and verified 23 seed files; catalog seed-only |
| 00:28:25Z | `serving`. Server PID `912231`, start ticks `26792360`. Registry data bind `ro,relatime`. No default route. `stock-after: 8 tasks, 4 firecracker` |
| after `serving` | Membership: serve `911668/26787911`, server `912231/26792360`, registry `912203/26792254`, ublk `912264/26792364` in the unit cgroup; pool VMMs `912313`, `912314`; observer outside; `MainPID` = `serve.pid`; zero stock PIDs in the unit cgroup |
| 00:28:26–00:28:30Z | Seed-evict step (section 2) |
| 00:28:55Z | Pilot launched and joined the service cgroup |
| 00:29:52Z | `session_start`, monotonic `268033895744884` |
| 00:42:52Z | `session_end`, monotonic `268815134953608` |
| 00:43:28Z | Pilot exit `0`; meter loop ended after the pilot |
| 00:46:14–00:46:16Z | Teardown `--check` passed, then `closed: … stock set unchanged (8 tasks)` |

Pilot and VMM identity: pilot PID `913447`, start ticks `26797719`, cgroup `0::/system.slice/x2-freight-9657fc5a….service`. Source VM `01a23427-8b7f-7193-ae05-f9015db139e3`. Socket attribution and `SO_PEERCRED` binding gave workload VMM PID `912313`, start ticks `26792378`, a service member. The cold first restore took 10 s. Membership witness at monotonic `267987712606533`: VMM and pilot in the unit cgroup, zero stock members, observer not a member. Whole series: 873 meter rows, zero meter failures, zero member rows with the stock cgroup, zero member rows outside the unit cgroup, zero workload-identity mismatches against the internal PSS sampler. The internal PSS sampler stayed inside the unit cgroup, as in X2.

## 2. Seed-evict step (before and after evidence)

Actor: the root observer outside the unit (`session-1863.scope`). Command at 00:28:28Z, 1,460.7 ms: for each of the 23 keys of the frozen manifest, open read-only, `os.fsync(fd)`, `os.posix_fadvise(fd, 0, 0, os.POSIX_FADV_DONTNEED)`, close. It changed no file content.

| Measure | Before | After |
|---|---:|---:|
| Unit `memory.current`, bytes | 3,345,121,280 | 290,127,872 |
| `memory.stat file`, bytes | 3,250,356,224 | 253,644,800 |
| `memory.stat anon`, bytes | 21,409,792 | 21,422,080 |
| `memory.stat kernel`, bytes | 73,269,248 | 14,807,040 |
| `memory.stat file_dirty`, bytes | 3,358,720 | 65,536 |
| Resident bytes in the 23 seed files (mincore) | 2,996,711,424 of 2,996,656,708 | 0 |
| File probe: selected seed files resident bytes | 57,344 (3 files) | 0 (3 files) |
| Members | bash, docker-registry, server, uvm-ublk-daemon, 2 firecracker | the same six |

Unit charge fell by 2,913.47 MiB. All 23 files show 0 resident bytes after the command. Both required conditions held. Member PSS after the eviction: 57,005,056 bytes together. Receipts: `accounting/seed-evict-{before,after}-{service,files}.json`, `accounting/seed-evict-command.json`, `accounting/seed-evict-check.json`.

## 3. Mode evidence (`direct-execute`)

- `result.json`: `arm: direct-execute`, `mode: direct-execute`; the keys `policy` and `freight_env` are absent (both variables unset); `direct_staged_ns = 268002126843245`. `freight_experiment_configuration`: `freight_live_trace_mode: direct-execute`, `live_tracing_enabled: true`, `selection: optimistic_live`.
- Kit tracer staged: `prepared/direct-staging.txt` holds `-r-x------ 1 0 0 2699824 strace` and `-r-------- 1 0 0 9004 verify.py`. The pilot compares the guest `sha256sum` of both staged files with `d8debd7e…` (kit tracer) and `c7c7eb06…` (verifier) before the replay (`pilot.py:106–108`). `freight-live-pins.json` is absent, as in every direct mode. No startup measurement line, as the arm does not use the wrapper.
- Zero `freight_call_dir_removed` and zero `freight_call_dir_remove_skipped` events: no removal ran.
- Trace-bound events: 15, one per call. Decisions: 13 `freight_trace_decision`, all `status: trace_received`, `verifier_exit: 0`, `observer_drained: true`, `residue_removed: true`. 8 candidates (`no_concrete_effect_observed`: calls 1–7, 15); 5 non-candidates published on the stock path (calls 9 and 10 `concrete_effect`; calls 11, 13 and 14 `unqualified_observation`). No decision for calls 8 and 12 (`tool_progress`, VM stayed live). 13 `freight-direct-*.json` and 13 `freight-direct-*.syscalls` host copies, 46,748 to 3,472,636 bytes each, 12,550,102 bytes together.
- Classification time per decision: median 454.2 ms, 317.9 to 2,353.9 ms, sum 12,084 ms over 13 calls (arm 3, empty traces: median 280.6 ms, sum 4,189 ms over 14 calls).
- Boundaries: 15. 7 `checkpoint` (1 `no_own_publication`, 5 `stock_checkpoint`, 1 `final_oracle_stock`), 6 `skip` (`optimistic_candidate`, calls 2–7), 2 `live` (`tool_progress`, calls 8 and 12). Deadlines: 2 boundaries due at Consider; 6 of 13 rechecks due; no deferral.
- No tool or lifecycle cancellation or timeout: 15 replies, none with `native_error`; 57 `freight_operation_end` events, all `ok`; no trace export or verifier timeout.

## 4. Skip lineage and publication lineage

Each skip released a candidate VM on live evidence after a prior same-arm publication (call 1). For each skip the catalog hashes in `freight_transition_checked`, `freight_skip_begin` and `freight_skip_complete` are equal, the `source_exit` has phase `skip` with the same PID and start ticks, the restore used the arm's own last publication, no publication names the released VM later, host cuts show the source VMM absent after exit and before restore, and the approved wrapper returned HTTP 404 after the replay. `skips_all_proved` is true in `accounting/session-summary.json`.

| Call | Step | Released VM | VMM PID / start | Gen | Catalog equal | Exit phase | Release ms | Skip op ms | Restore op ms | 404 |
|---:|---:|---|---|---:|---|---|---:|---:|---:|---|
| 2 | 5 | `01a23428-b37c-7593-a26f-c8e9d35b48c1` | 913483 / 26797809 | 2 | yes | skip | 187.3 | — | 249.0 | 404 |
| 3 | 6 | `01a23428-cdc2-7b83-9c7a-ea8eea4e0cb8` | 913485 / 26797809 | 3 | yes | skip | 232.9 | — | 254.0 | 404 |
| 4 | 7 | `01a23428-e565-7ba1-a9ab-a7aa88cbaa95` | 913487 / 26797809 | 4 | yes | skip | 211.8 | — | 257.2 | 404 |
| 5 | 8 | `01a23428-fd61-7e43-b0f5-5f33f5a28a78` | 913933 / 26804783 | 5 | yes | skip | 297.4 | — | 275.4 | 404 |
| 6 | 9 | `01a23429-1d31-7473-9f7d-c5372ecd5bf3` | 914021 / 26805385 | 6 | yes | skip | 215.3 | — | 250.8 | 404 |
| 7 | 11 | `01a2342a-42ff-7bf2-80df-7518b5da76f0` | 914080 / 26806058 | 7 | yes | skip | 246.6 | — | 274.5 | 404 |

The skip phase operation (`freight_operation_begin` to `end`, phase `skip`, which includes the transition recheck) has a median of 1,078.6 ms (1,042.1 to 1,126.4). Each restored VM has a new identity and a new VMM PID.

| Call | Step | Publication | Parent | Source VM | Gen | Restored as |
|---:|---:|---|---|---|---:|---|
| 1 | 4 | `01a23428-9bfd-7182-9099-2119b1f93bd3` | seed | `01a23427-8b7f-…` | 1 | `01a23428-b37c-…` |
| 9 | 13 | `01a2342a-cfc9-7843-9b97-138eded44392` | `01a23428-9bfd-…` | `01a2342a-5b50-…` | 8 | `01a2342e-adbb-…` |
| 10 | 14 | `01a2342e-d348-74c2-b2a6-f20faa5740a2` | `01a2342a-cfc9-…` | `01a2342e-adbb-…` | 9 | `01a23430-20da-…` |
| 11 | 16 | `01a23430-639e-7370-96de-6168a3ef6d5a` | `01a2342e-d348-…` | `01a23430-20da-…` | 10 | `01a23431-2a0c-…` |
| 13 | 18 | `01a23432-4e53-7f61-899e-23cace4cc986` | `01a23430-639e-…` | `01a23431-2a0c-…` | 11 | `01a23433-3f99-…` |
| 14 | 19 | `01a23433-7c72-7980-a392-621b8910d0ae` | `01a23432-4e53-…` | `01a23433-3f99-…` | 12 | `01a23434-00e4-…` |
| 15 | 20 | `01a23434-23f5-7eb3-a202-b1e2464fc8f7` | `01a23433-7c72-…` | `01a23434-00e4-…` | 13 | `01a23434-53d3-…` (final inspection) |

The publication chain runs from the seed through seven children with no gap; each publication was restored before the next tool. Call 15 used the final oracle checkpoint. Catalog from one record to 8. Both oracles: `freight_oracle_end` `ok`; artifact `c9b3af97…f6363`; independent script hash `b043a495…be95` on the final inspection VM; `pilot_exit=0`; `empty_after` true; the independent wrapper read an empty roster.

## 5. Reply parity against arm 1

Fourteen of the 15 first statuses are equal to arms 1, 2 and 3 (call 7 `1`, call 12 `-1`, the other twelve `0`). Call 8 has status `-1` in arm 4 and status `0` in arms 1, 2 and 3. Eleven replies match all three on both stream hashes (calls 1–10, 12). Calls 11, 13 and 14 differ on stderr; call 15 differs on stdout. The same four replies differ against every earlier arm. These observations do not establish equal work or a cause. (Corrected on 2026-12-02: the first version of this paragraph said that all 15 statuses were equal.)

Dispatch to first reply medians: arm 4 1.159 s, arm 1 0.365 s, arm 2 0.584 s, arm 3 0.419 s. Request to first reply medians: 4.429, 0.851, 4.040, 1.501 s. The largest per-call dispatch-to-reply differences against arm 3 are calls 1 (2.945 against 0.419 s), 11 (7.200 against 3.327 s), 13 (6.003 against 2.706 s) and 14 (6.163 against 2.741 s). First-reply guest medians (guest / workload / feed MiB): arm 4 250.84 / 40.35 / 16.47; the per-step table is in `accounting/session-summary.json`.

## 6. Accounting

Method: the baseline method of `X2-memory-operator-plan.md` and `DERIVATION.md`; the split, role, pressure and CPU rules of `X2-service-charge-breakdown.md`. All steps ran as inline commands; no script file was created.

### 6.1 Like-for-like table

Host cells give covered mean MiB; covered GiB·s; coverage.

| Measure | **Arm 4 direct-execute** | Arm 1 resident | Arm 2 stock-all | Arm 3 machinery |
|---|---:|---:|---:|---:|
| Replay session, s | **781.239** | 717.830 | 765.198 | 724.802 |
| Median request to first reply, s | **4.429** | 0.851 | 4.040 | 1.501 |
| Median dispatch to first reply, s | **1.159** | 0.365 | 0.584 | 0.419 |
| Total wait, s | **690.316** | 688.801 | 688.813 | 688.801 |
| Publications / skips / restores | **7 / 6 / 13** | 0 / 0 / 0 | 14 / 0 / 14 | 0 / 0 / 0 |
| Trace-bound / decisions / verifier exit 0 | **15 / 13 / 13** | none | none | 15 / 14 / 0 (exit 1, expected) |
| First-reply guest Linux use, MiB | **250.84** | 242.24 | 257.77 | 256.00 |
| First-reply workload charge, MiB | **40.35** | 33.98 | 46.10 | 42.28 |
| First-reply feed charge, MiB | **16.47** | 15.76 | 16.05 | 14.62 |
| Host service charge | **1,915.86; 1,459.607; 99.86%** | 1,957.69; 1,371.086; 99.91% | 1,933.76; 1,443.083; 99.87% | 1,979.74; 1,400.042; 99.91% |
| Workload VMM PSS | **66.67; 48.568; 95.49%** | 285.04; 199.583; 99.88% | 49.07; 35.176; 95.92% | 280.03; 197.993; 99.89% |
| Selected file residency | **1,331.71; 999.092; 98.34%** | 695.65; 487.212; 99.91% | 1,388.54; 995.629; 95.95% | 714.80; 504.783; 99.77% |
| First in-session service charge, bytes | **1,526,730,752** | 1,849,536,512 | 1,985,826,816 | 1,873,227,776 |
| First selected-file residency, bytes | **500,867,072** | 638,599,168 | 636,665,856 | 658,247,680 |
| Device `8:0` read / write, bytes | **268,644,352 / 7,352,320** | 110,546,944 / 4,562,944 | 125,526,016 / 11,554,816 | 106,254,336 / 5,017,600 |
| `8:0` read counter at first in-session sample, bytes | **547,553,280** | 706,625,536 | 672,022,528 | 725,278,720 |
| Logical differential snapshot bytes | **1,260,166,935** | unavailable | 1,070,083,629 | unavailable |
| Startup prefetch bytes read | **1,972,850,688** | unavailable | 1,989,017,600 | unavailable |
| Host CPU, `usage_usec` CPU seconds | **456.00** | 262.71 | 385.07 | 280.38 |
| Host CPU, `user_usec` / `system_usec` | **349.90 / 106.10** | 211.98 / 50.74 | 302.72 / 82.35 | 230.16 / 50.21 |
| Mean cores over the session | **0.584** | 0.366 | 0.503 | 0.387 |
| Memory stall, some / full, s | **0.000 / 0.000** | 0.000 / 0.000 | 0.000 / 0.000 | 0.000 / 0.000 |
| I/O stall, some / full, s | **2.268 / 2.260** | 0.077 / 0.076 | 0.352 / 0.351 | 0.099 / 0.099 |
| CPU stall, some / full, s | **0.287 / 0.287** | 0.359 / 0.359 | 0.178 / 0.178 | 0.490 / 0.490 |
| Median checkpoint / restore / release time | **6,224.6 / 1,795.6 / 224.1 ms** | unavailable | 3,798.4 / 1,890.6 / 567.5 ms | unavailable |

Sources: `FIVE-ARM-resident-result.md`, `FIVE-ARM-stock-all-result.md`, `FIVE-ARM-machinery-result.md`. Stall shares of the arm 4 session: memory 0.000%; I/O 0.290%; CPU 0.037%.

### 6.2 Snapshot machinery durations (decision D12)

| Measure | Definition (lifecycle events) | n | Median ms | Min / max ms |
|---|---|---:|---:|---:|
| Checkpoint time | `freight_operation_end.time_ns − freight_operation_begin.begin_ns`, phase `checkpoint` | 7 | **6,224.6** | 4,858.1 / 9,302.2 |
| Restore time | same, phase `restore` (in-session restores) | 12 | **1,795.6** | 1,685.7 / 2,270.2 |
| Final inspection restore | same, phase `inspection` | 1 | 1,965.5 | — |
| Release time | `source_exit.time_ns − freight_skip_begin.time_ns` (release without publication) | 6 | **224.1** | 187.3 / 297.4 |
| Skip phase operation | `freight_operation_end − freight_operation_begin`, phase `skip` (transition recheck, release, 404 proof) | 6 | 1,078.6 | 1,042.1 / 1,126.4 |
| Release inside a checkpoint | `source_exit.time_ns − published.time_ns` | 7 | 593.0 | 519.9 / 685.1 |
| Publish API call | `pack_built.publish_end_ns − publish_begin_ns` | 7 | 4,735.1 | 3,250.8 / 7,960.3 |
| Restore created to ready | `freight_restore_audited.elapsed_ns` | 13 | 302.8 | 249.0 / 541.0 |

The 7 checkpoint operations sum to 46.2 s; the 12 restores and the inspection about 23.5 s; the 6 skip operations about 6.5 s. The checkpoint operation here includes the transition recheck (`optimistic_transition`: catalog chain check, census, detail read) and the publication; its publish API call is longer than in arm 2 (4,735 against 1,891 ms median) because each publication carries the state of several calls after the skips (1,260,166,935 logical snapshot bytes over 7 publications, against 1,070,083,629 over 14 in arm 2).

### 6.3 Service charge split (`memory.stat`, covered mean MiB; coverage 99.86%)

| Series | Arm 4 | Arm 1 | Arm 2 | Arm 3 |
|---|---:|---:|---:|---:|
| `memory.current` | 1,915.86 | 1,957.69 | 1,933.76 | 1,979.74 |
| `anon` | 141.97 | 255.33 | 138.62 | 263.90 |
| `file` | 1,729.93 | 1,670.22 | 1,749.34 | 1,684.02 |
| `kernel` | 43.07 | 31.15 | 44.90 | 30.86 |
| `memory.current − anon − file` | 43.96 | 32.14 | 45.80 | 31.83 |
| `anon + file + kernel` | 1,914.97 | 1,956.70 | 1,932.86 | 1,978.77 |
| Residual per sample, mean / largest bytes | 929,367 / 20,619,264 | 1,038,273 / 8,830,976 | 943,012 / 18,120,704 | 1,014,859 / 3,411,968 |
| `shmem` (inside file) | 0.00 | 0.01 | 0.00 | 0.01 |
| `file_mapped` (inside file) | 60.44 | 138.53 | 55.13 | 126.17 |
| `file_dirty` (inside file) | 2.17 | 0.18 | 0.67 | 0.18 |
| `inactive_file` / `active_file` | 1,671.43 / 58.47 | 1,151.59 / 518.60 | 1,701.58 / 47.72 | 1,165.55 / 518.43 |
| `slab_reclaimable` / `slab_unreclaimable` (inside kernel) | 29.53 / 7.59 | 14.18 / 7.99 | 31.41 / 7.58 | 13.97 / 7.99 |
| `kernel_stack`, `pagetables`, `sec_pagetables`, `sock`, `percpu`, `vmalloc` (inside kernel) | 1.53, 2.32, 0.33, 0.00, 0.39, 0.71 | 1.46, 2.82, 1.16, 0.00, 0.36, 2.33 | 1.54, 2.45, 0.26, 0.00, 0.39, 0.62 | 1.44, 2.77, 1.16, 0.00, 0.36, 2.33 |
| `file` share of the charge | 90.3% | 85.3% | 90.5% | 85.1% |

The partition `anon + file + kernel` holds within a mean residual of 0.93 MB per sample (0.05%). Parts marked "inside" overlap their total.

### 6.4 Per-role PSS (covered mean MiB; presence = share of in-session meter rows with the role)

| Role | Arm 4 | Presence | Arm 1 | Arm 2 | Arm 3 |
|---|---:|---:|---:|---:|---:|
| Provider server | **39.37** | 100% | 35.57 | 41.48 | 36.62 |
| docker-registry | **14.69** | 100% | 14.71 | 15.03 | 14.80 |
| uvm-ublk-daemon | **51.79** | 100% | 32.45 | 56.83 | 32.65 |
| Workload VMM | **245.63** (242.0 when present; max 426.8) | 27.8% | 285.05 (100%) | 237.00 (21.7%) | 280.03 (100%) |
| Recorder VMM | **2.43** (max 147.8) | 95.9% | unavailable | 4.02 | unavailable |
| Other firecracker (pool) | **1.33** | 100% | 2.05 | 1.34 | 2.03 |
| Replay runner | **11.87** | 100% | 11.94 | 11.89 | 12.10 |
| Pilot | **16.49** | 100% | 16.47 | 16.46 | 16.49 |
| Python helpers | **31.00** | 100% | 28.38 | 30.63 | 28.72 |
| Launcher bash | **1.24** | 100% | 1.22 | 1.25 | 1.24 |
| Other (aenv) | **13.08** (8.0 s covered) | 2.82% | unavailable: 2 rows | 12.83 | 12.77 |
| All members together | **237.79** | 100% | 427.86 | 229.26 | 424.89 |

PSS overlaps `anon` and `file_mapped`; it is a view of the processes, not a partition of the charge. The tracer runs inside the guest and is not a host process.

### 6.5 Session details

- Session window `[268033895744884, 268815134953608]`, 781.239 s. Service series 781 points; file series 776 points, 4 rows without complete file residency, 13 selected inode sets. The selected set had three seed files with 0 resident bytes until `checkpoint-cache-paths.json` appeared 1.0 s before `session_start`; it then held 22 files with 500,736,000 resident bytes read back by the cold first restore (576 to 650 MB in arms 1 to 3).
- Device `8:0` endpoints `[268034841654511, 268034864727986]` and `[268814983880062, 268815001443831]` (780.139 s). Counters: read 547,553,280 → 816,197,632; write 832,401,408 → 839,753,728. Device `259:17` and `(unknown)` lack a complete delta; devices are not summed. These are service-accounted counters, not physical media traffic.
- Differential layer bytes 1,259,872,256 of 1,260,166,935 logical snapshot bytes. Prefetch read equals requested for all 13 restores.
- Meter: 873 rows in `accounting/cgroup.jsonl`, zero failures, `cgroup.stderr` empty.
- Guest points: 58 (staged-ready 1, pre-tool 15, first-reply 15, pre-publish 13, restore-ready 13, post-artifact-oracle 1), all ACK, nonce, role, boot and final-provider checks passed. Phase medians (guest / workload / feed MiB): pre-tool 246.05 / 20.09 / 16.47; pre-publish 256.35 / 31.02 / 16.02; restore-ready 247.64 / 20.10 / 16.47; staged-ready 274.04 / 4.41 / 19.66; post-artifact-oracle 253.77 / 30.56 / 14.53.
- `cpu.stat`: `nr_periods`, `nr_throttled`, `throttled_usec` are 0 because the unit has no CPU quota; they are not applicable.

## 7. What the arm shows

1. Against arm 2 `stock-all` (same cold setup, no tracer, publish at every pausable boundary): session +16.0 s, host CPU +70.9 CPU seconds, I/O stall +1.916 s, 7 publications against 14, 13 restores against 14, logical snapshot bytes 1,260,166,935 against 1,070,083,629. The service charge is 17.9 MiB lower and the file residency 56.8 MiB lower, inside the spread of the cold arms. The conditional policy published less often but each publication was larger; the session was not shorter in this run.
2. Against arm 3 `machinery` (no `ptrace`, no snapshot machinery): session +56.4 s, host CPU +175.6 CPU seconds, I/O stall +2.169 s, median request to first reply 4.429 against 1.501 s, median dispatch to first reply 1.159 against 0.419 s, classification 454 against 281 ms median. This difference holds both the `ptrace` cost and the snapshot machinery (7 checkpoints, 13 restores, 6 releases: about 76 s of machinery operations in this arm). The set report must separate them; arm 5 will not, because it adds only directory removal.
3. This run read 268,644,352 bytes from device `8:0` in session, more than any earlier arm (106 to 139 MB), and the first in-session charge is 1,526,730,752 bytes, lower than the 1.85 to 1.99 GB of arms 1 to 3: the cold first restore had read back less of the seed when the session began (500,736,000 against 576 to 650 MB), so more of it was read during the session. The service charge over the session is the same as in the other arms.
4. The PSS of registry, runner, pilot and launcher is equal to arms 1 to 3 within 0.4 MiB, helpers within 2.6 MiB and the server within 3.8 MiB (35.6 to 41.5 MiB across the four arms). The ublk daemon follows the snapshot traffic, not the tracer: 32.5 MiB in the arms without checkpoints (1, 3) and 51.8 to 56.8 MiB in the arms with checkpoints (2, 4). Memory does not change with `ptrace`; CPU, I/O stall and reply latency do.

## 8. Residual differences from the original setup

- The `home/deps` and `home/ublk` copies stay charged inside the unit (204,438,076 bytes on disk). After the eviction the unit carried 253,644,800 bytes of `file` charge.
- The original setup dropped the seed before the service started. This run dropped it after `serving`, with the service processes and two pool VMMs running (PSS 57,005,056 bytes together after the eviction).
- The cold first restore read the seed back inside the unit before the session: 500,736,000 resident bytes in the 22 selected files at `session_start`, and a device `8:0` read counter of 547,553,280 bytes at the first in-session sample (155,189,248 in the warm control).
- The systemd unit, the F1C launcher and the stock read-only registry bind are the X2 forms. No historical reference exists for this arm; the earlier cold execute run (`bc058315…`, control kit, 1,909.03 MiB, 775.039 s, 6 skips, 6 publications) is the nearest earlier evidence.

## 9. What the arm does not show

- One run. No variance. The 16.0 s and 70.9 CPU-second differences against arm 2 are single observations.
- Equal work is not established: reply streams differ at calls 11, 13, 14 and 15 against every arm; publications differ in count and size.
- The skip path is a prototype rule on live evidence. A candidate is not proof of safe reuse; the PLAN.md limits apply.
- Device attribution does not show physical media traffic. Service charge, VMM PSS and file residency are separate series and must not be summed or subtracted.

## 10. Receipts

Worker spool `$HOME/f1-native-9657fc5afc1ed8a9f8e28a777eddacf17b618b2a894eef3d88d89f974ed3a783`. Full list `accounting/SHA256SUMS` (`67daf3354ec9ae7badf2bf714334426139499649f249f17acf15dc3bfe6eec69`), including the 26 `freight-direct-*` files. SHA-256:

| File | SHA-256 |
|---|---|
| `accounting/cgroup.jsonl` (873 rows) | `4e487caad60a86e42953fc692652888bf0bce6ba34a07b49efd7f376046216fe` |
| `accounting/session-summary.json` | `5cf8267de1de3d5d3cfb4e8d5470bc4f98a4fa64c8a98baec80841495fc81f33` |
| `accounting/final-404.txt` | `14ed8d225360da337198120f1b61294df30fe9dcddce41b9ecc9a6a17dd4aefb` |
| `accounting/seed-evict-before-service.json` | `c52e190eb63cf9ca01d87387a6a07ee99c5083522e99f034b709747376811f9d` |
| `accounting/seed-evict-before-files.json` | `15f38adc42a1630a39b84cf9849ed21150362d2cb834f9f6e41defbd3d7c2e24` |
| `accounting/seed-evict-command.json` | `955a1dbda05c5984e1d6ae6ef73de7596dc0d3c7a2f4322d73335b2d61aee2e6` |
| `accounting/seed-evict-after-service.json` | `b6c481db48f4222b82a9ca4309f7c52837df5da9c6c1a44dc45c21777278637b` |
| `accounting/seed-evict-after-files.json` | `a8ed8c0d41d47f9440fba25bdbbe8892170f44a9ddb7ae129a898d859c298391` |
| `accounting/seed-evict-check.json` | `920cdc2ee0f98d6d89f8fc38b49483780bafdd28c592d61b6fe99819f6a4b4a8` |
| `accounting/initial-membership.json` | `4a8959de36baae44b0fe8b677bc1e4784dc7de328362ea16d4bea758e2b03523` |
| `accounting/preflight-service.json` (post-eviction) | `b76bd7d7d6090be72e5132d4b2a56181c0e9d4b5534542a3a5e823bc3bdbdf26` |
| `accounting/preflight-files.json` (post-eviction) | `57d164fee8f4fa4ba3975c951662c43358aa29f6fda51d05d7ba16f8aa80def7` |
| `accounting/preflight.txt` | `c457b26d3bc62cd38bf74ebd2cbb78c10b7d0522c172d0d1be42c76d0cda873d` |
| `accounting/membership.txt` | `4fafbd2c008e5ed28dd487eb1b7051764c38b74de79203b6a71216a14f5990fb` |
| `accounting/stock-after.txt` | `c5043155d6dfe2b84a1d86d440362ddf2c5a6377e0393448fe69c8b163f94032` |
| `scope-serve.log` | `d2ab01e3ab6b78ac255f29ce3f6d7b41dbf7df948a05a610d724a39d494e346e` |
| `scope-teardown.log` | `a4c1ef5e73f96789303be75e3b4123ccae927220aa21b36b87e3c39215c7ffc6` |
| `pilot-exit.txt` | `2320dd78dee2dd9ddfd94333e88fd7270c7deb9f95ff973658410719404cd958` |
| `raw/pilot-console.log` | `fe88592e4b105e50695cea852d02dc02adba10cdc45dc5e32533039a6d74fb52` |
| `raw/final-roster/stdout` (`[]`) | `37517e5f3dc66819f61f5a7bb8ace1921282415f10551d2defa5c3eb0985b570` |
| `kit/prepared/result.json` | `092fe6170d57dce9a7ccdfabc488cae21ca97ceed40361af97ad5bc824178281` |
| `kit/prepared/direct-staging.txt` | `4909dd99967c0c0d845b1689a2490a57773560c94b708156cd92c1474c0a2694` |
| `kit/prepared/out/events.jsonl` | `3bcfe1981d715815f86106e0fafeffd392345c38e7a4b54db85859e6f7b19574` |
| `kit/prepared/out/lifecycle.jsonl` | `d9cdc5eeb2b40631fc5fb13f4c2a9f233eef122c8835473dc51349f6792c0a62` |
| `kit/prepared/out/host.jsonl` | `a4ce8bd7efd9db20c9aca67a7c9863f95a34e0cce10060fb38163f1aa7465de0` |
| `kit/prepared/out/host-cuts.jsonl` | `1f02b95be720a13daaf72b32d247ace1ca534684be512e26b1b70bfc74857b8e` |
| `kit/sha256sums`, `kit/pilot.py`, `kit/strace`, `kit/scripts/zb-trace/stock/checkpoint.py` | `d8cba41f…`, `4559fa61…`, `d8debd7e…`, `1c23f6fb…` |

The spool also retains the six `raw/final-404-<vm>/` wrapper records, the 13 decision files and 13 `syscalls` exports, 7 `pack-*.bin` manifests, the 58 checked points with their `memory-*.json` and `point-*.jsonl` files, `bindings.json`, `checkpoint-cache-paths.json` and `freight-roster.json`.

## 11. Closure and limits

- Teardown `--check` passed; TERM went to server `912231` only; the launcher logged `exit=0`. The unit is `inactive (dead)`, `Result=success`, its cgroup disappeared, no `x2-freight-*`, `f1-*` or `*freight*` unit is loaded, no experiment process remains. The scope directory stays as evidence.
- After the run the eight stock tasks are the same as before (PID, start ticks, command name). Four `firecracker` processes run, all in the stock unit.
- No code or executable file was created. The seed-evict command, the meter loop, the pilot exit wrapper and the analysis were inline commands. No permission was relaxed. No push. No delegation. Arm 5 was not started.
- Root use: the approved X2 forms, the approved seed-evict command, the CLI wrapper roster read and the six HTTP 404 reads, and one read-only size read of `home/deps` and `home/ublk` in the owned scope after the run.
