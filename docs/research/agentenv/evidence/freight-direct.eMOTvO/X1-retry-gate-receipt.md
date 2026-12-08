# X1 retry: native gate blocked

## Result

The local parser regression passed all seven tests in `test_verify_direct.ArrowTest` and `test_live_trace.DirectTraceTest`. The tests cover the real `clone3` and resumed socket arrow forms, unfinished/resumed joins, malformed rows, and the direct trace classification checks. Both local kit manifests passed `sha256sum --quiet -c sha256sums`.

No new native arm started. There was no new native cancellation or timeout. The read-only [preflight](X1-retry-preflight.md) found no live X1 service or VM. The previous S1 teardown log records `CHECK-PASS` and closure at `08:06:57.857907386Z`. The eight stock PIDs and start ticks match the F1 receipt.

## Blocking timeout path

In the pinned prototype, `scripts/snapshot-trace/live_boundary.py:418–424` applies a 120 s timeout to native guest commands. At lines 486–516, the handler catches `subprocess.SubprocessError`, which includes `TimeoutExpired`. It records the export or verifier timeout as unusable evidence and returns a decision. A normal tool reply leaves both reply-derived flags true. The pause and deadline checks in `checkpoint.py:332–353` and `checkpoint.py:435–446` can then permit another transition or continuation. The experiment requires the arm to abort on a native timeout before another tool or checkpoint transition.

The matched pilot supports both direct modes and runs both oracles (`kit/pilot.py:68–82`). The only small native skip/restore fixture found uses `optimistic-execute` with the outer observer (`live_native_fixture.py:145–168,200–209`). It does not exercise the pinned direct tracer or verifier. The older `release-pin-unsafe` prefix nominates a fixed call, so it cannot qualify this gate.

## Other checks on the existing path

- `live_boundary.py:495–510` checks the verifier's terminal and drain evidence against the exported trace digest and size. Lines 475–484 derive `observer_drained` and `residue_removed` from the normal reply. The guest call directory stays in place. The flags do not prove independent teardown or file removal.
- `checkpoint.py:430–471` binds the transition to the current source, generation, snapshot and nonce. It rechecks progress and the original next-request deadline before release.
- `checkpoint.py:525–573,682–724` checks source VMM exit, API absence and unchanged catalog hashes. It requires the same-arm snapshot and a fresh VM for restore. These are source checks. X1 produced no native proof of a release or restore.

## Retained S1 evidence

S1 run `5f319cdf…` used the earlier verifier. It is not a matched result on the X1 verifier pin. It completed 15 calls and 61 waits. Both oracles passed. It measured 768 s for replay and 831 s in total. It recorded 53 guest memory points, 766 host samples and 59 host cuts.

S1 verdicts by sequence: 1, 6, 7 and 15 were candidates; 2–5 had carried live effects; 9 and 10 had concrete effects; 11, 13 and 14 had unqualified observations. Sequences 8 and 12 had no trace decision. The separate boundary gate ruled out sequence 1 because it had no same-arm publication and sequence 15 because it was the final oracle boundary. Sequences 6 and 7 reached the shadow candidate branch. This does not establish a legal opportunity in a fresh execute arm.

The retained dispatch records map traces to calls. All dispatches report `Exec` and `exec_command`. These labels do not identify read, write and edit as separate operations. Bound traces for sequences 9 and 10 confirm file changes. Sequence 9 shows file data, truncate-or-create, and metadata-or-name changes. Sequence 10 also shows creation. No read/write/edit syscall inventory was assigned from those labels. The F1 receipt separately verifies a descendant `write` after the traced root exited, in a fixture.

No matched X1 release, restore, reply parity, latency or snapshot I/O measurements are available. X1 guest memory, host service charge, VMM PSS and file residency are unavailable. These values are not zero.
