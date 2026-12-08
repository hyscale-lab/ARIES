# X2 execute: Freight Dispatch launch and accounting

Execute completed 15 requests, dispatches and replies, and 61 wait start/end pairs. The final wait was 12 ms at rollout line 153. Both final oracles passed in both arms. Execute released six VMs without publication and restored its own last published snapshot before each next dispatch. Four reply streams differed between arms. The pair is unscored. Both scopes closed cleanly.

The worker verified the exact X2 kit and approved launcher. The new service copied and verified 23 seed files. The registry data bind was read-only. There was no default route. CPU, memory and I/O accounting were enabled in the fresh service cgroup. The frozen server was PID `840769`, start ticks `22322968`.

The external meter verified pilot PID `841756`, start ticks `22329657`, and workload VMM PID `840850`, start ticks `22323012`, in the intended cgroup before replay. The external meter stayed outside the cgroup.

**Sources:** Worker spool `$HOME/f1-native-947a8a088223e7e3a9eb361623aed24e0c47c02f41295b68d73f165aecd9ab35`, `scope-serve.log`, `accounting/{preflight-service,preflight-files,initial-membership,devices}.json`, `accounting/cgroup.jsonl`.

## 1. Decisions and lineage

| Calls | Trace verdict | Execute action |
|---|---|---|
| 1 | Candidate | Publish; no prior same-arm publication |
| 2–7 | Candidate | Release without publication |
| 8, 12 | No trace decision | Stay live for tool progress |
| 9, 10 | Concrete effects | Publish |
| 11, 13, 14 | Unqualified syscall observations | Publish |
| 15 | Candidate | Keep the final oracle publication |

All 13 exports matched the verifier and reported drain. No trace export or verifier timeout was recorded. No tool or lifecycle cancellation or timeout was reported. There were seven publications and 13 restores, including final inspection. The catalog grew from one record to eight.

Each release followed a normal tool reply and a bound trace with the same nonce, VM generation and VMM PID/start ticks. Each transition passed the separate idle census. This census does not record a tracer-specific exit. The guest retained trace files. A reply-derived residue flag does not show file removal.

| Call | Deadline due at initial check | Deadline due at recheck | Release ms | Restore ms |
|---|---|---|---:|---:|
| 2 | Yes | Yes | 223.796 | 734.910 |
| 3 | Yes | Yes | 168.090 | 403.940 |
| 4 | No | Yes | 177.274 | 359.583 |
| 5 | No | No | 176.940 | 320.806 |
| 6 | No | No | 201.884 | 376.119 |
| 7 | No | Yes | 232.792 | 311.165 |

All six releases retained the same catalog IDs and hashes through the transition and release. No released boundary had a publication or pack event. The helper verified DELETE, pidfd exit and HTTP 404 before it emitted skip completion. Independent host cuts verified the old VMM was absent after exit and before restore. The direct mode has no separate pre-restore HTTP observer. The approved wrapper independently verified HTTP 404 for all six released VMs after replay.

All six restores used execute step 4 snapshot `01a2317e-7442-7e21-9e23-829c9e691c73`, the last same-arm publication. Each restored VM had a new identity and was ready before the next dispatch.

**Sources:** Execute `kit/prepared/out/{events,lifecycle,host-cuts}.jsonl`, `freight-direct-*.json`, `raw/final-404-*/stdout` and `accounting/session-summary.json`.

## 2. Reply parity and measurements

The arms matched the requested events, waits, recorded passive progress identities and all 15 first statuses. Eleven replies matched both stream hashes. First difference: call 11 stderr. Calls 13 and 14 also differed on stderr. Call 15 differed on stdout. X1 had the same four differences and one release. These observations do not establish equal work, a cause for the reply differences, or a performance gain.

The table gives historical resident and OFF-stock references and the matched X2 arms. X2 cells show shadow / execute. Host cells give covered mean MiB, covered integral GiB·s and coverage.

