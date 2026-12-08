# Five-arm set: arm 3 `machinery` result

**Status: completed.** One native Freight Dispatch replay ran in mode `machinery` (kit version 5, cold seed) inside the X2 measurement setup. The tracing machinery ran around every tool, no syscall was recorded, and the VM `01a23412-3369-7180-95e5-3f3dd5b485d5` stayed live from first to last with no publication. The pilot completed 15 requests, dispatches and replies, and 61 wait start/end pairs. Both final oracles passed on that live VM. The approved teardown closed the scope. The stock scope did not change.

**Answer.** The machinery arm measures a covered mean service charge of 1,979.74 MiB over a 724.802 s session. Against arm 1 `resident` it costs 7.0 s more session time, 17.7 more CPU seconds and 22.1 MiB more charge, inside the spread of the cold arms. The wrapper adds 36.7 ms per call in the guest. The host-side machinery (15 bindings, 14 exports, 14 verifier runs, median 281 ms each) adds 0.65 s to the median request to first reply and 0.05 s to the median dispatch to first reply. Memory does not change with the machinery.

## 1. Run record

| Item | Value |
|---|---|
| Arm | 3 `machinery`: runner `--freight-live-trace direct-execute`, `FREIGHT_POLICY=resident`, `FREIGHT_REMOVE_CALL_DIR` unset (set by `pilot.py` from its `FIVE` table; the operator shell held no `FREIGHT_*` variable) |
| Run ID | `6101eaa357a9423190101ad7357301f939481ede043fca6e613d6dc4bb074307` |
| Worker spool | `/users/vvtrunov/f1-native-6101eaa357a9423190101ad7357301f939481ede043fca6e613d6dc4bb074307` |
| Scope | `/local/zb-study3-stock/f1-6101eaa357a9423190101ad7357301f939481ede043fca6e613d6dc4bb074307` |
| Unit | `x2-freight-6101eaa3….service`, cgroup `/system.slice/x2-freight-6101eaa3….service` |
| Kit version 5 | `sha256sums` `d8cba41f…819ef`, `pilot.py` `4559fa61…f75cec`, `checkpoint.py` `1c23f6fb…cdeabf`, `trace-wrap` `15ee17c6…18995` |
| Runner, `run-pilot.py`, `pair_cleanup.py` | `a1415717…`, `8baf871a…`, `e41425d9…` |
| Launcher, teardown, CLI wrapper, seed manifest, meter | `d645d682…`, `92ce1076…`, `e9e013d7…`, `7d725507…`, `bfda3029…` |
| Pilot command | approved X2 join form, `… /usr/bin/python3 -B "$KIT/pilot.py" "$KIT" "$SCOPE" "$RUN" machinery` |

Kit transferred, manifest passed on the worker, no `prepared/`, no `__pycache__`.

Timeline (UTC, worker clock):

| Time | Step |
|---|---|
| 00:03:15Z | Read-only preflight: cgroup v2, `sudo -n`, the same eight stock tasks, four `firecracker` processes all stock, no live unit, meter digest matched |
| 00:03:36Z | Launcher `--check` printed `CHECK-PASS` |
| 00:03:58Z | `systemd-run` (same properties as the earlier cold-seed runs) |
| 00:04:40Z | Launcher copied and verified 23 seed files; catalog seed-only |
| 00:05:07Z | `serving`. Server PID `905923`, start ticks `26652348`. Registry data bind `ro,relatime`. No default route. `stock-after: 8 tasks, 4 firecracker` |
| after `serving` | Membership: serve `905369/26648042`, server `905923/26652348`, registry `905896/26652243`, ublk `905979/26652916` in the unit cgroup; pool VMMs `906040`, `906041`; observer outside; `MainPID` = `serve.pid`; zero stock PIDs in the unit cgroup |
| 00:05:09–00:05:12Z | Seed-evict step (section 2) |
| 00:05:36Z | Pilot launched and joined the service cgroup |
| 00:06:34Z | `session_start`, monotonic `266635386946321` |
| 00:18:37Z | `session_end`, monotonic `267360188586843` |
| 00:19:11Z | Pilot exit `0`; meter loop ended after the pilot |
| 00:22:40–00:22:42Z | Teardown `--check` passed, then `closed: … stock set unchanged (8 tasks)` |

