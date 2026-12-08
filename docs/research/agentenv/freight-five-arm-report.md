# Freight Dispatch: five arms under one precondition set

Five native replays of the Harbor Freight Dispatch trial ran back-to-back with one kit, one launcher, one meter and the same cold seed state. The arms differ only in tracing and snapshot machinery. **The 61 recorded waits take 688.8 to 690.5 s in every arm; the arms differ only in the remaining 29 to 91 s, in host CPU time, and in how the host memory is split. Tracing raised CPU time and session time in these runs; host memory did not consistently follow tracing or removal.**

| Against arm 1 (resident) | 2 stock-all | 3 machinery | 4 traced execute | 5 traced execute, clean |
|---|---:|---:|---:|---:|
| Session time | +47.4 s | +7.0 s | +63.4 s | +58.4 s |
| Host CPU time | +122.4 s | +17.7 s | +193.3 s | +180.4 s |
| Publications / skips | 14 / 0 | 0 / 0 | 7 / 6 | 7 / 6 |
| Host service charge | 1,934 MiB | 1,980 MiB | 1,916 MiB | 1,812 MiB |

Arm 1 measured 717.8 s, 262.7 CPU seconds and 1,958 MiB. One run per arm. Arms 4 and 5 differ only by the trace-file removal and differ by 5.1 s, 12.9 CPU seconds and 104 MiB, so differences of that size or smaller between any two arms are not established.

## 1. The arms and their preconditions

| Arm | Snapshot policy | Syscall tracer | Guest trace files |
|---|---|---|---|
| 1 `resident` | Never checkpoint | None | None |
| 2 `stock-all` | Publish at every pausable boundary; the deadline never vetoes | None | None |
| 3 `machinery` | Never checkpoint | None; the tracing machinery runs through a pass-through wrapper | Written by the wrapper, no syscall records |
| 4 `direct-execute` | Reuse the latest snapshot when the trace qualifies; otherwise publish | Kit `strace` in the guest | Kept |
| 5 `direct-execute-clean` | As arm 4 | Kit `strace` in the guest | Deleted after each decision |

Common to all five: kit version 5 (`sha256sums` `d8cba41f…`, runner `a1415717…`), the F1C launcher in a fresh `x2-freight-<run>.service`, a fresh scope and seed copy, the seed files dropped from the page cache before the replay (unit charge fell by 2,860 to 2,914 MiB in each arm), the pilot joined to the service cgroup, the external meter outside it, the same guest probes and the same recorded schedule. All five arms completed 15 calls and 61 waits and passed both final checks. No stop condition occurred. The order was 1 to 5, on 1 and 2 December 2026.

The wrapper of arm 3 costs 36.7 ms per call to start in the guest (38.1 ms wrapped against 1.4 ms bare). Its `syscalls` file is empty, so the verifier refuses each call; this is expected.

## 2. Results by resource

Host memory cells give covered mean MiB; covered GiB·s; coverage. "Unavailable" means that the arm has no such phase; it is not zero.

