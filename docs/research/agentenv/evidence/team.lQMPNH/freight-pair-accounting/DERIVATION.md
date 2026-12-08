# Freight accounting: two retained stock-checkpoint runs

Use `off` for the untraced run. Use `on` for the traced shadow run. Both used real checkpoints. These are observations from one run per arm. The commands did not produce the same intermediate work. Both final artifact checks matched.

## Report values

| Measure | OFF | ON |
|---|---:|---:|
| Session start to session end, seconds | 758.048143474 | 787.068957639 |
| Median request to first reply, seconds (15 calls each) | 3.753171266 | 5.657181562 |
| Published children | 13 | 12 |
| Differential logical snapshot bytes, all publications | 1,093,527,997 | 1,549,825,356 |
| Current-call trace exports | Not applicable | 13 |
| Total measured host time for those exports, seconds | Not applicable | 1.694354664 |

ON took 29.020814165 seconds longer between the same event types. This difference is not a trace overhead estimate. Call 8 first returned 0 on OFF and -1 (still running) on ON. Its ON stream later returned 0. First-reply hashes also differed at calls 11, 13, 14 and 15.

## Rows and units

- `calls.json`: join on the source call ID, step and sequence. Subtract the recorded request or dispatch timestamp from the actual first reply. Do not substitute passive completion. Preserve separate stdout and stderr hashes.
- `trace-cost.json`: ON has 15 pre-dispatch identity reads and 13 current-call exports. Calls 8 and 12 have no export decision. `export_ns` measures the host export operation. `guest_elapsed_ns` measures the nested guest export. `identity_duration_ns` measures a separate host identity export. Hook duration is `time_ns - begin_ns`. The pre-tool `trace-probe` hook includes the memory point. Consider duration includes other work. Do not add nested durations. Observer CPU and maximum RSS are not tracer cgroup charge.
- `guest-points.json`: join by source step and phase. Step 0 identifies service-level points, not a tool. There are 57 matched points and two OFF-only points: step 12 pre-publication and step 13 restore-ready. Compare actual phase points, not equal elapsed times. Each point preserves host CLI, callback and provider brackets, guest clock brackets, and the nonce digest. Multiply meminfo kB by 1024. Subtract MemAvailable from MemTotal for estimated guest use. Workload and feed are separate `memory.current` byte charges. Never add either to whole-guest use. No periodic guest integral, absent-guest sample, or tracer-only charge is available.
- `host-windows.json`: separate service `current` (cgroup bytes), workload VMM PSS, recorder PSS and selected file cache. Use each observation's host monotonic bracket. Require the entire bracket inside the window. Estimate the area between adjacent valid midpoints with the trapezoid rule only for gaps below 2.5 seconds. For VMM PSS, require the same generation, PID, start ticks and live/exited state. For cache, require observed status and an unchanged selected inode set. An invalid row breaks the segment. `covered_GiB_s` is the area on accepted segments only. Coverage is the sum of their durations divided by window duration. No extrapolation to the window edges. A sampled peak is not a true peak. Session, subwindows and absence windows overlap; do not sum them. Arm-specific areas are not matched-time differences.
- `absence-cuts.json`: two actual host cuts per confirmed source-exit to restore-POST interval. These are points, not continuous charge measurements. Source VMM absence does not set service charge or guest memory to zero. `scope` joins to `inode_scope` and `inode` in the corresponding compressed rows. The separate audited `absences.json` files contain per-child file residency for each cut.
- `snapshot-bytes.json`: per publication, differential logical bytes equal new managed-layer bytes plus the recorded snapshot artifact sizes. Prefetch read counts describe the provider operation. Neither quantity measures disk traffic. File cache covers measured device/inode identities only. Allocated blocks, logical size and cached bytes have different meanings.
- `io-brackets.json`: subtract cgroup `io.stat` read/write counters on the same device at the first and last service sample wholly inside each window. Keep both endpoint brackets. Null means a missing endpoint, missing counter, reset, or insufficient samples. Session device `8:0` (`sda`) reported OFF 113,864,704 read and 8,445,952 write bytes over 756.097450 s. ON reported 115,683,328 read and 7,454,720 write bytes over 786.131139 s. These are service-accounted block-device bytes, not media-level traffic or total host I/O. Never sum stacked `ublk`, unknown, partition and disk rows.

## Session host coverage

| Separate quantity | OFF covered GiB·s / time coverage | ON covered GiB·s / time coverage |
|---|---:|---:|
| Service charge | 1267.455 / 99.74% | 1531.218 / 99.88% |
| Workload VMM PSS | 32.838 / 95.51% | 51.211 / 96.18% |
| Recorder VMM PSS | 1.060 / 92.74% | 0.937 / 91.99% |
| Selected file residency | 993.950 / 96.47% | 1219.436 / 97.11% |

Do not add these four rows. They can measure the same physical pages. Differences in publication count, intermediate replies, window duration and coverage prevent a causal savings claim.

## Reproduction from retained data

`extract.py` reads existing worker files and emits selected fields only. `off.jsonl.gz` and `on.jsonl.gz` are its retained outputs. Run `python3 derive.py` locally in this directory. It also reads the adjacent `off-native-audit` and `on-native-audit` call and lineage files, whose hashes are in `audit-inputs.sha256`. No replay or guest access is necessary. All durations are monotonic; guest and host clocks are not interchangeable. The guard deadline, independent network/application-ready cuts, and physical-device attribution outside the recorded counters are unavailable.
