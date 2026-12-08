# Five-arm set: arm 2 `stock-all` result

**Status: completed.** One native Freight Dispatch replay ran in mode `stock-all` (kit version 5, cold seed) inside the X2 measurement setup. The pilot completed 15 requests, dispatches and replies, and 61 wait start/end pairs. There were 14 publications, 14 restores and no tracer. Every pausable boundary published; the one boundary with a progress obligation stayed live. The reason `next_request_already_due` did not occur. Both final oracles passed. The approved teardown closed the scope. The stock scope did not change.

**Answer.** The cold `stock-all` arm measures a covered mean service charge of 1,933.76 MiB over a 765.198 s session, with a median checkpoint time of 3,798 ms and a median restore time of 1,891 ms. It matches the earlier cold `off` arm (`aa78f836…`, 14 publications, veto never fired) within run-to-run spread on every resource: charge 1,945.16 MiB, session 763.704 s, CPU 392 against 385 CPU seconds. Against arm 1 `resident` it costs 47.4 s more session time, 122.4 more CPU seconds and 692.9 MiB more selected file residency, with 14 snapshot publications against none.

## 1. Run record

| Item | Value |
|---|---|
| Arm | 2 `stock-all`: runner `--freight-live-trace off`, `FREIGHT_POLICY=no-deadline`, `FREIGHT_REMOVE_CALL_DIR` unset (set by `pilot.py` from its `FIVE` table; the operator shell held no `FREIGHT_*` variable) |
| Run ID | `70e23716ef1b5890881ff967b1a9959da5593a234e51303cc58270fea4c40936` |
| Worker spool | `/users/vvtrunov/f1-native-70e23716ef1b5890881ff967b1a9959da5593a234e51303cc58270fea4c40936` |
| Scope | `/local/zb-study3-stock/f1-70e23716ef1b5890881ff967b1a9959da5593a234e51303cc58270fea4c40936` |
| Unit | `x2-freight-70e23716….service`, cgroup `/system.slice/x2-freight-70e23716….service` |
| Kit version 5 | `sha256sums` `d8cba41f…819ef`, `pilot.py` `4559fa61…f75cec`, `checkpoint.py` `1c23f6fb…cdeabf`, `trace-wrap` `15ee17c6…18995` |
| Runner, `run-pilot.py`, `pair_cleanup.py` | `a1415717…`, `8baf871a…`, `e41425d9…` |
| Launcher, teardown, CLI wrapper, seed manifest, meter | `d645d682…`, `92ce1076…`, `e9e013d7…`, `7d725507…`, `bfda3029…` |
| Pilot command | approved X2 join form, `… /usr/bin/python3 -B "$KIT/pilot.py" "$KIT" "$SCOPE" "$RUN" stock-all` |

Kit transferred, manifest passed on the worker, no `prepared/`, no `__pycache__`.

Timeline (UTC, worker clock):

| Time | Step |
|---|---|
| 23:39:56Z | Read-only preflight: cgroup v2, `sudo -n`, the same eight stock tasks, four `firecracker` processes all stock, no live unit, meter digest matched |
| 23:40:16Z | Launcher `--check` printed `CHECK-PASS` |
| 23:40:38Z | `systemd-run` (same properties as the earlier cold-seed runs) |
| 23:41:21Z | Launcher copied and verified 23 seed files; catalog seed-only |
| 23:41:48Z | `serving`. Server PID `898814`, start ticks `26512432`. Registry data bind `ro,relatime`. No default route. `stock-after: 8 tasks, 4 firecracker` |
| after `serving` | Membership: serve `898232/26508011`, server `898814/26512432`, registry `898784/26512326`, ublk `898847/26512437` in the unit cgroup; pool VMMs `898895`, `898897`; observer outside; `MainPID` = `serve.pid`; zero stock PIDs in the unit cgroup |
| 23:41:49–23:41:53Z | Seed-evict step (section 2) |
| 23:42:21Z | Pilot launched and joined the service cgroup |
| 23:43:17Z | `session_start`, monotonic `265239311921364` |
| 23:55:42Z | `session_end`, monotonic `266004509811794` |
| 23:56:37Z | Pilot exit `0`; meter loop ended after the pilot |
| 23:59:21–23:59:23Z | Teardown `--check` passed, then `closed: … stock set unchanged (8 tasks)` |

