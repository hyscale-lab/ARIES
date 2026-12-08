# X2 cold-seed execute: run result

**Status: completed.** One native Freight Dispatch replay ran in mode `direct-execute` inside the X2 measurement setup, with the seed files dropped from the page cache before the pilot launch. The pilot completed 15 requests, dispatches and replies, and 61 wait start/end pairs. Both final oracles passed. There were 6 publications, 6 skips and 12 restores. Every skip has its no-publication proof, its source exit, HTTP 404 and an unchanged catalog. The approved teardown closed the scope. The stock scope did not change.

**Answer.** With the seed dropped, the traced execute arm measures a covered mean service charge of 1,909.03 MiB. The cold arms measure 1,909.03 (execute), 2,033.82 (shadow) and 1,945.16 MiB (`off`). The warm arms in the same setup measured 3,783.90, 4,185.39 and 4,292.46 MiB. The historical references measured 1,862.58 MiB (resident) and 1,716.54 MiB (OFF-stock). The three cold arms are 2.5% to 13.3% above the references and within 6.6% of each other. The seed cache charged to the unit explains the high X2 service charge in all three arms.

## 1. Run record

| Item | Value |
|---|---|
| Run ID | `bc0583152b9ba841cbfc9de311ae5007a13d7ef60813a653a97760d2cda95516` |
| Worker spool | `/users/vvtrunov/f1-native-bc0583152b9ba841cbfc9de311ae5007a13d7ef60813a653a97760d2cda95516` |
| Scope | `/local/zb-study3-stock/f1-bc0583152b9ba841cbfc9de311ae5007a13d7ef60813a653a97760d2cda95516` |
| Unit | `x2-freight-bc058315….service`, cgroup `/system.slice/x2-freight-bc058315….service` |
| Control kit `sha256sums` | `b8c4620cf08447507245dbff71f2023e9575347be7e0142bb25d60aa9a44ed01` |
| Control kit `pilot.py` | `fd7e8a12332fcf7aec82fb3dff5763270653cbb3609c087cc2f154560a381adc` |
| `checkpoint.py`, runner, `run-pilot.py` | `a5649228…`, `a1415717…`, `8baf871a…`, equal to X2 |
| Launcher, teardown, CLI wrapper, seed manifest | `d645d682…`, `92ce1076…`, `e9e013d7…`, `7d725507…`, equal to the X1 and X2 pins |
| External meter | `bfda302941c44802c8e8b58c415b3c74aa7c846119ef2bac7b2b1ca1c275cfc7` |
| Pilot command | approved X2 join form, `… /usr/bin/python3 -B "$KIT/pilot.py" "$KIT" "$SCOPE" "$RUN" direct-execute` |

Local checks before transfer: the control kit passed `sha256sum --strict -c`. Worker checks after transfer: the kit manifest passed, the five digests matched, no `prepared/`, no `__pycache__`.

Timeline (UTC, worker clock):

| Time | Step |
|---|---|
| 17:48:57Z | Read-only preflight: cgroup v2, `sudo -n`, the same eight stock tasks, four `firecracker` processes all stock, no live unit, meter digest matched |
| 17:49:17Z | Launcher `--check` printed `CHECK-PASS` |
| 17:49:31Z | `systemd-run` (same properties as X2) |
| 17:50:14Z | Launcher copied and verified 23 seed files; catalog seed-only |
| 17:50:39Z | `serving`. Server PID `876546`, start ticks `24405673`. Registry data bind `ro,relatime`. No default route. `stock-after: 8 tasks, 4 firecracker` |
| after `serving` | Membership: serve `875990/24401350`, server `876546/24405673`, registry `876518/24405568`, ublk `876579/24405679` in the unit cgroup; pool VMMs `876627`, `876628`; observer outside; `MainPID` = `serve.pid` |
| 17:50:59–17:51:03Z | Seed-evict step (section 2) |
| 17:51:28Z | Pilot launched and joined the service cgroup |
| 17:52:25Z | `session_start`, monotonic `244186851510713` |
| 18:05:20Z | `session_end`, monotonic `244961890872960` |
| 18:05:55Z | Pilot exit `0`; meter loop ended after the pilot |
| 18:07:12–18:07:14Z | Teardown `--check` passed, then `closed: … stock set unchanged (8 tasks)` |

