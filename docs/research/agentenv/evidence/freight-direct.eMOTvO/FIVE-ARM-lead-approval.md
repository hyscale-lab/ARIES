# Five-arm native set: lead approval

Valid only if `FIVE-ARM-tester-verdict.md` ends with **pass** for kit version 5 and the independent reviewer returned **no blocker** for version 5.

## Kit

`/tmp/opencode/x3-five-arm-kit.oblwix/kit`, version 5:

- `pilot.py` `4559fa61b2e9b438c078938e63351b52a10e61e90b99efb177d52f09a0f75cec`
- `checkpoint.py` `1c23f6fbfe69b78ab3bd18f68aefb01f85c0fa53efa0e7a63d22cd74c5cdeabf`
- `trace-wrap` `15ee17c623c61e3ed341e313b0637a02ba14e03a9cd2deb47d32eed5ad118995`
- `sha256sums` `d8cba41f3a9e0f08c5ea1d6e847fbec332c85d204ddf21b0f7f2b756262819ef`
- Runner `a1415717…`, `run-pilot.py` `8baf871a…`, probes, `pair_cleanup.py`, launcher, teardown, seed manifest, meter: identical to the X2 and cold-seed runs.

## Step 1: guest preflight in a throwaway scope

Before the five arms, verify the assumptions that the tester could not verify locally (`FIVE-ARM-tester-verdict.md`, "Guest preflight assumptions"). Use one fresh scope with the same launcher, seed copy and unit form, and no replay. Start one VM from the seed with the same CLI call the pilot uses. In the workload container, read-only except for the wrapper's own call directory: Python 3 version 3.7 or later; `/usr/bin/python3 -ISB` works; `os.fork` and the `statistics` module import; `/bin/true` exists; the default exec user is root; upload the kit `trace-wrap` to `/opt/aries-freight-direct/` as the pilot does for arm 3 and run it once with `/bin/true`; confirm the three files and the exit status 0. Delete the VM, run the approved teardown, and confirm that the stock set is unchanged. If any assumption fails, stop and report; do not start arm 1.

## Step 2: five arms

Order 1 to 5, back-to-back, each in a fresh `x2-freight-$RUN.service`, fresh scope and fresh seed copy: `resident`, `stock-all`, `machinery`, `direct-execute`, `direct-execute-clean`.

- Same procedure as the cold-seed runs: identity checks, systemd unit, pilot cgroup join, external meter and file probe, operator and meter outside the service cgroup, the inline seed-evict step between `serving` and the pilot launch with the before and after samples, and the required fall of the unit charge and zero resident bytes on the selected seed files.
- Mode evidence per arm, recorded before the replay is trusted: `resident` and `stock-all` have no tracer file; `machinery` has the wrapper staged and its startup measurement in `direct-staging.txt`; `direct-execute` and `direct-execute-clean` have the kit tracer staged; `direct-execute-clean` shows `freight_call_dir_removed` events and no call directory older than the running call in the guest after each decision, as far as the receipts show.
- Any wrong mode, failed membership check, tool or lifecycle cancellation or timeout, or missing seed-evict condition: stop and report immediately.
- Keep all 15 calls, 61 waits, both oracles and the approved teardown. Never touch the stock scope beyond approved process metadata and the read-only registry bind.

## Accounting per arm

The same set as the cold-seed runs, plus: `memory.stat` split of the service charge (anonymous, file, shared, kernel), per-role PSS (provider server, registry, ublk daemon, workload VMM, other VMMs, replay driver and helpers), `cpu.stat` CPU seconds (usage, user, system), pressure stall totals (memory, I/O, CPU; some and full), and the snapshot machinery durations (median checkpoint time, median restore time, median release time, from the lifecycle events). For `resident` arms, verify after the run from the receipts: zero publications, the same VM from first to last, 15 replies and 61 waits.

## Output

Write `FIVE-ARM-<arm>-result.md` for each arm and `FIVE-ARM-set-result.md` for the set: results, raw receipt pins, the like-for-like table grouped by resource, reply parity against arm 1 (status, stdout, stderr per call), and what the set does and does not show. No new code or executable file, no permission relaxation, no push, no delegation.
