# X2 cold-seed shadow: run result

**Status: completed.** One native Freight Dispatch replay ran in mode `direct-shadow` inside the X2 measurement setup, with the seed files dropped from the page cache before the pilot launch. The pilot completed 15 requests, dispatches and replies, and 61 wait start/end pairs. Both final oracles passed. There were 13 publications, 13 restores and 13 trace exports; 8 calls were candidates. The approved teardown closed the scope. The stock scope did not change.

**Answer.** With the seed dropped, the traced shadow arm measures a covered mean service charge of 2,033.82 MiB. The same arm in the warm X2 setup measured 4,185.39 MiB. The two historical references measured 1,862.58 MiB (resident) and 1,716.54 MiB in the same class of starting state. The seed file cache charged to the unit explains the high X2 service charge. Tracing does not.

## 1. Run record

| Item | Value |
|---|---|
| Run ID | `3f5533a6daa2c9ab083acddfac8dae422fbf6c32044b570fd058262e2fa5d441` |
| Worker spool | `/users/vvtrunov/f1-native-3f5533a6daa2c9ab083acddfac8dae422fbf6c32044b570fd058262e2fa5d441` |
| Scope | `/local/zb-study3-stock/f1-3f5533a6daa2c9ab083acddfac8dae422fbf6c32044b570fd058262e2fa5d441` |
| Unit | `x2-freight-3f5533a6….service`, cgroup `/system.slice/x2-freight-3f5533a6….service` |
| Control kit `sha256sums` | `b8c4620cf08447507245dbff71f2023e9575347be7e0142bb25d60aa9a44ed01` |
| Control kit `pilot.py` | `fd7e8a12332fcf7aec82fb3dff5763270653cbb3609c087cc2f154560a381adc` |
| `checkpoint.py`, runner, `run-pilot.py` | `a5649228…`, `a1415717…`, `8baf871a…`, equal to X2 |
| Launcher, teardown, CLI wrapper, seed manifest | `d645d682…`, `92ce1076…`, `e9e013d7…`, `7d725507…`, equal to the X1 and X2 pins |
| External meter | `bfda302941c44802c8e8b58c415b3c74aa7c846119ef2bac7b2b1ca1c275cfc7` |
| Pilot command | approved X2 join form, `… /usr/bin/python3 -B "$KIT/pilot.py" "$KIT" "$SCOPE" "$RUN" direct-shadow` |

Local checks before transfer: the control kit passed `sha256sum --strict -c`. Worker checks after transfer: the kit manifest passed, the five digests matched, no `prepared/`, no `__pycache__`.

Timeline (UTC, worker clock):

| Time | Step |
|---|---|
| 17:00:57Z | Read-only preflight: cgroup v2, `sudo -n`, the same eight stock tasks, four `firecracker` processes all stock, no live unit, meter digest matched |
| 17:01:18Z | Launcher `--check` printed `CHECK-PASS` |
| 17:01:34Z | `systemd-run` (same properties as X2) |
| 17:02:19Z | Launcher copied and verified 23 seed files; catalog seed-only |
| 17:02:39Z | `serving`. Server PID `861563`, start ticks `24118255`. Registry data bind `ro,relatime`. No default route. `stock-after: 8 tasks, 4 firecracker` |
| after `serving` | Membership: serve `861000/24113566`, server `861563/24118255`, registry `861533/24118150`, ublk `861598/24118268` in the unit cgroup; pool VMMs `861659`, `861660`; observer outside; `MainPID` = `serve.pid` |
| 17:03:01–17:03:05Z | Seed-evict step (section 2) |
| 17:03:31Z | Pilot launched and joined the service cgroup |
| 17:04:26Z | `session_start`, monotonic `241308493922673` |
| 17:18:05Z | `session_end`, monotonic `242098006788073` |
| 17:18:11Z | Pilot exit `0`; meter loop ended after the pilot |
| 17:21:15–17:21:19Z | Teardown `--check` passed, then `closed: … stock set unchanged (8 tasks)` |