Pilot and VMM identity: pilot PID `900040`, start ticks `26518285`, cgroup `0::/system.slice/x2-freight-70e23716….service`. Source VM `01a233fc-e752-7361-87cc-de71623ec6ab`. Socket attribution and `SO_PEERCRED` binding gave workload VMM PID `898895`, start ticks `26512443`, a service member. The cold first restore took 9 s. Membership witness at monotonic `265192281606457`: VMM and pilot in the unit cgroup, zero stock members, observer not a member. Whole series: 856 meter rows, zero meter failures, zero member rows with the stock cgroup, zero member rows outside the unit cgroup, zero workload-identity mismatches against the internal PSS sampler. The internal PSS sampler stayed inside the unit cgroup, as in X2.

## 2. Seed-evict step (before and after evidence)

Actor: the root observer outside the unit (`session-1816.scope`). Command at 23:41:51Z, 1,202.0 ms: for each of the 23 keys of the frozen manifest, open read-only, `os.fsync(fd)`, `os.posix_fadvise(fd, 0, 0, os.POSIX_FADV_DONTNEED)`, close. It changed no file content.

| Measure | Before | After |
|---|---:|---:|
| Unit `memory.current`, bytes | 3,344,998,400 | 289,808,384 |
| `memory.stat file`, bytes | 3,250,016,256 | 253,304,832 |
| `memory.stat anon`, bytes | 21,671,936 | 21,676,032 |
| `memory.stat kernel`, bytes | 73,306,112 | 14,827,520 |
| `memory.stat file_dirty`, bytes | 1,159,168 | 1,142,784 |
| Resident bytes in the 23 seed files (mincore) | 2,996,711,424 of 2,996,656,708 | 0 |
| File probe: selected seed files resident bytes | 57,344 (3 files) | 0 (3 files) |
| Members | bash, docker-registry, server, uvm-ublk-daemon, 2 firecracker | the same six |

Unit charge fell by 2,913.66 MiB. All 23 files show 0 resident bytes after the command. Both required conditions held. Member PSS after the eviction: 57,559,040 bytes together. The `file_dirty` remainder is not seed data: the 23 files are clean after `fsync`. Receipts: `accounting/seed-evict-{before,after}-{service,files}.json`, `accounting/seed-evict-command.json`, `accounting/seed-evict-check.json`.

## 3. Mode evidence (`stock-all`)

- `result.json`: `arm: stock-all`, `mode: off`, `policy: no-deadline`, `freight_env: {"FREIGHT_POLICY": "no-deadline"}`. `freight_experiment_configuration`: `freight_live_trace_mode: off`, `live_tracing_enabled: false`, `selection: stock`.
- No tracer staged: `prepared/freight-live-pins.json` present; `prepared/direct-staging.txt` and `direct_staged_ns` absent; zero `freight-direct-*` and `freight-trace-*` files in `prepared/out` (264 entries); zero `freight_trace_*` events.
- 15 `freight_boundary` events, `trace_status=off`: 14 `action=checkpoint, reason=stock_checkpoint` (calls 1–11, 13–15) and one `action=live, reason=tool_progress` (call 12: the guest still had a progress obligation, so the boundary was not pausable; decision D1 keeps such a boundary live). `first_reply_running` did not occur. **`next_request_already_due` did not occur.** The lead's list named `stock_checkpoint` and `first_reply_running`; the third reason `tool_progress` is the progress case of D1 and the same behavior the `off` arms showed at call 12. It is not a wrong mode.
- Every pausable boundary published: 14 pausable boundaries, 14 publications.
- No tool or lifecycle cancellation or timeout: 15 replies, none with `native_error`; 44 `freight_operation_end` events (15 `trace-probe`, 14 `checkpoint`, 13 `restore`, one `inspection`, one `audit`), all `ok`.
- Both oracles: `freight_oracle_end` `ok`, `execution_ok`, `artifact_matches`; artifact `c9b3af97…f6363`; independent script hash `b043a495…be95` on the final inspection VM `01a23409-70c9-…`; `pilot_exit=0`; `empty_after` true; the independent wrapper read an empty roster.

