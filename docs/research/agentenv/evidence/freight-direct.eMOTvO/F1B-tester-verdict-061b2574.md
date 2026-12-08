# F1B delta tester verdict

**Result: PASS**

**Commit:** `061b257419b6b913c50c05672e734a73678ded51`  
**Parent:** `eefb12ad5e3c3932c596711dd61f304c25d6761e`  
**Branch:** `experiment/freight-f1b-native-join`  
**Worktree:** `/home/user/ntu/aries/.worktrees/freight-f1b-native-join`

The commit has the expected parent. The worktree was clean before and after the
checks. It changes only `join.py` and `test_join.py`. `join.py` SHA-256 matches
the requested pin:
`d675d485d684299d37db75898d5f24a1f68c092ffd32fd6c857dbf913ef44b50`.

The three corrections in `F1B-native-join.md` and the updated developer handoff
were checked:

- `python3 -B scripts/snapshot-trace/freight-direct/test_join.py`: 16 tests
  passed.
- Independent temporary cases: a valid trace passed; a damaged resumed row
  refused with the same reason from `verify.qualify`, `join.walk`, and
  `join.join`; a split write whose entry was before the root terminal refused;
  and a root write before the terminal plus a later write refused.
- The pinned arm64 real-trace control passed. All tracer, fixture, kit, and
  verifier pins matched. The writer was a direct child returned by root
  `clone`. Root terminal row was 496, write row 515, and writer terminal row
  520. Writer exited with 7. Marker was one byte `0x78`. The join and verifier
  syscall digest matched:
  `d3f3bbaf76cf4e254252f74e70b2336d4763f80cdbc5a4ed80fa4bf6eb54831b`.
- Control receipt reported no bytecode residue and removed its raw-trace
  directory.

No source or kit files changed.