Pilot and VMM identity: pilot PID `907156`, start ticks `26657828`, cgroup `0::/system.slice/x2-freight-6101eaa3….service`. Source VM `01a23412-3369-7180-95e5-3f3dd5b485d5`. Socket attribution and `SO_PEERCRED` binding gave workload VMM PID `906040`, start ticks `26653191`, a service member. The cold first restore took 10 s. Membership witness at monotonic `266588819274826`: VMM and pilot in the unit cgroup, zero stock members, observer not a member. Whole series: 814 meter rows, zero meter failures, zero member rows with the stock cgroup, zero member rows outside the unit cgroup, zero workload-identity mismatches against the internal PSS sampler. The internal PSS sampler stayed inside the unit cgroup, as in X2.

## 2. Seed-evict step (before and after evidence)

Actor: the root observer outside the unit (`session-1837.scope`). Command at 00:05:10Z, 1,259.9 ms: for each of the 23 keys of the frozen manifest, open read-only, `os.fsync(fd)`, `os.posix_fadvise(fd, 0, 0, os.POSIX_FADV_DONTNEED)`, close. It changed no file content.

| Measure | Before | After |
|---|---:|---:|
| Unit `memory.current`, bytes | 3,106,652,160 | 102,412,288 |
| `memory.stat file`, bytes | 3,018,567,680 | 71,458,816 |
| `memory.stat anon`, bytes | 21,291,008 | 21,274,624 |
| `memory.stat kernel`, bytes | 66,703,360 | 9,588,736 |
| `memory.stat file_dirty`, bytes | 3,317,760 | 3,301,376 |
| Resident bytes in the 23 seed files (mincore) | 2,947,108,864 of 2,996,656,708 | 0 |
| File probe: selected seed files resident bytes | 57,344 (3 files) | 0 (3 files) |
| Members | bash, docker-registry, server, uvm-ublk-daemon, 2 firecracker | the same six |

Unit charge fell by 2,865.07 MiB. All 23 files show 0 resident bytes after the command. Both required conditions held. Member PSS after the eviction: 57,165,824 bytes together. The `file_dirty` remainder is not seed data: the 23 files are clean after `fsync`. Receipts: `accounting/seed-evict-{before,after}-{service,files}.json`, `accounting/seed-evict-command.json`, `accounting/seed-evict-check.json`.

## 3. Mode evidence (`machinery`)