Pilot and VMM identity: pilot PID `862848`, start ticks `24125280`, cgroup `0::/system.slice/x2-freight-3f5533a6….service`. Source VM `01a2328f-c36f-7b20-b7ed-f44f642cf931`. Socket attribution and `SO_PEERCRED` binding gave workload VMM PID `861659`, start ticks `24118563`, a service member. The cold first restore took 8 s (2 s in the warm control run). Membership witness at monotonic `241261138401542`: VMM and pilot in the unit cgroup, zero stock members, observer not a member. Whole series: 882 meter rows, zero meter failures, zero member rows with the stock cgroup, zero member rows outside the unit cgroup, all 14 workload VMM identities of the internal PSS sampler joined to meter rows, runner in 793 rows. The internal PSS sampler stayed inside the unit cgroup, as in X2.

## 2. Seed-evict step (before and after evidence)

Actor: the root observer outside the unit (`session-1635.scope`). Command at 17:03:03Z, 1,181.6 ms: for each of the 23 keys of the frozen manifest, open `$SCOPE/home/snapshot-store/repository/<key>` read-only, `os.fsync(fd)`, `os.posix_fadvise(fd, 0, 0, os.POSIX_FADV_DONTNEED)`, close. The command read the mincore count of each file before and after its own call. It changed no file content.

| Measure | Before | After |
|---|---:|---:|
| Unit `memory.current`, bytes | 3,220,803,584 | 175,869,952 |
| `memory.stat file`, bytes | 3,129,839,616 | 142,786,560 |
| `memory.stat anon`, bytes | 21,110,784 | 21,110,784 |
| `memory.stat kernel`, bytes | 69,853,184 | 11,972,608 |
| Resident bytes in the 23 seed files (mincore) | 2,987,053,056 of 2,996,656,708 | 0 |
| File probe: selected seed files resident bytes | 57,344 (3 files) | 0 (3 files) |
| Members (PID, command) | bash, docker-registry, server, uvm-ublk-daemon, 2 firecracker | the same six |

Unit charge fell by 3,044,933,632 bytes (2,903.88 MiB). All 23 files show 0 resident bytes after the command; the largest is the 978,042,880-byte layer `sha256_1456c12c…` (968,384,512 resident before). The file probe shows 0 for `firecracker-manifest.json`, `memory-startup.pack` and `vm_state.bin`. Both required conditions held. Receipts: `accounting/seed-evict-{before,after}-{service,files}.json`, `accounting/seed-evict-command.json` (per-file rows), `accounting/seed-evict-check.json`.

Per-file rows (bytes): catalog record 10,627 / 12,288 → 0; `memory-startup.pack` 4,176 / 8,192 → 0; `vm_state.bin` 41,544 / 45,056 → 0; `firecracker-manifest.json` 553 / 4,096 → 0; the 19 managed-layer commits 24,576 to 978,042,880 bytes, all resident before, all 0 after.

## 3. Mode evidence (`direct-shadow`)

- `freight_experiment_configuration`: `freight_live_trace_mode: direct-shadow`, `live_tracing_enabled: true`, `selection: optimistic_live`, `arm: stock`.
- 13 `freight_trace_decision` events, all `status: trace_received`, `verifier_exit: 0`, `observer_drained: true`, `residue_removed: true`. 8 candidates (`no_concrete_effect_observed`): calls 1–7 and 15. 5 non-candidates published on the stock path: calls 9 and 10 (`concrete_effect`), calls 11, 13 and 14 (`unqualified_observation`). No decision for calls 8 and 12 (`tool_progress`, VM stayed live).
- 15 `freight_boundary` events: 13 `checkpoint` and 2 `live`. Reasons: `no_own_publication` 1, `optimistic_candidate` 6, `stock_checkpoint` 5, `final_oracle_stock` 1, `tool_progress` 2. This is the X2 shadow pattern.
- 13 `freight-direct-*.json` and 13 `freight-direct-*.syscalls` files in `prepared/out`. `prepared/direct-staging.txt` present; `result.json:direct_staged_ns = 241275835685117`. `freight-live-pins.json` absent, as in X2 (direct mode).
- Deadlines: calls 1, 2 and 3 reached Consider after their recorded deadlines (X2 shadow: 2 and 3). 6 of 13 transition rechecks ran after the deadline (X2 shadow: 4). The X2 no-veto policy applied; no deferral.
- No tool or lifecycle cancellation or timeout: 15 replies, none with `native_error`; 57 `freight_operation_end` events, all `ok`; no trace export or verifier timeout.