## 4. Publication lineage

The chain runs from the seed through 14 children with no gap. Each source exit has phase `checkpoint` with the published PID and start ticks; each publication was the restore snapshot of the next VM. Catalog from one record to 15.

| Call | Step | Publication | Parent | Source VM (gen) | Restored as |
|---:|---:|---|---|---|---|
| 1 | 4 | `01a233fd-dd25-7802-ab05-140e537f2f94` | seed | `01a233fc-e752-…` (1) | `01a233fd-f23d-…` |
| 2 | 5 | `01a233fe-04c6-7ac2-9195-f842817bd3cd` | `01a233fd-dd25-…` | `01a233fd-f23d-…` (2) | `01a233fe-10ec-…` |
| 3 | 6 | `01a233fe-2282-70f3-97e3-b8c9097a9d65` | `01a233fe-04c6-…` | `01a233fe-10ec-…` (3) | `01a233fe-2eb2-…` |
| 4 | 7 | `01a233fe-418c-7951-81fa-b78f42cd6e3c` | `01a233fe-2282-…` | `01a233fe-2eb2-…` (4) | `01a233fe-4db1-…` |
| 5 | 8 | `01a233fe-5ed3-7af0-b2d6-d11a6f47a3f2` | `01a233fe-418c-…` | `01a233fe-4db1-…` (5) | `01a233fe-6bf1-…` |
| 6 | 9 | `01a233fe-7f4b-7240-ab81-43645b9a8e9a` | `01a233fe-5ed3-…` | `01a233fe-6bf1-…` (6) | `01a233ff-910e-…` |
| 7 | 11 | `01a233ff-a278-7610-b465-289300ffaf62` | `01a233fe-7f4b-…` | `01a233ff-910e-…` (7) | `01a233ff-aecd-…` |
| 8 | 12 | `01a233ff-e8d7-75f3-9b67-d2333714a8ca` | `01a233ff-a278-…` | `01a233ff-aecd-…` (8) | `01a23400-081b-…` |
| 9 | 13 | `01a23400-19da-73f3-bfc0-7c4d326beca0` | `01a233ff-e8d7-…` | `01a23400-081b-…` (9) | `01a23404-0386-…` |
| 10 | 14 | `01a23404-1cea-7a61-88ce-c4d86d53181d` | `01a23400-19da-…` | `01a23404-0386-…` (10) | `01a23405-7190-…` |
| 11 | 16 | `01a23405-92e3-7982-a500-c653300ca56a` | `01a23404-1cea-…` | `01a23405-7190-…` (11) | `01a23406-6a8a-…` |
| 13 | 18 | `01a23407-6e8e-7f00-a529-906c1c395154` | `01a23405-92e3-…` | `01a23406-6a8a-…` (12) | `01a23408-6f97-…` |
| 14 | 19 | `01a23408-8dc3-75f2-bd2d-a54394814e03` | `01a23407-6e8e-…` | `01a23408-6f97-…` (13) | `01a23409-2262-…` |
| 15 | 20 | `01a23409-3794-7890-9ff9-6e84a1291a01` | `01a23408-8dc3-…` | `01a23409-2262-…` (14) | `01a23409-70c9-…` (final inspection) |

Per call (request to first reply, dispatch to first reply, status, boundary):