- `result.json`: `arm: machinery`, `mode: direct-execute`, `policy: resident`, `freight_env: {"FREIGHT_POLICY": "resident"}`, `direct_staged_ns = 266603543836962`. `freight_experiment_configuration`: `freight_live_trace_mode: direct-execute`, `live_tracing_enabled: true`, `selection: optimistic_live` (the runner view; the resident policy is in the helper environment).
- Wrapper staged, not the kit tracer: `prepared/direct-staging.txt` holds the staged listing `drwx------ 0 0 .`, `-r-x------ 1 0 0 5205 strace`, `-r-------- 1 0 0 9004 verify.py`. 5,205 bytes is the size of the kit `trace-wrap` (`15ee17c6…`); the kit tracer is 2,699,824 bytes. The pilot compares the guest `sha256sum` of both staged files with the wrapper and verifier digests before the replay (`pilot.py:95–97`); a different file stops the pilot. `freight-live-pins.json` is absent, as in every direct mode.
- Wrapper startup measurement from the guest in `direct-staging.txt` (`wrapper-startup {json}`): wrapped median 38.082 ms (36.5 to 184.6 ms), bare `/bin/true` median 1.424 ms (1.25 to 11.46 ms), **cost 36.658 ms per call**, 40 exit codes 0. The guest preflight measured 37.102 / 1.188 ms (35.914 ms).
- Trace-bound events: 15, one per call (steps 4 to 20), each with call ID, nonce, boot id, VMM PID and start ticks, generation 1, rule `freight-optimistic-tool-v2`.
- Decisions: 14 `freight_trace_decision` events, all `status: trace_unknown`, `verifier_exit: 1`, `candidate: false`, `candidate_reason: unqualified_observation`, `observer_drained: true`, `residue_removed: true`. The verifier refused every call because the wrapper's `syscalls` file is empty; that is the expected result (decision D14). The lead's word "unqualified" is the `candidate_reason`; the status field reads `trace_unknown`. Call 12 has no decision: its first reply still ran at the boundary (`first_reply_running`), the same as in arm 1.
- Exports: 14 `freight-direct-*.json` decision files and 14 `freight-direct-*.syscalls` host copies, each 0 bytes (SHA-256 of the empty input `e3b0c442…`, `verifier_bound: false`). The export work that depends on trace size stayed zero.
- Classification time per decision (`classification_ns`): median 280.6 ms, 223.9 to 604.6 ms, sum 4,189 ms over 14 calls.
- Boundaries: 15, all `action=live`: 14 `reason=resident_policy` with `trace_status=trace_unknown`, one `reason=first_reply_running` (call 12) with `trace_status=not_acquired`. No other reason, no publication, no skip.
- Read-only audit: the only metered phases are 15 `trace-probe`, 15 `trace-before` and one `audit`, all `ok`. Zero events of these kinds: `published`, `source_exit`, `restore_*`, `pack_built`, `prefetch`, `freight_skip_*`, `freight_api_begin` / `freight_api_end`, `freight_call_dir_removed` / `freight_call_dir_remove_skipped`. `events.jsonl` has zero `checkpoint_start` and `restore_start`. Catalog before, after and at close: the seed record only.
- Same VM from first to last: `source_vm` = `final-sandbox-id` = `inspection_vm` = the one sandbox ID in `lifecycle.jsonl` = the VM of all 32 checked points (generation 1) = the single identity of the internal PSS sampler (727 rows, all `live`) = the VMM in all 725 in-session meter rows.
- Both oracles on the live VM: `freight_oracle_end` `ok`, `execution_ok`, `artifact_matches`, `sandbox_id` = the live VM; artifact `c9b3af97…f6363`; independent script hash `b043a495…be95` on the same VM; `pilot_exit=0`; `empty_after` true; the independent wrapper read an empty roster.
- No tool or lifecycle cancellation or timeout: 15 replies, none with `native_error`; 31 `freight_operation_end` events, all `ok`; no export or verifier timeout.

## 4. Receipt verification

| Check | Result |
|---|---|
| 15 replies | 15 `tool_request`, 15 `tool_dispatch`, 15 `tool_reply`; statuses `0` ×13, `1` (call 7), `-1` (call 12) |
| 61 waits | 61 `wait_start`, 61 `wait_end`; total wait 688.801 s; final wait 12.756 ms at rollout line 153 |
| Zero publications | 0 `published`; catalog unchanged |
| Same VM | one VM ID and one VMM identity in every receipt (section 3) |
| Trace-bound / exports / verifier exits | 15 / 14 / 14 × exit 1 |

Per call (request to first reply, dispatch to first reply, status, boundary, decision):

