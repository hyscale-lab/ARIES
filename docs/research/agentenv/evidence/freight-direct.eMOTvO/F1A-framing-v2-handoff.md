# F1A combined correction: framing and diagnostic limit

**Commit:** `746401ef5be4efc7a8e84c9333d5e5dfde05102d`. Lead, operator, tester, and reviewer: use the [combined pins](F1A-framing-v2-pins.sha256). Do not use the tracer or verifier from `3d9e3cbc02aa` in the candidate package. Keep staging and I2 on hold pending independent rechecks and separate native clearance. No worker access, SSH, staging, launch, replay change, or push occurred.

## Findings and fix

- The verifier now checks result annotation delimiters. It also checks each unfinished entry and resume before validating the joined record. Both exact same-length controls failed before the fix. The valid errno, restart, unknown-result, and descriptor annotation controls pass.
- The old tracer forked with a shared diagnostic file descriptor but a private byte count and loss flag in each process. A failed tool `execve` wrote 130 bytes locally while the parent receipt counted zero. The startup `PTRACE_GET_SYSCALL_INFO` probe can also write from its child and return a nonfatal failure. This path is not limited to denied tool exec. The old verifier already refused nonempty diagnostics, even when the parent claimed zero. The old producer did not enforce a combined file limit.
- The tracer now shares one count and loss flag with its pre-exec children. It reserves space before writing. The two-writer control produced `8396800` file bytes, `4198400` counted bytes, and loss `0` before the fix. It now produces `8388608` file bytes, `8388608` counted bytes, and loss `1`. Neither output cap controls workload termination.
- The denied-exec control still returns 1, leaves both reply streams empty, and creates no tool marker. It has no successful exec witness. It refuses with both the independent abort outcome and the observed exit 1. A matching diagnostic count does not qualify a denial.

**Sources:** `scripts/snapshot-trace/freight-direct/{strace-6.8.patch,verify.py,test_direct.py}`; extracted `src/strace.c:1551–1613,3027–3028`; extracted `src/ptrace_syscall_info.c:91–110,135–142,254–270`; [native review input](F1-native-review-request.txt):23–28.

## Local rechecks

From `/home/user/ntu/aries/.worktrees/freight-f1a-tracer-output`:

```sh
sha256sum -c /tmp/opencode/freight-direct.eMOTvO/F1A-framing-v2-pins.sha256
python3 -B scripts/snapshot-trace/freight-direct/test_direct.py \
  .cache/f1a/combined-arm64/strace-6.8/src/strace .cache/f1a/release-arm64/fixture
python3 -B /tmp/opencode/freight-direct.eMOTvO/F1A-check-shared-budget.py \
  .cache/f1a/combined-arm64/strace-6.8/src
PYTHONPATH=scripts/snapshot-trace python3 -B -m unittest discover -s scripts/snapshot-trace
```

All 11 pins matched. Seven direct tests passed with the rebuilt tracer. The cap check passed. A real local Bash trace with paired unfinished and resumed calls and `ENOENT` also qualified. The existing snapshot-trace suite had 32 passes and one skip. The verifier still binds the first exec and root exit. A timeout or cancellation still aborts; a later receipt cannot replace the independent outcome.

Both tracer binaries changed. The new static amd64 tracer SHA-256 is `d8debd7edd4ddbb4d1e7719f261c31865b1df31d9800872721cc845b759faccf`. The amd64 fixture remains `13a4b414f40c6e0a5355852fd04e62182fa8f302cc8a764bb25a4b0c7239da86`. Neither amd64 binary ran. Use the [same build commands](F1A-local-qualification.md#4-build-and-pins) with the new patch and a fresh output directory. The [runtime proof gaps](F1A-local-qualification.md#5-native-proposal-not-authorized) and [cancellation caveat](F1A-developer-handoff.md#2-local-control) remain open.
