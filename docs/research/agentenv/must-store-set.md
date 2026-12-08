# What does an idle agent sandbox actually owe the host?

This memo extends the [sandbox memory design memo](sandbox-memory-decisions.md) and the [checkpoint timing analysis](checkpoint-grace.md). Those asked for four measurements: paired parent/child bytes at a paused cut, a guest–host contract for free pages, a live-reclaim control, and the origin of the 194 MiB of duplicate ancestor copies. All four now exist. Every number below is measured unless it is marked as a projection.

## Lead insight

**Stock AgentENV writes 5 to 13 times more memory at a checkpoint than the next tool can ever observe.** After removing pages whose bytes are recoverable elsewhere and pages the guest allocator holds free, the part that must be stored was:

| Workload (stock AgentENV, pc797) | Checkpoints | Dirty-selected MiB | Reconstructable by content | Guest-free, private bytes | **Must store** |
|---|---:|---:|---:|---:|---:|
| Roy, three replays | 15 | 1,277.2 | 54.1% | 26.1% | **251.8 MiB (19.7%)** |
| PDF Digest, timing-faithful replay | 12 | 2,776.7 | 70.6% | 20.2% | **255.0 MiB (9.2%)** |
| Coq, sequential re-execution | 24 | 10,619.8 | 66.1% | 26.3% | **804.8 MiB (7.6%)** |

Locators: `must_store_mib` and `must_store_pct` in the `all` row of [free-totals.csv](../../plan/result/5_thinker/payload-classification/free-totals.csv), [pdf-a-free-totals.csv](../../plan/result/5_thinker/payload-classification/pdf-a-free-totals.csv) and [coq-seq-free-totals.csv](../../plan/result/5_thinker/payload-classification/coq-seq-free-totals.csv). Method and validation are in the [payload classification README](../../plan/result/5_thinker/payload-classification/README.md).

"Reconstructable by content" means zero, equal to the parent or an ancestor at the same offset, a duplicate of another stored page, or equal to a block of the pinned disk image. The free set was derived offline from the guest's page descriptors in each RAM dump and matched the allocator's own counters at all 63 cuts.

**Dropping the free pages is safe on this kernel.** A hook overwrote every guest-free page with a pattern at every checkpoint and after every restore. Across 7 replays and 79 poison points, all tool replies, exit codes and final outputs matched the unpoisoned runs, and the guest logged no kernel error. No anonymous page and no up-to-date page-cache page ever held the pattern. See the `kmsg_error_lines` and `user_visible_pattern_pages` columns of [poison-arms.csv](../../plan/result/5_thinker/payload-classification/poison-arms.csv). The one flagged page is a block-device metadata page that is not up to date.

Two further observations change what the system should target:

- **The mix is workload-dependent, so no single trick suffices.** Zero pages were 2.5% of Roy's selected bytes and 36% of Coq's. Image-equal pages were 30.8% of Roy's and 8.3% of Coq's. Per-checkpoint private share ranged from 12.6% to 91.2%.
- **After elision, the kernel's own page descriptors are the largest remaining class in PDF Digest.** They were 27,624 of its 65,275 must-store pages (42%), and 22% in Roy. See `vmemmap` in [pdf-a-free-private-by-state.csv](../../plan/result/5_thinker/payload-classification/pdf-a-free-private-by-state.csv). A page that is freed still dirties its descriptor.

## Why it matters

**Neither existing way of giving memory back gets both low memory and low latency, and both move the same wasted bytes.** A control on plain Firecracker (4 GiB guest, 15 s wait, three runs) compared staying resident, live reclaim through the cgroup, and snapshot-kill-restore:

| Treatment at a 15 s wait | Mean host MiB | GiB·s over the wait | Next-step delay, median | MiB written per boundary |
|---|---:|---:|---:|---:|
| Stay resident | 971 | 14.2 | — | 0 |
| Live reclaim, everything to SSD swap | 165 | 2.4 | +1.96 s | 528 |
| Live reclaim, targeted | 392 | 5.8 | +1.41 s | 90 |
| Live reclaim, zswap | 296 | 4.3 | +0.61 s | 0 |
| Snapshot, kill, restore (snapshot cache warm) | 1,781 | 26.1 | +0.48 s | 484 |
| Snapshot, kill, restore (cache dropped) | 1,055 | 15.5 | +1.37 s | 479 |

