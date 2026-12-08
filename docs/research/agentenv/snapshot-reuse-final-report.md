# Can ARIES reuse the latest VM snapshot after a tool call?

## 1. Decision

**Yes for an operation that reads an immutable snapshot artifact by contract. Not established for ordinary guest commands classified from syscalls.** The [native four-step experiment](#2-e1-latest-snapshot-reuse) demonstrated the desired restore. The [full Freight replay](#3-e21-syscall-tracing-on-a-real-workload) measured syscall observation, not snapshot avoidance. The [prediction test](#4-e22-why-the-held-out-test-did-not-run) stopped before scoring. All three researchers recommended stopping under the stock guest contract.

There is **no measured reduction in host memory, checkpoint I/O, or next-call latency from syscall-based reuse**. The earlier [zero-page experiment](fix-git-zero-page-results.md) tested a different optimization: writing fewer bytes in a checkpoint that still happens.

**Sources:** [E1 native receipts](snapshot-reuse-evidence/operator-to-lead-tester-reviewer-c4ef397-native.txt), lines 1–3; [Freight pair receipts](snapshot-reuse-evidence/operator-to-lead-tester-reviewer-b0c8071-freight-pair-complete.txt), lines 1–8; [public preflight stop](snapshot-reuse-evidence/operator-to-lead-tester-reviewer-developer-e22-v2-public-stop.txt).

## 2. E1: latest-snapshot reuse

The native fixture started with `S0`. Steps 1 and 3 performed a host-side artifact read, bound to a branch and an exact published generation. These operations did not promise the effects of a guest filesystem open. Step 2 wrote `new` and published `S2`. Step 3 read `new` from `S2` without publishing `S3`. **Step 4 restored `S2`, saw `new`, wrote `end`, and published `S4`.** An independent clone restored `S4` and read `end`. Excluding initial preparation, exactly two new snapshots were published.

Two failures tested a more important property than the snapshot count. Before a provider save, failure left the changed VM available; a subsequent checkpoint recovered `new`. After a provider save but before branch approval, failure left a distinct provider child. The controller refused stale reads and refused to restore the old branch parent. It did not silently discard the change.

The real ARIES `fix-git` source produced nine completed tool groups across 17 sandbox RPCs, including two bootstrap RPCs without tool IDs. Under the recorded contract, no group qualified for pause and immutable reuse. The stock and E1 qualification runs each completed all RPCs and earned fresh verifier reward 1. Both stayed live throughout. Scored performance repeats were canceled. **The fixture proves a mechanism; it does not supply a workload saving.**

**Sources:** [E1 results](snapshot-reuse-e1-results.md); [native generation IDs, failure receipts and benchmark results](snapshot-reuse-evidence/operator-to-lead-tester-reviewer-c4ef397-native.txt), lines 1–3; [decision contract and scope](snapshot-reuse-plan.md).

## 3. E2.1: syscall tracing on a real workload

The operator replayed the same pinned Harbor-origin Freight Dispatch recording twice on fresh stock Firecracker VMs. The first arm staged the tracer but did not enable it. The second enabled guest tracing. Both arms kept the VM live. They used the same deadlines and isolated event feed. Neither arm changed the original trajectory or substituted a prior snapshot between steps.

| Full session, one fixed-order pair | Tracing off | Tracing on |
|---|---:|---:|
| Completed tool groups / modeled waits | 15 / 61 | 15 / 61 |
| Session elapsed | 741.051 s | 765.840 s |
| Union of dispatch-to-first-reply intervals | 17.236 s | 35.182 s |
| Call 12: first reply to eventual exit | 1.652 s | 2.372 s |
| Final dispatch artifact matched the pinned digest | Yes | Yes |

The observed session difference was **+24.790 s (+3.35%)**. The first-reply interval union increased by **17.946 s**. These are observations from one pair, not general tracer overhead estimates. Both arms matched 14 of 15 source first-reply statuses. Call 12 first returned “running,” then exited 0. Later completion does not make the earlier wait safe to suspend. Matching final artifacts also did not make intermediate outputs identical.

All 15 collectors attached. Fourteen root exits were verified; call 8 exceeded its syscall cap. Every call lacked at least one descendant exit record. The event feed lived outside the traced process tree. Collector CPU totaled 14.943 s and supervisor CPU 0.092 s. The collector received about 26.2 MB of raw syscall text. The operator purged raw traces after classification and deleted both VMs.

The Freight classifier always emitted `candidate=false` and never authorized release. **Zero nominations was an implementation property, not evidence that none of the calls were reusable.** No false-reuse rate can be calculated from this pair.

**Sources:** [Pair receipts](snapshot-reuse-evidence/operator-to-lead-tester-reviewer-b0c8071-freight-pair-complete.txt), lines 1–8; [OFF/ON summary](snapshot-reuse-evidence/paired-summary.json); [trace coverage counts](snapshot-reuse-evidence/trace-counts.json).

## 4. E2.2: why the held-out test did not run

The follow-up used a nonconstant prediction rule and two simpler comparators. The intended question was whether trace evidence could distinguish a private regular-file read from an operation such as a pipe read or an advance of a shared file offset. The tester sealed nine cases before qualification. The rule could predict a match without authorizing release. The proposed oracle compared continuing the actual VM against restoring its latest published parent, while retaining the original tool reply.

Public controls exposed two barriers. First, a separate workload-root process successfully registered a watch on the fixture directory. A caller’s syscall trace and two descriptor-table observations did not exclude observers or additional file-description holders over the entire interval. Second, only the traced mode rewrote a peer-visible journal and stopped the peer after the parent cut. The protocol itself could therefore affect later observations. This was a demonstrated difference in the protocol, not a scored continuation mismatch.

**Held-out denominator: zero opened, zero predictions scored, zero continuation comparisons.** Neither precision, false-reuse rate, incremental nominations over the simpler comparators, nor memory recovered by reuse was measured. The result rejects this qualification setup; it does not disprove every possible syscall predictor.

**Sources:** [Native public preflight](snapshot-reuse-evidence/operator-to-lead-tester-reviewer-developer-e22-v2-public-stop.txt); [semantic assessment](snapshot-reuse-evidence/e22-a-stop-vote.txt); [measurement assessment](snapshot-reuse-evidence/e22-b-stop-vote.txt).

## 5. Recommendation

**Stop this campaign on the stock guest.** Keep the generation-bound artifact mechanism for callers that can explicitly use that interface. Keep syscall tracing as diagnostic evidence for suspected effects, incomplete coverage, and work continuing after a reply. Do not let the absence of a flagged syscall trigger VM release.

Moving the observer journal outside session-visible state would fix one problem, not both. A different experiment would need an enforced boundary that accounts for every permitted holder, transfer, observer and writer through final close. It should then compare tracing against the same confinement without tracing: if confinement alone gives the same answer, tracing adds cost but no decision value. No deployment or capacity claim follows until real whole-session skips, host memory including cache, and next-call latency are measured at equal progress obligations.

**Sources:** Final written votes from [researcher A](snapshot-reuse-evidence/e22-a-stop-vote.txt), [researcher B](snapshot-reuse-evidence/e22-b-stop-vote.txt), and [researcher C](snapshot-reuse-evidence/e22-c-stop-vote.txt).
