# T2 — Build and challenge the continuation oracle

**Owner:** developer; independent tester and reviewer. **Depends on:** T1 contract.

From the same latest parent, run the actual step and retain its result in the harness. Compare continuation from the actual post-step VM with continuation from the proposed reusable parent. Match requests, clocks and isolated inputs. Inspect next replies, later dependent steps, final artifacts, notifications and progress deadlines, not only the task's final reward. Run an actual-state versus actual-state control to identify nondeterministic observations.

**Gate:** a forced stale restore must reveal a changed file, an advanced shared offset or drained pipe, and a queued notification. A timed watcher must distinguish delayed progress from eventual success. A clean immutable read must agree across continuations. Preserve raw divergences; unresolved results are unknown. Oracle-only forks and probes stay outside timed performance arms.