Pilot and VMM identity: pilot PID `877856`, start ticks `24412980`, cgroup `0::/system.slice/x2-freight-bc058315….service`. Source VM `01a232bb-a9a6-7b30-915e-af5306ba277f`. Socket attribution and `SO_PEERCRED` binding gave workload VMM PID `876627`, start ticks `24405690`, a service member. The cold first restore took 8 s. Membership witness at monotonic `244138683649986`: VMM and pilot in the unit cgroup, zero stock members, observer not a member. Whole series: 869 meter rows, zero meter failures, zero member rows with the stock cgroup, zero member rows outside the unit cgroup, all 13 workload VMM identities of the internal PSS sampler joined to meter rows, runner in 778 rows. The internal PSS sampler stayed inside the unit cgroup, as in X2.

## 2. Seed-evict step (before and after evidence)

Actor: the root observer outside the unit (`session-1696.scope`). Command at 17:51:01Z, 1,159.5 ms: for each of the 23 keys of the frozen manifest, open `$SCOPE/home/snapshot-store/repository/<key>` read-only, `os.fsync(fd)`, `os.posix_fadvise(fd, 0, 0, os.POSIX_FADV_DONTNEED)`, close. It changed no file content.

| Measure | Before | After |
|---|---:|---:|
| Unit `memory.current`, bytes | 3,299,880,960 | 244,707,328 |
| `memory.stat file`, bytes | 3,205,316,608 | 208,605,184 |
| `memory.stat anon`, bytes | 21,356,544 | 21,356,544 |
| `memory.stat kernel`, bytes | 73,207,808 | 14,745,600 |
| Resident bytes in the 23 seed files (mincore) | 2,996,711,424 of 2,996,656,708 | 0 |
| File probe: selected seed files resident bytes | 57,344 (3 files) | 0 (3 files) |
| Members (PID, command) | bash, docker-registry, server, uvm-ublk-daemon, 2 firecracker | the same six |

Unit charge fell by 3,055,173,632 bytes (2,913.64 MiB). All 23 files show 0 resident bytes after the command. Member PSS after the eviction: 57,251,840 bytes together. Both required conditions held. Receipts: `accounting/seed-evict-{before,after}-{service,files}.json`, `accounting/seed-evict-command.json`, `accounting/seed-evict-check.json`.

## 3. Mode evidence (`direct-execute`)

- `freight_experiment_configuration`: `freight_live_trace_mode: direct-execute`, `live_tracing_enabled: true`, `selection: optimistic_live`, `arm: stock`.
- Direct staging present: `prepared/direct-staging.txt`; `result.json:direct_staged_ns = 244151625876566`. `freight-live-pins.json` absent, as in X2 (direct mode).
- 12 `freight_trace_decision` events, all `status: trace_received`, `verifier_exit: 0`, `observer_drained: true`, `residue_removed: true`. 8 candidates (`no_concrete_effect_observed`): calls 1–7 and 15. 4 non-candidates published on the stock path: calls 10 and 11 (`concrete_effect`), calls 13 and 14 (`unqualified_observation`). No decision for calls 8, 9 and 12 (`tool_progress`, VM stayed live).
- 12 `freight-direct-*.json` and 12 `freight-direct-*.syscalls` files in `prepared/out` (291 entries). The lead's expectation was 13 exports, as in X2 execute; this run has 12 because call 9 stayed live for tool progress and had no trace decision. X2 execute had 13 decisions because call 9 published there.
- 15 `freight_boundary` events: 6 `checkpoint`, 6 `skip`, 3 `live`. Reasons: `no_own_publication` 1, `optimistic_candidate` 6, `stock_checkpoint` 4, `final_oracle_stock` 1, `tool_progress` 3. `trace_status`: `trace_received` 12, `not_acquired` 3.
- Deadlines: calls 1 and 2 reached Consider after their recorded deadlines (X2 execute: 2 and 3). 6 of 12 transition rechecks ran after the deadline (X2 execute: 4); four of them are the skips at calls 2, 3, 4 and 7. No deferral.
- No tool or lifecycle cancellation or timeout: 15 replies, none with `native_error`; 55 `freight_operation_end` events, all `ok`; no trace export or verifier timeout.

