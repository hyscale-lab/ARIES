# X2 cold-seed off: run result

**Status: completed.** One native Freight Dispatch replay ran in mode `off` (stock checkpoints, no syscall tracing) inside the X2 measurement setup, with the seed files dropped from the page cache before the pilot launch. The pilot completed 15 requests, dispatches and replies, and 61 wait start/end pairs. Both final oracles passed. There were 14 stock publications, 14 restores and no tracer event or tracer file. The approved teardown closed the scope. The stock scope did not change.

**Answer.** With the seed dropped, the untraced arm measures a covered mean service charge of 1,945.16 MiB. The traced shadow arm in the same starting state measured 2,033.82 MiB. The same untraced arm with the seed cached (warm X2 setup) measured 4,292.46 MiB. The historical references measured 1,862.58 MiB (resident) and 1,716.54 MiB (OFF-stock). The cold arms are 4.4% to 13.3% above the references. The seed cache charged to the unit explains the high X2 service charge in both arms.

## 1. Run record

| Item | Value |
|---|---|
| Run ID | `aa78f836f12ed19535a2630863a48bf48f49cb9c02ca82966a840d02eedfdc04` |
| Worker spool | `/users/vvtrunov/f1-native-aa78f836f12ed19535a2630863a48bf48f49cb9c02ca82966a840d02eedfdc04` |
| Scope | `/local/zb-study3-stock/f1-aa78f836f12ed19535a2630863a48bf48f49cb9c02ca82966a840d02eedfdc04` |
| Unit | `x2-freight-aa78f836….service`, cgroup `/system.slice/x2-freight-aa78f836….service` |
| Control kit `sha256sums` | `b8c4620cf08447507245dbff71f2023e9575347be7e0142bb25d60aa9a44ed01` |
| Control kit `pilot.py` | `fd7e8a12332fcf7aec82fb3dff5763270653cbb3609c087cc2f154560a381adc` |
| `checkpoint.py`, runner, `run-pilot.py` | `a5649228…`, `a1415717…`, `8baf871a…`, equal to X2 |
| Launcher, teardown, CLI wrapper, seed manifest | `d645d682…`, `92ce1076…`, `e9e013d7…`, `7d725507…`, equal to the X1 and X2 pins |
| External meter | `bfda302941c44802c8e8b58c415b3c74aa7c846119ef2bac7b2b1ca1c275cfc7` |
| Pilot command | approved X2 join form, `… /usr/bin/python3 -B "$KIT/pilot.py" "$KIT" "$SCOPE" "$RUN" off` |

Local checks before transfer: the control kit passed `sha256sum --strict -c`. Worker checks after transfer: the kit manifest passed, the five digests matched, no `prepared/`, no `__pycache__`.

Timeline (UTC, worker clock):

| Time | Step |
|---|---|
| 17:26:06Z | Read-only preflight: cgroup v2, `sudo -n`, the same eight stock tasks, four `firecracker` processes all stock, no live unit, meter digest matched |
| 17:26:27Z | Launcher `--check` printed `CHECK-PASS` |
| 17:26:41Z | `systemd-run` (same properties as X2) |
| 17:27:24Z | Launcher copied and verified 23 seed files; catalog seed-only |
| 17:27:46Z | `serving`. Server PID `869268`, start ticks `24268702`. Registry data bind `ro,relatime`. No default route. `stock-after: 8 tasks, 4 firecracker` |
| after `serving` | Membership: serve `868718/24264291`, server `869268/24268702`, registry `869243/24268597`, ublk `869301/24268707` in the unit cgroup; pool VMMs `869351`, `869352`; observer outside; `MainPID` = `serve.pid` |
| 17:28:06–17:28:10Z | Seed-evict step (section 2) |
| 17:28:35Z | Pilot launched and joined the service cgroup |
| 17:29:32Z | `session_start`, monotonic `242813993114828` |
| 17:42:27Z | `session_end`, monotonic `243577697014196` |
| 17:42:50Z | Pilot exit `0`; meter loop ended after the pilot |
| 17:44:12–17:44:15Z | Teardown `--check` passed, then `closed: … stock set unchanged (8 tasks)` |