| Call | Step | s | s | Status | Boundary | Decision |
|---:|---:|---:|---:|---:|---|---|
| 1 | 4 | 1.501 | 0.419 | 0 | resident_policy | trace_unknown, verifier 1, 604.6 ms |
| 2 | 5 | 0.939 | 0.126 | 0 | resident_policy | trace_unknown, verifier 1, 311.4 ms |
| 3 | 6 | 0.939 | 0.109 | 0 | resident_policy | trace_unknown, verifier 1, 261.2 ms |
| 4 | 7 | 0.947 | 0.132 | 0 | resident_policy | trace_unknown, verifier 1, 286.7 ms |
| 5 | 8 | 0.965 | 0.124 | 0 | resident_policy | trace_unknown, verifier 1, 266.0 ms |
| 6 | 9 | 1.126 | 0.294 | 0 | resident_policy | trace_unknown, verifier 1, 232.9 ms |
| 7 | 11 | 1.193 | 0.167 | 1 | resident_policy | trace_unknown, verifier 1, 336.7 ms |
| 8 | 12 | 10.393 | 9.592 | 0 | resident_policy | trace_unknown, verifier 1, 303.6 ms |
| 9 | 13 | 1.019 | 0.159 | 0 | resident_policy | trace_unknown, verifier 1, 274.5 ms |
| 10 | 14 | 2.236 | 1.339 | 0 | resident_policy | trace_unknown, verifier 1, 298.4 ms |
| 11 | 16 | 4.243 | 3.327 | 0 | resident_policy | trace_unknown, verifier 1, 230.0 ms |
| 12 | 17 | 2.009 | 1.157 | -1 | first_reply_running | no decision |
| 13 | 18 | 3.564 | 2.706 | 0 | resident_policy | trace_unknown, verifier 1, 263.7 ms |
| 14 | 19 | 3.594 | 2.741 | 0 | resident_policy | trace_unknown, verifier 1, 295.7 ms |
| 15 | 20 | 1.575 | 0.720 | 0 | resident_policy | trace_unknown, verifier 1, 223.9 ms |

## 5. Reply parity and dispatch to first reply against arm 1

All 15 first statuses are equal to arm 1 and arm 2 (13 × `0`, call 7 `1`, call 12 `-1`). Eleven replies match both arms on both stream hashes (calls 1–10, 12). Calls 11, 13 and 14 differ on stderr; call 15 differs on stdout. The same four replies differ against every earlier arm. These observations do not establish equal work or a cause.

Dispatch to first reply per call, seconds (arm 3 / arm 1): 0.419 / 0.365, 0.126 / 0.122, 0.109 / 0.060, 0.132 / 0.150, 0.124 / 0.094, 0.294 / 0.325, 0.167 / 0.172, 9.592 / 9.073, 0.159 / 0.233, 1.339 / 1.565, 3.327 / 3.430, 1.157 / 1.156, 2.706 / 2.601, 2.741 / 2.682, 0.720 / 0.575. Medians 0.419 / 0.365 s. Request to first reply medians 1.501 / 0.851 s: the pre-dispatch phases (`trace-probe`, `trace-before`) add about 0.65 s per call. Over 15 calls this is about 9.8 s, against a session 7.0 s longer than arm 1; the difference falls inside the recorded waits.

First-reply guest values per step are in `accounting/session-summary.json` (`first_reply_guest_comparison`). Medians: arm 3 256.00 / 42.28 / 14.62 MiB (guest Linux use / workload / feed); arm 1 242.24 / 33.98 / 15.76.

## 6. Accounting

Method: the baseline method of `X2-memory-operator-plan.md` and `DERIVATION.md`; the split, role, pressure and CPU rules of `X2-service-charge-breakdown.md`. All steps ran as inline commands; no script file was created.

### 6.1 Like-for-like table

Host cells give covered mean MiB; covered GiB·s; coverage. Cold execute (`bc058315…`, full tracer with `ptrace`) is context.

