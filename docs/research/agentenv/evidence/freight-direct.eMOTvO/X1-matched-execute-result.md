# X1 matched execute: one native release, pair unscored

Execute completed 15 requests, 15 dispatches, 15 replies and 61 wait start/end pairs. The final wait ended at rollout line 153, with a requested duration of 12 ms. Both oracles passed in both arms: the `/workspace/dispatch` hash `c9b3af97…` and the independent final script result hash `b043a495…`. Neither arm reported a tool or lifecycle cancellation or timeout. No trace export or verifier timeout was recorded.

The source VM was `01a2310b-f29c-70d2-a1df-be1ee4b210a1`. The private catalog grew from one seed record to eight records. Seven publications and one no-publication release ran.

## Verdicts and continuation

The trace verdicts matched shadow for all 15 sequences:

| Sequences | Trace verdict |
| --- | --- |
| 1, 6, 7, 15 | Candidate |
| 2–5 | Carried live effects |
| 9, 10 | Concrete effects |
| 11, 13, 14 | Unqualified: host classifier reported unavailable syscall results |
| 8, 12 | No trace decision; tool progress |

All 13 exports matched the verifier receipt and reported drain. Guest trace files stayed in place. The normal-reply `residue_removed` flag does not establish file removal.

Sequence 1 passed trace classification but its deadline elapsed before a transition. Sequence 6 was released. Sequence 7 reached the skip action, but the transition recheck ran past the deadline and deferred it. Sequence 15 kept the final publication for the oracles.

The wait requests, tool requests and recorded passive progress event identities matched between arms. The runtime-derived wait targets differed. All 15 exit statuses matched, including the first running reply at sequence 8. Exact stream digests matched for 11 of 15 replies. The first difference was stderr at sequence 11. Stderr also differed at sequences 13 and 14; stdout differed at sequence 15. The data do not establish the cause. The pair is unscored because exact reply parity failed. Do not infer equivalent work or a performance gain.

## Sequence 6: release and same-arm restore

- The verified trace joined to the tool reply, source VM and generation. Tracer identity was guest PID `211`, start ticks `7484`. Root identity was guest PID `218`, start ticks `7488`. The receipt matched the export size and hash, the normal exit status and the drain record. The separate pre-release guest census found one process and one thread in each role, with zero inflight TCP connections. This census provides an independent idle check. It does not contain a separate tracer PID exit record.
- The source was VM `01a2310c-e6c8-7df0-b249-c636516239e0`, generation 2, VMM PID `821040`, start ticks `21583783`. The transition recheck passed at `215905976684429` ns, before deadline `215975069581855` ns.
- The release took 145.228 ms. The provider helper recorded the VMM exit at `215906118068853` ns and completed at `215906122088206` ns. The pinned helper emits completion only after a pidfd exit and GET 404. Independent host cuts confirmed that the bound VMM was absent after exit and again before restore. The direct mode does not emit a second HTTP witness event.
- The catalog had the same two IDs and hashes at the transition check and at release completion: seed record `b8887abe…` and child record `9cc5b0aa…`. The release step had no publication or pack event. The restore guard rechecked the catalog before issuing the restore. The skip receipt reported zero new snapshot bytes; this value is not a storage device write measurement.
- The last same-arm publication was from step 8: snapshot `01a2310c-ce72-7251-bc7c-15fe79c7931f`. A fresh VM `01a2310e-0d1d-72c2-b16a-567b41c01b9f` restored that snapshot in 324.637 ms. It had generation 3 and VMM PID `821041`. It became ready at `215975948491499` ns, before the next tool dispatch at `215978012495318` ns. The restore audit joined the fresh VM to step 8 and the step 9 release. Sequence 7 returned the same exit and stream digests in both arms.

## Measurements

| Measurement | Shadow | Execute |
| --- | ---: | ---: |
| Replay duration (s) | 767.970 | 765.700 |
| Pilot duration, including retention (s) | 831.265 | 829.099 |
| Request to reply, range (ms) | 986.456–11,581.622 | 858.977–11,571.104 |
| Dispatch to reply, range (ms) | 118.009–10,163.602 | 76.216–10,164.676 |
| Trace export, verification and classification, range (ms) | 272.686–2,484.644 | 265.107–2,440.829 |
| Exported trace bytes | 12,564,297 | 12,563,951 |
| Differential snapshot bytes | 1,307,120,520 | 1,208,553,239 |
| Differential layer bytes | 1,306,783,744 | 1,208,258,560 |
| Startup prefetch bytes read | 1,336,045,568 | 1,369,980,928 |
| Guest `MemAvailable`, 53 checked points per arm (KiB) | 3,730,032–3,821,960 | 3,742,188–3,823,852 |
| VMM PSS, live samples (bytes) | 117,961,728–366,416,896 (209) | 103,433,216–349,123,584 (204) |
| Snapshot file residency, complete samples (bytes) | 2,972,999,680–4,195,946,496 (760) | 2,996,699,136–4,204,802,048 (760) |
| Operator cgroup charge, phase cuts (bytes) | 94,511,104–120,881,152 (59) | 96,296,960–121,524,224 (57) |

The charge samples did not include either frozen server PID. The service-only charge, device write bytes and request-to-first-output latency are unavailable. The observed ranges do not establish an effect from the release.

## Cleanup

The pilot verified ownership, deleted the inspection VM `01a23118-1261-71e3-934c-310af201f5ca`, and reported an empty roster. The approved wrapper independently returned GET 404 for that VM. Teardown `--check` passed. The verified server, registry, ublk daemon and launcher exited at `10:14:23.042334289Z`. The eight stock PIDs and their start ticks matched the start record. Raw receipts remain in both worker spools. No code, pins or runtime policy changed.
