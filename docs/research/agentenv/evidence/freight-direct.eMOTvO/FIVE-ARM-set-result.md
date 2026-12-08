# Five-arm set: result

**Status: completed.** Five native Freight Dispatch replays ran in the approved order (`resident`, `stock-all`, `machinery`, `direct-execute`, `direct-execute-clean`), each in a fresh `x2-freight-<run>.service` with a fresh scope and seed copy, kit version 5, cold seed, with the inline seed-evict step before the replay. All five pilots exited `0` after 15 requests, dispatches and replies, and 61 wait start/end pairs. Both oracles passed in each arm. The approved teardown closed each scope, and the stock scope did not change. No stop condition occurred. One finding is open for the lead: in arm 5 the kit did not delete the guest call directories of calls 8 and 12 (D4, second sentence; section 4).

**Answer.** The 61 waits are the same in all arms (688.8 to 690.5 s, 88 to 96% of each session). The arms differ only in the remaining 29 to 91 s, in host CPU and in how the host charge is split.

- Snapshot machinery without a tracer (arm 2 against arm 1): +47.4 s, +122.4 CPU seconds.
- Wrapper tracer without snapshot machinery (arm 3 against arm 1): +7.0 s, +17.7 CPU seconds.
- Direct tracer with the conditional policy (arms 4 and 5 against arm 1): +63.4 and +58.4 s, +193.3 and +180.4 CPU seconds.
- Guest call-directory removal (arm 5 against arm 4): no measurable cost. The Consider phase, where `rm -rf` runs, is 1.03 s longer in sum; every other difference between the two arms has the sign of "faster" and is larger than a removal of 12.5 MB of guest files can cause.
- Host memory does not follow the tracer or the removal. The service charge is 1,812 to 1,980 MiB in all arms, 85 to 90% of it `file`. The split follows the snapshot structure: arms 1 and 3 keep the workload VMM resident (anon 255 to 264 MiB, VMM PSS 280 to 285 MiB); arms 2, 4 and 5 checkpoint and restore it (anon 139 to 142 MiB, VMM present 22 to 27% of the session).
- One run per arm. Arms 4 and 5 differ by 5.1 s, 12.9 CPU seconds, 104 MiB and 165 MB although their configurations differ only by the removal. Differences of this size or smaller between any two arms are not established.

Per-arm reports: `FIVE-ARM-resident-result.md`, `FIVE-ARM-stock-all-result.md`, `FIVE-ARM-machinery-result.md`, `FIVE-ARM-direct-execute-result.md`, `FIVE-ARM-direct-execute-clean-result.md`.

## 1. Set record

| Arm | Run ID | `session_start` to pilot exit (UTC) | Session, s | Tracer | Snapshot policy | Exit / oracles | Teardown |
|---:|---|---|---:|---|---|---|---|
| 1 `resident` | `e685a508…` | 2026-12-01 23:22:40Z to 23:35:10Z | 717.830 | none | none | 0 / pass | closed |
| 2 `stock-all` | `70e23716…` | 2026-12-01 23:43:17Z to 23:56:37Z | 765.198 | none | publish at every pausable boundary | 0 / pass | closed |
| 3 `machinery` | `6101eaa3…` | 2026-12-02 00:06:34Z to 00:19:11Z | 724.802 | wrapper `trace-wrap` | none | 0 / pass | closed |
| 4 `direct-execute` | `9657fc5a…` | 2026-12-02 00:29:52Z to 00:43:28Z | 781.239 | kit `strace` in the guest | conditional, optimistic live | 0 / pass | closed 00:46:16Z |
| 5 `direct-execute-clean` | `ce8712e8…` | 2026-12-02 ≈00:54:05Z to 01:07:37Z | 776.183 | kit `strace` in the guest | conditional, optimistic live, `FREIGHT_REMOVE_CALL_DIR=1` | 0 / pass | closed 01:10:36Z |

