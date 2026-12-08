# F1 — Qualify the direct path

**Dependencies:** None. Requires separate clearance for the pinned native probe. **Scope:** One minimal fixture under the original Freight runtime policy. Compare unwrapped execution with direct parent-child `strace -f` inside `runc exec`. No checkpoint or skip.

**Acceptance:**
- Record executable availability, tracer version/digest, image, runc, credentials, capabilities, seccomp, mounts and namespace settings. Do not change policy. Preserve exact argv, shell/login flag, cwd, environment and stdin.
- Bind a fresh call nonce, sequence, VM generation and boot identity to tracer and root task lifetimes. Establish independently that tracing covered the initial successful exec before tool user code. Correlate that exact transition with the exported record. A later exec, pathname match or first visible line cannot substitute. Confirm a descendant write and descendant exit. Check a denied launch does not run the tool.
- Use a fresh bounded per-call trace file separate from both reply streams. Bind it to the actual tracer, task and call; check completeness, byte counts, limits, digest and terminal status. The trusted Freight workload is assumed not to modify evidence it can access. This is not tamper-proof evidence. Reject observed tampering or contamination.
- Compare exact stream bytes and normal completion outcomes with stock. Include a parent that exits before its background child. Allow longer waits and delayed delivery, including a wait for the descendant. Record changes in reply order or running/terminal responses. Do not kill legitimate descendants to obtain a pass. Freeze generous finite infrastructure timeouts with an outer watchdog. Test cancellation and timeout refusal locally; native cancellation parity is not an acceptance gate.
- Prove drain, observer exit and residue removal before accepting successful evidence. If a native call is canceled or times out, notify the lead immediately, abort the arm, keep partial evidence separate from accepted evidence, and verify owned cleanup. The lead notifies the user without waiting for cleanup. An expired host watchdog does not prove the guest stopped or authorize a checkpoint.

**Handoff:** Exact package and policy manifests, stock/wrapped case pairs, identity and negative-control receipts, evidence protection rationale, teardown proof and pass/block matrix.

**Stop:** Policy denial, missing tracer, ambiguous initial exec, invalid evidence, lost output or exit status, changed workload progress, or unverified cleanup blocks actual skip. A longer wait or later reply alone does not. Preserve failure. No policy relaxation, exposed private trace root or outer handshake.
