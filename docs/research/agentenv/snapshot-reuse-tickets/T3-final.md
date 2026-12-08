# T3 — Held-out comparison and final gate

**Owner:** operator, tester and three Astra researchers. **Depends on:** E2.2; held-out recording available.

Select and pin a qualified held-out recording before scoring. Prefer a distinct trial or workload that was not used to tune the syscall classifier. Coq is optional if a real capture becomes available. Do not use `fix-git` as the scored workload or substitute archived counts for new runs. Match guest execution for the tracer-overhead comparison; record differences from E1's out-of-guest read path. Keep page elision off.

Run four complete-session arms: stock; E1 alone; E1 plus tracing with additional reuse disabled; and E1 plus tracing with qualified additional reuse enabled. In the last two arms, E1 handles eligible immutable reads first; trace the remaining live commands. A single-step fork is only an oracle check. Never credit a shadow-only decision as an actual skipped checkpoint. For each arm record session-wide memory-time, total physical checkpoint writes, end-to-end elapsed time, per-tool latency, progress violations, and the full chain of produced and reused generations. Run separately labeled long Harbor trials only after T1 qualifies their provenance and replay support; do not pool them with ARIES live-origin runs.

**Deliver:** paired memory-time and latency, per-boundary generation and action, skipped writes and physical I/O. Report E2 minus E1, not only E2 minus stock. Distinguish checkpoint avoidance from fewer payload bytes, lower host charge, and usable capacity. Include denominators, oracle coverage, matched-work limits, sham noise, and all false reuse or unknown decisions.

**Final gate:** tester reconstructs counts and timing from receipts. Researchers independently assess correctness, measurement, and rival explanations; exchange written challenges through shared files. Report “inconclusive” if evidence cannot distinguish savings from noise. Do not infer production safety from zero observed false reuse.
