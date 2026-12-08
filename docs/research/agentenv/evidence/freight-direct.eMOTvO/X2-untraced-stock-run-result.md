# X2 untraced stock control: run result

**Status: completed.** One native Freight Dispatch replay ran in mode `off` (stock checkpoints, no syscall tracing) inside the exact X2 measurement setup. The pilot completed 15 requests, dispatches and replies, and 61 wait start/end pairs. Both final oracles passed. There were 14 stock publications, 14 restores and no tracer event or tracer file. The approved teardown closed the scope. The stock scope did not change.

**Answer to the question.** The high host service memory of the X2 runs does not come from syscall tracing. It comes from the measurement setup. Without tracing, the covered mean service charge was 4,292.46 MiB. X2 shadow measured 4,185.39 MiB and X2 execute 3,783.90 MiB in the same setup. The two historical references measured 1,862.58 MiB (resident) and 1,716.54 MiB (OFF-stock) in their different setup.

## 1. Run record

| Item | Value |
|---|---|
| Run ID | `1502d660f6f5506005d2db32f87ef60d5831afe2931a86627e29293c0eb4a82d` |
| Worker spool | `/users/vvtrunov/f1-native-1502d660f6f5506005d2db32f87ef60d5831afe2931a86627e29293c0eb4a82d` |
| Scope | `/local/zb-study3-stock/f1-1502d660f6f5506005d2db32f87ef60d5831afe2931a86627e29293c0eb4a82d` |
| Unit | `x2-freight-1502d660f6f5506005d2db32f87ef60d5831afe2931a86627e29293c0eb4a82d.service`, cgroup `/system.slice/x2-freight-1502d660….service` |
| Control kit `sha256sums` | `b8c4620cf08447507245dbff71f2023e9575347be7e0142bb25d60aa9a44ed01` |
| Control kit `pilot.py` | `fd7e8a12332fcf7aec82fb3dff5763270653cbb3609c087cc2f154560a381adc` |
| `checkpoint.py`, runner, `run-pilot.py` | `a5649228…`, `a1415717…`, `8baf871a…`, equal to X2 |
| Launcher, teardown, CLI wrapper, seed manifest | `d645d682…`, `92ce1076…`, `e9e013d7…`, `7d725507…`, equal to the X1 and X2 pins |
| External meter | `/local/freight-optimistic-pair.zCxOIi/v2/scope-fence.py`, `bfda302941c44802c8e8b58c415b3c74aa7c846119ef2bac7b2b1ca1c275cfc7` |
| Pilot command | `sudo -n /bin/bash -ec '<X2 join text>' x2-pilot … /usr/bin/python3 -B "$KIT/pilot.py" "$KIT" "$SCOPE" "$RUN" off` |

Local checks before transfer: the control kit passed `sha256sum --strict -c`; `diff -rq` against the frozen X2 kit lists only `pilot.py` and `sha256sums`; the frozen X2 and X1 kits still pass. Worker checks after transfer: the kit manifest passed and the five digests above matched; the kit copy had no `prepared/` and no `__pycache__`.

Timeline (UTC, worker clock):

| Time | Step |
|---|---|
| 13:34:39Z | Read-only preflight: cgroup v2, `sudo -n` available, the same eight stock tasks, four `firecracker` processes all stock, no live `x2-freight-*`, `f1-*` or `*freight*` unit, meter digest matched |
| 13:34:54–13:35:13Z | Launcher `--check` printed `CHECK-PASS` with the primary backing |
| 13:35:30Z | `systemd-run` with `MemoryAccounting`, `CPUAccounting`, `IOAccounting`, `StandardOutput=append:$SPOOL/scope-serve.log`, `StandardError=inherit` |
| 13:36:18Z | Launcher copied and verified 23 seed files; catalog holds only the seed record |
| 13:36:36Z | `serving`. Server PID `850750`, start ticks `22882109`. Registry data bind `ro,relatime`. No default route. `stock-before == stock-after` (8 tasks, 4 firecracker) |
| 13:37Z | Preflight meter and file-probe samples. Meter loop started (one-second cadence, root observer outside the service cgroup) |
| 13:38:06Z | Pilot launched and joined the service cgroup |
| 13:38:40Z | `session_start`, monotonic `228962427705142` |
| 13:51:22Z | `session_end`, monotonic `229724192495602` |
| 13:51:57Z | Pilot exit `0`; meter loop ended after the pilot |
| 13:53:37–13:53:40Z | Teardown `--check` passed, then `closed: server, registry, ublk daemon and serve script exited; stock set unchanged (8 tasks)` |

Unit and membership record:

- `systemctl show`: `ActiveState=active`, `MemoryAccounting=yes`, `CPUAccounting=yes`, `IOAccounting=yes`, `MainPID=850177` equal to `serve.pid`.
- Members with the unit cgroup: serve `850177/22877242`, server `850750/22882109`, registry `850722/22882004`, ublk `850786/22882195`, both pool VMMs `850834`, `850835`. The observer ran in `session-1567.scope`, outside.
- Pilot: PID `852050`, start ticks `22892823`, cgroup `0::/system.slice/x2-freight-1502d660….service`, `comm python3`. The console log holds the three join lines as in X2.
- Source VM `01a231d3-b476-72c1-bc04-2007712f01d8`. Socket attribution and `SO_PEERCRED` binding gave workload VMM PID `850834`, start ticks `22882202`, a service member.
- Membership witness at monotonic `228930229040277`–`228930247551177`: VMM and pilot in the service cgroup; zero stock members; observer not a member.
- Whole series: 833 meter rows, zero meter failures, zero member rows with the stock cgroup, zero member rows outside the service cgroup. All 15 workload VMM identities of the internal PSS sampler appear in meter rows. The replay runner appears in 764 rows. The internal PSS sampler stayed inside the service cgroup, as in X2.

## 2. Mode evidence (`off`)

- `freight_experiment_configuration`: `freight_live_trace_mode: off`, `live_tracing_enabled: false`, `selection: stock`, `arm: stock`.
- 15 `freight_boundary` events: 14 `action=checkpoint, reason=stock_checkpoint` and one `action=live, reason=tool_progress` (call 12, step 17). All 15 have `trace_status=off` and `nominated=false`. No other reason occurred. The `off` boundary event does not record `next_request_ns`; no boundary stayed live for a due request.
- Zero `freight_trace_*` events in `lifecycle.jsonl` and `events.jsonl`. Zero `freight-direct-*` and `freight-trace-*` files in `prepared/out` (264 entries). Zero skip events.
- `prepared/freight-live-pins.json` is present (161 bytes). `prepared/direct-staging.txt` and `result.json:direct_staged_ns` are absent. They were not used as brackets.
- No tool cancellation or timeout: 15 replies, none with `native_error`; 44 `freight_operation_end` events, all `ok`. No lifecycle cancellation or timeout occurred.

## 3. Lifecycle and replies

- Both oracles passed. `freight_oracle_end`: `ok`, `execution_ok`, `artifact_matches` true; artifact `c9b3af97…f6363`. The independent script hash is `b043a495…be95`. `pilot_exit=0`.
- 14 publications (calls 1–11, 13–15), 14 restores (13 in session and the final inspection), catalog from one record to 15. The pilot deleted the owned inspection VM `01a231df-d915-7be3-a387-ecad95a648df`; `empty_after` true. The independent wrapper read an empty roster (`[]`). Retention 30.0 s.
- 61 wait start and 61 wait end rows. The final wait was 12.053 ms at rollout line 153.
- First statuses: `0` for 13 calls, `1` for call 7, `-1` for call 12. Call 12 completed later (`passive_process_completion`).
- Comparison with X2 (receipts of both X2 spools): 14 of 15 first statuses are equal in both X2 arms. Call 8 first returned `0` here and `-1` in both X2 arms. Stream hashes: 11 replies match both X2 arms on both streams (calls 1–10, 12). Calls 11, 13 and 14 differ on stderr; call 15 differs on stdout. X2 shadow and execute had the same four differences between them, as did the historical resident and OFF-stock arms.
- These observations do not establish equal work or a cause for a reply difference.

## 4. Accounting

Method: the baseline method of `X2-memory-operator-plan.md` and `DERIVATION.md`. Brackets wholly inside the session; adjacent valid midpoints less than 2.5 s apart; trapezoids; no extrapolation; a break at an invalid sample, a VMM identity or state change, or a selected inode-set change. Recomputation of both X2 spools with the same commands reproduced every published X2 value exactly (`accounting/host-series-check.json`). The analysis ran as inline commands; no script file was created.

Host cells give covered mean MiB; covered GiB·s; coverage.

