# ARIES: Agent Runtime & Infrastructure Experimentation System

ARIES is an open-source experimentation framework for agent serving systems.
It lets systems researchers run reproducible agent benchmarks while observing
the full task trajectory: repeated model calls, harness decisions, stateful tool
execution, task outcome, and available resource telemetry.

Agent workloads are not isolated LLM requests. An agent repeatedly observes its
state, invokes a model, executes tools in a sandbox, and incorporates the
results into the next step. ARIES treats that ordered, end-to-end trajectory as
the unit of experimentation, so researchers can relate task progress and
correctness to behavior across the agent-serving stack.

## Mission

ARIES aims to help researchers innovate across the software and systems stack
that serves AI agents. Conventional model-serving measurements—such as token
throughput or per-request latency—do not explain delays, resource pressure, or
failures that occur in agent harnesses and tool sandboxes. ARIES bridges that
measurement gap by keeping task semantics independent from the execution stack,
making stateful tool execution consistently observable, and preserving evidence
needed to reconstruct a run.

The framework supports controlled comparisons across agent harnesses, model
backends, and sandbox substrates without changing the benchmark task being
evaluated. It is designed for experiments that connect task success with
end-to-end latency, resource use, and execution behavior—not only model-call
metrics.

## Why ARIES

ARIES is built around three needs of agent-serving research:

- **Preserve task semantics across configurations.** Benchmark tasks and their
evaluation stay separate from the chosen harness, model backend, tool bridge,
sandbox, and telemetry setup.
- **Observe complete agent trajectories.** Run artifacts and correlated
component evidence make it possible to study where an agent spends time and
how execution behavior relates to the final outcome.
- **Make stateful tool execution comparable.** A narrow bridge gives the
harness temporary access to a persistent task environment while sandbox
adapters retain control of lifecycle, isolation, and resource observation.
- **Ground systems research in production behavior.** The included
 [Ant Group Agentic LLM Trace 2026](docs/ant-group-agent-LLM-trace.md) captures
engine request logs and harness-environment metrics from a real online
serving workload.

This enables research on questions such as whether tool and harness work—not
inference alone—limits task completion; how retained trajectory context trades
accuracy for serving capacity; and how sandbox resource management and
isolation should evolve for long-running agents.

## ARIES architecture

![design](docs/_figures/aries.png)

ARIES separates benchmark task meaning from execution configuration. For every
task, the Runner composes four substitutable roles:

| Role | Responsibility |
| --- | --- |
| `Benchmark` | Loads tasks, keeps verifier material private, prepares the live sandbox, and independently evaluates final task state. |
| `AgentHarness` | Runs the configured agent and its model interaction. |
| `ToolSandbox` | Owns the isolated task environment and confirms its cleanup. |
| `ToolBridge` | Grants one harness temporary, narrow access to one sandbox and positively revokes it. |

The model service and recorder surround this per-task composition. A model
endpoint may be external or, for SGLang, managed for a profile run; neither is a
fifth Runner role.

The lifecycle is deliberately fail-closed: ARIES stops the harness and confirms
that the bridge has been revoked before exposing private verifier material for
evaluation. Evaluation follows each benchmark's original methodology, against
the still-live sandbox or in a fresh sandbox from the task image, and remains
separate from the harness outcome; ARIES then removes the sandboxes. This keeps agent
execution, tool access, and scoring under distinct ownership while retaining
replayable private evidence for a run.

