# Five-arm set: arm 1 `resident` result

**Status: completed.** One native Freight Dispatch replay ran in mode `resident` (kit version 5, cold seed) inside the X2 measurement setup. The pilot completed 15 requests, dispatches and replies, and 61 wait start/end pairs. The VM `01a233ea-07a5-7271-a0d1-a7a4b313020b` stayed live from first to last. There was no publication, no checkpoint, no restore, no release and no non-GET provider call. Both oracles passed on that live VM. The approved teardown closed the scope. The stock scope did not change.

**Answer.** The cold resident arm measures a covered mean service charge of 1,957.69 MiB, of which 1,670.22 MiB is file cache. The session took 717.830 s with a median request to first reply of 0.851 s. The cold `off` arm (14 publications) measured 1,945.16 MiB and 763.704 s in the same setup; the historical resident reference measured 1,862.58 MiB and 717.401 s in its own setup. Resident replay matches the historical resident reference on time, file residency (695.65 against 697.47 MiB) and workload VMM PSS (285.04 against 272.72 MiB). It uses 130 CPU seconds less than the cold `off` arm and writes 4.56 MB to device `8:0` against 10.29 MB.

## 1. Run record

| Item | Value |
|---|---|
| Arm | 1 `resident`: runner `--freight-live-trace off`, `FREIGHT_POLICY=resident`, `FREIGHT_REMOVE_CALL_DIR` unset (set by `pilot.py` from its `FIVE` table; the operator shell held no `FREIGHT_*` variable) |
| Run ID | `e685a5084c1ec574ed67d0fb831d7f98eea8d7a3be3922fd972709abf864cc9f` |
| Worker spool | `/users/vvtrunov/f1-native-e685a5084c1ec574ed67d0fb831d7f98eea8d7a3be3922fd972709abf864cc9f` |
| Scope | `/local/zb-study3-stock/f1-e685a5084c1ec574ed67d0fb831d7f98eea8d7a3be3922fd972709abf864cc9f` |
| Unit | `x2-freight-e685a508….service`, cgroup `/system.slice/x2-freight-e685a508….service` |
| Kit version 5 | `sha256sums` `d8cba41f…819ef`, `pilot.py` `4559fa61…f75cec`, `checkpoint.py` `1c23f6fb…cdeabf`, `trace-wrap` `15ee17c6…18995` |
| Runner, `run-pilot.py`, `pair_cleanup.py` | `a1415717…`, `8baf871a…`, `e41425d9…` |
| Launcher, teardown, CLI wrapper, seed manifest, meter | `d645d682…`, `92ce1076…`, `e9e013d7…`, `7d725507…`, `bfda3029…` |
| Pilot command | approved X2 join form, `… /usr/bin/python3 -B "$KIT/pilot.py" "$KIT" "$SCOPE" "$RUN" resident` |

Preflight of this step: the guest preflight (`FIVE-ARM-preflight-result.md`) passed before this arm started. Kit transferred, manifest passed on the worker, no `prepared/`, no `__pycache__`.

Timeline (UTC, worker clock):

| Time | Step |
|---|---|
| 23:19:21Z | Read-only preflight: cgroup v2, `sudo -n`, the same eight stock tasks, four `firecracker` processes all stock, no live unit, meter digest matched |
| 23:19:42Z | Launcher `--check` printed `CHECK-PASS` |
| 23:20:04Z | `systemd-run` (same properties as the cold-seed runs) |
| 23:20:46Z | Launcher copied and verified 23 seed files; catalog seed-only |
| 23:21:13Z | `serving`. Server PID `892661`, start ticks `26388935`. Registry data bind `ro,relatime`. No default route. `stock-after: 8 tasks, 4 firecracker` |
| after `serving` | Membership: serve `892083/26384640`, server `892661/26388935`, registry `892633/26388829`, ublk `892717/26389476` in the unit cgroup; pool VMMs `892773`, `892774`; observer outside; `MainPID` = `serve.pid`; zero stock PIDs in the unit cgroup |
| 23:21:15–23:21:18Z | Seed-evict step (section 2) |
| 23:21:44Z | Pilot launched and joined the service cgroup |
| 23:22:40Z | `session_start`, monotonic `264002190753775` |
| 23:34:17Z | `session_end`, monotonic `264720020865246` |
| 23:35:10Z | Pilot exit `0`; meter loop ended after the pilot |
| 23:35:57–23:35:59Z | Teardown `--check` passed, then `closed: … stock set unchanged (8 tasks)` |

