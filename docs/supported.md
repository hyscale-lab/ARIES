# Supported implementations

**Docker harnesses and sandboxes use the same local daemon**, with a separate
managed Docker bridge and shared network per run. Runner stays on the host. Remote Docker
servers are unsupported. **Kubernetes** places the same three components as pods
in one namespace, for a narrower set of runs. **CubeSandbox** can hold the tool
sandbox alone, as a microVM, while the harness and bridge stay together on Docker
or Kubernetes; no other mixed backends are supported. See the
[deployment configuration](configuration.md#deployment-configuration).

This page summarizes capabilities and limitations. Use the
[quick start](quick-start.md) for a first run, the
[configuration reference](configuration.md) for profile fields, and
[run results](run-results.md) for artifacts and troubleshooting.

## Support matrix

| Category | Supported implementation | Guide |
| --- | --- | --- |
| Agent harness | **OpenClaw** — text, realtime, and voice-transcribe modes; web tools and configurable subagent spawning | [Harness configuration](configuration.md), [realtime mode](configuration.md#realtime-openclaw-mode), [voice guide](voice_mode.md) |
| Agent harness | **Hermes** — text and voice-transcribe modes through its native Gateway; web tools, context compaction, and custom request bodies for compatible backends | [Hermes configuration](configuration.md#hermes-context-window-compaction-and-request-extra-body), [voice guide](voice_mode.md) |
| Benchmark | **Terminal-Bench 2** — verifier-based terminal tasks | [Quick start](quick-start.md) |
| Benchmark | **Deep Research Bench** — open-ended research reports with RACE grading and optional FACT citation checking; grading can be disabled | [Benchmark guide](benchmarks/deep-research-bench.md) |
| Benchmark | **SWE-Atlas QA** — codebase Q&A with host-side rubric grading; grading can be disabled; only the QA track is implemented | [Benchmark guide](benchmarks/swe-atlas-qa.md) |
| Benchmark | **SWE-bench Pro** — public issue-resolution split with pinned task scripts and parser | [Benchmark guide](benchmarks/swe-bench-pro.md) |
| Benchmark | **Toolathlon** — tool-use tasks over MCP servers that are local, public, or backed by Toolathlon's self-hosted applications (Canvas, poste.io, WooCommerce), and, given your account credentials, by third-party services; the `k8s` tasks are not supported | [Benchmark guide](benchmarks/toolathlon.md) |
| Tool sandbox and deployment | **Docker** — local containers managed through the Moby Go SDK | [Deployment configuration](configuration.md#deployment-configuration), [Docker implementation](implementation/docker.md) |
| Tool sandbox and deployment | **Kubernetes** — one pod per runtime, driven through `kubectl`; sandbox pods optionally under a RuntimeClass (gVisor, Kata), created through agent-sandbox `Sandbox` objects, or claimed from an agent-sandbox warm pool (weaker isolation); Terminal-Bench 2, SWE-bench Pro and Deep Research Bench with OpenClaw or Hermes in text mode | [Kubernetes deployment](configuration.md#kubernetes-deployment), [Kubernetes implementation](implementation/kubernetes.md), [cluster setup](../k8s/README.md) |
| Tool sandbox in CubeSandbox | **CubeSandbox** — one KVM microVM per sandbox, created from a template per task image, commands through envd; the harness and bridge on Docker or Kubernetes; tasks without task services (search, MCP); the sandbox measured only through the Cube-node exporter (`metrics_url`) | [Cube sandbox deployment](configuration.md#cube-sandbox-deployment), [CubeSandbox implementation](implementation/cube.md) |
| Tool bridge | **OpenClaw SSH** and **Hermes SSH** — managed Docker container or Kubernetes pod; harness-specific SSH adapters | [SSH bridge implementation](implementation/ssh-bridges.md) |
| Model service | **DeepSeek** — external endpoint | [Model backends](configuration.md#model-backends) |
| Model service | **SGLang** — external endpoint or one ARIES-managed host process per run | [Model backends](configuration.md#model-backends) |
| Model service | **OpenAI-compatible server** — external only, including vLLM, llama.cpp, gateways, and hosted endpoints | [Model backends](configuration.md#model-backends) |
| Model service | **Recorded replay** — `aries-replay` records a real endpoint's replies and serves them back with their original timing, so runs compared across sandboxes see the same model | [Recorded and replayed model output](configuration.md#recorded-and-replayed-model-output) |

Both harnesses and [LLM judges](configuration.md#judge-model-settings) support explicit
[model reasoning effort](configuration.md#reasoning-effort).
Available efforts and tool support depend on the model and API.

Image and dataset revisions are pinned in [versions.json](../configs/versions.json).
Runnable combinations are provided in [profiles/](../profiles/); benchmark setup,
judge settings, and credential requirements are documented in the
[configuration reference](configuration.md#benchmark-settings) and benchmark
guides above.

## Current limitations

- Each SSH bridge supports its corresponding harness. Crossed pairs are rejected
  before execution. Hermes requires `/bin/bash` in the task image; its bridge
  rejects Hermes's private `~/.hermes` file synchronization. OpenClaw requires
  `bin/aries-ssh-client` beside `bin/aries`. Both bridges require the matched Docker bridge image built with
  `make bridge-image`.
- On the Kubernetes backend, a task that executes as a non-root user, as
  SWE-bench Pro does, needs `setpriv` from `util-linux` in its image and a root container
  user for per-command UID/GID switching. The upstream SWE-bench Pro images
  provide both, so running it needs no extra step.
  Images need `/bin/sh`, and the bridge and derived Hermes images must be
  published to a registry the cluster pulls from; `make k8s-images` does that. See the
  [Kubernetes implementation](implementation/kubernetes.md).
- A sandbox claimed from a `warm_pool` is created before its task and receives
  the task's identity labels only after the claim, so its isolation is weaker
  than a per-task pod's, and the pool's waiting and replacement pods compete
  for the node. See
  [warm pools](implementation/kubernetes.md#warm-pools-and-their-weaker-isolation).
- Realtime mode is OpenClaw-only and needs a separate TTS credential. See the
  [realtime setup](configuration.md#realtime-openclaw-mode).
- External model servers are operated separately from ARIES. ARIES does not
  install SGLang or download model weights for managed runs. Endpoint checks
  verify access to the configured model; they do not establish support for every
  server-specific extension.
- SWE-bench Pro has additional image-architecture, isolation, and licensing
  requirements; consult its [benchmark guide](benchmarks/swe-bench-pro.md).
- Toolathlon's application-backed tasks need Toolathlon's own Canvas,
  poste.io and WooCommerce deployments running on the Docker host; consult its
  [benchmark guide](benchmarks/toolathlon.md).
- Measurement availability and deployment portability have known gaps described
  in the [design principles](design.md#measurement-meaning-and-current-gaps). These limits
  matter when comparing runs across implementations.

## Roadmap

Deployment providers beyond Docker, Kubernetes and CubeSandbox sandboxes are unimplemented. Shared bridge lifecycle and
deployment contracts accept explicit runtime placement and access settings;
a new provider must implement their execution, connectivity, and cleanup semantics
and be selected in composition wiring.

The [bridge service](design/bridge.md) hosts independent sessions with one sandbox
ID each and deployment-resolved endpoints. gRPC control and SSH clients are
unauthenticated; one service host key is retained for the SSH handshake.

E2B lifecycle semantics and a future E2B-compatible harness protocol are separate
from the internal gRPC control transport. No E2B wire compatibility is implemented
or verified. Current harness tool traffic retains its native SSH protocol; the
existing control API reserves, registers, looks up and releases borrowed
sandbox access.

See the [deployment contract](design/deployment.md),
[Docker implementation](implementation/docker.md),
[Kubernetes implementation](implementation/kubernetes.md),
[SSH bridge implementation](implementation/ssh-bridges.md) for current boundaries.