| Measure | 1 resident | 2 stock-all | 3 machinery | 4 traced execute | 5 traced execute, clean |
|---|---:|---:|---:|---:|---:|
| **Time** | | | | | |
| Replay session, s | 717.830 | 765.198 | 724.802 | 781.239 | 776.183 |
| Total wait, s | 688.801 | 688.813 | 688.801 | 690.316 | 690.527 |
| Session minus total wait, s | 29.0 | 76.4 | 36.0 | 90.9 | 85.7 |
| Median request to first reply, s | 0.851 | 4.040 | 1.501 | 4.429 | 4.270 |
| Median dispatch to first reply, s | 0.365 | 0.584 | 0.419 | 1.159 | 0.440 |
| Sum request to dispatch, s | 6.7 | 52.6 | 13.1 | 52.4 | 50.5 |
| Sum dispatch to first reply, s | 22.6 | 24.0 | 23.1 | 38.9 | 35.7 |
| **Snapshot machinery** | | | | | |
| Publications / skips / restores | 0 / 0 / 0 | 14 / 0 / 14 | 0 / 0 / 0 | 7 / 6 / 13 | 7 / 6 / 13 |
| Checkpoint time, median ms (n) | unavailable | 3,798.4 (14) | unavailable | 6,224.6 (7) | 5,934.9 (7) |
| Restore time, median ms (n) | unavailable | 1,890.6 (13) | unavailable | 1,795.6 (12) | 1,796.1 (12) |
| Release after publication, median ms | unavailable | 567.5 | unavailable | 593.0 | 552.9 |
| Release without publication (skip), median ms | unavailable | unavailable | unavailable | 224.1 | 261.4 |
| Skip operation, median ms (n 6) | unavailable | unavailable | unavailable | 1,078.6 | 1,096.3 |
| Logical snapshot bytes per publication, MB | unavailable | 76 | unavailable | 180 | 156 |
| **Host CPU** | | | | | |
| Service CPU time, s | 262.71 | 385.07 | 280.38 | 456.00 | 443.08 |
| User / system, s | 211.98 / 50.74 | 302.72 / 82.35 | 230.16 / 50.21 | 349.90 / 106.10 | 343.97 / 99.11 |
| CPU stall, s | 0.359 | 0.178 | 0.490 | 0.287 | 0.252 |
| **Host RAM: service charge and its split** | | | | | |
| Service charge `memory.current` | 1,957.69; 1,371.086; 99.91% | 1,933.76; 1,443.083; 99.87% | 1,979.74; 1,400.042; 99.91% | 1,915.86; 1,459.607; 99.86% | 1,811.96; 1,371.593; 99.86% |
| Anonymous memory | 255.33 | 138.62 | 263.90 | 141.97 | 138.84 |
| File cache | 1,670.22 | 1,749.34 | 1,684.02 | 1,729.93 | 1,630.52 |
| Kernel memory | 31.15 | 44.90 | 30.86 | 43.07 | 41.75 |
| File cache share of the charge | 85.3% | 90.5% | 85.1% | 90.3% | 90.0% |
| Selected snapshot-file residency | 695.65; 487.212; 99.91% | 1,388.54; 995.629; 95.95% | 714.80; 504.783; 99.77% | 1,331.71; 999.092; 98.34% | 1,281.29; 954.994; 98.33% |
| First in-session service charge, bytes | 1,849,536,512 | 1,985,826,816 | 1,873,227,776 | 1,526,730,752 | 1,928,941,568 |
| **Host RAM: processes by role (PSS, covered mean MiB)** | | | | | |
| Provider server | 35.57 | 41.48 | 36.62 | 39.37 | 39.91 |
| docker-registry | 14.71 | 15.03 | 14.80 | 14.69 | 14.82 |
| uvm-ublk-daemon | 32.45 | 56.83 | 32.65 | 51.79 | 51.81 |
| Workload VMM, live samples only (share of session present) | 285.05 (100%) | 237.00 (21.7%) | 280.03 (100%) | 245.63 (27.8%) | 252.14 (26.7%) |
| Workload VMM, session mean (an absent VMM counts as zero) | 285.04 | 49.07 | 280.03 | 66.67 | 66.75 |
| Replay runner, pilot, Python helpers | 56.79 | 58.98 | 57.31 | 59.36 | 59.59 |
| All members together | 427.86 | 229.26 | 424.89 | 237.79 | 238.00 |
| **Guest RAM (median MiB)** | | | | | |
| Guest Linux used at first reply | 242.24 | 257.77 | 256.00 | 250.84 | 275.20 |
| Workload container charge at first reply | 33.98 | 46.10 | 42.28 | 40.35 | 61.22 |
| Event-feed container charge at first reply | 15.76 | 16.05 | 14.62 | 16.47 | 17.49 |
| **Snapshot storage I/O** | | | | | |
| Logical differential snapshot bytes | unavailable | 1,070,083,629 | unavailable | 1,260,166,935 | 1,095,167,767 |
| Prefetch bytes read | unavailable | 1,989,017,600 | unavailable | 1,972,850,688 | 1,764,888,576 |
| Device `8:0` read in session, bytes | 110,546,944 | 125,526,016 | 106,254,336 | 268,644,352 | 139,878,400 |
| Device `8:0` write in session, bytes | 4,562,944 | 11,554,816 | 5,017,600 | 7,352,320 | 7,458,816 |
| I/O stall, s | 0.077 | 0.352 | 0.099 | 2.268 | 0.267 |
| **Memory stall, s** | 0.000 | 0.000 | 0.000 | 0.000 | 0.000 |
| **Tracing and removal** | | | | | |
| Trace decisions; verifier accepted | none | none | 14; 0 (refused, expected) | 13; 13 | 13; 13 |
| Classification per decision, median ms | unavailable | unavailable | 280.6 | 454.2 | 505.8 |
| Syscall exports, files / bytes | none | none | 14 / 0 | 13 / 12,550,102 | 13 / 12,546,942 |
| Guest trace directories removed | not configured | not configured | not configured | not configured | 13 of 15 |

