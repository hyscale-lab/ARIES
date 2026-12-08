# F1A tester decision: local aarch64 pass only

Commit `3d9e3cbc02aadbb2ffc85a58daf4e47389ce592a` passed the local normal-completion controls. F1A does not establish cancellation parity or authorize a skip. Native F1 needs separate package review and qualification. Keep I2 on hold.

## Exact evidence

Host: Linux `6.8.0-149-generic`, aarch64. All ten entries in `F1A-pins.sha256` matched, including the upstream archive, patch, verifier and both architecture builds. Manifest SHA-256: `c45ae4083f0677a3ca533bbced0b56a3a67bbbb077609a578849403a00da7df1`.

From `/home/user/ntu/aries/.worktrees/freight-f1a-tracer-output`:

```sh
sha256sum -c /tmp/opencode/freight-direct.eMOTvO/F1A-pins.sha256
python3 -B scripts/snapshot-trace/freight-direct/test_direct.py \
  .cache/f1a/release-arm64/strace-6.8/src/strace .cache/f1a/release-arm64/fixture
```

Result: six tests passed in 1.829 s. The following checks used local disposable directories.

- Normal exits 0 and 23 qualified. The direct and wrapped exit-23 fixture replies matched byte for byte, including NULs and legitimate `strace:` tool stderr. Argv, empty argument, cwd, environment and stdin matched. The fixture found no extra open descriptor in its checked range (3–63).
- The initial kernel exec stop was bound to the original root task and its first successful exec record. A later exec of the same executable could not replace it. The normal root terminal matched exit 23. A different PID wrote after root exit and then exited 7. The live parent relation and both PID/start-tick bindings matched in the delay controls.
- An exec denial left the marker absent and diagnostics off both reply streams. It was not a ptrace-admission test. Truncation, wrong call identity, wrong status and a reused directory failed. At exactly 8,388,608 syscall bytes, the flood tool still replied normally but the loss flag disqualified the capture. An oversized diagnostic file also failed.
- In an additional independent check, substitution of the descendant terminal range and its matching status 7 failed the root check. Removing the kernel-stop value or the drain bit also failed. All three changes were confined to temporary evidence copies.

## Abort boundary

TERM cancellation returned `-15` and did not qualify. The 20 ms host wait timed out; the delayed tool later finished on its own with exit 0. Its complete capture passed only when supplied a **hypothetical normal** outcome. With the actual timeout represented by `None`, the verifier returned `No independent normal exit`. An additional complete exit-23 capture also failed with `None`.

The verifier consumes the executor outcome; it does not remember an earlier timeout independently. The executor must preserve cancellation, timeout, signal or incomplete reply as an abort. Never substitute a later receipt or return code. On a native abort, notify the lead and user immediately, before another dispatch or checkpoint.

## Native boundary

The static x86-64 tracer and fixture matched pins `b547b8af7365b6f22b2e400275a3a5933551961599d9e7e07a22aac274559f91` and `13a4b414f40c6e0a5355852fd04e62182fa8f302cc8a764bb25a4b0c7239da86`. Neither was executed. The native package must establish original Process/Start reply and event order through runc, unchanged permissions, observer exit and owned cleanup. No SSH, worker staging, native launch or source edits occurred.