## 4. Skip lineage and publication lineage

Each skip released a candidate VM on live evidence, after a prior same-arm publication (call 1). For each skip the catalog hashes in `freight_transition_checked`, `freight_skip_begin` and `freight_skip_complete` are equal, the `source_exit` has phase `skip` with the same PID and start ticks, the restore used the arm's own last publication, no publication names the released VM later, and the independent wrapper returned HTTP 404 after the replay. Host cuts show the source VMM absent after exit and before restore for all six. `skips_all_proved` is true in `accounting/session-summary.json`; timings are in `accounting/skip-timing.json`.

| Call | Step | Released VM | VMM PID / start | Gen | Catalog equal | Exit phase | Release ms | Exit → restore created ms | Restore op ms | Restored VM | 404 |
|---:|---:|---|---|---:|---|---|---:|---:|---:|---|---|
| 2 | 5 | `01a232bc-c2d0-70b1-ab97-08058e913b50` | 877896 / 24413070 | 2 | yes | skip | 205.2 | 873.6 | 277.3 | `01a232bc-dc8d-…` | 404 |
| 3 | 6 | `01a232bc-dc8d-74f2-8413-2400d2b4aefb` | 877898 / 24413070 | 3 | yes | skip | 269.1 | 843.7 | 298.5 | `01a232bc-f4d2-…` | 404 |
| 4 | 7 | `01a232bc-f4d2-7b83-a0fa-63564dabe413` | 877900 / 24413070 | 4 | yes | skip | 223.4 | 898.8 | 286.7 | `01a232bd-0db1-…` | 404 |
| 5 | 8 | `01a232bd-0db1-7d41-9019-93a5b1fe678a` | 878307 / 24419667 | 5 | yes | skip | 261.5 | 2,831.0 | 273.1 | `01a232bd-2db1-…` | 404 |
| 6 | 9 | `01a232bd-2db1-7463-a894-39c58bf32fdc` | 878401 / 24420267 | 6 | yes | skip | 154.0 | 69,667.0 | 278.2 | `01a232be-53ea-…` | 404 |
| 7 | 11 | `01a232be-53ea-7792-a71a-0d9b56ce6446` | 878447 / 24420926 | 7 | yes | skip | 263.6 | 848.7 | 257.2 | `01a232be-6bfb-…` | 404 |

The exit-to-restore interval of call 6 includes the recorded wait before call 7. Every restored VM has a new identity and a new VMM PID.

| Call | Step | Publication | Parent | Source VM | Gen |
|---:|---:|---|---|---|---:|
| 1 | 4 | `01a232bc-ab61-71e3-8619-820b32a47e74` | seed `01a22655-…` | `01a232bb-a9a6-…` (gen 1) | 1 |
| 10 | 14 | `01a232c2-e137-7940-9320-2505b997cc7b` | `01a232bc-ab61-…` | `01a232be-6bfb-…` | 8 |
| 11 | 16 | `01a232c4-6a63-7492-9845-721506f96e92` | `01a232c2-e137-…` | `01a232c4-294b-…` | 9 |
| 13 | 18 | `01a232c6-5263-7161-ba35-db4fd0ee6c4c` | `01a232c4-6a63-…` | `01a232c5-32de-…` | 10 |
| 14 | 19 | `01a232c7-83a1-71e3-be31-31e36aa5631b` | `01a232c6-5263-…` | `01a232c7-46ea-…` | 11 |
| 15 | 20 | `01a232c8-2a4c-7e73-b8c6-2ac4c794982e` | `01a232c7-83a1-…` | `01a232c8-0812-…` | 12 |