Pilot and VMM identity: pilot PID `870554`, start ticks `24275741`, cgroup `0::/system.slice/x2-freight-aa78f836….service`. Source VM `01a232a6-b90c-7c61-8e1b-227636c0f89c`. Socket attribution and `SO_PEERCRED` binding gave workload VMM PID `869351`, start ticks `24268720`, a service member. The cold first restore took 9 s (2 s in the warm control run). Membership witness at monotonic `242767046400276`: VMM and pilot in the unit cgroup, zero stock members, observer not a member. Whole series: 857 meter rows, zero meter failures, zero member rows with the stock cgroup, zero member rows outside the unit cgroup, all 15 workload VMM identities of the internal PSS sampler joined to meter rows, runner in 767 rows. The internal PSS sampler stayed inside the unit cgroup, as in X2.

## 2. Seed-evict step (before and after evidence)

Actor: the root observer outside the unit (`session-1669.scope`). Command at 17:28:08Z, 1,163.0 ms: for each of the 23 keys of the frozen manifest, open `$SCOPE/home/snapshot-store/repository/<key>` read-only, `os.fsync(fd)`, `os.posix_fadvise(fd, 0, 0, os.POSIX_FADV_DONTNEED)`, close. The command read the mincore count of each file before and after its own call. It changed no file content.

| Measure | Before | After |
|---|---:|---:|
| Unit `memory.current`, bytes | 3,311,112,192 | 255,938,560 |
| `memory.stat file`, bytes | 3,217,326,080 | 220,614,656 |
| `memory.stat anon`, bytes | 20,705,280 | 20,705,280 |
| `memory.stat kernel`, bytes | 73,080,832 | 14,618,624 |
| Resident bytes in the 23 seed files (mincore) | 2,996,711,424 of 2,996,656,708 | 0 |
| File probe: selected seed files resident bytes | 57,344 (3 files) | 0 (3 files) |
| Members (PID, command) | bash, docker-registry, server, uvm-ublk-daemon, 2 firecracker | the same six |

Unit charge fell by 3,055,173,632 bytes (2,913.64 MiB). All 23 files show 0 resident bytes after the command. The file probe shows 0 for `firecracker-manifest.json`, `memory-startup.pack` and `vm_state.bin`. Both required conditions held. Member PSS after the eviction: 56,085,504 bytes together. Receipts: `accounting/seed-evict-{before,after}-{service,files}.json`, `accounting/seed-evict-command.json` (per-file rows), `accounting/seed-evict-check.json`.

## 3. Mode evidence (`off`)

- `freight_experiment_configuration`: `freight_live_trace_mode: off`, `live_tracing_enabled: false`, `selection: stock`, `arm: stock`.
- 15 `freight_boundary` events: 14 `action=checkpoint, reason=stock_checkpoint` and one `action=live, reason=tool_progress` (call 12, step 17). All 15 have `trace_status=off` and `nominated=false`. No other reason occurred; `next_request_already_due` did not occur.
- Zero `freight_trace_*` events in `lifecycle.jsonl` and `events.jsonl`. Zero `freight-direct-*` and `freight-trace-*` files in `prepared/out` (264 entries). Zero skip events.
- `prepared/freight-live-pins.json` is present (161 bytes). `prepared/direct-staging.txt` and `result.json:direct_staged_ns` are absent.
- No tool or lifecycle cancellation or timeout: 15 replies, none with `native_error`; 44 `freight_operation_end` events, all `ok`.

## 4. Lifecycle and replies

- Both oracles passed: `freight_oracle_end` `ok`, `execution_ok`, `artifact_matches`; artifact `c9b3af97…f6363`; independent script hash `b043a495…be95`; `pilot_exit=0`.
- 14 publications (calls 1–11, 13–15), 14 restores, catalog from one record to 15. The pilot deleted the owned inspection VM `01a232b3-3c10-7020-a636-71c81222272c`; `empty_after` true; the independent wrapper read an empty roster. Retention 30.0 s.
- 61 wait start and 61 wait end rows. The final wait was 13.025 ms at rollout line 153.
- First statuses: `0` for 13 calls, `1` for call 7, `-1` for call 12. Call 12 completed later (`passive_process_completion`).
- Stream hashes against the cold shadow, X2 shadow, X2 execute and warm control receipts: 11 replies match all four on both streams (calls 1–10, 12). Calls 11, 13 and 14 differ on stderr and call 15 differs on stdout in every arm-to-arm comparison made so far. Call 8 first returned `0` here and in the warm control, `-1` in the three traced arms. These observations do not establish equal work or a cause for a reply difference.

