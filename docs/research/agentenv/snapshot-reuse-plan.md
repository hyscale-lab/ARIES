# Plan: reuse the latest VM snapshot at tool boundaries

**Decision:** run two sequential experiments. E1 proves reuse for a narrow set of operations by controlling where they run. E2 tests whether tracing live guest executions identifies additional opportunities. Both concern whole-snapshot reuse, not page elision. Use the stock writer throughout. See the [glossary](GLOSSARY.md).

## Decision at a boundary

Track the session's latest published snapshot `S` and whether the current state can still be represented by `S`. Start from `S0`. A tool can start from `S` even when it will modify state: the decision after its predecessor determines its starting point. Do not predict the next tool's effects to decide the preceding boundary.

| Step | Starting snapshot | Established effect | Action after the step | Latest snapshot |
|---|---|---|---|---|
| 1 | S0 | Read only | Reuse S0 | S0 |
| 2 | S0 | State changed | Publish S2, with S0 as parent | S2 |
| 3 | S2 | Read only | Reuse S2 | S2 |
| 4 | S2 | State changed | Publish S4, with S2 as parent | S4 |

This example assumes pausing is allowed and both read steps meet the experiment's eligibility rule. It requires **two new checkpoints**, excluding S0. Step 3 must see the state written by step 2. Step 4 must start with that same state.

1. If progress is required or pause permission is unknown, **stay live**. Carry all unresolved effects forward. Never roll back to `S` just because the next step is a read.
2. If pausing is permitted and reuse is established, **reuse `S`**. Do not publish a checkpoint or advance the latest-snapshot pointer.
3. Otherwise, **checkpoint the current VM** before releasing it. Advance `S` only after coherent publication succeeds. If publication fails, retain the current state or report a recovery failure; do not silently resume from the stale parent.

Preserve file contents and exposed metadata, shared state, pending notifications, IPC and required background progress. PID allocation, CPU accounting and cache warmth alone are outside the correctness contract. Measure their performance effects. A file-only rollback or newer-disk/older-RAM combination is not an experiment arm.

## Workload and evidence

Retain the recorded ARIES `fix-git` runs as unscored compatibility evidence. All nine groups were ineligible in both arms; do not run the planned scored repetitions. Select a workload with a qualified reuse opportunity before claiming savings. Use the four-step artifact, pipe and watcher fixtures as correctness controls, not workload samples. Retain the existing [fix-git measurements](fix-git-zero-page-results.md) as context, not as the control for this experiment.

Use identical recordings, request clocks, parents, progress contracts and recovery obligations across arms. Compare at completed tool groups, not individual sandbox RPCs. When grouping is uncertain, report the uncertainty and do not use the boundary for a positive reuse decision. Preserve completed tool replies outside the VM in every arm. Do not replay real external side effects twice; use isolated continuations and controlled peers.

**Full-session scope:** The four-step example is a correctness test, not the performance experiment. From a common S0, each arm replays the complete recording through its final wait and output checks. Evaluate every boundary. Within an arm, use its own evolving published lineage; never reset to the stock parent after each step. Reuse can change the size and cost of later checkpoints. Compare whole-session totals as well as individual boundaries.

**Longer workload candidates:** The Harbor manifest at ARIES `e4b4a5c` contains 38 distinct tasks and 190 trial IDs. Qualify `freight-dispatch-shift` first for a full stock replay and later E2 shadow measurement. Its 15 groups run unrestricted commands, so it has no E1 immutable reads. Keep `nextjs-performance` as a candidate for the stay-live control; most groups have outstanding handles and its runtime is not yet staged. Both source pairs passed hash and loader checks. Verify the runtime, companion services, pause contracts and output oracle before native scoring. Keep Harbor-origin results separate from ARIES live-origin results. Coq is an optional held-out live workload only once a suitable recording exists. Do not treat archival times as new measurements or reinterpret guest reads as immutable artifact requests.

## Ticket order and gates

1. [T1: Pin workloads, boundaries and measures](snapshot-reuse-tickets/T1-contract.md) and [T2: Build and challenge the continuation oracle](snapshot-reuse-tickets/T2-oracle.md).
2. [E1.1: Implement conservative reuse](snapshot-reuse-tickets/E1.1-flag.md), then [E1.2: Run stock versus E1](snapshot-reuse-tickets/E1.2-measure.md). Publish E1 results and limitations before starting E2. No savings is a valid result.
3. [E2.1: Trace and classify live guest calls](snapshot-reuse-tickets/E2.1-trace.md), then [E2.2: Challenge the additional candidates](snapshot-reuse-tickets/E2.2-challenge.md).
4. [T3: Held-out comparison and final gate](snapshot-reuse-tickets/T3-final.md). Report performance separately from evidence about correctness. A finite replay cannot prove an unrestricted syscall-based policy safe.

For implementation, assign a developer, independent tester and reviewer per change. The operator owns SSH runs. Use shared private handoff files for questions and evidence. The final research review uses three independent Astra agents followed by written cross-review. This plan does not authorize a production reuse policy.
