# F1 native v2 rerun: independent tester verdict

**Disposition: PASS for local package review of SHA-256 `341992cf35d53a31ef84933565f7b80178406caf15e02bcc9e2fa9524fac0508`. Native execution remains on hold.**

This verdict covers the selected rerun kit only. It does not approve staging, worker access, or a native run.

## Package checks

- The SHA-256 of `SHA256SUMS` is `341992cf35d53a31ef84933565f7b80178406caf15e02bcc9e2fa9524fac0508`. All seven entries pass `sha256sum -c`.
- The kit has exactly eight files. Its directory mode is `0700`; `strace` and `fixture` are `0500`; all other files are `0400`.
- The v2 kit has the same eight file names. Only `denied-exec-local.json` and `SHA256SUMS` differ. The other six files compare byte for byte.
- The rerun `strace` and `verify.py` hashes differ from the v1 files from `3d9e3cbc02aa`. No v1 file is present in the rerun kit.
- The worktree is at `746401ef5be4efc7a8e84c9333d5e5dfde05102d`. All 11 F1A pins pass. The five tracked source files (`strace-6.8.patch`, `fixture.c`, `test_direct.py`, `verify.py`, and `BUILD.md`) compare byte for byte with their Git blobs.
- The source worktree has no reported changes. I did not run the snapshot-trace suite there.

## Independent local controls

I used the pinned arm64 tracer and fixture. All seven tests in `test_direct.py` pass.

The paired Bash control passes with exact stdout bytes `41 00 42 0a`, exact stderr bytes `7374726163653a20746f6f6c007374646572720a`, and exit status `23` in both arms. The stock reply precedes the late marker. The wrapped reply follows the marker. The wrapped trace verifies the root terminal before the direct descendant's one-byte write and exit `7`. Tracer, root, and writer are absent after completion.

The denied-exec control returns `1`, with empty reply streams and no start marker. Its receipt has `exec 0 0 0`, root wait status `256`, drain set, validity false, and no loss. I independently retained a new denial trace and diagnostic file. Their actual byte counts and SHA-256 values match the generated receipt. Its verifier refuses both absent independent status and status `1`.

The selected kit contains only the sanitized denial receipt, not its original raw trace and diagnostic files. I checked its manifest hash and fields. I could not re-check that historical receipt's embedded file hashes against the absent raw files; the fresh independent denial run confirms the same count and refusal behavior.

Watchdog mocks pass using the RUNBOOK section 5 command. The normal mock preserves the exact reply bytes and exit `23`. The scaled inner timeout exits `124` with empty reply files. The scaled outer watchdog exits `137`, emits a watchdog notice, and kills its host-scope mock descendant. The reused spool refuses overwrite and preserves prior outputs. These results do not prove guest termination or native timing.

## Rerun report section 9 observations

1. `verify.py:144` uses `str.removesuffix`; the workload Python must be version 3.9 or later.
2. The outer `timeout` has no `--foreground`. The mock confirms its host process-group behavior. It does not include guest workload tasks.
3. The tracer startup calls `test_ptrace_get_syscall_info()`. Its child reports a `PTRACE_TRACEME` failure; the tracer then fails before the tool starts. This is the expected native ptrace-denial signature. The local denied-exec test is not a ptrace-admission test.
4. The RUNBOOK trace path `/opt/freight-f1-<64 hex>/strace` is 87 bytes. The denial diagnostic suffix is 26 bytes, so the expected diagnostic length for that path is 113 bytes. Derive it again from the actual path on the worker.
5. Native counts depend on path, process IDs, and environment. Do not compare them with `192`, `189`, or `131`; compare receipt counts with bounded independent reads.

## Gates that need the native worker

Section 11 gates **3–8 and 10–22** require the approved native worker or its isolated service and VM. This includes current runtime hashes, effective policy and path access, raw transport behavior, service ownership, fixture calls, live process joins, and cleanup proof. Gate **9** needs a worker check only if independent provider-side deadline behavior must be established.

Gates **1–2** are package selection and written tester, reviewer, and lead approval. They do not require worker access. No gate in this verdict grants that approval.

No amd64 binary was executed. I did not use SSH or worker access, stage files, launch a VM, checkpoint, skip, or modify the kit or source worktree.