Per call (request to first reply, dispatch to first reply, status, boundary reason):

| Call | Step | s | s | Status | Boundary |
|---:|---:|---:|---:|---:|---|
| 1 | 4 | 0.787 | 0.301 | 0 | stock_checkpoint |
| 2 | 5 | 9.432 | 0.127 | 0 | stock_checkpoint |
| 3 | 6 | 6.320 | 0.138 | 0 | stock_checkpoint |
| 4 | 7 | 5.686 | 0.121 | 0 | stock_checkpoint |
| 5 | 8 | 5.430 | 0.133 | 0 | stock_checkpoint |
| 6 | 9 | 2.796 | 0.325 | 0 | stock_checkpoint |
| 7 | 11 | 2.603 | 0.101 | 1 | stock_checkpoint |
| 8 | 12 | 14.090 | 8.778 | 0 | stock_checkpoint |
| 9 | 13 | 2.519 | 0.129 | 0 | stock_checkpoint |
| 10 | 14 | 3.830 | 1.383 | 0 | stock_checkpoint |
| 11 | 16 | 6.043 | 3.552 | 0 | stock_checkpoint |
| 12 | 17 | 3.698 | 1.161 | -1 | live, tool_progress |
| 13 | 18 | 3.191 | 2.756 | 0 | stock_checkpoint |
| 14 | 19 | 5.319 | 2.804 | 0 | stock_checkpoint |
| 15 | 20 | 3.338 | 0.767 | 0 | stock_checkpoint |

## 5. Accounting

Method: the baseline method of `X2-memory-operator-plan.md` and `DERIVATION.md`, identical to the X2 operator's. Recomputation of the four earlier X2-setup spools with the same commands reproduced every published value (`accounting/host-series-check.json`). The analysis and the added step ran as inline commands; no script file was created.

Host cells give covered mean MiB; covered GiB·s; coverage. X2 execute is context only.

| Measure | **Cold off** | Cold shadow | Warm control (`off`) | Warm X2 shadow | X2 execute | OFF-stock reference | Resident reference |
|---|---:|---:|---:|---:|---:|---:|---:|
| Replay session, s | **763.704** | 789.513 | 761.765 | 795.663 | 783.324 | 758.048 | 717.401 |
| Median request to first reply, s | **3.830** | 6.666 | 3.939 | 6.653 | 4.665 | 3.753 | 0.806 |
| Median dispatch to first reply, s | **0.325** | 0.441 | 0.262 | 0.378 | 0.430 | 0.491 | 0.330 |
| First-reply guest Linux use, MiB | **248.00** | 234.23 | 237.72 | 222.09 | 231.74 | 234.50 | 224.53 |
| First-reply workload charge, MiB | **33.20** | 40.36 | 33.15 | 29.92 | 31.68 | 32.90 | 20.59 |
| First-reply feed charge, MiB | **15.63** | 18.21 | 14.67 | 14.63 | 14.74 | 15.15 | 15.46 |
| Host service charge | **1,945.16; 1,449.706; 99.93%** | 2,033.82; 1,565.362; 99.83% | 4,292.46; 3,190.646; 99.92% | 4,185.39; 3,249.988; 99.93% | 3,783.90; 2,893.887; 99.98% | 1,716.54; 1,267.455; 99.74% | 1,862.58; 1,302.595; 99.82% |
| Workload VMM PSS | **47.12; 33.456; 95.20%** | 65.58; 48.611; 96.14% | 46.35; 32.996; 95.70% | 65.38; 48.781; 96.02% | 62.22; 45.389; 95.36% | 46.45; 32.838; 95.51% | 272.72; 190.689; 99.80% |
| Selected file residency | **1,422.26; 1,017.153; 95.89%** | 1,535.73; 1,146.183; 96.80% | 3,597.68; 2,579.605; 96.39% | 3,672.18; 2,758.775; 96.69% | 3,341.18; 2,519.618; 98.58% | 1,391.83; 993.950; 96.47% | 697.47; 487.093; 99.68% |
| First in-session service charge, bytes | **1,997,656,064** | 1,908,445,184 | 4,369,092,608 | 4,081,037,312 | 4,059,996,160 | 1,795,133,440 | 1,772,404,736 |
| First selected-file residency, bytes | **647,659,520** | 636,166,144 | 2,996,699,136 | 2,918,535,168 | 2,942,341,120 | 645,427,200 | 647,086,080 |
| Device `8:0` read / write, bytes | **111,853,568 / 10,293,248** | 130,748,416 / 10,989,568 | 151,552 / 39,575,552 | 152,494,080 / 11,927,552 | 172,511,232 / 43,577,344 | 113,864,704 / 8,445,952 | 104,267,776 / 3,674,112 |
| Publications | **14** | 13 | 14 | 13 | 7 | 13 | 0 |
| Logical differential snapshot bytes | **1,135,820,334** | 1,430,129,085 | 1,176,698,414 | 1,609,423,293 | 1,234,530,071 | 1,093,527,997 | 0; no publication |
| Startup prefetch bytes read | **2,086,424,576** | 2,053,038,080 | 2,277,609,472 | 2,024,599,552 | 1,824,153,600 | not in the X2 record | not in the X2 record |