Read the [design principles](docs/design.md) for lifecycle, isolation, measurement,
and extension requirements. Detailed [component contracts](docs/design.md#guides)
and [implementation explanations](docs/implementation/README.md) cover the code's
current behavior. Coding agents start at [AGENTS.md](AGENTS.md).

## Current implementation

The research framework is intended to support multiple harnesses, benchmarks,
and sandbox substrates. This repository currently wires the following explicit
implementations:

| Role or service | Implementation |
| --- | --- |
| Agent harness | OpenClaw (text and realtime voice modes); Hermes (text and voice-transcribe modes, with an in-process gRPC plugin in the ARIES Hermes image); Codex (text); DeepSeek Harness / DSH (native headless on Docker) |
| Benchmark | Terminal-Bench 2; Deep Research Bench; SWE-Atlas QA; the 731-task public SWE-bench Pro split; Toolathlon |
| Tool sandbox | Shared Docker deployment through the Moby Go SDK; Kubernetes pods through `kubectl`; unprivileged Apptainer instances, for hosts without Docker |
| Tool bridge | One managed service per run with independent sandbox sessions; SSH with an OpenClaw, Hermes, Codex, or DSH dialect, or gRPC for Hermes |
| Model service | External DeepSeek; external OpenAI-compatible servers such as vLLM; external or ARIES-managed SGLang |

See [Supported implementations](docs/supported.md) for ownership,
configuration keys, status, and runnable profiles. ARIES uses explicit
constructors and command switches; it does not discover or register components
at runtime.

## Getting started

Harness and sandbox placement use independent `deployment` blocks. Both
currently require the same local Docker daemon. **Remote Docker servers and
mixed deployment backends are not supported.** See
[deployment configuration](docs/configuration.md#deployment-configuration).

ARIES requires Linux, a local Docker Engine, Go, Git, Make, network access to
the configured model service, and access to required image registries.

```sh
make bridge-image
./bin/aries profiles/openclaw-tb2-fix-git-deepseek.json
```

`make bridge-image` builds `bin/aries`, `bin/aries-bridge`, and
`bin/aries-ssh-client`, then builds the bridge image. Keep
`bin/aries-ssh-client` beside `bin/aries` for OpenClaw. Hermes uses the
ARIES Hermes image for both SSH and its in-process gRPC plugin.

Before a run, ARIES idempotently prepares the pinned benchmark checkout and
required container images. `aries setup PROFILE.json` is available to prewarm
those inputs; it does not start a managed runtime, load model weights, or
contact an external model endpoint. If a run's `aries` process stops without
cleaning up, as after a kill, `aries cleanup PROFILE.json RUN_ID` removes what
that run left, and `aries cleanup --all PROFILE.json` what every stopped run
left; see [after a crash](docs/run-results.md#after-a-crash).

The DeepSeek example requires an API key and can incur charges. The
[Quick start](docs/quick-start.md) covers secure credential setup, the first
run, SGLang alternatives, result inspection, and troubleshooting.

To run on a Kubernetes cluster built with Invitro's setup scripts, see
[`k8s/`](k8s/README.md). To run where a normal user cannot run Docker, such as an
HPC cluster, see [Apptainer placement](docs/configuration.md#apptainer-placement).

For repository-level software-engineering tasks, see the
[SWE-bench Pro guide](docs/benchmarks/swe-bench-pro.md). Its setup additionally
requires Git LFS and access to the pinned public dataset, evaluator repository,
and selected `linux/amd64` task images.

## Reproducing the paper

The [`profiles/experiments/`](profiles/experiments/) directory contains the profiles used to
reproduce the results of the paper: twenty-task Terminal-Bench 2, SWE-Bench
Pro, and Deep Research Bench runs for both OpenClaw and Hermes, at concurrency 1 with no container
resource limits. Run them from the repository root, for example
`./bin/aries profiles/experiments/openclaw-tb2-twenty-deepseek.json`.

## Trace dataset

The repository includes the [Ant Group Agentic LLM Trace 2026](docs/ant-group-agent-LLM-trace.md)
under `traces/` — per-pod 24-hour engine logs, a working-hours engine log from
a randomly selected group of pods, and harness CPU/memory utilization metrics
collected from Ant Group's production inference infrastructure. The dataset is
released under [CC-BY-4.0](LICENSE) and is tracked with Git LFS; fetch the
files after cloning with `git lfs pull`.

## Research and roadmap

ARIES accompanies the paper [*Rethinking AI Cloud Infrastructure for Agentic
Serving Systems with the Aries Experimentation Framework*](https://doi.org/10.1145/3828161.3857887),
published in the *SoCC'26*.
The paper uses ARIES alongside anonymized production traces to study agent
serving beyond token-centric metrics, including harness and tool critical-path
costs, context-capacity trade-offs, bursty sandbox resources, and sandbox attack
surface.

[Aries Roadmap](https://github.com/orgs/hyscale-lab/projects/7)

Future work may add rigorously tested implementations behind the existing
component boundaries and broaden repeatable experiment workflows. Those are
research directions, not claims of currently supported integrations.

## Industry collaborators

ARIES is built and maintained in collaboration with Amazon Web Services,
Microsoft, AMD Singapore, Ant Group, and NCSpeech.

## Community, contributing, and contact

Contributions are welcome through [GitHub issues](https://github.com/hyscale-lab/ARIES/issues)
and pull requests. Questions and design proposals can use
the issue tracker so the discussion remains available to the community.

## Maintainers
### Agent Harness, Benchmark, Tool Sandbox, Tool Bridge
- JooYoung Park (jooyoung001 at e.ntu.edu.sg)
- Leonid Kondrashov (leonid001 at e.ntu.edu.sg)

### GPU, Industry Traces
- Chengzhi Lu (chengzhi.lu at ntu.edu.sg)

## Citation

```bibtex
@inproceedings{park2026rethinkingaicloudinfrastructure,
  title={Rethinking {AI} Cloud Infrastructure for Agentic Serving Systems with the {Aries} Experimentation Framework},
  author={JooYoung Park and Leonid Kondrashov and Boxi Zhou and Hongrui Liu and Zonghao Liu and Chengzhi Lu and Riccardo Mancini and Esha Choukse and Haris Javaid and German Sviridov and Tao Peng and Chen Zhao and Marios Kogias and Luo Mai and Anastasia Avdeeva and Aleksei Gusev and Dmitrii Ustiugov},
  booktitle={Proceedings of the 2026 ACM Symposium on Cloud Computing Volume 2},
  year={2026},
  pages={526--533},
  publisher={ACM},
  doi={10.1145/3828161.3857887},
  url={https://doi.org/10.1145/3828161.3857887},
}
```

## License

ARIES code base is licensed under the [MIT License](LICENSE-CODE).

The trace from Ant Group is under the [CC-BY-4.0](LICENSE).