Source: [summary.md](../../plan/result/5_thinker/live-reclaim/summary.md), "Wait 15 s". Snapshot-kill-restore used *more* host memory than staying resident at every wait tested, because 1.0–1.3 GiB of snapshot files sat in the host page cache. With that cache dropped it broke even near 20 s (interpolated). Live reclaim was ahead from 5 s and kept background work alive (120 of 120 liveness probes, versus 0 for a killed VM). Its cost is the swap-in delay on the next tool.

This answers the independent challenger's strongest objection: that checkpoint-and-kill is a strawman and a live VMM with `memory.reclaim` is the real baseline. It is the real baseline, it wins on memory, and it still pays 0.6–2 s per boundary. The Study 3 boundaries make that expensive: the median gap between checkpoint start and the next request was 6.2 s on TB and 5.1 s on WildClawBench, and 112 of 301 TB gaps were shorter than their own checkpoint ([summary.csv](../../plan/result/5_thinker/boundary-economics/summary.csv)).

The swap path and the snapshot path share one defect. Both treat a dirty or anonymous host page as opaque, so both write and later read bytes that are free, zero, or already on disk.

## Research idea

**Manage guest memory by recovery source, decided at tool return.** At the boundary the host classifies each resident guest page by the cheapest way to get its bytes back, and each class gets its own action:

| Verb | What | When | How | Measured case |
|---|---|---|---|---|
| **Evict** | Guest-free pages, then pages equal to a pinned source | At tool return, VMM alive | Discard with no write; record the source | 31–68% of selected bytes were guest-free; 54–71% content-reconstructable (the two overlap) |
| **Keep** | The must-store set, if the wait is short | Gaps under about 10 s | Leave resident | Mean must-store was 17–34 MiB per checkpoint; the median Study 3 TB differential was 151 MiB |
| **Store** | The must-store set only | Long gaps, or a durability deadline | One sequential write | 7.6–19.7% of the stock differential |
| **Prefetch** | The must-store set, in one batch | At request arrival, or earlier under no pressure | One sequential read, then demand for the rest | Stock packs: 92% recall at 6.6% (TB) and 15.1% (WC) precision |
| **Deduplicate** | Zero, parent-equal, duplicate, image-equal | During classification | Hash dirty-selected pages only | 0.05 CPU-s per GiB for XXH3; stock publish took 0.6–10.2 s |
| **Share** | Clean ancestor pages across siblings | Always | One host page-cache object per immutable layer | 194.34 MiB duplicated across four VMs |
| **Signal** | Tool return, open handles, guest free lists | At tool return | Harness plus a host read of guest page descriptors | Free set derived from the host in 0.4–0.6 s, no guest agent |
| **Decide** | Stay, shrink live, or suspend | At tool return | Host pressure, eligibility, previous must-store size | Next.js: 49 of 54 groups had open handles |

The prediction that can lose: a sandbox that discards the first two classes and batch-reads the third reaches the memory of full live reclaim (about 165 MiB) at a next-step delay below zswap's 0.61 s. If the delay is dominated by something other than bytes read, such as fault count or restore setup, the idea fails.

### Answers to the session's questions