| Call | Step | s | s | Status | Boundary |
|---:|---:|---:|---:|---:|---|
| 1 | 4 | 0.946 | 0.413 | 0 | checkpoint, stock_checkpoint |
| 2 | 5 | 9.118 | 0.203 | 0 | checkpoint, stock_checkpoint |
| 3 | 6 | 6.338 | 0.080 | 0 | checkpoint, stock_checkpoint |
| 4 | 7 | 5.930 | 0.403 | 0 | checkpoint, stock_checkpoint |
| 5 | 8 | 5.516 | 0.106 | 0 | checkpoint, stock_checkpoint |
| 6 | 9 | 3.050 | 0.584 | 0 | checkpoint, stock_checkpoint |
| 7 | 11 | 2.607 | 0.138 | 1 | checkpoint, stock_checkpoint |
| 8 | 12 | 14.559 | 9.301 | 0 | checkpoint, stock_checkpoint |
| 9 | 13 | 2.738 | 0.209 | 0 | checkpoint, stock_checkpoint |
| 10 | 14 | 4.040 | 1.515 | 0 | checkpoint, stock_checkpoint |
| 11 | 16 | 6.078 | 3.541 | 0 | checkpoint, stock_checkpoint |
| 12 | 17 | 3.687 | 1.157 | -1 | live, tool_progress |
| 13 | 18 | 3.272 | 2.831 | 0 | checkpoint, stock_checkpoint |
| 14 | 19 | 5.401 | 2.838 | 0 | checkpoint, stock_checkpoint |
| 15 | 20 | 3.274 | 0.654 | 0 | checkpoint, stock_checkpoint |

Waits: 61 start and 61 end rows, total 688.813 s, final wait 12.146 ms at rollout line 153.

## 5. Reply parity against arm 1 `resident`

All 15 first statuses are equal (13 × `0`, call 7 `1`, call 12 `-1`). Eleven replies match on both stream hashes (calls 1–10, 12). Calls 11, 13 and 14 differ on stderr; call 15 differs on stdout. The same four replies differ against the cold `off` and cold `execute` arms, and against every earlier arm-to-arm comparison. These observations do not establish equal work or a cause.

First-reply guest values (guest Linux use / workload charge / feed charge, MiB) per step are in `accounting/session-summary.json` (`first_reply_guest_comparison`). Medians: arm 2 257.77 / 46.10 / 16.05; arm 1 242.24 / 33.98 / 15.76.

## 6. Accounting

Method: the baseline method of `X2-memory-operator-plan.md` and `DERIVATION.md`; the split, role, pressure and CPU rules of `X2-service-charge-breakdown.md`. All steps ran as inline commands; no script file was created.

### 6.1 Like-for-like table

Host cells give covered mean MiB; covered GiB·s; coverage. Cold `off` is the earlier arm with the deadline veto (`aa78f836…`); it is context here because the veto never fired in it. The historical stock reference is the OFF-stock run.

| Measure | **Arm 2 stock-all** | Arm 1 resident | Cold off (`aa78f836…`) | Historical stock reference (OFF-stock) |
|---|---:|---:|---:|---:|
| Replay session, s | **765.198** | 717.830 | 763.704 | 758.048 |
| Median request to first reply, s | **4.040** | 0.851 | 3.830 | 3.753 |
| Median dispatch to first reply, s | **0.584** | 0.365 | 0.325 | 0.491 |
| Total wait, s | **688.813** | 688.801 | not in the arm record | 688.512 |
| Publications / restores | **14 / 14** | 0 / 0 | 14 / 14 | 13 / 13 |
| First-reply guest Linux use, MiB | **257.77** | 242.24 | 248.00 | 234.50 |
| First-reply workload charge, MiB | **46.10** | 33.98 | 33.20 | 32.90 |
| First-reply feed charge, MiB | **16.05** | 15.76 | 15.63 | 15.15 |
| Host service charge | **1,933.76; 1,443.083; 99.87%** | 1,957.69; 1,371.086; 99.91% | 1,945.16; 1,449.706; 99.93% | 1,716.54; 1,267.455; 99.74% |
| Workload VMM PSS | **49.07; 35.176; 95.92%** | 285.04; 199.583; 99.88% | 47.12; 33.456; 95.20% | 46.45; 32.838; 95.51% |
| Selected file residency | **1,388.54; 995.629; 95.95%** | 695.65; 487.212; 99.91% | 1,422.26; 1,017.153; 95.89% | 1,391.83; 993.950; 96.47% |
| First in-session service charge, bytes | **1,985,826,816** | 1,849,536,512 | 1,997,656,064 | 1,795,133,440 |
| First selected-file residency, bytes | **636,665,856** | 638,599,168 | 647,659,520 | 645,427,200 |
| Device `8:0` read / write, bytes | **125,526,016 / 11,554,816** | 110,546,944 / 4,562,944 | 111,853,568 / 10,293,248 | 113,864,704 / 8,445,952 |
| `8:0` read counter at first in-session sample, bytes | **672,022,528** | 706,625,536 | 661,151,744 | not in the reference record |
| Logical differential snapshot bytes | **1,070,083,629** | unavailable: no publication | 1,135,820,334 | 1,093,527,997 |
| Startup prefetch bytes read | **1,989,017,600** | unavailable: no restore | 2,086,424,576 | not in the reference record |
| Host CPU, `usage_usec` CPU seconds | **385.07** | 262.71 | 392.16 | not in the reference record |
| Host CPU, `user_usec` / `system_usec` | **302.72 / 82.35** | 211.98 / 50.74 | 305.92 / 86.24 | not in the reference record |
| Mean cores over the session | **0.503** | 0.366 | 0.513 | not in the reference record |
| Memory stall, some / full, s | **0.000 / 0.000** | 0.000 / 0.000 | 0.000 / 0.000 | not in the reference record |
| I/O stall, some / full, s | **0.352 / 0.351** | 0.077 / 0.076 | 0.352 / 0.351 | not in the reference record |
| CPU stall, some / full, s | **0.178 / 0.178** | 0.359 / 0.359 | 0.159 / 0.159 | not in the reference record |

