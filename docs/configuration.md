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
- In `agent_sandbox_resources`, an omitted `cpu`, `memory_mb` or `storage_mb`
  keeps the task's declared value, and a zero one is unlimited. `storage_mb` is
  the sandbox's disk limit, which `harness_resources` does not accept. Docker
  enforces it only on XFS mounted with project quotas, and fails the sandbox
  otherwise; Kubernetes enforces it by evicting a pod that exceeds it. Set it to
  `0` to compare the two on a node whose Docker storage is not on XFS.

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

### Tool sandbox comparison profiles

`profiles/comparison/fixed-2cpu-4gib-overrides.json` gives the harness and the
agent sandbox 2 CPUs and 4 GiB each, removes the sandbox's disk limit, and sets
a one-hour agent deadline, so runs compared across deployment backends get the
same resources. The disk limit is removed because Docker cannot enforce one
unless its storage is on XFS with project quotas, and giving it such storage
through a loopback file would slow its disk I/O against the Kubernetes runs.

### Microbenchmark profiles

`benchmarks/microbench/` holds five Terminal-Bench-format tasks that each
isolate one cost of running an agent against a tool sandbox: no tool call, one
call, ten calls, one CPU-bound call, and one call with 64 KB of output (see its
[README](../benchmarks/microbench/README.md)). The profiles
`profiles/comparison/{openclaw,hermes}-microbench-{docker,k8s}.json` run all
five with the comparison resources above.

ARIES loads such tasks only from a clean checkout at a pinned revision, so
`make microbench` packs the committed tasks into `.cache/microbench` as a git
repository with a fixed author, date and message. Its commit hash depends only
on the tasks' contents, and `configs/microbench-versions.json` pins it; a test
fails when a task changes without the pin. That file is otherwise a copy of
`configs/versions.json`, which another test keeps in step.

Measurements are run as experiment campaigns with `scripts/experiment/run.py`.
It drives the tools below on every worker, keeps each campaign's runs,
provenance and report in `experiments/<experiment>/results/`, and lets you resume and mark runs (see
[experiments](experiments.md)). The rest of this section describes those tools,
which you can also run by hand on one node.

The profiles point the model at `aries-replay` and Prometheus through the
placeholders `replay.local` and `prometheus.local`.
`scripts/microbench/run.sh` fills them in, starts `aries-replay`, and runs a
profile repeatedly, listing each run in `.cache/microbench-runs/manifest.tsv`:

```sh
make build microbench
scripts/microbench/run.sh --harness openclaw --backend docker --mode record --warm \
  --address <this node's IP> --prometheus <Prometheus URL>
scripts/microbench/run.sh --harness openclaw --backend k8s --mode replay --runs 10 --warm \
  --address <this node's IP> --prometheus <Prometheus URL>
python3 scripts/microbench/analyze.py
```