## 4. Lifecycle and replies

- Both oracles passed: `freight_oracle_end` `ok`, `execution_ok`, `artifact_matches`; artifact `c9b3af97…f6363`; independent script hash `b043a495…be95`; `pilot_exit=0`.
- 13 publications (calls 1–7, 9–11, 13–15), 13 restores, catalog from one record to 14. The pilot deleted the owned inspection VM `01a2329c-a825-7c21-8d85-8c6fa218061d`; `empty_after` true; the independent wrapper read an empty roster. Retention 30.0 s.
- 61 wait start and 61 wait end rows. The final wait was 12.812 ms at rollout line 153.
- First statuses: `0` for 13 calls, `1` for call 7, `-1` for calls 8 and 12. Calls 8 and 12 completed later (`passive_process_completion`).
- Stream hashes against the X2 shadow and execute receipts and the untraced control: 11 replies match all three on both streams (calls 1–10, 12). Calls 11, 13 and 14 differ on stderr and call 15 differs on stdout in every arm-to-arm comparison made so far. These observations do not establish equal work or a cause for a reply difference.

Per call (request to first reply, dispatch to first reply, status, boundary reason, trace verdict):

| Call | Step | s | s | Status | Boundary | Verdict |
|---:|---:|---:|---:|---:|---|---|
| 1 | 4 | 1.280 | 0.328 | 0 | no_own_publication | candidate |
| 2 | 5 | 11.758 | 0.207 | 0 | optimistic_candidate | candidate |
| 3 | 6 | 7.422 | 0.188 | 0 | optimistic_candidate | candidate |
| 4 | 7 | 7.444 | 0.192 | 0 | optimistic_candidate | candidate |
| 5 | 8 | 7.316 | 0.156 | 0 | optimistic_candidate | candidate |
| 6 | 9 | 4.123 | 0.441 | 0 | optimistic_candidate | candidate |
| 7 | 11 | 3.096 | 0.141 | 1 | optimistic_candidate | candidate |
| 8 | 12 | 17.249 | 10.171 | -1 | live, tool_progress | no decision |
| 9 | 13 | 0.952 | 0.131 | 0 | stock_checkpoint | concrete_effect |
| 10 | 14 | 5.294 | 2.294 | 0 | stock_checkpoint | concrete_effect |
| 11 | 16 | 9.537 | 6.611 | 0 | stock_checkpoint | unqualified_observation |
| 12 | 17 | 4.217 | 1.159 | -1 | live, tool_progress | no decision |
| 13 | 18 | 6.666 | 5.845 | 0 | stock_checkpoint | unqualified_observation |
| 14 | 19 | 9.065 | 6.054 | 0 | stock_checkpoint | unqualified_observation |
| 15 | 20 | 4.445 | 1.449 | 0 | final_oracle_stock | candidate |

## 5. Accounting

Method: the baseline method of `X2-memory-operator-plan.md` and `DERIVATION.md`, identical to the X2 operator's. Recomputation of the X2 shadow, X2 execute and untraced-control spools with the same commands reproduced every published value (`accounting/host-series-check.json`). The analysis and the added step ran as inline commands; no script file was created.

Host cells give covered mean MiB; covered GiB·s; coverage. The untraced control column is context, not a matched arm.