Common to all five: seed-evict step PASS (unit charge fall 2,860.2 to 2,913.7 MiB; 23 files to 0 resident bytes; probe 57,344 to 0 bytes); pilot cgroup join and workload VMM binding verified; zero meter failures; zero stock member rows; zero rows outside the unit cgroup; the workload VMM identity agreed with the internal PSS sampler in every in-session meter row; 15 replies with no `native_error`; 61 waits, last wait 12.1 to 12.9 ms at rollout line 153; 58 guest probes in arms 4 and 5, 60 in arm 2, 32 in arms 1 and 3, all checks passed; both oracles; artifact `c9b3af97…f6363` and independent script `b043a495…be95` in each arm; empty roster after the run; eight stock tasks unchanged; no stray process.

Arms 4 and 5 share the same boundary pattern: 7 `checkpoint`, 6 `skip` (calls 2 to 7, each proved: equal catalog, `source_exit` in phase `skip`, restore of the arm's own publication, no later publication, HTTP 404), 2 `live` (calls 8 and 12). Arms 2, 4 and 5 publish a chain from the seed without a gap.

## 2. Like-for-like table, grouped by resource

Host memory cells give covered mean MiB; covered GiB·s; coverage. "Unavailable" means that the arm has no such phase; it is not zero. Sources: the five per-arm reports and `accounting/session-summary.json` of each spool.

| Measure | 1 resident | 2 stock-all | 3 machinery | 4 direct-execute | 5 direct-execute-clean |
|---|---:|---:|---:|---:|---:|
| **Time** | | | | | |
| Replay session, s | 717.830 | 765.198 | 724.802 | 781.239 | 776.183 |
| Against arm 1, s | — | +47.4 | +7.0 | +63.4 | +58.4 |
| Total wait, s | 688.801 | 688.813 | 688.801 | 690.316 | 690.527 |
| Wait share of the session | 96.0% | 90.0% | 95.0% | 88.4% | 89.0% |
| Session minus total wait, s | 29.0 | 76.4 | 36.0 | 90.9 | 85.7 |
| Sum request to first reply, s | 29.3 | 76.6 | 36.2 | 91.4 | 86.1 |
| Sum request to dispatch, s | 6.7 | 52.6 | 13.1 | 52.4 | 50.5 |
| Sum dispatch to first reply, s | 22.6 | 24.0 | 23.1 | 38.9 | 35.7 |
| Median request to first reply, s | 0.851 | 4.040 | 1.501 | 4.429 | 4.270 |
| Median dispatch to first reply, s | 0.365 | 0.584 | 0.419 | 1.159 | 0.440 |
| Consider phase, median ms (`checkpoint_consider_begin` to `end`) | 742.9 | 1,239.4 | 1,153.4 | 1,901.2 | 2,071.0 |
| Consider phase, sum s | 11.2 | 18.4 | 17.2 | 33.3 | 34.4 |
| Trace-probe operations (15), sum s | 3.5 | 3.5 | 3.6 | 4.0 | 3.7 |
| Trace-before operations (15), sum s | none | none | 3.1 | 3.5 | 3.4 |
| **Snapshot machinery** (decision D12) | | | | | |
| Publications / skips / restores | 0 / 0 / 0 | 14 / 0 / 14 | 0 / 0 / 0 | 7 / 6 / 13 | 7 / 6 / 13 |
| Checkpoint time, median ms (n) | unavailable | 3,798.4 (14) | unavailable | 6,224.6 (7) | 5,934.9 (7) |
| Checkpoint operations, sum s | unavailable | 58.5 | unavailable | 46.2 | 41.6 |
| Restore time, median ms (n) | unavailable | 1,890.6 (13) | unavailable | 1,795.6 (12) | 1,796.1 (12) |
| Restore operations, sum s | unavailable | 24.4 | unavailable | 22.1 | 21.7 |
| Final inspection restore, ms | unavailable | 2,015.2 | unavailable | 1,965.5 | 2,030.5 |
| Release after publication, median ms | unavailable | 567.5 | unavailable | 593.0 | 552.9 |
| Release without publication (skip), median ms | unavailable | unavailable | unavailable | 224.1 | 261.4 |
| Skip operation, median ms (n 6) | unavailable | unavailable | unavailable | 1,078.6 | 1,096.3 |
| Publish API call, median ms | unavailable | 1,891.2 | unavailable | 4,735.1 | 4,314.5 |
| Restore created to ready (`freight_restore_audited`), median ms | unavailable | 312.6 | unavailable | 302.8 | 286.8 |
| Snapshot operations in total (checkpoint, restore, inspection, skip, audit), s | unavailable | 85.3 | unavailable | 77.3 | 72.3 |
| **Host CPU** | | | | | |
| `usage_usec`, CPU seconds | 262.71 | 385.07 | 280.38 | 456.00 | 443.08 |
| Against arm 1, CPU seconds | — | +122.4 | +17.7 | +193.3 | +180.4 |
| `user_usec` / `system_usec`, s | 211.98 / 50.74 | 302.72 / 82.35 | 230.16 / 50.21 | 349.90 / 106.10 | 343.97 / 99.11 |
| Mean cores over the session | 0.366 | 0.503 | 0.387 | 0.584 | 0.571 |
| **Host RAM**, charge split | | | | | |
| Service charge `memory.current` | 1,957.69; 1,371.086; 99.91% | 1,933.76; 1,443.083; 99.87% | 1,979.74; 1,400.042; 99.91% | 1,915.86; 1,459.607; 99.86% | 1,811.96; 1,371.593; 99.86% |
| `anon` | 255.33 | 138.62 | 263.90 | 141.97 | 138.84 |
| `file` | 1,670.22 | 1,749.34 | 1,684.02 | 1,729.93 | 1,630.52 |
| `kernel` | 31.15 | 44.90 | 30.86 | 43.07 | 41.75 |
| `file` share of the charge | 85.3% | 90.5% | 85.1% | 90.3% | 90.0% |
| `file_mapped` (inside `file`) | 138.53 | 55.13 | 126.17 | 60.44 | 63.19 |
| `inactive_file` / `active_file` | 1,151.59 / 518.60 | 1,701.58 / 47.72 | 1,165.55 / 518.43 | 1,671.43 / 58.47 | 1,568.73 / 61.76 |
| `slab_reclaimable` / `slab_unreclaimable` (inside `kernel`) | 14.18 / 7.99 | 31.41 / 7.58 | 13.97 / 7.99 | 29.53 / 7.59 | 28.27 / 7.58 |
| First in-session service charge, bytes | 1,849,536,512 | 1,985,826,816 | 1,873,227,776 | 1,526,730,752 | 1,928,941,568 |
| Selected file residency | 695.65; 487.212; 99.91% | 1,388.54; 995.629; 95.95% | 714.80; 504.783; 99.77% | 1,331.71; 999.092; 98.34% | 1,281.29; 954.994; 98.33% |
| First selected-file residency, bytes | 638,599,168 | 636,665,856 | 658,247,680 | 500,867,072 | 624,680,960 |
| Workload VMM PSS (host sampler) | 285.04; 199.583; 99.88% | 49.07; 35.176; 95.92% | 280.03; 197.993; 99.89% | 66.67; 48.568; 95.49% | 66.75; 48.562; 95.98% |
| **Host RAM**, roles (PSS, covered mean MiB; presence) | | | | | |
| Provider server | 35.57 | 41.48 | 36.62 | 39.37 | 39.91 |
| docker-registry | 14.71 | 15.03 | 14.80 | 14.69 | 14.82 |
| uvm-ublk-daemon | 32.45 | 56.83 | 32.65 | 51.79 | 51.81 |
| Workload VMM | 285.05 (100%) | 237.00 (21.7%) | 280.03 (100%) | 245.63 (27.8%) | 252.14 (26.7%) |
| Recorder VMM | no recorder | 4.02 | no recorder | 2.43 | 2.68 |
| Other firecracker (pool) | 2.05 | 1.34 | 2.03 | 1.33 | 1.35 |
| Replay runner | 11.94 | 11.89 | 12.10 | 11.87 | 12.04 |
| Pilot | 16.47 | 16.46 | 16.49 | 16.49 | 16.49 |
| Python helpers | 28.38 | 30.63 | 28.72 | 31.00 | 31.06 |
| Launcher bash | 1.22 | 1.25 | 1.24 | 1.24 | 1.23 |
| Other (aenv) | unavailable (2 rows) | 12.83 | 12.77 | 13.08 | 12.90 |
| All members together | 427.86 | 229.26 | 424.89 | 237.79 | 238.00 |
| **Guest RAM** (median MiB) | | | | | |
| First-reply guest Linux use | 242.24 | 257.77 | 256.00 | 250.84 | 275.20 |
| First-reply `/zb-workload` charge | 33.98 | 46.10 | 42.28 | 40.35 | 61.22 |
| First-reply `/zb-event-feed` charge | 15.76 | 16.05 | 14.62 | 16.47 | 17.49 |
| `staged-ready` guest Linux use (before the first tool) | 247.29 | 277.12 | 279.84 | 274.04 | 271.66 |
| `staged-ready` `/zb-workload` charge | 33.57 | 44.86 | 34.80 | 4.41 | 43.14 |
| `staged-ready` `/zb-event-feed` charge | 19.41 | 20.85 | 19.40 | 19.66 | 20.57 |
| Guest points, all checks passed | 32 | 60 | 32 | 58 | 58 |
| **Snapshot storage I/O** | | | | | |
| Logical differential snapshot bytes (publications) | unavailable | 1,070,083,629 (14) | unavailable | 1,260,166,935 (7) | 1,095,167,767 (7) |
| Differential layer bytes | unavailable | 1,069,494,272 | unavailable | 1,259,872,256 | 1,094,873,088 |
| Startup prefetch bytes read (equal to requested) | unavailable | 1,989,017,600 | unavailable | 1,972,850,688 | 1,764,888,576 |
| Device `8:0` read in session, bytes | 110,546,944 | 125,526,016 | 106,254,336 | 268,644,352 | 139,878,400 |
| Device `8:0` write in session, bytes | 4,562,944 | 11,554,816 | 5,017,600 | 7,352,320 | 7,458,816 |
| Device `8:0` read counter at first in-session sample, bytes | 706,625,536 | 672,022,528 | 725,278,720 | 547,553,280 | 624,914,432 |
| Device `8:0` read counter at the last in-session sample, bytes | 817,172,480 | 797,548,544 | 831,533,056 | 816,197,632 | 764,792,832 |
| **Pressure** (stall totals over the session) | | | | | |
| Memory stall, some / full, s | 0.000 / 0.000 | 0.000 / 0.000 | 0.000 / 0.000 | 0.000 / 0.000 | 0.000 / 0.000 |
| I/O stall, some / full, s | 0.077 / 0.076 | 0.352 / 0.351 | 0.099 / 0.099 | 2.268 / 2.260 | 0.267 / 0.266 |
| CPU stall, some / full, s | 0.359 / 0.359 | 0.178 / 0.178 | 0.490 / 0.490 | 0.287 / 0.287 | 0.252 / 0.252 |
| Largest stall share of the session | CPU 0.050% | I/O 0.046% | CPU 0.068% | I/O 0.290% | I/O 0.034% |
| **Tracing and removal** | | | | | |
| Trace-bound / decisions / verifier exit 0 | none | none | 15 / 14 / 0 (exit 1, expected) | 15 / 13 / 13 | 15 / 13 / 13 |
| Classification per decision, median ms (n) | unavailable | unavailable | 280.6 (14) | 454.2 (13) | 505.8 (13) |
| Classification, sum s | unavailable | unavailable | 4.2 | 12.1 | 12.3 |
| Syscall exports, files / bytes | none | none | 14 / 0 (empty traces) | 13 / 12,550,102 | 13 / 12,546,942 |
| Guest call directories removed / skipped / failed | not configured | not configured | not configured | not configured (0 / 0 / 0) | 13 / 0 / 0 |

Notes on the table:

- The `anon + file + kernel` partition holds in every arm within a mean residual of 0.9 to 1.0 MB per sample. Parts marked "inside" overlap their total.
- PSS overlaps `anon` and `file_mapped`; it is a view of the processes, not a partition of the charge. The tracer runs inside the guest in arms 4 and 5 and is not a host process.
- The `8:0` counters are service-accounted. They are not physical media traffic. Service charge, VMM PSS and file residency are separate series; they must not be summed or subtracted.
- `cpu.stat` throttling counters are 0 in all arms because the unit has no CPU quota; they are not applicable.

## 3. Reply parity against arm 1

"Equal" means the same first status, the same stdout SHA-256 and the same stderr SHA-256 as arm 1.

| Call | Arm 1 status | Arm 2 | Arm 3 | Arm 4 | Arm 5 |
|---:|---:|---|---|---|---|
| 1 to 6 | 0 | equal | equal | equal | equal |
| 7 | 1 | equal | equal | equal | equal |
| 8 | 0 | equal | equal | status `-1`; streams equal | status `-1`; streams equal |
| 9, 10 | 0 | equal | equal | equal | equal |
| 11 | 0 | stderr differs | stderr differs | stderr differs | stderr differs |
| 12 | −1 | equal | equal | equal | equal |
| 13, 14 | 0 | stderr differs | stderr differs | stderr differs | stderr differs |
| 15 | 0 | stdout differs | stdout differs | stdout differs | stdout differs |

- In every arm 2 to 5, eleven replies (calls 1 to 10, 12) are equal to arm 1 on status and both streams.
- Calls 11, 13 and 14 have an empty stdout and a different stderr hash in each of the five arms. Call 15 has an empty stderr and a different stdout hash in each of the five arms. The stdout of call 15 has the same text in arm 1 and arm 5 except the modification time of `/workspace/dispatch` (`Dec  1 23:33` against `Dec  2 01:05`). The stderr text is not stored, only its hash.
- Call 8 has first status `-1` in arms 4 and 5 (the process was still running at the source terminal reply; passive completion with exit `0` recorded after `session_end`) and status `0` in arms 1, 2 and 3. Its streams are empty and equal in all arms.
- The replay's own comparison with the source trajectory gives `differed` for calls 1, 6, 8, 11, 12, 13, 14 and 15 in arms 1 and 5 alike, `matched_ignoring_trailing_newlines` for calls 3, 5, 7, 9 and 10, and `source_truncated` for calls 2 and 4.
- These observations do not establish equal work between arms.

## 4. Arm 5: removal rule

Thirteen `freight_call_dir_removed` events, one for each exported call (1 to 7, 9, 10, 11, 13, 14, 15); zero `freight_call_dir_remove_skipped`; zero `freight_call_dir_remove_failed`. For each removal the receipts show a `tool_reply` with exit status 0 or higher before the removal, the exported decision file, a path with the binding nonce, the path in the boundary receipt, and a time after the decision and before the transition (`published` or `freight_skip_begin`) of the boundary. For the seven publications the removal is 3,642.9 to 7,710.5 ms before `published`. No removal of a directory of a call without a recorded normal completion occurred. Details: `FIVE-ARM-direct-execute-clean-result.md`, section 4.

**Finding.** D4 says: "A call that still runs at its boundary is deleted at the next boundary." Calls 8 and 12 were still running at their boundary (status `-1`, no export). The kit deletes such a directory at a later boundary only after a recorded normal completion (`checkpoint.py:412–431`). Their passive completions (exit `0`) were recorded after `session_end`, after the last boundary, so no boundary deleted them. Their directories were not deleted by the pilot. The receipts do not show whether their content is in later publications. The decision for the lead: accept this as the rule (safety rule held), or change the kit so that the passive completion is recorded before the next boundary.

What the receipts cannot show: no listing of `/opt/aries-freight-direct/` in the guest exists; the receipts show the `rm -rf` exit status and the path only; the duration of `rm -rf` is not a separate record.

## 5. What the set shows

1. **The waits control the session length.** The 61 waits take 688.8 to 690.5 s in every arm. Each arm changes only the non-wait part: 29.0 s (arm 1), 36.0 (arm 3), 76.4 (arm 2), 85.7 (arm 5), 90.9 (arm 4).
2. **Where the time goes.** The added time is between the tool request and the dispatch in the arms with snapshot machinery (arms 2, 4, 5: +43.8 to +45.9 s against arm 1) and in arm 3 (+6.5 s, wrapper start). It is between dispatch and first reply only with the direct tracer (arms 4, 5: +16.3 and +13.1 s against arm 1; arms 2 and 3: +1.4 and +0.5 s). In arms 4 and 5 that excess is in calls 10, 11, 13, 14 and 15 (0.6 to 3.8 s each; these five calls have the largest syscall exports, 0.65 to 3.47 MB) and in call 8 (+1.1 s each; the process was still running). Arm 4 has also +2.6 s in call 1.
3. **Snapshot machinery.** Seven publications with the conditional policy (arms 4, 5) cost 41.6 to 46.2 s of checkpoint operations against 58.5 s for fourteen publications in arm 2, with a longer publish API call (4.3 to 4.7 s against 1.9 s median) because each publication holds the state of more than one call (156 to 180 MB against 76 MB per publication). Restore time is equal in the three arms (1,796 to 1,891 ms median). A release after a publication takes 553 to 593 ms; a skip release without a publication takes 224 to 261 ms. The skip operation, with its transition recheck and 404 proof, takes 1.08 to 1.10 s.
4. **Host CPU.** The wrapper tracer costs +17.7 CPU seconds (arm 3 against arm 1). Publish-all snapshot machinery costs +122.4 CPU seconds (arm 2). The direct tracer with the conditional policy costs +180.4 and +193.3 CPU seconds (arms 5 and 4), with half the publications of arm 2. Against arm 2 (no tracer), the direct tracer adds +58.0 and +70.9 CPU seconds. An additive estimate from arms 2 and 3 (arm 3 plus the arm 2 minus arm 1 difference) gives 402.8 CPU seconds against 443.1 to 456.0 observed: the direct tracer in the guest costs more than the wrapper tracer, by 40 to 53 CPU seconds in this set. The tracers are different programs; the set does not give a clean per-tracer cost.
5. **Host RAM.** The service charge is 1,812 to 1,980 MiB in all arms and is 85 to 90% `file`. `anon` separates the arms by structure: 255 to 264 MiB in arms 1 and 3 (workload VMM resident, PSS 280 to 285 MiB, `file_mapped` 126 to 139 MiB, `active_file` 518 to 519 MiB); 139 to 142 MiB in arms 2, 4 and 5 (checkpoint and restore, VMM PSS 49 to 67 MiB over the session and 235 to 252 MiB when present, `file_mapped` 55 to 63 MiB, `active_file` 48 to 62 MiB, `kernel` 41.8 to 44.9 MiB against 30.9 to 31.2 MiB). `file` (1,631 to 1,749 MiB) moves with the page cache and makes up the rest of the spread; it does not follow the tracer or the removal. The fixed roles are stable: registry 14.7 to 15.0, runner 11.9 to 12.1, pilot 16.5, launcher 1.2 MiB in all arms; server 35.6 to 41.5; helpers 28.4 to 31.1; the ublk daemon is 32.5 to 32.7 MiB without checkpoints and 51.8 to 56.8 MiB with them.
6. **Guest RAM.** First-reply medians: guest 242 to 275 MiB, `/zb-workload` 34.0 to 61.2, `/zb-event-feed` 14.6 to 17.5. Arm 5 is the highest and arm 1 the lowest. The `staged-ready` points before the first tool span 247 to 280 MiB; the `/zb-workload` share at that point is 33.6 to 44.9 MiB in arms 1, 2, 3 and 5 and 4.4 MiB in arm 4, with the same guest total. The cgroup split inside the guest at start differs between runs. Per-step guest totals of two arms differ by up to 45 MiB in both directions.
7. **Snapshot storage.** Arms 2, 4 and 5 wrote 1.07 to 1.26 GB of logical snapshot bytes and read 1.76 to 1.99 GB of prefetch. Device `8:0` reads in session are 106 to 269 MB and writes 4.6 to 11.6 MB. The `8:0` read counter of the unit at the end of the session is 765 to 832 MB in every arm. The unit's reads up to that point are the same quantity in all arms; the arms differ in how much of them fell into the measured session (arm 4: 269 MB; arms 1 and 3: 106 to 111 MB). The counter includes the read-back of the cold seed by the first restore; it is a service-accounted counter, not media traffic.
8. **Pressure.** No arm is under pressure. Memory stall is 0.000 s in all arms, I/O stall 0.08 to 2.27 s, CPU stall 0.18 to 0.49 s. The largest stall share is 0.29% of the session (arm 4, I/O).
9. **Removal (arm 5 against arm 4).** The Consider phase, where `rm -rf` runs, is +1.03 s in sum and +0.17 s in median over 13 removals; 0.21 s of the sum is classification time. The session is 5.1 s shorter, host CPU 12.9 CPU seconds lower, the service charge 103.9 MiB lower, and each of the seven publications is smaller (165.0 MB less in sum). The last four differences cannot come from the removal: arm 5 began its session with 624.7 MB of the seed read back against 500.7 MB in arm 4 and read 128.8 MB less from device `8:0` in the session. The removal rule held in all 13 removals; the directories of calls 8 and 12 were not deleted (section 4).

## 6. What the set does not show

- **Variance.** One run per arm. Arms 4 and 5, which differ only by the removal, differ by 5.1 s in session, 12.9 CPU seconds, 104 MiB of charge, 165 MB of snapshot bytes and 2.0 s of I/O stall. This pair is the closest thing to a repeat in the set and it shows the run-to-run spread of one configuration. Differences of that size or smaller between any two arms are not established. This includes the wrapper tracer difference (arm 3 against arm 1: +7.0 s, +17.7 CPU seconds). The differences that stand clearly above it are those of arms 2, 4 and 5 against arms 1 and 3: time +40 to +63 s, host CPU +105 to +193 CPU seconds.
- **Equal work.** Not established. Reply streams differ at calls 11, 13, 14 and 15 in every arm, and call 8 has status `-1` in arms 4 and 5.
- **Per-tracer cost.** The wrapper tracer (arm 3) and the direct tracer (arms 4, 5) are different programs with different outputs. Arm 3 is not the tracer-free baseline of arms 4 and 5. The separation of tracer cost and snapshot cost in arms 4 and 5 rests on the arm differences in section 5 and on an additive assumption that the set does not verify (83.4 s and 402.8 CPU seconds estimated against 85.7 to 90.9 s and 443.1 to 456.0 CPU seconds observed).
- **Composition of the snapshot bytes.** The page census is off in every replay (`pack_composition`: `page census disabled for this replay`). The receipts do not show which guest contents make the snapshot bytes, nor why the publications of arm 5 are smaller than those of arm 4.
- **Guest directory state.** Known only from the removal events (exit status and path). No listing of the guest directory exists.
- **Skip safety.** The skip path is a prototype rule on live evidence. A candidate is not proof of safe reuse; the PLAN.md limits apply.
- **Device counters.** Service-accounted, not physical media traffic.
- **Arms 1 and 3 without snapshot machinery.** Their "unavailable" cells are not zero-cost baselines for the snapshot measures; they have no such phase.

## 7. Residual differences from the original setup (all arms)

- The `home/deps` and `home/ublk` copies stay charged inside the unit (about 204.4 MB on disk; 209 to 254 MB of `file` charge after the eviction in arms 4 and 5).
- The original setup dropped the seed before the service started. These runs dropped it after `serving`, with the service processes and two pool VMMs running.
- The cold first restore read the seed back inside the unit before the session: 500.7 to 658.2 MB resident in the selected files at `session_start`, and a device `8:0` read counter of 547.6 to 725.3 MB at the first in-session sample (155.2 MB in the warm control).
- The systemd unit, the F1C launcher and the stock read-only registry bind are the X2 forms, not the historical service scripts. The internal PSS sampler runs inside the unit cgroup, as in X2 (part of "Python helpers").
- No historical reference arm exists for arms 4 and 5. The nearest earlier evidence for arm 4 is the cold `execute` run (`bc058315…`, control kit: 775.039 s, 1,909.03 MiB, 456.41 CPU seconds, 6 publications, 6 skips).

## 8. Receipts

Worker spools `$HOME/f1-native-<run>`; full lists in `accounting/SHA256SUMS` of each spool.

| Arm | Run ID (full) | `accounting/SHA256SUMS` SHA-256 | Report |
|---:|---|---|---|
| 1 | `e685a5084c1ec574ed67d0fb831d7f98eea8d7a3be3922fd972709abf864cc9f` | `2920b73d8082fe75be6860a52ae5553db734f31a57e6bdd513e527f0e9e69796` | `FIVE-ARM-resident-result.md` |
| 2 | `70e23716ef1b5890881ff967b1a9959da5593a234e51303cc58270fea4c40936` | `d325d3cb4587d95aae0f1886d43f402fc730df85850963440edf228862af5dd5` | `FIVE-ARM-stock-all-result.md` |
| 3 | `6101eaa357a9423190101ad7357301f939481ede043fca6e613d6dc4bb074307` | `6ba516bf9ec09c6d286fe131b3505251c85e5434a3f86e511b4a3d4c7f977a8c` | `FIVE-ARM-machinery-result.md` |
| 4 | `9657fc5afc1ed8a9f8e28a777eddacf17b618b2a894eef3d88d89f974ed3a783` | `67daf3354ec9ae7badf2bf714334426139499649f249f17acf15dc3bfe6eec69` | `FIVE-ARM-direct-execute-result.md` |
| 5 | `ce8712e8a386d37a1c025c8888037900c8d475b04932a796a7fdcc5c171a9508` | `5aa86ab6fa45f7a510c2b8f2e1a33af62a985f0bfbdc913af7015aa4369efcc4` | `FIVE-ARM-direct-execute-clean-result.md` |

Kit version 5 in every spool: `sha256sums` `d8cba41f…819ef`, `pilot.py` `4559fa61…f75cec`, `checkpoint.py` `1c23f6fb…cdeabf`, `strace` `d8debd7e…accf`, `trace-wrap` `15ee17c6…`. Run ID files: `/tmp/opencode/five-arm-{preflight,resident,stock-all,machinery,direct-execute,direct-execute-clean}.run-id`.

## 9. Closure and limits

- All five units are gone (`not-found`, `inactive (dead)`, `Result=success`); no `x2-freight-*`, `f1-*` or `*freight*` unit is loaded; no experiment process remains. The scope directories stay as evidence.
- The eight stock tasks are the same before and after each run (PID, start ticks, command name). Four `firecracker` processes run, all in the stock unit.
- No code or executable file was created. The seed-evict commands, the meter loops, the pilot exit wrappers and the analyses were inline commands. No permission was relaxed. No push. No delegation.
- Root use in each run: the approved X2 forms, the approved seed-evict command, the CLI wrapper roster read, the HTTP 404 reads, and one read-only size read of `home/deps` and `home/ublk` in the owned scope after the run.
- Correction: the first version of `FIVE-ARM-direct-execute-result.md` said that all 15 first statuses of arm 4 were equal to arms 1 to 3. Call 8 has status `-1` in arm 4. The report is corrected (2026-12-02).
