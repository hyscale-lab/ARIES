# F1B — Developer handoff: native fixture receipt adapter

**Status:** done, with the three corrections of the review at `eefb12ad` applied. No stop
condition occurred. No SSH, worker access, staging, VM launch, checkpoint, skip, push or
further delegation occurred.

## 1. Result

| Item | Value |
| --- | --- |
| Commit | `061b257419b6b913c50c05672e734a73678ded51` (`fix(replay): refuse a second Freight marker write and damaged resumes`) |
| Parent | `eefb12ad5e3c3932c596711dd61f304c25d6761e` (the reviewed commit, parent `746401ef5be4`) |
| Branch | `experiment/freight-f1b-native-join` |
| Worktree | `/home/user/ntu/aries/.worktrees/freight-f1b-native-join` (clean, kept for tester and reviewer) |
| `join.py` SHA-256 | `d675d485d684299d37db75898d5f24a1f68c092ffd32fd6c857dbf913ef44b50` |
| `test_join.py` SHA-256 | `6ea79698d8dbff6dcd770044600de43e513e7d66ed49a676ef237136aa87bf09` |
| `verify.py` SHA-256 | `3648b2e32abdc943faf6b74b26f6181d61baebe98a86cb4c58909d4352716740` (unchanged, equal to the kit pin) |

The branch changes two files only: `scripts/snapshot-trace/freight-direct/join.py` and
`scripts/snapshot-trace/freight-direct/test_join.py`. Neither commit holds a trailer.
The F1A worktree, the frozen kits and every receipt are unchanged.

## 2. What `join.py` does

`join.py CALL NONCE SEQ GENERATION BOOT ORIGINAL STATUS MARKER DIGEST` is a read-only
in-guest script. Standard library only. Python 3.9 syntax (checked with
`ast.parse(feature_version=(3, 9))`).

1. It calls `verify.qualify` with the same arguments that the verifier used. A `STATUS`
   of `none`, a non-integer, or a value outside 0 to 255 refuses.
2. It reads `syscalls` once with `verify.bounded`. It hashes that buffer and parses the
   same buffer. The buffer digest must equal the digest from `verify.qualify` and the
   last argument, the digest of the verifier receipt for the same call. The last argument
   must be 64 lowercase hex characters.
3. The join loop `walk` is built from `verify.ROW`, `verify.SIGNAL`, `verify.RESUME`,
   `verify.UNFINISHED`, `verify.CALL`, `verify.TERMINAL`, `verify.delimiter_end` and
   `verify.complete_call`. It has the control flow of `verify.qualify`: a joined
   unfinished and resumed row goes through `verify.complete_call`. It refuses wherever
   `verify.qualify` refuses, with the same reason. A row index is the line number in
   `syscalls`, counted from 0. A split call reports its entry row.
4. It counts the rows that are `write(<fd><MARKER>, …, 1) = 1` in the whole trace, before
   and after the root terminal. It requires exactly one. That row must be after the root
   terminal row. Its task must be the return value of exactly one `fork`, `vfork`,
   `clone` or `clone3` call on the root task. The writer terminal `+++ exited with 7 +++`
   must follow the write row.
5. It reads `MARKER` with `verify.bounded(path, 1)`. The file must hold one byte `x`.

On success it prints one JSON object (about 300 bytes) and exits 0. On refusal it prints
a fixed reason on stderr and exits 1. No reason and no field holds trace text.

Refusal reasons of the join step: `Expected exactly one write to the marker`, `The write
to the marker is not after the root terminal`, `Writer is not a direct child of the root
task`, `Writer did not exit with 7 after the write`, `Marker is missing or not a one-byte
file`, `Marker is not one byte x`. The other reasons come from `verify.py`.

## 3. Review correction at `eefb12ad`

1. **`complete_call` on each joined row.** `walk` now has the fall-through of
   `verify.qualify`: after a resume join, the row goes through `verify.CALL` and
   `verify.complete_call`. Regressions in `DAMAGED`: a damaged resumed row (`) = 1 junk`
   after the resume) and a resumed row with an unbalanced delimiter. The parity test
   now also requires that `join.walk` and `join.join` give the same reason text as
   `verify.qualify` for each of the twelve damaged traces. For that, `walk` gives the
   separate `Empty syscall resume` reason of `verify.qualify`.
2. **Entry row for a split call.** `walk` keeps the entry row index of each unfinished
   row and yields it for the joined row. The fork row index, the write row index and the
   "after the root terminal" test use that row. Regression: the split test expects the
   entry rows. A second regression has a split write with its entry row before the root
   terminal and its resume row after it. It refuses. The receipt does not hold the
   resume row index (the review made it optional).
3. **Whole-trace count.** The join counts matching writes in the whole trace, requires
   exactly one, and requires it after the root terminal. Regression: the root writes the
   marker before its terminal, then the late write follows. It refuses with `Expected
   exactly one write to the marker`.

Not changed: the x86 fork row. See section 9.

## 4. Tests (written first)

