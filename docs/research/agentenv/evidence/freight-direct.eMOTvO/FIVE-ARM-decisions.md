# Five-arm set: decisions

Status: design agreed with the user on 2026-12-01, except the open items at the end. No run has started.

## Goal

One table with five arms. The arms differ only in tracing and snapshot machinery. All arms share one precondition set.

## Arms

| Arm | Snapshot policy | Syscall tracer | Trace files in the guest |
|---|---|---|---|
| 1 Resident | Never checkpoint | None | None |
| 2 Stock all | Publish at every pausable boundary; the deadline never vetoes | None | None |
| 3 Machinery only | Never checkpoint | None; the tracing machinery runs | Written by the wrapper, no syscall records |
| 4 Traced conditional (X2 direct execute) | Reuse the latest snapshot when the trace qualifies; otherwise publish; the deadline never vetoes | Full | Kept |
| 5 Traced conditional, clean (arm 4 plus removal) | As arm 4 | Full | Deleted after each decision |

## Settled decisions

- **D1 (arm 2).** Checkpoint at every pausable boundary. A boundary with a progress obligation stays live. The deadline never vetoes. No tracer. This is a new untraced mode; the existing `off` mode keeps its veto.
- **D2 (arm 3).** Three parts run without `ptrace`: the wrapper process as the root of the tool exec (starts the tool, waits, writes the evidence files, records no syscalls); the per-call binding and probe hooks; the per-call export and verifier run. The arm never checkpoints. Arm 4 minus arm 3 is the `ptrace` cost. Arm 3 minus arm 1 is the machinery cost.
- **D3 (arms 1 and 3).** "Never checkpoint" is a policy of the same checkpoint helper and the same runner binary as arms 2, 4 and 5. The old resident runner is not used.
- **D4 (arm 5).** Delete the guest call directory right after the decision at each boundary, before any checkpoint. The host copy of the `syscalls` file and the decision JSON stay. A call that still runs at its boundary is deleted at the next boundary. The tracer and verifier stay staged in every traced arm.
- **D5 (seed state).** Cold for all five arms: the seed files are dropped from the page cache before the replay, as in the original runs.
- **D6 (fresh runs).** All five arms run with one new kit, back-to-back, in one session. The three cold-seed runs already done stay in the report as earlier evidence and are not table cells.
- **D7 (table).** Rows are grouped by resource. Groups: time, snapshot machinery, host CPU, host RAM, guest RAM, snapshot storage I/O. Every group has the same measures in every arm. The same guest probes and the internal PSS sampler run in all five arms.
- **D8 (host RAM breakdown).** The host service charge is split per second from `memory.stat`: anonymous memory, file cache, shared memory, kernel memory. Per-process PSS is reported by role: provider server, registry, ublk daemon, workload VMM, other VMMs, replay driver and helpers. Pressure stall time is reported for memory, I/O and CPU. These parts overlap and are not added.
- **D9 (repetitions).** One run per arm first. Repeat an arm only where a difference is small enough to be run-to-run noise.
- **D10 (comparability).** The table reports observed values. Replies can differ at calls 11, 13, 14 and 15 between arms. Both final oracles must pass in every arm. The table makes no savings score for equal work.
- **D11 (schedule).** The recorded schedule stays: 61 waits, 690 s of waiting per session. No compressed variant in this table.

## Additional settled decisions

- **D12 (snapshot machinery durations).** The snapshot machinery group has median checkpoint time, median restore time and median release time, from the existing lifecycle events.
- **D13 (pressure), revised by the user.** The table has three pressure rows, because the meter already records them: memory stall time in the host RAM group, I/O stall time in the storage I/O group, CPU stall time in the host CPU group. Each as seconds over the session and as a share of the session.
- **D14 (arm 3 evidence).** The wrapper writes an empty `syscalls` file. The verifier then refuses the call, which is expected. The export and verifier work that depends on the trace size therefore stays in the tracer cost (arm 4 minus arm 3). The wrapper's own startup time is measured once in the guest and stated with the table.
- **D15 (run order).** Arms run in the order 1 to 5, back-to-back, in one session, each in a fresh unit, scope and seed copy.
- **D16 (report).** A new report file, `freight-five-arm-report.md`. The earlier reports stay as they are.

## Open items

None. The user asked on 2026-12-01 whether questions remain; the lead had none that block the ticket.

## Consequences

- One new kit pin with five pilot modes. It changes `pilot.py` and `checkpoint.py` and adds a pass-through wrapper program. Developer, tester and reviewer decisions are required before any native run.
- About 15 minutes per arm, about 80 minutes for the set, on the authorized worker.