Notes. The split `anonymous + file cache + kernel` equals the service charge within 1 MB per sample. PSS overlaps anonymous memory and mapped file cache; it is a view of the processes, not a partition of the charge. The workload VMM has two rows because each checkpoint makes the source VMM exit and each restore starts a new one: the live-sample mean shows its size when it runs, and the session mean counts its absence as zero, in the form of the earlier reports (272.72 against 46.45 MiB). The three host memory series must not be added. Device counters are service-accounted, not media traffic. The tracer runs inside the guest in arms 4 and 5 and is not a host process.

## 3. Reply parity against arm 1

"Equal" means the same first status, the same stdout SHA-256 and the same stderr SHA-256.

| Call | Arm 1 status | Arms 2 to 5 |
|---:|---:|---|
| 1 to 6, 9, 10 | 0 | equal in every arm |
| 7 | 1 | equal in every arm |
| 8 | 0 | arms 2 and 3 equal; arms 4 and 5 status `-1` (still running at the first reply), streams equal |
| 11 | 0 | stderr differs in every arm |
| 12 | −1 | equal in every arm |
| 13, 14 | 0 | stderr differs in every arm |
| 15 | 0 | stdout differs in every arm (modification time of `/workspace/dispatch` in the text) |

Eleven replies (calls 1 to 10, 12) are equal to arm 1 in every other arm. The same four calls differ in every earlier pair of runs, including the original resident and stock runs. Equal work between arms is not established.

## 4. What the set shows

1. **The waits control the session length.** Each arm changes only the non-wait part: 29.0 s (arm 1), 36.0 (arm 3), 76.4 (arm 2), 85.7 (arm 5), 90.9 (arm 4).
2. **Where the time goes.** Snapshot machinery adds the time between tool request and dispatch (arms 2, 4, 5: +43.8 to +45.9 s against arm 1), because the VM is restored before the tool can start. The direct tracer adds time between dispatch and first reply (arms 4 and 5: +16.3 and +13.1 s), in the calls with the largest syscall exports. The wrapper tracer adds +6.5 s before dispatch (arm 3).
3. **Snapshot machinery.** Seven publications with the conditional policy cost 41.6 to 46.2 s of checkpoint operations; fourteen publications in arm 2 cost 58.5 s. Each publication in arms 4 and 5 holds more state (156 to 180 MB against 76 MB), so its publish call is longer (4.3 to 4.7 s against 1.9 s median). Restore time is equal in the three arms. A skip takes 1.08 to 1.10 s with its recheck and 404 proof.
4. **Host CPU.** The wrapper tracer costs +17.7 CPU seconds; the publish-all snapshot machinery +122.4; the direct tracer with the conditional policy +180.4 and +193.3, with half the publications of arm 2. Against arm 2 (no tracer), the direct tracer adds +58.0 and +70.9 CPU seconds.
5. **Host memory does not follow the tracer or the removal.** The charge is 1,812 to 1,980 MiB in all arms and 85 to 90% file cache. The split follows the snapshot structure: arms 1 and 3 keep the VM resident (anonymous 255 to 264 MiB, VMM 280 to 285 MiB); arms 2, 4 and 5 checkpoint and restore it (anonymous 139 to 142 MiB, VMM present 22 to 27% of the session). The registry, the runner and the pilot are stable within 0.4 MiB; the server is 35.6 to 41.5 MiB; the ublk daemon is 33 MiB without checkpoints and 52 to 57 MiB with them.
6. **Removal (arm 5 against arm 4).** The Consider phase is +1.03 s in sum over 13 decisions; the receipts do not separate the time of the removal itself. The session is 5.1 s shorter, CPU 12.9 s lower, the charge 104 MiB lower, and every publication smaller (165 MB less in sum). The last four differences cannot come from removing 12.5 MB of guest files: arm 5 began with 624.7 MB of the seed read back against 500.7 MB in arm 4. They show the run-to-run spread.

