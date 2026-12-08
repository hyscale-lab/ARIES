# X2 untraced stock control: result

**Status: not run.** The operator stopped before any launch. The pinned X2 pilot cannot run an untraced replay without a code change. No service, scope, seed copy, VM, checkpoint, trace or teardown occurred. No code changed. No push.

## 1. The gap

The X2 kit `pilot.py` accepts only the two direct trace modes. Three lines bind it to the tracer:

- `kit/pilot.py:14`: `MODE = sys.argv[4] if len(sys.argv) > 4 else 'direct-shadow'; assert MODE in ('direct-shadow', 'direct-execute')`. The default is `direct-shadow`. Any other argument stops the pilot at this line, before `prepared/` is made (`pilot.py:27`).
- `kit/pilot.py:74`: the `run-pilot.py` command always includes `--freight-live-trace MODE`.
- `kit/pilot.py:58–66`: the pilot always stages `strace` and `verify.py` in the guest at `/opt/aries-freight-direct` and sets their owner to 0:0.

The X1 kit `pilot.py` is byte-identical to the X2 copy (both `a99d42d2…`). The two `run-pilot.py` copies are also identical (`8baf871a…`).

The untraced stock checkpoint mode exists one layer below the pilot:

- `scripts/zb-trace/stock/run-pilot.py:265` accepts `--freight-live-trace off`. The flag can also be absent (`run-pilot.py:107–113`).
- The runner inserts no tracer for `off` or for an absent flag. `traceBefore` runs only for `on` and the optimistic or direct modes (`cmd/aries-agentenv-replay/main.go:175–181`, `freight_lifecycle.go:51`). The helper gets `--freight-live-trace off` (`lifecycle.go:69–71`).
- `checkpoint.py:292–300,323`: with `off`, `traced` is false, `trace_status` is `off`, and no `boundary()` call runs.
- `run-pilot.py:137–139`: with `off`, the guest points and host cuts stay active, as in the historical OFF-stock arm (32 guest points).

Only `pilot.py` blocks the mode. But the approved X2 cgroup-join form execs `pilot.py` (`X2-memory-operator-plan.md:51–53`). The pilot does the VM start, roster, probe staging, replay, both oracles and the owned cleanup (`pilot.py:27–101`). The operator cannot reach `run-pilot.py … off` without replacing the pilot. That is a new procedure, which the approval does not cover.

**Policy note for the two untraced forms.** They differ in the elapsed next-request deadline veto:

- `off`: the runner passes `--next-request-ns` (`freight_lifecycle.go:189–194`). `checkpoint.py:339–340` keeps the veto because `off` is not a direct mode. A boundary reached after its deadline stays live. On the X2 shadow timing, calls 2 and 3 reached Consider after their deadlines (`X2-shadow-result.md:24`); that arm published 13 times. This is the historical OFF-stock policy.
- Absent flag: the helper gets `next_request_ns=0` and applies no veto. It checkpoints at each eligible idle boundary, as the X2 direct modes do, without the tracer. This form also gives no guest points and no host cuts (`run-pilot.py:137–139`, `checkpoint.py:310–312`, `main.go:175`). The first-reply guest measures would be unavailable. This is not the historical OFF-stock form.

`off` is thus the only untraced form that keeps the X2 measurement probes and matches the OFF-stock policy.

The historical OFF-stock reference used `--freight-live-trace off` with the `full-stock-shadow-v1` kit (`pilot.py:3,17`; runner `08b030d1…`; `checkpoint.py d4991239…`). That kit is not the X2 kit.

## 2. Verified identities (read-only)

Local, 2026-12-01:

| Item | SHA-256 | Result |
|---|---|---|
| X2 kit `sha256sums` | `8c038a91f3dcc758931e40f4e437e9a043531827468575c8bb1cd2fcbb04072c` | `sha256sum --strict -c` passed |
| X2 `checkpoint.py` | `a56492287b6747d155140de9c8498c2a3df5c04fb0fb04abb2dd43003a196811` | matches X2 handoff |
| X2 `runner` | `a14157174c2346239eabf0b7fb8758c51ff6ac3f70101d16a1343ba3c8ffcfbc` | matches X1 and X2 pins |
| X2 `run-pilot.py` | `8baf871adfe77e089e352b20242caa8a7e52f4484aacedb08a9cc33e9ec6a695` | identical in X1 |
| X2 `pilot.py` | `a99d42d2d1fc7c4e62913771a2bc90a3a627a988b801e141ea7d82b54899ece8` | identical in X1 |
| X1 kit `sha256sums` | `e25fd422ec80ba9952ef88e0c446f99b73fa5d722466f2a24dafa7d2645ae9da` | passed; only `checkpoint.py` differs from X2 |

Kit paths: `/tmp/opencode/x2-no-deadline.OzisCX/kit-build.QwYGOh/kit` and `/tmp/opencode/x1-execute.yd81T2/kit`. Go line references are from `/tmp/opencode/x2-no-deadline.OzisCX/x2-assembled`, the source of the frozen runner.

Worker, x86_64, `2026-12-01T13:04:50Z`, through the authorized SSH wrapper, operator account, no sudo:

- Both X2 spool kit copies match the five digests above: `f1-native-bf4d7fea…` (shadow) and `f1-native-947a8a08…` (execute).
- Launcher `F1C-scope-serve.sh` `d645d682e4639d11e0c9fca4cfabe655a3c929faaa3e3dd554d1a96480f5ba0b`, teardown `F1C-scope-teardown.sh` `92ce107646d63e162eacce6172d1e491d6912fc82c89201fcc7e6c1946b0735d` and `parent-seed.json` `7d725507213d97ff469c3c1d8d9a9b7f596ccae98a30ec995ead5011ce177170` match the X1 and X2 pins.
- No live unit matches `x2-freight-*`, `f1-*` or `*freight*`. Four `firecracker` processes run, all in `agentenv-stock-reopen.service`.
- The eight stock tasks match the X2 execute launcher record of `2026-12-01T12:02:34Z` by PID, start ticks and command name:

| PID | Start ticks | Command |
|---:|---:|---|
| 355422 | 718745 | bash |
| 355434 | 718760 | docker-registry |
| 355435 | 718760 | server |
| 355475 | 718765 | uvm-ublk-daemon |
| 392879 | 5619431 | firecracker |
| 581641 | 8234399 | firecracker |
| 583774 | 8388916 | firecracker |
| 584020 | 8409722 | firecracker |

- The X2 execute spool still reports `pilot_exit=0` and the teardown line `closed: server, registry, ublk daemon and serve script exited; stock set unchanged (8 tasks)` at `2026-12-01T12:18:48Z`.
- Not re-read: the external meter `/local/freight-optimistic-pair.zCxOIi/v2/scope-fence.py` is root-only (`Permission denied`). X2 verified `bfda3029…`. The operator did not elevate for this preflight.

## 3. Not done

No systemd unit, cgroup join, seed copy, VM, checkpoint, trace, guest root command or teardown. No sudo. No worker file changed. No code or executable script written. No push. No delegation. No cancellation or timeout occurred.

## 4. Comparison

The control column is empty, not zero. Reference cells are from `X2-execute-result.md:47–57`. Host cells give covered mean MiB; covered GiB·s; coverage.

| Measure | Resident reference | OFF-stock reference | X2 shadow | X2 execute | X2 untraced control |
|---|---:|---:|---:|---:|---:|
| Replay session, s | 717.401 | 758.048 | 795.663 | 783.324 | not run |
| Median request to first reply, s | 0.806 | 3.753 | 6.653 | 4.665 | not run |
| Median dispatch to first reply, s | 0.330 | 0.491 | 0.378 | 0.430 | not run |
| First-reply guest Linux use, MiB | 224.53 | 234.50 | 222.09 | 231.74 | not run |
| First-reply workload charge, MiB | 20.59 | 32.90 | 29.92 | 31.68 | not run |
| First-reply feed charge, MiB | 15.46 | 15.15 | 14.63 | 14.74 | not run |
| Host service charge | 1,862.58; 1,302.595; 99.82% | 1,716.54; 1,267.455; 99.74% | 4,185.39; 3,249.988; 99.93% | 3,783.90; 2,893.887; 99.98% | not run |
| Workload VMM PSS | 272.72; 190.689; 99.80% | 46.45; 32.838; 95.51% | 65.38; 48.781; 96.02% | 62.22; 45.389; 95.36% | not run |
| Selected file residency | 697.47; 487.093; 99.68% | 1,391.83; 993.950; 96.47% | 3,672.18; 2,758.775; 96.69% | 3,341.18; 2,519.618; 98.58% | not run |
| First in-session service charge, bytes | 1,772,404,736 | 1,795,133,440 | 4,081,037,312 | 4,059,996,160 | not run |
| First selected-file residency, bytes | 647,086,080 | 645,427,200 | 2,918,535,168 | 2,942,341,120 | not run |
| Device `8:0` read / write, bytes | 104,267,776 / 3,674,112 | 113,864,704 / 8,445,952 | 152,494,080 / 11,927,552 | 172,511,232 / 43,577,344 | not run |
| Publications | 0 | not in the X2 record | 13 | 7 | not run |
| Logical differential snapshot bytes | 0; no publication | not in the X2 record | 1,609,423,293 | 1,234,530,071 | not run |
| Startup prefetch bytes read | not in the X2 record | not in the X2 record | 2,024,599,552 | 1,824,153,600 | not run |

Sources: `X2-shadow-result.md:28–38`, `X2-execute-result.md:47–63`, `/tmp/opencode/team.lQMPNH/tester-to-lead-resident-native-v2-final-audit.txt:17–19,29–31`.

## 5. What this shows

The control did not run. It shows nothing about the source of the high X2 host service charge. The question stays open.

The X2 arms are the only measurements in the X2 setup, and both carry the direct tracer. Two setup properties stay confounded with tracing:

1. The seed copy takes place inside the measured cgroup. The first in-session charge is 4,081,037,312 bytes in X2 shadow and 4,059,996,160 bytes in X2 execute, against 1,795,133,440 bytes in OFF-stock.
2. The direct tracer, its guest staging and its 13 trace exports run in each X2 arm.

Only an untraced arm in the same cgroup setup can separate these two properties.

## 6. Decision for the lead

No option was started.

- **A. Pilot change that admits `off`.** `pilot.py:14` accepts `off`. `pilot.py:74` then passes `--freight-live-trace off` with no other change; `run-pilot.py`, `checkpoint.py` and the runner already accept it. Decide if `pilot.py:58–66` keeps or skips the tracer staging. This needs a new kit pin, tester and reviewer decisions, then this control run. `off` keeps the deadline veto, as the historical OFF-stock arm did.
- **B. A, plus a `checkpoint.py` change** to drop the veto for `off`, if the control must mirror the X2 no-veto policy. This is a larger change and a different policy from OFF-stock.
- **C. An operator procedure that calls `run-pilot.py` directly.** It must replicate the pilot start, staging, oracles and cleanup. This is new executable text, which the approval does not cover.
- **D. No control.** The question stays open.
