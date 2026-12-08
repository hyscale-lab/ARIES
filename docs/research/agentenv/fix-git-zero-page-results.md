# Does zero-page checkpoint elision reduce memory use on ARIES `fix-git`?

## 1. Finding

**It reduced checkpoint storage. It did not demonstrate lower host memory consumption or lower call latency.** The live [benchmark and recording](#2-workload-and-treatment) used Hermes and TerminalBench. Each native replay restored a VM and passed a fresh verifier. The [paired measurements](#3-footprint-and-latency) compare the same provider binary with one writer option off or on. The [validity checks](#4-validity-and-decision) limit the conclusion to this workload and checkpoint boundary.

In the only pair that met the whole-replay matching rule, the child RAM file occupied **556 KiB less** with elision. Mean service memory during the wait was **3.46 MiB higher**, but its starting charge was already **9.09 MiB higher**. The first post-restore RPC reply arrived **12.04 ms sooner** in that pair. Neither difference establishes a causal performance effect.

**Sources:** [Arm measurements, lines 2–18, 55–57](fix-git-evidence/scored-summary.txt); [campaign record, lines 1–7](fix-git-evidence/operator-to-lead-tester-and-researchers-scored-results.txt).

## 2. Workload and treatment

The live ARIES command used `--record-for-replay profiles/hermes-tb2-fix-git-grpc-deepseek.json` at `b99c684`. It recorded 17 sandbox calls: 11 executions, one stat, four reads and one write. The live Docker verifier awarded reward 1. Managed Docker replay completed but reused the source grade. The six measured native replays each ran a fresh verifier: **2/2 tests passed, reward 1**, and all produced the same final Git tree and tracked artifact digest.

Three pairs used the same immutable native parent, isolated stores, adapter `fe40c35`, and provider `f538b58`. The arm order was OFF/ON, ON/OFF, OFF/ON. Each arm used the same source-dependency rule: preserve call 13's original arrival, but dispatch it only after call 12 acknowledges the file replacement. All six reproduced the expected post-write response. All 102 caller receipts matched their respective bridge audits; this does not mean all outputs matched the original Docker run.

The treatment changed the RAM-layer writer, not the suspension policy. The key branch in `src/sandbox/firecracker/overlaybd_snapshot.rs:678–686` selects:

```rust
            compact_memory_pages(src_layers, mappings, virtual_size, commit_args).await?
```

The enabled writer tests selected 4 KiB pages and records an explicit zero extent for an all-zero page. An absent extent would inherit the parent and could return stale nonzero bytes. All other selected pages remain payload. This is **not** the complete “must-store set” in `must-store-set.md:15–24`. The measurements include implementation differences in copying and indexing; they do not isolate the CPU cost of the zero test.

**Sources:** [Live run and replay provenance, lines 1–3](fix-git-evidence/operator-to-lead-live-benchmark-grade.txt); [campaign record, lines 1–7](fix-git-evidence/operator-to-lead-tester-and-researchers-scored-results.txt); [must-store research](must-store-set.md).

## 3. Footprint and latency

Differences below are **ON minus OFF**. Wait memory is mean service cgroup charge, including file cache charged to that group. The integral spans reply 2 through reply 3. Latency runs from the first post-restore RPC request to its first observed reply payload. These are **sandbox RPC** measurements, not model tool-call wall times.

| Pair | Whole replay matched between arms? | Wait memory, MiB | Memory integral, GiB·s | First post-restore reply, ms | ON writer payload omitted, KiB |
|---|---|---:|---:|---:|---:|
| 1 | Yes, except verified Git ID drift | +3.465 | +0.01382 | −12.037 | 676 |
| 2 | No: different file reads | +25.533 | +0.07403 | −41.581 | 688 |
| 3 | No: different file reads | +3.351 | +0.01667 | +43.214 | 652 |

In pair 1, OFF and ON used **465.788 and 469.253 MiB** during the wait. VM process PSS fell 5.688 MiB and resident repository cache fell 1.212 MiB. Those figures overlap other charges and must not be added to the cgroup total. The sampler covered the service, not every memory charge on the machine. No competing workload tested usable capacity.

The writer omitted 692,224 bytes in pair 1 relative to its own selected input. The actual OFF and ON child files occupied 11,100,160 and 10,530,816 allocated bytes. The difference is 569,344 bytes, not 692,224: the two arms did not select identical numbers of bytes. Both startup packs occupied 4 KiB.

First post-restore reply times in pair 1 were **517.118 and 505.082 ms**. In contrast, dispatch-to-completion took **44.660 and 47.341 ms**: the ON operation itself finished later relative to dispatch. Reporting only the 12 ms improvement would hide this distinction. The [102 per-call rows](fix-git-evidence/scored-calls.csv) include request-to-first-reply, request-to-completion, dispatch-to-completion, admission and dependency wait.

**Sources:** [Raw arm summary, lines 2–57](fix-git-evidence/scored-summary.txt); [all paired differences](fix-git-evidence/scored-pairs.json); [per-call measurements](fix-git-evidence/scored-calls.csv).

## 4. Validity and decision

All six attempts counted; none was replaced. Reads 10 and 11 could overlap write 12 on native replay. In pairs 2 and 3, OFF and ON read different, identified versions of the same file. In pair 1, both arms returned the same values, but read 11 differed from the live source. Thus no pair both matched across arms and reproduced every intermediate live read. The later read differences cannot explain earlier memory samples. They still matter to a whole-replay comparison under the original matching rule.

All three observed mean wait charges rose with elision. The runs neither demonstrate a reduction nor establish that elision increases total host RAM. The measured payload reduction is below 0.7 MiB per enabled checkpoint. This is smaller than pair 1's starting imbalance alone. Sampling was approximately every 250 ms for the cgroup and every second for repository residency. The study does not support a population tail, a throughput estimate, or a conclusion about other workloads.

**Decision:** retain the checkpoint-storage result. Do not present zero-page elision as a host-density or latency optimization on `fix-git`. Another repetition on the same setup needs a deployment-relevant minimum saving and a noise threshold set in advance. Testing parent-equal or guest-free pages, a larger workload, or actual capacity under pressure would answer different questions.

**Sources:** [Campaign interpretation and measurement limitations, lines 3–9](fix-git-evidence/operator-to-lead-tester-and-researchers-scored-results.txt); [paired results, lines 55–57](fix-git-evidence/scored-summary.txt).

## 5. Independent review

After exchanging written challenges, all three Astra researchers voted to stop this campaign. They agreed that the writer omitted payload and that the measurements establish neither a host-memory benefit nor a penalty. They did not conclude that further memory optimization is impossible. Their decision applies to repeating this treatment on this workload with this measurement setup.

**Sources:** [Researcher A: workload and timing](fix-git-evidence/mem-a-final.txt); [Researcher B: measurement and baseline](fix-git-evidence/mem-b-final.txt); [Researcher C: alternative explanations and capacity](fix-git-evidence/mem-c-final.txt).

The [independent tester’s receipt audit](fix-git-evidence/tester-to-operator-and-researchers-scored-audit.txt) confirmed the denominators and all 102 caller-to-bridge hashes. Subtracting each arm’s initial idle charge reverses the sign for pair 1. This sensitivity check shows why the experiment cannot assign the observed memory difference to elision; it is not a causal correction.
