# X1 matched shadow: native result

The pinned shadow arm completed 15 requests, 15 dispatches, 15 replies and 61 wait start/end pairs. The final wait ended at rollout line 153, with a requested duration of 12 ms. Both oracles passed. Replay took 767.970 s; the two-arm pilot's shadow run took 831.265 s including retention. No tool or lifecycle cancellation or timeout was reported. No trace export or verifier timeout was recorded.

The source VM was `01a230fb-a1ec-77a1-922b-5cb5b43fc9e5`. Eight publications grew the private catalog from 1 to 9 records. No skip occurred in shadow. The core checkout stayed untouched.

## Verdicts

- Sequences 1, 6, 7 and 15 were candidates.
- Sequences 2–5 had carried live effects. Sequences 9 and 10 had concrete effects.
- Sequences 11, 13 and 14 had unqualified observations despite verifier exit 0. The host classifier reported unavailable syscall results for each.
- Sequences 8 and 12 stayed live for tool progress and had no trace decision.

All 13 trace decisions had verifier exit 0, verifier-matched export and reported drain. The trace receipts recorded that guest files remained. Reply-derived residue flags do not prove removal.

Sequence 6 reached `optimistic_candidate` with a same-arm publication. Its transition recheck ran at `214837933656016` ns, before its deadline `214907041208362` ns. The scope then took the normal shadow publication path. This is a possible nomination for the matched execute experiment. Sequence 7 reached the candidate branch but the transition was deferred. Sequence 1 had no own publication. Sequence 15 was the final oracle boundary. The execute arm must use its own live measurements.

The independent sequence 6 census found one process and one thread in each role, with zero inflight TCP connections. The census does not identify a tracer PID.

## Measurements

- Dispatch to reply: 118.009 ms minimum, 10,163.602 ms maximum. This includes any wait for a normal tool reply and is not tracer-only time.
- Request to reply: 986.456 ms minimum, 11,581.622 ms maximum.
- Trace export, verification and classification combined: 272.686 to 2,484.644 ms per decision. The 13 exported traces totalled 12,564,297 bytes.
- Snapshot I/O: 1,307,120,520 differential snapshot bytes and 1,306,783,744 differential layer bytes. Startup prefetch reported 1,336,045,568 bytes read. These counters do not establish device write bytes.
- Guest memory: 53 samples, all with checked points. Guest `MemAvailable` ranged from 3,730,032 to 3,821,960 KiB.
- VMM PSS: 209 live samples, 117,961,728 to 366,416,896 bytes.
- Snapshot file residency: 760 complete host samples, 2,972,999,680 to 4,195,946,496 cached bytes.
- Host charge: 59 operator cgroup cuts, 94,511,104 to 120,881,152 bytes. None included the frozen server PID. The service-only charge is unavailable.

The runner's comparison with the original recording found eight differences, five matches after ignoring trailing newlines, and two truncated source replies. This comparison does not establish exact parity between the matched arms.

## Cleanup

The pilot verified ownership, deleted the inspection VM `01a23107-ca11-73e0-b7ac-8bc655e5fc12`, and reported an empty roster. The approved wrapper independently returned GET 404 for that VM. Teardown `--check` passed. The verified server, registry, ublk daemon and launcher exited at `09:56:36.468233897Z`. The eight stock PIDs and start ticks were unchanged. Raw receipts remain in the shadow worker spool.