## 5. What the set does not show

- **Variance.** One run per arm. Arms 4 and 5 differ by 5.1 s, 12.9 CPU seconds, 104 MiB and 165 MB although only the removal differs. Differences of that size or smaller are not established; this includes the wrapper tracer against arm 1 (+7.0 s, +17.7 CPU seconds). The differences that stand clearly above it are those of arms 2, 4 and 5 against arms 1 and 3.
- **A clean cost per tracer.** The wrapper and the direct tracer are different programs. The separation of tracer cost from snapshot cost in arms 4 and 5 rests on an additive assumption that the set does not verify.
- **Composition of the snapshot bytes.** The receipts do not show which guest contents make the snapshot bytes, nor why the publications of arm 5 are smaller than those of arm 4.
- **Skip safety.** The skip path is a prototype rule on live evidence; a candidate is not proof of safe reuse.

## 6. Arm 5: the removal rule

Thirteen guest trace directories were removed, one for each exported call, each after its decision and before the boundary transition (a publication or a skip). Zero removals were skipped or failed. No directory of a call without a recorded normal completion was removed.

**Open point.** Calls 8 and 12 were still running at their boundary. The design says that the next boundary deletes them. The kit deletes such a directory only after a recorded normal completion, and the replay records that completion only after the session ends. So the two directories were not deleted, and their trace files can be in the later publications of arm 5. The receipts hold no listing of the guest directory. A fix must change when the replay records the passive completion, so that a later boundary sees it; that needs a kit change, a new test and review, and a rerun of arm 5.

## 7. Residual differences from the original setup

All five arms share them. The `home/deps` and `home/ublk` copies (about 204 MB) are charged inside the measured cgroup. The seed was dropped after the service started, not before, and the first restore read 500.7 to 658.2 MB of it back inside the unit. The unit, launcher and registry bind are the X2 forms. The earlier cold-seed runs are the nearest earlier evidence: the cold `execute` run with the control kit measured 775.0 s, 1,909 MiB and 456.4 CPU seconds, against 781.2 s, 1,916 MiB and 456.0 CPU seconds for arm 4.

**Sources:** [set result](/tmp/opencode/freight-direct.eMOTvO/FIVE-ARM-set-result.md); per-arm receipts [resident](/tmp/opencode/freight-direct.eMOTvO/FIVE-ARM-resident-result.md), [stock-all](/tmp/opencode/freight-direct.eMOTvO/FIVE-ARM-stock-all-result.md), [machinery](/tmp/opencode/freight-direct.eMOTvO/FIVE-ARM-machinery-result.md), [traced execute](/tmp/opencode/freight-direct.eMOTvO/FIVE-ARM-direct-execute-result.md), [traced execute, clean](/tmp/opencode/freight-direct.eMOTvO/FIVE-ARM-direct-execute-clean-result.md); [preflight](/tmp/opencode/freight-direct.eMOTvO/FIVE-ARM-preflight-result.md); [decisions](/tmp/opencode/freight-direct.eMOTvO/FIVE-ARM-decisions.md), [kit ticket](/tmp/opencode/freight-direct.eMOTvO/FIVE-ARM-kit-ticket.md), [developer handoff](/tmp/opencode/freight-direct.eMOTvO/FIVE-ARM-developer-handoff.md), [tester verdict](/tmp/opencode/freight-direct.eMOTvO/FIVE-ARM-tester-verdict.md), [lead approval](/tmp/opencode/freight-direct.eMOTvO/FIVE-ARM-lead-approval.md). Worker spools `$HOME/f1-native-<run>` with run IDs in the set result, section 8.