| Question | Answer | Evidence | Smallest missing measurement |
|---|---|---|---|
| What should the provider optimize? | Sessions per host at a fixed request-to-first-reply tail, with background work kept alive. | Snapshot-kill-restore lowers VMM memory and raises host memory. | Competitor throughput under real pressure. The pressure pass on pc742 did not discriminate. |
| How often do workloads checkpoint? | It varies by workload, but frequency is a poor cost proxy. Gaps of 10 s or more hold 85% (TB) and 64% (WC) of gap time. | [summary.csv](../../plan/result/5_thinker/boundary-economics/summary.csv) | None; use gap time, not counts. |
| Is a dirty page truly dirty? | Mostly not: 35.2% of 11.6 GiB selected was private, and 7.6–19.7% must be stored. | Lead table | One timing-faithful Coq run; the current one re-executes sequentially. |
| Are tools similar across steps? | Addresses repeat, tool labels do not predict. About 74% of addresses re-touched by consecutive tools were already in the dirty inventory (my calculation on the Study 3 traces, not saved as a table). Recency matched a tool-label predictor. | [locality-summary.csv](../../tmp/figs/3_opportunity/research-questions/locality-summary.csv) | Whether must-store pages are the ones re-touched. |
| What does a snapshot cost? | Median 3.8 s capture, 151 MiB written and 297 MiB of planned prefetch for a next tool observed touching 19.5 MiB (TB). | [summary.csv](../../plan/result/5_thinker/boundary-economics/summary.csv) | Physical device I/O; planned prefetch counts logical reads. |
| Can the footprint shrink during a tool? | Yes, and the guest's own reclaim scanner works against it. DAMON_RECLAIM made 48 MiB of page descriptors resident in an idle 4 GiB guest within 2 s and reclaimed 0 bytes in 120 s. | [vmemmap README](../../plan/result/5_thinker/vmemmap-residency/README.md), "Which scanner?" | The same matrix under stock AgentENV with a real tool. |
| Is snapshot plus suspend right for the LLM step? | Only for long, handle-free gaps. For the median gap, live shrink is the baseline to beat. | Control table | Rerun on the paper hardware (in progress on amd182). |
| Is a zero-page mask worth it? | Workload-dependent: 2.5% for Roy, 36% for Coq. It is one case of the classifier. Stock also restores stale non-zero bytes for 930 MiB of pages that are zero in the source, all guest-free. | `free-missed.csv` family | None. |
| Read-only kernel on huge pages with 4K CoW? | No. No aligned 2 MiB extent was fully shareable, and the duplicates are not CoW copies. | [CoW README](../../plan/result/3_opportunity/cow-colocated/README.md) | — |
| Pack base pages into a pinned shared region? | Not needed. The duplicate frames are clean, file-backed and mapped once each, because every snapshot gets its own block device over the same ancestor layer. A page cache keyed by layer removes them without touching the guest. | Same | Hash the candidate frames; equality is inferred from dirty masks. |
| Which signals decide? | Tool return, open handles, host pressure, and the previous boundary's must-store size. | Next.js and Freight eligibility | Held-out comparison against a fixed per-workload rate. |
| Guest eBPF or harness? | Harness plus host-side reads suffice so far. In-guest observers have a cost: reading `/proc/kpageflags` made all 64 MiB of page descriptors resident. | [vmemmap README](../../plan/result/5_thinker/vmemmap-residency/README.md) | One boundary with an untracked background writer. |

## Decisive next check

**Build the eliding path on one boundary and race it against live reclaim.** Fork one PDF Digest state before a tool return. Run four arms from it with identical request timing: stay resident, targeted live reclaim, stock checkpoint/restore, and the new path. The new path derives the free set from the paused VM, discards free and content-reconstructable pages with `MADV_DONTNEED`, writes the must-store pages to one extent, and on the next request reads that extent back in one batch.

Measure host memory over the wait including page cache, bytes written and read at the device, request-to-first-reply, and output equality. Then repeat at waits of 5, 15 and 60 s.

- If the new path matches full reclaim's memory at under 0.6 s of added delay, the classifier is the contribution and the selector is secondary.
- If delay stays above 1 s with under 40 MiB read, the bottleneck is fault handling, and the work moves to batched mapping.
- If targeted live reclaim already matches it, the paper's claim reduces to the measurement study.

## What delegated work and the challenge changed

- **A wrong hypothesis was corrected.** I expected the 194 MiB of avoidable copies to be pages rewritten with the same value. They were never written. This moved the sharing design from guest CoW to the host page cache.
- **An early zero-mask estimate of 2.5% was Roy-only.** Coq showed 36%.
- **The challenger (an independent Claude Opus run)** forced the live-reclaim control and warned that the thesis may restate Difference Engine, KSM, Medes, FaaSnap, REAP and TMO. No formal prior-work review has been done, so novelty is unestablished. Its other framings (transcript replay as checkpoint, statistical overcommit) remain untested. [Prompt](../../plan/result/5_thinker/challenger-prompt.md) · [Reply](../../plan/result/5_thinker/challenger-reply.md)

## Limits

- Three workloads, one guest kernel configuration. With `init_on_free=1`, `page_poison=1` or KASAN tags, dropping free pages would be incorrect and they would need to be refilled with the expected value instead.
- The poison test catches lasting changes; a transient read of a free page would not show.
- The live-reclaim and descriptor-residency controls ran on plain Firecracker, not stock AgentENV, on one synthetic five-step workload with three runs per cell.
- PDF Digest ran at 2 vCPU / 4 GiB; Study 3 used 1 vCPU / 2 GiB. Its replay reproduced 19 of 22 first statuses, the same three divergences as Study 3.
- The DAMON attribution is by elimination across boot configurations, not by tracing the scanner.
- Classification currently adds seconds of pause in the prototype hooks (3.2–10.4 s per poison point). An online version has not been built or timed.
- An early script on pc799 emptied that node's `/dev`; device nodes were rebuilt and a reboot restores it fully.

Code: [proj/thinker/](../../proj/thinker/). Data: [plan/result/5_thinker/](../../plan/result/5_thinker/).
