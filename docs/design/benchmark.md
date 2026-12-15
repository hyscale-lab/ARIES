# Benchmark

`Benchmark` owns task meaning: discovery, preparation of agent-visible inputs,
private verifier material, and independent evaluation that follows the
benchmark's original methodology.
It does not own the sandbox lifecycle or decide whether isolation is confirmed.

## Operations and ownership

The [interface](../../pkg/runner/interfaces.go) has three operations:

| Operation | Meaning |
| --- | --- |
| `Tasks(context.Context) ([]core.Task, error)` | Load task instructions, environment requirements, and timeouts. Keep verifier inputs out of returned agent-visible data. A task may carry a benchmark-owned spoken instruction in `Audio` instead of, or besides, text. |
| `PrepareSandbox(context.Context, core.Task, Sandbox) error` | Prepare and sanitize the started sandbox before bridge access. Confirm private or stale output paths are absent; fail closed if preparation cannot establish its conditions. |
| `Evaluate(context.Context, core.Task, Sandbox, EvaluationSandboxes) (core.Evaluation, error)` | Evaluate after confirmed harness termination and bridge revocation, in the live task sandbox or in fresh sandboxes started through `EvaluationSandboxes` when the original evaluator uses a clean environment. Preserve benchmark scoring semantics and return infrastructure errors separately from ordinary failed outcomes. |

A benchmark that grades the agent's speech also implements the optional
`ResponseEvaluator` interface; Runner then calls
`EvaluateResponse(context.Context, core.Task, Sandbox, EvaluationSandboxes, *core.Response)`
instead of `Evaluate`, with the same meaning plus the recorded response (see
[spoken tasks and responses](#spoken-tasks-and-responses)). Other benchmarks
are unaffected.

Concrete implementations own their loaded task metadata, pinned input validation,
private verifier files, judge credentials, and evaluation artifacts. Runner owns
ordering and passes the live `Sandbox` capability and an `EvaluationSandboxes`
starter; the benchmark uses their execution and transfer operations rather than
constructing a deployment. Runner owns every evaluation sandbox it starts and
stops them after `Evaluate` returns.

The application loads the selected catalog once during run preparation and uses
that same snapshot to pull images and create task occurrences. Concrete adapters
retain private metadata and expose `ForTask` to command wiring, which returns a
fresh benchmark owner with the occurrence ID. Public environment maps and service
lists are copied; mutable preparation state belongs to that occurrence. Harness,
sandbox, and bridge owners are also fresh. Runner still receives the same four
roles and obtains the occurrence's cached task through `Tasks`.

## Lifecycle, cancellation, and failures

[Runner](../../pkg/runner/runner.go) loads tasks, starts the sandbox, prepares it,
starts bridge and harness, runs the harness, then positively stops the harness
and revokes the bridge. Only then does it call `Evaluate`; sandbox shutdown
follows evaluation. A failed preparation stops progression before agent access.
A failed isolation gate blocks evaluation and verifier exposure.

Evaluation is independent of harness success, with separate result fields.
Runner passes the original run context to evaluation, so cancellation can still
prevent grading; confirmed isolation is necessary but does not promise evaluation
completion. Isolation and cleanup use bounded contexts independent of run
cancellation. Implementations must honor the contexts supplied to external work
and release any temporary private staging even on failure.

## Spoken tasks and responses

A benchmark whose input is speech sets `Task.Audio` to a WAV file it owns on
the Runner host; Runner passes it to the harness in `HarnessRequest.Audio`, and
the task may leave `Instruction` empty. Only a harness mode that plays audio
accepts such a request; every other mode refuses it at `Start`, after Runner
has started the sandbox and bridge, so the task fails as unsupported instead of
running without its input. A benchmark whose tasks are all spoken should also
reject such a mode in its profile validation, so that no runtime starts.

When the answer is the agent's speech rather than sandbox state, the harness's
simulated user records that speech on the instruction audio's timeline and
returns it as `HarnessResult.Response`: a mono WAV whose first sample coincides
with `StreamStart`, plus an optional event log. `StreamStart` is the scheduled
start of the instruction audio, taken just before the first chunk is sent; each
later chunk is due at its offset from it, so a latency measured from
`StreamStart` includes any delay in sending the first chunk. The recorder is ARIES code
outside the agent's reach. Runner passes the response to `EvaluateResponse`
only after both isolation gates, exactly as it exposes the sandbox; a benchmark
without that method never receives it. The benchmark treats
it as untrusted candidate output: it bounds and copies the files, never executes
them, and applies its own methodology, such as a fixed response window. Because
evaluation is independent of harness success, the response may be partial or
nil after a failed run; the benchmark scores what was recorded, as its original
method treats silence. [Spoken tasks and the voice frontend](voice.md) describes
the harness side: where the recorder runs and what its timeline means.

Verifier tests and solutions remain private until both isolation gates succeed.
Host-side judges retain reference reports and rubrics on the host throughout;
container-based verifiers may inject their private inputs only after those gates.

## Substitution requirements

A replacement must preserve task meaning, score interpretation, resource
ownership, failure distinctions, and verifier isolation. Optional sandbox
capabilities are explicit requirements: SWE-bench Pro needs bounded downloads and
streamed execution. A capability mismatch must fail rather than silently weaken
isolation or artifact bounds. Document unsupported measurements separately from
measured zero values; see the [known DRB download gap](../implementation/benchmarks.md#known-implementation-gap).

Use an explicit constructor in the concrete benchmark package, construction and
configuration mapping in [benchmark wiring](../../internal/app/wiring/benchmark),
and a selection switch in [cmd/aries](../../cmd/aries/wiring.go). Add focused
coverage of preparation, evaluator errors, and isolation before exposing a new
implementation. Do not introduce registration or generic plugin frameworks.

## Implementations and guides

- Terminal-Bench 2: [quick start](../quick-start.md), [evaluation mechanism](../implementation/benchmarks.md#terminal-bench-2).
- Deep Research Bench: [usage](../benchmarks/deep-research-bench.md), [host-side RACE and FACT](../implementation/benchmarks.md#deep-research-bench).
- SWE-Atlas QA: [usage](../benchmarks/swe-atlas-qa.md), [rubric scoring](../implementation/benchmarks.md#swe-atlas-qa).
- SWE-bench Pro public split: [usage](../benchmarks/swe-bench-pro.md), [private snapshots and evaluation](../implementation/benchmarks.md#swe-bench-pro).
- Toolathlon: [usage](../benchmarks/toolathlon.md), [in-sandbox preparation and grading](../implementation/benchmarks.md#toolathlon).
- Full-Duplex-Bench v3: [usage, evaluation, and differences from upstream](../benchmarks/full-duplex-bench-v3.md); its tasks are spoken and it scores the recorded response.

See [design principles](../design.md) for the obligations shared by all roles.
