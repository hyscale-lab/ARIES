# F1B tester verdict

**Result: PASS**

**Commit:** `eefb12ad5e3c3932c596711dd61f304c25d6761e`  
**Parent:** `746401ef5be4efc7a8e84c9333d5e5dfde05102d`  
**Branch:** `experiment/freight-f1b-native-join`  
**Worktree:** `/home/user/ntu/aries/.worktrees/freight-f1b-native-join`

The commit has the expected parent. The worktree was clean before and after the
checks. The commit changes only `scripts/snapshot-trace/freight-direct/join.py`
and `test_join.py`.

## Checks

- `python3 -B scripts/snapshot-trace/freight-direct/test_join.py`: 15 tests
  passed.
- Snapshot-trace suite from a temporary archive of the commit:
  `PYTHONPATH=scripts/snapshot-trace python3 -B -m unittest discover
  -s scripts/snapshot-trace`: 33 tests passed; 1 skipped.
- SHA-256 for `join.py`:
  `90e4d241307ac544b003044c9a72c8faadfd29bcf36d2f48b37478c635939c1f`.
- SHA-256 for kit and worktree `verify.py`:
  `3648b2e32abdc943faf6b74b26f6181d61baebe98a86cb4c58909d4352716740`.
- Pinned arm64 tracer and fixture matched their expected SHA-256 values.
  `sha256sum -c SHA256SUMS` passed for all kit files.
- The independent real-trace control passed. `verify.py` qualified the call,
  then `join.py` returned root PID `61607` and writer PID `61647`. Root `clone`
  row 194 returned the writer PID. Root terminal was row 470; write was row
  489; writer terminal was row 494 with exit 7. Marker was one byte `0x78`.
  The verifier and join digest matched:
  `f4aec497435d566114f0b56b212b2ef58b1d8dbcbc2471cbe7c261ff64b18fb9`.
- Independent temporary negative cases refused missing writer, wrong parent,
  stale digest, `STATUS=none`, write before root terminal, writer exit other
  than 7, two writers, two writes, missing marker, and wrong marker.
  `verify.qualify` refused a damaged trace.
- Python 3.9 AST parsing passed for `join.py` and `test_join.py`. Imports were
  from the standard library or the local `verify` module.
- Refusal output did not contain a unique raw-trace sentinel. The real-control
  JSON receipt contained no syscall rows or raw trace text.
- No `__pycache__` appeared in the source directory. The control removed its
  temporary trace directory.

The real-control receipt is in the tester-owned temporary directory:
`/tmp/opencode/f1b-control-test.FPiDCs/F1B-local-control.json`.