Sources: `X2-shadow-result.md:28–38`, `X2-execute-result.md:47–63`, `X2-untraced-stock-run-result.md`, `X2-cold-seed-shadow-result.md`, `/tmp/opencode/team.lQMPNH/tester-to-lead-resident-native-v2-final-audit.txt:17–19,29–31`, `/tmp/opencode/team.lQMPNH/freight-pair-accounting/DERIVATION.md`.

Cold off details:

- Session window `[242813993114828, 243577697014196]`, 763.704 s. Service series: 764 points. File series: 747 points, 17 rows without complete file residency, 29 distinct selected inode sets. The selected set had three seed files with 0 resident bytes until `checkpoint-cache-paths.json` appeared 1.9 s before `session_start`; it then held 22 files with 611,454,976 resident bytes, read back by the cold first restore.
- Device `8:0` endpoints `[242814050238339, 242814074891129]` and `[243577230771394, 243577248552297]` (763.177 s). Counters: read 661,151,744 → 773,005,312; write 843,956,224 → 854,249,472. The read counter at session start is 661,151,744 here and 155,189,248 in the warm control: the cold start read the seed back from `8:0` before the session. Device `259:17` lacks a complete delta; devices are not summed. These are service-accounted counters, not physical media traffic.
- Differential layer bytes 1,135,230,976 of 1,135,820,334 logical snapshot bytes. Prefetch read equals requested for all 14 restores (130,236,416 to 181,719,040 bytes each).
- Meter: 857 rows in `accounting/cgroup.jsonl`, zero failures, `cgroup.stderr` empty, loop span 857.2 s.
- Guest points: 60 checked points (staged-ready 1, pre-tool 15, first-reply 15, pre-publish 14, restore-ready 14, post-artifact-oracle 1). All ACK, nonce, role, boot and final-provider checks passed. Phase medians (guest / workload / feed MiB): pre-tool 240.92 / 9.62 / 16.64; pre-publish 246.83 / 22.79 / 16.14; restore-ready 240.37 / 20.15 / 16.14; staged-ready 270.03 / 2.01 / 19.48; post-artifact-oracle 228.17 / 32.92 / 14.72. The per-step first-reply table against the four other X2-setup arms is in `accounting/session-summary.json` (`first_reply_guest_comparison`).

**Workload VMM PSS note.** The baseline method counts an absent VMM as PSS 0. This arm has 165 live rows and 590 exited rows in session. A live-only series (supplementary) gives 226.87 MiB over 151.005 s (19.77%); cold shadow live-only is 237.02 MiB.

## 6. What the run shows

