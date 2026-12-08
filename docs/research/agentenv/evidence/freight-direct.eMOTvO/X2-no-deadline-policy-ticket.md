# X2 — Remove the next-request deadline veto from direct Freight

**Base:** ARIES `experiment/freight-i2-lite-direct` at `9fbc1a0`. The frozen X1 kit is `/tmp/opencode/x1-execute.yd81T2/kit`. Use a new isolated worktree. Preserve X1 and its receipts.

**Scope:** Change only the experimental direct-shadow and direct-execute policy. Remove the elapsed next-request deadline veto at initial consideration and just before a transition. Preserve the recorded deadline in receipts and preserve the original schedule. Do not remove the test for the existence of a next request or the final-checkpoint exception. Keep other modes on their current policy.

**Acceptance:**

- An idle direct-shadow boundary with a due request still uses normal stock publication. An idle direct-execute candidate with a prior same-arm publication still qualifies for release even when the next request is due. An idle noncandidate uses stock publication. An independent progress veto keeps the VM live in both direct modes.
- Keep the trace rule, tool completion requirement, ownership, same-arm lineage, no-publication proof, final oracle publication, and tool and lifecycle timeouts. Keep the approved diagnostic-timeout exception.
- Change the existing overlay at the two checks in `checkpoint.py`. Inspect the Go runner's skip validation and replay clock. Leave the runner binary unchanged if no Go change is needed. No new option, refactor, helper, classifier change, or permanent test file required.
- Use a focused test first in a private temporary directory. Exercise both checks with an elapsed deadline and a live-progress veto. Confirm old modes still respect the deadline. Run relevant existing checkpoint tests.

**Handoff:** Commit, worktree path, changed file and short diff, test commands and results, hash of the assembled `checkpoint.py`, and instructions to build a fresh kit from X1. Use the commit skill. No worker access, launch, or push.

**Next stages:** Independent tester and reviewer check the exact pin. The separate operator runs one native shadow and execute pair with the same changed kit on independent seed copies. No fixed-call skip. Preserve all 15 calls, 61 waits, both oracles and exact reply comparisons. The new report uses verified transition outcomes and includes timing, guest memory, host service charge where available, VMM PSS, file residency, snapshot I/O, and the previous resident and stock references.