The publication chain runs from the seed through six children with no gap. Each publication was restored before the next tool. Call 15 used the final oracle checkpoint (`final_oracle_stock`). Catalog from one record to 7.

## 5. Lifecycle and reply parity

- Both oracles passed: `freight_oracle_end` `ok`, `execution_ok`, `artifact_matches`; artifact `c9b3af97…f6363`; independent script hash `b043a495…be95`; `pilot_exit=0`.
- 12 restores (11 in session and the final inspection). The pilot deleted the owned inspection VM `01a232c8-5b05-7221-a172-b3528e32dd62`; `empty_after` true; the independent wrapper read an empty roster. Retention 30.0 s.
- 61 wait start and 61 wait end rows. The final wait was 12.289 ms at rollout line 153.
- First statuses: `0` for 12 calls, `1` for call 7, `-1` for calls 8 and 12. Calls 8 and 12 completed later (`passive_process_completion`).
- Parity against the cold shadow and cold off arms (and the warm arms): 11 replies match on status and both stream hashes (calls 1–10, 12). Against cold shadow: all 15 first statuses equal; calls 11, 13 and 14 differ on stderr, call 15 on stdout. Against cold off: the same four stream differences, and call 8 first returned `-1` here and `0` there. These four stream differences occur in every arm-to-arm comparison made so far. They do not establish equal work or a cause.
- Trace verdicts against X2 execute: candidates at calls 1–7 and 15 in both; non-candidate publications at 11, 13 and 14 in both; X2 execute published call 9 (`concrete_effect`) and skipped call 7 at step 11 after the deadline; this run kept call 9 live and skipped call 7 with the recheck after the deadline.

Per call (request to first reply, dispatch to first reply, status, boundary, verdict):

| Call | Step | s | s | Status | Boundary | Verdict |
|---:|---:|---:|---:|---:|---|---|
| 1 | 4 | 1.325 | 0.327 | 0 | checkpoint, no_own_publication | candidate |
| 2 | 5 | 11.842 | 0.193 | 0 | skip, optimistic_candidate | candidate |
| 3 | 6 | 4.318 | 0.115 | 0 | skip, optimistic_candidate | candidate |
| 4 | 7 | 4.350 | 0.178 | 0 | skip, optimistic_candidate | candidate |
| 5 | 8 | 4.225 | 0.184 | 0 | skip, optimistic_candidate | candidate |
| 6 | 9 | 3.368 | 0.467 | 0 | skip, optimistic_candidate | candidate |
| 7 | 11 | 2.968 | 0.137 | 1 | skip, optimistic_candidate | candidate |
| 8 | 12 | 13.863 | 10.171 | -1 | live, tool_progress | no decision |
| 9 | 13 | 1.073 | 0.145 | 0 | live, tool_progress | no decision |
| 10 | 14 | 3.165 | 2.245 | 0 | checkpoint, stock_checkpoint | concrete_effect |
| 11 | 16 | 10.328 | 7.492 | 0 | checkpoint, stock_checkpoint | unqualified_observation |
| 12 | 17 | 4.043 | 1.156 | -1 | live, tool_progress | no decision |
| 13 | 18 | 6.737 | 5.839 | 0 | checkpoint, stock_checkpoint | unqualified_observation |
| 14 | 19 | 9.047 | 6.161 | 0 | checkpoint, stock_checkpoint | unqualified_observation |
| 15 | 20 | 4.462 | 1.292 | 0 | checkpoint, final_oracle_stock | candidate |

## 6. Accounting

