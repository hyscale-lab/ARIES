# F1 native run plan: review and test findings

Source: reviewer session `ses_dd22eb0f4ffefOihqNv2newsaV` and tester session
`ses_dd22eb0fbffeVBAW4J57f1ERcW`, 2026-11-30. Plan `F1-native-run-plan.md` as
written after Phase A (30 steps). Result: hold. 2 red, 12 yellow, 5 tester
items. This file is the plain-text copy for the operator correction.

F1B is final for this plan: commit `061b257419b6b913c50c05672e734a73678ded51`,
`join.py` SHA-256 `d675d485d684299d37db75898d5f24a1f68c092ffd32fd6c857dbf913ef44b50`.
Native command line: `F1B-developer-handoff.md` section 7, line 230.

## Red

- R1. Step 25, D4. The plan takes `.files.receipt.sha256`. `join.py` needs
  `.files.syscalls.sha256`. With the receipt digest the join always refuses
  with `Stale syscalls digest`. Fill `<F1B ARGS>` from the handoff:
  `"$ROOT/call-6-$NONCE" "$NONCE" 6 1 "$BOOT" /bin/bash "$STATUS" "$ROOT/late-out/late"`,
  then `"$DIGEST"`. Require stderr 0 bytes.
- R2. Step 26, D5. The plan expects `drain 1 0 1 <trace> <diag> 0 0`. On a
  denial the validity field is 0. Expect `drain 1 0 0 <trace> <diag> 0 0`
  (addendum D5, RUNBOOK line 99, kit `denied-exec-local.json`).

## Yellow

- R3. Section 1 shell setup. `set -euo pipefail` ends the shell at the first
  expected non-zero call: C5 exit 23, D1 exit 23, D5 exit 1, verifier refusals
  in step 26. Use `set -uo pipefail`. Capture with
  `f1cli "$OUT" && rc=0 || rc=$?`.
- R4. Step 20. The background branch writes `rc.txt` to `$OUT/cli/rc.txt`,
  because the subshell reassigns `OUT`. The parent reads `$OUT/rc.txt`. Use one
  path for the write and the read.
- R5. Section 1. `tail -F "$SPOOL"/call-*/watchdog` expands the glob at start,
  when no `call-*` directory exists. Start `tail -F "$OUT/cli/watchdog"` in the
  second session at each dispatch.
- R6. Step 8. `nsenter -t "$SPID" -n` and the root `0600` credential read need
  worker-host root. `b2-detail.json` holds the raw detail with `envdAccessToken`
  in the spool. The API key is in the `curl` argv. The seed is not read from the
  detail. Step 8 is not in the F1C update list. Route step 8 through
  `F1C-f1cli.sh`, or mark it as approved root under the user permission
  (addendum correction 7). Keep only the `jq` fields in the spool. Pass the
  header with `curl -K -`. Add the seed field check.
- R7. Step 9. The `--api-sock` equality uses the absolute path
  `$FCCWD/firecracker.socket`. The stock VMM command line shows a relative
  `--api-sock` (Phase A receipt line 56). Resolve the argument against
  `/proc/<peer>/cwd` before the comparison.
- R8. Step 1. Name the user permission. Record the stock PIDs (355422, 355434,
  355435, 355475 and the four VMM PIDs) at step 1, E2 and E3, and compare. Add
  "stock scope unchanged" to E4.
- R9. Step 23, D6. It omits modes and has no command that reads the receipt
  counts it compares. It is not applied to call 7 before its two verifier calls
  in step 26. Add the expected modes and a `head -c 16384 receipt` read. Run D6
  for call 7 in step 26.
- R10. Step 24. "Require `rc` equal to the status of the watchdog subshell"
  compares a value with itself. `STATUS` is valid only if the watchdog file is
  empty and `rc` is not 124, 125, 126, 127 or 137. The real cross-check is
  `status == STATUS << 8` in `verify.py`.
- R11. Step 21. "Fork line of the receipt at step 23": step 23 only lists. The
  stock pre-call roster is required, but step 20 has no such command. Compare
  with `tracer` and `root` of the step 24 JSON. Add the pre-call `runc ps` to
  step 20 before the dispatch.
- R12. Steps 22 and 27. The root `rm` in step 22 and the `rm -r "$ROOT"` in step
  27 have no explicit lead-approval sentence. Step 27 has no path guard. Rule 0
  "use root" is wrong: each `aenv exec` and `runc exec` without `--user` runs as
  root, because the workload UID is 0. Add "written approval of the lead for the
  exact text" to steps 22 and 27. Guard step 27 with
  `[ "$1" = "/opt/freight-f1-$RUN" ] && [ -d "$1" ] && [ ! -L "$1" ]`. Reword
  rule 0 to "change files as root".
- R13. Step 29, item 5. "Isolate: no further call into `$VM`" contradicts the
  bounded receipt read of item 6. Write: "no fixture, verifier or exec call,
  except the read-only owner checks and the bounded read of item 6, each under
  `f1cli`".
- R14. Section 1 symbols, step 13 and step 25. `JOIN`, `JOIN_SRC` and step 25
  are stale placeholders. Set the pins and the command line from the handoff.
- R15. Step 30, E4. It omits the record "envd and runc reaction to a client
  disconnect: unverified" (addendum section 3). It omits open items O2 (envd
  hash) and O4 (image blobs), which no step closes. It omits the holder exit
  line. Add them. Close O4 at A5 with a read of both manifests from the fresh
  scope registry, compared with `f9ffe49f…` and `f5975c40…`. Close O2 at B2
  with the hash of the guest executor executable bound to the boot; label the
  comparison value unavailable. Lead accepts both limits.
- R16. Step 6: state that no default route is the proof of "no external event
  feed". Step 7: add "stop and return to the lead if the 10,800 s lifetime
  option is refused".

## Tester items

- T1. Bash block 31 (E1 absence check, step 27). The `&&` is inside a Bash
  array assignment. `bash -n` reports a syntax error. Use a `sh -c` form that
  passes the two tests as one command argument.
- T2. Step 25. Same as R1.
- T3. Step 13. `JOIN_SRC` is used but never declared. The local source path and
  the transfer route of the kit files are not stated. Declare both. The local
  path is
  `/home/user/ntu/aries/.worktrees/freight-f1b-native-join/scripts/snapshot-trace/freight-direct/join.py`
  at `061b2574`.
- T4. Step 21. The `runc ps --format json` schema is not fixed. Keep the stop
  condition, and confirm the field names from the first run output.
- T5. Bash blocks 21, 22 and 28 hold plan placeholders. Each must be complete
  before the plan is approved.

## Passed as written

Ownership proof; stock scope untouched; C1b refusal tests and lead-approval
sentences; C5 bytes and hashes; D2b read-only sample; marker removal and empty
check; E1 re-hash and residue; E3 order; denial length 113. The six `jq`
  expressions passed on mock inputs. The six Python blocks parse as Python 3.9.
