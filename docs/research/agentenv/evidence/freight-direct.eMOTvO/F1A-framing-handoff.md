# F1A review correction: syscall framing

**Commit:** `5ec33f43ecb41e3e53d3568441912a6c53fc55b8`. Local checks pass. Lead, operator, tester, and reviewer: use the [revised pins](F1A-framing-pins.sha256). Keep native staging and I2 on hold until the independent rechecks pass. No native work occurred.

Only the verifier, its test, and its local build notes changed. The verifier checks the argument delimiters and result of each syscall. It pairs each resume with the unfinished record for the same PID and syscall. The initial exec and root terminal checks, output caps, and abort-only cancellation rule did not change. No replay code changed.

From `/home/user/ntu/aries/.worktrees/freight-f1a-tracer-output`, run:

```sh
sha256sum -c /tmp/opencode/freight-direct.eMOTvO/F1A-framing-pins.sha256
python3 -B scripts/snapshot-trace/freight-direct/test_direct.py \
  .cache/f1a/release-arm64/strace-6.8/src/strace .cache/f1a/release-arm64/fixture
PYTHONPATH=scripts/snapshot-trace python3 -B -m unittest discover -s scripts/snapshot-trace
```

- The test failed on the old verifier before the fix. The new test holds the receipt, byte count, initial exec, and root terminal fixed. It rejects a bare `write(`, missing or damaged results, unclosed arguments, orphan resumes, wrong-task or wrong-syscall resumes, and unfinished calls at exit.
- Seven direct tests passed. The new positive case includes a matched pair, restart and unknown results, a real-time signal, and FD annotations. An additional local `/bin/bash -c '(sleep 0.08; printf child) & wait; printf root'` control produced real unfinished and resumed records and qualified.
- Existing snapshot-trace tests: 32 passed, one skipped. `git diff --check` passed. The pin manifest SHA-256 is `3fc6dd2a76a597146489dbd2ce11bcf9f60ad174f1a47541ddd7b24f1c48cd9d`. All ten entries matched. Both static amd64 pins are unchanged and neither binary ran.

The [original build and native proof gaps](F1A-local-qualification.md#4-build-and-pins) and [cancellation caveat](F1A-developer-handoff.md#2-local-control) remain in effect. On any eventual native cancellation or timeout, notify the user and lead immediately. Abort the arm before another dispatch or checkpoint.