| Measure | Resident reference | OFF-stock reference | X2 shadow (warm) | **Cold-seed shadow** | Untraced control (warm) |
|---|---:|---:|---:|---:|---:|
| Replay session, s | 717.401 | 758.048 | 795.663 | **789.513** | 761.765 |
| Median request to first reply, s | 0.806 | 3.753 | 6.653 | **6.666** | 3.939 |
| Median dispatch to first reply, s | 0.330 | 0.491 | 0.378 | **0.441** | 0.262 |
| First-reply guest Linux use, MiB | 224.53 | 234.50 | 222.09 | **234.23** | 237.72 |
| First-reply workload charge, MiB | 20.59 | 32.90 | 29.92 | **40.36** | 33.15 |
| First-reply feed charge, MiB | 15.46 | 15.15 | 14.63 | **18.21** | 14.67 |
| Host service charge | 1,862.58; 1,302.595; 99.82% | 1,716.54; 1,267.455; 99.74% | 4,185.39; 3,249.988; 99.93% | **2,033.82; 1,565.362; 99.83%** | 4,292.46; 3,190.646; 99.92% |
| Workload VMM PSS | 272.72; 190.689; 99.80% | 46.45; 32.838; 95.51% | 65.38; 48.781; 96.02% | **65.58; 48.611; 96.14%** | 46.35; 32.996; 95.70% |
| Selected file residency | 697.47; 487.093; 99.68% | 1,391.83; 993.950; 96.47% | 3,672.18; 2,758.775; 96.69% | **1,535.73; 1,146.183; 96.80%** | 3,597.68; 2,579.605; 96.39% |
| First in-session service charge, bytes | 1,772,404,736 | 1,795,133,440 | 4,081,037,312 | **1,908,445,184** | 4,369,092,608 |
| First selected-file residency, bytes | 647,086,080 | 645,427,200 | 2,918,535,168 | **636,166,144** | 2,996,699,136 |
| Device `8:0` read / write, bytes | 104,267,776 / 3,674,112 | 113,864,704 / 8,445,952 | 152,494,080 / 11,927,552 | **130,748,416 / 10,989,568** | 151,552 / 39,575,552 |
| Publications | 0 | 13 | 13 | **13** | 14 |
| Logical differential snapshot bytes | 0; no publication | 1,093,527,997 | 1,609,423,293 | **1,430,129,085** | 1,176,698,414 |
| Startup prefetch bytes read | not in the X2 record | not in the X2 record | 2,024,599,552 | **2,053,038,080** | 2,277,609,472 |

Sources: `X2-shadow-result.md:28–38`, `X2-execute-result.md:47–63`, `X2-untraced-stock-run-result.md`, `/tmp/opencode/team.lQMPNH/tester-to-lead-resident-native-v2-final-audit.txt:17–19,29–31`, `/tmp/opencode/team.lQMPNH/freight-pair-accounting/DERIVATION.md`.

Cold-seed shadow details:

- Session window `[241308493922673, 242098006788073]`, 789.513 s. Service series: 789 points. File series: 778 points, 10 rows without complete file residency, 24 distinct selected inode sets. The selected set had three seed files with 0 resident bytes until `checkpoint-cache-paths.json` appeared 2.0 s before `session_start`; it then held 22 files with 600,522,752 resident bytes, read back by the cold first restore.
- Device `8:0` endpoints `[241309459330480, 241309483571652]` and `[242097599609519, 242097617336862]` (788.137 s). Counters: read 702,566,400 → 833,314,816; write 671,432,704 → 682,422,272. The read counter at session start is 702,566,400 here and 155,189,248 in the warm control: the cold start read the seed back from `8:0` before the session. Devices `259:13`, `259:17` and `(unknown)` lack complete deltas; devices are not summed. These are service-accounted counters, not physical media traffic.
- Differential layer bytes 1,429,581,824 of 1,430,129,085 logical snapshot bytes. Prefetch read equals requested for all 13 restores (131,444,736 to 199,811,072 bytes each).
- Meter: 882 rows in `accounting/cgroup.jsonl`, zero failures, `cgroup.stderr` empty, loop span 882.2 s.
- Guest points: 58 checked points (staged-ready 1, pre-tool 15, first-reply 15, pre-publish 13, restore-ready 13, post-artifact-oracle 1). All ACK, nonce, role, boot and final-provider checks passed. Phase medians (guest / workload / feed MiB): pre-tool 226.61 / 23.21 / 18.21; pre-publish 241.93 / 30.24 / 18.21; restore-ready 226.61 / 25.59 / 17.63; staged-ready 246.39 / 1.96 / 19.30; post-artifact-oracle 270.17 / 46.68 / 14.68. The per-step first-reply table against X2 shadow, X2 execute and the control is in `accounting/session-summary.json` (`first_reply_guest_comparison`).

**Workload VMM PSS note.** The baseline method counts an absent VMM as PSS 0. This arm has 223 live rows and 561 exited rows in session. A live-only series (supplementary) gives 237.02 MiB over 210.011 s (26.60%); X2 shadow live-only is 229.13 MiB.

