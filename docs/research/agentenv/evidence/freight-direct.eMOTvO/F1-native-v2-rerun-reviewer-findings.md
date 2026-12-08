# F1 native kit review findings at digest `341992cf…`

Source: reviewer session `ses_dd25111f9ffexIVl3hPsZT47U9`, 2026-11-30. Package
`F1-native-746401ef-v2-rerun-glm54`. Verdict: package bytes and RUNBOOK text
clear. No red finding. 16 yellow risks and 4 blue notes. Three conditions before
staging. This file is the plain-text copy of that review for later sessions.

## Findings

1. 🟡 `RUNBOOK.md:44`. Staging gives modes only, no owner UID. The tracer does
   mkdir of the call directory under `$ROOT` (`freight_evidence.h:372–373`). A
   workload UID without write access gets exit 125 on each wrapped call. Require:
   `$ROOT` and its entries owned by the workload UID. Verify write access to the
   call path parent before dispatch.
2. 🔵 `RUNBOOK.md:48`. argv shows `\\000` and `\\n`. A literal copy writes wrong
   bytes. The byte check catches it.
3. 🟡 `RUNBOOK.md:75`. `nonexec`, `late-out` and `deny` have properties but no
   creation route, owner or mode check. `aenv upload` brings three files only.
4. 🟡 `RUNBOOK.md:87`. Source of `STATUS` is ambiguous. Declare End `ExitCode` as
   the source. Require agreement with the CLI status. Refuse on disagreement.
5. 🟡 `RUNBOOK.md:91`. `/usr/bin/python3` has no version floor. `verify.py:144`
   uses `str.removesuffix` (3.9+). Python 3.8 fails only on an unfinished or
   resumed row, after the one-shot call.
6. 🟡 `RUNBOOK.md:95`. The workload can write its own evidence files, and no step
   rejects contamination. The RUNBOOK omits the trusted-tool statement and the
   rejection rule (`F1-feasibility.md:8`, `PLAN.md:14`). Reject unexpected files,
   owners or modes in the call directory, and any count mismatch.
7. 🔵 `RUNBOOK.md:99`. Diagnostic-length rule is correct but absent. Length =
   `len(argv[0]) + 26`. RUNBOOK path: 87 + 26 = 113.
8. 🔵 `verify.py:16`. Comment value is wrong. 262149 is
   `(PTRACE_EVENT_EXEC << 16) | SIGTRAP`. 263551 is the real wait status. The
   constant is correct.
9. 🟡 `F1-native-v2-rerun-glm54.txt:65`. "2829c5a and e4b4a5c are ancestors of
   746401ef" is false for `e4b4a5c`. Merge-base is `e686735`. The kit is not
   affected.
10. 🟡 `:267`. Gates 5, 6, 7 and the preflight of 8 run commands inside the VM
    before gates 10–12 prove ownership. `aenv upload` needs a sandbox ID
    (`prepare-pilot.sh:92,124`). Move 5, 6, 7 and the preflight after 12. The
    preflight needs separate written approval (`RUNBOOK:48`).
11. 🟡 `:270`. Gate 6 lacks two tracer preconditions. File descriptors 0, 1 and 2
    must be open for the guest process under `stdin=false`; the tracer exits 125
    on a closed standard descriptor (`freight_evidence.h:370`). The workload UID
    must be able to write the call path parent.
12. 🟡 `:273`. Gate 7 verifies three files only. Add `nonexec` (fixture digest,
    mode 0600), `late-out` and `deny`: route, owner, mode.
13. 🟡 `:277`. Gate 8 does not record `Connect-Timeout-Ms`. The stock seam sets it
    only when a timeout is configured (`guest.go:167–169`). Record the header and
    value. Keep it equal in both arms. Confirm that the CLI does not leave the
    process group of the caller.
14. 🟡 `:289`. Gate 10 lacks credentials. Use authorized temporary credentials
    only. Record the credential configuration as hashes or flags.
15. 🟡 `:310`. Gates 15 and 16 lack the record of reply-order and running or
    terminal response changes between arms.
16. 🟡 `:318`. Missing gate. Evidence-protection rationale in the handoff, and
    rejection of observed tampering or contamination.
17. 🔵 `:325`. Gate 19 lacks the derived diagnostic length. Expect 113.
18. 🟡 `:332`. Gate 20 lacks "do not kill legitimate descendants", "let them
    finish" and "hold and report if ownership or drain is uncertain".
19. 🟡 `:339`. Gate 22 lacks "the lead notifies the user without waiting for
    cleanup" and "retain partial evidence".
20. 🟡 `:342`. Missing gate. No step produces the F1 handoff: package and policy
    manifests, stock and wrapped pairs, identity and negative-control receipts,
    evidence-protection rationale, teardown proof, pass or block matrix.

## Lead proposals and the review answer

1. Select the rerun digest: accept.
2. Keep 900 s and 960 s with no provider-side RPC deadline: accept, with limits.
   Inner TERM ends the host client only. The envd and runc reaction to a client
   disconnect is not verified. Fixture guest work ends by itself in about 16 s.
   On expiry: notify, abort, isolate, owner checks, bounded read of guest
   receipts, then disposal on proven ownership. Disposal is not automatic.
3. Gate 18 as a small F1B ticket: accept, with limits. Decide F1B before gate 14.
   Join the writer to root by the fork or clone return value. Hash `syscalls`
   and match the verifier digest before the join. Python 3.9+. Mocks for missing
   writer, wrong parent, stale digest and timeout refusal.

## Conditions before staging

1. Tester decision and lead approval for the digest.
2. Written addendum to section 11 with the missing gates and the new order.
3. F1B decision for gate 18.

If the lead puts the RUNBOOK items into the RUNBOOK text, the digest changes and
needs a new review.
