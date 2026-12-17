# Experiment configuration

Start with the [quick start](quick-start.md) for a first run. This reference owns
profile field meanings, defaults, compatibility rules, and advanced examples.
The schema and validation live in [pkg/config](../pkg/config/config.go) and
[deployment normalization](../pkg/config/deployment.go); available implementations
are summarized in [supported implementations](supported.md).

## Profile structure

Start from a checked-in [profile](../profiles). JSON examples below are fragments
unless explicitly identified as complete files. Keep the remaining required
fields from your chosen profile.

| Field | Purpose |
| --- | --- |
| `name` | Experiment name used in run identity. |
| `versions_file` | Pinned benchmark repositories and harness images. |
| `overrides_file` | Optional resource/deadline overrides; `""` disables loading. |
| `benchmark` | Benchmark type, checkout root, selected task occurrences, and supported evaluator options. |
| `harness` | Agent implementation, mode, placement, and optional tool/model settings. |
| `sandbox.deployment` | Task runtime placement. |
| `bridge` | Paired tool adapter, managed deployment, and optional raw evidence retention. |
| `runtime` | Model service backend and external/managed ownership. |
| `model` | Served model ID, endpoint, and credential environment-variable name. |
| `execution` | Concurrency, looping, or arrival schedule. |
| `output_dir` | Private run output root; defaults to `runs`. |

`versions_file`, nonempty `overrides_file`, and managed SGLang's `config.file`
resolve relative to the profile. Run from the repository root for checked-in
profiles: benchmark roots, output paths, and arrival trace paths use the working
directory. Profiles reject unknown fields and trailing JSON; there is no merge
or inheritance layer. Never put credential values in profile JSON.

## Resource and timeout overrides

The five-task profile additionally references
`configs/runtime-overrides.json` relative to the profile. Its sparse
`harness_resources` and `agent_sandbox_resources` blocks apply only to their
respective containers and may specify different CPU and memory limits. A fresh
evaluation sandbox, such as SWE-bench Pro's, uses the task's own resources.

- In `harness_resources`, an omitted or zero `cpu` or `memory_mb` is unlimited.
- In `agent_sandbox_resources`, an omitted `cpu` or `memory_mb` keeps the task's
  declared value, and a zero one is unlimited.

Neither block inherits from the other.

The independent `agent_timeout_seconds` field changes only the agent deadline.
The independent `verifier_timeout_floor_seconds` field raises a Terminal-Bench
task's evaluation budget to at least that many seconds and never lowers one.
It covers the entire verifier command, including dependency installation and
test execution, and leaves the agent deadline unchanged. Some task test scripts
exhaust a short declared budget while installing dependencies.

For example, an overrides file containing the following sets a 900-second
minimum verifier budget:

```json
{
  "verifier_timeout_floor_seconds": 900
}
```

Report the configured floor with benchmark results and use the same verifier
budget policy across compared runs.

Every checked-in profile explicitly contains `overrides_file`; the one-task
profile uses `""`, which disables override loading without opening a file.
Profiles and nonempty referenced override files reject unknown fields and
trailing JSON; there is no profile merge or inheritance layer. SGLang is the
exception only for its separate native launch configuration, described below.

### Paper-reproduction profiles

`profiles/experiments/` holds the twenty-task OpenClaw and Hermes profiles for
Terminal-Bench 2, SWE-Bench Pro, and Deep Research Bench used to reproduce the
paper. They run at concurrency 1 and share
`profiles/experiments/no-limits-overrides.json`, which sets `cpu` and
`memory_mb` to `0` in both `harness_resources` and `agent_sandbox_resources`,
so neither container has a CPU or memory limit, and sets
`agent_timeout_seconds` to 3600, a one-hour agent deadline. Run them from the
repository root, as with the other profiles.

The same directory holds two Codex SWE-Bench Pro profiles,
`codex-sbpro-subset20-deepseek-flash.json` and
`codex-sbpro-subset70-deepseek-flash.json`, with the same overrides. Their
tasks come from one fixed selection of the 731 public instance IDs at
the pinned dataset revision: the IDs are sorted, permuted with
`numpy.random.default_rng(42)`, and the 20-task subset is positions 1-20. The
70-task subset is positions 1-20 plus 24-73; positions 21-23 were smoke tasks
and stay excluded, so it starts with the 20-task subset, in order. Both
run deepseek-flash with sub-agents enabled (`max_concurrent` 5) and reasoning
effort `xhigh`. DeepSeek's own API has no Responses endpoint, so `base_url`
is a placeholder for a Responses-compatible proxy; see the
[Codex guide](codex.md).

## Deployment configuration

Checked-in profiles select harness identity and placement separately:

```json
{
  "harness": {
    "type": "hermes",
    "deployment": {
      "backend": "docker",
      "docker": { "socket": "/var/run/docker.sock" }
    }
  },
  "sandbox": {
    "deployment": {
      "backend": "docker",
      "docker": { "socket": "/var/run/docker.sock" }
    }
  },
  "bridge": {
    "type": "hermes-ssh",
    "mode": "managed",
    "deployment": { "backend": "docker" }
  }
}
```