Method: the baseline method of `X2-memory-operator-plan.md` and `DERIVATION.md`. Recomputation of the five earlier X2-setup spools with the same commands reproduced every published value (`accounting/host-series-check.json`). All steps ran as inline commands; no script file was created.

Host cells give covered mean MiB; covered GiB·s; coverage.

| Measure | **Cold execute** | Cold shadow | Cold off | Warm control (`off`) | Warm X2 shadow | Warm X2 execute | OFF-stock reference | Resident reference |
|---|---:|---:|---:|---:|---:|---:|---:|---:|
| Replay session, s | **775.039** | 789.513 | 763.704 | 761.765 | 795.663 | 783.324 | 758.048 | 717.401 |
| Median request to first reply, s | **4.318** | 6.666 | 3.830 | 3.939 | 6.653 | 4.665 | 3.753 | 0.806 |
| Median dispatch to first reply, s | **0.467** | 0.441 | 0.325 | 0.262 | 0.378 | 0.430 | 0.491 | 0.330 |
| First-reply guest Linux use, MiB | **244.61** | 234.23 | 248.00 | 237.72 | 222.09 | 231.74 | 234.50 | 224.53 |
| First-reply workload charge, MiB | **37.56** | 40.36 | 33.20 | 33.15 | 29.92 | 31.68 | 32.90 | 20.59 |
| First-reply feed charge, MiB | **16.13** | 18.21 | 15.63 | 14.67 | 14.63 | 14.74 | 15.15 | 15.46 |
| Host service charge | **1,909.03; 1,443.224; 99.88%** | 2,033.82; 1,565.362; 99.83% | 1,945.16; 1,449.706; 99.93% | 4,292.46; 3,190.646; 99.92% | 4,185.39; 3,249.988; 99.93% | 3,783.90; 2,893.887; 99.98% | 1,716.54; 1,267.455; 99.74% | 1,862.58; 1,302.595; 99.82% |
| Workload VMM PSS | **134.89; 98.003; 96.00%** | 65.58; 48.611; 96.14% | 47.12; 33.456; 95.20% | 46.35; 32.996; 95.70% | 65.38; 48.781; 96.02% | 62.22; 45.389; 95.36% | 46.45; 32.838; 95.51% | 272.72; 190.689; 99.80% |
| Selected file residency | **1,238.35; 926.446; 98.84%** | 1,535.73; 1,146.183; 96.80% | 1,422.26; 1,017.153; 95.89% | 3,597.68; 2,579.605; 96.39% | 3,672.18; 2,758.775; 96.69% | 3,341.18; 2,519.618; 98.58% | 1,391.83; 993.950; 96.47% | 697.47; 487.093; 99.68% |
| First in-session service charge, bytes | **1,946,607,616** | 1,908,445,184 | 1,997,656,064 | 4,369,092,608 | 4,081,037,312 | 4,059,996,160 | 1,795,133,440 | 1,772,404,736 |
| First selected-file residency, bytes | **631,066,624** | 636,166,144 | 647,659,520 | 2,996,699,136 | 2,918,535,168 | 2,942,341,120 | 645,427,200 | 647,086,080 |
| Device `8:0` read / write, bytes | **138,006,528 / 8,007,680** | 130,748,416 / 10,989,568 | 111,853,568 / 10,293,248 | 151,552 / 39,575,552 | 152,494,080 / 11,927,552 | 172,511,232 / 43,577,344 | 113,864,704 / 8,445,952 | 104,267,776 / 3,674,112 |
| Publications / skips | **6 / 6** | 13 / 0 | 14 / 0 | 14 / 0 | 13 / 0 | 7 / 6 | 13 / 0 | 0 / 0 |
| Logical differential snapshot bytes | **1,106,217,638** | 1,430,129,085 | 1,135,820,334 | 1,176,698,414 | 1,609,423,293 | 1,234,530,071 | 1,093,527,997 | 0; no publication |
| Startup prefetch bytes read | **1,972,326,400** | 2,053,038,080 | 2,086,424,576 | 2,277,609,472 | 2,024,599,552 | 1,824,153,600 | not in the X2 record | not in the X2 record |

