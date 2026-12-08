# T3 — Independently test and review the pin

**Dependencies:** I2 handoff. **Scope:** Tester and reviewer check the same immutable change independently. Local checks only.

**Acceptance:**
- Rebuild from the manifest. Check direct argv placement and all F1 contracts against the integration. Reject a missing initial exec followed by a captured write and a later successful exec on the same task.
- Test both mapping calls and both shared types, anonymous, failed, private and read-only cases. Reject a missing offset. Reject unterminated FD annotations for numeric and unknown returns. Retain intact write veto, valid unknown-return control, and candidate/veto controls for frozen effect tests.
- Damage, swap, replay, truncate and exceed bounds on fixture receipts. Reject incomplete descendant coverage, missing terminal proof and residue. Verify scope labels and that stale evidence cannot authorize any transition.
- Exercise candidate plus running tool, owed progress and a deadline expiring after Consider. Check independent live deferral. Test shadow publication, execute-only release, wrong owner, changed catalog, wrong-arm restore, repeated skips and final oracle guard.

**Handoff:** Separate tester log and reviewer findings, rebuilt hashes, fixture inputs and expected/actual outcomes. State which facts still need native evidence.

**Stop:** Any blocker, mismatch or missing negative control. Return to I2; repeat affected checks on the new pin.