## 6. What the run shows

1. Dropping the 23 seed files before the pilot launch removed 3,044,933,632 bytes from the unit charge before any replay work (3,220,803,584 → 175,869,952).
2. The traced shadow arm then measured 2,033.82 MiB covered mean service charge, against 4,185.39 MiB for the same arm with the seed cached. The first in-session charge fell from 4,081,037,312 to 1,908,445,184 bytes, and the first selected-file residency from 2,918,535,168 to 636,166,144 bytes. The first file residency is now equal to the historical values (645,427,200 and 647,086,080 bytes).
3. The remaining service charge is 9.2% above the resident reference and 18.5% above OFF-stock. The two historical references differ from each other by 8.5%.
4. Guest memory, VMM PSS, publication count, trace verdicts and reply hashes match the warm X2 shadow arm closely. The seed cache changes the host file charge, not the guest or the trace decisions.
5. Observed session length in this starting state: 789.513 s against 758.048 s (OFF-stock) and 717.401 s (resident); median request to first reply 6.666 s against 3.753 s and 0.806 s. These are observed latencies from one run per arm; the historical arms are not matched arms.

## 7. Residual differences from the original setup (as listed in the approval)

- The `home/deps` and `home/ublk` copies stay charged inside the unit. They total 204,438,076 bytes on disk (177,286,020 and 27,152,056; 13 files). After the eviction the unit still carried 142,786,560 bytes of `file` charge, which includes these copies. The original setup charged them to the operator who ran the copy, outside the measured unit.
- The original setup dropped the seed before the service started. This run dropped it after `serving`, with the server, registry, ublk daemon and two pool VMMs already running (PSS 56,637,440 bytes together after the eviction).
- The cold first restore read the seed back inside the unit before the session: 600,522,752 resident bytes in the 22 selected files at `session_start`, and a device `8:0` read counter of 702,566,400 bytes at the first in-session sample (155,189,248 in the warm control).
- The systemd unit, the F1C launcher and the stock read-only registry bind are the X2 forms, not the historical service scripts.

## 8. What the run does not show

- One run per arm. No variance, no repeat, no causal decomposition of the remaining 171 to 317 MiB gap to the references.
- The `off` and `direct-execute` arms in this starting state were not run. The lead assigns them.
- Equal work is not established: reply streams differ at calls 11, 13, 14 and 15 across all arms; the first status of call 8 differs between traced and untraced arms.
- Device attribution does not show physical media traffic. The pre-session read-back on `8:0` (about 547 MB more than the warm control) is an observation, not a measured quantity of the replay.
- Service charge, VMM PSS and file residency are separate series and must not be summed or subtracted.

## 9. Receipts

Worker spool `$HOME/f1-native-3f5533a6daa2c9ab083acddfac8dae422fbf6c32044b570fd058262e2fa5d441`. Full list `accounting/SHA256SUMS` (`b045698a6fa6d3d9c86e83ebaaf46d18c634765ec1d7a246e5759309d22b3cd2`). SHA-256:

