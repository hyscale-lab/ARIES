# X2 untraced control: ticket

## Goal

One native Freight Dispatch replay with stock checkpoints and **no syscall tracing**, inside the exact X2 measurement setup (dedicated service cgroup, seed copied inside the measured cgroup, external meter, same one-second cadence). The run tells whether the high X2 host service charge comes from the setup or from tracing.

## Why a pilot change is necessary

The frozen X2 `kit/pilot.py` (`a99d42d2…`) admits only the two direct modes:

- `pilot.py:14` asserts `MODE in ('direct-shadow', 'direct-execute')`.
- `pilot.py:59–66` always stages `strace` and `verify.py` in the guest.
- `run-pilot.py:107–112` reads `prepared/freight-live-pins.json` for every mode except the direct modes, including `off`. The X2 pilot never writes that file.

The untraced `off` mode is complete below the pilot: `run-pilot.py:265`, `:137–139`; `checkpoint.py:292–300`, `:323`, `:339–340`; Go `main.go:175–181`, `freight_lifecycle.go:69–74`, `:153`. With `off`, the runner sends `trace-probe`, never `trace-before`, and `traceNonce` stays empty, so no tracer process is built.

`off` keeps the elapsed next-request veto (`checkpoint.py:339`) and the guest points and host cuts. This is the historical OFF-stock policy, which is the required reference.

## Scope: `pilot.py` only

1. Line 6 docstring: `Usage: pilot.py KIT SCOPE RUN [off|direct-shadow|direct-execute]`.
2. Line 14: `assert MODE in ('off', 'direct-shadow', 'direct-execute')`. The default stays `direct-shadow`.
3. Lines 59–66 move **unchanged** into the `else:` branch of `if MODE == 'off':`. The `off` branch writes `(prep/'freight-live-pins.json')` with `json.dumps({'live-export': POINTS['live-export'], 'strace': TRACER})` and one comment line that says why: `run-pilot.py` copies the document for every non-direct mode, and `off` never reads it (the only reader is `live_boundary.py:208`, inside `boundary()`, which runs only when `traced` is true).
4. Nothing else changes. `run-pilot.py`, `checkpoint.py`, the runner, the probes, `pair_cleanup.py`, the launcher and the teardown stay byte-identical. Line 74 keeps `--freight-live-trace MODE`.

## Kit

Build in a fresh `mktemp -d /tmp/opencode/x2-off-kit.XXXXXX` from a copy of the frozen X2 kit `/tmp/opencode/x2-no-deadline.OzisCX/kit-build.QwYGOh/kit` (manifest `8c038a91f3dcc758931e40f4e437e9a043531827468575c8bb1cd2fcbb04072c`). Change `pilot.py` and its one line in `sha256sums`. Keep `pilot-off.patch` (`diff -u` of the two `pilot.py` files) in the work directory. Do not modify the X2 kit or the X1 kit.

## Acceptance

- `sha256sum --strict --quiet -c sha256sums` passes in the new kit.
- `diff -rq` between the X2 kit and the new kit lists only `pilot.py` and `sha256sums`.
- Unchanged digests: `checkpoint.py` `a56492287b6747d155140de9c8498c2a3df5c04fb0fb04abb2dd43003a196811`, runner `a14157174c2346239eabf0b7fb8758c51ff6ac3f70101d16a1343ba3c8ffcfbc`, `run-pilot.py` `8baf871adfe77e089e352b20242caa8a7e52f4484aacedb08a9cc33e9ec6a695`. Record the new `pilot.py` and `sha256sums` digests.
- Mechanical AST check: the `If` node with test `MODE == 'off'` has a one-statement body that writes `freight-live-pins.json`; each statement of its `orelse` has the same `ast.get_source_segment` as the X2 lines 59–66 in order; lines 1–58 and 67–101 differ from X2 only at lines 6 and 14.
- Scratch copies, never the frozen kits: with the X2 copy, `python3 -B pilot.py KIT SCOPE RUN off` stops with `AssertionError` at line 14 and creates no `prepared/`. With the new copy, `off` passes line 14 and creates `prepared/result.json` before it stops at the local `aenv list` call (line 34). An unknown mode still stops at line 14.
- `off` policy, synthetic check: with `freight_live_trace='off'`, `Pilot.consider` (a) before the deadline returns the proposed checkpoint with reason `stock_checkpoint` and never calls `live_boundary.boundary`; (b) at or after `next_request_ns` returns action `live` with reason `next_request_already_due`. The first-reply and pre-publish probes and host cuts run in both cases.
- Existing tests pass: `test_checkpoint` and `test_freight_release` (12). `/tmp/opencode/x2-no-deadline.OzisCX/check_x2.py -v` passes its 20 subtests against the new kit.
- Reading check: for `off`, the only `prep/` files that `run-pilot.py` reads are `restored-id`, `roster.json`, `snapshot.txt` and `freight-live-pins.json`.

## Out of scope

No native launch, no worker access, no checkpoint policy change, no change to the direct modes, no new dependency, no repository commit (`pilot.py` is kit material, not a tracked file).

## Dependencies

The X2 kit pin. The native run waits for the tester and reviewer decisions and for lead approval.
