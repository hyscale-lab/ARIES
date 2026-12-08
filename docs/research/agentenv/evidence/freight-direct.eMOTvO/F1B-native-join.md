# F1B — Native fixture receipt adapter: sequence 6 join

**Dependencies:** F1A at `746401ef5be4` (cleared locally). Native kit digest
`341992cf35d53a31ef84933565f7b80178406caf15e02bcc9e2fa9524fac0508` (package bytes
clear). No dependency on a native run.

**Scope:** One new read-only in-guest script
`scripts/snapshot-trace/freight-direct/join.py` and one test file `test_join.py`
beside it, in a new isolated worktree made from `746401ef5be4`. Python 3.9 or
later. Standard library only. No change to `strace`, `fixture`, `verify.py`, the
executor, the replay runner, the frozen kits or any receipt.

## Purpose

On the native worker, after `verify.py` qualifies sequence 6, show that the
trace holds all of these:

1. Exactly one successful one-byte write to the exact `late-out/late` path.
2. The writer is a task that the root task forked directly.
3. The write is after the root terminal.
4. The writer exited with status 7.
5. The marker file holds one byte `x`.

This is gate 18 in `F1-native-v2-rerun-glm54.txt` and D4 in
`F1-native-v2-gate-addendum.md`. The copied verifier does not do this join.

## Acceptance

**Refusal before the join:**

- Refuse unless `STATUS` is an independent normal exit from 0 to 255. `none`
  means no independent completion. Refuse.
- Call `verify.qualify` with the same arguments that the verifier used. Refuse if
  it fails.
- Read the `syscalls` file once with `verify.bounded`. Hash that buffer and
  parse the same buffer. Require equality of its digest with the digest from
  `verify.qualify` and with the digest from the verifier receipt for the same
  call. The receipt digest is the last argument, 64 lowercase hex characters.
  Refuse on a different digest.

**Join:**

- Import the row, terminal and framing helpers from `verify.py`. Do not copy the
  parser. `verify.qualify` joins unfinished and resumed rows inline and exports
  no row iterator. A join loop built from `verify.ROW`, `verify.SIGNAL`,
  `verify.RESUME`, `verify.UNFINISHED`, `verify.CALL` and `verify.complete_call`
  is allowed. It must refuse wherever `verify.qualify` refuses. If the helpers
  are not sufficient for that, stop and report. Do not change `verify.py`.
- Use the root PID from the receipt. Find the root terminal row.
- Find the write rows that meet all of these: a successful result `= 1` with
  length 1, and a file descriptor annotation whose path is the exact marker path
  from the argument. Require exactly one such row, on exactly one task, after the
  root terminal row.
- Require a successful `fork`, `vfork`, `clone` or `clone3` call on the root task
  whose return value is the writer PID.
- Require the writer terminal `+++ exited with 7 +++` after the write row.
- Read the marker path with `verify.bounded`. Require exactly one byte `0x78`.

**Output:**

- On success, one JSON object of at most 16 KiB on stdout, exit 0. Fields: root
  PID, writer PID, name and row index of the fork call, row index of the write,
  row index of the root terminal, row index of the writer terminal, marker byte,
  and the `syscalls` digest. No raw trace text.
- On refusal, a short reason on stderr and a nonzero exit. The reason holds no
  raw trace text.
- Run only with `python3 -B`. `import verify` without `-B` writes `__pycache__`
  into `$ROOT`, because the workload UID owns `$ROOT`. That is residue.

**Tests, test first, in `test_join.py`:**

- Valid join passes.
- Missing writer refuses.
- Wrong parent refuses: the writer PID is not a return value of a root fork
  call, for example a sibling task forked the writer.
- Stale digest refuses.
- Timeout refuses: `STATUS` is `none` with an otherwise valid trace.
- Write before the root terminal refuses.
- Writer exit not 7 refuses.
- Two writers or two matching writes refuse.
- Marker missing, or not one byte `x`, refuses.

**Real-trace control, local arm64:**

- Run the wrapped `late.bash` call with the pinned arm64 tracer and fixture, with
  the same argv and cwd as the kit control. Run `verify.py`, then `join.py`.
  Require a pass. See `F1-native-746401ef-v2-rerun-glm54-work/local-controls.py`
  for the call procedure and `F1-native-746401ef-v2-rerun-glm54/late.bash` for
  the tool.
- Keep the receipt. Remove the raw trace after the control. Do not copy raw
  trace text into the handoff.

## Handoff

Write `F1B-developer-handoff.md` in `/tmp/opencode/freight-direct.eMOTvO` with:
the commit hash, the branch and worktree path, the test commands and results, the
SHA-256 of `join.py`, the real-trace control receipt, and the exact native command
line for D4 in the same form as the verifier command in RUNBOOK section 4. The
line starts with `/usr/bin/python3 -B` and ends with the receipt digest argument.

## Stop

- The real trace shows that the writer is not a direct child of the root task.
  Report the structure with counts only. This changes the F1 expectation.
- The join needs a change to `verify.py`, the tracer, the fixture or the
  executor.
- The real tracer output for the fork, write or terminal rows does not match the
  shapes that the tests assume, and the difference is not in the fixture.

No SSH, worker access, staging, VM launch, checkpoint, skip, push or further
delegation.

## Review correction at `eefb12ad`

The independent review cleared the commit with three items to correct:

- `walk` must run `verify.complete_call` on each joined unfinished and resumed
  row, as `verify.qualify` does. Add a regression with a damaged resumed row,
  for example `<... write resumed>) = 1 junk`. Give the same refusal that
  `qualify` gives for that row.
- For a split call, use the entry row, not the resume row, for the fork row
  index and the write row index, and for the "after the root terminal" test.
  The receipt may also hold the resume row index.
- Count matching writes in the whole trace, before and after the root terminal.
  Require exactly one in the whole trace, and require it after the root
  terminal. A matching write before the root terminal refuses. Add a
  regression: the root writes the marker before its terminal, then the late
  write follows.

Not changed: the x86 fork row. If the guest libc uses `clone3`, the row can
differ from the arm64 control. A different shape refuses. That is fail-safe.
Record it as a native risk, not as a code change.
