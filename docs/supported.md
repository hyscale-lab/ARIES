# Supported implementations

**Docker harnesses and sandboxes use the same local daemon**, with a separate
managed Docker bridge and shared network per run. Runner stays on the host. Remote Docker
servers and mixed deployment backends are unsupported. **Kubernetes** places the
same three components as pods in one namespace, for a narrower set of runs. On hosts
without Docker, harness, sandbox and bridge can all run on
[Apptainer](implementation/apptainer.md). See the
[deployment configuration](configuration.md#deployment-configuration).

This page summarizes capabilities and limitations. Use the
[quick start](quick-start.md) for a first run, the
[configuration reference](configuration.md) for profile fields, and
[run results](run-results.md) for artifacts and troubleshooting.

## Support matrix

| Category | Supported implementation | Guide |
| --- | --- | --- |
| Agent harness | **OpenClaw** — text, realtime, voice-transcribe, and voice-frontend (behind qwen-audio-agent over OpenClaw's ACP bridge, Docker only) modes; web tools, configurable subagent spawning, and portable plugins | [Harness configuration](configuration.md), [portable plugins](configuration.md#portable-plugins), [realtime mode](configuration.md#realtime-openclaw-mode), [voice guide](voice_mode.md) |
| Agent harness | **Hermes** — text and voice-transcribe modes through its native Gateway, and voice-frontend mode behind qwen-audio-agent's realtime voice frontend over ACP (Docker only); web tools, context compaction, custom request bodies for compatible backends, and portable plugins | [Hermes configuration](configuration.md#hermes-context-window-compaction-and-request-extra-body), [portable plugins](configuration.md#portable-plugins), [voice-frontend mode](configuration.md#voice-frontend-mode), [voice guide](voice_mode.md) |
| Agent harness | **Codex** — text and voice-frontend (behind qwen-audio-agent through `codex-acp` and `codex app-server`, Docker only) modes; unmodified CLI `0.157.1` with its native remote executor; task MCP servers over streamable HTTP; Responses API model servers | [Codex guide](codex.md), [harness implementation](implementation/harnesses.md#codex) |
| Agent harness | **DeepSeek Harness (DSH)** — native headless CLI and matching SSH providers on Docker, and voice-frontend mode behind qwen-audio-agent over DSH's ACP profile | [DSH configuration](configuration.md#deepseek-harness-dsh) |
| Benchmark | **Terminal-Bench 2** — verifier-based terminal tasks | [Quick start](quick-start.md) |
| Benchmark | **Deep Research Bench** — open-ended research reports with RACE grading and optional FACT citation checking; grading can be disabled | [Benchmark guide](benchmarks/deep-research-bench.md) |
| Benchmark | **SWE-Atlas QA** — codebase Q&A with host-side rubric grading; grading can be disabled; only the QA track is implemented | [Benchmark guide](benchmarks/swe-atlas-qa.md) |
| Benchmark | **SWE-bench Pro** — public issue-resolution split with pinned task scripts and parser | [Benchmark guide](benchmarks/swe-bench-pro.md) |
| Benchmark | **Toolathlon** — tool-use tasks over MCP servers that are local, public, or backed by Toolathlon's self-hosted applications (Canvas, poste.io, WooCommerce), and, given your account credentials, by third-party services; the `k8s` tasks are not supported | [Benchmark guide](benchmarks/toolathlon.md) |
| Benchmark | **Full-Duplex-Bench v3** — recorded spoken requests to a voice agent with 12 mock tools; scores tool calls, the spoken reply, and latencies in a fresh sandbox with pinned upstream scripts and offline ASR; scored by upstream's gpt-4o judge (as in the checked-in profiles), another judge model (recorded as a departure), or no judge; the profile must name one or disable it; Hermes, OpenClaw, Codex, or DSH voice-frontend on Docker only | [Benchmark guide](benchmarks/full-duplex-bench-v3.md) |
| Tool sandbox and deployment | **Docker** — local containers managed through the Moby Go SDK | [Deployment configuration](configuration.md#deployment-configuration), [Docker implementation](implementation/docker.md) |
| Tool sandbox and deployment | **Kubernetes** — one pod per runtime, driven through `kubectl`; Terminal-Bench 2, SWE-bench Pro and Deep Research Bench with OpenClaw or Hermes in text mode | [Kubernetes deployment](configuration.md#kubernetes-deployment), [Kubernetes implementation](implementation/kubernetes.md), [cluster setup](../k8s/README.md) |
| Tool sandbox and deployment | **Apptainer** 1.5 or newer — unprivileged instances for hosts without Docker, such as HPC clusters; harness, sandbox and bridge all on Apptainer, one task at a time | [Apptainer placement](configuration.md#apptainer-placement), [Apptainer implementation](implementation/apptainer.md) |
| Tool bridge | **OpenClaw SSH** and **Hermes SSH** — managed Docker container, Kubernetes pod, or a process in an Apptainer run’s namespace; **Codex SSH** — Docker only | [SSH bridge implementation](implementation/ssh-bridges.md) |
| Tool bridge | **DSH SSH** — managed Docker container with the native helper archive | [DSH SSH implementation](implementation/ssh-bridges.md#dsh-ssh-bridge) |
| Tool bridge | **Hermes gRPC** — managed Docker container or Kubernetes pod; typed `Exec` and file procedures through the ARIES Hermes plugin; not on Apptainer | [gRPC bridge implementation](implementation/grpc-bridge.md) |
| Model service | **DeepSeek** — external endpoint | [Model backends](configuration.md#model-backends) |
| Model service | **SGLang** — external endpoint or one ARIES-managed host process per run | [Model backends](configuration.md#model-backends) |
| Model service | **OpenAI-compatible server** — external only, including vLLM, llama.cpp, gateways, and hosted endpoints | [Model backends](configuration.md#model-backends) |

OpenClaw, Hermes, Codex, and [LLM judges](configuration.md#judge-model-settings) support explicit
[model reasoning effort](configuration.md#reasoning-effort).
DSH supports explicit reasoning through its native DeepSeek provider.
Available efforts and tool support depend on the model and API.

Image and dataset revisions are pinned in [versions.json](../configs/versions.json).
Runnable combinations are provided in [profiles/](../profiles/); benchmark setup,
judge settings, and credential requirements are documented in the
[configuration reference](configuration.md#benchmark-settings) and benchmark
guides above.

## Current limitations

- Each bridge type supports its corresponding harness: OpenClaw uses
  `openclaw-ssh`, Codex uses `codex-ssh` (Docker only), and Hermes uses `hermes-ssh` or `hermes-grpc`. Crossed pairs
  are rejected before execution. One run uses one transport. OpenClaw over gRPC
  is not implemented. Hermes requires `/bin/bash` in the task image; its SSH bridge
  rejects Hermes's private `~/.hermes` file synchronization. OpenClaw requires
  `bin/aries-ssh-client` beside `bin/aries`; Codex requires `bin/aries-codex-ssh`. Both Hermes transports use the
  ARIES Hermes image, which contains the in-process gRPC plugin. With Docker or
  Kubernetes placement, these bridges require the matched bridge image built with
  `make bridge-image`; on Apptainer the bridge runs `bin/aries-bridge`, which
  `make build` builds beside `bin/aries`, and `hermes-grpc` is refused.
- DSH supports agent mode and native subagents on Docker only; Kubernetes and
  Apptainer placement are not supported. It takes a task's own url MCP servers
  and tasks without sandbox tools, but not profile MCP servers or plugins. Its helper requires
  Linux glibc, Bash and `tar`; the task workdir must be absolute and must
  neither contain nor be inside `/tmp/aries-dsh-runtime`. DSH setup builds a
  separate `dsh-ssh` bridge image carrying the native helper archive;
  `make bridge-image` alone does not prepare it.
  See [DSH configuration](configuration.md#deepseek-harness-dsh).
- On the Kubernetes backend, a task that executes as a non-root user, as
  SWE-bench Pro does, needs `setpriv` from `util-linux` in its image and a root container
  user for per-command UID/GID switching. The upstream SWE-bench Pro images
  provide both, so running it needs no extra step.
  Images need `/bin/sh`, and the bridge and derived Hermes images must be
  published to a registry the cluster pulls from; `make k8s-images` does that. See the
  [Kubernetes implementation](implementation/kubernetes.md).
- Codex requires an `openai` or `sglang` endpoint implementing streaming
  `/v1/responses` with tool calls; `/v1/models` discovery does not establish
  that. Chat Completions-only endpoints, including native DeepSeek, cannot serve
  it. Codex accepts `model.context_length`, `model.reasoning_effort`, and
  `harness.subagents`, but no other generation, realtime or voice-transcribe,
  web, profile MCP, or compaction settings; it takes task MCP servers and the
  voice-frontend mode.
- Portable plugins (Agent Plugins 1.0.0: skills and MCP servers) work with
  OpenClaw and Hermes. Native harness plugins are not configurable. An MCP
  command must be an executable file in the package or resolve on the server's
  `PATH`. In ARIES's OpenClaw sessions,
  which run in sandbox mode, a skill is listed but its body cannot be opened. See
  [portable plugins](implementation/harnesses.md#portable-plugins).
- Voice-frontend mode is Hermes, OpenClaw, Codex, and DSH only, Docker-only, and needs a realtime-frontend
  credential; with the OpenAI provider it accepts only `gpt-realtime-2.1`. It is
  the only mode that accepts benchmark audio, which Full-Duplex-Bench v3
  requires. See [voice modes](voice_mode.md#voice-frontend).
- Realtime mode is OpenClaw-only and needs a separate TTS credential. See the
  [realtime setup](configuration.md#realtime-openclaw-mode).
- External model servers are operated separately from ARIES. ARIES does not
  install SGLang or download model weights for managed runs. Endpoint checks
  verify access to the configured model; they do not establish support for every
  server-specific extension.
- SWE-bench Pro has additional image-architecture, isolation, and licensing
  requirements; consult its [benchmark guide](benchmarks/swe-bench-pro.md).
- Apptainer runs execute one task at a time, cannot enforce CPU or memory limits
  without cgroups v2, measure resources from `/proc` rather than a cgroup (memory
  excludes the page cache), and run the bridge as a process rather than a container. Package installs inside the sandbox need a
  user-installed `fakeroot`. SWE-bench Pro is refused, because its commands run as a
  non-root user; see the [Apptainer implementation](implementation/apptainer.md#limits).
- Toolathlon's application-backed tasks need Toolathlon's own Canvas,
  poste.io and WooCommerce deployments running on the Docker host; consult its
  [benchmark guide](benchmarks/toolathlon.md).
- Measurement availability and deployment portability have known gaps described
  in the [design principles](design.md#measurement-meaning-and-current-gaps). These limits
  matter when comparing runs across implementations.

## Roadmap

Deployment providers beyond Docker, Kubernetes and Apptainer are unimplemented. Shared bridge lifecycle and
deployment contracts accept explicit runtime placement and access settings;
a new provider must implement their execution, connectivity, and cleanup semantics
and be selected in composition wiring.

The [bridge service](design/bridge.md) hosts independent sessions with one sandbox
ID each and deployment-resolved endpoints. gRPC control and the SSH and gRPC
transports are unauthenticated; one service host key is retained for the SSH handshake.

E2B lifecycle semantics and a future E2B-compatible harness protocol are separate
from the internal gRPC control plane. No E2B wire compatibility is implemented
or verified. Harness tool traffic uses SSH or the ARIES gRPC transport, whose
messages have the ARIES shape, not the E2B shape. The existing control API
registers, looks up and releases borrowed sandbox access.

See the [deployment contract](design/deployment.md),
[Docker implementation](implementation/docker.md),
[Kubernetes implementation](implementation/kubernetes.md),
[Apptainer implementation](implementation/apptainer.md),
[SSH bridge implementation](implementation/ssh-bridges.md), and
[gRPC bridge implementation](implementation/grpc-bridge.md) for current boundaries.