| Measure | **Arm 3 machinery** | Arm 1 resident | Arm 2 stock-all | Cold execute (context) |
|---|---:|---:|---:|---:|
| Replay session, s | **724.802** | 717.830 | 765.198 | 775.039 |
| Median request to first reply, s | **1.501** | 0.851 | 4.040 | 4.318 |
| Median dispatch to first reply, s | **0.419** | 0.365 | 0.584 | 0.467 |
| Total wait, s | **688.801** | 688.801 | 688.813 | not in the arm record |
| Publications / skips | **0 / 0** | 0 / 0 | 14 / 0 | 6 / 6 |
| First-reply guest Linux use, MiB | **256.00** | 242.24 | 257.77 | 244.61 |
| First-reply workload charge, MiB | **42.28** | 33.98 | 46.10 | 37.56 |
| First-reply feed charge, MiB | **14.62** | 15.76 | 16.05 | 16.13 |
| Host service charge | **1,979.74; 1,400.042; 99.91%** | 1,957.69; 1,371.086; 99.91% | 1,933.76; 1,443.083; 99.87% | 1,909.03; 1,443.224; 99.88% |
| Workload VMM PSS | **280.03; 197.993; 99.89%** | 285.04; 199.583; 99.88% | 49.07; 35.176; 95.92% | 134.89; 98.003; 96.00% |
| Selected file residency | **714.80; 504.783; 99.77%** | 695.65; 487.212; 99.91% | 1,388.54; 995.629; 95.95% | 1,238.35; 926.446; 98.84% |
| First in-session service charge, bytes | **1,873,227,776** | 1,849,536,512 | 1,985,826,816 | 1,946,607,616 |
| First selected-file residency, bytes | **658,247,680** | 638,599,168 | 636,665,856 | 631,066,624 |
| Device `8:0` read / write, bytes | **106,254,336 / 5,017,600** | 110,546,944 / 4,562,944 | 125,526,016 / 11,554,816 | 138,006,528 / 8,007,680 |
| `8:0` read counter at first in-session sample, bytes | **725,278,720** | 706,625,536 | 672,022,528 | 627,052,544 |
| Logical differential snapshot bytes | **unavailable: no publication** | unavailable | 1,070,083,629 | 1,106,217,638 |
| Startup prefetch bytes read | **unavailable: no restore** | unavailable | 1,989,017,600 | 1,972,326,400 |
| Host CPU, `usage_usec` CPU seconds | **280.38** | 262.71 | 385.07 | 456.41 |
| Host CPU, `user_usec` / `system_usec` | **230.16 / 50.21** | 211.98 / 50.74 | 302.72 / 82.35 | 352.82 / 103.59 |
| Mean cores over the session | **0.387** | 0.366 | 0.503 | 0.589 |
| Memory stall, some / full, s | **0.000 / 0.000** | 0.000 / 0.000 | 0.000 / 0.000 | 0.000 / 0.000 |
| I/O stall, some / full, s | **0.099 / 0.099** | 0.077 / 0.076 | 0.352 / 0.351 | 0.260 / 0.259 |
| CPU stall, some / full, s | **0.490 / 0.490** | 0.359 / 0.359 | 0.178 / 0.178 | 0.394 / 0.394 |
| Median checkpoint / restore / release time | **unavailable: no such phase** | unavailable | 3,798.4 / 1,890.6 / 567.5 ms | n/a in the arm record |

Sources: `FIVE-ARM-resident-result.md`, `FIVE-ARM-stock-all-result.md`, `X2-cold-seed-execute-result.md`, `X2-service-charge-breakdown.md`.

Stall shares of the session: memory 0.000%; I/O 0.014%; CPU 0.068%.

### 6.2 Service charge split (`memory.stat`, covered mean MiB; coverage 99.91%)

| Series | Arm 3 machinery | Arm 1 resident | Arm 2 stock-all |
|---|---:|---:|---:|
| `memory.current` | 1,979.74 | 1,957.69 | 1,933.76 |
| `anon` | 263.90 | 255.33 | 138.62 |
| `file` | 1,684.02 | 1,670.22 | 1,749.34 |
| `kernel` | 30.86 | 31.15 | 44.90 |
| `memory.current − anon − file` | 31.83 | 32.14 | 45.80 |
| `anon + file + kernel` | 1,978.77 | 1,956.70 | 1,932.86 |
| Residual per sample, mean / largest bytes | 1,014,859 / 3,411,968 | 1,038,273 / 8,830,976 | 943,012 / 18,120,704 |
| `shmem` (inside file) | 0.01 | 0.01 | 0.00 |
| `file_mapped` (inside file) | 126.17 | 138.53 | 55.13 |
| `file_dirty` (inside file) | 0.18 | 0.18 | 0.67 |
| `inactive_file` / `active_file` | 1,165.55 / 518.43 | 1,151.59 / 518.60 | 1,701.58 / 47.72 |
| `slab_reclaimable` / `slab_unreclaimable` (inside kernel) | 13.97 / 7.99 | 14.18 / 7.99 | 31.41 / 7.58 |
| `kernel_stack`, `pagetables`, `sec_pagetables`, `sock`, `percpu`, `vmalloc` (inside kernel) | 1.44, 2.77, 1.16, 0.00, 0.36, 2.33 | 1.46, 2.82, 1.16, 0.00, 0.36, 2.33 | 1.54, 2.45, 0.26, 0.00, 0.39, 0.62 |
| `file` share of the charge | 85.1% | 85.3% | 90.5% |

