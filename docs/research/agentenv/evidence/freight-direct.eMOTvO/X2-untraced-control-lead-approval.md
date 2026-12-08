# X2 untraced control: lead approval

Valid only if `X2-untraced-control-tester-verdict.md` says **pass** and the independent reviewer returned **no blocker**.

## Approved run

One native Freight Dispatch replay in the exact X2 measurement setup, with the control kit `/tmp/opencode/x2-off-kit.aiuGtx/kit`:

- `pilot.py` `fd7e8a12332fcf7aec82fb3dff5763270653cbb3609c087cc2f154560a381adc`
- `sha256sums` `b8c4620cf08447507245dbff71f2023e9575347be7e0142bb25d60aa9a44ed01`
- `checkpoint.py` `a5649228…`, runner `a1415717…`, `run-pilot.py` `8baf871a…`, probes, `pair_cleanup.py`, launcher `d645d682…`, teardown `92ce1076…`: identical to X2.

Mode argument: `off`. Command form: `pilot.py KIT SCOPE RUN off`.

## Conditions

- Use the exact `systemd-run`, membership, pilot cgroup join, external meter and file probe forms from `X2-memory-operator-plan.md` and `X2-memory-lead-approval.md`: fresh `x2-freight-$RUN.service`, fresh scope, fresh seed copy inside the measured cgroup, same one-second cadence, operator and external meter outside the service cgroup, pilot's internal PSS sampler inside.
- Verify the control kit and stock identities before any launch. The stock service and its four VMs stay untouched except approved process metadata and the read-only registry bind.
- `off` stages no tracer. Expect no `freight-direct-*` file and no `freight_trace_*` event. `freight_boundary` reasons can only be `stock_checkpoint`, `next_request_already_due` or `tool_progress`. Any `optimistic_candidate`, any skip, or any missing `prepared/freight-live-pins.json` means the wrong mode ran: stop and report.
- `direct_staged_ns` and `direct-staging.txt` do not exist in `off`. Do not use them as brackets.
- Keep all 15 calls, 61 waits and both oracles. Any tool or lifecycle cancellation or timeout stops the run and reaches the lead immediately.
- Collect the same accounting as X2: replay session, request and dispatch to first reply, publications, logical differential snapshot bytes, startup prefetch bytes, service device `8:0` read and write, guest Linux use and workload and feed charges at first reply, covered mean, integral and coverage for service charge, workload VMM PSS and selected file residency, and the first in-session service charge and file residency.
- Use the owned cleanup and the approved teardown. No new code, no new executable script, no permission relaxation, no push.

## Review record

Reviewer (GLM‑5.4 high): clear, no blocker. One non-blocking nit: the comment at `pilot.py:60` says only `Pilot.audit` calls `live_boundary.identity()`. `before()` (`live_boundary.py:264`) and `boundary()` (`:366`) also call it. All three callers run only in traced modes, so `off` still never reads the pin document. The kit stays as reviewed; the comment is left unchanged.

## Output

Write `/tmp/opencode/freight-direct.eMOTvO/X2-untraced-stock-run-result.md` with results, raw receipt pins, and a like-for-like comparison with X2 shadow, X2 execute and the historical OFF-stock and resident references. State what the run shows and what it does not show.
