# X2 shadow: Freight Dispatch launch and accounting

Shadow completed 15 requests, dispatches and replies, and 61 wait start/end pairs. The final wait was 12 ms at rollout line 153. Both final oracles passed. Six live candidates passed the execute gate. The approved teardown verified an empty roster, GET 404 for the inspection VM, and unchanged stock identities. The fresh service cgroup disappeared.

The exact X2 kit passed its full manifest check on the local host and the worker. Manifest `8c038a91…`, checkpoint helper `a5649228…` and unchanged runner `a1415717…` matched. The worker meter matched `bfda3029…`. The worker reported cgroup v2 and the same eight stock task identities as X1.

The fresh service copied and verified 23 seed files. The registry data bind was read-only. There was no default route. The unit reported enabled CPU, memory and I/O accounting, with the launcher as its main PID. The server was PID `834947`, start ticks `22208791`. The registry, ublk daemon and both initial provider VMMs were service members. The external meter read `memory.current` and `io.stat` and observed three seed files before preparation expanded the selected file set.

Before replay, the meter bound source VMM PID `835066`, start ticks `22209557`, and pilot PID `836090`, start ticks `22221578`, to the same fresh cgroup. The external meter stayed outside. The existing PSS sampler stays inside the pilot cgroup. The service copied the seed inside its cgroup, unlike resident and OFF-stock.

**Sources:** Worker spool `$HOME/f1-native-bf4d7fea75f611226ab8e115a1937163e73da74e720938e7a116274fa2437b83`, `scope-serve.log`, `accounting/{preflight-service,preflight-files,initial-membership,devices}.json`, `accounting/cgroup.jsonl`.

## Verdicts and lifecycle

| Calls | Trace verdict | Shadow action |
|---|---|---|
| 1 | Candidate | Publish; no prior same-arm publication |
| 2–7 | Candidate | Publish after the independent pause and lineage checks |
| 8, 12 | No trace decision | Stay live for tool progress |
| 9, 10 | Concrete effects | Publish |
| 11, 13, 14 | Unqualified syscall observations | Publish |
| 15 | Candidate | Keep the final oracle publication |

Calls 2 and 3 reached consideration after their recorded deadlines. Calls 2, 3, 4 and 7 passed the transition recheck after their deadlines. The census showed one process and one thread in each role, and zero inflight TCP connections at all six candidate checks. All 13 exports matched the verifier and reported drain. No trace export, verifier, tool or lifecycle timeout was recorded. No cancellation was reported. There were 13 publications, zero releases and 13 restores including final inspection. The catalog grew from one record to 14.

## Baseline-compatible accounting

The replay session took 795.663 s. Median request-to-first-reply was 6.653 s, and median dispatch-to-first-reply was 0.378 s. At 15 checked first replies, medians were 222.09 MiB guest Linux use, 29.92 MiB workload charge and 14.63 MiB feed charge.

| Host metric | Covered mean MiB | Covered GiB·s | Covered s | Coverage |
|---|---:|---:|---:|---:|
| Service charge | 4,185.39 | 3,249.988 | 795.143 | 99.93% |
| Workload VMM PSS | 65.38 | 48.781 | 764.008 | 96.02% |
| Selected file residency | 3,672.18 | 2,758.775 | 769.293 | 96.69% |

The first in-session service charge was 4,081,037,312 bytes. First selected-file residency was 2,918,535,168 bytes. The seed copy took place in the measured cgroup. The higher starting charge limits comparison with the historical baselines.

Device `8:0` reported 152,494,080 read bytes and 11,927,552 write bytes across 795.143 s between endpoint midpoints. The endpoint brackets were `[222251434343160,222251459460467]` and `[223046581223905,223046599249873]` ns. These are service-accounted device counters. Logical differential snapshot bytes were 1,609,423,293, including 1,608,876,032 differential layer bytes. Startup prefetch reported 2,024,599,552 bytes read.

**Evidence:** The worker spool retains `kit/prepared/out/{events,lifecycle,host,host-cuts}.jsonl`, checked guest points, bound verifier receipts, and cleanup records. `accounting/session-summary.json` (`1536db4bb420…`) includes all 15 call decisions, both clocks, reply hashes, guest phase points and all device endpoints. `accounting/cgroup.jsonl` (`07157e08dedf…`) includes 925 raw rows, including 12 rows without complete file residency.