| Measure | Resident reference | OFF-stock reference | X2 shadow | X2 execute | **X2 untraced control** |
|---|---:|---:|---:|---:|---:|
| Replay session, s | 717.401 | 758.048 | 795.663 | 783.324 | **761.765** |
| Median request to first reply, s | 0.806 | 3.753 | 6.653 | 4.665 | **3.939** |
| Median dispatch to first reply, s | 0.330 | 0.491 | 0.378 | 0.430 | **0.262** |
| First-reply guest Linux use, MiB | 224.53 | 234.50 | 222.09 | 231.74 | **237.72** |
| First-reply workload charge, MiB | 20.59 | 32.90 | 29.92 | 31.68 | **33.15** |
| First-reply feed charge, MiB | 15.46 | 15.15 | 14.63 | 14.74 | **14.67** |
| Host service charge | 1,862.58; 1,302.595; 99.82% | 1,716.54; 1,267.455; 99.74% | 4,185.39; 3,249.988; 99.93% | 3,783.90; 2,893.887; 99.98% | **4,292.46; 3,190.646; 99.92%** |
| Workload VMM PSS | 272.72; 190.689; 99.80% | 46.45; 32.838; 95.51% | 65.38; 48.781; 96.02% | 62.22; 45.389; 95.36% | **46.35; 32.996; 95.70%** |
| Selected file residency | 697.47; 487.093; 99.68% | 1,391.83; 993.950; 96.47% | 3,672.18; 2,758.775; 96.69% | 3,341.18; 2,519.618; 98.58% | **3,597.68; 2,579.605; 96.39%** |
| First in-session service charge, bytes | 1,772,404,736 | 1,795,133,440 | 4,081,037,312 | 4,059,996,160 | **4,369,092,608** |
| First selected-file residency, bytes | 647,086,080 | 645,427,200 | 2,918,535,168 | 2,942,341,120 | **2,996,699,136** |
| Device `8:0` read / write, bytes | 104,267,776 / 3,674,112 | 113,864,704 / 8,445,952 | 152,494,080 / 11,927,552 | 172,511,232 / 43,577,344 | **151,552 / 39,575,552** |
| Publications | 0 | 13 | 13 | 7 | **14** |
| Logical differential snapshot bytes | 0; no publication | 1,093,527,997 | 1,609,423,293 | 1,234,530,071 | **1,176,698,414** |
| Startup prefetch bytes read | not in the X2 record | not in the X2 record | 2,024,599,552 | 1,824,153,600 | **2,277,609,472** |

Sources: `X2-shadow-result.md:28–38`, `X2-execute-result.md:47–63`, `/tmp/opencode/team.lQMPNH/tester-to-lead-resident-native-v2-final-audit.txt:17–19,29–31`, `/tmp/opencode/team.lQMPNH/freight-pair-accounting/DERIVATION.md`.

Control details:

- Session window `[228962427705142, 229724192495602]`, 761.765 s. Service series: 762 points. File series: 749 points, 12 rows without complete file residency, 28 distinct selected inode sets. The set had three seed files before `checkpoint-cache-paths.json` appeared (0.5 s before `session_start`), then 22 files, then up to 120 files at the end.
- Device `8:0` endpoints `[228962913814347, 228962938649036]` and `[229724070617376, 229724088502949]` (761.153 s between midpoints). Counters: read 155,189,248 → 155,340,800; write 705,941,504 → 745,517,056. Devices `259:15`, `259:16`, `259:17`, `259:18` and `(unknown)` lack complete session endpoints; they are not summed. These are service-accounted device counters, not physical media traffic.
- Differential layer bytes 1,176,109,056 of the 1,176,698,414 logical snapshot bytes. Prefetch read equals requested for all 14 restores (134,074,368 to 281,047,040 bytes each).
- Meter: 833 rows in `accounting/cgroup.jsonl`, zero failures, `cgroup.stderr` empty. The loop stopped on `pilot-exit.txt` (833 rows in 833.2 s).
- Guest points: 60 checked points (staged-ready 1, pre-tool 15, first-reply 15, pre-publish 14, restore-ready 14, post-artifact-oracle 1). All ACK, nonce, role, boot and final-provider checks passed. Phase medians (guest / workload / feed MiB): pre-tool 220.62 / 9.48 / 14.67; pre-publish 234.88 / 23.18 / 14.72; restore-ready 225.95 / 20.81 / 14.67; staged-ready 267.28 / 1.17 / 14.79; post-artifact-oracle 231.64 / 32.48 / 14.78.
- First-reply guest values per step are in the same range in all three X2-setup arms: guest 204–299 MiB, workload 5.7–95.2 MiB, feed 14.5–19.5 MiB. The per-step table is in `accounting/session-summary.json` (`first_reply_guest_comparison_x2`).