Sources: `X2-shadow-result.md:28–38`, `X2-execute-result.md:47–63`, `X2-untraced-stock-run-result.md`, `X2-cold-seed-shadow-result.md`, `X2-cold-seed-off-result.md`, `/tmp/opencode/team.lQMPNH/tester-to-lead-resident-native-v2-final-audit.txt:17–19,29–31`.

Cold execute details:

- Session window `[244186851510713, 244961890872960]`, 775.039 s. Service series: 775 points. File series: 773 points, 1 row without complete file residency, 9 distinct selected inode sets. The selected set had three seed files with 0 resident bytes until `checkpoint-cache-paths.json` appeared 4.3 s before `session_start`; it then held 22 files with 565,354,496 resident bytes, read back by the cold first restore.
- Device `8:0` endpoints `[244187470083660, 244187495422184]` and `[244961618058659, 244961635526181]` (774.144 s). Counters: read 627,052,544 → 765,059,072; write 1,003,933,696 → 1,011,941,376. The read counter at session start is 627,052,544 here and 155,189,248 in the warm control. Device `(unknown)` lacks a delta; devices are not summed. These are service-accounted counters, not physical media traffic.
- Differential layer bytes 1,105,965,056 of 1,106,217,638 logical snapshot bytes. Prefetch read equals requested for all 12 restores (152,301,568 to 200,380,416 bytes each).
- Meter: 869 rows in `accounting/cgroup.jsonl`, zero failures, `cgroup.stderr` empty, loop span 869.2 s.
- Guest points: 56 checked points (staged-ready 1, pre-tool 15, first-reply 15, pre-publish 12, restore-ready 12, post-artifact-oracle 1). All ACK, nonce, role, boot and final-provider checks passed. Phase medians (guest / workload / feed MiB): pre-tool 241.31 / 27.50 / 19.14; pre-publish 244.62 / 29.19 / 17.30; restore-ready 241.32 / 27.50 / 19.14; staged-ready 250.76 / 5.86 / 19.41; post-artifact-oracle 256.30 / 35.42 / 14.54.

**Workload VMM PSS note.** The baseline method counts an absent VMM as PSS 0. This arm has 460 live rows and 306 exited rows in session: the skips restore at once and three calls kept the VM live, so the VM is absent less often than in the other arms. The live-only series gives 224.00 MiB over 448.006 s (57.80%); the other X2-setup arms measure 220.82 to 237.02 MiB live-only.

## 7. What the run shows

1. Dropping the 23 seed files removed 3,055,173,632 bytes from the unit charge before any replay work (3,299,880,960 → 244,707,328).
2. The traced execute arm then measured 1,909.03 MiB, against 3,783.90 MiB for the same arm with the seed cached. The first in-session charge fell from 4,059,996,160 to 1,946,607,616 bytes; the first selected-file residency from 2,942,341,120 to 631,066,624 bytes, equal to the historical values.
3. The three cold arms are within 124.79 MiB (6.5% of the lowest) of each other: execute 1,909.03, off 1,945.16, shadow 2,033.82 MiB. Across the three cold arms the gap to the resident reference is 46.45 to 171.24 MiB (2.5% to 9.2%) and to the OFF-stock reference 192.49 to 317.28 MiB (11.2% to 18.5%). The service charge does not track tracing; it tracks the file cache charged to the unit.
4. The skip mechanism worked as in X2 execute: six releases without publication, each with its proof, and a lower selected-file residency (1,238.35 MiB against 1,535.73 MiB for cold shadow) because fewer snapshots were published.
5. Observed latencies from one run per arm: session 775.039 s (X2 execute 783.324; cold shadow 789.513; cold off 763.704); median request to first reply 4.318 s (X2 execute 4.665).