1. Dropping the 23 seed files before the pilot launch removed 3,055,173,632 bytes from the unit charge before any replay work (3,311,112,192 → 255,938,560).
2. The untraced arm then measured 1,945.16 MiB covered mean service charge, against 4,292.46 MiB for the same arm with the seed cached. The first in-session charge fell from 4,369,092,608 to 1,997,656,064 bytes; the first selected-file residency from 2,996,699,136 to 647,659,520 bytes, equal to the historical values (645,427,200 and 647,086,080).
3. In the cold starting state the traced shadow arm measures 88.66 MiB (4.6%) more service charge than the untraced arm; in the warm state the untraced arm measured 107.07 MiB more than the traced arm. The service charge does not track tracing in either state. It tracks the seed cache and the published-file cache of the unit.
4. The cold arms are 82.58 MiB (4.4%) to 228.62 MiB (13.3%) above the resident and OFF-stock references.
5. Observed latencies from one run per arm: session 763.704 s (OFF-stock 758.048; resident 717.401; cold shadow 789.513); median request to first reply 3.830 s (OFF-stock 3.753; cold shadow 6.666).

## 7. Residual differences from the original setup (as listed in the approval)

- The `home/deps` and `home/ublk` copies stay charged inside the unit. They total 204,438,076 bytes on disk (177,286,020 and 27,152,056). After the eviction the unit carried 220,614,656 bytes of `file` charge, which includes these copies. The original setup charged them to the operator who ran the copy, outside the measured unit. The warm shadow arm kept 142,786,560 bytes of `file` charge after its eviction: the two runs differ in how much of these copies stayed cached.
- The original setup dropped the seed before the service started. This run dropped it after `serving`, with the server, registry, ublk daemon and two pool VMMs already running (PSS 56,085,504 bytes together after the eviction).
- The cold first restore read the seed back inside the unit before the session: 611,454,976 resident bytes in the 22 selected files at `session_start`, and a device `8:0` read counter of 661,151,744 bytes at the first in-session sample (155,189,248 in the warm control).
- The systemd unit, the F1C launcher and the stock read-only registry bind are the X2 forms, not the historical service scripts.

## 8. What the run does not show

- One run per arm. No variance, no repeat, no causal decomposition of the remaining 83 to 229 MiB gap to the references.
- The `direct-execute` arm in this starting state was not run. The lead assigns it.
- Equal work is not established: the cold off arm published 14 times, the cold shadow arm 13; reply streams differ at calls 11, 13, 14 and 15 across all arms; the first status of call 8 differs between traced and untraced arms.
- Device attribution does not show physical media traffic. The pre-session read-back on `8:0` (about 506 MB more than the warm control) is an observation, not a measured quantity of the replay.
- Service charge, VMM PSS and file residency are separate series and must not be summed or subtracted.

## 9. Receipts

Worker spool `$HOME/f1-native-aa78f836f12ed19535a2630863a48bf48f49cb9c02ca82966a840d02eedfdc04`. Full list `accounting/SHA256SUMS` (`4bd018027e6262347b88c315ef484cf8df0387303cf297276dc941bb8db7c87c`). SHA-256:

| File | SHA-256 |
|---|---|
| `accounting/seed-evict-before-service.json` | `40e2efba6ed03255fb4195dc19738ca81754852bec6fa02ff57308f3431860fc` |
| `accounting/seed-evict-before-files.json` | `632a409047d5d74865beec7255d6a44e29ee851b4c0661fe8030a2fd40e0ab7b` |
| `accounting/seed-evict-command.json` | `5d68b749643fc5e9e19388c7435dd6f8f97805fed90303f9ba69c04cea96bc74` |
| `accounting/seed-evict-after-service.json` | `1589a92905dbfa5755619ed86525ea9da5d4c145fec5dbeef28537d1b170cc99` |
| `accounting/seed-evict-after-files.json` | `d5141d56b0cbc20670f2bf0d439041959d72ea21f9294ae8593535e4e4c0ba17` |
| `accounting/seed-evict-check.json` | `bbb0715aba23406215c787483ae4e5a89127dc0d8030abcf67e0e53147be9079` |
| `accounting/cgroup.jsonl` (857 rows) | `1ec353829fd599abaf57634a0ef59e2bebfcae79f541b1fb72573547301f914e` |
| `accounting/session-summary.json` | `02b5eaa870edb4bd6eb2d950029c0895eafb8382f746ee9558e4d590430b07d0` |
| `accounting/host-series-check.json` | `4e4fcd77649c3a448777c056ca215438c8f38bdf8ba4f5aec7fabb65109a18af` |
| `accounting/initial-membership.json` | `6e39aff7b5f7420e8fce9c41ebf9eafccf05a565e79e2830db785709b9a294af` |
| `accounting/preflight-service.json` (post-eviction) | `cc7bf0bf478560cd0d6309ec7cee7cd0b7b9d43db009fd5c5f0821ec122cd4c2` |
| `accounting/preflight-files.json` (post-eviction) | `80b556a3d5cfe6fc2335f91cc6ca74ec0efcacf82b18beb8cd8b3aa949aff541` |
| `accounting/preflight.txt` | `4007661801d391b15b81bf813f0323ae17db558e90b0a8aa4edfe4b10c1c19ec` |
| `accounting/membership.txt` | `4ce5bdfa3c1c2bd4155dc44d9001b9062620f8ee917773048a7abce7c7b2f281` |
| `accounting/stock-after.txt` | `c5043155d6dfe2b84a1d86d440362ddf2c5a6377e0393448fe69c8b163f94032` |
| `scope-serve.log` | `ec7e070e36f5954f2728654c58844e00a0b67779789b4d552c0a50ba852443e4` |
| `scope-teardown.log` | `c1a22877a6b5f0b2ea330da9a0e7738f70d41ab957acca0568fc05345571e1a4` |
| `pilot-exit.txt` | `2320dd78dee2dd9ddfd94333e88fd7270c7deb9f95ff973658410719404cd958` |
| `raw/pilot-console.log` | `d33dc1514e3119bb79f14891216bb3a0fbe8659f8c8dbf161b23b8b0a6ff64d5` |
| `raw/final-roster/stdout` | `37517e5f3dc66819f61f5a7bb8ace1921282415f10551d2defa5c3eb0985b570` |
| `kit/prepared/result.json` | `79219b24fc178e4aef20e93a41edac2dfb5cd90ed42a029d53176fcc199770de` |
| `kit/prepared/freight-live-pins.json` | `7920696ca8465d9a76fd972f7c537eaba497afd58151658155ccedfcea2e1b41` |
| `kit/prepared/out/events.jsonl` | `dffa79d17879a929a865428297709b5b85a6c5bfa9622e922de18954aa8b18dd` |
| `kit/prepared/out/lifecycle.jsonl` | `d54cd6c4395a0846580557ebf3bc64c8992e58d6903f53bdc69e67bc55929e6c` |
| `kit/prepared/out/host.jsonl` | `82329c005d33e78247c79ebfc23529e164035aa71f02959bbd580e46925ad93a` |
| `kit/prepared/out/host-cuts.jsonl` | `1cebb0462b0e5eab6ee8936a6c0ccc6b1917cb301ac26af66320a00e9a4fe206` |
| `kit/sha256sums`, `kit/pilot.py` | `b8c4620c…ed01`, `fd7e8a12…1adc` |

The spool also retains `accounting/{initial-membership-sample.json,initial-vmm,unit-properties,unit-after,pilot-launch,meter-launch,devices}.txt/json`, the 60 checked points with their `memory-*.json` and `point-*.jsonl` files, 14 `pack-*.bin` manifests, `bindings.json` and `checkpoint-cache-paths.json`.

## 10. Closure and limits

- Teardown `--check` passed; TERM went to server `869268` only; the launcher logged `exit=0`. The unit is `inactive (dead)`, `Result=success`, its cgroup disappeared, no `x2-freight-*`, `f1-*` or `*freight*` unit is loaded, no experiment process remains. The scope directory stays as evidence.
- After the run the eight stock tasks are the same as before (PID, start ticks, command name). Four `firecracker` processes run, all in the stock unit.
- No code or executable file was created. The seed-evict command, the meter loop, the pilot exit wrapper and the analysis were inline commands. No permission was relaxed. No push. No delegation. The `direct-execute` arm was not started.
- Root use: the approved X2 forms plus the approved seed-evict command and one read-only size read of `home/deps` and `home/ublk` in the owned scope after the run.
