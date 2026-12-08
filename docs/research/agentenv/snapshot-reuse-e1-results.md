# E1: reuse the latest snapshot

**Result:** Native Firecracker restored `S2` for step 4 without creating `S3`. This validates the explicit snapshot-artifact operation. It does not validate replacing guest file reads or establish a performance benefit.

## Native mechanism

On `c4ef397`, the four steps returned `old`, `old`, `new`, and `new`. Steps 1 and 3 read an immutable, branch-owned artifact from the latest published generation. Step 2 wrote `new` and published `S2`. Step 4 restored `S2`, read `new`, wrote `end`, and published `S4`. A separate validation VM restored `S4` and read `end`. The run made two new checkpoints, excluding preparation of `S0`.

The pre-save failure retained the dirty live VM. A later checkpoint from that VM preserved `new`. The post-save failure left the branch pointer unchanged, rejected the stale artifact read, refused to restore the stale parent, and exited with a failure. The provider had created a distinct child, but the branch did not adopt it.

**Sources:** Local private handoffs `operator-to-lead-tester-reviewer-c4ef397-native.txt` and `c4ef397-controls-and-sessions.json` in `/tmp/opencode/team.lQMPNH/`. Independent reviewer confirmed the results. The obsolete-generation request after successful publication remains a regression test, not a separate native result.

## Workload result and next experiment

Both unscored `fix-git` replays completed all 17 RPCs and passed both fresh verifier tests. All nine tool groups stayed live. Neither arm authorized snapshot reuse or skipped a checkpoint. Scoring was canceled because both arms would take the same actions. There is no measured memory, I/O, or latency benefit for E1.

Freeze the E1 comparator at `e72c342`, which adds a result-checker fix without changing the native fixture. Run E2 in shadow mode first. Its opportunity counts do not represent saved checkpoints. The native Freight stock replay must qualify before its results can enter an E2 comparison. See the [experiment plan](snapshot-reuse-plan.md).