The partition `anon + file + kernel` holds within a mean residual of 1.01 MB per sample (0.05%). Parts marked "inside" overlap their total.

### 6.3 Per-role PSS (covered mean MiB; presence = share of in-session meter rows with the role)

| Role | Arm 3 machinery | Presence | Arm 1 resident | Arm 2 stock-all |
|---|---:|---:|---:|---:|
| Provider server | **36.62** | 100% | 35.57 | 41.48 |
| docker-registry | **14.80** | 100% | 14.71 | 15.03 |
| uvm-ublk-daemon | **32.65** | 100% | 32.45 | 56.83 |
| Workload VMM | **280.03** (253.4 to 409.3) | 100% | 285.05 (100%) | 237.00 (21.7%) |
| Recorder VMM | **unavailable: no publication** | 0% | unavailable | 4.02 |
| Other firecracker (pool) | **2.03** | 100% | 2.05 | 1.34 |
| Replay runner | **12.10** | 100% | 11.94 | 11.89 |
| Pilot | **16.49** | 100% | 16.47 | 16.46 |
| Python helpers | **28.72** | 100% | 28.38 | 30.63 |
| Launcher bash | **1.24** | 100% | 1.22 | 1.25 |
| Other (aenv) | **12.77** (2.0 s covered) | 1.38% | unavailable: 2 rows | 12.83 |
| All members together | **424.89** | 100% | 427.86 | 229.26 |

PSS overlaps `anon` and `file_mapped`; it is a view of the processes, not a partition of the charge. The wrapper runs inside the guest and is not a host process; its cost is in the guest CPU time and in the reply latency, not in host PSS.

### 6.4 Session details

- Session window `[266635386946321, 267360188586843]`, 724.802 s. Service series 725 points; file series 724 points, 0 rows without complete file residency, 2 selected inode sets (3 seed files with 0 resident bytes until `checkpoint-cache-paths.json` appeared 1.4 s before `session_start`; then 22 files with 650,047,488 resident bytes read back by the cold first restore).
- Device `8:0` endpoints `[266635941207171, 266635965211524]` and `[267360098018030, 267360121315271]` (724.156 s). Counters: read 725,278,720 → 831,533,056; write 915,038,208 → 920,055,808. These are service-accounted counters, not physical media traffic.
- Meter: 814 rows in `accounting/cgroup.jsonl`, zero failures, `cgroup.stderr` empty.
- Guest points: 32 (staged-ready 1, pre-tool 15, first-reply 15, post-artifact-oracle 1), all generation 1, all ACK, nonce, role, boot and final-provider checks passed. Phase medians (guest / workload / feed MiB): pre-tool 206.04 / 16.07 / 14.62; staged-ready 279.84 / 34.80 / 19.40; post-artifact-oracle 210.05 / 19.36 / 14.55.
- `cpu.stat`: `nr_periods`, `nr_throttled`, `throttled_usec` are 0 because the unit has no CPU quota; they are not applicable.
- Snapshot machinery durations: this arm has no checkpoint, restore or release phase, so they are unavailable, not zero.

## 7. What the arm shows