Pilot and VMM identity: pilot PID `893928`, start ticks `26394579`, cgroup `0::/system.slice/x2-freight-e685a508….service`. Source VM `01a233ea-07a5-7271-a0d1-a7a4b313020b`. Socket attribution and `SO_PEERCRED` binding gave workload VMM PID `892773`, start ticks `26389746`, a service member. The cold first restore took 10 s. Membership witness at monotonic `263956289479588`: VMM and pilot in the unit cgroup, zero stock members, observer not a member. Whole series: 806 meter rows, zero meter failures, zero member rows with the stock cgroup, zero member rows outside the unit cgroup. The VMM identity `892773/26389746` is present in all 718 in-session rows. The internal PSS sampler stayed inside the unit cgroup, as in X2.

## 2. Seed-evict step (before and after evidence)

Actor: the root observer outside the unit (`session-1796.scope`). Command at 23:21:16Z, 1,174.9 ms: for each of the 23 keys of the frozen manifest, open read-only, `os.fsync(fd)`, `os.posix_fadvise(fd, 0, 0, os.POSIX_FADV_DONTNEED)`, close. It changed no file content.

| Measure | Before | After |
|---|---:|---:|
| Unit `memory.current`, bytes | 3,120,304,128 | 121,126,912 |
| `memory.stat file`, bytes | 3,032,018,944 | 89,833,472 |
| `memory.stat anon`, bytes | 21,315,584 | 21,299,200 |
| `memory.stat kernel`, bytes | 66,969,600 | 9,994,240 |
| Resident bytes in the 23 seed files (mincore) | 2,942,185,472 of 2,996,656,708 | 0 |
| File probe: selected seed files resident bytes | 57,344 (3 files) | 0 (3 files) |
| Members | bash, docker-registry, server, uvm-ublk-daemon, 2 firecracker | the same six |

Unit charge fell by 2,860.24 MiB. All 23 files show 0 resident bytes after the command. Both required conditions held. Member PSS after the eviction: 56,464,384 bytes together. The before value is lower than in the three earlier cold arms (3.12 GB against 3.22 to 3.31 GB): about 54 MB of the copied seed pages were already not resident when the step ran. Receipts: `accounting/seed-evict-{before,after}-{service,files}.json`, `accounting/seed-evict-command.json`, `accounting/seed-evict-check.json`.

## 3. Mode evidence (`resident`)

- `result.json`: `arm: resident`, `mode: off`, `policy: resident`, `freight_env: {"FREIGHT_POLICY": "resident"}`. `freight_experiment_configuration`: `freight_live_trace_mode: off`, `live_tracing_enabled: false`, `selection: stock`.
- No tracer staged: `prepared/freight-live-pins.json` present; `prepared/direct-staging.txt` and `direct_staged_ns` absent; zero `freight-direct-*` and `freight-trace-*` files in `prepared/out` (138 entries); zero `freight_trace_*` events.
- 15 `freight_boundary` events, all `action=live`, `trace_status=off`: 14 `reason=resident_policy` and one `reason=first_reply_running` (call 12, the first reply still ran; it completed later). No other reason.
- Read-only audit: the only metered phases are 15 `trace-probe` and one `audit`, all `ok`. Zero events of these kinds: `published`, `source_exit`, `restore_created`, `restore_ready`, `pack_built`, `prefetch`, `pack_composition`, `freight_restore_audited`, `freight_skip_*`, `freight_api_begin` / `freight_api_end` (no non-GET provider call). `events.jsonl` has 15 `checkpoint_consider_begin` / `end` and zero `checkpoint_start`, `restore_start`. Catalog before, after and at close: the seed record only.
- Same VM from first to last: `source_vm` = `final-sandbox-id` = `inspection_vm` = the one sandbox ID in `lifecycle.jsonl` = the VM of all 32 checked points (generation 1) = the single identity of the internal PSS sampler (720 rows, all `live`, zero `exited`) = the VMM in all 718 in-session meter rows.
- Both oracles on the live VM: `freight_oracle_end` `ok`, `execution_ok`, `artifact_matches`, `sandbox_id` = the live VM; artifact `c9b3af97…f6363`; independent script hash `b043a495…be95` run on the same VM; `pilot_exit=0`. The owned cleanup deleted that VM; `empty_after` true; the independent wrapper read an empty roster.
- No tool or lifecycle cancellation or timeout: 15 replies, none with `native_error`; 16 `freight_operation_end` events, all `ok`.

