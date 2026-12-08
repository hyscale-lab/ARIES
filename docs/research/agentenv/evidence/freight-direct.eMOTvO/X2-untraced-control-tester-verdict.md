# X2 untraced control: tester verdict

**PASS — all requested local checks passed. No kit or repository files changed.**

- Kit diff: PASS. My `diff -rq` found only `pilot.py` and `sha256sums` changed.
- Digests: PASS. `pilot.py` is `fd7e8a12332fcf7aec82fb3dff5763270653cbb3609c087cc2f154560a381adc`; `sha256sums` is `b8c4620cf08447507245dbff71f2023e9575347be7e0142bb25d60aa9a44ed01`. Frozen checkpoint (`a5649228…`), runner (`a1415717…`), and `run-pilot.py` (`8baf871a…`) match the ticket. Manifest check passes.
- Pilot change: PASS. `off` is admitted; default remains `direct-shadow`; unknown mode fails at line 14 before `prepared/` exists. The eight direct-staging operations match by AST. The `off` branch has one statement: it writes `prepared/freight-live-pins.json`.
- Frozen `off` policy: PASS. My synthetic check returned checkpoint / `stock_checkpoint` before deadline, then live / `next_request_already_due` at and after deadline. It called first-reply and pre-publish probes and the first-reply host cut in all cases. `live_boundary.boundary` was not called.
- Runner and Go source: PASS. Off reads only `restored-id`, `roster.json`, `snapshot.txt`, and `freight-live-pins.json` from `prepared/`. The pins document is not consumed for off; identity is called only on traced/optimistic paths. The runner sends `trace-probe`, not `trace-before`, for off.
- Existing tests: PASS. `test_checkpoint` and `test_freight_release`: 12 tests. `check_x2.py -v`: 20 subtests, no failures.

Note: the ticket also expects `prepared/result.json` before the local `aenv` failure. The code creates `prepared/`, then fails before its first `dump()`, so `result.json` is absent. This does not change the requested checks above, but that ticket acceptance sentence is not met.
