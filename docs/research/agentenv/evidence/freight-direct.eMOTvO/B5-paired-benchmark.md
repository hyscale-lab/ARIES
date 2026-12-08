# B5 — Run one frozen Freight pair

**Dependencies:** N4 passes; separate authorization for full pair. **Scope:** One traced stock/shadow control and one traced actual-skip treatment from independent copies of the same pinned seed. Freeze order and rule before opening results.

**Acceptance:**
- Use identical recording, launch policy, trace, probes, accounting and oracle contract. Preserve all 15 requests and 61 waits, including final wait. Join request, dispatch, reply, passive progress, feed, publication, release and restore by arm and call. Preserve timing guards. No call-number selections, schedule compression or rule tuning.
- Capture exact intermediate stdout/stderr/status, running state, first difference and both final checks per arm. Verify original final inspection and `/workspace/dispatch` digest plus independent operator oracle per `docs/research/freight-release-pin.md:150–162`. Preserve required final publication.
- Retain each decision and reason; count observed, eligible, candidate, vetoed, deferred, published, actually skipped and restored boundaries. Join actual releases to same-arm restore receipts. Zero eligible skips is a result.
- Align guest memory and cache with host VMM/cgroup memory and cache at common phase cuts. Keep them separate. Record checkpoint logical/differential bytes, startup pack, device read/write bytes, request-to-first output and true reasoning-gap latency where observable. Record units, clocks, missing samples, tracing cost and lifecycle durations. Higher latency is an outcome, not a gate.

**Handoff:** Frozen manifest/order, seed and initial-state evidence, raw per-arm receipts, accounting series, oracle outputs, first divergence, cleanup and completeness index.

**Stop:** Invalid binding, uncertain release, missing restore lineage, failed continuation, ownership loss, cancellation or timeout. Notify the lead immediately if a call is canceled or times out. The lead notifies the user without waiting for cleanup. Abort the affected arm, verify owned cleanup, and preserve partial results and the first failure. Do not retry for a favorable candidate.
