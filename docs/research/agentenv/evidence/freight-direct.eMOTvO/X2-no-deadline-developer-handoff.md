# X2 developer handoff

- Commit: `194acee649ccc2e2b98b47237c013c3ac638c0a6`, parent `9fbc1a01aec1f0a6d802e1a982b47c387e14458f`.
- Branch: `experiment/freight-x2-no-deadline`. Clean worktree: `/tmp/opencode/x2-no-deadline.OzisCX/aries`.
- Tracked change: `scripts/snapshot-trace/freight-direct.patch`. The assembled `scripts/zb-trace/stock/checkpoint.py` changes two lines:
  - Line 339, `Pilot.consider`: apply the elapsed-deadline veto only if `live_trace not in DIRECT_MODES`.
  - Line 466, `Pilot.optimistic_transition`: apply the elapsed-deadline veto only if `a.freight_live_trace not in DIRECT_MODES`. Keep the progress veto for all modes.

The deadline remains in the boundary and transition receipts. Skip still requires a following request and a prior publication from the same arm. The final checkpoint still uses stock publication. The two guards do not change trace checks, tool completion, VM ownership, restore lineage, or no-publication proof. They also leave the diagnostic timeout exception and the tool and lifecycle timeouts in place.

## Go inspection

Paths below refer to the assembled source at `/tmp/opencode/x2-no-deadline.OzisCX/x2-assembled`.

- `cmd/aries-agentenv-replay/freight_lifecycle.go:173–205` sends the real deadline to the provider. It accepts a direct-execute skip for a proposed checkpoint if the deadline is positive. It does not compare the deadline with the current time.
- `pkg/replay/harbor/checkpoint.go:68–109` keeps the tool-progress and following-work checks. It computes the deadline from the recording cursor and the waits before the next request.
- `pkg/replay/harbor/run.go:307–353` keeps the wait targets. `pkg/replay/harbor/replay_clock.go:113–158` allows an elapsed wait to finish. `pkg/replay/harbor/checkpoint.go:173–231` waits for the pending transition and restores the VM before pre-tool work. The original targets can remain due while actual dispatch waits for restore.
- The X1 and X2 assembled sources differ only in the two Python conditions. The X2 kit uses the frozen X1 runner. No Go rebuild was necessary.

## Assemble a fresh kit

Run:

```sh
bash /tmp/opencode/x2-no-deadline.OzisCX/assemble_x2.sh
```

The script prints the fresh kit path. It verifies the frozen X1 kit and manifest at `/tmp/opencode/x1-execute.yd81T2/kit`. It copies the pre-direct assembly tree into a new private directory and applies the overlay from the exact X2 commit. It copies only the assembled `checkpoint.py` into a fresh copy of the X1 kit, replaces that digest in the manifest, and checks all entries and the runner digest.

The local pre-direct tree at `/tmp/opencode/x2-no-deadline.OzisCX/pre-direct` is a copy of `/home/user/ntu/aries/.worktrees/freight-optimistic-live-skip/.cache/check-optimistic-census-15s`. Applying the base `9fbc1a0` direct overlay to that tree produced a byte-for-byte match with frozen X1 `checkpoint.py`.

Verified X2 kit: `/tmp/opencode/x2-no-deadline.OzisCX/kit-build.QwYGOh/kit`. Only `checkpoint.py` and its one manifest entry differ from the frozen X1 kit.

- X2 `checkpoint.py` SHA-256: `a56492287b6747d155140de9c8498c2a3df5c04fb0fb04abb2dd43003a196811`.
- X2 `sha256sums` SHA-256: `8c038a91f3dcc758931e40f4e437e9a043531827468575c8bb1cd2fcbb04072c`.
- X1 and X2 runner SHA-256: `a14157174c2346239eabf0b7fb8758c51ff6ac3f70101d16a1343ba3c8ffcfbc`.

## Repeat local checks

```sh
root=/tmp/opencode/x2-no-deadline.OzisCX
x1=/tmp/opencode/x1-execute.yd81T2/kit
kit="$root/kit-build.QwYGOh/kit"

PYTHONPATH="$x1/scripts/zb-trace/stock" python3 -B "$root/check_x2.py" -v
PYTHONPATH="$kit/scripts/zb-trace/stock" python3 -B "$root/check_x2.py" -v
(cd "$kit/scripts/zb-trace/stock" && python3 -B -m unittest -v test_checkpoint test_freight_release)
(cd "$kit" && sha256sum --strict --quiet -c sha256sums)
git -C "$root/aries" diff --check 9fbc1a0 HEAD
```

- The focused check ran before the fix against the local X1 assembly. Ten direct-mode subtests failed, including both independent deadline cases. The log is `$root/focused-red.log`.
- The focused check passed all 20 subtests against the final X2 kit. The cases cover deadlines before Consider and between the two checks, progress vetoes at both checks, a noncandidate, no next request, the final checkpoint, and the previous modes. The check uses synthetic trace receipts, census samples and VM responses. It runs the production roster, receipt and catalog checks.
- The existing checkpoint and Freight release tests passed: 12 tests. Both checksum manifests and `git diff --check` passed.

The local checks do not qualify a native run.