Sources: `FIVE-ARM-resident-result.md`, `X2-cold-seed-off-result.md`, `X2-service-charge-breakdown.md`, `/tmp/opencode/team.lQMPNH/tester-to-lead-resident-native-v2-final-audit.txt:9–19,29–31`, `/tmp/opencode/team.lQMPNH/freight-pair-accounting/DERIVATION.md`.

Stall shares of the session: memory 0.000%; I/O 0.046%; CPU 0.023%.

### 6.2 Snapshot machinery durations (decision D12)

| Measure | Definition (lifecycle events) | n | Median ms | Min / max ms |
|---|---|---:|---:|---:|
| Checkpoint time | `freight_operation_end.time_ns − freight_operation_begin.begin_ns`, phase `checkpoint` | 14 | **3,798.4** | 3,516.6 / 6,839.1 |
| Restore time | same, phase `restore` (in-session restores) | 13 | **1,890.6** | 1,797.5 / 1,963.6 |
| Final inspection restore | same, phase `inspection` | 1 | 2,015.2 | — |
| Release time | `source_exit.time_ns − published.time_ns` (publication complete to source VM gone, inside the checkpoint) | 14 | **567.5** | 518.6 / 641.2 |
| Publish begin to source exit | `source_exit.time_ns − published.begin_ns` | 14 | 2,491.4 | 2,018.8 / 6,473.4 |
| Publish API call | `pack_built.publish_end_ns − publish_begin_ns` | 14 | 1,891.2 | 1,500.0 / 5,946.4 |
| Restore created to ready | `freight_restore_audited.elapsed_ns` | 14 | 312.6 | 255.6 / 390.4 |

The first checkpoint took 6,839 ms because its publish API call includes the first startup-pack recording (5,946 ms); the twelfth took 5,613 ms. The other twelve checkpoints took 3,517 to 4,678 ms. The 14 checkpoint operations sum to 58.5 s; the 13 restores (13 × median) and the inspection take about 26.6 s. A release without publication does not exist in this arm, so no such release time is available. The restore phase operation (1,891 ms) includes the detail read, the create call and the socket attribution before the helper records `restore_created`; the created-to-ready interval is 313 ms.

### 6.3 Service charge split (`memory.stat`, covered mean MiB; coverage 99.87%)

