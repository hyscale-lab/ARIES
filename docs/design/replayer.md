# Sandbox-call replay design

## 1. Overview

Sandbox-call replay repeats recorded sandbox calls from one occurrence or a complete run without starting an agent harness or calling an agent model. A live run with `--record-for-replay` produces a [replay trace](#2-scope-and-language) through the existing gRPC tool bridge. The [capture contract](#4-capture-contract) records response checks and session timing in the [current audit](#3-current-evidence-and-gaps). A [trace sanity check](#5-replayer-components) validates the complete source before sandbox creation. The [scheduler and caller](#5-replayer-components) then send its requests through a new bridge session. The [Runner lifecycle](#6-lifecycle-and-results) still prepares the sandbox and confirms caller stop and bridge revocation. [Checks and limits](#7-checks-and-limits) define what a result means. The [first replay version reuses the source evaluation](#8-reused-evaluation-in-the-first-version); [profile integration](#9-profile-integration) selects one source occurrence or every recorded occurrence in a run. [Open questions and deferred features](#10-open-questions-and-deferred-features) remain separate from the implemented first version.

**Recording run: harness and model active.**

```mermaid
flowchart LR
    R[Runner] -. controls .-> H[Agent harness]
    R -. controls .-> B[gRPC bridge]
    R -. controls .-> S[Tool sandbox]
    R -. evaluates .-> E[Benchmark verifier]
    M[Model] ==>|responses| H
    H ==>|sandbox calls| B
    B ==>|sandbox I/O| S
    S ==>|task state| E
    B ==>|audit| L[Saved trace]
```

**Replay run: the saved trace replaces the harness and model.**

```mermaid
flowchart LR
    R[Runner] -. controls .-> H[Replay caller]
    R -. controls .-> B[gRPC bridge]
    R -. controls .-> S[Tool sandbox]
    R -. reuses source result .-> E[Recorded evaluation]
    T[Earlier saved trace] ==>|requests and checks| H
    H ==>|sandbox calls| B
    B ==>|sandbox I/O| S
    B ==>|audit| L[New call log]
```

Both runs use the same sandbox and isolation order. The replay caller replaces the harness and its model input. `Runner` implements a replay path without an agent harness (`pkg/runner/runner.go:97-120,369-514`). The [replay caller](#5-replayer-components) includes the parser, scheduler, and gRPC caller. The [first-version evaluation rule](#8-reused-evaluation-in-the-first-version) carries the source result without a verifier rerun.

The first version uses the gRPC transport. The trace parser and timing logic do not depend on a Hermes tool or a model response. The caller maps requests to gRPC. SSH replay is [deferred](#10-open-questions-and-deferred-features).

## 2. Scope and language

A **sandbox call** is one bridge operation. One model-level **tool call** can cause several sandbox calls. This design replays sandbox calls. It does not replay model decisions or task arrivals ([bridge terms](bridge.md#terms), `docs/design/bridge.md:23-32`; `pkg/config/arrivals.go:19-34`).

| Term | Meaning | Avoid |
| --- | --- | --- |
| **Logical task** | A benchmark case selected by its catalog ID, before a run assigns an execution ID. | Task occurrence |
| **Task occurrence** | One execution of a logical task, with its own run-local ID, sandbox, and call log. | Logical task |
| **Sandbox-call replay** | A task execution that repeats recorded sandbox calls without an agent harness or agent model. | Task-arrival replay |
| **Replay trace** | The recorded requests, expected responses, and timing of sandbox calls from one task occurrence. | Arrival trace |
| **Replay-ready trace** | A finalized trace with complete request inputs and timing, plus historical response evidence if comparison is enabled. | Complete log |
| **Replay mismatch** | A strict difference in a sandbox-call response, such as response length, gRPC status, `Exec` exit code, or successful `WriteFile` byte count. | Response hash drift |
| **Response hash drift** | A changed response SHA-256 with no strict difference. It is diagnostic and nonfatal by default. | Response match |
| **Reused evaluation** | The source occurrence's recorded evaluation result, carried into replay without a verifier rerun. | New sandbox grade |

A logical task differs from its per-run task occurrence (`internal/app/execution.go:32-43,84-112`).

One replay trace belongs to one task occurrence. Replay selects the same benchmark and logical task, compares the recorded image reference and pinned benchmark revisions with the new run, and runs the benchmark's normal sandbox preparation. It does not prove that the prepared sandboxes have identical state. The image reference is a tag, which can name different bytes later (`internal/app/execution.go:32-43,84-112`; `internal/app/run.go:426-490`; `pkg/runner/runner.go:430-458`; `pkg/containerimage/image.go:20-38`). Replay may change the sandbox runtime from Docker to Kubernetes.

Native replay uses the earliest recorded `started_at` as its source origin.
It preserves call-start offsets and the final post-call wait, not the delay
before the earliest call. [Harbor ATIF](#94-harbor-conversion-and-replay)
uses step targets and an agent phase end. Both keep the
[replay clock rules](#5-replayer-components) and require the sandbox, bridge,
and caller to be ready before the first call. Replay does not reproduce model
or harness work. It reuses the source evaluation instead of running a verifier
on the new sandbox (`pkg/runner/interfaces.go`; `pkg/runner/runner.go`).

Toolathlon is [deferred](#10-open-questions-and-deferred-features). Its setup requires an MCP-capable harness and prepares task-specific gateway services; the gRPC sandbox-call trace does not cover those MCP interactions (`internal/app/wiring/benchmark/toolathlon.go:21-36`; `pkg/benchmark/toolathlon/sandbox.go:66-175`).

With the default policy, a strict gRPC result difference is a **replay mismatch**. Stop new calls on the first strict mismatch. Report a caller execution failure. A changed response SHA-256 alone is diagnostic and does not stop scheduling. For native replay, keep canonical response byte count and gRPC status strict for all calls, and check `Exec` exit code and successful `WriteFile` byte count explicitly. Do not change the expected response to make the trace pass. Calls already in flight must finish or be stopped before bridge revocation. Confirm caller stop and bridge revocation before treating replay as complete (`pkg/bridge/grpc/caller.go`; `pkg/runner/runner.go`). The [reused evaluation](#8-reused-evaluation-in-the-first-version) cannot turn a strict replay mismatch into success. Audit IDs and clocks are not response data. A hash difference can occur with or without a strict mismatch.

## 3. Current evidence and gaps

The bridge writes one JSONL line per sandbox call after that call finishes. The line has `started_at`, rounded `duration_ms`, completion-time `timestamp`, and a sequence assigned when the writer enqueues it. Thus file order is not start order. `started_at` is an `RFC3339Nano` bridge-clock timestamp. With recording enabled, a separate confirmed-harness-completion marker is stored in `bridge/runtime.json` after Runner confirms harness stop (`pkg/bridge/internal/bridgekit/audit.go:27-59,130-165`; `pkg/runner/runner.go:316-334`; `pkg/bridge/session.go:109-130`).

The writer assigns sequence and timestamp when it enqueues the record, not when the call starts (`pkg/bridge/internal/bridgekit/audit.go:130-143`). Sort by `started_at` for the replay schedule. Do not add an ordering or per-call offset field until a real trace needs one. Accept equal `started_at` values without an order guarantee. Calls with equal starts can launch in any order and overlap. Never use `sequence`, file order, or completion order to choose their start times. `FormatTime` discards Go's monotonic clock value, so wall-clock changes can distort offsets even when the start order is clear (`pkg/bridge/internal/bridgekit/audit.go:57-60`). The first version assumes a stable bridge wall clock. It cannot detect every clock jump between calls; strict timing across such jumps needs recorded monotonic offsets.

| gRPC call | Request input in recording audit | Response checks in recording audit |
| --- | --- | --- |
| `Exec` | Script, shell arguments, workdir, and printable UTF-8 stdin up to 16 MiB. | Canonical response digest and length, gRPC code, exit code, and bounded returned stdout/stderr when recording. Produced-byte counts can differ from returned bytes. (`pkg/bridge/grpc/bridge.go:397-447`; `pkg/bridge/grpc/audit.go:21-39,85-109`) |
| `Stat` | Path. | Canonical response digest and length include existence, type, size, and mode; gRPC code is explicit. (`pkg/bridge/grpc/files.go:205-224`; `pkg/bridge/grpc/audit.go:73-83`) |
| `ReadFile` | Path and optional `max_bytes`; zero or omission reads the whole file. | Canonical response digest and length include header and streamed content or failure status. (`pkg/bridge/grpc/files.go:227-269,420-449`; `pkg/bridge/grpc/audit.go:41-83`) |
| `ReadLines` | Path, positive first line and line count, and optional byte clamp. | Canonical response digest and length include summary and streamed content or failure status. (`pkg/bridge/grpc/files.go:272-332,420-449`; `pkg/bridge/grpc/audit.go:41-83`) |
| `WriteFile` | Path, consumed byte count, digest, and body when printable UTF-8 at most 16 MiB. A successful call consumed the declared size; a failed call can omit it. | Canonical response digest and length include `created` and written byte count or failure status; gRPC code is explicit. (`pkg/bridge/grpc/files.go:358-381,420-449`; `pkg/bridge/grpc/audit.go:73-83`) |

Successful `ReadLines` calls have positive window fields, so these fields distinguish them from `ReadFile`. Early refusals can lack distinguishing fields or original request data. The parser rejects the whole trace if any call has `status: "rejected"`; it does not need an RPC-method field for the first version (`pkg/bridge/grpc/files.go:59-82,227-235,272-281`; `pkg/bridge/grpc/replay.go:234-246`). An admitted call that fails after sandbox dispatch is not an early refusal.

Structured input capture omits binary or control-bearing stdin and file-write bodies from JSONL. The optional raw log can retain those bytes through 16 MiB, but it is off by default. A write larger than 16 MiB can succeed without retaining its body in either log. `Exec` refuses stdin above 16 MiB before execution (`pkg/bridge/grpc/audit.go:164-184`; `pkg/bridge/grpc/files.go:151-168,437-443`; `pkg/bridge/grpc/bridge.go:386-390`; `pkg/config/config.go:445-456`). The combined audit files also have a 256 MiB limit; an audit failure latches and stops later calls (`pkg/bridge/internal/bridgekit/audit.go:22-25,130-165,249-258`). Historical recordings from before the capture extension lack response fingerprints and the completion marker; they are not strict replay sources. Live runs with `--record-for-replay` capture these fields and can be replay-ready (`pkg/bridge/grpc/audit.go:21-39`; `pkg/bridge/session.go:283-320`).

## 4. Capture contract

Live gRPC runs with `--record-for-replay` extend the tool-call record while keeping its request fields and one-line-per-sandbox-call form (`pkg/bridge/grpc/audit.go:21-39`; `docs/design/bridge.md:185-200`). The response fields are:

| Field | Meaning |
| --- | --- |
| `response_sha256` | Digest of the complete **logical gRPC outcome**. It includes the method, deterministic response messages, final gRPC code, and error message. The private audit also retains bounded `Exec` output. |
| `response_bytes` | Byte length of the canonical outcome used for `response_sha256`, not the sandbox's total produced output. |
| `grpc_code` | Exact gRPC status code; an `Exec` nonzero exit with an OK RPC remains an OK RPC. |
| `replay_error` | A stable reason that required request data or bounded output is missing. Examples include omitted stdin, an omitted write body, or `response-debug-too-large`. |

The recorder and caller use one versioned, deterministic outcome encoding. It length-prefixes the method and each deterministic protobuf response message. Stream bodies use fixed chunks, not the target's read sizes. The final fields hold the RPC status and message. The digest covers the response assembled and sent by the bridge, not output cut by a cap. It cannot prove that the client received each byte (`pkg/bridge/grpc/audit.go:41-83`; `pkg/bridge/grpc/caller.go:122-220`; `pkg/bridge/grpc/files.go:375-381`).

Live audits retain printable request text in `tool-calls.jsonl`. The recorder marks omitted stdin and write content with `replay_error` (`pkg/bridge/grpc/bridge.go:423-447`; `pkg/bridge/grpc/files.go:420-449`). Before replay starts its task sandbox or sends any call, `LoadReplaySource` reads every record and validates the complete source. For native recordings, it rejects a refused or canceled call, a missing input, and each failed `WriteFile`. Checked replay also rejects missing response evidence. A native non-write call that fails after sandbox dispatch can remain replayable when its evidence meets these checks. If call 11 omits a `WriteFile` body, replay reports the trace as not replayable. It does not send calls 1–10 (`pkg/bridge/grpc/replay.go:44-193,234-320`). The private audit retains bounded `Exec` output text or lossless base64 when recording, without a separate debug flag. A single `Exec` record beyond the 128 MiB line bound keeps a bounded `replay_error` marker. After confirmed harness stop and bridge revocation, Runner fails that recording task and skips evaluation (`pkg/bridge/grpc/audit.go:85-109`; `pkg/runner/runner.go:316-353`; `pkg/replay/responses.go:19-70`). If the combined 256 MiB audit limit latches a failure, bridge revocation and collection are unconfirmed; Runner blocks evaluation and reports the actual cleanup result (`pkg/bridge/internal/bridgekit/audit.go:130-165,249-258`; `pkg/bridge/session.go:220-320`; `pkg/runner/runner.go:329-345`). Captured output and `aries.log` can contain task-supplied text. Keep both private, and never deliberately log known credentials. A private payload format for omitted inputs is [deferred](#10-open-questions-and-deferred-features).

When recording, the control plane records a confirmed harness-completion marker with the same bridge host clock as call `timestamp`. Runner sends `CompleteHarness` after positive harness stop and before bridge release; the control server stamps its receipt (`pkg/runner/runner.go:316-334`; `pkg/bridge/session.go:109-130`; `pkg/bridge/control/server.go:160-174`). Release alone would include unrelated cleanup delay. The signal can arrive after the actual stop, so it is not an exact harness-stop time. A missing marker prevents replay readiness but does not skip release. For recording runs, per-task `bridge/runtime.json` stores schema version, `run_id`, `harness_completed_at`, benchmark type, logical task ID, image reference, pinned revisions, and runtime IDs (`pkg/bridge/session.go:30-43,80-107,283-320`). It does not contain a prepared sandbox snapshot, image digest, or credentials.

With capture enabled, after bridge release and collection, `Session.Stop` stores `tool_calls_bytes` and `tool_calls_sha256` in `runtime.json`. `LoadReplaySource` checks both before parsing the source, so a complete-line truncation cannot look like a valid shorter call sequence (`pkg/bridge/session.go:254-320`; `pkg/bridge/grpc/replay.go:78-111`). A failed finalization or collection does not mark a source replay-ready. Audit output remains private (`pkg/bridge/session.go:283-320`; `pkg/bridge/grpc/replay.go:195-222`).

The loader requires recording metadata `run_id` to match the parent result, including when the call log is empty. Earlier nonempty sources without this field remain valid only if every call proves the parent run binding. Earlier empty sources without this binding are rejected before sandbox creation.

## 5. Replayer components

**Trace sanity check (parser).** Before task sandbox creation, preflight reads
the versioned trace and `bridge/runtime.json` for each selected occurrence.
It checks log length and SHA-256 before parsing calls. It rejects missing
inputs, `replay_error`, a missing completion marker, and incomplete audits.
Native sources cannot include refused or canceled calls. Strict mode rejects
missing comparison evidence. Both modes reject invalid comparison fields
when present. The loader matches the benchmark type, logical task ID, and
unique parent occurrence in `run-result.json`. It reports image and revision
differences separately from identity. Runner creates and prepares the sandbox
only after preflight succeeds (`pkg/bridge/grpc/replay.go`; `pkg/runner/runner.go`).

For a [native trace](#4-capture-contract), preflight computes call offsets from
the earliest `started_at`. It computes the final wait from the latest completion
`timestamp` to the completion marker. It rejects a negative final wait.
The file `sequence` uses completion order, not start order. Whole-run preflight
reports equal native starts across occurrences. Runner reports them within
an occurrence. Each warning in `aries.log` contains source identities,
sequences, timestamp, and offset, but no command, output, or credentials.
For Harbor, see the [ATIF schedule](#94-harbor-conversion-and-replay).

Before any task sandbox starts, whole-run preflight checks each JSON plan against the caller's 512 MiB bound. The size includes JSON escapes, base64-encoded request bodies, global offsets, and the longest serialized UTC replay origin. Recorded `Exec` workdirs must match an explicitly selected workdir. Runner also compares them with the resolved bridge endpoint workdir before starting the caller. Command arguments do not change.

**Scheduler.** A plan can supply `ReplayAt`, a shared replay wall-clock instant
encoded as a JSON timestamp with a time zone. Each caller maps it to its own
monotonic clock once when it accepts the plan. For a multi-occurrence selection,
the app supplies one UTC `ReplayAt` when the first caller with calls reaches
execution after readiness. Later callers reuse it. Readiness and plan transfer
do not move the shared origin. Empty plans neither start nor wait for that
clock. Single-occurrence selections leave `ReplayAt` absent and use the
caller-local clock. `Plan.StartedAt` is the source origin, not the replay clock.
It is not serialized. An explicit zero `ReplayAt` is not the same as an
omitted origin (`pkg/replay/plan.go`; `pkg/bridge/grpc/caller.go`).

The shared reference requires synchronized app and caller host clocks.
Source offset calculation and timing diagnostics also require aligned bridge
clocks. Host scheduling and network delivery can delay bridge admission.
Replay does not guarantee exact admission or execution times. Measured timing
drift is diagnostic, not a response check.

**Native schedule.** Each native call targets its recorded `StartOffset`
on the replay clock. Equal offsets have equal targets, but calls can overlap.
An overdue call starts as soon as possible without moving later targets.
After all native calls finish, replay waits the full recorded post-call
interval. A late reply can extend the session. That interval measures
bridge-recorded idle time, not exact harness idle time.
[Harbor ATIF](#94-harbor-conversion-and-replay) instead uses serial calls,
step targets, and an absolute phase-end target.

Each launched RPC receives its full call timeout. Managed callers bound
readiness and plan staging separately from execution. Execution budgets
include waits, RPC allowances, and bounded processing time. Reject negative
durations and overflows before staging or execution
(`pkg/replay/managed/caller.go`; `pkg/replay/managed/child.go`).
On a strict mismatch, stop new calls and join or cancel started calls.
Keep one private endpoint and caller per occurrence. Confirm caller stop
before bridge revocation. Replay does not use the task-arrival file format.

**Replay-only timing correlation.** The caller sends the source `sequence`
through `aries-replay-source-sequence` on each gRPC call. This metadata is
separate from `tool_call_id`. The bridge rejects malformed values before
dispatch and writes `replay_source_sequence` into the replay audit for all
five RPCs. Source and replay sequence values are local to an occurrence.
Native audit sequences follow completion order and cannot pair overlapping
calls (`pkg/bridge/grpc/caller.go`; `pkg/bridge/grpc/bridge.go`;
`pkg/bridge/grpc/files.go`).

After confirmed caller stop and bridge revocation, Runner pairs finalized
audit records by `replay_source_sequence` without reading response bodies.
For native replay with a shared clock, `ReadTiming` compares each observed
bridge start against `ReplayAt + StartOffset` and reports
`basis: "shared_replay_origin"`. This retains cross-occurrence displacement,
staging delay, late readiness, and UTC clock skew. Without a shared clock,
`basis: "occurrence_first_start"` uses the first bridge start. Reading the
caller's clock metadata never starts a clock. `task.replay.timing.calls`
stores the source sequence and signed `drift_ns`. Invalid correlation makes
timing `unavailable` without changing execution, response comparison, or
grade results. Empty traces have no per-call timing.
[Harbor ATIF](#94-harbor-conversion-and-replay) has no recorded per-call
starts for drift comparison.

**Replay-only response correlation.** When comparison is enabled, Runner reads finalized private replay audit evidence after positive caller stop and bridge revocation. For native replay it compares each `response_sha256` with the source call by `replay_source_sequence`. `task.replay.responses.calls` records source sequence, expected and actual hashes, and `matched` or `drifted` status (`pkg/runner/runner.go`; `pkg/replay/responses.go`). This summary is separate from timing, replay execution status, and the reused grade. A missing or ambiguous audit makes the summary `unavailable` without changing replay status. Log hashes on every recorded drift, even when another strict check failed on that call. For `Exec`, log labeled source and replay stdout/stderr through the normal logger and stderr. Encode non-UTF-8 output as labeled base64; if the source audit has no captured output, log `source output unavailable`. File-call logs show hashes only. Never copy response text into `run-result.json` or a caller error. When comparison is disabled, Runner reports `skipped` without per-call comparisons. See [Harbor response comparison](#harbor-response-comparison) for imported evidence.

**Tool caller.** A separate task-attached caller container or pod runs the replay mode of the pinned `aries-bridge` image. The caller requires private access to the native gRPC endpoint, which has no client authentication (`pkg/replay/managed/caller.go:38-100`; `cmd/aries/wiring.go:157-179`; `pkg/bridge/grpc/bridge.go:1-3,220-237`). The caller stages the validated plan through private deployment file transfer and runs without host mounts or credentials (`pkg/replay/managed/caller.go`). It uses the generated gRPC client for `Exec`, `Stat`, `ReadFile`, `ReadLines`, and `WriteFile`. For writes, send one header and the retained body in chunks. Half-close the stream and check that the target accepted the full body. Preserve a recorded `tool_call_id` when present; the new run uses its own task and sandbox identities (`pkg/bridge/grpc/caller.go`; `pkg/replay/managed/caller.go`). Give each call a bounded context; the server has no fixed call deadline (`docs/implementation/grpc-bridge.md:351-354`).

With `replay.response_check: false`, the caller skips historical response checks. RPC errors, an incomplete `Exec`, and a short write still fail. A nonzero exit from a completed `Exec` does not by itself indicate an execution error. Timing, isolation, and cleanup retain their checks.

Only the parser and caller know the transport. The scheduler consumes source
timing and comparison outcomes. Do not add a registry, generic transport
framework, SSH caller, harness emulation, or model stub for the first version.
The [lifecycle](#6-lifecycle-and-results) determines where this component runs.

## 6. Lifecycle and results

Managed caller creation, launch data transfer, runtime validation, runtime
start, and readiness share one startup deadline. Plan staging and cleanup have
their own bounds.

For live runs, `runner.New` requires an `AgentHarness`. Runner calls its `Start`, `Run`, and `Stop` after bridge start. It evaluates only after positive harness stop and bridge revocation. Recording runs also check the bounded gRPC response audit (`pkg/runner/runner.go:59-95,270-365`). Its benchmark interface takes the task and sandbox, not harness output (`pkg/runner/interfaces.go:17-37`). Replay uses a narrow caller path in the same bridge-access slot. It does not run an agent or add a fifth Runner role. The [profile branch](#9-profile-integration) selects replay, and `runner.NewReplay` constructs its path without an agent harness (`pkg/runner/runner.go:97-120`). The [reused evaluation rule](#8-reused-evaluation-in-the-first-version) replaces the verifier call for replay.

When recording, Runner calls `CompleteHarness` only after a confirmed stop and still revokes the bridge if completion recording fails (`pkg/runner/runner.go:316-335`). Runner construction requires bridge `RecordSource`, `RecordTask`, and `CompleteHarness` methods only for recording. The app checks this contract before it records source metadata or starts task resources. Ordinary runs do not require these methods.

Replay caller stop and bridge revocation each get an independent bounded cleanup context. Caller-stop failure or cancellation does not prevent bridge revocation.

Run the complete [trace sanity check](#5-replayer-components) and reject any source that is not replayable before creating the task sandbox. Prepare the sandbox, start its bridge session, confirm caller readiness, run the validated plan, and confirm caller stop. Revoke bridge access before finalizing replay. Do not upload private verifier material or call `Benchmark.Evaluate` in the first version. Then remove sandboxes. If caller stop or bridge revocation cannot be confirmed, report an isolation failure and continue bounded cleanup (`pkg/runner/runner.go:430-514`; `docs/design.md:131-164`). A mismatch is a replay execution failure, not an evaluation result. The live Runner evaluates task state after confirmed isolation, even after a harness run failure (`pkg/runner/runner.go:293-365`). Replay instead carries the source task's recorded evaluation with an explicit reused label and source run and task IDs. This result is historical evidence, not a new grade of the replay sandbox. Keep replay mismatch and isolation failures separate; the reused source grade cannot make a failed replay succeed (`pkg/core/types.go:201-226,245-283`; `pkg/runner/runner.go:430-441,468-514`).

## 7. Checks and limits

See the [current replay limitations](../replay-limitations.md) for supported workload boundaries, capture limits, and fidelity limits. Proposed policy changes remain [deferred](#10-open-questions-and-deferred-features).

Native replay schedules RPCs from `started_at` offsets and permits overlap.
[Harbor ATIF](#94-harbor-conversion-and-replay) uses serial step scheduling.
Neither reproduces sandbox startup, preparation, idle lifetime, or removal
timing. Thus replay does not guarantee the original number of live sandboxes
or the original resource contention. Fresh sandbox preparation and sanitization
remain required. The [lifecycle](#6-lifecycle-and-results) still requires
confirmed caller stop for replay or confirmed harness stop for live runs.
Confirmed bridge revocation and sandbox removal remain required
(`pkg/runner/runner.go`; `docs/design.md:131-164`).

A replay-ready trace requires finalized evidence, complete request inputs,
and a task match. By default it also requires source comparison evidence.
Check these before the first replay call. Test native response capture for
`Exec`, `Stat`, `ReadFile`, `ReadLines`, and `WriteFile`, including a returned
`created` value and an expected RPC error. Test rejection of omitted binary
input, writes above 16 MiB, native early refusals, canceled calls, and negative
native final waits before sandbox creation. Test caller readiness and empty
traces. For native replay, test call-start spacing, the final post-call
interval, overlapping starts, and a mismatch with a call in flight.
For [Harbor ATIF](#94-harbor-conversion-and-replay), check serial order,
timed steps, and the mapped phase end. Confirm that replay never invokes
`Benchmark.Evaluate` and that a missing parent result fails preflight.
An inherited grade must not hide a replay mismatch or isolation failure.
See the [capture contract](#4-capture-contract),
[components](#5-replayer-components), and [lifecycle](#6-lifecycle-and-results).

Matching requests and response fingerprints shows equivalent **bridge-visible** behavior, not identical sandbox state. A script can launch background work after its RPC ends, and the bridge does not log later filesystem changes (`docs/design/bridge.md:167-175`; `pkg/bridge/grpc/bridge.go:348-427`). The live Runner evaluates task state separately; first-version replay deliberately does not (`pkg/runner/interfaces.go:17-24`; `docs/design.md:160-171`). Docker and Kubernetes can give different results for the same task image. Docker typed reads use the daemon; Kubernetes reads run inside the container (`docs/design/bridge.md:144-156`; `pkg/deployment/docker/files.go:3-12`; `pkg/deployment/kubernetes/files.go:3-10`). Do not normalize these response differences. Report SHA-only differences as nonfatal drift. Stop new calls on the first strict mismatch. Keep both separate from the reused source evaluation.

A response can be lost after a successful write is recorded; the bridge cannot prove that the harness received it (`pkg/bridge/grpc/files.go:375-381`). Audit input may include task data and remains private. Credential values must not enter profiles, structured logs, runtime metadata, or results (`docs/design.md:201-205`; `docs/design/bridge.md:196-200`). The first version does not restore missing binary input or recover an incomplete audit. It does not infer model decisions or observe later background work.

## 8. Reused evaluation in the first version

**Decision.** Replay requires a unique matching source occurrence in the parent
`run-result.json`. A missing occurrence, duplicate occurrence, or invalid
binding rejects the source before sandbox creation, even without a grade.
Replay does not call `Benchmark.Evaluate`, upload private verifier material,
or run a model judge.

Replay reports a recorded score or reward as reused, with the recorded evaluation
status and source IDs. It keeps each number, including zero, and omits missing
fields. A missing, null, or empty evaluation has no grade. A native `not_run`,
`blocked_isolation`, or `not_enabled` evaluation has no grade. Numeric zeros are
placeholders, and nonzero fields contradict these statuses. Only exact `score`
and `reward` keys identify grade fields. An explicit null or invalid grade value
rejects the source. With no grade, replay reports `unavailable` and keeps
the source IDs without marking the evaluation reused.

Keep source `evaluation/` artifacts in the source run. A historical grade does
not describe the new sandbox or override a replay, isolation, or cleanup failure.

**Case for reusing the recorded result.** In a live run, model decisions lead to sandbox scripts and file operations. Replay sends the recorded sandbox calls instead of running the model again. If these actions produce the same final task result, the benchmark should give that result the same grade. A new call to a model judge can give a different grade for the same report or answer. Reusing the recorded verdict avoids that variation. The source run already stores its evaluation result (`pkg/runner/runner.go:353-364`; `pkg/benchmark/deepresearchbench/evaluate.go:185-200`; `pkg/benchmark/sweatlas/evaluate.go:161-178`; `docs/run-results.md`). Replay does not reproduce the model's private decisions; it reproduces their bridge-visible sandbox calls (`docs/design/bridge.md:23-32`).

**Limit of reusing the source result.** Equal bridge-visible responses do not prove equal final sandbox state. For example, `Exec("date +%s > answer.txt")` can return the same empty output and exit code on both runs, but leave different file content. Background work can also change files after the last recorded call (`pkg/bridge/grpc/bridge.go:348-427`; `docs/design/bridge.md:167-175`). Copying the source evaluation would grade the old sandbox, not check the new one. A changed Docker or Kubernetes environment can also affect the task state even when recorded calls match (`pkg/deployment/docker/files.go:3-12`; `pkg/deployment/kubernetes/files.go:3-10`). A fresh model judge can vary even when its input has not changed; that variation does not show a replay error.

A fresh evaluation, cached model-judge verdict after input comparison, and automatic grade comparison remain [deferred features](#10-open-questions-and-deferred-features). The first version has no evaluation-mode switch. Caller stop and bridge revocation remain positive isolation gates without a verifier rerun (`pkg/runner/runner.go:480-514`).

## 9. Profile integration

### 9.1 Profile branches

Live source recording is a CLI intent, not a profile field. Use
`aries --record-for-replay PROFILE`; flags must precede positional arguments.
Go's standard flag syntax applies: one or two dashes, explicit boolean values,
and the last duplicate value wins. `--` ends flag parsing. Reject enabled
recording on setup and replay profiles, unknown flags, and extra positional
arguments. Preserve a single profile named `setup`.
Require Hermes gRPC and source provenance for every resolved selected task before
sandbox or model-runtime execution. Recording supports multiple logical tasks,
repeated task IDs, and finite timed loops. A selector can expand; retain every
resolved task instead of selecting only the first. Direct logical task IDs keep
their requested order and repeats. Each occurrence uses fresh benchmark and runtime
owners and writes a separate source with its logical identity, image, revisions,
and parent run binding. A loop closes admission at its deadline and finishes
admitted work. Arrival schedules remain unsupported for recording. Do not use a
separate benchmark-name list. Keep detailed call and timing checks in the replay
loader; successful recording does not promise a replayable trace. Replay selects one
source occurrence or all recorded occurrences in a complete run.

Ordinary live runs keep baseline audits, raw-log opt-in, limits, and all isolation
and cleanup checks. They omit replay response enrichment, completion recording,
source finalization, and replay-only task failures. Their per-task runtime JSON
contains only the original five runtime-binding fields. Run directory layout and
`output_dir` do not change. Replay execution automatically captures timing and
response evidence, without the live recording flag.

A strict profile selects exactly one execution mode. A live profile has top-level `model`, `harness`, and model `runtime` fields. A replay profile has top-level `replay` instead and forbids all three live-only fields. The common `benchmark`, `sandbox`, and `bridge` configuration still selects the task and its execution environment. A replay profile selects one source occurrence or a complete recorded run. `benchmark.tasks` selects the catalog needed to validate every source logical task; it does not filter source occurrences or multiply the workload. Forbid `execution.loop_duration`, `execution.arrivals_file`, and `execution.arrival_rate_per_min` in replay profiles. The source determines the finite occurrence set, including occurrences created by source loops. Keep `bridge.type: "hermes-grpc"` for the first replay version; do not infer a new bridge type from the absent harness (`pkg/config/config.go:659-846`; `cmd/aries/wiring.go:38-73,246-269`).

| Profile branch | Required caller fields | Forbidden caller fields |
| --- | --- | --- |
| Live | `model`, `harness`, model `runtime` | `replay` |
| Replay | `replay.source`, `replay.deployment` | `model`, `harness`, model `runtime` |

`replay.deployment` places a separate caller runtime that uses the pinned bridge image. Bridge, sandbox, and replay caller deployment settings stay separate. Deployment checks now include replay: Docker deployments use the same local daemon; Kubernetes deployments use one backend and namespace. Wiring requires replay caller, bridge, and sandbox to use the same backend, with the caller on a private task attachment (`pkg/config/deployment.go:49-143`; `cmd/aries/wiring.go:287-320`; `pkg/replay/managed/caller.go:77-100`). The unauthenticated gRPC endpoint must remain on a trusted network (`pkg/bridge/grpc/bridge.go:1-3,220-237`).

### 9.2 Source occurrence and recorded artifacts

`replay.source` names one task-occurrence directory or a complete run directory. A task directory selects only that occurrence. A run directory selects every occurrence indexed by its `run-result.json`, without skipping incomplete sources. A relative path resolves from the replay profile file's directory, not the process working directory (`pkg/config/config.go:598-607`). Each occurrence directory contains `bridge/tool-calls.jsonl` for sandbox calls and `bridge/runtime.json` for the finalized log binding, completion marker, and task identity. The parent run directory holds `run-result.json` with the occurrence index and any source grades. Whole-run preflight validates all selected sources before task sandbox creation. Admission reloads one bounded payload plan and rejects changes to its runtime metadata, call log, or parent result (`pkg/bridge/grpc/replay_sources.go`; `pkg/bridge/grpc/replay.go`). The source evaluation is not a call or timing input.

Historical sources recorded before the capture extension lack response checks, finalized log binding, and the bridge completion marker. The loader rejects them rather than silently upgrading them. A current live Hermes gRPC run with `--record-for-replay` can produce replay-ready evidence when its bounded capture and completion checks succeed. Source runtime IDs identify the earlier run and do not become new sandbox or bridge IDs (`pkg/bridge/grpc/replay.go:78-111,234-320`; `pkg/bridge/session.go:283-320`; [capture contract](#4-capture-contract)).

Recording stores the execution occurrence in `bridge/runtime.json` as
`occurrence_id`, separately from the logical `task_id`. Preflight and admission
reload match the recorded occurrence to its entry in the parent `run-result.json`.
An older finalized native trace can omit `occurrence_id` only if its call log is nonempty
and every call identifies the selected occurrence. An empty trace needs the
metadata ID because it has no calls to prove the binding.

The loader reads `origin_type` from the occurrence metadata. Only an absent
field defaults to `aries`. The plan retains the origin and any
`task_package_digest`. Harbor metadata requires explicit `run_id` and
`occurrence_id`. The loader accepts Harbor schema v2 from ATIF conversion.
Reconvert Harbor v1 from the original ATIF. The native source schema stays
unchanged.

### 9.3 Starting-state checks and application flow

Preflight requires the target image and benchmark revision pins. It warns about each different image reference or benchmark revision and logs both values. A missing source value is `unverified`, not a known difference. Replay uses the target catalog and runs the benchmark's normal sandbox preparation. A preparation failure prevents calls. An image tag can resolve to different bytes on another run. These checks do not prove identical prepared state and do not require an image digest (`pkg/bridge/grpc/replay.go`; `pkg/runner/runner.go`; `pkg/containerimage/image.go`). Replay can move from Docker to Kubernetes. Environment warnings do not waive strict response checks.

The application now selects a replay branch before model preparation and preflight. It keeps benchmark preparation, sandbox start, bridge start, caller execution, positive caller stop, bridge revocation, and sandbox cleanup in order (`internal/app/run.go:95-114,278-344,426-490`; `pkg/runner/runner.go:430-514`). The replay branch reports execution separately from harness status and reused evaluation. It does not upload private verifier material or call `Benchmark.Evaluate` (`pkg/runner/runner.go:430-514`). Toolathlon remains a [deferred feature](#10-open-questions-and-deferred-features) because its MCP interactions are not in this gRPC trace (`cmd/aries/wiring.go:52-68`).

The app executes each selected occurrence once, with `execution.concurrency` as the allocation limit. It creates one fresh Runner, benchmark occurrence, sandbox, bridge session, and caller per admitted source. It releases these runtime owners before admitting replacement work. It does not prepare every loop-produced sandbox at once or create new loop iterations. Logical task IDs, source occurrence identities, and fresh execution identities remain separate. Local execution-ID strings can match across runs; their run IDs distinguish the executions. Zero-call occurrences remain in results, with or without a grade. Source artifacts stay unchanged; replay writes a separate run directory.

The first version [reuses available source grades](#8-reused-evaluation-in-the-first-version) from `run-result.json`. It needs no replay judge model or evaluation-mode field. Show the inherited result with its source identity, separate from replay execution and isolation status. Rerunning a verifier or comparing new and old grades is future work.

### 9.4 Harbor conversion and replay

**Convert before replay.** The standalone Python converter reads one Harbor
trial (`--harbor-trial`) or all trials in one complete Harbor job (`--harbor-run`).
Exactly one input flag and an explicit, new `--output-dir` are required. The
converter publishes a complete source or fails without publishing a partial job.
ARIES does not read the original Harbor artifacts at replay time. The
[operator steps](../quick-start.md#replay-a-harbor-atif-recording) cover both modes.

**Bind evidence to the occurrence.** The converter checks the recording agent
name for trial identity, not to select an artifact format. It reads tool calls
and observations only from ATIF at `agent/trajectory.json`. It joins each
observation to its call by ID in the same step. Duplicate IDs, orphan
observations, and conflicting evidence fail conversion. Only eligible
unchecked `Read` and final `Bash` requests can lack an observation.
The converter determines the final request before it omits any calls.
The converter omits only confirmed pre-dispatch refusals.
An occurrence can have no retained calls.
The supported benchmark source is Terminal-Bench 2.1. Each trial ID remains a
separate source occurrence, even for repeated logical task IDs. The converted parent index and each
occurrence's binding use the [ordinary replay layout](#92-source-occurrence-and-recorded-artifacts).
The package digest, when present, is not a benchmark revision or image.
Use the target catalog for sandbox preparation and the
[starting-state checks](#93-starting-state-checks-and-application-flow).

**Replay direct Bash.** One ordinary Bash request becomes one `Exec` with
the recorded script and workdir. When a linked result exists, it must prove
a dispatched outcome or qualify as a confirmed pre-dispatch refusal.
Without a linked result, only an eligible unchecked final request becomes
an `Exec`. The converter validates and omits historical timeout and sandbox
options. ARIES uses its own deadlines and isolation rules.
See the [conversion limits](../replay-limitations.md#harbor-conversion-limits).

**Recreate a foreground Bash stdout spill.** A verified receipt supplies
the destination and recorded size. The export `response_check` and profile
`replay.response_check` must both be `false`. The row does not carry the
historical preview or infer an exit code.
The caller uses existing `Exec` requests to reserve a private file beside
the destination, capture complete fresh stdout, and publish by atomic
rename. The recorded script is one unchanged Bash argument. Stderr stays
separate. The unary reply does not carry the file body.

The caller waits for confirmed capture before it starts publication.
The next ATIF call waits for confirmed publication. Cancellation during
capture prevents publication. An admitted rename gets its own bounded
context. If prepare or publication is ambiguous, the caller reports the
outcome as unconfirmed and stops replay. It neither retries nor tries to
remove the stage. Sandbox teardown handles that case. A rename already in
progress may finish after the connection closes. On other failures, the
caller attempts to remove an owned stage with a fresh bounded context.
The producer and its descendants must leave the stage and publication path
unchanged. Deliberate interference by a process with the same sandbox
permissions is outside this contract.

Of the spill phases, only capture carries the source sequence. The bridge
audit keeps all helper rows without duplicate source sequences. Harbor
timing checks their identity, order, and completeness. A valid audit
still reports that ATIF has no recorded per-call start times. Missing or
invalid phases can instead report an evidence gap.

**Replay a Codex wrapper.** An unchecked Harbor v2 wrapper has a supported
literal command with an explicit `workdir` and a linked completion. The
converter stores a standalone script without running it. The row stores the explicit
boolean `login`, or `false` when the script omits `login`. This follows the
ARIES non-login default and does not establish the historical shell setting.
Go checks the request fields and encoded size. The pinned sandbox runner
checks the JavaScript and its agreement with the resolved settings before
execution. The caller sends one fixed `Exec` per wrapper. The JavaScript
goes in stdin.

The terminal JSON form uses the same wrapper row and requires the
[unchecked import evidence](../replay-limitations.md#harbor-conversion-limits).
The explicit `"tty":false` form keeps the original script bytes. It uses
the same launch without a PTY or input as the form without `tty`.
Historical result fields are not replay arguments, response evidence, or
session handles. The runner returns fresh fields only after it observes
native exit, including a nonzero exit. A live inner result fails and uses
the existing termination path. Fresh output and elapsed time do not
establish historical equality. The text-output and same-wrapper wait
paths on existing `wrapper` rows do not change.

A proved Codex plain display uses `foreground_wrapper` without a
`covered_observer`. A verified adjacent terminal pair uses the same class
with a required `covered_observer`. Go binds the class to the staged plan
independently of the observer. Both forms send one foreground request.
The runner validates the source form, starts one shell, and waits for a
fresh exit. The plain reply has one output string and the fresh exit
status, including nonzero status. Its source receipt supplies no historical
exit. The plain form has one source ID and one audit row. It does not
dispatch a second call to obtain status. A following operation keeps its
mapped target and waits for the predecessor to complete. The agent phase
end remains the final hold.

The final shell-before-plan form produces one unchecked wrapper, not two
replay calls. The converter copies the shell statement byte for byte and
adds the standard terminal JSON display. It omits the independent trailing
plan and the original combined display. Shell arguments, source call ID,
step target, prior call order, and phase end stay unchanged. Replay still
requires a fresh native exit. A live yield or launch failure is not a
completed shell result. A fresh nonzero exit remains a shell outcome.
Replay does not reproduce a plan failure or infer that no unrecorded hook ran.

Only a trial with wrapper calls starts a supervisor. The Docker task image
must supply the verified Node `v24.22.3` and Codex `0.157.1` executables,
`runner.cjs`, and `supervisor.cjs` under `/opt/aries/codex-replay`. ARIES
does not install them. The supervisor runs as the sandbox command user and
uses an owner-only local socket. A legacy text-output wrapper can return
before its shell exits.
ARIES does not add a wait or send input to that shell.

After caller stop and bridge release, the session closes the supervisor
owner stream and checks for a clean join. A lost attachment does not confirm
exit. A failed join still permits audit collection after confirmed release;
it remains a cleanup failure. Replay must confirm sandbox removal in all
cases. A clean join does not prove absence of all descendants before removal.

**Replay file reads.** An eligible unchecked path-only `Read` becomes one
`ReadFile` with `max_bytes=0`. A bounded request becomes one `ReadLines`
with the requested offset and limit. These forms can lack a historical
result. A partial result or an unchanged-file notice need not prove historical
completion. Only path-only requests accept matching image and PDF receipts.
The converter does not decode historical media or retain historical output.
It rejects linked errors and contradictions.

For an unchecked path-only `Read` with a token-cap receipt, the converter
checks the linked display against the structured text and incomplete extent.
It exports a request-only `ReadFile`. The receipt does not prove EOF.
The export contains no historical content, limit, or outcome.

A request with an offset but no limit needs linked text evidence that
confirms the requested start and the end of the file. Replay uses the
largest positive line limit of `ReadLines` to read to the live end of
the file. It does not use the historical line count as the limit.
The caller validates the live stream and RPC status. Bridge audit
finalization still applies.

**Replay a verified Codex image read.** This mapping assumes equivalent
initial benchmark task filesystems. Replay uses the recorded absolute
path inside the selected task sandbox, not on the host. It requires a
successful live whole-file `ReadFile` with `max_bytes=0`. A missing or
unreadable file, or an incomplete read, fails replay.

Unchecked replay omits only the image presentation. The converter checks
the linked receipt but does not decode or export historical media. Replay
does not compare the live response with the historical result. The
filesystem assumption does not establish file identity.

**Replay edits with a nonempty old string.** The converter checks the linked
success and repeated request fields. It checks any original file snapshot
against the literal change and patch.
It exports the request and hunks, not the snapshot. The converter and
preflight each check that one literal replacement explains the complete
ordered patch in single replacement mode. Compact hunks can omit unchanged
lines within the request. The caller uses one `Exec` to run fixed
Bash. It sends the path, strings, and any patch data through stdin, not as
shell syntax. Before staging, the script checks that the patch and literal
replacement give the same live bytes. An ambiguous placement fails, even if
one candidate agrees with the recorded line numbers.
It keeps the mode and publishes by atomic rename. The target and its path
must not change concurrently. See the
[file limits](../replay-limitations.md#harbor-conversion-limits).

**Replay a verified empty-old Edit.** The converter requires an empty
original snapshot and one addition-only hunk from line 1. The hunk must
match the nonempty replacement byte for byte, including its final LF.
Preflight checks the exported hunk again and maps the Edit to `WriteFile`.
The ordinary write can create or overwrite a file. It does not require an
empty live target. It keeps the normal target checks and atomic publication.

**Replay literal single-add patches.** The converter reads the literal as data.
It checks the repeated input, completion status, and linked success receipt.
Each added line contributes its exact bytes and one line feed. Preflight
checks the path and byte count. The caller sends the path and bytes through
stdin in one fixed `Exec`. The script checks the live path and creates missing
parents. It overwrites the target in place, so hard links retain the same inode
and see the new bytes. It does not use the atomic `Edit` or `WriteFile` path.

**Replay one literal Codex Update.** The converter exports one typed
`update` row with the path and exact LF-terminated `before` and `after`
text for each chunk. The single-chunk representation stays unchanged.
Only a single chunk can have empty `after` text. Replay does not
need a prior Add, a historical file snapshot, or recorded line numbers.
A separately recorded Add remains a separate operation.

Preflight shares path and text checks with Claude Edit. The caller uses
one bounded foreground `Exec` and retains source identifiers and order.
The script requires one exact whole-line match per chunk on the same
live preimage. It checks chunks in order, starting each search after the
previous match. It never searches the inserted bytes. Replay preserves
the gaps and rejects missing, ambiguous, reversed, or overlapping
placements before writing. It rechecks live identity and bytes and
requires native LF reconstruction to give the same full result.

Unlike Claude Edit, replay writes in place once, so live hard links see
the update. The pinned Codex `0.144.1` direct backend also writes in place.
The receipt does not establish historical backend or hard-link state.
An I/O failure can leave partial contents. See the
[Update limits](../replay-limitations.md#harbor-conversion-limits).

**Use the ATIF step schedule.** The converter uses each trial's first
dispatched step timestamp as its clock anchor. If that step is untimed, it
uses the agent phase start when available. It sorts trials by anchor, then
trial ID. Trials without an anchor, including zero-call trials, come last.
Replay maps that schedule to the earliest selected anchor when one exists.
Concurrency and readiness can delay admission without resetting that clock.

For Codex trials, the converter omits the initial system and user
message-only prefix. It emits no records or schedule entries for those
steps. Their timestamps do not set the clock anchor or need to be inside
the agent phase. The converter still checks timestamp syntax and leaves
the source ATIF unchanged. It checks phase membership for all other steps,
including those with calls or observations.

Each trial follows step order and then the recorded call list within each
step. Each call finishes before the next starts. A timed step uses its
timestamp as an approximate start target, with no extra wait between calls
in that step. An untimed or late step can start when the previous step finishes.
When a nonempty trial finishes early, replay keeps its sandbox until the mapped
`agent_execution.finished_at` target. There is no extra wait if the target has
passed or no clock is available. Zero-call trials have no scheduled wait.
ATIF does not supply per-call start times, so its per-call drift is unavailable.
Native replay still schedules recorded bridge admission offsets and reports
drift against those offsets.

#### Harbor response comparison

Checked conversion needs both the numeric exit code and captured process
output for each dispatched Bash call. A tool success flag is not exit zero.
A linked `Exit code N` result can establish a nonzero exit without supplying
captured output. Missing output is not an empty string. The currently supported
Bash observations lack one of these comparison fields. The Read observations
lack a byte-exact response fingerprint. Their line text and rendered display
do not prove the native response bytes.

Checked `Edit` with a nonempty old string requires a recorded patch, not
the rendered success text. For these edits, both modes require a matching
structured result. In either mode, the converter can recover an exact
single hunk from the supported [indentation rendering](../replay-limitations.md#harbor-conversion-limits).
It uses the bounded snapshot and the unique literal replacement result.
It verifies both displayed sides at one placement before checking its
coordinates. The exact recovered hunk must pass the existing validators.
The converter does not export the snapshot. Preflight and live replay
use exact bytes, not normalized whitespace. Replay must complete and
publish the replacement.

The verified empty-old Edit requires unchecked replay. Its patch proves the
body, not a historical `WriteFile` reply. The caller still checks the live
RPC status and the number of bytes the bridge accepted.

The Add File receipt proves only reported patch success. It does not supply
write response bytes for comparison. Add File requires the converter opt-out
and an unchecked profile. Replay still requires a completed `Exec` with exit
zero.

The `--drop-response-check` flag allows missing comparison fields. Eligible
`Read` requests can also lack historical completion evidence. An otherwise
valid final `Bash` request can lack a linked result. Linked Bash results
still require dispatch evidence or a verified refusal.
The flag marks the source as unchecked. Preflight requires the [replay profile](../configuration.md#sandbox-call-replay)
to set `replay.response_check: false` for that source. It still rejects an
export that claims to be checked but lacks required evidence.

**Request-only Harbor evidence.** The loader accepts `status: "request_only"`
in a finalized Harbor v2 call log only when `bridge/runtime.json` has
`response_check: false` and the profile has `replay.response_check: false`.
It accepts supported `ReadFile` and `ReadLines` requests. The converter emits
these rows for supported reads without completion evidence. The loader also
accepts a Bash request without outcome fields as the last row of that
occurrence's finalized call log. The converter emits this row only when
the final ATIF request is an otherwise valid Bash request with no linked
result. It does not require a reported timeout.
Request-only rows prove neither historical dispatch nor completion.
The loader keeps the normal source integrity, request, and timing checks.
It stages ordinary replay calls without historical outcomes. It does not copy
the source status into the replay plan or audit. Native replay, response
comparison, and the RPC API are unchanged.

Unchecked replay reports RPC and completion failures. A nonzero exit from a
completed command is not itself a dispatch or completion failure.
Response policy does not change source integrity, request checks, cleanup, or the
[historical grade](#8-reused-evaluation-in-the-first-version).
See the [result fields](../run-results.md#sandbox-call-replay-results).

#### Codex foreground replay contract

The [conversion limits](../replay-limitations.md#harbor-conversion-limits)
describe the forms the converter supports today. This contract does not
admit new wrapper, wait, receipt, or patch forms by itself.

- **Sandbox effects.** Preserve exact command bytes, arguments, effects,
  order, timing dependencies, and trial isolation. Base replay on linked
  ATIF evidence. Do not run a Codex agent or reconstruct its planning state.
  A failure label does not prove that no work ran or that no files changed.
- **Output.** Unchecked replay can omit output used only for display,
  including a JSON-escaped NUL in an output string. Checked replay can omit
  display output only if comparison does not use it. Preserve data used
  by later arguments or control flow. A print can evaluate an expression
  that has a sandbox effect. Output omission does not change command
  validation or establish a new checked wrapper form.
- **Plans.** Omit a verified standalone plan update without a sandbox
  effect. In an approved mixed wrapper, preserve shell arguments, sandbox
  order, and shell failure behavior. Preserve any hook that ATIF establishes
  as a sandbox operation. Do not omit the entire mixed wrapper.
  The unchecked plan-before-shell projection omits only the verified
  successful plan and display. The shell runs once and must reach a fresh
  native exit. The output-only form uses the bounded foreground executor.
  The typed form uses the existing terminal executor. Both retain the
  source call ID, outer step target, next operation target, and phase end.
  Replay does not infer an inner start time, add a plan delay, or simulate
  a hypothetical plan failure. Do not remove real overlap or control
  dependencies. This projection does not establish full-job eligibility.
- **Foreground waits.** Keep the ATIF request ID, outer cell ID, and inner
  shell session ID distinct. Omit an empty poll only if prior evidence
  proves it has no effect or operational consumer. A terminal result
  first seen on that poll does not establish prior completion. Fuse a
  proved chain into one foreground execution only when one producer and
  its first terminal receipt are known, all polls are empty and
  observer-only, and order, timing dependencies, and overlap stay unchanged.
  Termination or an operational consumer prevents fusion. Do not move the
  terminal receipt to the producer step or force the shell to exit early.
  Reject proved live interleaving that foreground replay cannot preserve.
  Keep unproved chains unresolved. This is not cross-request process control.
  The supported adjacent pair uses one `Exec`, one native start, and no
  poll. The runner must observe native exit within the existing deadline.
  The source record and staged plan keep both source IDs and bind the
  observer target as a source-order bound, not a runtime timing anchor.
  The audit uses the producer ID and sequence. There is no observer audit
  row. Replay does not wait for the observer timestamp. The next operation
  keeps its original target and waits for foreground completion if that
  is later.
  The phase end and cleanup rules do not change.
- **Local observers.** In the verified one-item form, one wrapper owns
  both the shell and its conditional empty observer. Only the observer's
  display may follow it. The receipt proves neither historical exit nor
  observer execution. Replay omits the observer and its display. It keeps
  the original call, schedule, and owner, and runs only the shell to a
  fresh exit under the existing foreground bounds. An unresolved earlier
  live owner still blocks projection. A control proved to belong to a
  different owner does not itself block it. Hook checks do not change.
- **Patches.** Resolve a relative path only against evidence of the patch
  tool's working directory. Do not use a shell workdir as a substitute.
  Before admitting Update, Delete, or a batch, prove the exact effects,
  their order, and what remains after partial failure. Do not drop later
  operations or map them to the existing single Add without that proof.
- **Message prelude.** Drop the initial system and user message-only
  prefix from the replay projection before checking phase membership.
  It must have no calls, observations, or sandbox operations. It contributes
  no records, schedule entries, or timing anchor. Its timestamps cannot
  cause phase rejection. Keep the original ATIF and the other phase checks.
- **Independent gate.** Classify all 445 Codex trials from source evidence, not
  converter results. Freeze the expected outcomes and ledger digest before
  the acceptance run. Run the unchecked offline CLI separately for each
  trial with a fresh private destination. Validate every eligible export,
  including offline preflight. Rejecting an eligible trial is an implementation
  gap, not a source blocker. Match each expected rejection to its first source
  blocker. Report implementation gaps, confirmed exclusions, and unresolved
  cases separately. Run the full-job check separately. An excluded or
  unresolved trial requires atomic rejection without partial output. The
  Claude gate does not change.

## 10. Open questions and deferred features

**Open policy question.** This question remains unresolved:

1. What long-term rule applies to an older source `Exec` audit without captured stdout or stderr? Today Runner logs `source output unavailable` on SHA-only drift and continues (`pkg/bridge/grpc/replay.go:277-285`; `pkg/replay/responses.go:140-160`). Recording and replay gRPC runs retain bounded output; that capture rule is settled (`pkg/bridge/grpc/bridge.go:438-447`; `pkg/bridge/grpc/audit.go:85-109`).
**Recording-intent decision.** Use the CLI-only `--record-for-replay` flag for live source recording. Do not add a profile field. Ordinary runs keep baseline evidence; replay execution captures comparison evidence automatically.

**Proposed fail-fast policy, not implemented.** Reject known unrepresentable
recording input before dispatch when possible; report capture loss when known.
Preserve actual RPC results and side effects, and always confirm cleanup.
Current recording checks cover encoded `Exec` overflow, not full parser eligibility;
in replay, capture loss alone can leave successful execution with reduced evidence.
Fatal SHA-only drift, unavailable diagnostics, timing thresholds, or stopping future
occurrences on response mismatch need explicit contract decisions. Expected recorded
non-OK outcomes are not unexpected failures. Early stop cannot undo started calls
or prove background-command termination; retain incomplete-work evidence and bounded
cleanup for every admitted occurrence. Missing required capture must fail, but
that cannot detect unobserved state differences or make reused grades fresh.

**Deferred features, not first-version policy questions.** SSH replay, Toolathlon MCP replay, prepared sandbox snapshots, monotonic recorded offsets, fresh grading, and a private format for omitted request payloads are outside this version. The gRPC caller and parser, source evaluation reuse, and bounded opt-in live `Exec` capture are implemented (`pkg/bridge/grpc/replay.go:44-193`; `pkg/bridge/grpc/caller.go:17-220`; `pkg/runner/runner.go:430-514`; `pkg/bridge/grpc/bridge.go:438-447`).