| Measure | Resident reference | OFF-stock reference | X2 shadow / execute |
|---|---:|---:|---:|
| Replay session, s | 717.401 | 758.048 | 795.663 / 783.324 |
| Median request to first reply, s | 0.806 | 3.753 | 6.653 / 4.665 |
| Median dispatch to first reply, s | 0.330 | 0.491 | 0.378 / 0.430 |
| First-reply guest Linux use, MiB | 224.53 | 234.50 | 222.09 / 231.74 |
| First-reply workload charge, MiB | 20.59 | 32.90 | 29.92 / 31.68 |
| First-reply feed charge, MiB | 15.46 | 15.15 | 14.63 / 14.74 |
| Host service charge | 1,862.58; 1,302.595; 99.82% | 1,716.54; 1,267.455; 99.74% | 4,185.39; 3,249.988; 99.93% / 3,783.90; 2,893.887; 99.98% |
| Workload VMM PSS | 272.72; 190.689; 99.80% | 46.45; 32.838; 95.51% | 65.38; 48.781; 96.02% / 62.22; 45.389; 95.36% |
| Selected file residency | 697.47; 487.093; 99.68% | 1,391.83; 993.950; 96.47% | 3,672.18; 2,758.775; 96.69% / 3,341.18; 2,519.618; 98.58% |

On the X2 common covered clock, service charge averaged 4,175.04 / 3,783.89 MiB over 783.101 s. Workload VMM PSS averaged 64.10 / 61.19 MiB over 723.967 s. Selected file residency averaged 3,663.40 / 3,343.56 MiB over 749.232 s.

First execute service charge was 4,059,996,160 bytes. First selected-file residency was 2,942,341,120 bytes. Both X2 arms copied the seed inside their measured cgroups. The historical arms did not. The meter counted the service cgroup and excluded the operator. File residency covers only the selected inodes.

Execute device `8:0` reported 172,511,232 read bytes and 43,577,344 write bytes across 783.145 s between endpoint midpoints. Brackets were `[223331716036460,223331740115838]` and `[224114863732225,224114881520984]` ns. Execute recorded 1,234,530,071 logical differential snapshot bytes, including 1,234,235,392 differential layer bytes. Startup prefetch reported 1,824,153,600 bytes read. Device attribution does not establish physical media writes or a causal I/O change.

**Sources:** Both X2 session summaries; execute `accounting/common-session.json`; `/home/user/ntu/AgentENV/freight-snapshot-experiment-report.md:111–129`; `/tmp/opencode/team.lQMPNH/tester-to-lead-resident-native-v2-final-audit.txt:9–29`.

## 3. Cleanup and evidence

The pilot deleted the owned inspection VM `01a2318a-4243-7e91-8a07-77a6c4802fe3`. The approved wrapper verified GET 404 and the empty roster. Teardown `--check` passed. The service closed at `2026-12-01T12:18:48.178858882Z` and its cgroup disappeared. All eight stock identities matched. No stock PID appeared in either accounting series.

- Execute `accounting/session-summary.json`, SHA-256 `ffa841f7175be0a78d42092db0a3c451f814a9d215ddb8375bcf7cc10eeeb6e7`: all 15 decisions, reply clocks and hashes, guest phase points, I/O endpoints and six release-to-restore joins.
- Execute `accounting/cgroup.jsonl`, SHA-256 `1f0f231d21acca763ce83e43f756733d30cca9452df77a43cea735fb80d1e4f0`: 894 raw rows, including three rows without complete file residency.
- Execute `accounting/common-session.json`, SHA-256 `bee7bc6b3ae4f750471e657d6285c2f8cb7cf9b4a7207aae218cdc9c3dde917f`: valid-interval intersections and covered integrals.
- Both spools retain `accounting/devices.json`, raw guest points, host samples, lifecycle and dispatch receipts, and cleanup records. The shadow receipt names the shadow spool and its summary pins.