Record once per harness against the real model, then replay on every backend.
Record with `--warm` when replaying with it: each task then runs cold and warm
during the recording too, so the warm run's requests are recorded as the model
answered them, not served the cold run's replies (see
[recorded and replayed model output](#recorded-and-replayed-model-output)).

#### Recording, keeping, decoding and replaying

1. **Record** on the node, with the model's real API key in `DEEPSEEK_API_KEY`
   or `DEEPSEEK_API.key`. A recording appends to
   `.cache/microbench-replay/<harness>/recordings.jsonl`, so move an older one
   aside first:

   ```sh
   mv .cache/microbench-replay/openclaw/recordings.jsonl{,.old}
   scripts/microbench/run.sh --harness openclaw --backend docker --mode record --warm \
     --address <this node's IP> --prometheus <Prometheus URL>
   ```

   Check that every task was solved and that the request log
   (`.cache/microbench-replay/<harness>/requests-docker-record-*.jsonl`) shows
   status 200 throughout.

2. **Keep a copy** off the node, which a cluster's end would otherwise lose:

   ```sh
   rsync -a <user>@<node>:aries/.cache/microbench-replay/ .cache/microbench-replay/
   ```

3. **Decode** it into a readable report: per task, every turn of the cold and
   the warm run, with what the harness sent, the model's reasoning, its text,
   its tool calls and its timing:

   ```sh
   python3 scripts/microbench/decode_recordings.py \
     .cache/microbench-replay/openclaw/recordings.jsonl -o openclaw-recordings.md
   ```

   `--full` adds each request's complete message list, system prompt included.

4. **Replay** on every backend from the same file, copied back to a node if it
   was recorded elsewhere. Replay with `--warm` to match a warm recording:

   ```sh
   scripts/microbench/run.sh --harness openclaw --backend docker --mode replay --runs 5 --warm \
     --address <this node's IP> --prometheus <Prometheus URL>
   ```

   Every request should be a hit: the request log's lines all have
   `"hit": true`, and the `occurrence` they were served from alternates
   between the cold run's and the warm run's.
`--warm` runs each task twice on one harness and sandbox, as in [cold and warm
starts](#cold-and-warm-starts), so one run gives both measurements;
`--sequential` turns the parallel start off. Each run's variant
(`cold-parallel`, `warm-parallel`, `cold-sequential` or `warm-sequential`) is
listed in the manifest, and Kubernetes pods are pinned to the node `run.sh`
runs on. `--tasks` runs a subset. The native baselines,
`scripts/baseline/{openclaw,hermes}_native.py`, take `--warm` and `--tasks` too.

`analyze.py` reports the cold run, the first request on a fresh harness and
sandbox, from the first start-up step to its response, and with `--warm` the
warm run, the same task again on the same harness and sandbox. It splits the
cold start-up into provisioning and harness preparation and start. It splits
each run into three parts:

- **model time:** how long a request offering tools was open;
- **tool execution:** as the harness timed it, from Hermes's tool spans or
  OpenClaw's session log, the transport to the sandbox included;
- **harness logic:** the rest.

It writes one row per task run to `tasks.csv` and prints means, with the
Kubernetes minus Docker difference.

### Paper-reproduction profiles

`profiles/experiments/` holds the twenty-task OpenClaw and Hermes profiles for
Terminal-Bench 2, SWE-Bench Pro, and Deep Research Bench used to reproduce the
paper. They run at concurrency 1 and share
`profiles/experiments/no-limits-overrides.json`, which sets `cpu` and
`memory_mb` to `0` in both `harness_resources` and `agent_sandbox_resources`,
so neither container has a CPU or memory limit, and sets
`agent_timeout_seconds` to 3600, a one-hour agent deadline. Run them from the
repository root, as with the other profiles.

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
"openclaw"` with `bridge.type: "openclaw-ssh"`. Pairing is checked independently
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
`sandbox.deployment.docker.prometheus_url` reads the run's measurements from
Prometheus and the ARIES chart's cAdvisor instead of the Docker stats API, the
way the Kubernetes backend is measured; see
[Docker observation](implementation/docker.md#removal-and-observation).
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

The bridge runtime runs `aries-bridge` from the same build as `aries-ssh-client`.
`make build` produces both alongside Runner. `make bridge-image` builds the Docker
image containing only `aries-bridge`, using `bridge.image` and `bridge.base_image`
from the version catalog. Runner stages the separate `aries-ssh-client` binary
directly into the OpenClaw harness; the bridge container does not need that client.
For the Kubernetes backend, `make k8s-images` builds the bridge on
`bridge.kubernetes_base_image` instead, which supplies `kubectl`; bump it with
the Kubernetes version the vHive pinned in `k8s/create-cluster.sh` installs. On that backend the
requested tag also carries the last commit that changed the bridge, such as
`aries-bridge:v1-0123456789ab`, so a cluster never runs a bridge built from
other code and commits that leave the bridge alone keep the tag; see
[publishing the images](../k8s/README.md#3-publish-the-images-the-cluster-pulls).
A Docker run needs no such tag: it rebuilds the bridge image whenever its
contents change.
Image preparation uses the selected daemon. Checked-in Docker bridge examples
include [Hermes](../profiles/hermes-tb2-fix-git-deepseek.json) and
[OpenClaw](../profiles/openclaw-tb2-fix-git-deepseek.json).

### Kubernetes deployment

`backend: "kubernetes"` places each runtime as a pod. ARIES reaches the cluster
through `kubectl` and the context it resolves. Harness, sandbox and bridge must
all select this backend and the same namespace; the only mixed composition is a
[Cube sandbox](#cube-sandbox-deployment).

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
| `node_selector` | all | Labels a node must carry to host the pods, for example `{"aries/role": "worker"}`, which `k8s/create-cluster.sh` sets on its workers. Unset leaves pods unpinned. |
| `pod_cidr`, `service_cidr` | sandbox | Cluster networks a network-allowed sandbox is kept off. Unset leaves that egress open. |
| `prometheus_url` | sandbox | Prometheus server that pod resource measurements are read from, reachable from where ARIES runs. Unset records measurements as unsupported. |
| `service_account` | bridge | Account the bridge pod uses to exec into sandbox pods. Defaults to `aries-bridge`. |
| `runtime_class` | sandbox | RuntimeClass sandbox pods run under, such as `gvisor` or `kata`, which `k8s/create-cluster.sh --sandbox-runtimes` installs. Unset keeps the node's default runtime (runc). Harness and bridge pods always use the default. |
| `agent_sandbox` | sandbox | `true` creates each sandbox as an [agent-sandbox](https://github.com/kubernetes-sigs/agent-sandbox) `Sandbox`, whose controller creates the pod, instead of creating the pod directly. Needs the agent-sandbox controller on the cluster. |
| `warm_pool` | sandbox | With `agent_sandbox`, the number of ready pods a run-owned warm pool keeps per distinct sandbox pod spec; the run readies each task's pool before its first task, and each sandbox is then claimed from it. Pooled pods exist before their task and get its identity afterwards, a weaker isolation described in the [Kubernetes implementation](implementation/kubernetes.md#warm-pools-and-their-weaker-isolation). Unset or 0 creates each sandbox. |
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
[Hermes](../profiles/kubernetes/hermes-tb2-fix-git-deepseek-k8s-pods.json) and
[OpenClaw](../profiles/kubernetes/openclaw-tb2-fix-git-deepseek-k8s-pods.json). See the
[Kubernetes implementation](implementation/kubernetes.md) for its constraints
and [`k8s/`](../k8s/README.md) for cluster setup.

### Cube sandbox deployment

`sandbox.deployment.backend: "cube"` runs each tool sandbox as a CubeSandbox
microVM, while the harness and bridge stay on Docker or Kubernetes and must use
the same backend. Run-wide settings then belong to `harness.deployment`: the
Kubernetes namespace, and `prometheus_url` for measuring the harness and bridge.

| Field | Meaning |
| --- | --- |
| `api_url` | The Cube API, such as `http://cube-host:3000`. Required. |
| `proxy_address` | CubeProxy's `host:port`, through which commands reach each sandbox's envd. Defaults to the API's host on port 443. |
| `ca_file` | The root CA CubeProxy's certificate chains to, on the runner. Required; the bridge receives its contents. |
| `templates` | Each task image mapped to a Cube template alias or ID. Required for every task image. A template fixes CPU and memory, which must equal the requested sandbox resources. |
| `timeout_seconds` | Cube's own lifetime for a sandbox, a backstop if ARIES fails to remove one. Defaults to 86400. |
| `metrics_url` | `scripts/testbed/cube-exporter.py`'s `/metrics` on the Cube node, such as `http://cube-host:9464/metrics`. Optional; without it the sandboxes are not measured. |

The effective network policy is `cube-egress`, Cube's own. A task that
declares search or MCP services is refused. The bridge image must include the
Cube execution backend. See the
[CubeSandbox implementation](implementation/cube.md) for templates and limits.

Bridge addresses come from deployment resolution, not profile fields. Plaintext,
unauthenticated gRPC control and harness-facing SSH use separate endpoints.
Control has no TLS certificates or bearer tokens. SSH accepts unauthenticated
clients, retaining one in-memory service host key for the handshake. No SSH client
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
Docker Go SDK for Docker placement. For Hermes it then builds, once, the local image that adds the
`hermes-otel` plugin pinned by `hermes.otel_plugin`. For OpenClaw with
`openclaw.provider_plugins` (npm packages at exact versions), it builds, once,
the local image with those plugins installed; see
[OpenClaw provider plugins](implementation/harnesses.md#openclaw-provider-plugins).
On Kubernetes, a derived harness image must already be on the nodes or in a
registry the cluster pulls from. Preparation
happens before the run directory is created, a managed runtime is started,
model weights load, an external endpoint is contacted, or task work is
admitted. The Terminal-Bench Git revision and exact tag-pinned OpenClaw image
remain in `configs/versions.json`, alongside the tag-pinned Hermes image and
the `hermes-otel` plugin's repository, release, and 40-character revision; task
image digests are not duplicated there.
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

## Cold and warm starts

Two `execution` settings change how each task's harness starts, for measuring
start-up and warm latency:

```json
"execution": {
  "concurrency": 1,
  "parallel_start": false,
  "warmup": {}
}
```

By default ARIES creates the harness's container or pod while the sandbox
starts; the configuration that names the sandbox is still staged once the
bridge registers it. That saves the harness's creation time where it overlaps
the sandbox's start, most on Kubernetes. `"parallel_start": false` creates the
harness only after the bridge registers the sandbox, one step after another.

The harness reads, once at launch, the SSH address its tool calls go to
(Hermes's `TERMINAL_SSH_HOST` and `TERMINAL_SSH_PORT`, for example), and the
sandbox's working directory. So ARIES reserves the sandbox and its bridge
endpoint first: the bridge opens the sandbox's SSH listener before the
sandbox exists, and the harness launches while the sandbox starts. The bridge
holds back connections until it registers the started, sanitized sandbox, so
nothing reaches the sandbox before then. A task image that names no working
directory has it probed once per run, after the run's infrastructure starts,
by starting and removing a sandbox from it; an image whose probe fails falls
back to creating the harness alongside the sandbox and launching it after
registration.

`warmup`, when present, runs a warm-up through the started harness before the
task, as its own conversation. By default the warm-up is the task itself, once:
a cold run on the fresh harness and sandbox, then the task again as the warm
run, on the same harness and sandbox, so the task must give the same result
when run twice. An `instruction` replaces the task's own; `stable`, `tolerance`
and `max` repeat it until the last `stable` warm-ups (default 1) took times
within `tolerance` (default 0.05) of their median, or `max` (default 1) have
run. A failed warm-up fails the task's harness.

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

Set `model.reasoning_effort` to control the harness model in either OpenClaw or
Hermes. For example, add `"reasoning_effort": "low"` to the existing `model` block.
Use `"off"` (or the OpenAI spelling `"none"`) to disable reasoning.

| Backend | Explicit values | Request mapping |
| --- | --- | --- |
| `openai`, `sglang` | `off`, `none`, `minimal`, `low`, `medium`, `high`, `xhigh`, `max` | Chat Completions `reasoning_effort`; `off` becomes `none` |
| `deepseek` | `off`, `none`, `low`, `high`, `max` | `thinking.type` disables/enables thinking; enabled requests include the exact effort |

Model support varies: accepting a profile does not prove that an endpoint supports
that effort. ARIES does not silently translate one enabled effort into another.
DeepSeek's noncanonical effort aliases are rejected. Explicit settings conflict
with `thinking`, `reasoning`, or `reasoning_effort` in `harness.hermes.extra_body`.

Omitting the field preserves existing harness behavior. OpenClaw asks its Gateway
for thinking off for the official DeepSeek Flash/V4 models; Hermes leaves reasoning
to its native/provider defaults. Set the field explicitly for comparable runs.
The generated private `openclaw.json` or Hermes `config.yaml` records the request
configuration; it does not prove the provider honored it.

This field controls the main agent model, including voice-transcribed tasks and
OpenClaw realtime agent consultations. `harness.realtime.reasoning_effort` remains
the separate Talk setting. Configure judge reasoning independently under
`benchmark.judge.reasoning_effort`; FACT settings remain unchanged.

Both harnesses currently use Chat Completions. GPT-6 Luna supports tool calls on
that API only with `none`; reasoning with tools requires Responses API support.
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

### Recorded and replayed model output

To compare tool sandboxes, every run should see the same model output and the
same model latency. `bin/aries-replay` is an OpenAI-compatible server that
does this in two steps.

1. **Record.** It forwards each request to a real endpoint unchanged, returns
   the reply as it arrives, and stores it with the time each part arrived:

   ```sh
   ./bin/aries-replay -mode record -upstream https://api.deepseek.com \
     -store recordings.jsonl -log record-requests.jsonl
   ```

2. **Replay.** It answers from the store without contacting a model:

   ```sh
   ./bin/aries-replay -mode replay -store recordings.jsonl -log replay-requests.jsonl
   ```

   `-pace recorded`, the default, sends each part of a reply at the offset it
   arrived at when recorded, so the model's latency is reproduced. `-pace none`
   answers at once, leaving only the harness and the sandbox.

Point the profile at it with the `openai` backend and the upstream's model ID,
for example:

```json
"runtime": { "backend": "openai", "mode": "external" },
"model": {
  "base_url": "http://<runner address>:8090/v1",
  "api_key_env": "DEEPSEEK_API_KEY",
  "id": "deepseek-flash",
  "reasoning_effort": "low"
}
```

The address must be reachable from the harness containers or pods: on a
cluster, the runner node's own IP. In record mode the harness's API key is
passed through to the upstream and is never stored; in replay mode any value
works. Set `reasoning_effort` explicitly: OpenClaw picks a DeepSeek-specific
default only when the base URL is DeepSeek's own. Hermes renders its generic
`custom` provider for this backend rather than its DeepSeek one, so compare
replayed runs with replayed runs, recording included.

A reply is found by the conversation it belongs to and how far that
conversation has progressed, not by the whole request, because tool output
differs slightly between sandboxes. The key is a hash of the first user message
(the task instruction, with digit runs folded so a timestamp does not split
it), the number of assistant turns so far, and the number of tools offered.
OpenClaw prefixes the message with the date, such as `[Mon 2026-11-02 14:31
UTC]`; replay matches that weekday against all seven, so a recording serves
runs on any day.
Every successful reply is stored with an `occurrence`, numbering the
recordings of its key from 1, and with the request the harness sent, which
only [the decoder](#recording-keeping-decoding-and-replaying) reads. A task run
twice on one harness, cold then warm, sends the same requests twice, and the
model may answer them differently; replay serves the nth request for a key
with the nth recording, and starts again from the first for the next
repetition, so each repetition replays the cold and the warm run as recorded.
This assumes every repetition sends the same requests in the same order, as a
replayed run does when its replies match. An error reply is recorded, for reading, but never
served: a request the provider rejected, such as Hermes's session-title
request asking DeepSeek for a `response_format` it does not offer, is
answered in replay with the successful retry that followed it, so the harness
does not retry. Of recordings made before
occurrences existed, the first per key is served. A request with no recording
gets `404`, which fails the task visibly. If the agent takes a different path
from the recording, as it may when a tool's output really differs, replay can
only serve the recorded turn, so treat a replayed task whose outcome differs
from its recording's as suspect.

Each line of the `-log` file is one request: `received_at`, `first_byte_ms`,
`duration_ms`, status, sizes, the key, the occurrence it was stored as or
served from and, in replay mode, whether it was a hit. That is the model's share of a task's latency.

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

Hermes supports text and [voice-transcribe](voice_mode.md). Preparation builds
a local image from the pinned upstream one with only the `hermes-otel` plugin
added, once per machine (the first build needs GitHub and PyPI access and takes
about 20 seconds), and Hermes runs it. It is paired
with `bridge.type: "hermes-ssh"`; the two values must match, and a crossed pair
is rejected before the run starts. Hermes issues every tool call as `bash -c`,
so the task image must provide `/bin/bash`. Its `~/.hermes` file sync is refused by
the bridge to keep the evaluated sandbox free of harness scaffold and
credentials; Hermes logs one `file_sync: sync failed` warning and continues.

Hermes reserves environment names beginning with `API_SERVER_` for its Gateway.
Do not use them as `model.api_key_env` or MCP `secret_env` source names. MCP
child environment names may still use that prefix with a different source.

Artifacts land under `<run>/<task>/harness/`: the redacted `config.yaml`, the
native Gateway's `gateway-output.txt`, `session-outcome.json`, `container.log`, and the
exported message-level trajectory at `telemetry/sessions.jsonl`, and
`telemetry/otel-spans.jsonl`: tool, model, and API spans with call IDs and wall-clock
start/end times. An image without the plugin leaves no spans file.

### Hermes context window, compaction, and request extra body

Three optional profile blocks reach the rendered Hermes `config.yaml`. Each is
Hermes-only and is rejected under another harness. A profile without them
renders the same file as before.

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
- `harness.voice_transcribe`: see the [voice guide](voice_mode.md).
- `bridge.retain_raw_log`: defaults to false. Enabling it retains sensitive,
  replayable SSH input; see [run artifacts](run-results.md#bridge-evidence).
