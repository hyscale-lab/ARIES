# Does live syscall evidence reduce the cost of VM checkpoints?

## 1. Result

**Untraced checkpoint/restore used 8.9% less measured host service memory on the common covered clock than keeping the VM resident. Median tool reply latency rose from 0.81 s to 3.75 s.** The [resident comparison](#5-guest-and-host-measurements) uses one run per arm. Some tool replies differed. The result shows an observed trade-off, not a general savings guarantee. The [fixed-skip pilot](#3-fixed-skip-pilot) proved restore from an older snapshot. The [live-trace pair](#4-live-trace-checkpoint-pair) used stock checkpoint policy; no trace qualified a skip.

Two [in-container replay pairs](#93-matched-native-skip-test) each verified one trace-driven skip and same-arm restore after call 6. Both final checks passed. The same four replies differed in each pair, so neither pair establishes savings for equivalent work.

```mermaid
flowchart LR
    A["Pinned Freight replay"] --> B["Run tool and retain first reply"]
    B --> C["Check progress and request deadline"]
    C -->|Pause not permitted| D["Keep VM running"]
    C -->|Pause permitted| E["OFF: no trace; ON: assess current trace"]
    E --> F["Publish checkpoint and confirm VM exit"]
    F --> G["Restore this arm's child before next tool"]
```

The [measurement record](#5-guest-and-host-measurements) separates Linux memory inside the VM from host service charge, VMM PSS, and snapshot-file residency. A reduction in one measure does not establish a reduction in the others. The [decision table](#6-experiment-dispositions) states which experiments ran. The [second benchmark](#7-second-benchmark) is blocked on archive access. No second replay has started.

## 2. Workload and pause contract

The input was one Harbor-origin Freight Dispatch trial (`fa1d8385-d7d0-4701-b73e-024703e6b34a`). ARIES replayed the original schedule on native Firecracker VMs. This was not a new agent run or an official benchmark regrade. The checkpoint arms used the same pinned starting snapshot content on separate backing files. The replay kept all 15 tool calls and 61 waits, including the final wait. The post-replay oracle checked `/workspace/dispatch` against a pinned digest and ran an independent check.

**Resident reference** means the new untraced run with the OFF-stock runner, source, seed content, and common measurement hooks. Its helper kept one VM and VMM live through all 15 calls, 61 waits, and both final checks. The initial restore is setup. The run did not publish, pause, restore, or apply reuse during the session. Both final digests matched OFF-stock. Cleanup left no active VM and the same seed-only catalog. Provider logs corroborate the read-only helper and observed lifecycle; they are not a complete API access log.

The resident run is matched to OFF-stock's measurement protocol, not the earlier fixed-skip pilot. No order randomization or repeat was run. The older `b0c8071` resident run remains historical context in the [evidence section](#8-evidence). Missing and inapplicable values are not measured zeros.

Pause permission is independent of permission to reuse. The runner checks tool completion, outstanding progress, and the next request deadline. If a tool is still running at the first reply, its later exit does not make that earlier boundary eligible. If stock can pause, it publishes a new snapshot. It confirms source exit and restores that arm's own snapshot before the next tool, or separately for final inspection. The diagram shows checkpoint permission, not the order of every probe: ON can collect a pre-decision trace, then keep the VM live if the final deadline check fails.

**Sources:** `full-stock-shadow-v1/contract.txt:1–3`, `{off,on}-native-audit/summary.json`, `{off,on}-native-audit/calls.json`, `{off,on}-native-audit/waits.json`, `{off,on}-native-audit/lineage.json`, and [resident reference receipts](#8-evidence).

## 3. Fixed-skip pilot

The cold-seed stock and treatment runs each completed all 15 calls and 61 waits. Both passed the pinned artifact and independent checks. Stock published 14 checkpoints. Treatment published 13. After call 2, treatment stopped its VM without publishing. The source VMM exited, an independent GET returned HTTP `404`, and the catalog did not change. Before call 3, a fresh VM restored **treatment's own call-1 snapshot**, not stock state. Every other pause used stock publication and restore. Neither arm selected a boundary from a live trace.

| Observed metric | Resident reference | Stock | Fixed call-2 skip |
|---|---:|---:|---:|
| Session elapsed | 717.401 s | 741.020 s | 731.369 s |
| Call 3 request to first reply | 0.526 s | 3.951 s | 0.722 s |
| Logical differential snapshot bytes | 0 | 1,007,054,382 | 960,059,837 |
| Provider prefetch read bytes for replay and inspection restores | 0 | 1,721,589,760 | 1,977,077,760 |
| Session service charge integral, covered intervals | 1,302.595 GiB·s | 1,113.670 GiB·s | 1,106.748 GiB·s |
| Mean service charge on pilot common clock | Not paired | 1,535.8 MiB | 1,549.6 MiB |
| Mean workload VMM PSS on pilot common clock | Not paired | 39.3 MiB | 36.1 MiB |
| Mean observed snapshot-file residency on pilot common clock | Not paired | 1,261.8 MiB | 1,287.1 MiB |

The pilot common clock spans 731.369 s for service charge, 709.512 s for VMM PSS, and 679.084 s for observed file residency. The resident reference is from a separate campaign. Its covered session charge is shown for context, not as a matched saving against this pilot. The lower pilot treatment VMM PSS coexisted with higher mean host service charge and higher observed snapshot-file residency. The shorter treatment session had a lower service integral. This pilot did not collect matched guest Linux memory.

Call 3 streams matched within the pilot. The fixed skip brought its reply from 3.951 s to 0.722 s; the separate resident run returned in 0.526 s. Timing and checkpoint sizes already differed before the skip. Calls 11, 13, and 14 later differed on stderr; call 15 differed on stdout. The final artifact did not resolve those differences. One fixed-order pair cannot identify their cause. Logical snapshot bytes and prefetch read bytes are not physical device I/O. Some physical device counters lacked endpoints, so the pilot does not establish net device I/O savings.

**Sources:** `tester-to-operator-lead-freight-cold-pair-final-audit.txt:1–37`, `operator-to-lead-tester-reviewer-cold-pilot-pair-complete.txt`, `freight-cold-pilot/paired-replies.json`, and [resident reference receipts](#8-evidence).

## 4. Live-trace checkpoint pair

The native two-tool qualification verified exact stdout, stderr, and exit status, observer exit before publication, a fresh restore, and rejection of the old trace envelope. The full Freight pair used stock lifecycle in both arms. OFF did not trace. ON bound each trace to the current call, nonce, VM, VMM process, boot, and parent generation. A shadow verdict did not control release. The separate progress guard still controlled whether the VM could pause.

The live checkpoint code rejects incomplete observer teardown before assessment (`75d8d3e`, `scripts/snapshot-trace/live_boundary.py:221–229`). At assessment it calls:

```python
    result = assess(prior, row, carried=carried)
```

`assess` defaults to `scoped=False`. That inserts `independent-effect-scope-unverified`, so the deployed Freight path cannot satisfy the candidate condition. The condition itself requires `trace_received` with no effects or gaps (`live_boundary.py:49–69,235`). This is a gap in qualified observation scope, not proof that no steps in Freight are reusable. The recorded decision rows also had other gaps and possible effects. A clean observer exit does not prove complete tool observation.

| Observed result | Resident reference | OFF-stock | ON-shadow |
|---|---:|---:|---:|
| Tool calls / waits | 15 / 61 | 15 / 61 | 15 / 61 |
| Publications with confirmed source exits | 0 | 13 | 12 |
| Tool restores / final inspection restores | 0 / 0 | 12 / 1 | 11 / 1 |
| Current-call trace bindings / verdicts | 0 / 0 | 0 / 0 | 15 / 13 |
| Real checkpoint skips | Not applicable | 0 | 0 |
| Pinned artifact and independent check | Pass | Pass | Pass |
| Session start to session end | 717.401 s | 758.048 s | 787.069 s |
| Logical differential snapshot bytes | 0 | 1,093,527,997 | 1,549,825,356 |

All 13 ON verdicts recorded `trace_unknown` and `possible_effect`. All had observer drain and residue removal. Calls 8 and 12 stayed live for progress and produced no verdict. In both arms, call 2 reached the checkpoint guard after the next request was due. The receipts do not give the exact guard deadline. The extra running first reply at call 8 explains why ON made one fewer stock publication. It was not a classifier skip.

Call 8 was the first difference: OFF replied with exit 0 at 8.408 s after dispatch. ON replied while running at 10.160 s and completed with exit 0 another 3.728 s later. Call 12 first replied while running in both arms. The passive completions do not have stream hashes. The first stream difference in the initial replies was call 11 stderr. Calls 13 and 14 differed on stderr, and call 15 differed on stdout. Both arms verified the final artifact, deleted all active VMs, and observed 30 seconds of retention.

| Median observed latency | Resident reference | OFF-stock | ON-shadow | Median paired ON minus OFF |
|---|---:|---:|---:|---:|
| Request to first reply, all 15 calls | 806 ms | 3,753 ms | 5,657 ms | +1,763 ms |
| Dispatch to first reply, all 15 calls | 330 ms | 491 ms | 645 ms | +304 ms |
| Request to first reply, 10 calls with matching first status and stream hashes | 608 ms | 3,284 ms | 4,533 ms | +1,349 ms |
| Dispatch to first reply, same 10 calls | 108 ms | 177 ms | 395 ms | +246 ms |

Against the resident reference, the median request-to-first reply was **2.947 s longer** on OFF-stock and **4.851 s longer** on ON-shadow. These are differences between run medians, not median paired differences. The 10-call subset has the same first status and stream hashes in all three runs. The resident first status matched OFF-stock on all 15 calls. Stderr differed at calls 11, 13, and 14, and stdout differed at call 15. Both final checks matched. Matching replies do not prove equal internal work.

The 13 ON trace exports took a median of 90.7 ms and a maximum of 274.7 ms. The host export brackets total 1.694 s. The guest reads total 0.266 s within those brackets; do not add them. The export is after the current call's first reply, not part of its dispatch-to-first span. Request-to-first also includes work before dispatch. These costs come from one fixed-order pair with different replies and lifecycle events. They do not isolate tracer overhead, and matching first replies do not prove equivalent internal work.

**Sources:** `operator-to-tester-reviewer-lead-two-tool-stage-native-result.txt`, `full-stock-shadow-v1/contract.txt:1–3`, `{off,on}-native-audit/{calls,lineage,summary}.json`, `on-native-audit/{comparison,traces}.json`, `tester-to-lead-operator-on-shadow-final-audit.txt:5–35`, `freight-pair-accounting/DERIVATION.md:5–21`, ARIES `75d8d3e:scripts/snapshot-trace/live_boundary.py:49–69,211–239`, and [resident reference receipts](#8-evidence).

## 5. Guest and host measurements

The full pair used the same guest probe at matching live boundaries. It reads `/proc/meminfo` and the workload and event-feed cgroup counters. `MemTotal − MemAvailable` is estimated Linux memory use inside the VM, not host memory. The callback checks the VM and role identities, uses a fresh nonce, and requires a matching ACK and a post-callback provider check. It does not wake a stopped VM. There is no guest memory integral, and a gap while the VM is stopped is not a guest reading of zero. ON tracer memory was not isolated into a separate cgroup.

| Sample coverage | Resident reference | OFF-stock | ON-shadow |
|---|---:|---:|---:|
| Validated lifecycle-bound guest memory points | 32 | 59 | 57 |
| Pre-tool / first-reply guest points | 15 / 15 | 15 / 15 | 15 / 15 |
| Pre-publication / restore-ready guest points | No such in-session phases | 14 / 13 | 13 / 12 |
| Confirmed VMM absence intervals | 0 | 13 | 12 |
| Host observations wholly within those intervals | Not applicable | 26 | 24 |
| Absence observations with reported cache issues | Not applicable | 11 | 8 |

Each absence interval has two event-bound observations between confirmed source exit and the next restore POST. These observations confirmed that the old VMM was absent. They also recorded host service charge and residency for selected own-child files. They do not establish continuous coverage or complete child-layer residency. Missing cache data is not zero cache. Service cgroup charge, VMM PSS, and file residency can overlap. Do not add them or add guest memory to host memory.

The retained Linux counter values cover 57 matched OFF/ON step/phase pairs. Two points exist only on OFF because call 8 did not pause on ON. The 32 resident points match the common live phases. Each cell gives the median estimated guest use, workload charge, and event-feed charge in MiB. These are point samples, not a guest memory integral. The final oracle used the live VM on resident and an inspection restore on OFF and ON.

| Guest measurement window | Resident reference | OFF-stock | ON-shadow |
|---|---:|---:|---:|
| Pre-tool, 15 matched points | 208.87 / 8.29 / 15.46 | 228.29 / 10.33 / 15.22 | 252.08 / 15.11 / 17.29 |
| First reply, 15 matched points | 224.53 / 20.59 / 15.46 | 234.50 / 32.90 / 15.15 | 262.94 / 29.58 / 17.29 |
| Pre-publication, 13 matched points | Not applicable | 230.30 / 13.47 / 15.22 | 261.14 / 17.19 / 17.29 |
| Restore ready, 12 matched points including inspection | Not applicable | 231.77 / 20.73 / 15.18 | 260.53 / 22.02 / 17.28 |
| Staged ready, 1 matched point | 225.95 / 2.28 / 18.76 | 240.68 / 1.11 / 17.41 | 236.02 / 12.84 / 19.42 |
| After artifact oracle, 1 matched point | 214.23 / 19.06 / 14.83 | 228.48 / 27.34 / 14.72 | 267.91 / 19.13 / 14.53 |

The host integrals cover intervals between adjacent valid samples less than 2.5 s apart. They use the average of each pair's values over the interval. VMM PSS requires an unchanged process and state; cache requires an unchanged measured inode set. Do not extrapolate at the session edges or across an invalid sample. The OFF and ON session windows are different lengths.

Each cell gives the covered mean in MiB, the covered integral in GiB·s, and the percentage of session time covered.

| Host session measure | Resident reference | OFF-stock | ON-shadow |
|---|---:|---:|---:|
| Service cgroup charge | 1,862.58 / 1,302.595 / 99.82% | 1,716.54 / 1,267.455 / 99.74% | 1,994.54 / 1,531.218 / 99.88% |
| Workload VMM PSS | 272.72 / 190.689 / 99.80% | 46.45 / 32.838 / 95.51% | 69.27 / 51.211 / 96.18% |
| Recorder VMM PSS | Not applicable | 1.54 / 1.060 / 92.74% | 1.33 / 0.937 / 91.99% |
| Selected file residency | 697.47 / 487.093 / 99.68% | 1,391.83 / 993.950 / 96.47% | 1,633.69 / 1,219.436 / 97.11% |

The resident run and OFF-stock also share covered intervals when each clock starts at `session_start`. Each row uses its own valid intersection. ON-shadow was not part of this comparison.

| Host measure on common covered clock | Covered seconds | Resident mean MiB / GiB·s | OFF-stock mean MiB / GiB·s |
|---|---:|---:|---:|
| Service cgroup charge | 716.132 | 1,862.58 / 1,302.595 | 1,697.70 / 1,187.283 |
| Workload VMM PSS | 685.758 | 272.85 / 182.726 | 47.58 / 31.866 |
| Selected file residency | 692.248 | 698.27 / 472.043 | 1,372.66 / 927.947 |

**OFF-stock had 8.9% lower mean service charge and 82.6% lower workload VMM PSS on the common covered clock.** Selected file residency was almost twice as high. The file meter included selected child files on OFF, but resident made no children. It does not assign cache ownership or measure all host memory. The service charge includes more than the workload VMM and can include some of the same cache. The accounting export does not separate file, anonymous, and kernel charge or identify pool PSS separately.

The common clock aligns elapsed time, not execution phases. The first service samples after session start were 1,690.30 MiB resident and 1,711.97 MiB OFF. Resident's 23 seed files had zero observed residency before launch, but launch files had mixed residency. Setup, reply timing, and four output hashes differed. One nonrandomized pair does not isolate the policy effect or establish equivalent-work savings.

For the 12 checkpoint steps common to both arms, the mean sampled service charge just after exit was 1,683.1 MiB OFF and 1,892.4 MiB ON. The mean before restore POST was 1,558.4 MiB OFF and 1,774.8 MiB ON. These are equally weighted point means, not time-weighted integrals. They do not isolate charge due to tracing or the cache.

| Service device `8:0` (`sda`), session endpoints | Resident reference | OFF-stock | ON-shadow |
|---|---:|---:|---:|
| Read bytes | 104,267,776 | 113,864,704 | 115,683,328 |
| Write bytes | 3,674,112 | 8,445,952 | 7,454,720 |
| Endpoint span | 716.132 s | 756.097 s | 786.131 s |

This is device-accounted service I/O, not all host I/O or media traffic. The endpoint windows differ. Do not sum stacked devices. The [accounting record](#8-evidence) includes per-publication bytes, device brackets, and host coverage by phase.

The [fixed-skip pilot](#3-fixed-skip-pilot) demonstrated that a smaller VMM PSS can coincide with a larger service charge. The separate Firecracker control in `must-store-set.md:28–41` measured 971 MiB for stay-resident and 1,781 MiB for warm-cache checkpoint/kill/restore over a 15 s wait. That was not Freight. The direction of the service-charge result in Freight is not a general rule for other workloads or cache conditions.

**Sources:** `full-stock-shadow-v1/contract.txt:2–3`, `{off,on}-native-audit/{points,absences}.json`, `freight-pair-accounting/{DERIVATION.md,guest-points.json,host-windows.json,io-brackets.json}`, `tester-to-lead-operator-on-shadow-final-audit.txt:37–59`, `tester-to-operator-lead-freight-cold-pair-final-audit.txt:22–36`, `tester-to-lead-resident-native-v2-final-audit.txt:13–31`, [Must-store set](must-store-set.md#why-it-matters), and [resident reference receipts](#8-evidence).

## 6. Experiment dispositions

| Experiment | Freight disposition |
|---|---|
| Resident VM, tracing off | Completed. No in-session checkpoints. The new run supplies guest and host reference measurements. |
| Native two-tool live observer and restore fixture | Passed. No reuse authorization. |
| Stock versus one fixed call-2 skip | Passed the release/restore mechanism. Diagnostic costs only. |
| Full stock OFF versus ON-shadow | Completed. Final artifacts matched; tool behavior differed. |
| Full aggressive live-trace shadow | Completed. Zero eligible skip candidates; no skip executed. |
| Full in-container tool-trace shadow | Completed. Four candidates in 13 decisions; stock policy made all transitions. See [direct tool tracing](#9-direct-tool-tracing). |
| Full live trace-driven checkpoint skip | Completed twice. Each execute arm skipped after call 6 and restored its own last published checkpoint. Both pairs are unscored because the same four replies differed. |

The aggressive shadow run completed all 15 calls and 61 waits in 766.274 s. Both final checks passed. It published eight stock checkpoints, deferred four proposed transitions at the final request deadline, and collected 53 verified guest memory points. All 13 trace decisions had `unavailable-syscall-result`; five also had decoded concrete file-operation labels. The other eight had no such label, which does not establish unchanged state. Two calls were still running at their first replies and had no verdict. The retained receipts do not identify the native record formats that caused the parser refusals.

The [matched direct-trace pairs](#93-matched-native-skip-test) are unscored. There is no measured false-reuse rate, equivalent-work resource saving, or production release claim. The explicit immutable-artifact mechanism and the earlier always-live tracing study were different experiments. Their results are in [the earlier report](snapshot-reuse-final-report.md).

**Sources:** [Pilot lifecycle](#3-fixed-skip-pilot), [live trace decisions](#4-live-trace-checkpoint-pair), [earlier experiments](snapshot-reuse-final-report.md), and `tester-to-lead-optimistic-shadow-v2-final-audit.txt:1–11` in the [private evidence directory](#8-evidence).

## 7. Second benchmark

**Blocked; no replay started.** The prior AgentENV report describes a timing-faithful PDF Digest replay with 12 checkpoints. Two historical references agree on the SHA-256 of the WildClawBench recording. The operator did not find the recording or fixture archives at the checked locations. The original session ID, starting snapshot, and expected final output manifest remain unverified.

The historical mapping shows 22 calls in 21 groups, including one concurrent pair. The adapter must preserve concurrent dispatch and active process handles across polls. Its final check must verify 65 renamed papers and the digest file. The workload does not have Freight's established event-feed role. The guest probe and pause guard must use PDF Digest's actual roles and progress obligations. The historical count does not establish 12 new pause opportunities or a safe skip.

Recover and verify the source and fixtures before staging. Keep PDF Digest results separate from Freight results. Do not insert a fixed skip without a benchmark-specific candidate and an explicit continuation check. Do not treat prior PDF Digest measurements as new results.

Biped Contact Dynamics is the best documented alternative. Its historical checkpoint run, source hashes, runtime digest, and oracle procedure are available. The runnable archive was not found at the checked locations. To qualify it, obtain the original trajectory and timed rollout for trial `902f08e2-bedd-41c1-b5df-a321f0a01cf4`, its pinned runtime and tool bundle, and the original lifecycle and final oracle receipts. Obtain the seed manifest if using an existing seed.

Roy's source files were not at the documented locations. The Next.js source files matched their pinned hashes, but its runtime, companion services, and pause eligibility remain unverified. These checks apply only to the authorized locations searched. They do not show that the archives are lost. Run only one second benchmark after its source, runtime, pause contract, and final oracle pass qualification.

**Sources:** [Must-store set](must-store-set.md#lead-insight), [Checkpoint timing](checkpoint-grace.md#what-a-provider-should-optimize), [experiment dispositions](#6-experiment-dispositions), `operator-to-lead-tester-reviewer-pdf-digest-source-qualification.txt:1–13`, and `operator-to-lead-tester-reviewer-second-benchmark-archive-hold.txt:1–14`.

## 8. Evidence

The private receipt directory is `/tmp/opencode/team.lQMPNH/`. The OFF and ON manifests are `off-native-audit/SHA256SUMS` and `on-native-audit/SHA256SUMS`. Receipt paths in this report are relative to that directory unless they identify a commit or a report.

The derived tables, privacy-filtered input rows, and reproduction instructions are in `freight-pair-accounting/`. `SHA256SUMS` covers the inputs and derived files. `DERIVATION.md:39–41` gives the local reproduction command; it does not start another replay.

The independent report check reproduced the guest phase medians, host memory integrals and coverage, latency, and device `8:0` I/O. See `tester-to-lead-freight-report-clearance.txt`.

Resident reference receipts: `resident-native-audit-v2/{SHA256SUMS,summary.json,disposition.json,provider-history.json,supplement.json}` and `operator-to-lead-freight-resident-native-result.txt`. `call-comparison.json` and `point-comparison.json` join the resident run to OFF-stock. `host-windows.json` and `io-brackets.json` preserve coverage by phase. `resident.jsonl.gz` contains the privacy-filtered meter rows. `compare.py` reproduces the comparisons from these rows and the retained OFF rows. Reported host means use `covered_mean` in bytes divided by `2^20`. For common coverage, divide covered GiB·s by covered seconds and multiply by 1024 for MiB.

The independent resident audit accepted the run and reproduced all 88 host-window rows and 288 device-I/O rows. See `tester-to-lead-resident-native-v2-final-audit.txt:1–31`.

Historical resident reference, not used in the current tables: [Native pair receipt](snapshot-reuse-evidence/operator-to-lead-tester-reviewer-b0c8071-freight-pair-complete.txt) and [summary](snapshot-reuse-evidence/paired-summary.json). The `b0c8071` untraced resident session took 741.051 s. Mean workload VMM PSS was 275.91 MiB over 740.000 covered seconds. Its file meter covered only three seed files, and it did not measure service cgroup charge. Do not pool the historical and new measurements.

## 9. Direct tool tracing

The test starts the original tool as a child of `strace` inside the workload container. The verifier binds the initial `execve` and tool exit to the trace. A native fixture matched stock reply bytes and exit status. It also tied a late `write` to a direct child created by `clone`. A denied launch produced no tool output and failed verification. The late-write fixture showed that tracing can delay reply delivery.

The replay classifies a capture after the in-guest verifier accepts the same exported bytes:

```python
                    gaps, effects, coverage = parse_trace(exported.stdout.decode('ascii', 'replace'), receipt['root'][0],
                                                           exit_code, concrete=concrete, possible_writes=possible,
                                                           tool_only=True, tool_start_verified=True)
```

In shadow mode, the classifier reports candidates. The independent pause checks still control which boundaries take stock checkpoints. A candidate is a trace verdict, not proof that the VM can stop or that restoring older state preserves later work. The tool trace excludes `runc`, the event feed, and independent writers. A trace of syscalls does not show all stores through existing shared mappings. A successful writable shared mapping is a possible write and vetoes a candidate.

| Native Freight direct shadow (`fa62b4d`) | Observed result |
|---|---:|
| Tool calls / waits | 15 / 61 |
| Trace decisions / accepted captures | 13 / 10 |
| Candidates | 4: calls 1, 6, 7, and 15 |
| Other decisions | 4 carried live effects, 2 concrete effects, 3 verifier refusals |
| Stock publications / restore-ready events | 8 / 8 |
| Total / replay time | 831 s / 768 s |
| Guest points / host samples / host cuts | 53 / 766 / 59 |
| Final artifact and independent check | Both passed |

Two calls had no trace decision. The three refusals came from `strace` argument notation on `clone3` and `getsockname`. The local parser fix at `9fbc1a0` passed seven focused tests. For the prototype retry, an export or verifier timeout after a normal tool reply disqualifies that capture and permits stock handling. Tool and lifecycle timeouts still abort the arm.

The independent boundary checks ruled out call 1 because the arm had no prior publication. They ruled out call 15 because it was the final oracle boundary. Calls 6 and 7 reached the shadow candidate branch. None proves an opportunity in a fresh execute arm. Compare shadow and execute on the same parser version before estimating skip savings. The shadow counts give coverage; they do not quantify a change in latency, guest memory, host service charge, VMM PSS, file residency, or snapshot I/O.

**Sources:** `/tmp/opencode/freight-direct.eMOTvO/F1-native-run-receipt.md:54–87`, `/tmp/opencode/freight-direct.eMOTvO/S1-shadow-receipt-2.md:21–58`, `/tmp/opencode/freight-direct.eMOTvO/X1-retry-gate-receipt.md:3–29`, `/tmp/opencode/freight-direct.eMOTvO/PLAN.md:16–18`, and ARIES `9fbc1a0:scripts/snapshot-trace/live_boundary.py:418–424,485–516` and `scripts/snapshot-trace/freight-direct.patch:185–201`.

The matched shadow on `9fbc1a0` completed 15 calls and 61 waits in 767.970 s of replay (831.265 s total). Both final checks passed. It published eight checkpoints. The verifier accepted all 13 traces. The host classifier still rejected calls 11, 13, and 14 because it could not interpret some syscall results. Call 6 passed the same-arm and deadline checks and took a normal shadow checkpoint. Call 7 reached the candidate branch, but the transition was deferred. No actual skip occurred in this arm.

The matched shadow recorded 1,307,120,520 logical differential snapshot bytes and 1,336,045,568 startup-prefetch read bytes. These are not physical device I/O. It collected 53 verified guest points, 209 live VMM PSS samples, and 760 complete snapshot-file residency samples. None of its 59 charge samples included the provider server. Service-only charge is unavailable.

**Source:** `/tmp/opencode/freight-direct.eMOTvO/X1-matched-shadow-result.md:3–35`.

### 9.1. Syscalls by operation

Freight records all replay calls below as `exec_command`. The command column shows the original Bash text. Rows marked “excerpt” omit multiline bodies; the [exact command extract](freight-trajectory-commands.json) preserves each full `arguments.cmd`. Counts use successful, complete `strace` rows only. They exclude split rows and are not full syscall counts. Each counted replay trace matched its verifier receipt digest.

| Operation | Original Bash command | Observed syscalls |
|---|---|---|
| Inspect files or directories, call 1 | `ls -la /workspace; ls -la /app/packet; find /app -name AGENTS.md -print` | `openat` with `O_RDONLY`, 2 `getdents64`, 29 `newfstatat`, 12 `statx`, and 1 `fstat` on workspace targets. Three `write` calls sent output to stdout or stderr pipes. The file write filter found no successful write to a decoded absolute file descriptor outside `/proc`, `/sys`, and `/dev`. |
| Read packet files and list files, call 2 | `cat /app/packet/{README.md,OUTPUT_SCHEMA.md,EVENT_RECORD_SCHEMA.md}; find /app/packet/{static,sop,contracts} -type f -maxdepth 3 -print` | The `cat` process had 6 positive `read` results on decoded absolute file descriptors outside `/proc`, `/sys`, and `/dev`. |
| Read file data, part of call 15 | `ls -lh /workspace/dispatch; /workspace/dispatch --help; python3 - <<'PY'` (excerpt) | 19 positive `read` results on workspace file descriptors, plus read-only opens. This describes the file I/O in a mixed call; it does not classify the full call as read-only. |
| Create the patch helper, call 9 | `cat > /tmp/apply_patch <<'PY'` and `chmod +x /tmp/apply_patch` (excerpts) | One `openat(O_WRONLY\|O_CREAT\|O_TRUNC)` returned a decoded file descriptor. The call had one positive `write` to a decoded file and one successful `fchmodat`. It also had two positive writes to stdout or stderr pipes. |
| Add a source file and run it, call 10 | `/tmp/apply_patch <<'PATCH'` with `*** Add File: /workspace/dispatch` (excerpt). Then runs `init`, `plan`, and `audit`. | The full call had 17 successful exclusive-create `openat` calls, one create-or-truncate `openat`, 23 positive `write` results to decoded files, 17 successful `rename` calls, and one `fchmodat`. The `apply_patch` process itself had 33 positive `read` and 5 positive `write` results on decoded absolute files outside `/proc`, `/sys`, and `/dev`. The full-call rename count does not attribute those renames to that process. |
| Descendant write, native fixture | No trajectory command. The separate fixture runs `late.bash`. | A tool created a direct child with `clone`. The child used `write` to put one byte in a file after the root tool exited. |
| Map memory, calls 6 and 10 | Call 6: `ls -la /app; which python3; python3 - <<'PY'` (excerpt). Call 10: see the add-and-run row. | The shadow traces recorded `mmap`. A successful map does not prove a store. |
| Add test source, call 11; edit dispatch source, calls 13 and 14 | `/tmp/apply_patch <<'PATCH'`, with `*** Add File: /tmp/test_dispatch.py` for call 11 or `*** Update File: /workspace/dispatch` for calls 13 and 14. Each ends with `python3 /tmp/test_dispatch.py` (excerpts). | The raw traces contain `clone3` and `getsockname`. The verifier refused these traces, so there are no verified edit syscall counts for these calls. |

The syscall name alone cannot identify a retained change. A successful `write` to an output pipe is different from a successful `write` to a workspace file. A successful `openat` with `O_TRUNC` can change a file before any `write` call.

**Sources:** Native S1 run `5f319cdf…`, `kit/prepared/out/freight-direct-{1,2,9,10,15}-*.syscalls` and matching `.json` receipts; [exact command extract](freight-trajectory-commands.json); `/tmp/opencode/freight-direct.eMOTvO/F1-native-run-receipt.md:70–80`; `/tmp/opencode/freight-direct.eMOTvO/S1-diagnostics.md:43–74`; and `/tmp/opencode/freight-direct.eMOTvO/S1-shadow-receipt-2.md:44–56`.

### 9.2. Original replay commands

[Exact commands and tool arguments](freight-trajectory-commands.json) lists all 15 guest tool calls. Each `arguments.cmd` preserves the recorded string, including multiline shell commands, embedded Python, and patch bodies. Call ID and step ID matched all 15 native dispatch records. The trajectory also contains three `update_plan` calls at steps 10, 15, and 21. These did not dispatch guest shell commands.

| Replay call | Trajectory step | What the original command requests |
|---:|---:|---|
| 1 | 4 | List `/workspace` and `/app/packet`; find `AGENTS.md` under `/app`. |
| 2 | 5 | Read the packet README and two schemas with `cat`; list static, policy, and contract files with `find`. |
| 3 | 6 | Read `/app/packet/OUTPUT_SCHEMA.md` with `cat`. |
| 4 | 7 | Read policy, static, and contract files with `cat`. |
| 5 | 8 | Read the dispatch policy and fleet, driver, and route CSV files with `cat`. |
| 6 | 9 | Inspect selected environment values and `/app`; locate Python and check imports for SciPy and OR-Tools. |
| 7 | 11 | Find `apply_patch` on `PATH` with `which`. |
| 8 | 12 | List `/tmp` and search for an `apply_patch` file. |
| 9 | 13 | Write a Python patch helper to `/tmp/apply_patch` with `cat`; give it execute permission. |
| 10 | 14 | Use that helper to **add** `/workspace/dispatch`. Run `init`, `plan`, and `audit` with output files in `/tmp`; read the audit output. |
| 11 | 16 | Add `/tmp/test_dispatch.py` with the helper; run the tests. |
| 12 | 17 | Run a Python planner timing probe with generated requests. |
| 13 | 18 | **Update** `/workspace/dispatch` with the helper; run the tests. |
| 14 | 19 | **Update** `/workspace/dispatch` again; run the tests. |
| 15 | 20 | List the executable and run `--help`; check planner, commit, and audit behavior; read and compile the dispatch source. |

This mapping refines the syscall labels in [section 9.1](#91-syscalls-by-operation). Call 2 is a source-file read and listing command. Call 9 is a helper-file creation. Call 10 creates the dispatch executable and then runs it; its `rename` calls do not make the patch an edit to a pre-existing dispatch file. Calls 13 and 14 are the explicit source edits. Their traces failed verification on this shadow run, so section 9.1 does not assign them verified syscall counts.

**Sources:** Original Harbor trial `fa1d8385-d7d0-4701-b73e-024703e6b34a`, `agent/trajectory.json` (SHA-256 `9608586b29c936f380fcf5fe0c794e9c3d50065b81ef3af58ad922414ff16cc5`); native S1 run `5f319cdf…`, `kit/prepared/out/events.jsonl` (`tool_dispatch` rows); and [exact command extract](freight-trajectory-commands.json).

### 9.3. Matched native skip test

The first matched shadow and execute arms used the same `9fbc1a0` kit and separate copies of the seed. Both completed 15 tool calls and 61 waits, including the final wait. Both passed the final artifact and independent checks. Neither arm reported a cancellation or timeout. All 13 trace exports in each arm matched their verifier receipts.

After call 6 (trajectory step 9, [original command](#92-original-replay-commands)), the execute arm passed the independent pause and deadline checks. It released the source VM in 145.228 ms without publishing. The release helper verified VMM exit and HTTP `404`. Independent host samples confirmed VMM absence. The catalog IDs and hashes did not change. A fresh VM restored the same execute arm's last publication from step 8 in 324.637 ms and was ready before call 7. Call 7's exit and stream digests matched shadow. The separate idle census did not record a tracer-specific exit. The verifier reported drain; guest trace files stayed in place.

| Observed measurement | Shadow | Execute |
|---|---:|---:|
| Publications / no-publication releases | 8 / 0 | 7 / 1 |
| Replay duration | 767.970 s | 765.700 s |
| Pilot duration, including retention | 831.265 s | 829.099 s |
| Request to reply, range | 0.986–11.582 s | 0.859–11.571 s |
| Differential snapshot bytes | 1,307,120,520 | 1,208,553,239 |
| Startup prefetch bytes read | 1,336,045,568 | 1,369,980,928 |
| Guest `MemAvailable`, 53 points per arm | 3,730,032–3,821,960 KiB | 3,742,188–3,823,852 KiB |
| VMM PSS, live samples | 117,961,728–366,416,896 B (209) | 103,433,216–349,123,584 B (204) |
| Snapshot-file residency, complete samples | 2,972,999,680–4,195,946,496 B (760) | 2,996,699,136–4,204,802,048 B (760) |

Execute published 98,567,281 fewer logical snapshot bytes and reported 33,935,360 more startup-prefetch read bytes. Physical device writes and request-to-first-output latency were unavailable. The charge samples excluded the provider server, so they do not measure host service charge. Keep guest memory, VMM PSS, and snapshot-file residency separate.

All 15 exit statuses matched, but stderr differed on calls 11, 13, and 14, and stdout differed on call 15. The first difference was after the skip. The pair does not identify its cause. Both scopes closed with an empty roster, and the stock service's eight processes retained their PIDs and start times.

**Sources:** `/tmp/opencode/freight-direct.eMOTvO/X1-matched-shadow-result.md:3–35` and `/tmp/opencode/freight-direct.eMOTvO/X1-matched-execute-result.md:3–55`.

### 9.4. Repeat of the matched test

The repeat used the same kit with fresh scopes and independent copies of the seed. Both arms completed all 15 calls and 61 waits, including the final wait. Both final checks passed. Execute again skipped only after call 6. The release took 217.060 ms. The helper verified VMM exit and HTTP `404`; independent host samples confirmed VMM absence. The catalog IDs and hashes stayed unchanged, and the release emitted no publication or pack event. The same arm restored its step 8 checkpoint into a fresh VM in 290.402 ms. The VM was ready before call 7, and that call's exit status and stream digests matched shadow. The verifier reported drain; there was no independent tracer-specific exit record, and guest trace files stayed in place.

| Observed measurement | Repeat shadow | Repeat execute |
|---|---:|---:|
| Publications / no-publication releases | 8 / 0 | 7 / 1 |
| Replay duration | 766.640 s | 767.094 s |
| Pilot duration, including retention | 829.931 s | 830.440 s |
| Request to reply, range | 0.904–11.620 s | 0.948–11.462 s |
| Differential snapshot bytes | 1,297,335,176 | 1,267,285,783 |
| Startup prefetch bytes read | 1,394,892,800 | 1,392,590,848 |
| Guest `MemAvailable`, 53 points per arm | 3,747,824–3,823,152 KiB | 3,736,484–3,820,396 KiB |
| VMM PSS, live samples | 102,163,456–365,151,232 B (210) | 95,028,224–363,144,192 B (207) |
| Snapshot-file residency, complete samples | 2,996,699,136–4,294,164,480 B (759) | 2,996,699,136–4,242,132,992 B (763) |

Execute published 30,049,393 fewer logical snapshot bytes in the repeat. Its replay took 0.454 s longer, whereas the first execute replay took 2.270 s less. Host service charge, physical device writes, and request-to-first-output latency were unavailable. Both pairs differed on stderr for calls 11, 13, and 14 and on stdout for call 15. The repeat confirms the skip and restore, but it does not identify the cause of the reply differences or establish savings for equivalent work. Neither arm reported a cancellation or timeout. Both scopes closed with an empty roster, and the eight stock processes retained their PIDs and start times.

**Sources:** `/tmp/opencode/freight-direct.eMOTvO/X1-repeat-shadow-result.md:3–45` and `/tmp/opencode/freight-direct.eMOTvO/X1-repeat-execute-result.md:3–61`.