## 4. Receipt verification (as required for a resident arm)

| Check | Result |
|---|---|
| 15 replies | 15 `tool_request`, 15 `tool_dispatch`, 15 `tool_reply`; statuses `0` ×13, `1` (call 7), `-1` (call 12) |
| 61 waits | 61 `wait_start`, 61 `wait_end`; total wait 688.801 s; final wait 12.281 ms at rollout line 153 |
| Zero publications | 0 `published`; catalog unchanged |
| Same VM | one VM ID and one VMM identity in every receipt (section 3) |

Per call (request to first reply, dispatch to first reply, status, boundary reason):

| Call | Step | s | s | Status | Boundary |
|---:|---:|---:|---:|---:|---|
| 1 | 4 | 0.851 | 0.365 | 0 | resident_policy |
| 2 | 5 | 0.565 | 0.122 | 0 | resident_policy |
| 3 | 6 | 0.499 | 0.060 | 0 | resident_policy |
| 4 | 7 | 0.590 | 0.150 | 0 | resident_policy |
| 5 | 8 | 0.543 | 0.094 | 0 | resident_policy |
| 6 | 9 | 0.809 | 0.325 | 0 | resident_policy |
| 7 | 11 | 0.610 | 0.172 | 1 | resident_policy |
| 8 | 12 | 9.507 | 9.073 | 0 | resident_policy |
| 9 | 13 | 0.675 | 0.233 | 0 | resident_policy |
| 10 | 14 | 1.998 | 1.565 | 0 | resident_policy |
| 11 | 16 | 3.869 | 3.430 | 0 | resident_policy |
| 12 | 17 | 1.589 | 1.156 | -1 | first_reply_running |
| 13 | 18 | 3.040 | 2.601 | 0 | resident_policy |
| 14 | 19 | 3.113 | 2.682 | 0 | resident_policy |
| 15 | 20 | 1.013 | 0.575 | 0 | resident_policy |

Reply parity against the cold `off` arm: all 15 first statuses equal; 11 replies match on both stream hashes (calls 1–10, 12); calls 11, 13 and 14 differ on stderr and call 15 on stdout. Against the cold traced arms the same four replies differ, and call 8 first returned `0` here and `-1` there. These four differences occur in every arm-to-arm comparison so far. They do not establish equal work or a cause.

## 5. Accounting

Method: the baseline method of `X2-memory-operator-plan.md` and `DERIVATION.md`; the split, role, pressure and CPU rules of `X2-service-charge-breakdown.md`. All steps ran as inline commands; no script file was created.

### 5.1 Like-for-like table

Host cells give covered mean MiB; covered GiB·s; coverage. Cold shadow and cold execute are context.