| Series | Arm 2 stock-all | Arm 1 resident | Cold off |
|---|---:|---:|---:|
| `memory.current` | 1,933.76 | 1,957.69 | 1,945.16 |
| `anon` | 138.62 | 255.33 | 136.8 |
| `file` | 1,749.34 | 1,670.22 | 1,761.8 |
| `kernel` | 44.90 | 31.15 | 45.7 |
| `memory.current − anon − file` | 45.80 | 32.14 | 46.5 |
| `anon + file + kernel` | 1,932.86 | 1,956.70 | 1,944.4 |
| Residual per sample, mean / largest bytes | 943,012 / 18,120,704 | 1,038,273 / 8,830,976 | 814,568 / 7,929,856 |
| `shmem` (inside file) | 0.00 | 0.01 | 0.00 |
| `file_mapped` (inside file) | 55.13 | 138.53 | 53.2 |
| `file_dirty` (inside file) | 0.67 | 0.18 | 0.6 |
| `inactive_file` / `active_file` | 1,701.58 / 47.72 | 1,151.59 / 518.60 | 1,714.3 / 47.5 |
| `slab_reclaimable` / `slab_unreclaimable` (inside kernel) | 31.41 / 7.58 | 14.18 / 7.99 | 32.5 / 7.5 |
| `kernel_stack`, `pagetables`, `sec_pagetables`, `sock`, `percpu`, `vmalloc` (inside kernel) | 1.54, 2.45, 0.26, 0.00, 0.39, 0.62 | 1.46, 2.82, 1.16, 0.00, 0.36, 2.33 | 1.5, 2.3, 0.3, 0.0, 0.4, 0.6 |
| `file` share of the charge | 90.5% | 85.3% | 90.6% |

The partition `anon + file + kernel` holds within a mean residual of 0.94 MB per sample (0.05%). Parts marked "inside" overlap their total.

### 6.4 Per-role PSS (covered mean MiB; presence = share of in-session meter rows with the role)

| Role | Arm 2 stock-all | Presence | Arm 1 resident | Cold off |
|---|---:|---:|---:|---:|
| Provider server | **41.48** | 100% | 35.57 | 41.62 |
| docker-registry | **15.03** | 100% | 14.71 | 14.89 |
| uvm-ublk-daemon | **56.83** | 100% | 32.45 | 55.95 |
| Workload VMM | **237.00** (231.74 when present; max 372.82) | 21.7% | 285.05 (100%) | 228.42 (21.5%) |
| Recorder VMM | **4.02** (max 128.89) | 98.6% | unavailable | 4.27 |
| Other firecracker (pool) | **1.34** | 100% | 2.05 | 1.37 |
| Replay runner | **11.89** | 100% | 11.94 | 11.78 |
| Pilot | **16.46** | 100% | 16.47 | 16.14 |
| Python helpers | **30.63** | 100% | 28.38 | 30.48 |
| Launcher bash | **1.25** | 100% | 1.22 | 1.26 |
| Other (aenv) | **12.83** (5.0 s covered) | 1.31% | unavailable: 2 rows | 12.72 |
| All members together | **229.26** | 100% | 427.86 | 225.97 |

PSS overlaps `anon` and `file_mapped`; it is a view of the processes, not a partition of the charge.

### 6.5 Session details

- Session window `[265239311921364, 266004509811794]`, 765.198 s. Service series 765 points; file series 749 points, 16 rows without complete file residency, 29 selected inode sets. The selected set had three seed files with 0 resident bytes until `checkpoint-cache-paths.json` appeared 2.8 s before `session_start`; it then held 22 files with 576,159,744 resident bytes read back by the cold first restore.
- Device `8:0` endpoints `[265239497886224, 265239521754772]` and `[266003669360589, 266003687402160]` (764.169 s). Counters: read 672,022,528 → 797,548,544; write 758,763,520 → 770,318,336. Device `259:17` lacks a complete delta; devices are not summed. These are service-accounted counters, not physical media traffic.
- Differential layer bytes 1,069,494,272 of 1,070,083,629 logical snapshot bytes. Prefetch read equals requested for all 14 restores.
- Meter: 856 rows in `accounting/cgroup.jsonl`, zero failures, `cgroup.stderr` empty.
- Guest points: 60 (staged-ready 1, pre-tool 15, first-reply 15, pre-publish 14, restore-ready 14, post-artifact-oracle 1), all ACK, nonce, role, boot and final-provider checks passed. Phase medians (guest / workload / feed MiB): pre-tool 248.41 / 43.43 / 16.05; pre-publish 252.51 / 43.33 / 16.05; restore-ready 248.79 / 43.33 / 16.05; staged-ready 277.12 / 44.86 / 20.85; post-artifact-oracle 229.91 / 34.09 / 16.21.
- `cpu.stat`: `nr_periods`, `nr_throttled`, `throttled_usec` are 0 because the unit has no CPU quota; they are not applicable.

