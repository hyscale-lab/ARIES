# Harness start

What a harness's start depends on. Since the plugin fix and CubeSandbox, the
harness start is most of start-up: about 14.5 s of OpenClaw's 18 s and 12 s
of Hermes's 14 s, while the sandbox starts inside it.

## Part A1: where the start goes

A start is ARIES copying the task's files into the running harness pod,
running the launcher, and polling the gateway's `/readyz`. Measured on OpenClaw
2026.7.1 with the DeepSeek provider plugin preinstalled, 2 CPUs and 4 GiB:

- **Most of it is before the gateway logs anything.** In a campaign run,
  13.4 s passed between `harness_start` and the gateway's first log line, and
  2.8 s more until it logged `ready`. ARIES's readiness check saw it 0.3 s
  later. Run under plain Docker with the same limits, the gateway took 9–11 s
  to its first line and 11–13 s to `ready`.
- **It is CPU-bound.** With the profiler on, a start used 24.7 CPU-seconds in
  15 s at the 2-CPU limit.
- **Mostly Node loading OpenClaw's modules.** The main thread's 15.2 s:

  | Where | Time |
  | --- | --- |
  | Reading `package.json` files to resolve modules | 3.8 s |
  | Garbage collection | 1.9 s |
  | The ES-module loader and resolution | about 2.1 s |
  | `chmodSync` from `ensureOpenClawStatePermissions`, run when OpenClaw opens its state database | 1.1 s |
  | `lstat`, `stat`, `existsSync` | about 0.9 s |

  OpenClaw's own largest files take about 0.2 s each. V8's helper threads
  (GC and compilation) account for the other CPU-seconds.
- **Open lead:** the state directory holds only 33 files, so 1.1 s of `chmod`
  is more than a single walk would take. Counting the calls would tell
  repeated walks from overlayfs copy-up.

## Part A2: CPU and memory

`sweep.sh` replays `mb-noop` cold through ARIES on Kubernetes, once per level
and repetition, with the harness's CPU and memory set by
`scripts/microbench/run.sh --harness-cpus --harness-memory`. The sandbox stays
at 2 CPUs and 4 GiB. Levels are visited round-robin. `analyze.py` reads
`harness_start` from each run and the harness's CPU counter and memory during
it.

```sh
# on a worker, from the ARIES checkout, with the harness's recording installed
experiments/harness-start/sweep.sh --harness openclaw --address NODE_IP \
  --prometheus URL --bridge-repository aries-local/aries-bridge --reps 5 --out ~/hs-sweep
# back on the runner, with sweep.tsv and the worker's aries/runs/<run> copied into DIR/runs/
python3 experiments/harness-start/analyze.py DIR
```