| Measure | **Arm 1 resident (cold)** | Cold off `aa78f836…` | Cold shadow | Cold execute | Historical resident reference |
|---|---:|---:|---:|---:|---:|
| Replay session, s | **717.830** | 763.704 | 789.513 | 775.039 | 717.401 |
| Median request to first reply, s | **0.851** | 3.830 | 6.666 | 4.318 | 0.806 |
| Median dispatch to first reply, s | **0.365** | 0.325 | 0.441 | 0.467 | 0.330 |
| Total wait, s | **688.801** | not in the arm record | not in the arm record | not in the arm record | 688.512 |
| Publications / skips | **0 / 0** | 14 / 0 | 13 / 0 | 6 / 6 | 0 / 0 |
| First-reply guest Linux use, MiB | **242.24** | 248.00 | 234.23 | 244.61 | 224.53 |
| First-reply workload charge, MiB | **33.98** | 33.20 | 40.36 | 37.56 | 20.59 |
| First-reply feed charge, MiB | **15.76** | 15.63 | 18.21 | 16.13 | 15.46 |
| Host service charge | **1,957.69; 1,371.086; 99.91%** | 1,945.16; 1,449.706; 99.93% | 2,033.82; 1,565.362; 99.83% | 1,909.03; 1,443.224; 99.88% | 1,862.58; 1,302.595; 99.82% |
| Workload VMM PSS | **285.04; 199.583; 99.88%** | 47.12; 33.456; 95.20% | 65.58; 48.611; 96.14% | 134.89; 98.003; 96.00% | 272.72; 190.689; 99.80% |
| Selected file residency | **695.65; 487.212; 99.91%** | 1,422.26; 1,017.153; 95.89% | 1,535.73; 1,146.183; 96.80% | 1,238.35; 926.446; 98.84% | 697.47; 487.093; 99.68% |
| First in-session service charge, bytes | **1,849,536,512** | 1,997,656,064 | 1,908,445,184 | 1,946,607,616 | 1,772,404,736 |
| First selected-file residency, bytes | **638,599,168** | 647,659,520 | 636,166,144 | 631,066,624 | 647,086,080 |
| Device `8:0` read / write, bytes | **110,546,944 / 4,562,944** | 111,853,568 / 10,293,248 | 130,748,416 / 10,989,568 | 138,006,528 / 8,007,680 | 104,267,776 / 3,674,112 |
| `8:0` read counter at the first in-session sample, bytes | **706,625,536** | 661,151,744 | 702,566,400 | 627,052,544 | not in the reference record |
| Logical differential snapshot bytes | **unavailable: no publication** | 1,135,820,334 | 1,430,129,085 | 1,106,217,638 | 0; no publication |
| Startup prefetch bytes read | **unavailable: no restore** | 2,086,424,576 | 2,053,038,080 | 1,972,326,400 | not in the reference record |
| Host CPU, `usage_usec` CPU seconds | **262.71** | 392.16 | 490.51 | 456.41 | not in the reference record |
| Host CPU, `user_usec` / `system_usec` | **211.98 / 50.74** | 305.92 / 86.24 | 376.65 / 113.86 | 352.82 / 103.59 | not in the reference record |
| Mean cores over the session | **0.366** | 0.513 | 0.621 | 0.589 | not in the reference record |
| Memory stall, some / full, s | **0.000 / 0.000** | 0.000 / 0.000 | 0.005 / 0.005 | 0.000 / 0.000 | not in the reference record |
| I/O stall, some / full, s | **0.077 / 0.076** | 0.352 / 0.351 | 0.486 / 0.485 | 0.260 / 0.259 | not in the reference record |
| CPU stall, some / full, s | **0.359 / 0.359** | 0.159 / 0.159 | 0.282 / 0.282 | 0.394 / 0.394 | not in the reference record |
| Median checkpoint / restore / release time | **unavailable: no such phase** | n/a in the arm record | n/a in the arm record | n/a in the arm record | no publication |

Sources: `X2-cold-seed-off-result.md`, `X2-cold-seed-shadow-result.md`, `X2-cold-seed-execute-result.md`, `X2-service-charge-breakdown.md`, `/tmp/opencode/team.lQMPNH/tester-to-lead-resident-native-v2-final-audit.txt:9–19,29–31`.

Stall shares of the session: memory 0.000%; I/O 0.011%; CPU 0.050%.

### 5.2 Service charge split (`memory.stat`, covered mean MiB; same rows as the charge, coverage 99.91%)

