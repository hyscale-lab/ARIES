# X1 repeat execute: native Freight Dispatch

Both arms completed all 15 requests, dispatches and replies, and all 61 waits. The final wait was 12 ms at rollout line 153. Both final oracles passed in both arms. Execute [released one VM without publication and restored its own last published snapshot](#2-release-and-restore). The pair is [unscored](#3-reply-parity-and-first-pair-comparison): four replies differed, as in the first pair. Both scopes [closed cleanly](#5-cleanup).

## 1. Launch, completion and verdicts

The manifest, runner, verifier, launcher, teardown, CLI wrapper and seed manifest matched shadow. The worker had no prepared directory in the new spool before dispatch. The launcher passed `--check`, copied and verified the 23 seed files into the independent store, and confirmed the stock identity set. The private registry mount was read-only.

The launcher reported serving at `2026-12-01T10:47:33.801936589Z`, with server PID `829376` and start ticks `21867900`. The operator used the approved `nsenter` form and the unchanged pilot in `direct-execute` mode.

The source VM was `01a23137-c116-7810-8387-9bb879e10345`. Seven publications grew the catalog from one to eight records. Eight restores passed audit, including final inspection. The `/workspace/dispatch` hash was `c9b3af97…`. The independent script result hash was `b043a495…`. No tool or lifecycle cancellation or timeout was reported. No trace export or verifier timeout was recorded.

The verdicts match shadow and the first pair. Calls 1, 6, 7 and 15 were candidates. Calls 2–5 had carried live effects. Calls 9 and 10 had concrete effects. Calls 11, 13 and 14 had unqualified syscall observations. Calls 8 and 12 stayed live for tool progress and had no trace decision. Call 1 had no own publication and the checkpoint transition missed its deadline. Call 7 reached the skip path but its transition recheck ran after the deadline. Call 15 kept the final oracle publication.

**Sources:** Shadow receipt and worker spool `$HOME/f1-native-052d40f2f7b9d54a4ee5b565e5a7586c79586b76efb761be62e96c582a6ead96`.

## 2. Release and restore

- Call 6 returned status 0. Its call ID, nonce, VM, generation and VMM identity matched the bound receipt. The 189,588-byte export matched the verifier hash. The verifier reported drain and identified tracer PID `211`, start ticks `7521`, and root PID `218`, start ticks `7526`. All 13 exports matched the verifier receipts and reported drain. The separate pre-release census found one process and one thread in each role, and zero inflight TCP connections. It did not supply an independent tracer-specific exit record. The reply-derived `residue_removed` flag does not show file removal. The guest trace files stayed in place.
- The source was VM `01a23138-b84c-7d12-a21d-be15805f72e8`, generation 2, VMM PID `830233`, start ticks `21870873`. The transition recheck passed at `218777564355909` ns, before deadline `218846761525728` ns.
- Release took 217.060 ms. The helper recorded successful DELETE, pidfd exit at `218777777496274` ns and skip completion at `218777781634377` ns. The pinned helper requires GET 404 before it emits completion. Independent host checks confirmed the bound VMM was absent after exit and again before restore. The direct mode does not emit a second HTTP witness event before restore. The approved wrapper independently verified GET 404 after replay.
- The catalog had the same two IDs and hashes at the transition check, at skip start and at skip completion: seed `b8887abe…` and child `03531b6a…`. The restore guard rechecked the catalog before restore. No publication or pack event occurred at step 9. The skip receipt reported zero new snapshot bytes. This is not a physical device write measurement.
- The last same-arm publication was step 8 snapshot `01a23138-9f8a-7c93-b51b-e333e743795c`. A fresh VM `01a23139-dea7-7703-87c2-59e1c7bf33e0` restored that snapshot in 290.402 ms. The fresh VM had generation 3 and VMM PID `830235`. It was ready at `218847604959437` ns, before the next dispatch at `218849677363339` ns. The audit joined the restore to publication step 8 and release step 9. Call 7 matched shadow in status and both output stream digests.

**Sources:** Execute spool `kit/prepared/out/{events,lifecycle,host-cuts}.jsonl`, `freight-direct-*.json` and `raw/release-404-*/stdout`; pinned kit `checkpoint.py:426–472,525–573,682–724`, `host_cut.py:26–42`, and `live_boundary.py:470–525`.

## 3. Reply parity and first-pair comparison

Tool requests, wait requests and recorded passive progress identities matched across the repeat arms. The runtime-derived wait targets were not used for this parity check. All 15 exit statuses matched. Exact output stream digests matched at 11 of 15 replies. The first difference was stderr at call 11. Stderr also differed at calls 13 and 14. Stdout differed at call 15. The first pair showed the same four stream differences. The evidence does not establish their cause.

Both pairs released only after call 6. The first pair measured 145.228 ms release and 324.637 ms restore. The repeat measured 217.060 ms and 290.402 ms. The repeat shadow and execute replay times were 766.640 s and 767.094 s. The first pair measured 767.970 s and 765.700 s. Neither pair establishes equivalent work or a performance gain.

**Sources:** Both repeat spools `kit/prepared/out/events.jsonl`; `X1-matched-execute-result.md:19–49`; repeat shadow receipt.

## 4. Measurements

| Measurement | Repeat shadow | Repeat execute |
|---|---:|---:|
| Replay with recorded waits (s) | 766.640 | 767.094 |
| Pilot including retention (s) | 829.931 | 830.440 |
| Request to reply, range (ms) | 904.426–11,620.340 | 948.032–11,461.904 |
| Dispatch to reply, range (ms) | 87.318–10,181.973 | 110.971–10,165.104 |
| Trace export, verification and classification, range (ms) | 321.661–2,406.591 | 295.244–2,470.127 |
| Exported trace bytes | 12,562,616 | 12,560,775 |
| Differential snapshot bytes | 1,297,335,176 | 1,267,285,783 |
| Differential layer bytes | 1,296,998,400 | 1,266,991,104 |
| Startup prefetch bytes read | 1,394,892,800 | 1,392,590,848 |
| Guest `MemAvailable`, 53 checked points per arm (KiB) | 3,747,824–3,823,152 | 3,736,484–3,820,396 |
| VMM PSS, live samples (bytes) | 102,163,456–365,151,232 (210) | 95,028,224–363,144,192 (207) |
| Snapshot file residency, complete samples (bytes) | 2,996,699,136–4,294,164,480 (759) | 2,996,699,136–4,242,132,992 (763) |
| Operator cgroup charge, phase cuts (bytes) | 95,285,248–123,383,808 (58) | 96,464,896–123,621,376 (58) |

Physical device write bytes and request-to-first-output latency are unavailable. No charge cut included its arm's server PID. Host service charge is unavailable.

**Sources:** Both repeat spools `kit/prepared/result.json`, `kit/prepared/out/{events,lifecycle,host,host-cuts}.jsonl`, `memory-*.json` and `checked-point-*.json`.

## 5. Cleanup

The pilot verified ownership, deleted inspection VM `01a23143-e625-7971-8c67-651cb5995046`, and reported an empty roster. The approved wrapper independently verified GET 404 and the empty roster. Teardown `--check` passed. The launcher, server, registry and ublk daemon exited at `2026-12-01T11:02:47.547597948Z`. The final process check matched all eight stock PIDs and start ticks. No extra server, registry, ublk daemon or Firecracker process remained. Both worker spools retain raw receipts.

**Sources:** Execute spool `kit/prepared/result.json`, `raw/final-404/stdout`, `raw/final-roster/stdout` and `scope-teardown.log`; final process check; repeat shadow receipt.
