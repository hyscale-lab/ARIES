# F1C launcher and run plan revision 3: final review findings

Source: reviewer session `ses_dd22eb0f4ffefOihqNv2newsaV`, 2026-11-30. Digests:
launcher `761f4306…`, plan `d6131d44…`. Verdict: clear on all reviewed items.
Three one-line launcher fixes and one plan fix must be in the digest that the
lead approves. The tester passed revision 3: 96 of 96 mocks and seven
behavioral probes (`F1C-tester-verdict-rev3.md`).

## `F1C-scope-serve.sh`

- L1, line 52. The ERR trap is not inherited by functions without `set -E`. A
  failure inside a function gives no `STOP` line, only exit 1. Fix:
  `set -Eeuo pipefail`.
- L2, line 125. R1 proves that `/` is private only. A `shared:` mount under
  `/local` or `/etc` would pass R1 and propagate the two binds to the host.
  `--propagation private` is recursive, so this is defense only. Fix:
  `grep -q 'shared:' /proc/self/mountinfo && refuse 'R1 a mount is shared'`.
- L3, line 273. `data-mount` takes the first mountinfo entry. If the data
  directory is a mount point on the host, the line shows the lower `rw` entry,
  and plan step 2 stops on a correct scope. Fix: take the last entry:
  `$5 == d {o=$6} END{print o}'`.
- Optional, lines 319–324. Move the four `trap` lines above line 319, so that
  the EXIT trap exists before the first scope step of all.

## `F1-native-run-plan.md`

- PL1, line 109. `mkdir -m 0700 "$SPOOL" "$SPOOL/raw"`: step 0 (line 153)
  created `$SPOOL` already. The command fails with `File exists`, status 1.
  Under "stop on first failure" this line can stop the run. Fix:
  `mkdir -m 0700 "$SPOOL/raw"; [ "$(stat -c %a "$SPOOL")" = 700 ] || echo 'stop: SPOOL mode'`.
- PL2, line 504 and line 621. Step 14 prose tests `rc`; the capture at line 501
  is `crc`. The marker text at line 621 says `$OUT/rc.txt`; the code uses
  `$OUT/cli/rc.txt`. Fix the two texts.

## Note for the approval

`realpath -e "$STOCK_HOME"` at line 137 is a path lookup of the stock home
entry, not a file read. The lead approval names it.