## 8. Residual differences from the original setup (as listed in the approval)

- The `home/deps` and `home/ublk` copies stay charged inside the unit (204,438,076 bytes on disk). After the eviction the unit carried 208,605,184 bytes of `file` charge (cold shadow 142,786,560; cold off 220,614,656). The original setup charged them to the operator who ran the copy.
- The original setup dropped the seed before the service started. This run dropped it after `serving`, with the service processes and two pool VMMs running (PSS 57,251,840 bytes together after the eviction).
- The cold first restore read the seed back inside the unit before the session: 565,354,496 resident bytes in the 22 selected files at `session_start`, and a device `8:0` read counter of 627,052,544 bytes at the first in-session sample (155,189,248 in the warm control).
- The systemd unit, the F1C launcher and the stock read-only registry bind are the X2 forms, not the historical service scripts.

## 9. What the run does not show

- One run per arm. No variance, no repeat, no causal decomposition of the remaining 46 to 192 MiB gap to the references.
- Equal work is not established: publications 6 / 13 / 14 across the cold arms; reply streams differ at calls 11, 13, 14 and 15 across all arms; the first status of call 8 differs between traced and untraced arms.
- The skip path is a prototype rule on live evidence. A candidate is not proof of safe reuse; the PLAN.md limits (observer coverage, independent writers, inherited mappings) apply.
- Device attribution does not show physical media traffic.
- Service charge, VMM PSS and file residency are separate series and must not be summed or subtracted.

## 10. Receipts

Worker spool `$HOME/f1-native-bc0583152b9ba841cbfc9de311ae5007a13d7ef60813a653a97760d2cda95516`. Full list `accounting/SHA256SUMS` (`a7c812805b2afbbe2b329c0e13c8e557d64a20519104b0c475eb32f64b4f7f2e`). SHA-256:

| File | SHA-256 |
|---|---|
| `accounting/seed-evict-before-service.json` | `03d69ff020318af9763b79cd39c79bb008fffe9132aca0ba8ff33c21935914a1` |
| `accounting/seed-evict-before-files.json` | `ea1d808b97b730ce372d8d9ed87d19767367502b373fef9905c37d08137753f5` |
| `accounting/seed-evict-command.json` | `1748cbf2e0340d091c768951b82161b4a54cb5a2b8ae09c0095f429e5dede452` |
| `accounting/seed-evict-after-service.json` | `1f0e69f27b12b7ec87e89ea812c0e1275ee9a2c8a946fc5b823178ab3d3c3895` |
| `accounting/seed-evict-after-files.json` | `cdba95622b98fc4830ff50b7579f121d54c4970d410614ec43d2da1c2da3d7b8` |
| `accounting/seed-evict-check.json` | `ecea83146685948530913d6f61bb094e3fad4a1a44aeb38a325fa8561a230d03` |
| `accounting/cgroup.jsonl` (869 rows) | `4bdf9bb3d9507c04d269660cc6a4c12c555277751a89872e7d7cbafcbc15a4e1` |
| `accounting/session-summary.json` | `29e38e2e21c150468d217d2e77def300c1ecbb4cb08d0c742c8f71ed9a140338` |
| `accounting/host-series-check.json` | `d6e2d49f15e1c1244ae3dd99f92c7e1a247af7e9457b17359ce9e69c9bbc72e8` |
| `accounting/skip-timing.json` | `ec7cdbe6210b7665c8e8d2f8b320e4d2af40991917c4b53661918e278ebfd9a9` |
| `accounting/final-404.txt` | `44e2d20265f761b927a8c61c3d834c79d82305b2f4b9dd9df3a6c6f4fbd70fb9` |
| `accounting/initial-membership.json` | `aa1532f70fe11ddfdaa8782fd8cea47cd3937bbbdd91870f3c8c42b4e80bbeec` |
| `accounting/preflight-service.json` (post-eviction) | `3f1ddc9200c00405ce272deb71be98a321b7a8027ac75f8533d9f13cd1116819` |
| `accounting/preflight-files.json` (post-eviction) | `34c37d34bfb746c40ce429e05d68486a2078386b5c962b3977561f87ea3c9eda` |
| `accounting/preflight.txt` | `c82ee13ad2d90592c58a3d4a25705a1316fda98a2b2651fc20e6ad76a4dce226` |
| `accounting/membership.txt` | `7a4f4bdcf999fa113de54e98fb0bb710de9b6a75d3b0d14db00e92f6b71e02bb` |
| `accounting/stock-after.txt` | `c5043155d6dfe2b84a1d86d440362ddf2c5a6377e0393448fe69c8b163f94032` |
| `scope-serve.log` | `c31bc1fcc9a17d944f1c8330c2369c262028c4bf547129f6fefce86774d5473d` |
| `scope-teardown.log` | `57dcd6e3022df8b3ff59515a985791a5f0e7afb763a109aaab5c87a8563c9c56` |
| `pilot-exit.txt` | `2320dd78dee2dd9ddfd94333e88fd7270c7deb9f95ff973658410719404cd958` |
| `raw/pilot-console.log` | `b70485dbaa9d79054644b876a532b0286f0daae6077708345e5e04477514db23` |
| `raw/final-roster/stdout` | `37517e5f3dc66819f61f5a7bb8ace1921282415f10551d2defa5c3eb0985b570` |
| `kit/prepared/result.json` | `fb0cb30b99a2f9dc1a102ace1856655a438fe7874f8aa8cf9022c344ce6f68fd` |
| `kit/prepared/direct-staging.txt` | `67bc8b7f9a8464cf57287c681b357de248c6ca2ca3b76bed86b0c49682be084a` |
| `kit/prepared/out/events.jsonl` | `63e92c24b8514c77c399e0a26f70b310c5f2335ccf63d862f98b8ff5e7a86251` |
| `kit/prepared/out/lifecycle.jsonl` | `c3ac2b5b32eb25b3ac1ff41530e1668508c80f7c2090ca5472638be6fbae3fc1` |
| `kit/prepared/out/host.jsonl` | `c54d1aeea4d07cdf3e3dcbdac6628a9d74b96b914eaf7c4f9acaff24a37befae` |
| `kit/prepared/out/host-cuts.jsonl` | `3ef7e1c9ad0d5393fffc30222463b8eea779ea39135271ae81ae3246ac949b3a` |
| `kit/sha256sums`, `kit/pilot.py` | `b8c4620c…ed01`, `fd7e8a12…1adc` |

The spool also retains the six `raw/final-404-<vm>/` wrapper records, `accounting/{initial-membership-sample.json,initial-vmm,unit-properties,unit-after,pilot-launch,meter-launch,devices}.txt/json`, the 56 checked points with their `memory-*.json` and `point-*.jsonl` files, the 12 `freight-direct-*.json` and `.syscalls` exports, 6 `pack-*.bin` manifests, `bindings.json` and `checkpoint-cache-paths.json`.

## 11. Closure and limits

- Teardown `--check` passed; TERM went to server `876546` only; the launcher logged `exit=0`. The unit is `inactive (dead)`, `Result=success`, its cgroup disappeared, no `x2-freight-*`, `f1-*` or `*freight*` unit is loaded, no experiment process remains. The scope directory stays as evidence.
- After the run the eight stock tasks are the same as before (PID, start ticks, command name). Four `firecracker` processes run, all in the stock unit.
- No code or executable file was created. The seed-evict command, the meter loop, the pilot exit wrapper and the analysis were inline commands. No permission was relaxed. No push. No delegation.
- Root use: the approved X2 forms plus the approved seed-evict command and one read-only size read of `home/deps` and `home/ublk` in the owned scope after the run.
