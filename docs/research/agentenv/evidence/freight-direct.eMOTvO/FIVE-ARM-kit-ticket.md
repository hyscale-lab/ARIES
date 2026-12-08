# Five-arm kit: ticket

## Goal

One kit, built from the control kit `/tmp/opencode/x2-off-kit.aiuGtx/kit` (`sha256sums` `b8c4620cf08447507245dbff71f2023e9575347be7e0142bb25d60aa9a44ed01`), that runs the five arms in `FIVE-ARM-decisions.md` with the same runner binary (`a1415717…`), the same `run-pilot.py` (`8baf871a…`), the same probes, launcher and teardown. The pilot's arm argument selects the arm. When the new environment variables are unset, nothing changes for the existing arms.

## Arm mapping (`pilot.py`)

| Pilot arm | Runner `--freight-live-trace` | `FREIGHT_POLICY` | Staged as `/opt/aries-freight-direct/strace` | `FREIGHT_REMOVE_CALL_DIR` |
|---|---|---|---|---|
| `resident` | `off` | `resident` | Nothing; no tracer staging | Unset |
| `stock-all` | `off` | `no-deadline` | Nothing; no tracer staging | Unset |
| `machinery` | `direct-execute` | `resident` | Pass-through wrapper and `verify.py` | Unset |
| `direct-execute` | `direct-execute` | Unset | Kit tracer and `verify.py` | Unset |
| `direct-execute-clean` | `direct-execute` | Unset | Kit tracer and `verify.py` | `1` |

- The default arm stays `direct-shadow`. `off`, `direct-shadow` and `direct-execute` behave exactly as in the control kit.
- `pilot.py` records the arm, the policy and the two variables in `result.json`.
- The variables reach the checkpoint helper through the runner's inherited environment. No runner change, no `run-pilot.py` change.

## `checkpoint.py`

1. **`FREIGHT_POLICY`**: `resident`, `no-deadline` or unset. Unset is the current behavior, byte for byte.
   - `no-deadline`: the elapsed-deadline veto at line 339 does not apply. The deadline stays in the receipts.
   - `resident`: `consider` performs the observation work of the mode that comes before any transition, then returns action `live` with reason `resident_policy`. With `off`: the first-reply probe and host cut. With a direct mode: the trace binding, export and verifier, exactly as `direct_boundary` does. No pre-publish probe, no pause census, no transition.
   - Under `resident`, every mutating phase (`checkpoint`, `restore`, `inspection`, `skip`, `prefix-audit`) is refused before any provider access. `audit` stays read-only, succeeds with zero publications, and is followed by the current VM id where the pilot reads the final VM id. `trace-before` stays allowed: it binds a nonce and reads the boot id. Read `/tmp/opencode/team.lQMPNH/freight-resident-kit-v1/resident-helper.py` and `developer-to-tester-reviewer-operator-lead-freight-resident-kit-v1.txt` for the phase contract that worked with the frozen runner.
2. **`FREIGHT_REMOVE_CALL_DIR=1`** (direct modes): after the decision of the current call, delete in the guest every call directory that belongs to (a) the current call, when its host export succeeded, or (b) an earlier call whose normal completion is recorded in `events.jsonl` (first reply or passive completion with `exit_code >= 0`). Never delete the directory of a call without a recorded normal completion: the tracer writes its receipt when it exits, and removing the directory earlier changes the tool's exit status. Use `guest_exec(pilot, 'rm', '-rf', call_dir)`. Record each deletion in the decision receipt and as event `freight_call_dir_removed`. The host copy and the decision JSON stay. With the variable unset, no deletion code runs.
3. Every other function stays byte-identical. Prove it with a diff of the two files that contains only the described hunks.

## Pass-through wrapper (`trace-wrap`)

A small program that arm `machinery` stages as `/opt/aries-freight-direct/strace`.

- Same argv contract as the kit tracer: `--freight-evidence CALL_DIR NONCE SEQ GEN -- TOOL [ARGS...]`.
- Creates `CALL_DIR` (mode 0700). Starts TOOL with the given arguments, the same cwd, environment and standard streams. Waits. Writes `CALL_DIR/syscalls` (empty), `CALL_DIR/diagnostics` (empty) and `CALL_DIR/receipt` in the F1A framing with the real pids, start ticks and boot id, and an empty drain line. Exits with the tool's status, or 128 plus the signal number. Forwards TERM and INT to the tool and keeps waiting. Records no syscalls. Refuses any other argv.
- Prefer POSIX `sh`. Use Python only if `sh` cannot meet the contract. During staging, measure the wrapper's startup cost in the guest (20 runs of a no-op tool) and write it to `direct-staging.txt`.

## Kit

Build in a fresh `mktemp -d /tmp/opencode/x3-five-arm-kit.XXXXXX` from a copy of the control kit. Changed files: `pilot.py`, `scripts/zb-trace/stock/checkpoint.py`, new `trace-wrap`, and their `sha256sums` entries. Nothing else. Keep `five-arm.patch` (`diff -u` of `pilot.py` and `checkpoint.py` against the control kit) and the wrapper source in the work directory. Do not modify the control, X2 or X1 kits or any repository.

## Acceptance

- `sha256sum --strict --quiet -c sha256sums` passes in the new kit. `diff -rq` against the control kit lists only the three files and `sha256sums`. Runner, `run-pilot.py`, probes and `pair_cleanup.py` digests are unchanged.
- With the variables unset: `test_checkpoint` and `test_freight_release` pass (12). `/tmp/opencode/x2-no-deadline.OzisCX/check_x2.py -v` passes its 20 subtests. The earlier `X2-untraced-control-off-policy-check.py` passes.
- New focused checks, synthetic, in one file:
  1. `FREIGHT_POLICY=resident` with `off`: `consider` returns `live` with reason `resident_policy`; the first-reply probe and host cut ran; no pre-publish probe; each mutating phase is refused before provider access; `audit` succeeds with zero publications and gives the live VM id.
  2. `FREIGHT_POLICY=resident` with `direct-execute`: export and verifier run as in `direct_boundary`; the decision is recorded; the action is `live`.
  3. `FREIGHT_POLICY=no-deadline` with `off`: a boundary at or after `next_request_ns` takes the proposed checkpoint with reason `stock_checkpoint`. With the variable unset, the same boundary stays `live` with `next_request_already_due`.
  4. `FREIGHT_REMOVE_CALL_DIR=1`: the current call's directory is deleted only when its export succeeded; an earlier call's directory is deleted only with a recorded normal completion; a still-running call's directory is never deleted; with the variable unset no deletion call is made.
  5. Wrapper: starts a tool and passes arguments, environment, cwd and streams; same exit status; a signaled tool gives 128 plus the signal and the signal is forwarded; the three files exist; bad argv is refused.
  6. Arm mapping: each pilot arm gives the tuple in the table above. The `direct-execute` path statements are identical to the control kit.
- Scratch pilot runs on scratch copies: each of the five arms passes the mode gate; an unknown arm is rejected at the mode line before `prepared/` exists.

## Out of scope

No SSH, worker, staging, launch, repository commit, push or delegation. No change to the stock-scope protections, the oracles, the teardown or the cleanup.

## Handoff

Write `/tmp/opencode/freight-direct.eMOTvO/FIVE-ARM-developer-handoff.md`: kit path, every digest, the diff, each check with its result, the wrapper startup measurement method, and every deviation from this ticket.
