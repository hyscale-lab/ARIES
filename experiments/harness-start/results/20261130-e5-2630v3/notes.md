# Harness start: CPU and memory sweep, 20261130-e5-2630v3

`mb-noop`, cold, replayed through ARIES on Kubernetes; 5 repetitions per level,
levels round-robin; OpenClaw on one worker, Hermes on the other (E5-2630 v3,
SMT and turbo off). The sandbox stays at 2 CPUs and 4 GiB. All 80 runs
succeeded. `starts.csv` has every run; `sweep.tsv` lists them.

| Harness start (s) | 0.5 CPU | 1 CPU | 2 CPUs | 4 CPUs | 8 CPUs |
| --- | --- | --- | --- | --- | --- |
| OpenClaw, 4 GiB | 72.8 | 31.7 | 14.9 | 13.2 | 12.7 |
| Hermes, 4 GiB | 36.3 | 12.5 | 12.0 | 12.0 | 11.8 |

| Harness start (s), 2 CPUs | 1 GiB | 2 GiB | 4 GiB | 8 GiB |
| --- | --- | --- | --- | --- |
| OpenClaw | 19.5 | 17.2 | 14.9 | 14.3 |
| Hermes | 12.1 | 12.1 | 12.0 | 12.1 |

- **Hermes's start is about 12 s of one core's work.** It uses one core at
  every limit from 1 CPU up, and no limit above that shortens it. Memory
  makes no difference: it peaks at about 210 MiB.
- **OpenClaw's start needs about 30 CPU-seconds,** and uses up to about
  1.8 cores. It halves from 1 to 2 CPUs, then flattens at about 12.5 s from 4
  CPUs: the rest is serial.
- **OpenClaw slows below 4 GiB:** +2.4 s at 2 GiB and +4.6 s at 1 GiB. Its
  peak memory falls with the limit (725 to 390 MiB), so V8 sizes its heap
  from the limit and collects garbage more often.
- **The floor for both is about 12 s of single-threaded work.** More CPU or
  memory can't remove it, so a snapshot is the remaining lever.
- **Caveat:** the CPU-seconds column of `analyze.py` comes from the samples
  just outside the start. Where a sample is missing, the spread is large
  (±9 to ±13 at three OpenClaw levels), so the start times are the
  measurement to rely on.