| Series | Arm 1 resident | Cold off | Cold shadow | Cold execute |
|---|---:|---:|---:|---:|
| `memory.current` | 1,957.69 | 1,945.16 | 2,033.82 | 1,909.03 |
| `anon` | **255.33** | 136.8 | 147.4 | 175.3 |
| `file` | **1,670.22** | 1,761.8 | 1,838.7 | 1,690.2 |
| `shmem` (inside file) | 0.01 | 0.00 | 0.00 | 0.00 |
| `kernel` | **31.15** | 45.7 | 46.8 | 42.6 |
| `memory.current − anon − file` | 32.14 | 46.5 | 47.7 | 43.6 |
| `anon + file + kernel` | 1,956.70 | 1,944.4 | 2,032.9 | 1,908.1 |
| Residual per sample, mean / largest bytes | 1,038,273 / 8,830,976 | 814,568 / 7,929,856 | 958,422 / 8,548,352 | 1,006,654 / 4,964,352 |
| `file_mapped` (inside file) | 138.53 | 53.2 | 60.6 | 91.5 |
| `file_dirty` (inside file) | 0.18 | 0.6 | 1.1 | 1.1 |
| `inactive_file` / `active_file` | 1,151.59 / 518.60 | 1,714.3 / 47.5 | 1,766.8 / 71.8 | 1,581.4 / 108.8 |
| `slab_reclaimable` / `slab_unreclaimable` (inside kernel) | 14.18 / 7.99 | 32.5 / 7.5 | 33.1 / 7.6 | 27.4 / 7.9 |
| `kernel_stack`, `pagetables`, `sec_pagetables`, `sock`, `percpu`, `vmalloc` (inside kernel) | 1.46, 2.82, 1.16, 0.00, 0.36, 2.33 | 1.5, 2.3, 0.3, 0.0, 0.4, 0.6 | 1.5, 2.4, 0.3, 0.0, 0.4, 0.8 | 1.6, 2.5, 0.7, 0.0, 0.4, 1.4 |
| `file` share of the charge | **85.3%** | 90.6% | 90.4% | 88.5% |

The partition `anon + file + kernel` holds within a mean residual of 1.04 MB per sample (0.05%). Parts marked "inside" overlap their total and are not added.

### 5.3 Per-role PSS (covered mean MiB; presence = share of in-session meter rows with the role)

| Role | Arm 1 resident | Presence | Cold off | Cold shadow | Cold execute |
|---|---:|---:|---:|---:|---:|
| Provider server | **35.57** | 100% | 41.62 | 40.93 | 40.54 |
| docker-registry | **14.71** | 100% | 14.89 | 14.66 | 14.75 |
| uvm-ublk-daemon | **32.45** | 100% | 55.95 | 56.50 | 51.33 |
| Workload VMM | **285.05** (267.3 to 345.8) | 100% | 228.42 (21.5% present) | 238.05 (27.8%) | 224.12 (59.2%) |
| Recorder VMM | **unavailable: no publication** | 0% | 4.27 | 4.31 | 2.09 |
| Other firecracker (pool) | **2.05** | 100% | 1.37 | 1.39 | 1.37 |
| Replay runner | **11.94** | 100% | 11.78 | 11.75 | 11.97 |
| Pilot | **16.47** | 100% | 16.14 | 16.13 | 16.04 |
| Python helpers | **28.38** | 100% | 30.48 | 31.25 | 30.64 |
| Launcher bash | **1.22** | 100% | 1.26 | 1.22 | 1.23 |
| Other (aenv) | **unavailable: 2 rows (0.28%)** | 0.28% | 12.72 (1.7%) | 12.87 (3.0%) | 12.80 (2.6%) |
| All members together | **427.86** | 100% | 225.97 | 243.88 | 302.54 |

PSS overlaps `anon` and `file_mapped`; it is a view of the processes, not a partition of the charge. The `aenv` CLI process appeared in 2 rows only, so no covered mean exists for it.

### 5.4 Session details

