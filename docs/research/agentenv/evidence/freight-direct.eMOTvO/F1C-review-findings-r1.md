# F1C tools and run plan revision 2: review findings

Source: reviewer session `ses_dd22eb0f4ffefOihqNv2newsaV`, 2026-11-30. Result:
hold. All four digests matched the handoff. This file is the plain-text copy
for the operator correction.

## Verdict per file

| File | Digest | Result |
| --- | --- | --- |
| `F1C-scope-serve.sh` | `fc9de806…` | Hold: 1 red, 2 yellow |
| `F1C-f1cli.sh` | `1372cfe9…` | Clear |
| `F1C-vmm-holder.py` | `cef391e0…` | Clear |
| `F1C-scope-teardown.sh` | `92ce1076…` | Clear |
| `F1-native-run-plan.md` revision 2 | `9cb1267b…` | Hold: 3 red, 5 yellow |

## `F1C-scope-serve.sh`

- S1 (red), lines 149–151. The seed copy runs `cp --parents "$key"` with the
  relative manifest keys against the script cwd, not `$BACKING`. Probe from
  another cwd: `cp: failed to get attributes of 'catalog'`, 0 files copied.
  `set -e` then ends the script before the EXIT trap exists (line 196). Result:
  a partial root-owned scope directory, no `server.pid`, and the teardown
  refuses. No mock covers `start_scope`. Fix: run the copy with
  `( cd "$BACKING" && … )`. Add a mock for the seed copy from another cwd.
- S2 (yellow), lines 135–136 and 180. The registry data directory is the stock
  one, and the F1 registry opens it read-write. "Read-only, no push" is
  procedure only. The `/etc/overlaybd` bind (line 162) of the pinned bundle is
  also read-write. Fix, inside the private mount namespace:
  `mount --bind "$d" "$d" && mount -o remount,bind,ro "$d"` for the data
  directory, and `-o ro` for the overlaybd bind. The scope closes if the
  registry does not start with the read-only bind. Record it as a property
  that needs native proof.
- S3 (yellow), line 255 and line 100. "Backing inside the stock home" is a raw
  string prefix test. `/local/zb-study3-stock/./pack-watcher/home/x`, a `..`
  part, or a symlink in an intermediate directory pass it. The scope parent has
  no `-L` test. Fix: `BACKING=$(realpath -e -- "$BACKING")` as root before
  `scope_check`, then the prefix test. Add `! -L` for the scope parent.

## `F1-native-run-plan.md` revision 2

- P1 (red), lines 604–609. R4 is marked closed, not fixed. The subshell still
  sets `OUT="$OUT/cli"`, so `rc.txt` goes to `$OUT/cli/rc.txt` and line 609
  reads `$OUT/rc.txt`. `rc` is empty for sequences 5 and 6. Fix: write
  `echo "$?" > "$OUT/cli/rc.txt"` and read the same path.
- P2 (red), line 718. New by R3. `STATUS=$rc` reads `rc` after the capture
  pattern reset it to 0 at lines 640, 644, 676 and 700. Sequences 4 and 6 get
  `STATUS` 0, and the verifier refuses. Fix: `TOOLRC=$rc` at the end of step
  20, `STATUS=$TOOLRC`; intermediate calls use `crc`.
- P3 (red), line 754. Same cause. "`rc` 1" reads `rc` after line 759 reset it
  to 0. The denial stops on a correct run. Fix: use `$TOOLRC`.
- P4 (yellow), line 220. New. The listener filter gives no stop signal.
  `grep -v` exits 1 with no output, so `|| echo stop` fires on a clean list
  without the `ss` header. With the header it never fires. An extra listener
  shows as a raw line only. Fix: add `^State ` to the exclusion, and use
  `if grep -vE …; then echo 'stop: unexpected listener'; fi`.
- P5 (yellow), line 153. `BACKING=$1; MANIFEST=$2` is unbound under `set -u` in
  an interactive shell. The worker setup (lines 83–93) never sets `RUN`. Fix:
  write the two lead paths from `F1-lead-decisions-f1c.md` and `RUN` as
  literals.
- P6 (yellow), lines 769–770. R9 regression. "Diagnostics hold
  `Permission denied`" has no command in step 23 (line 700) or step 26. Fix:
  add `head -c 4096 "$1/diagnostics" | grep -c 'Permission denied'` to the
  call 7 D6 command.
- P7 (yellow), lines 828–848. Step 28 prose needs the boot and the peer
  revalidation before the delete. The block has neither. Fix: put the boot
  re-read of line 719 and the step 9 block before line 837.
- P8 (yellow), line 297. `spid` from `server.pid` has no start-ticks test in
  step 9. Fix: compare with `server.start`.
- P9 (yellow), line 385. "`BOOT` differs from the boot of the seed record"
  names no source for the expected value. Fix: name the record field and the
  read, or drop the clause.

## Closed as written

R1, R2, R5, R6, R7, R8, R9 (modes and receipt read), R10 to R16, T1, T2, T4,
T5 (no placeholder). The step 11 guest command passes `bash -n` and `dash -n`.

## Lead decisions after this review

- The stock record as a process-table read stands. The step 9 scan that reads
  `comm` and `stat` of the four stock VMs, to exclude them, is the same class
  of read.
- The shared registry data directory is pending the acceptance of the user.
  With the S2 read-only bind it is a construction-level guarantee. If the user
  does not accept it, the scope gets a private copy of the data directory
  instead. Implement S2 now. Do not implement the private copy until the lead
  asks for it.
