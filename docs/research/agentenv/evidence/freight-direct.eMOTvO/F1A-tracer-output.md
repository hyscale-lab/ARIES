# F1A — Separate tracer evidence from tool replies

**Scope:** Local qualification of a minimal patch to pinned `strace` 6.8. Depend on the source and local reproduction in [the F1 handoff](F1-operator-reopen.md). Use an isolated ARIES worktree and keep the upstream archive, replay executor, and frozen runs unchanged. This ticket does not authorize a native run.

**Acceptance:**
- Trace the original command as a direct child. Preserve argv, cwd, environment, stdin, stdout, stderr, and normal exit status. Do not add a tracee shell trampoline. Keep tracer diagnostics and kernel exec evidence on a separate output from both tool streams. Close tracer-only descriptors before tool exec.
- Emit bounded evidence that binds the initial kernel exec stop to the exact tool task and its syscall record. A later same-path exec must not stand in for the first. Verify success, denied start, and descendant write and exit locally. Preserve the cancellation divergence in the prior handoff. Exact cancellation parity is out of scope; show that cancellation, a timeout, or a signaled or incomplete capture cannot qualify a skip. Do not change signal forwarding or cancellation under this ticket.
- Use one fresh trace per call. Apply the trusted-workload assumption from F1. Preserve bounded output and mark any truncation, missing terminal evidence, or malformed frame invalid. Allow delayed replies and use finite watchdogs. Preserve cleanup and do not kill legitimate descendants to pass.

**Handoff:** Exact upstream input hash, patch and build commands, isolated commit, static amd64 pins, reproducible checks and results, and minimal native F1 command proposal. List properties that need native proof.

**Stop:** No verified initial exec, mixed reply streams, or a needed change to permissions, the executor, or normal workload behavior. Keep I2 on hold until F1 passes. Any eventual native cancellation or timeout must follow the immediate reporting and abort rule in `PLAN.md`.

**Review correction at `3d9e3cbc02aa`:** Verify complete framing of interior syscall records and match each resumed record to the unfinished record for the same task and syscall. Reject a bare `write(`, unpaired resumes, and incomplete records even if the task exited normally. Add same-length damaged-row controls so the byte-count check cannot account for the refusal. Preserve valid restart and unknown-result records, the initial exec witness, and the original cancellation rule. Keep native staging on hold until independent rechecks pass.

**Review correction at `5ec33f43`:** Reject unbalanced syscall result annotations. In the same-length negative control, replace `-1 EIO (I/O error)` with `-1 EIO (I/O erro))` without changing the receipt, byte count, exec, or terminal record. Preserve valid errno descriptions, restart records, and unknown results. Reuse the existing delimiter check where practical. No executable or native scope change.

**Tester correction at `5ec33f43`:** Reject an unfinished entry that already contains a complete syscall result. Regression: `getuid() = 0 <unfinished ...>` followed by an empty `<... getuid resumed>` on the same PID must refuse despite matching identifiers and byte count. Verify each half as well as the joined record; preserve valid interrupted and interleaved output from the pinned tracer.

**Native kit review:** The denied-exec control produced a nonempty diagnostics file with a zero count in its receipt. Determine whether any normally completed call can qualify with a wrong diagnostic count or an unchecked output limit. Keep denied starts as explicit refusals. If the mismatch is confined to denied starts, record that limit and require a native negative control that does not depend on the mismatched count. If it can affect qualified captures or output bounds, correct it and add a regression before native staging. See `F1-native-review-request.txt:23–28`.