- Session window `[264002190753775, 264720020865246]`, 717.830 s. Service series 718 points; file series 718 points, 0 rows without complete file residency, 2 selected inode sets (3 seed files with 0 resident bytes until `checkpoint-cache-paths.json` appeared 3.7 s before `session_start`; then 22 files with 631,193,600 resident bytes read back by the cold first restore).
- Device `8:0` endpoints `[264002432963303, 264002457138061]` and `[264719600506921, 264719624565686]` (717.167 s). Counters: read 706,625,536 → 817,172,480; write 895,639,552 → 900,202,496. These are service-accounted counters, not physical media traffic.
- Meter: 806 rows in `accounting/cgroup.jsonl`, zero failures, `cgroup.stderr` empty.
- Guest points: 32 (staged-ready 1, pre-tool 15, first-reply 15, post-artifact-oracle 1), all generation 1, all ACK, nonce, role, boot and final-provider checks passed. Phase medians (guest / workload / feed MiB): pre-tool 197.69 / 9.78 / 15.02; staged-ready 247.29 / 33.57 / 19.41; post-artifact-oracle 210.16 / 19.29 / 14.41. The per-step first-reply table against the cold arms is in `accounting/session-summary.json` (`first_reply_guest_comparison`).
- `cpu.stat`: `nr_periods`, `nr_throttled`, `throttled_usec` are 0 because the unit has no CPU quota; they are not applicable.
- Snapshot machinery durations: the resident arm has no checkpoint, restore or release phase, so median checkpoint, restore and release times are unavailable, not zero.

## 6. What the arm shows

1. Resident replay in the cold X2 setup reproduces the historical resident reference where the setup does not differ: session length 717.830 against 717.401 s, selected file residency 695.65 against 697.47 MiB, first file residency 638,599,168 against 647,086,080 bytes, device `8:0` writes 4.56 against 3.67 MB.
2. Against the cold `off` arm in the same setup, resident replay is 45.9 s shorter, uses 129.5 fewer CPU seconds, 0.275 s less I/O stall, writes 5.7 MB less to `8:0`, and keeps 726.6 MiB less selected file residency (no published snapshots). The service charge is 12.5 MiB higher, inside run-to-run spread: the resident VM holds 285 MiB PSS all session against 47 MiB baseline-method mean, and its `anon` is 255 against 137 MiB.
3. The ublk daemon PSS is 32.45 MiB here against 51 to 58 MiB in every arm with checkpoints and restores.
4. The resident charge is 95.11 MiB (5.1%) above the historical resident reference; the split of the gap is the same as for the other cold arms (section 7).

## 7. Residual differences from the original setup

- The `home/deps` and `home/ublk` copies stay charged inside the unit (204,438,076 bytes on disk). After the eviction the unit carried 89,833,472 bytes of `file` charge (142 to 221 MB in the earlier cold arms).
- The original setup dropped the seed before the service started. This run dropped it after `serving`, with the service processes and two pool VMMs running (PSS 56,464,384 bytes together after the eviction).
- The cold first restore read the seed back inside the unit before the session: 631,193,600 resident bytes in the 22 selected files at `session_start`, and a device `8:0` read counter of 706,625,536 bytes at the first in-session sample (155,189,248 in the warm control).
- The systemd unit, the F1C launcher and the stock read-only registry bind are the X2 forms. The runner is the frozen X2 runner with the resident policy of the checkpoint helper (decision D3); the historical reference used its own runner and kit.

## 8. What the arm does not show

- One run. No variance, no repeat. The 95.11 MiB gap to the reference is one observation.
- Equal work is not established: reply streams differ at calls 11, 13, 14 and 15 against every other arm; call 8 first returned `0` here and `-1` in the traced arms.
- The reference column comes from a different setup and runner. Matched arms of the set are arms 2 to 5.
- Device attribution does not show physical media traffic. Service charge, VMM PSS and file residency are separate series and must not be summed or subtracted.

## 9. Receipts

Worker spool `$HOME/f1-native-e685a5084c1ec574ed67d0fb831d7f98eea8d7a3be3922fd972709abf864cc9f`. Full list `accounting/SHA256SUMS` (`2920b73d8082fe75be6860a52ae5553db734f31a57e6bdd513e527f0e9e69796`). SHA-256:

