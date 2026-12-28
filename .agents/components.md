# Component contracts

Follow [Runner interfaces](../pkg/runner/interfaces.go), [design principles](design.md),
and [lifecycle](architecture.md#task-lifecycle).

| Role | Required boundary |
| --- | --- |
| Benchmark | Own tasks (text or spoken audio), sanitization, private verifiers, and independent upstream evaluation, including of a recorded spoken response. |
| AgentHarness | Own the agent runtime, model interaction, and private evidence; retain distinct telemetry entries. |
| ToolSandbox | Keep the task environment live through evaluation; create fresh Runner-owned evaluation sandboxes from it on request. |
| ToolBridge | Grant temporary access to one exact sandbox; confirm revocation. |

- Keep implementations independent; a paired bridge may consume a narrow sandbox
  capability. Pair OpenClaw with `openclaw-ssh`, Codex with `codex-ssh`, Hermes
  with `hermes-ssh` or `hermes-grpc`, and DSH with `dsh-ssh`. One transport
  serves a run. The Hermes plugin calls only the grant services of the bridge.
  When voice-frontend reaches the agent over ACP, keep its tools and bridge
  routing equal to the text route.
  Configure harness-generated per-user state (such as default `HOME`) outside
  the task workdir; preserve explicit native per-call overrides.
- Preserve shell bodies and native protocol semantics; adapt provider-owned path
  arguments or filesystem mappings without rewriting agent command text. Honor
  benchmark-defined workdirs; resolve unspecified workdirs from the running image
  before exposing access. Never retry ambiguous
  submissions, widen accepted payloads to hide failures, or enable Hermes credential sync.
- Task/evaluation handles borrow run connectivity. Releasing one must not remove
  the network or close peers' transports. Do not require a private network per pair.
- Reuse shared harness ownership and credential mechanics. Preserve native defaults
  and credential fallbacks. Retain ownership after failed removal. `Stop` prevents admission while preserving
  `Run` snapshots. Redacted errors must not expose secrets through their causes.
- Each sandbox session has its own listener, immutable target binding, and recorder,
  keyed by a stable sandbox ID. Native tool execution must not call Runner or own
  sandbox lifecycle. Use plaintext unauthenticated gRPC and unauthenticated SSH,
  one in-memory service host key, and no client-key staging; preserve
  target/ownership checks. Follow the [grant service schemas](../pkg/bridge/grpc/e2b/README.md):
  admission precedes dispatch and never confirms launch. Keep tool services
  and their resources on one grant, never on the control listener. Bind guest
  identity at registration. Reject conflicting users and unsupported operations
  before dispatch. Keep the process attachment with the grant, not an observer.
  Drain output without observers and never replay it. Signal only the selected
  child through its stable handle. Do not retry an ambiguous launch or signal.
  Only an observed exit proves child termination. Confirm loss of guest control
  and disposal of all grant watchers before evaluation. Transport loss proves neither.
- Publish typed transfers atomically per file. Discard unfinished stages on
  cancellation. A lost reply does not prove that publication failed.
- Retain tool-operation deadlines and bounded evidence collection. Refuse new
  sandbox requests after audit failure, including SSH stream-local channels;
  evidence must distinguish retained and omitted input. Revocation
  closes access, joins handlers, and finalizes evidence; keep replay inputs private.
  A record of a grant service holds no request content.
  Tool errors alone must not fail revocation. Harness completion is authoritative
  for completed calls; leave sandbox processes intact for evaluation. DSH teardown
  must retain process/output ownership until handoff succeeds and preserve explicit
  job cancellation. Apply the [cancellation/cleanup distinction](design.md).
- Only a mode that plays audio accepts `Task.Audio`; other modes refuse it at
  `Start`. `HarnessResult.Response` is recorded outside agent reach and is
  untrusted candidate output; only a benchmark implementing `ResponseEvaluator`
  receives it, in `EvaluateResponse`, after both isolation gates. Use
  [voice design](../docs/design/voice.md) when changing spoken tasks or voice-frontend.
- Preserve benchmark pins, candidate sanitization, verifier privacy, required checks,
  and score meaning. Follow upstream evaluation, including fresh-sandbox methods
  where required; see [benchmark contracts](../docs/design/benchmark.md).
- Keep DRB's [harness task adaptation](../docs/benchmarks/deep-research-bench.md#harness-task-prompt)
  separate from its unchanged dataset question supplied to the judge; record prompt
  changes as experimental method changes.

Details: [harness](../docs/design/harness.md), [bridge](../docs/design/bridge.md),
[sandbox](../docs/design/sandbox.md), [deployment](../docs/design/deployment.md),
[implementations](../docs/implementation/README.md).
