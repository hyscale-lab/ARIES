# X1 repeat shadow: native Freight Dispatch

Shadow completed the full pinned Freight Dispatch recording: 15 requests, 15 dispatches, 15 replies and 61 wait start/end pairs. The final wait was 12 ms at rollout line 153. Both oracles passed. Call 6 passed the [execute gate](#2-verdicts-and-execute-gate). [Cleanup](#4-cleanup) passed before the execute scope started.

## 1. Launch and pins

The worker reported `x86_64`. Preflight found no live F1 or X1 scope and no extra Firecracker process. The eight stock task identities matched the first pair. The approved launcher passed `--check`, copied and verified 23 seed files, and reported no change to the stock process set. The private registry data bind was read-only.

The local and worker manifests matched `e25fd422ec80ba9952ef88e0c446f99b73fa5d722466f2a24dafa7d2645ae9da`. All manifest entries passed on both hosts. Runner `a1415717…`, verifier `c7c7eb06…`, launcher `d645d682…`, teardown `92ce1076…`, CLI wrapper `e9e013d7…` and seed manifest `7d725507…` matched. The local prototype HEAD was `9fbc1a0`.

The launcher reported serving at `2026-12-01T10:30:07.268686890Z`, with server PID `824676` and start ticks `21762957`. The operator used the approved `nsenter` form and the unchanged pilot in `direct-shadow` mode.

**Sources:** `PLAN.md`; `X1-matched-native-start.md`; `X1-matched-shadow-launch.md`; worker spool `$HOME/f1-native-8a067e8d811f42e0a130fbccc3dbeea43ee6216c6a014a1c6877aff7cf401e1c`.

## 2. Verdicts and execute gate

The verdicts match the first shadow arm. Calls 1, 6, 7 and 15 were candidates. Calls 2–5 had carried live effects. Calls 9 and 10 had concrete effects. Calls 11, 13 and 14 had unqualified syscall observations. Calls 8 and 12 stayed live for tool progress and had no trace decision.

All 13 exports matched the verifier receipts and reported drain. Trace files stayed in the guest. The reply-derived `residue_removed` flag does not show file removal or independently identify tracer exit. No tool or lifecycle cancellation or timeout was reported. No trace export or verifier timeout was recorded.

Call 6 returned status 0. Its 190,043-byte export matched the verifier hash. The verifier bound tracer PID `210`, start ticks `7475`, and root PID `217`, start ticks `7478`, to the same call. The transition bound source VM `01a23128-c7ce-7162-93dc-0e93794233e7`, generation 2, and VMM PID `825493`, start ticks `21766460`. The separate census found one process and one thread in each role, and zero inflight TCP connections. The census does not contain a separate tracer-exit record. The transition check passed at `217732874854252` ns, before deadline `217802004952015` ns. The current snapshot was the same arm's publication `01a23128-af41-7450-917e-e780dca21a61`. Shadow published normally. The execute arm uses its own live measurements.

Call 1 missed its next-request deadline. Call 7 reached the candidate path, but the transition recheck ran after its deadline. Call 15 kept the final oracle publication. Eight publications grew the catalog from one to nine records. Shadow did not release a VM without publication.

**Sources:** Worker spool `kit/prepared/result.json`, `kit/prepared/out/events.jsonl`, `lifecycle.jsonl` and `freight-direct-*.json`; `X1-matched-shadow-result.md:3–18`.

## 3. Measurements

- Replay: 766.640 s. Pilot with retention: 829.931 s. First shadow: 767.970 s and 831.265 s.
- Request to reply: 904.426–11,620.340 ms. Dispatch to reply: 87.318–10,181.973 ms. First-output latency is unavailable.
- Trace export, verification and classification: 321.661–2,406.591 ms across 13 decisions. Exported trace bytes: 12,562,616.
- Differential snapshot bytes: 1,297,335,176. Differential layer bytes: 1,296,998,400. Startup prefetch bytes read: 1,394,892,800. Physical device write bytes are unavailable.
- Guest `MemAvailable`: 3,747,824–3,823,152 KiB over 53 checked points. Live VMM PSS: 102,163,456–365,151,232 bytes over 210 samples.
- Snapshot file residency: 2,996,699,136–4,294,164,480 bytes over 759 complete samples. Six samples were partial.
- Operator cgroup charge: 95,285,248–123,383,808 bytes over 58 cuts. No cut included the server PID. Host service charge is unavailable.

Against the original recording, eight replies differed, five matched after ignoring trailing newlines, and two source replies were truncated. Exact repeat-arm parity requires the execute result. Both final digests match the first shadow arm.

**Sources:** Worker spool `kit/prepared/result.json`, `kit/prepared/out/{events,lifecycle,host,host-cuts}.jsonl`, `memory-*.json` and `checked-point-*.json`; `X1-matched-shadow-result.md:20–31`.

## 4. Cleanup

The pilot verified ownership, deleted inspection VM `01a23133-f5b1-7290-b3e1-b6f7e6f7be03`, and reported an empty roster. The approved wrapper independently verified GET 404 and the empty roster. Teardown `--check` passed. The launcher, server, registry and ublk daemon exited at `2026-12-01T10:44:43.123872685Z`. Teardown verified the eight stock task identities. The worker spool retains the raw receipts.

**Sources:** Worker spool `kit/prepared/result.json`, `raw/final-404/stdout`, `raw/final-roster/stdout` and `scope-teardown.log`.