**Note on workload VMM PSS.** The baseline method counts an absent VMM (`status exited`, PSS 0) as a valid sample. In every X2-setup arm the VM is deleted at each checkpoint and restored before the next dispatch. The two long recorded waits (252.5 s and 66.5 s) fall in such absence. The control has 167 live rows and 590 exited rows in session. A live-only series (supplementary, not a substitute) gives 220.82 MiB over 153.012 s (20.09%). The same live-only computation on the X2 receipts gives 229.13 MiB (shadow) and 232.38 MiB (execute). The resident reference kept one live VM and measured 272.72 MiB by the baseline method.

Per call (request to first reply, dispatch to first reply, status, boundary reason):

| Call | Step | s | s | Status | Boundary |
|---:|---:|---:|---:|---:|---|
| 1 | 4 | 0.760 | 0.143 | 0 | stock_checkpoint |
| 2 | 5 | 10.159 | 0.105 | 0 | stock_checkpoint |
| 3 | 6 | 7.340 | 0.157 | 0 | stock_checkpoint |
| 4 | 7 | 6.142 | 0.231 | 0 | stock_checkpoint |
| 5 | 8 | 5.967 | 0.139 | 0 | stock_checkpoint |
| 6 | 9 | 2.884 | 0.262 | 0 | stock_checkpoint |
| 7 | 11 | 2.782 | 0.161 | 1 | stock_checkpoint |
| 8 | 12 | 8.202 | 2.656 | 0 | stock_checkpoint |
| 9 | 13 | 2.835 | 0.145 | 0 | stock_checkpoint |
| 10 | 14 | 3.707 | 1.061 | 0 | stock_checkpoint |
| 11 | 16 | 5.915 | 3.259 | 0 | stock_checkpoint |
| 12 | 17 | 3.939 | 1.161 | -1 | live, tool_progress |
| 13 | 18 | 3.318 | 2.889 | 0 | stock_checkpoint |
| 14 | 19 | 5.568 | 2.879 | 0 | stock_checkpoint |
| 15 | 20 | 3.614 | 0.874 | 0 | stock_checkpoint |

## 5. What the run shows

1. The X2 host service charge is a property of the X2 measurement setup. With no tracer, no trace export and no tracer staging, the covered mean service charge is 4,292.46 MiB. That is 107 MiB above X2 shadow and 509 MiB above X2 execute, and 2.3 to 2.5 times the two historical references.
2. The charge is present before the replay starts. The pre-pilot meter sample read 3,431,415,808 bytes with only the service, registry, ublk daemon and two empty pool VMMs as members (PSS 54.36 MiB together). The first in-session charge, 4,369,092,608 bytes, is already 2.2 to 2.4 times the full-session mean of the historical arms.
3. Selected file residency shows the same pattern: 3,597.68 MiB here, 3,672.18 and 3,341.18 MiB in X2, against 697.47 and 1,391.83 MiB in the historical arms. The X2 setup copies the 23 seed files inside the measured cgroup. The historical baselines copied them before service launch.
4. Guest memory is unchanged by host tracing or setup: 237.72 MiB guest Linux use at first reply, against 222.09 and 231.74 MiB in X2 and 224.53 and 234.50 MiB in the references.
5. The untraced control ran 33.9 s shorter than X2 shadow and 21.6 s shorter than X2 execute, and 3.7 s longer than OFF-stock. These are observed latencies from one run per arm.

## 6. What the run does not show