| File | SHA-256 |
|---|---|
| `accounting/cgroup.jsonl` (806 rows) | `a6f227e2a814ebe003038ab8b45c5e7e1a490527e8edb83b56d5fac9d462efc1` |
| `accounting/session-summary.json` | `72e4977d898f047ad492f3854def38d7d39ee16c3f886344c9396c378907e5b5` |
| `accounting/seed-evict-before-service.json` | `7ad61f026f86d612…` |
| `accounting/seed-evict-before-files.json` | `5745c4520a9c6e39…` |
| `accounting/seed-evict-command.json` | `ad961afba135403b…` |
| `accounting/seed-evict-after-service.json` | `13eb6582a562c047…` |
| `accounting/seed-evict-after-files.json` | `eae013b15c7d69cf…` |
| `accounting/seed-evict-check.json` | `2bcd6b5c3b3b9cba…` |
| `accounting/initial-membership.json` | `79dae6c3a1a44d11…` |
| `accounting/preflight-service.json` (post-eviction) | `068b61491f8653d8…` |
| `accounting/preflight-files.json` (post-eviction) | `c1e426143f56f969…` |
| `accounting/preflight.txt` | `55a23a878538ba83…` |
| `accounting/membership.txt` | `11c71d4f78cf7bc6…` |
| `accounting/stock-after.txt` | `c5043155d6dfe2b8…` |
| `scope-serve.log` | `de20f3ecb6b8917c32e313084844caef8b7ca341ab82a06cb115657c3e8cf280` |
| `scope-teardown.log` | `3df7b5851ea31a1bc558bf3daa45552aff6d37ca22e393ec1b46423184443fe1` |
| `pilot-exit.txt` | `2320dd78dee2dd9d…` |
| `raw/pilot-console.log` | `00bee89528826960…` |
| `raw/final-roster/stdout` (`[]`) | `37517e5f3dc66819…` |
| `kit/prepared/result.json` | `3b9ada5108e15b3a6584d0578fb473e7c8cbd9786eb1eefb2202c5e9026dc7f7` |
| `kit/prepared/freight-live-pins.json` | `7920696ca8465d9a…` |
| `kit/prepared/out/events.jsonl` | `4b3c1e6453047047cce11e61318268eae314a91da821a1f3b3ad4b78119baf35` |
| `kit/prepared/out/lifecycle.jsonl` | `1202365422d7aaec6a4fb40e74769a9e06772ffdd725aab7d3d77f3e0b4143b8` |
| `kit/prepared/out/host.jsonl` | `1beb418b9b31e0cc…` |
| `kit/prepared/out/host-cuts.jsonl` | `d71e10746690977e…` |
| `kit/sha256sums`, `kit/pilot.py`, `kit/scripts/zb-trace/stock/checkpoint.py` | `d8cba41f…`, `4559fa61…`, `1c23f6fb…` |

Full digests of every listed file are in `accounting/SHA256SUMS`. The spool also retains the 32 checked points with their `memory-*.json` and `point-*.jsonl` files, `bindings.json`, `checkpoint-cache-paths.json`, `freight-roster.json` and the accounting text records.

## 10. Closure and limits

- Teardown `--check` passed; TERM went to server `892661` only; the launcher logged `exit=0`. The unit is `inactive (dead)`, `Result=success`, its cgroup disappeared, no `x2-freight-*`, `f1-*` or `*freight*` unit is loaded, no experiment process remains. The scope directory stays as evidence.
- After the run the eight stock tasks are the same as before (PID, start ticks, command name). Four `firecracker` processes run, all in the stock unit.
- No code or executable file was created. The seed-evict command, the meter loop, the pilot exit wrapper and the analysis were inline commands. No permission was relaxed. No push. No delegation. Arm 2 was not started.
- Root use: the approved X2 forms, the approved seed-evict command, the CLI wrapper roster read, and one read-only size read of `home/deps` and `home/ublk` in the owned scope after the run.