## 7. What the arm shows

1. `stock-all` and the earlier cold `off` arm are the same measurement within noise: service charge 1,933.76 against 1,945.16 MiB, session 765.198 against 763.704 s, 14 publications in both, file residency 1,388.54 against 1,422.26 MiB, CPU 385.07 against 392.16 CPU seconds, I/O stall 0.352 s in both. The deadline veto never fired in the `off` arm, so the `no-deadline` policy changed no boundary here.
2. Against arm 1 `resident`, publishing at every pausable boundary costs 47.4 s of session time (58.5 s of checkpoint operations and about 26.6 s of restores, partly overlapped with the schedule), 122.4 CPU seconds, 0.275 s more I/O stall, 7.0 MB more device `8:0` writes and 692.9 MiB more selected file residency. The service charge itself is 23.9 MiB lower, inside the spread of the cold arms (1,909 to 1,957 MiB): the published snapshots replace other file cache of the unit.
3. The historical OFF-stock reference (its own setup, veto active, 13 publications) measured 758.048 s and 1,716.54 MiB; this arm is 7.2 s longer and 217.2 MiB (12.7%) higher, with the same residual differences as every cold arm (section 8).
4. The ublk daemon is 56.83 MiB here and 32.45 MiB in the resident arm: the daemon's memory follows the snapshot traffic, not the tracer.

## 8. Residual differences from the original setup

- The `home/deps` and `home/ublk` copies stay charged inside the unit (204,438,076 bytes on disk). After the eviction the unit carried 253,304,832 bytes of `file` charge (90 to 221 MB in the other cold arms).
- The original setup dropped the seed before the service started. This run dropped it after `serving`, with the service processes and two pool VMMs running (PSS 57,559,040 bytes together after the eviction).
- The cold first restore read the seed back inside the unit before the session: 576,159,744 resident bytes in the 22 selected files at `session_start`, and a device `8:0` read counter of 672,022,528 bytes at the first in-session sample (155,189,248 in the warm control).
- The systemd unit, the F1C launcher and the stock read-only registry bind are the X2 forms. The runner is the frozen X2 runner with the `no-deadline` policy of the checkpoint helper; the historical reference used its own runner and kit with the veto active.

## 9. What the arm does not show

- One run. No variance. The differences between `stock-all` and `off` are within run-to-run spread and cannot be separated without repeats (decision D9).
- Equal work is not established: reply streams differ at calls 11, 13, 14 and 15 against arm 1 and every other arm.
- The reference column comes from a different setup and runner. The matched arms of the set are arms 1, 3, 4 and 5.
- Device attribution does not show physical media traffic. Service charge, VMM PSS and file residency are separate series and must not be summed or subtracted.

## 10. Receipts

Worker spool `$HOME/f1-native-70e23716ef1b5890881ff967b1a9959da5593a234e51303cc58270fea4c40936`. Full list `accounting/SHA256SUMS` (`d325d3cb4587d95aae0f1886d43f402fc730df85850963440edf228862af5dd5`). SHA-256:

| File | SHA-256 |
|---|---|
| `accounting/cgroup.jsonl` (856 rows) | `bb80c94dcc4b4737d456721d7f8014fab089dacec3021bdb8521e244692289d8` |
| `accounting/session-summary.json` | `5c7c8173ce795c85413185ce9a7cd870bccc5aab71f5737d2dbb0bde32a0bdfc` |
| `accounting/seed-evict-before-service.json` | `055bfbf171810992c9ecaef51d85bf37ce35c686fa6e342c3f00495bcd65e1ec` |
| `accounting/seed-evict-before-files.json` | `1c47de319f5326d3ab54e9716b10298b662ccd8240fd09bc27298a0e1b8f8de9` |
| `accounting/seed-evict-command.json` | `c0387aef1233bfb76fd14213bd301fbea8478a479d737b0c23a8afb5a76904d9` |
| `accounting/seed-evict-after-service.json` | `8ab1260f78ee84cdea32c19c862f7789411d965ad269a1b6b2e71327159f0ff1` |
| `accounting/seed-evict-after-files.json` | `c74b20a360572da2cefa771c0579611a1da9d5a80dd3b04148cc51b37390d19e` |
| `accounting/seed-evict-check.json` | `e413e39765deee81ffc125c26d263ed3ea9134473597d317f245333b9bd46a90` |
| `accounting/initial-membership.json` | `29eaf8824dd9e094f4c185c00915bce05c2b40ac7bac3470e8d7d22434cf35c8` |
| `accounting/preflight-service.json` (post-eviction) | `f2d74883ebfd435fa2e08d9b832c6f0006621063ca916c49d3052e9128ab3da7` |
| `accounting/preflight-files.json` (post-eviction) | `3faf8ab0cf34d422bad1e220e03e56d4a0d3f2edff832f943fa07f1b5ee735df` |
| `accounting/preflight.txt` | `2b160ba465190dd832877e74a543a0dac6ddf9f71850d506b1a70e270869099f` |
| `accounting/membership.txt` | `e301a889f28a80ff48387ee0537263fddf79b438b1c28648544dc7126931ed44` |
| `accounting/stock-after.txt` | `c5043155d6dfe2b84a1d86d440362ddf2c5a6377e0393448fe69c8b163f94032` |
| `scope-serve.log` | `3b8bf3824a75524636f4038c586de0fc047509c67fc5f1d22b459cf5bd5a70e3` |
| `scope-teardown.log` | `d268a9fb80d9462056b4a9e7cc755917236aa9468c85b68e768c30dc30634d0f` |
| `pilot-exit.txt` | `2320dd78dee2dd9ddfd94333e88fd7270c7deb9f95ff973658410719404cd958` |
| `raw/pilot-console.log` | `e62b333bf379eae433fad16e3a83fdceebd6bed4171de1c3fc8523d2bcdf8343` |
| `raw/final-roster/stdout` (`[]`) | `37517e5f3dc66819f61f5a7bb8ace1921282415f10551d2defa5c3eb0985b570` |
| `kit/prepared/result.json` | `b8b07edd308f969afa6d057bb70636f29b2e06a6ecba15ae1007be7fad99b812` |
| `kit/prepared/freight-live-pins.json` | `7920696ca8465d9a76fd972f7c537eaba497afd58151658155ccedfcea2e1b41` |
| `kit/prepared/out/events.jsonl` | `7a607c2e4f2d078f9db201b1a37aec338227e7eb926a8874cd77030e578cdb76` |
| `kit/prepared/out/lifecycle.jsonl` | `23bb857de19cfc8e33e374966681cfb94a7577512771e0607de62bf88feffc2d` |
| `kit/prepared/out/host.jsonl` | `75c554ac285d897de2bdfa82a14e0dc7eceda03c4883cd40aafd07df0a8f05f3` |
| `kit/prepared/out/host-cuts.jsonl` | `06efd5fe598c61b0388a520f065b32740bc697ae9c0b7a222749be973bbfe21f` |
| `kit/sha256sums`, `kit/pilot.py`, `kit/scripts/zb-trace/stock/checkpoint.py` | `d8cba41f…`, `4559fa61…`, `1c23f6fb…` |

The spool also retains the 14 `pack-*.bin` manifests, the 60 checked points with their `memory-*.json` and `point-*.jsonl` files, `bindings.json`, `checkpoint-cache-paths.json` and `freight-roster.json`.

## 11. Closure and limits

- Teardown `--check` passed; TERM went to server `898814` only; the launcher logged `exit=0`. The unit is `inactive (dead)`, `Result=success`, its cgroup disappeared, no `x2-freight-*`, `f1-*` or `*freight*` unit is loaded, no experiment process remains. The scope directory stays as evidence.
- After the run the eight stock tasks are the same as before (PID, start ticks, command name). Four `firecracker` processes run, all in the stock unit.
- No code or executable file was created. The seed-evict command, the meter loop, the pilot exit wrapper and the analysis were inline commands. No permission was relaxed. No push. No delegation. Arm 3 was not started.
- Root use: the approved X2 forms, the approved seed-evict command, the CLI wrapper roster read, and one read-only size read of `home/deps` and `home/ublk` in the owned scope after the run.