Seams under test: the function `join.join(call, identity, executable, status, marker,
digest)`, the join loop `join.walk` (the ticket requires its refusal parity), and the
command line of `join.py`. For the correction, the new tests were red on `eefb12ad`
(13 failures), then green.

```sh
cd /home/user/ntu/aries/.worktrees/freight-f1b-native-join
python3 -B scripts/snapshot-trace/freight-direct/test_join.py
PYTHONPATH=scripts/snapshot-trace python3 -B -m unittest discover -s scripts/snapshot-trace
```

Results on `061b2574`:

- `test_join.py`: **16 tests, OK.** They cover the nine cases of the ticket and the three
  corrections, plus: the trace changed after `qualify`; an invalid receipt digest; the
  command line (receipt on stdout, reason on stderr, nonzero exit); no bytecode residue
  without `-B`.
- Existing snapshot-trace suite: **33 tests, OK, 1 skipped.** `unittest discover` does not
  enter `freight-direct/` (no `__init__.py`), the same as for `test_direct.py`.

Mutation check, on temporary copies outside the worktree. Each of these 15 mutations
broke at least one test: no `complete_call`; resume row index in place of the entry row;
no "after the root terminal" check; count after the root terminal only; merged resume
reason; no bytecode guard; no `SIGNAL` branch; no `verify.qualify` digest leg; no digest
format check; no pending-row check; no argument digest leg; no root-parent condition on
the fork; no writer terminal check; no marker content check.

The tests use fabricated call directories. They need no tracer binary.

## 5. Real-trace control, local arm64 (repeated on `061b2574`)

```sh
cd /tmp/opencode/freight-direct.eMOTvO
python3 -B F1B-local-control.py \
  /home/user/ntu/aries/.worktrees/freight-f1b-native-join \
  /home/user/ntu/aries/.worktrees/freight-f1a-tracer-output/.cache/f1a/combined-arm64/strace-6.8/src/strace \
  /home/user/ntu/aries/.worktrees/freight-f1a-tracer-output/.cache/f1a/release-arm64/fixture \
  /tmp/opencode/freight-direct.eMOTvO/F1-native-746401ef-v2-rerun-glm54 \
  /tmp/opencode/freight-direct.eMOTvO
```

The script runs the wrapped `late.bash` call with the pinned tracer (`d7a4ad9a…`), with
the same argv and cwd as the kit control. It then runs `verify.py` and `join.py` as
separate `python3 -B` processes. It writes `F1B-local-control.json`, removes the raw
trace and the temporary directory. The receipt file is the same text as below.

Observations, counts only:

- The tracer, fixture, kit `SHA256SUMS` (`341992cf…`) and the `verify.py` pin matched.
- The tool reply was exit 23, the exact stdout and stderr bytes, and marker `x`.
- `verify.py` qualified the call: exit 23, drained, 51948 trace bytes, 0 diagnostic bytes.
- `join.py` passed. The writer is the return value of one `clone` call on the root task.
  The root made 2 `clone` calls and 0 matching writes before its terminal. The trace has
  4 tasks, 548 rows, 2 signal rows and 139 unfinished rows, so the resume join ran on real
  rows. The fork row and the write row are not split entries in this trace. 18 rows are
  between the root terminal and the write.
- `join.py` refused `STATUS=none`, a stale digest, an uppercase digest, and another
  marker path. Each refusal gave exit 1, 0 stdout bytes and a fixed reason.
- No `__pycache__` was in the source directory after the run.

Shape of the real rows. The fork row, the root terminal row and the writer terminal row
have the shapes that the tests assume. The write row differs in one part: the tracer
elides the buffer argument (an empty quoted string, then three dots). The first test
fixture assumed a quoted `x`. That difference was in the fixture, so the fixture rows use
the real shape. `join.py` does not read the buffer argument, as the ticket specifies.

Receipt:

```json
{
  "scope": "local arm64 only; same argv and cwd as the kit control (F1-native-746401ef-v2-rerun-glm54-work/local-controls.py paired)",
  "source_commit": "061b257419b6b913c50c05672e734a73678ded51",
  "join_sha256": "d675d485d684299d37db75898d5f24a1f68c092ffd32fd6c857dbf913ef44b50",
  "verify_sha256": "3648b2e32abdc943faf6b74b26f6181d61baebe98a86cb4c58909d4352716740",
  "bytecode_residue_after_run": false,
  "python": "3.12.3",
  "pins": {"tracer": true, "fixture": true, "verify_matches_kit": true, "kit_sums": true},
  "argv_sha256": "7db96cc454478139fbe2313ef19d938a1eddf47957d47b4895e4c71e3ac3c717",
  "reply": {
    "exit": 23,
    "stdout": "4100420a",
    "stderr": "7374726163653a20746f6f6c007374646572720a",
    "marker_at_reply": "78",
    "marker": "78",
    "reply_after_s": 16.087
  },
  "verifier_receipt": {
    "tracer": [63653, 46202030],
    "root": [63656, 46202030],
    "exit": 23,
    "drained": true,
    "files": {
      "syscalls": {"bytes": 51948, "sha256": "e3ba2c4f4599e662e3f41477a2e71a48d67ee65aba72e875e1abd87201b0a91b"},
      "diagnostics": {"bytes": 0, "sha256": "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"},
      "receipt": {"bytes": 213, "sha256": "9a5bd36e6723b1c6c5bd18f92437e8d31761320fe572d9e9e7931f0db73e2b88"}
    }
  },
  "join_receipt": {
    "root": 63656,
    "writer": 63668,
    "fork_call": "clone",
    "fork_row": 196,
    "write_row": 542,
    "root_terminal_row": 523,
    "writer_terminal_row": 547,
    "marker_byte": "0x78",
    "syscalls_sha256": "e3ba2c4f4599e662e3f41477a2e71a48d67ee65aba72e875e1abd87201b0a91b"
  },
  "refusals": {
    "timeout_none": {"exit": 1, "stdout_bytes": 0, "reason": "No independent normal exit"},
    "stale_digest": {"exit": 1, "stdout_bytes": 0, "reason": "Stale syscalls digest"},
    "invalid_digest": {"exit": 1, "stdout_bytes": 0, "reason": "Invalid receipt digest"},
    "other_marker_path": {"exit": 1, "stdout_bytes": 0, "reason": "Expected exactly one write to the marker"}
  },
  "shapes_match_tests": {"fork": true, "write": true, "root_terminal": true, "writer_terminal": true},
  "counts": {
    "rows": 548,
    "signal_rows": 2,
    "tasks": 4,
    "root_fork_calls": 2,
    "root_fork_call_names": ["clone"],
    "unfinished_rows": 139,
    "rows_between_root_terminal_and_write": 18,
    "fork_row_before_root_terminal": true,
    "fork_row_is_split_entry": false,
    "write_row_is_split_entry": false,
    "root_matching_writes_before_terminal": 0,
    "writer_distinct_from_root": true
  },
  "passed": true,
  "temporary_directory_removed": true
}
```

## 6. Stop conditions

None occurred.

- The writer is a direct child of the root task on the real trace.
- The join needs no change to `verify.py`, the tracer, the fixture or the executor.
- The fork and terminal rows agree with the tests. The write row differs only in the
  elided buffer argument, which was a fixture difference (section 5).

## 7. Native command line for D4

Same form as the verifier command in RUNBOOK section 4. The second line starts with
`/usr/bin/python3 -B` and ends with the receipt digest argument.

```bash
"$AENV" exec "$VM" runc exec --cwd /workspace zb-workload \
    /usr/bin/python3 -B "$ROOT/join.py" "$ROOT/call-$SEQ-$NONCE" "$NONCE" "$SEQ" 1 "$BOOT" "$ORIGINAL" "$STATUS" "$ROOT/late-out/late" "$DIGEST"
```

- `$SEQ` is `6`. `$ORIGINAL`, `$STATUS` and `$BOOT` are the same values that the D3
  verifier call used. `$STATUS` is the independent CLI `ExitCode`, expected `23`. Do not
  pass a value from the tracer.
- `$DIGEST` is `files.syscalls.sha256` from the stdout JSON of the D3 verifier call for
  the same call. The host spool holds that stdout. Read it on the host, for example:
  `DIGEST=$(python3 -c 'import json,sys; print(json.load(sys.stdin)["files"]["syscalls"]["sha256"])' < "$VOUT/stdout")`.
- Run D4 after D3, in the same owned boot and generation. The sequence 6 marker must
  still be in `late-out`.
- Require one JSON object of at most 16 KiB on stdout, no stderr byte, and exit 0. Any
  other outcome is a refusal. Record the receipt and the counts only. Do not export
  trace text.
- Staging (C1): `join.py` bytes at `d675d485…`, mode `0400`, beside `verify.py` in
  `$ROOT`. Always with `/usr/bin/python3 -B`.

## 8. Limits of this handoff

- Local arm64 only. No native x86 run occurred. The guest Python must be 3.9 or later.
- `join.py` does not read the buffer argument of the write row, by design. The marker
  file proves the byte `x`.
- The evidence is not tamper-proof (see the addendum, section 5). The digest argument
  binds the join to the bytes that the verifier digested. The D6 contamination rule
  still applies before the call.

## 9. Native risk: the fork row on x86

The arm64 control shows `clone(child_stack=NULL, flags=…, child_tidptr=0x…) = <PID>`.
If the guest libc on the native x86 worker uses `clone3`, the row can differ from that
shape. `join.py` accepts a `clone3` row only when its result is the writer PID and its
framing passes `verify.complete_call`. A different shape refuses with `Writer is not a
direct child of the root task`. That is fail-safe: the refusal stops the gate, it does
not pass it. This is a native risk to record, not a code change. If it occurs on the
native run, the real row decides the next step, and the lead reviews it.

## 10. Files of this handoff

- `F1B-developer-handoff.md` (this file)
- `F1B-local-control.json` (receipt of the control on `061b2574`)
- `F1B-local-control.py` (the control script; it does not read or change the source
  worktree, the F1A worktree, the kit or any receipt)