- It is one run. It does not give a variance or a causal decomposition of the service charge into page cache, provider memory and kernel memory. Service charge, VMM PSS and file residency are separate series and must not be summed or subtracted.
- It does not show which part of the setup makes the difference (seed copy inside the cgroup, the systemd unit, the pool VMMs, or the provider's own I/O). The file-residency series and the pre-pilot sample point to file cache, but the three-file probe read only 57,344 resident bytes before `checkpoint-cache-paths.json` enlarged the selected set.
- It does not show equal work across arms. The control published 14 times, X2 shadow 13 and X2 execute 7. Reply streams differ at calls 11, 13, 14 and 15, and the first status of call 8 differs.
- The device `8:0` read delta is 151,552 bytes here, against 152,494,080 and 172,511,232 bytes in X2. Device attribution does not establish physical media traffic or a cause for this difference.
- The control uses the `off` policy: the elapsed next-request veto stays active. No boundary reached it in this run, so the policy difference did not change the outcome here.
- The control is matched to X2 shadow and X2 execute only. The historical columns keep a different setup and are references, not matched arms.

## 7. Receipts

Worker spool `$HOME/f1-native-1502d660f6f5506005d2db32f87ef60d5831afe2931a86627e29293c0eb4a82d` (`/users/vvtrunov/…`). SHA-256:

| File | SHA-256 |
|---|---|
| `accounting/cgroup.jsonl` (833 rows) | `c4fa8042feafa5bb809d4d44ece5cf0b73cfd0906721e5f2cf90e1299f02f5a5` |
| `accounting/session-summary.json` | `2fb2e2335ec6f1a89c375898c565c532dafb2bc75b67020f5e9f83a5f52a3fea` |
| `accounting/host-series-check.json` | `902ad4f5d7dfdebe7274914cf666640f2943b96d17d12bb4d1f06470333e2b36` |
| `accounting/initial-membership.json` | `65a32a20bdb9ee71f4ce6aa112d76765916d201aab0066641aa2600b14a77584` |
| `accounting/initial-membership-sample.json` | `cc1f8667c14936109687a04a6573f97f39c8266a943edabc8d4e42464510742d` |
| `accounting/preflight-service.json` | `1e5fb82701db37ff4522978381a612bdabc46be34b9fb8bea169effa73617e49` |
| `accounting/preflight-files.json` | `c0e110f36c562fba9cc4e238138495700b2e4c5884be2146abbe044b9bebc549` |
| `accounting/preflight.txt` | `f290aa9bd9cfa25f98202095efa8193ddb37280346eb04c1e3e825b1f6e38f41` |
| `accounting/membership.txt` | `d124c30776ec11f3ae116843d5ccdf68ff4ea93c3620adb59242034f9281eebc` |
| `accounting/devices.json` | `3aff38f3304efe344b7f77f04ad3bf809804bc9326fdd4a74fd6fa01eaddc129` |
| `accounting/stock-after.txt` | `c5043155d6dfe2b84a1d86d440362ddf2c5a6377e0393448fe69c8b163f94032` |
| `scope-serve.log` | `ccb09cef568839b5da9c1839274b5636cf4f1bba9aec236233e011cd65cbbfae` |
| `scope-teardown.log` | `dc434d141714f78d2683a2d86319b6c312aca4feb60a51a064633bd7ff29a92f` |
| `pilot-exit.txt` | `2320dd78dee2dd9ddfd94333e88fd7270c7deb9f95ff973658410719404cd958` |
| `raw/pilot-console.log` | `dc8c06b7d438f1b3946cbb71b199cfb4d70d35ef5e8f0c4ab7c485a416989309` |
| `raw/final-roster/stdout` | `37517e5f3dc66819f61f5a7bb8ace1921282415f10551d2defa5c3eb0985b570` |
| `kit/prepared/result.json` | `31e7bc8d8a8fbf5fc00461fef437d04296331773dfe71d8896b6d1e5e2ac2110` |
| `kit/prepared/freight-live-pins.json` | `7920696ca8465d9a76fd972f7c537eaba497afd58151658155ccedfcea2e1b41` |
| `kit/prepared/out/events.jsonl` | `2c5eef898e93018b29f002046579cb64d4122e996f2356a2cc6843c63882413b` |
| `kit/prepared/out/lifecycle.jsonl` | `74c62568986cf72c0d9c1b8409099c96c62fcc648f5532cd43ae2c10141777b3` |
| `kit/prepared/out/host.jsonl` | `18c4b71f6b67732709b80febe60b711aa5da29d4cea9b32ca6ff73069c6f36d8` |
| `kit/prepared/out/host-cuts.jsonl` | `7bfcb04db7b7ee4286dc00bc4c21ef9d5225878d48d5403f8c0d905f59e73c97` |
| `kit/sha256sums`, `kit/pilot.py` | `b8c4620c…ed01`, `fd7e8a12…1adc` |

The full list is `accounting/SHA256SUMS` in the spool. The spool also retains `accounting/{unit-properties,unit-after,pilot-launch,meter-launch,initial-vmm}.txt`, the 60 checked points with their `memory-*.json` and `point-*.jsonl` files, 14 `pack-*.bin` manifests, `bindings.json` and `checkpoint-cache-paths.json`.

## 8. Closure and limits

- Teardown `--check` passed; TERM went to server `850750` only; the launcher logged `exit=0`. The unit is `inactive (dead)`, `Result=success`, its cgroup disappeared, and no `x2-freight-*`, `f1-*` or `*freight*` unit is loaded. The scope directory stays as evidence, as in X2.
- After the run the eight stock tasks are the same as before (PID, start ticks, command name). Four `firecracker` processes run, all in the stock unit.
- No code or executable file was created. The meter loop, the pilot exit wrapper and the analysis were inline commands. No permission was relaxed. No push. No delegation.
- Root use: the launcher `--check` and service (approved), the membership reads, the two preflight samples, the meter loop and file probe, the socket binding in the server mount namespace, the pilot join, the CLI wrapper roster read, and the teardown. All are the approved X2 forms.