1. The tracing machinery without `ptrace` costs time, not memory. Against arm 1: session +7.0 s, host CPU +17.7 CPU seconds, CPU stall +0.131 s, I/O stall +0.022 s, device `8:0` writes +0.45 MB. The service charge is 22.1 MiB higher and `anon` 8.6 MiB higher, inside the spread of the cold arms (1,909 to 1,980 MiB); the per-role PSS of every fixed role is equal within 1.1 MiB.
2. The guest-side cost: the wrapper adds 36.7 ms per call (37.1 ms in the preflight); 15 calls take about 0.55 s. The host-side machinery per call is the binding, the export of an empty file and the verifier refusal: median 281 ms, sum 4.2 s for 14 calls. The median request to first reply rises from 0.851 to 1.501 s; the median dispatch to first reply rises from 0.365 to 0.419 s.
3. Arm 3 minus arm 1 is the machinery cost of decision D2: about 7 s of session time and 18 CPU seconds per session in this run. Cold execute minus arm 3 is left for the set report.
4. Against arm 2 the arm has no snapshot machinery: 40.4 s shorter, 104.7 fewer CPU seconds, 674 MiB less selected file residency.

## 8. Residual differences from the original setup

- The `home/deps` and `home/ublk` copies stay charged inside the unit (204,438,076 bytes on disk). After the eviction the unit carried 71,458,816 bytes of `file` charge (90 to 253 MB in the other cold arms).
- The original setup dropped the seed before the service started. This run dropped it after `serving`, with the service processes and two pool VMMs running (PSS 57,165,824 bytes together after the eviction).
- The cold first restore read the seed back inside the unit before the session: 650,047,488 resident bytes in the 22 selected files at `session_start`, and a device `8:0` read counter of 725,278,720 bytes at the first in-session sample (155,189,248 in the warm control).
- The systemd unit, the F1C launcher and the stock read-only registry bind are the X2 forms. No historical reference exists for this arm: the earlier resident and stock runs had no tracing machinery.

## 9. What the arm does not show

- One run. No variance. The 7.0 s and 17.7 CPU-second differences against arm 1 are single observations.
- Equal work is not established: reply streams differ at calls 11, 13, 14 and 15 against arm 1 and every other arm.
- The wrapper cost is measured in the guest only by the `STARTUP` script; the per-call host machinery time is the `classification_ns` field plus the export, not a full breakdown of the two hooks.
- Device attribution does not show physical media traffic. Service charge, VMM PSS and file residency are separate series and must not be summed or subtracted.

## 10. Receipts

Worker spool `$HOME/f1-native-6101eaa357a9423190101ad7357301f939481ede043fca6e613d6dc4bb074307`. Full list `accounting/SHA256SUMS` (`6ba516bf9ec09c6d286fe131b3505251c85e5434a3f86e511b4a3d4c7f977a8c`), including the 28 `freight-direct-*` files. SHA-256:

| File | SHA-256 |
|---|---|
| `accounting/cgroup.jsonl` (814 rows) | `83499c45b13c32d0ad4dca05b8b41d50a7be8dd14283f23f7e44cc3dbd6fc178` |
| `accounting/session-summary.json` | `49ad8cfb7d12b0582ba74c2db820dca8286bf7da05c6cd1ad079d1594bee9c18` |
| `accounting/seed-evict-before-service.json` | `51ca3450a8dba7f0c62ded866e3fea911e4dd4086487295f53a68d6c979557a5` |
| `accounting/seed-evict-before-files.json` | `776cf813a3db2d28d1ce4526cc6b670d11c976b2812deb3fc5416c38aa26a871` |
| `accounting/seed-evict-command.json` | `1833ddcafd12e1f521916b2fd6e19580bc40242d4eb45be76cd6ef4aa5034e2a` |
| `accounting/seed-evict-after-service.json` | `5bcb7b8b685a3f845abaa49a880ad1c4866df4c38669c37a12827cc4676e64b3` |
| `accounting/seed-evict-after-files.json` | `6bb2fb8a7b6da1e84d13b3c82cec40081cc16904ee31bff33b8cb21efa136952` |
| `accounting/seed-evict-check.json` | `2dc81519f2011b73c0070bfba3c5893ee16102d79ad201cf52e492c380837ec9` |
| `accounting/initial-membership.json` | `ddd835d08495357b6ce0ec3ef7c87edfe777990809312bdf548fb751c2e83a6a` |
| `accounting/preflight-service.json` (post-eviction) | `2c044314870d2ed3222e621aae2301b3ce57df17716a72ce6237944d38215ff8` |
| `accounting/preflight-files.json` (post-eviction) | `e1903d8ee94f0b81eff83cfc894a5942891291e17057553544d64176196dcb95` |
| `accounting/preflight.txt` | `9309ce2d773ebe91f5e1babcd566c7f8be56bfaf9ff4edf146ce2d0668f1bd31` |
| `accounting/membership.txt` | `e72b0b2401137937ca5f55254cf6d1e0b3f982e01bdc5ba9413f47fedbce585a` |
| `accounting/stock-after.txt` | `c5043155d6dfe2b84a1d86d440362ddf2c5a6377e0393448fe69c8b163f94032` |
| `scope-serve.log` | `d2b934bd366a4170c08acec9ec6722a2ba7d29192106934cda76f2550bdc724c` |
| `scope-teardown.log` | `50fa7509416c652c59eafd6ba6f62947f0829bf6fe7f44540cd0c3cb3053bcc2` |
| `pilot-exit.txt` | `2320dd78dee2dd9ddfd94333e88fd7270c7deb9f95ff973658410719404cd958` |
| `raw/pilot-console.log` | `4392dfe3a9135c8c261174eec4e497f2c39dd768a359c62a015deae5b21c06da` |
| `raw/final-roster/stdout` (`[]`) | `37517e5f3dc66819f61f5a7bb8ace1921282415f10551d2defa5c3eb0985b570` |
| `kit/prepared/result.json` | `1de23bfcc3ef31037b0086c2926d5618665f927765b1a3f82b38520968236525` |
| `kit/prepared/direct-staging.txt` (listing + startup measurement) | `e119efdd55081f8c52d573c24df3e3a44b239227286db627570e0873e144801c` |
| `kit/prepared/out/events.jsonl` | `799d3371c7f6a9f8b0057c5aec09e01afee89f3d9b88204ad69a01d16b625d06` |
| `kit/prepared/out/lifecycle.jsonl` | `4c7fdc94d1c84a687b9b576713a63047b0edff13fbff8fac89aafb81cfb0096f` |
| `kit/prepared/out/host.jsonl` | `2b7515c949d250e475e9f5e2a076b236965159a734cd1e67dc7d2ddee0d34a95` |
| `kit/prepared/out/host-cuts.jsonl` | `0409bf82f2cb8301cdcab83f0697eb260beda30c1d1c3458aff2ceebb44ce5a5` |
| `kit/sha256sums`, `kit/pilot.py`, `kit/trace-wrap`, `kit/scripts/zb-trace/stock/checkpoint.py` | `d8cba41f…`, `4559fa61…`, `15ee17c6…`, `1c23f6fb…` |

The spool also retains the 14 decision files and 14 empty `syscalls` exports, the 32 checked points with their `memory-*.json` and `point-*.jsonl` files, `bindings.json`, `checkpoint-cache-paths.json` and `freight-roster.json`.

## 11. Closure and limits

- Teardown `--check` passed; TERM went to server `905923` only; the launcher logged `exit=0`. The unit is `inactive (dead)`, `Result=success`, its cgroup disappeared, no `x2-freight-*`, `f1-*` or `*freight*` unit is loaded, no experiment process remains. The scope directory stays as evidence.
- After the run the eight stock tasks are the same as before (PID, start ticks, command name). Four `firecracker` processes run, all in the stock unit.
- No code or executable file was created. The seed-evict command, the meter loop, the pilot exit wrapper and the analysis were inline commands. No permission was relaxed. No push. No delegation. Arm 4 was not started.
- Root use: the approved X2 forms, the approved seed-evict command, the CLI wrapper roster read, and one read-only size read of `home/deps` and `home/ublk` in the owned scope after the run.
