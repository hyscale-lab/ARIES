# Freight Dispatch: checkpoint, latency, and memory comparison

Untraced checkpointing used less [host service memory](#3-memory) than keeping the VM resident, but [tool replies were slower](#2-latency). The earlier traced run used more host service memory than either run. Both later [direct-trace tests](#4-direct-trace-skip) verified a skip and restore after call 6.

## 1. Checkpoint conditions

| Run | When it took a checkpoint | Checkpoints in 15 calls |
|---|---|---:|
| Default: stay resident | Never during the replay. The VM stayed running between calls. | 0 |
| Checkpointing without syscall tracing | The tool had finished at its first reply, no tracked work needed the VM to stay live, and the next request was not yet due. The workload and event feed also had to pass an idle check. | 13 |
| Checkpointing with syscall tracing | The same pause conditions applied. The trace observer had to finish and clean up before publication. Trace verdicts were diagnostic only: none caused a checkpoint skip. | 12 |

Without syscall tracing, the Go replay runner checks for live tool handles. A Python helper uses `aenv exec` to run a short shell check inside the VM. It uses `runc state` to find the workload and event feed, then reads Linux cgroup process and thread counts and `/proc` TCP tables. The helper checks the next request deadline with the host monotonic clock. This requires no `strace` or read/write tracking.

The traced run took one fewer checkpoint because an additional tool was still running at its first reply.

**Sources:** [Pause rules](freight-snapshot-experiment-report.md#2-workload-and-pause-contract) and [checkpoint results](freight-snapshot-experiment-report.md#4-live-trace-checkpoint-pair).

## 2. Latency

| Measure | Default: stay resident | Checkpoint, no tracing | Checkpoint, with tracing |
|---|---:|---:|---:|
| Median request to first reply | 0.81 s | 3.75 s | 5.66 s |
| Median dispatch to first reply | 0.33 s | 0.49 s | 0.65 s |
| Full replay | 717.4 s | 758.0 s | 787.1 s |

**Source:** [Replay timings](freight-snapshot-experiment-report.md#4-live-trace-checkpoint-pair).

## 3. Memory

| Measure | Default: stay resident | Checkpoint, no tracing | Checkpoint, with tracing |
|---|---:|---:|---:|
| Host service memory, session mean | 1,863 MiB | 1,717 MiB | 1,995 MiB |
| Host service memory-time, covered intervals | 1,303 GiB·s | 1,267 GiB·s | 1,531 GiB·s |
| VM-process memory (PSS), session mean | 273 MiB | 46 MiB | 69 MiB |
| Selected host snapshot-file cache, session mean | 697 MiB | 1,392 MiB | 1,634 MiB |
| Guest Linux memory, median at first reply | 225 MiB | 235 MiB | 263 MiB |

Host memory measures overlap; do not add them. All runs passed the final checks, but some tool replies differed. The results describe these runs, not a general savings estimate.

**Source:** [Guest and host measurements](freight-snapshot-experiment-report.md#5-guest-and-host-measurements).

## 4. Direct-trace skip

The two matched pairs used the same tool tracer in all four runs. In each pair, execute discarded its VM without saving after call 6. It restored its own last published checkpoint before call 7. All four runs passed both final checks.

| Pair | Publications, shadow / execute | Replay, shadow / execute | Logical differential snapshot bytes, shadow / execute |
|---|---:|---:|---:|
| First | 8 / 7 | 767.970 / 765.700 s | 1,307,120,520 / 1,208,553,239 |
| Repeat | 8 / 7 | 766.640 / 767.094 s | 1,297,335,176 / 1,267,285,783 |

The same four replies differed in both pairs. Execute took 2.270 s less in the first pair and 0.454 s more in the repeat. These differences do not establish savings for equivalent work. Host service charge was unavailable. Guest memory, VMM PSS, file residency, and prefetch reads are in the full report.

**Sources:** [First matched test](freight-snapshot-experiment-report.md#93-matched-native-skip-test) and [repeat](freight-snapshot-experiment-report.md#94-repeat-of-the-matched-test).