This is a profile fragment; keep the benchmark, model, runtime, and other
settings from a complete checked-in profile. OpenClaw uses `harness.type:
"openclaw"` with `bridge.type: "openclaw-ssh"`. Hermes uses `hermes-ssh` or
`hermes-grpc`; the bridge type also selects the run's
[transport](design/bridge.md#transports). Pairing is checked independently
of placement.

The separate blocks express independent component placement, so the schema does
not require a future harness and sandbox to share a deployment implementation.
They do not establish support for mixed backends today. A heterogeneous setup
will also need compatible connectivity, identity, isolation, and cleanup semantics;
see the [deployment contract](design/deployment.md).

For Docker placement, both components must use the same local daemon. `socket`
accepts an absolute Unix socket path or `unix:///absolute/path`; normalization
cleans the path before comparing the two settings. Remote Docker endpoints are
rejected. Image preparation and resource monitoring use the selected socket.
The supported topology is native Linux Docker with one network and bridge service
per run. Every live sandbox has its own bridge session/listener and unique service
name, including repeated task IDs. Fresh evaluation sandboxes borrow the same
network. Effective network policy is `shared-egress`, recorded in run infrastructure;
benchmark `AllowNetwork` declarations remain metadata. Docker has no
network-per-task option. See the [bridge contract](design/bridge.md).

Compatibility normalization supplies Docker with `/var/run/docker.sock` for omitted
harness/sandbox deployment blocks. An omitted bridge mode becomes `managed`, and
an omitted bridge deployment becomes `docker`. Explicit `embedded` mode now
fails with a migration message; update it to `managed` and choose placement
explicitly. `external` remains unsupported. Legacy `sandbox.type: "docker"`
still maps to Docker deployment; conflicting explicit settings are rejected.

With Docker placement, `bridge.deployment.backend` is `docker`. Bridges run in a separate container
on the run network and use the same local daemon as the sandbox. Composition
supplies the required Docker socket mount explicitly; component labels do not
grant access. The harness and sandbox never receive that socket. The bridge has daemon authority
like Runner, even though each session's execution adapter validates one fixed target.

The bridge runtime runs `aries-bridge` from the same build as
`aries-ssh-client`. `make build` produces `bin/aries`, `bin/aries-bridge`,
and `bin/aries-ssh-client`. `make bridge-image` builds the Docker image
containing only `aries-bridge`, using `bridge.image` and `bridge.base_image`
from the version catalog. Runner stages `aries-ssh-client` into the OpenClaw
harness. Hermes uses the ARIES Hermes image for both SSH and gRPC; its gRPC
plugin is built into that image. The bridge container needs no SSH client.
For the Kubernetes backend, `make k8s-images` builds the bridge on
`bridge.kubernetes_base_image` instead, which supplies `kubectl`; bump it with
the Kubernetes version the pinned Invitro installs.
Image preparation uses the selected daemon. Checked-in Docker bridge examples
include [Hermes](../profiles/hermes-tb2-fix-git-deepseek.json),
[Hermes over gRPC](../profiles/hermes-tb2-fix-git-grpc-deepseek.json), and
[OpenClaw](../profiles/openclaw-tb2-fix-git-deepseek.json).

### Kubernetes deployment

`backend: "kubernetes"` places each runtime as a pod. ARIES reaches the cluster
through `kubectl` and the context it resolves. Harness, sandbox and bridge must
all select this backend and the same namespace; mixed compositions are rejected.

```json
{
  "harness": {
    "type": "hermes",
    "deployment": {
      "backend": "kubernetes",
      "kubernetes": { "namespace": "aries", "images": { "aries-local/hermes": "ghcr.io/hyscale-lab/aries-hermes" } }
    }
  },
  "sandbox": {
    "deployment": {
      "backend": "kubernetes",
      "kubernetes": { "namespace": "aries", "pod_cidr": "192.168.0.0/16", "service_cidr": "10.96.0.0/12" }
    }
  },
  "bridge": {
    "type": "hermes-ssh",
    "deployment": {
      "backend": "kubernetes",
      "kubernetes": { "namespace": "aries", "service_account": "aries-bridge", "images": { "aries-bridge": "ghcr.io/hyscale-lab/aries-bridge" } }
    }
  }
}
```

| Field | Applies to | Meaning |
| --- | --- | --- |
| `namespace` | all | Namespace for every pod and policy. Defaults to `aries`; must match across the three blocks. |
| `node_selector` | all | Labels a node must carry to host the pods, for example `{"loader-nodetype": "worker"}`. Unset leaves pods unpinned. |
| `pod_cidr`, `service_cidr` | sandbox | Cluster networks a network-allowed sandbox is kept off. Unset leaves that egress open. |
| `prometheus_url` | sandbox | Prometheus server that pod resource measurements are read from, reachable from where ARIES runs. Unset records measurements as unsupported. |
| `service_account` | bridge | Account the bridge pod uses to exec into sandbox pods. Defaults to `aries-bridge`. |
| `image_pull_secret` | all | Registry credential Secret in the namespace. |
| `images` | all | Maps an image ARIES builds locally to the reference the cluster pulls. A key without a tag maps the repository and keeps the requested tag. |

The cluster pulls images, so `aries setup` builds nothing for this backend: the
bridge image and the derived Hermes image must already be published;
`make k8s-images` builds and pushes both (see
[publishing the images](../k8s/README.md#3-publish-the-images-the-cluster-pulls)). Each
sandbox gets its own NetworkPolicy and the effective run policy is
`per-sandbox-policy`. Task images that need per-command UID/GID switching, such
as SWE-bench Pro, must start as root and provide `setpriv` from `util-linux`;
the upstream SWE-bench Pro images already do, so it needs no extra step.
Checked-in examples are
[Hermes](../profiles/kubernetes/hermes-tb2-fix-git-deepseek-k8s-pods.json),
[Hermes over gRPC](../profiles/kubernetes/hermes-tb2-fix-git-grpc-deepseek-k8s-pods.json), and
[OpenClaw](../profiles/kubernetes/openclaw-tb2-fix-git-deepseek-k8s-pods.json). See the
[Kubernetes implementation](implementation/kubernetes.md) for its constraints
and [`k8s/`](../k8s/README.md) for cluster setup.

### Apptainer placement

On a host where a normal user cannot run Docker, such as an HPC cluster,
harness, sandbox and bridge can all select Apptainer 1.5 or newer. The three
blocks must be identical:

```json
"deployment": {
  "backend": "apptainer",
  "apptainer": {
    "state_dir": "/scratch/users/me/aries/state",
    "image_dir": "/scratch/users/me/aries/images",
    "overlay_dir": "/tmp/aries-overlays",
    "images": { "aries-local/hermes:TAG": "/scratch/users/me/aries/hermes.sif" },
    "unenforced_limits": false
  }
}
```

`state_dir` holds each runtime's ownership record, environment files, logs and
the bridge's working directory. `image_dir` holds the images that `aries setup`
unpacks from the pinned references. `overlay_dir`, optional, holds each
runtime's writable layer; node-local disk is much faster than a parallel
filesystem, and `state_dir` is used when it is omitted. `images` maps an image
reference to a SIF prepared elsewhere, which setup unpacks instead of pulling:
Hermes runs an image derived with a Docker build, which Apptainer cannot
perform, so build it on a Docker host and convert it, as
[Apptainer images](implementation/apptainer.md#images) lists step by step, and
map its tag here; `aries setup` reports the tag it needs. ARIES runs the `apptainer` found on `PATH`.

Apptainer cannot enforce CPU or memory limits without cgroups v2. A runtime that
requests them, as every Terminal-Bench 2 task does, is refused unless
`unenforced_limits` is `true`; the limits are then not applied. Storage limits
are enforced with a fixed-size overlay. An Apptainer run uses an SSH bridge
(`hermes-grpc` is refused), needs `slirp4netns`, `nsenter` and `cat` on `PATH`,
and records the network policy `task-namespace`; `aries PROFILE` enters the
run's private namespace by itself and gives each task a namespace of its own, so
`execution.concurrency` can exceed 1. `state_dir` must leave room for a Unix
socket path of `<state_dir>/ns-<16 hex digits>/slirp.sock` within 107 bytes. Resources are measured from `/proc`, since there is no
cgroup per instance, and memory excludes the page cache. Package
installs inside the sandbox, such as a test script's `apt-get install`, need a
`fakeroot-sysv` command on `PATH` with `faked-sysv` beside it, built against a
glibc no newer than the task images'. See the
[Apptainer implementation](implementation/apptainer.md) for the topology and limits.

A checked-in [example](../profiles/apptainer/hermes-tb2-fix-git-apptainer.json)
runs Terminal-Bench 2 `fix-git` with Hermes against an OpenAI-compatible model
server. Replace its paths and its model address; use an address rather than a
name, and not the host's loopback, which a run's namespace cannot reach: an
external `model.base_url` on loopback is refused, as is one in `10.0.2.0/24` or
`10.0.3.0/24`, the address ranges of the run's and the tasks' own networks. A managed SGLang server runs in
the run's namespace, so its `model.base_url` may be `http` on `127.0.0.1` (or
`localhost`), and the `host` in its SGLang config must be `127.0.0.1` or
`0.0.0.0`: each task's harness reaches it through the task's gateway, which leads
to `127.0.0.1` only. Its `model.base_url` may instead name `10.0.2.100`, the
address of the run namespace itself, with the server's `host` `10.0.2.100` or
`0.0.0.0`; tasks reach that address directly. Another loopback address, `https` on
loopback, a host name in place of an address, or another `host` is refused
before the server starts. `aries setup` reports the Hermes tag to map if the example's is out of date.

Bridge addresses come from deployment resolution, not profile fields. Plaintext,
unauthenticated gRPC control and the harness-facing transport (SSH or gRPC)
use separate endpoints. Control has no TLS certificates or bearer tokens. Both
transports accept unauthenticated clients. SSH retains one in-memory service
host key for the handshake. No SSH client
keys or known-hosts files are staged. The shared service creates a dynamic listener
per sandbox and deployment resolves its harness-reachable endpoint. Runner
explicitly releases each sandbox session; run cleanup removes the service.
There are no leases or renewal timers. Control health alone does not establish
session readiness.

## Preparation and task selection

Running a profile automatically loads `configs/versions.json`, creates or
verifies the pinned Terminal-Bench checkout at `.cache/terminal-bench-2-1`, reads
each selected task's explicit Docker image tag from its `task.toml`, and pulls
only the configured harness image plus those selected images through the
Docker Go SDK for Docker placement. For Hermes it then builds the ARIES
Hermes image once. The image adds the pinned `hermes-otel` plugin, the ARIES
Hermes plugin, the seam patch, and the pinned `hermes.grpcio` Python runtime.
Preparation
happens before the run directory is created, a managed runtime is started,
model weights load, an external endpoint is contacted, or task work is
admitted. The Terminal-Bench Git revision and exact tag-pinned OpenClaw image
remain in `configs/versions.json`, alongside the pinned Hermes image,
`hermes.otel_plugin` (repository, release, and 40-character revision), and
`hermes.grpcio` (`1.81.1`). Task image digests are not duplicated there.
Preparation is safe to repeat and refuses to replace a checkout at another
revision.

For an optional prewarm, `setup` performs only profile/backend validation and
the same benchmark/image preparation. It does not contact an external model
service, start managed SGLang, load model weights, create a run directory, or
admit tasks:

```sh
make setup
make setup PROFILE=profiles/openclaw-tb2-five-deepseek.json
make setup PROFILE=profiles/openclaw-tb2-fix-git-sglang.json
```

The normal Make workflow is direct run:

```sh
make run
make run PROFILE=profiles/openclaw-tb2-five-deepseek.json
```

To run another subset from the pinned revision, copy either profile and replace
`benchmark.tasks` with the desired task directory names. ARIES preserves the
listed order and repeated entries. Set positive `execution.concurrency` to
bound parallel occurrences. Add a positive Go duration such as `"30m"` as
`execution.loop_duration` to repeat the list until admissions close; admitted
work is always drained. ARIES loads each task's explicit tagged image directly from that
task's `task.toml`; no version-catalog or Go code change is required.

## Replay task arrivals

An arrival trace schedules task occurrences at offsets from the start of task
scheduling, after benchmark/image preparation and model preflight. Scheduling
happens outside the harness, so it works with any benchmark, harness, and mode
listed in [supported implementations](supported.md). Keep the rest of an
existing profile unchanged.

For example, save this trace as `.cache/arrivals.json` (create `.cache` first):

```json
{
  "trace_id": "fix-git-replay",
  "base_rate_per_min": 1.0,
  "arrivals": [
    {"t": 0, "traj": "fix-git"},
    {"t": 60, "traj": "fix-git"},
    {"t": 180, "traj": "fix-git"}
  ]
}
```

`trace_id` is optional descriptive metadata. `base_rate_per_min` is the positive
reference rate. Each `t` is an offset in seconds, not a delay from the previous
entry; `traj` is the exact logical task ID from `benchmark.tasks`. Selected
offsets must be zero or positive and fit Go's `time.Duration` after scaling. The
trace must contain at least one arrival. Extra metadata fields are accepted in
the trace; the experiment profile still rejects unknown fields.

Copy the one-task profile, replace its `execution` block, and set
`benchmark.tasks` as follows (these are profile fragments):

```sh
cp profiles/openclaw-tb2-fix-git-deepseek.json .cache/arrival-demo.json
```

```json
{
  "execution": {
    "concurrency": 3,
    "arrivals_file": ".cache/arrivals.json",
    "arrival_rate_per_min": 2.0
  },
  "benchmark": {
    "tasks": ["fix-git", "fix-git", "fix-git"]
  }
}
```

Keep the other fields from the copied profile. From the repository root, after
configuring the model credential in [model backends](#model-backends), run:

```sh
./bin/aries .cache/arrival-demo.json
```

Relative `arrivals_file` paths resolve from the command's working directory,
not the profile directory. The copied profile's `../configs/versions.json`
continues to resolve relative to `.cache/arrival-demo.json`. Both
`arrivals_file` and a finite, positive `arrival_rate_per_min` must be set
together; omit `loop_duration` because a trace cannot be combined with looping.

The scheduler uses `offset = t * base_rate_per_min / arrival_rate_per_min`.
The example therefore schedules three independent `fix-git` occurrences at
0, 30, and 90 seconds. It replays the supplied offsets; it does not generate a
Poisson stream or guarantee a measured throughput of two tasks per minute.
For each task, its k-th occurrence in `benchmark.tasks` selects its k-th entry
in trace file order. Missing occurrences fail the run; unused trace entries
are ignored. Selected occurrences are then sorted by scaled offset, preserving
profile order for ties. This schedule order determines occurrence IDs and
result order, regardless of completion order.

`execution.concurrency` still caps active occurrences, including evaluation
and cleanup. A full pool delays admission and can make later arrivals overdue;
they run as capacity becomes available instead of being dropped. Choose enough
capacity for the intended overlap (three guarantees a free slot for each
arrival in this example). Cancellation stops further admissions and drains
admitted work through lifecycle cleanup.

Each task's `started_at` in `run-result.json` records when its Runner task
lifecycle began, after occurrence construction, observer startup, and task
loading, but before sandbox startup. It is neither the planned arrival time
nor the first model request time. Starts can be delayed by capacity or setup;
scheduling is not a hard realtime guarantee. Trace contents are loaded during
`run` after model preflight, so `setup` alone does not validate them.

## Model backends

`runtime.mode` states whether ARIES owns a model-server process: an `external`
endpoint is validated but never started, configured, or stopped, and a
`managed` process is owned for the run. `runtime.backend` names the kind of
service behind the endpoint, which selects the preflight and the provider each
harness renders; it is not a runtime ARIES prepares. The supported combinations
are:

| Backend | Mode | `runtime.config` | Process owner |
| --- | --- | --- | --- |
| `deepseek` | `external` | Must be omitted | DeepSeek |
| `sglang` | `external` | Optional `file` accepted but ignored | User |
| `sglang` | `managed` | `file`, `executable`, `startup_timeout`, `stop_timeout` | ARIES |
| `openai` | `external` | Must be omitted | User |

DeepSeek and `openai` are external only. SGLang supports both modes.

HTTP model endpoints are a trusted-local exception. The checked-in HTTP
examples use the non-secret `unused-local-token` placeholder and are suitable
only when the endpoint and network are under your control. Never send a real
API key over HTTP; use an HTTPS endpoint for a remote or credentialed service.
This is an operator requirement: current URL validation does not enforce
locality. See the [transport-policy gap](implementation/model-runtime.md#implementation-gap-http-transport-policy).

### Reasoning effort

Set `model.reasoning_effort` to control the harness model in OpenClaw, Hermes,
or Codex. For example, add `"reasoning_effort": "low"` to the existing `model` block.
Use `"off"` (or the OpenAI spelling `"none"`) to disable reasoning.

| Backend | Explicit values | Request mapping |
| --- | --- | --- |
| `openai`, `sglang` | `off`, `none`, `minimal`, `low`, `medium`, `high`, `xhigh`, `max` | Chat Completions `reasoning_effort` (Codex: Responses `reasoning.effort`); `off` becomes `none` |
| `deepseek` | `off`, `none`, `low`, `high`, `max` | `thinking.type` disables/enables thinking; enabled requests include the exact effort |

Model support varies: accepting a profile does not prove that an endpoint supports
that effort. ARIES does not silently translate one enabled effort into another.
DeepSeek's noncanonical effort aliases are rejected. Explicit settings conflict
with `thinking`, `reasoning`, or `reasoning_effort` in `harness.hermes.extra_body`.

Omitting the field preserves existing harness behavior. OpenClaw asks its Gateway
for thinking off for the official DeepSeek Flash/V4 models; Hermes and Codex leave
reasoning to their native/provider defaults. Set the field explicitly for comparable
runs. The generated private `openclaw.json`, Hermes `config.yaml`, or Codex
`config.toml` records the request configuration; it does not prove the provider
honored it.

This field controls the main agent model, including voice-transcribed tasks and
OpenClaw realtime agent consultations. `harness.realtime.reasoning_effort` remains
the separate Talk setting. Configure judge reasoning independently under
`benchmark.judge.reasoning_effort`; FACT settings remain unchanged.

OpenClaw and Hermes use Chat Completions. GPT-6 Luna supports tool calls on
that API only with `none`; reasoning with tools requires the Responses API, which
Codex uses.
See the [OpenAI model documentation](https://developers.openai.com/api/docs/models/gpt-6-luna)
and [DeepSeek thinking guide](https://api-docs.deepseek.com/guides/thinking_mode/).

### External DeepSeek

The checked-in DeepSeek profile uses:

```json
{
  "runtime": {
    "backend": "deepseek",
    "mode": "external"
  },
  "model": {
    "base_url": "https://api.deepseek.com",
    "api_key_env": "DEEPSEEK_API_KEY",
    "id": "deepseek-flash",
    "reasoning_effort": "low"
  }
}
```

Do not add a `runtime.config` object for DeepSeek. ARIES performs model
preflight and configures OpenClaw, but it does not manage the remote service.

The preferred source for `./bin/aries` is the ignored repository-root file
`DEEPSEEK_API.key`:

```sh
umask 077
read -r -s -p "DeepSeek API key: " aries_key; printf '\n'
printf '%s\n' "$aries_key" > DEEPSEEK_API.key
unset aries_key
chmod 600 DEEPSEEK_API.key
```

The file must be a current-user-owned, regular, non-symlink file with owner
read access, no group or world permissions, and one nonempty line. Modes `0400`
and `0600` are both valid. ARIES never writes the value to JSON, logs, Docker
metadata, or results.

If that repository-local file is unavailable, including when the binary is
installed elsewhere, ARIES reads `DEEPSEEK_API_KEY` from the environment. If a
repository-local file exists but is invalid, ARIES fails closed rather than
falling back.

This file convenience is not limited to a DeepSeek-backed harness: it also
applies whenever a benchmark's `judge` block is genuinely official DeepSeek
(`provider: "deepseek"`, `base_url: "https://api.deepseek.com"`, and a
supported model), even if `runtime.backend` is `sglang` — e.g. SWE-Atlas QA's
`profiles/openclaw-sweatlasqa-smoke1-sglang.json`, which runs its agent
against a local SGLang server but grades with a DeepSeek judge. Any other
credential (SGLang's own `api_key_env`, for instance) is always read from the
environment regardless.

Use the model ID in the checked-in profile or one accepted by the selected
backend and returned by its catalog. Preflight requires an exact match; a model
alias is not inferred from a similar name. The [DeepSeek preflight](../internal/app/preflight.go)
defines ARIES's accepted IDs. Provider availability is checked at run time.

### External SGLang

External SGLang is started and configured by the user. The checked-in profile
references `configs/sglang/qwen3-8b-local.yaml`, which can be passed to SGLang's
native `--config` option. ARIES does not read that file in external mode; it
checks the configured endpoint and served model. Native YAML and GPU topology
validation apply only to [managed SGLang](#managed-sglang).

Copy the profile before changing its endpoint:

```sh
mkdir -p .cache
cp profiles/openclaw-tb2-fix-git-sglang.json \
  .cache/openclaw-tb2-fix-git-sglang.json
```

Replace `model.base_url` in the copy with an endpoint ending exactly in `/v1`.
The checked-in `sglang.local` hostname is a placeholder: the configured
hostname or address must resolve and be reachable from both the ARIES host and
OpenClaw containers. Use HTTP only for a trusted local endpoint with the
non-secret placeholder below; use HTTPS for a remote or credentialed service.

The checked-in profile uses the following external runtime and model settings:

```json
{
  "runtime": {
    "backend": "sglang",
    "mode": "external",
    "config": {
      "file": "../configs/sglang/qwen3-8b-local.yaml"
    }
  },
  "model": {
    "base_url": "http://sglang.local:30000/v1",
    "api_key_env": "SGLANG_API_KEY",
    "id": "Qwen/Qwen3-8B"
  }
}
```

External SGLang mode needs no `runtime.config`. An optional `config.file` is
accepted for existing profiles but is not read or validated; `executable`,
`startup_timeout`, and `stop_timeout` are rejected because ARIES does not own
that process. Start SGLang separately; for example, this exposes GPU0 to the
server:

```sh
CUDA_VISIBLE_DEVICES=0 /absolute/path/to/venv/bin/python \
  -m sglang.launch_server \
  --config configs/sglang/qwen3-8b-local.yaml
```

In the shell that runs ARIES, set the environment variable named by
`model.api_key_env`. An unauthenticated endpoint still needs a nonempty
placeholder because OpenClaw and model preflight require the configured
credential:

```sh
export SGLANG_API_KEY=unused-local-token
./bin/aries .cache/openclaw-tb2-fix-git-sglang.json
```

### External OpenAI-compatible server

`runtime.backend: "openai"` accepts any server that speaks the OpenAI chat
completions API and lists its models at `/v1/models`: vLLM, `llama.cpp`, a
gateway, or a hosted endpoint. ARIES never starts, configures, or stops the
server. Before the run it makes one bounded `/v1/models` request and confirms
that `model.id` is served. `runtime.config` must be omitted.

The checked-in profile targets a vLLM server:

```json
{
  "runtime": {
    "backend": "openai",
    "mode": "external"
  },
  "model": {
    "base_url": "http://vllm.local:8000/v1",
    "api_key_env": "VLLM_API_KEY",
    "id": "Qwen/Qwen3.6-35B-A3B-FP8"
  }
}
```

Create a local copy:

```sh
mkdir -p .cache
cp profiles/hermes-tb2-fix-git-vllm.json .cache/hermes-tb2-fix-git-vllm.json
```

In the copy, set `model.base_url` to an endpoint that ends exactly in
`/v1` and `model.id` to the name the server reports. The checked-in
`http://vllm.local:8000/v1` value is a trusted-local placeholder; the address
must resolve from the ARIES host and from the harness containers. Use HTTPS for
a remote or credentialed server. Start the server yourself, for example:

```sh
vllm serve Qwen/Qwen3.6-35B-A3B-FP8 --port 8000 \
  --served-model-name Qwen/Qwen3.6-35B-A3B-FP8
```

For this trusted-local HTTP example, use the non-secret placeholder credential:

```sh
export VLLM_API_KEY=unused-local-token
./bin/aries .cache/hermes-tb2-fix-git-vllm.json
```

Hermes has no `sglang` or plain `openai` provider, so for both backends ARIES
renders Hermes's generic `custom` provider, which routes to `model.base_url`.
OpenClaw receives the server as a `models.providers` entry named `aries`.

### Managed SGLang

To let ARIES own one SGLang process for the entire profile run, use the
following runtime and model settings in the copied profile:

```json
{
  "runtime": {
    "backend": "sglang",
    "mode": "managed",
    "config": {
      "file": "../configs/sglang/qwen3-8b-local.yaml",
      "executable": "/absolute/path/to/venv/bin/python",
      "startup_timeout": "15m",
      "stop_timeout": "1m",
      "gpu_indices": [0]
    }
  },
  "model": {
    "base_url": "http://sglang.local:30000/v1",
    "api_key_env": "SGLANG_API_KEY",
    "id": "Qwen/Qwen3-8B"
  }
}
```

`file`, `executable`, `startup_timeout`, and `stop_timeout` are required. `file` is resolved
relative to the profile, `executable` must identify the Python executable from
the SGLang environment, and both timeout values must be positive Go durations.
`model.base_url` must use the YAML port and end exactly in `/v1`;
`model.id` must equal the YAML `served-model-name`; and `model.api_key_env`
names the environment variable read by ARIES and rendered into OpenClaw.

ARIES passes the native YAML file to SGLang unchanged. It checks the endpoint
settings and GPU topology it consumes, while SGLang validates its other options.
Use full names for these checked fields: for example, `tensor-parallel-size`,
`pipeline-parallel-size`, `data-parallel-size`, and `expert-parallel-size`.
Aliases such as `tp-size` or `tp`, and abbreviations of checked fields, are
rejected before startup so native execution and GPU measurement cannot disagree
because they read different spellings of the same setting.
ARIES also rejects option keys containing `=`. Scalar values and list items
starting with `-` must be numeric, so they cannot introduce command-line options
that override the checked settings.
Negative numeric values such as `chunked-prefill-size: -1` pass through for
SGLang to validate; endpoint and GPU topology limits remain enforced by ARIES.
For example, `enable-metrics`, quantization, context length, memory settings, and
parser options use SGLang's own configuration and defaults.

`runtime.config.gpu_indices` is optional and valid only for managed SGLang.
For YAML `device: cuda`, ARIES derives the number of local workers from the
tensor, pipeline, and multi-node topology and selects physical devices
`[0, ..., N-1]` when the field is omitted.
Ordinary data parallelism replicates workers; DP attention, expert, MoE data,
and attention-context parallelism partition the TP workers instead. An
explicit list must contain exactly `N` unique, non-negative indices. ARIES uses
the resolved list for both the child's `CUDA_VISIBLE_DEVICES` and NVIDIA
sampling. An unsupported or inconsistent topology fails before runtime or
monitor side effects.

Do not start `sglang.launch_server` separately in this mode. ARIES passes the
referenced YAML using the exact arguments
`-m sglang.launch_server --config <file>`, waits up to `startup_timeout` for
`/health`, and then requires exact model discovery at `/v1/models`. It retains
the child output in mode-0600 `sglang/stdout.log` and `sglang/stderr.log`, stops
the process group after all admitted tasks drain, and uses `stop_timeout` as
the graceful TERM budget before forced cleanup.

The configured credential variable is available to ARIES and OpenClaw but is
removed from the managed SGLang child's environment:

```sh
export SGLANG_API_KEY=unused-local-token
./bin/aries .cache/openclaw-tb2-fix-git-sglang.json
```

ARIES does not install SGLang or models or configure the network path shared by
the host and containers.

## Harness settings

The Hermes profile is the same run with a different harness, so it needs the
[DeepSeek credential](#external-deepseek) and no extra setup:

```sh
./bin/aries profiles/hermes-tb2-fix-git-deepseek.json
```

Hermes supports text, [voice-transcribe](voice_mode.md), and
[voice-frontend](#voice-frontend-mode). For Docker,
preparation builds the ARIES Hermes image from the pinned upstream image, with
`hermes-otel`, the ARIES Hermes plugin, pinned `grpcio`, and the file-tool
seam. The first build needs GitHub and PyPI access. Hermes older than 0.21
fails the image build. For Kubernetes, publish the same recipe before a run;
[image publishing](../k8s/README.md#3-publish-the-images-the-cluster-pulls)
builds and pushes it. The same image serves `hermes-ssh` and `hermes-grpc`.
Hermes is paired
with `bridge.type: "hermes-ssh"` or `"hermes-grpc"`; a crossed pair with
OpenClaw is rejected before the run starts. Hermes issues every tool call as `bash -c`,
so the task image must provide `/bin/bash`. On SSH, its `~/.hermes` file sync is refused by
the bridge to keep the evaluated sandbox free of harness scaffold and
credentials; Hermes logs one `file_sync: sync failed` warning and continues.
On gRPC, Hermes uses the in-process ARIES Hermes plugin. The rendered
`config.yaml` gives the plugin its bridge address at
`plugins.entries.aries.settings.grpc_target`. The plugin syncs nothing; see
[Hermes over gRPC](implementation/harnesses.md#hermes-over-grpc). The `-grpc`
profiles are copies of Hermes SSH profiles with only `bridge.type` and `name`
changed. The Terminal-Bench 2 one needs the same setup as above:

```sh
./bin/aries profiles/hermes-tb2-fix-git-grpc-deepseek.json
```

`hermes-sbpro-smoke1-grpc-deepseek.json` and `hermes-drb-smoke1-grpc-deepseek.json`
need the setup of their benchmark guides:
[SWE-bench Pro](benchmarks/swe-bench-pro.md) and
[Deep Research Bench](benchmarks/deep-research-bench.md). The same three
benchmarks have Kubernetes `-grpc` profiles in `profiles/kubernetes/`, beside
the Hermes SSH ones.

Hermes reserves environment names beginning with `API_SERVER_` for its Gateway.
Do not use them as `model.api_key_env` or MCP `secret_env` source names. MCP
child environment names may still use that prefix with a different source.

Artifacts land under `<run>/<task>/harness/`: the redacted `config.yaml`, the
native Gateway's `gateway-output.txt`, `session-outcome.json`, `container.log`, and the
exported message-level trajectory at `telemetry/sessions.jsonl`, and
`telemetry/otel-spans.jsonl`: tool, model, and API spans with call IDs and wall-clock
start/end times. An image without the plugin leaves no spans file.

### Hermes context window, compaction, and request extra body

Three optional profile blocks reach the rendered Hermes `config.yaml`.
Compaction and request extra body are Hermes-only. Codex also accepts
`model.context_length`, and DSH accepts `model.context_length` and
`model.max_tokens`. Omitting these settings preserves native defaults.

- `model.context_length`, `model.max_tokens`, and `model.temperature` set the
  window Hermes's compressor reasons about and the request sampling.
  Temperature (including `0.0`) requires the `sglang` or `openai` backend;
  ARIES places it in the custom provider's request `extra_body`, because the
  request body carries the configured temperature explicitly.
  Setting both `model.temperature` and `harness.hermes.extra_body.temperature`
  is rejected. Native DeepSeek temperature is unsupported by this path.
- `harness.compaction.threshold_tokens` is an absolute compaction trigger.
  Hermes applies it after its 64K minimum and its 75% floor for windows under
  512K, so it is the one knob that gives an exact trigger on a large window.
  `harness.compaction.enabled: false` turns compaction off.
- `harness.hermes.extra_body` is a non-empty JSON object. ARIES writes it as
  the `extra_body` of one `custom_providers` entry, and Hermes merges it into
  every chat request. Hermes performs that merge only for its `custom`
  provider, so the block requires the `sglang` or `openai` backend. It sits
  under `harness.hermes` because it is a Hermes escape hatch with no meaning
  for another harness, whereas compaction is a general harness setting.

Hermes expands `${NAME}` references in its configuration from the container
environment. ARIES exports `ARIES_RUN_ID` and `ARIES_TASK_ID` into the Hermes
container, and those two are the only references `harness.hermes.extra_body`
may carry. The object is also rejected when any field at any depth is named
like a credential, such as `api_key`, `authorization`, or `token`: it is
written into the retained `config.yaml` and sent with every request, and model
keys stay out of JSON profiles. Its checked-in HTTP endpoint is intended only
for trusted local use with the non-secret placeholder shown below; use HTTPS
for a remote or credentialed server. The checked-in profile compacts at 65,536
tokens and tags every request with the task through the OpenAI `user` field:

```json
{
  "harness": {
    "type": "hermes",
    "compaction": {
      "enabled": true,
      "threshold_tokens": 65536
    },
    "hermes": {
      "extra_body": {
        "chat_template_kwargs": {
          "preserve_thinking": true
        },
        "user": "${ARIES_RUN_ID}-${ARIES_TASK_ID}"
      }
    }
  },
  "model": {
    "base_url": "http://vllm.local:8000/v1",
    "api_key_env": "VLLM_API_KEY",
    "id": "Qwen/Qwen3.6-35B-A3B-FP8",
    "context_length": 262144,
    "max_tokens": 32768,
    "temperature": 1.0
  }
}
```

```sh
export VLLM_API_KEY=unused-local-token
./bin/aries profiles/hermes-tb2-fix-git-vllm-compaction.json
```

The supported Hermes image is pinned to `v2026.8.31`. Its native Gateway and
absolute compaction threshold are validated together; older image pins are not
covered by this execution path. The rendered `config.yaml` under
`<run>/<task>/harness/` shows the selected settings.
The Gateway reads `agent.max_turns`; `agent_timeout_seconds` in the overrides
file also bounds the wall-clock wait for the run.

### DeepSeek Harness (DSH)

The [DSH profile](../profiles/dsh-tb2-fix-git-deepseek.json) uses the same
[DeepSeek credential setup](#external-deepseek):

```sh
./bin/aries setup profiles/dsh-tb2-fix-git-deepseek.json
./bin/aries profiles/dsh-tb2-fix-git-deepseek.json
```

DSH supports text-agent mode and native subagents on Docker only. Kubernetes
and Apptainer placement are not supported. It is paired with
`bridge.type: "dsh-ssh"`; a crossed harness/bridge pair is rejected before
execution. The task image must provide Linux glibc, `sh`, `tar`, and Bash.

`aries setup` builds the DSH harness and bridge images using the pinned
`dsh.image` and `dsh.version` in `configs/versions.json`. The bridge image
includes the helper archive required inside task containers; `make bridge-image`
alone does not prepare it. See the
[DSH SSH bridge](implementation/ssh-bridges.md#dsh-ssh-bridge) for details.

`harness.subagents.enabled` defaults to true; false removes delegation tools.
`model.context_length` and `model.max_tokens` override DSH's model metadata;
choose values supported by the served model. With the native DeepSeek provider,
`model.reasoning_effort` accepts `off`/`none`, `low`, `high`, or `max`.
Omitting these model settings preserves DSH's native defaults.

The following fragment illustrates the supported settings.

```json
{
  "harness": {
    "type": "dsh",
    "subagents": {
      "enabled": true
    }
  },
  "bridge": {
    "type": "dsh-ssh"
  },
  "runtime": {
    "backend": "deepseek",
    "mode": "external"
  },
  "model": {
    "base_url": "https://api.deepseek.com",
    "api_key_env": "DEEPSEEK_API_KEY",
    "id": "deepseek-flash",
    "context_length": 262144,
    "max_tokens": 32768,
    "reasoning_effort": "high"
  }
}
```

With `runtime.backend: "deepseek"`, DSH uses DeepSeek's Anthropic-compatible
Messages API. ARIES converts `model.base_url` values `https://api.deepseek.com`
and `https://api.deepseek.com/v1` to `https://api.deepseek.com/anthropic` in
DSH's configuration. DSH then sends requests to
`https://api.deepseek.com/anthropic/v1/messages`, using the DeepSeek model and
API key. Custom DeepSeek base URLs are passed through unchanged and must
support the Messages API: for example, `https://proxy.example/anthropic`
must serve `POST /anthropic/v1/messages`.

For an OpenAI-compatible local model server, use `runtime.backend: "openai"`
or `"sglang"` with `runtime.mode: "external"`. Set `model.base_url` to a
Docker-reachable `/v1` endpoint and `model.id` to the server's model ID. Omit
`model.reasoning_effort`, which this DSH integration supports only for DeepSeek.

Artifacts land under `<run>/<task>/harness/`: the redacted `config.json`,
headless output in `events.jsonl`, `stderr.log`, timing in `outcome.json`, and
native root/child trajectories under `sessions/`. See the
[implementation](implementation/harnesses.md#deepseek-harness-dsh) for private
state, task-container isolation and evidence limits.

### Realtime OpenClaw mode

OpenClaw uses text-agent mode when `harness.mode` is omitted. Set
`harness.mode: "realtime"` to deliver the same task instruction through a
realtime voice session. The checked-in realtime profile does this already.
Keep the configured DeepSeek key file from the text setup and provide the
separate TTS credential named by the realtime profile through a secret manager
or interactive shell, then verify it is nonempty:

```sh
export OPENAI_API_KEY
test -n "${OPENAI_API_KEY:-}"
./bin/aries profiles/openclaw-tb2-fix-git-realtime-deepseek.json
```

This run can incur charges from both the configured model provider and the TTS
provider. The realtime profile keeps model and TTS credentials separate;
neither belongs in profile JSON.

### Portable plugins

`harness.plugins` gives the agent extra skills and MCP servers from plugin
packages in the [Agent Plugins 1.0.0](https://agent-plugins.org) format: a
`plugin.json` manifest, Agent Skills under `skills/<name>/SKILL.md`, and MCP
servers in `mcp.json`. The same entries work with OpenClaw and Hermes; each
harness receives the skills and servers in its own configuration. On OpenClaw,
which ARIES runs in sandbox mode, the agent sees each skill's name and
description but cannot open its body; Hermes reads skill bodies with its skill
tools. The version catalog pins each package, and the profile selects it by
name:

```json
"plugins": {
  "memory-notes": {
    "repository_url": "https://github.com/example/memory-notes",
    "revision": "0123456789abcdef0123456789abcdef01234567",
    "subdirectory": "plugin"
  },
  "local-tools": { "path": "../plugins/local-tools" }
}
```

```json
"harness": {
  "type": "hermes",
  "plugins": [
    { "name": "memory-notes", "secret_env": { "NOTES_API_KEY": "MY_NOTES_API_KEY" } },
    { "name": "local-tools" }
  ]
}
```

- A catalog entry is either a Git repository at a 40-character revision, with
  the package optionally in a `subdirectory`, or a local `path` resolved
  against the versions file. The catalog name must equal the manifest's
  `name`.
- Preparation (`aries setup`, and the start of every run) checks out each
  pinned repository under `.cache/plugins/` and validates every selected
  package; a `subdirectory` that a symbolic link takes out of the checkout is
  refused. Every task of a run stages the package as the run's preparation
  read it. Where the specification lets a client skip an invalid skill or MCP
  server, ARIES rejects the package: a run must not silently lack part of a
  selected plugin. An unknown manifest field is ignored, as the specification
  requires, and reported in the run log and `plugins.json`.
- `secret_env` maps environment variables of the package's command servers to
  host variables, as for `harness.mcp_servers`, except that it may not set
  `PATH`, which is not a credential and belongs in the server's `env` in
  `mcp.json`. Credentials never
  belong in `mcp.json`: a `${...}` reference other than `${PLUGIN_ROOT}` and
  `${PLUGIN_DATA}` is refused, and so is a header named like a credential.
- A package (at most 4096 files, 4096 directories and 32 MiB) is copied into every harness
  container at task start, empty directories included; its data directory
  (`${PLUGIN_DATA}`) starts empty for each task occurrence and is removed with
  it, so no state carries from one task to the next, including state a plugin
  would keep across its own updates elsewhere. An MCP command is either a `./` path
  to an executable file in the package or a bare name that the harness finds
  as it finds any server's command: one of the harness image (OpenClaw's has
  `node` and `npx` but no `uvx`), or one in a package directory that the
  server's `env` puts on `PATH`. Once the harness is ready, and before the
  agent starts, the harness itself must complete an MCP handshake with every
  command server, starting it as it will for the agent (`openclaw mcp probe`,
  `hermes mcp test`); otherwise the harness start fails with the harness's
  account of the failure. A URL server is not probed. A server's `cwd` must be a directory
  of the package or a path under `${PLUGIN_DATA}`, which is created empty.
- A server named like one in `harness.mcp_servers` or another plugin is
  refused.

`<run>/<task>/harness/plugins.json` records each package's pin, content hash,
staged size, skills, servers, and anything ignored in its manifest. The mechanics and the differences between
harnesses are in [portable plugins](implementation/harnesses.md#portable-plugins).

### Voice-frontend mode

`harness.mode: "voice-frontend"` puts qwen-audio-agent's realtime voice
frontend in front of Hermes, OpenClaw, or Codex; see [voice modes](voice_mode.md#voice-frontend)
for what each condition measures. It runs on the Docker backend only, and
preparation derives an image for the harness that adds the catalog's
`qwen_audio_agent` npm release (for Codex also Node and `codex-acp`; see the
[Codex guide](codex.md#voice-frontend-mode)). Set `model.reasoning_effort`
explicitly: over ACP, OpenClaw cannot receive a per-request thinking level and
Codex's adapter sends `medium` when none is set.

```json
"harness": {
  "type": "hermes",
  "mode": "voice-frontend",
  "voice_frontend": {
    "condition": "delegated",
    "frontend": { "provider": "openai", "model": "gpt-realtime-2.1", "api_key_env": "OPENAI_API_KEY" },
    "tts": { "provider": "openai", "model": "gpt-4o-mini-tts", "voice": "alloy" },
    "listen_after": "2m",
    "quiet_duration": "5s"
  }
}
```

| Field | Meaning |
| --- | --- |
| `condition` | `delegated` (default): the frontend hears the task and delegates to Hermes. `frontend-direct`: the frontend calls the task's MCP tools itself and no agent runs. `backend-direct`: the text instruction goes to Hermes as a Gateway Task, bypassing the frontend (control; needs a text instruction). |
| `frontend.provider` | `openai` or `dashscope`. The default key variable is `OPENAI_API_KEY` or `DASHSCOPE_API_KEY`. |
| `frontend.model` | For `openai`, only `gpt-realtime-2.1`: other models get no audio input or function calling in the pinned release, so they are rejected. For `dashscope`, a model in the pinned catalog (default `qwen-audio-3.1-realtime-plus`); `qwen-audio-3.1-live` delegates natively and cannot call frontend tools, so it is rejected for `frontend-direct`. |
| `frontend.base_url`, `frontend.voice` | Optional realtime endpoint (`ws`/`wss`) and output voice. Model, base URL and voice must be single-line values without apostrophes. |
| `frontend.instructions` | Replaces the frontend persona, for a benchmark that prescribes a system prompt. |
| `tts` | Synthesizes the text instruction of a task without recorded audio, like the other voice modes. |
| `listen_after` | How long the session continues after the instruction audio ends (default 2m). The agent timeout bounds the whole session. |
| `quiet_duration` | Silence that ends the session once nothing is playing and every delegated Task is final and announced (default 5s). |

The frontend key, the TTS key, and the model key are separate; none belongs in
profile JSON. Benchmarks whose tasks are recorded speech check in their own
profiles for this mode.

## Benchmark settings

`benchmark.type`, `root`, and `tasks` select the benchmark, checkout, and task
occurrences. Pins come from `versions_file`. Keep evaluator-specific settings in
these guides:

- Terminal-Bench 2 uses pinned task metadata for images and verifier budgets;
  see [overrides](#resource-and-timeout-overrides).
- [Deep Research Bench](benchmarks/deep-research-bench.md) requires an environment
  image with its research services. An omitted `judge` reuses the harness model identity;
  optional `fact` configures citation checking.
- [SWE-Atlas QA](benchmarks/swe-atlas-qa.md) requires a `judge` block, which can
  explicitly disable grading. It rejects `environment` and `fact`.
- [SWE-bench Pro](benchmarks/swe-bench-pro.md) derives environments from dataset
  rows and uses its pinned evaluator in a fresh sandbox from the task image, so
  `agent_sandbox_resources` overrides do not apply to evaluation. It rejects
  `environment`, `judge`, and `fact`.
- [Toolathlon](benchmarks/toolathlon.md) requires `environment.image` (Toolathlon's
  task image) and a harness with an MCP client, Hermes or OpenClaw. The adapter
  adds its gateway to the harness's MCP servers, so `harness.mcp_servers` may
  not name `toolathlon`.
  Tasks backed by Toolathlon's self-hosted applications or by a third-party
  account share state outside the sandbox, so they load only at
  `execution.concurrency` 1. The optional `toolathlon` block sets the gateway
  port, the application host, `max_steps`, which Toolathlon records in its task
  bundle but which does not bound the agent, and `credentials_env` and
  `credential_files_env`, which map the token fields and key files of the
  account-backed tasks to environment variables; the profile names variables,
  never values.

### Judge model settings

`benchmark.judge` embeds the same model settings as the main `model` block.
It additionally declares its own `provider` and optional `enabled` switch:

```json
"judge": {
  "provider": "deepseek",
  "base_url": "https://api.deepseek.com",
  "api_key_env": "DEEPSEEK_API_KEY",
  "id": "deepseek-flash",
  "reasoning_effort": "low"
}
```

**Migration:** rename `judge.model` to `judge.id` in existing profiles. The old
field is rejected. Checked-in profiles use explicit low judge reasoning effort;
other omitted generation settings retain benchmark defaults.

- `reasoning_effort` uses the same [values and provider mapping](#reasoning-effort)
  as the harness model and reaches the judge's Chat Completions request.
- `temperature` and `max_tokens` override benchmark request defaults. Endpoint
  support remains model-dependent. `context_length` is rejected because judges
  do not manage a conversation context window.
- With omitted settings, Deep Research Bench sends temperature zero, while
  SWE-Atlas QA retains its output-token limit of 2048. Explicit enabled reasoning
  suppresses Deep Research Bench's implicit temperature; an explicit temperature
  is forwarded as requested.
- An omitted Deep Research Bench judge block reuses only the main model's
  identity and credential reference, preserving benchmark generation defaults.
  Configure judge generation settings explicitly; SWE-Atlas QA still requires
  a judge block. `enabled: false` requires all other judge fields to be absent.

FACT retains its separate schema, including its `model` field and Jina settings.
Changing the main agent's generation settings does not change FACT requests.

## Other harness and evidence options

- `harness.web_search` and `harness.subagents`: see the
  [research benchmark guide](benchmarks/deep-research-bench.md#web-search-and-fetch).
- `harness.mcp_servers`: see [MCP configuration and boundaries](implementation/harnesses.md#model-context-protocol-mcp).
- `harness.plugins`: see [portable plugins](#portable-plugins).
- `harness.voice_transcribe`: see the [voice guide](voice_mode.md).
- `harness.codex.executable`: the pinned static Codex CLI, relative to the
  profile; required for `harness.type: "codex"`, which pairs with
  `bridge.type: "codex-ssh"` and the Docker deployment backend. `versions.codex`
  pins its image and CLI version.
  See the [Codex guide](codex.md).
- `bridge.retain_raw_log`: defaults to false. Enabling it retains sensitive,
  replayable tool-call input in `<transport>_raw.log` (`ssh_raw.log` or
  `grpc_raw.log`); see [run artifacts](run-results.md#bridge-evidence).