| File | SHA-256 |
|---|---|
| `accounting/seed-evict-before-service.json` | `6c100d51993c09507a958ac5b1c0ce00d2bee4883f3128665a3300cab7a9b25b` |
| `accounting/seed-evict-before-files.json` | `294afffad9494717ac01b53e0bfa01acc2686f113d10a2ea99c32535d351cdc9` |
| `accounting/seed-evict-command.json` | `c90e5ebd1d7428b1b2a67da6818065a80a7891ccf46917cb51fda9842a6772e0` |
| `accounting/seed-evict-after-service.json` | `3004a5c634fa8c69c5d4f86b41928108402f1f29003c2baeb74a29d33749b2a0` |
| `accounting/seed-evict-after-files.json` | `1ce17dff42deff860b1e4e15e9b557a6f6c313c1c6683e32d9694dcd99e354f6` |
| `accounting/seed-evict-check.json` | `9f9fe733fc46abecee401e0d4a46456ffff766fec34d99faf5a8efc9bfd58488` |
| `accounting/cgroup.jsonl` (882 rows) | `875edf9f8dff5265c976bce2a1bfc1560e2a89b8a5e487597f59fb35c2881e81` |
| `accounting/session-summary.json` | `421884e966217cf60e9db5d47035c4a7972c715eae7fe7cfecbe8ab1b9596a4d` |
| `accounting/host-series-check.json` | `0c892f3a84f279fbc31d661511d5bd9c3769e6b14c3adc573234579a657aedd5` |
| `accounting/initial-membership.json` | `7c883fc1691abfc721a997d2c9c0bc26b58550f1a18452e6a856d81d3b4b5cb0` |
| `accounting/preflight-service.json` (post-eviction) | `483bd62d6ff424192ed70a0c79d1f049b2804f148d918632e4287e17da8934bf` |
| `accounting/preflight-files.json` (post-eviction) | `45ab5b1d2531b726763f362669e472888511bd650b644d5e0709dc9ab2880282` |
| `accounting/preflight.txt` | `fccd17020133163fc2052454bd1a60c915e3945d4e9e2f50ee408fd55ad03590` |
| `accounting/membership.txt` | `c56383d3684b7a27bbee982c4e23978113706582c6b7d0541f4eba7ec319c4a0` |
| `accounting/stock-after.txt` | `c5043155d6dfe2b84a1d86d440362ddf2c5a6377e0393448fe69c8b163f94032` |
| `scope-serve.log` | `56461c023322a6cfeab38da7b9055b486e11f2a63461103533614ab429836c66` |
| `scope-teardown.log` | `11682dec14c18de4eb48bbce805eec3b2495e4fd3fde69fc9a2210becf875703` |
| `pilot-exit.txt` | `2320dd78dee2dd9ddfd94333e88fd7270c7deb9f95ff973658410719404cd958` |
| `raw/pilot-console.log` | `46aa647e020d2356026ff248473bd82b180454afdbc01d34b716b1f438b57dd9` |
| `raw/final-roster/stdout` | `37517e5f3dc66819f61f5a7bb8ace1921282415f10551d2defa5c3eb0985b570` |
| `kit/prepared/result.json` | `3489bfac15a79cce7b94158ad2b989df8ea5ca9174c527910a2616bd57ac75e0` |
| `kit/prepared/direct-staging.txt` | `e19ba142397b5a1d93826edae23652f5e73df234d2ada50bcf1f06f90455b5f2` |
| `kit/prepared/out/events.jsonl` | `006e7e35df81cdd31649b4c762e47497411e4769f2ec2614c2bad95dd4a3c117` |
| `kit/prepared/out/lifecycle.jsonl` | `5b05e0b7fa08ed5319082e6e82c60de83e31745bd96a81ee7236d62407924229` |
| `kit/prepared/out/host.jsonl` | `2deed9689af686f4119a4f4a3145dd0206157ca62826b6e50adb1f7e5fac53be` |
| `kit/prepared/out/host-cuts.jsonl` | `721fbd105d382e4ffb5f6324e7e0dadbcd51c71497443509ad8b1a8c8fe7ea00` |
| `kit/sha256sums`, `kit/pilot.py` | `b8c4620c…ed01`, `fd7e8a12…1adc` |

The spool also retains `accounting/{initial-membership-sample.json,initial-vmm,unit-properties,unit-after,pilot-launch,meter-launch,devices}.txt/json`, the 58 checked points with their `memory-*.json` and `point-*.jsonl` files, the 13 `freight-direct-*.json` and `.syscalls` exports, 13 `pack-*.bin` manifests, `bindings.json` and `checkpoint-cache-paths.json`.

## 10. Closure and limits

- Teardown `--check` passed; TERM went to server `861563` only; the launcher logged `exit=0`. The unit is `inactive (dead)`, `Result=success`, its cgroup disappeared, no `x2-freight-*`, `f1-*` or `*freight*` unit is loaded, no experiment process remains. The scope directory stays as evidence.
- After the run the eight stock tasks are the same as before (PID, start ticks, command name). Four `firecracker` processes run, all in the stock unit.
- No code or executable file was created. The seed-evict command, the meter loop, the pilot exit wrapper and the analysis were inline commands. No permission was relaxed. No push. No delegation. The `off` and `direct-execute` arms were not started.
- Root use: the approved X2 forms plus the approved seed-evict command and one read-only size read of `home/deps` and `home/ublk` in the owned scope after the run.
