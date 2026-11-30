# Sandbox backends: report

2026-11-30. Phases 0, 1, 3 (CubeSandbox) and 4 (the cold and warm campaign)
are done. Phase 2 (OpenSandbox) is on hold.

## Summary

- **agent-sandbox, gVisor and Kata work in ARIES.** Both harnesses completed
  every task on all nine Kubernetes setups: 90 of 90 task runs succeeded,
  scored 1, and were confirmed isolated and cleaned up.
- **agent-sandbox adds nothing to start-up** over a plain pod. gVisor adds
  nothing at start; Kata adds about 4 s to boot its VM.
- **A warm pool brings every sandbox start down to 1.8 s on every runtime,**
  hiding Kata's VM boot. ARIES now readies a run's pools before its first task,
  because a claim on a pool with no ready pod gets a slower pod of its own.
  Pooled sandboxes are less isolated than per-task ones (see
  [Warm pools](#warm-pools)).
- **End to end, the sandbox setup hardly matters.** In the cold and warm
  campaign, every setup's cold latency is within about 1 s of the plain pod's,
  because the sandbox starts while the harness does (12 s for Hermes, 56 s for
  OpenClaw). A warm pool's faster start therefore never reaches the user.
  gVisor and Kata cost time per tool call instead: 60–70 ms for OpenClaw and
  140–150 ms for Hermes (see [Phase 4](#phase-4-cold-and-warm-campaign)).
- **gVisor and Kata must be measured at pod level.** cAdvisor reports zero or
  nothing for their container, so a per-container reading shows a busy
  sandbox as idle.
- **CubeSandbox works in ARIES** (Phase 3, [its own report](../cube/report.md)).
  Each sandbox is a KVM microVM restored from a snapshot, with the harness and
  bridge left on Kubernetes. A sandbox starts in 0.29 s instead of 2.7 s, but
  start-up is unchanged because the harness start hides it. Each tool call is
  230–400 ms faster, from envd's HTTP exec against `kubectl exec`, and the
  time after the answer is 4.3–4.6 s shorter. An idle microVM costs 8–9% of a
  core, against 1–2% for a pod.
- **OpenSandbox fits neither harness.** Its command API has no stdin, and both
  harnesses send stdin; its output is text, so binary output is corrupted.

## Set-up

| | |
| --- | --- |
| Nodes | Five Emulab d430: Xeon E5-2630 v3, SMT and turbo off, clock pinned at 2.4 GHz |
| Cluster | Kubernetes 1.35.3, containerd 2.2.3, Calico; one control plane, one runner (monitoring), two workers |
| CubeSandbox | v0.8.0 on a fifth, standalone node, with XFS (reflink) at `/data/cubelet` |
| gVisor | `runsc` release-20261116.0, RuntimeClass `gvisor` |
| Kata | 4.4.0, the Rust shim with QEMU, RuntimeClass `kata` |
| agent-sandbox | v1.0.12 with extensions (`SandboxTemplate`, `SandboxWarmPool`, `SandboxClaim`) |
| OpenSandbox | Server 1.2.1 on Docker 29.8.2, execd `release-1.2.1`, with an API key |
| Image | `python:3.12.12-slim-bookworm` |
| Resources | Phase 0: 1 CPU, 1 GiB per sandbox. Phase 1: 2 CPUs, 4 GiB per harness and sandbox (`profiles/comparison/fixed-2cpu-4gib-overrides.json`) |

All Kubernetes measurements ran on one worker, `node-002`.

## Phase 0: each backend without ARIES

`phase0/probe.py` drives Docker, plain pods and agent-sandbox through the
`docker` and `kubectl` command-line tools; `phase0/probe_api.py` drives
CubeSandbox through the E2B SDK and envd's process API, and OpenSandbox
through its REST API and execd.

### Fit

The probe checks what ARIES's bridge needs from a sandbox
(`phase0/checks.jsonl`).

| Backend | Exact argv | Binary stdin | Binary stdout | stdout/stderr split | Exit code | Upload / download | Missing file distinct | Gone after delete |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Docker | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| Pod: runc, gVisor, Kata | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ |
| agent-sandbox: runc, gVisor, Kata | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ | ✓ | ✓, with a foreground delete |
| CubeSandbox | ✓ via envd `Process.Start` | ✓ | ✓ natively; the Python SDK decodes to text | ✓ | ✓ | ✓ | ✓ | ✓ |
| OpenSandbox | ✓ (execd ≥ 1.2) | **✗ none** | **✗** JSON text; `\xff` becomes U+FFFD | ✓ | ✓ | ✓ | ✓ | ✓ |

In every backend, cancelling closes the transport and leaves the command
running, which is what ARIES's contract states.

- **agent-sandbox's delete is not forced.** kubectl's default background
  cascade returns once the Sandbox object is gone, while the pod is still
  terminating. A foreground cascade returns after the pod is gone, and the
  containers had left the node 0.8–1.0 s earlier, as with a plain pod delete.
- **OpenSandbox reports a sandbox Running before execd listens,** so a client
  must wait for execd's `/ping`. Its upload needs the metadata as a file part.
- **A CubeSandbox template must keep a process running.** With the image's
  default `python3`, envd becomes unreachable. The v0.8.0 CLI also embeds no
  envd, so it is passed with `--envd-path`.
- **Inside the sandbox,** gVisor hides the cgroup limit files, and Kata gives
  the guest 2 vCPUs for a 1-CPU limit.

### Latency

Each round creates a sandbox, runs a first `echo`, runs ten more and deletes
it; 50 rounds per backend and concurrency, with no failures
(`phase0/latency.jsonl`).

![Time to create a usable sandbox, p50 and p95, at concurrency 1 and 10](figures/phase0-create.png)

At concurrency 10, the Kubernetes pods and Sandboxes are a rerun without a warm
pool present (`phase0/latency-k8s-c10-nopool.jsonl`). In the first run, a pool
of 12 sandboxes at 1 CPU each held 12 of the worker's 16 CPUs, new sandboxes
queued behind those requests, and the p95 reached 59–141 s. The pool claim's
own p95 of 8 s at concurrency 10 is the same queueing.

![Exec of one echo and delete time, median at concurrency 1](figures/phase0-exec-delete.png)

agent-sandbox's delete here is kubectl's background cascade, which returns when
only the Sandbox object is gone.

- **Create times compare across backends:** every client waits until the
  sandbox is usable. CubeSandbox restores a snapshotted microVM faster than
  `docker run` starts a container.
- **Exec times compare only within a client.** The command-line tools pay a
  process start per call (`docker` about 140 ms, `kubectl` about 165 ms);
  CubeSandbox and OpenSandbox are called through their HTTP APIs from the probe's own process. Phase 1 measures exec
  through ARIES itself.
- **A plain runc pod takes 3.2 s to delete,** against about 1 s under gVisor or
  Kata: `sleep` ignores SIGTERM, so the kubelet waits out the grace period.

## Phase 1: agent-sandbox, gVisor, Kata and warm pools in ARIES

### What changed

New fields under `sandbox.deployment.kubernetes`:

| Field | Effect |
| --- | --- |
| `runtime_class` | Sandbox pods run under that RuntimeClass, such as `gvisor` or `kata` |
| `agent_sandbox` | Each sandbox is an agent-sandbox `Sandbox`, whose controller makes the pod from exactly the pod ARIES would otherwise create |
| `warm_pool` | With `agent_sandbox`, each sandbox is claimed from a run-owned pool keeping that many ready pods per pod spec |

Exec, transfer, the start gate, the task's NetworkPolicy and the bridge's
target checks are otherwise unchanged.

### Results

Hermes and OpenClaw each replayed the five microbenchmark tasks once, with a
warm-up conversation, on every setup (`phase1/tasks.tsv`). All 90 task runs
succeeded, scored 1, and were confirmed isolated and cleaned up; no pods,
Sandboxes, claims, pools, templates, policies, Services, VMs or gVisor
processes were left afterwards.

![Sandbox start and cleanup in ARIES, per runtime and mode](figures/phase1-lifecycle.png)

With a warm pool, the first task of a run was a cold claim in these replays,
and the rest were warm. ARIES now readies the pool before the first task (see
[Warm pools](#warm-pools)).

![A warm pool's first and later claims against creating each sandbox](figures/phase1-warm-pool.png)

![mb-cpu's sandbox peak memory and CPU, per runtime and mode](figures/phase1-resources.png)

The figures' numbers are in `phase1/tasks.tsv`;
`scripts/microbench/plot_sandbox.py` draws them from there and from
`phase0/`.

- **Sandbox start** is the ARIES phase from creating the sandbox's NetworkPolicy
  to a running, validated sandbox. Its 1.8 s floor is ARIES's own work around
  the claim: the policy, the claim, labelling, two validations and the start
  gate, each a `kubectl` call.
- **The sandbox's memory under gVisor and Kata** includes the runtime's own:
  gVisor's Sentry (about 27 MiB against runc's 8 MiB) and Kata's VM (about
  335 MiB). In a separate one-core busy-loop test, cAdvisor read gVisor's pod
  at 1.00 cores against runc's 0.98.
- **Cleanup** is longest for runc, whose `sleep` waits out the 1 s grace
  period; a warm-pool claim's foreground delete adds its claim and Sandbox.
- **mb-cpu's pooled gVisor and Kata peaks above 100%** come from a few
  samples; their busy median is 128% and 114%, against 100% for runc. The
  campaign (Phase 4) finds such peaks in every setup, the plain pod included,
  so they come from one-second sampling, not from pooling.

### Measuring gVisor and Kata

gVisor runs its Sentry, and Kata its VM, in the pod sandbox cgroup, and
cAdvisor reports zero or nothing for the container itself. Under a one-core
busy loop, the container series read zero (gVisor) or were absent (Kata),
while the pod sandbox series read 0.97 cores for both. ARIES therefore reads a pod under a RuntimeClass from its pod
sandbox cgroup, and keeps the container series for harness, bridge and runc
pods.

### Warm pools

In the Phase 1 replays a pool was created on the first claim of a pod spec in
a run, as a `SandboxTemplate` and a `SandboxWarmPool`. That claim was cold. A
claim on a pool with no ready pod doesn't wait for it: agent-sandbox makes the
claim a pod of its own about 2 s later, while the pool's pod keeps booting.
Timed directly, that takes 3.0 s against 1.7 s for a plain Sandbox under runc,
and 8.0 s against 5.8 s under Kata. ARIES therefore now creates every task's
pool once the run starts and waits until it is ready, before the first task
(commit `9f9deac`). Each sandbox creates a
`SandboxClaim`, and ARIES patches the task's labels and annotations onto the
claimed pod. The claim is deleted in the foreground when the task ends, and
the run's pools and templates when the run ends. Tasks that share an image,
resources, working directory and environment share a pool; the container
ARIES starts once per run to resolve an image's working directory gets its
own.

A pooled sandbox is less isolated than one ARIES creates for its task:

- **It exists before its task.** It was started from a template and ran idle
  until claimed.
- **Its identity is added after it runs.** It keeps the pool's generated name,
  and the labels and annotations that the bridge, the task's NetworkPolicy and
  Service, and resource measurement rely on are patched on after the claim.
  The bridge therefore matches the pod by its own name and the sandbox by its
  label.
- **Its network is the template's until then.** The template's policy denies
  all ingress and egress from the moment the pod exists; once labelled, the
  task's policy adds its rules on top.
- **The pool costs capacity and interferes.** Waiting pods hold their CPU and
  memory requests, and each claim starts a replacement on the same node while
  the task runs, which no task's measurements include.

agent-sandbox's claim can only add labels from allow-listed domains, which is
why ARIES labels the pod itself.

### Validation

- `make lint`, `make test` and `make test-race` pass on Linux.
- `make integration` fails for reasons outside this work: the node's Docker
  lacks XFS with `pquota` for `--storage-opt`; the pinned Hermes image and the
  Terminal-Bench checkout were not on the node; and the OpenClaw integration
  test does not compile on `main`, because its fakes lack `ToolSandbox.Launch`.
- **Bridge image:** the bridge's target check changed. The non-pool runs used
  the published bridge `v1-ae286e55f01f`, whose behaviour for those setups is
  unchanged. The warm-pool runs used a bridge built from the working tree and
  loaded onto `node-002` only, as `aries-local/aries-bridge:v1-ae286e55f01f-dirty`.

## Phase 2: OpenSandbox (on hold)

OpenSandbox's execd `/command` takes no stdin, and both harnesses send stdin:

- **Hermes** sends it through its SSH session, for example in its bootstrap
  and file-sync steps.
- **OpenClaw** uploads its sandbox skills with `workspace_upload` calls, each
  piping a 143,360-byte tar archive into `tar -xf -`. In the Phase 1 runs, 234
  of OpenClaw's 1,008 tool calls carried stdin, all of them such uploads, in
  36 of its 45 tasks.

ARIES's contract forbids rewriting the agent's commands to read stdin from a
staged file. The remaining choices are buffering stdin into a file with the
argv unchanged, which changes stdin from a stream into a file and adds a
request per call; or adding stdin and byte-safe output to execd upstream.
Either also needs the sandbox on a different deployment backend from the
harness and bridge.

## Phase 3: CubeSandbox

The full write-up is [`../cube/report.md`](../cube/report.md). In short:
- **Mixed backends:** the sandbox runs in Cube while the harness and the
  bridge stay on Docker or Kubernetes, which was approved for this phase.
  Commands go to envd over its HTTP process API, made to behave as a Docker
  exec does: user, directory, image environment, stdin and exit codes.
- **Measurement:** the sandbox is read from its VMM's cgroup on the Cube
  node, through `scripts/testbed/cube-exporter.py`.
- **The campaign** [`../cube/results/20261130-e5-2630v3-2`](../cube/results/20261130-e5-2630v3-2/report.md)
  compares a plain pod with a Cube sandbox for both harnesses, as in Phase 4.
  All 20 measured runs succeeded, and 100 of 100 task runs were solved.

![Cold and warm end-to-end time, plain pod against CubeSandbox](../cube/results/20261130-e5-2630v3-2/figures/end-to-end.png)

| Harness | Sandbox start, pod → Cube | Start-up, Cube − pod | Per tool call, pod → Cube | After the answer, Cube − pod | Sandbox idle CPU, pod → Cube |
| --- | --- | --- | --- | --- | --- |
| OpenClaw | 2.72 → 0.29 s | +0.21 s | 606 → 208 ms | −4.3 to −4.6 s | 1% → 8% |
| Hermes | 2.77 → 0.28 s | −0.22 s | 428 → 189 ms | −4.5 to −4.6 s | 1% → 9% |

The OpenClaw image now has its DeepSeek provider plugin preinstalled, which
cut its start-up from about 60 s to about 18 s. Phase 4's OpenClaw start-up
predates this and doesn't compare with Phase 3's.

## Phase 4: cold and warm campaign

The campaign [`results/20261122-e5-2630v3`](results/20261122-e5-2630v3/report.md)
measures end-to-end time the way [`coldwarm`](../coldwarm/README.md) does,
over seven setups:
- the plain pod, as the baseline;
- agent-sandbox under runc, gVisor and Kata;
- a warm pool of one under each runtime.

It replays the coldwarm 20261115-e5-2630v3 recordings with 5 repetitions,
each task run cold and then warm, OpenClaw on one worker and Hermes on the
other. All 70 measured runs succeeded, and all 350 task runs were solved. Its
[notes](results/20261122-e5-2630v3/notes.md) give the full interpretation.

![Cold and warm end-to-end time per setup and task](results/20261122-e5-2630v3/figures/end-to-end.png)

- **Cold latency:** every setup is within about 1 s of the plain pod, most of
  them within noise. The harness start dominates cold start-up, and every
  sandbox start finishes inside it, Kata's 6.5 s included.
- **Warm pools:** every task, the run's first included, claims a ready pod and
  starts its sandbox in 1.8–1.9 s on every runtime.
  - **Rerun with the fix:** the warm-pool setups were run again on 2026-11-23,
    after the pools-at-run-start fix. Readying the pools adds 1.9 s (runc),
    2.3 s (gVisor) or 6.3 s (Kata) once, before the first task. In the first
    pass, `mb-noop` had claimed a fresh pod: 2.8 s, or 8.7 s under Kata.
  - **Not visible end to end:** none of the saving reaches the user.
  - **OpenClaw's harness start:** it is 1.0–1.5 s longer on every pooled
    runtime, and Hermes doesn't show this. The rerun wasn't interleaved with
    the other setups, so the campaign can't separate the pool's replacement
    pod from a change between the two days.
- **Tool calls:** this is where gVisor and Kata cost time, by the same amount
  in plain, agent-sandbox and pooled pods. Each call is 60–70 ms slower for
  OpenClaw and 140–150 ms slower for Hermes, which makes 5 sandbox commands
  per call against OpenClaw's 4. Warm `mb-ten-calls` is 0.5 s slower for
  OpenClaw and 1.5 s slower for Hermes.
- **agent-sandbox under runc:** it matches the plain pod within noise, so the
  controller costs nothing measurable.
- **After the answer:**
  - Evaluation is 0.3 s slower under gVisor and Kata, because the verifier
    runs in the sandbox.
  - Clean-up is about 1.2 s faster under gVisor and Kata (2.0–2.3 s) than
    under runc. Under runc it takes 3.3 s for the plain pod, 3.6–4.0 s for
    agent-sandbox and 4.6 s for the warm pool, as in Phase 1, where runc's
    `sleep` waits out the grace period.
- **Resources:**
  - Sandbox peak memory is about 1 MiB under runc, 17 MiB under gVisor and
    318 MiB under Kata.
  - In `mb-cpu`, sandbox CPU peaks above one core appear in every setup, the
    plain pod included, with wide spread between repetitions. They come from
    one-second sampling of the CPU counter, not from pooling.

## Code changes

| Area | Files |
| --- | --- |
| Configuration | `pkg/config/deployment.go`: `runtime_class`, `agent_sandbox`, `warm_pool`, accepted only on `sandbox.deployment` |
| Pod and Sandbox manifests | `pkg/deployment/kubernetes/manifest.go`: `runtimeClassName`; a `Sandbox` around the same pod template, with no Service of its own and failed pods retained |
| Lifecycle | `pkg/deployment/kubernetes/kubernetes.go`: wait on the Sandbox's `Ready`; recover a lost create from the Sandbox; check runtime class and owner; foreground delete, then confirm the Sandbox and pod are gone |
| Warm pools | `pkg/deployment/kubernetes/warmpool.go`: run-owned template and pool per pod spec with a deny-all policy; claim, then label the pod; foreground claim delete; `environment.go` readies the run's pools before the first task (`Prewarm`) and removes them |
| Prewarm | `internal/app/run.go` builds every task's sandbox request (`runner.SandboxRequest`) once image working directories are resolved; `internal/app/wiring/sandbox` turns them into pod specs (`sandbox.DeploymentRequest`) |
| Bridge | `pkg/deployment/kubernetes/bridge.go`: the target check matches the pod by name and the sandbox by label |
| Measurement | `pkg/deployment/kubernetes/resources.go`: RuntimeClass pods read from the pod sandbox cgroup |
| Wiring | `internal/app/wiring/deployment/kubernetes.go` |
| Tests | `pkg/config/deployment_test.go`, `pkg/deployment/kubernetes/{kubernetes,environment,warmpool}_test.go` |
| Cluster | `scripts/testbed/install-sandbox-runtimes.sh`; `k8s/sandbox-runtimes.yaml`; `k8s/create-cluster.sh --sandbox-runtimes` and the `standalone` and `sandbox_runtimes` keys; `k8s/aries/templates/rbac.yaml`; `k8s/cluster.json.example` |
| Runs | `scripts/microbench/run.sh --runtime-class`, `--agent-sandbox`, `--warm-pool N` |
| Campaigns | `scripts/microbench/setups.py`, the setups a campaign can compare; `scripts/experiment/run.py`, `report.py`, `task_reports.py`, `scripts/microbench/plot.py` and `plot_coldwarm.py` take them from it; `experiments/sandbox/experiment.json` |
| Docs | `docs/configuration.md`, `docs/supported.md`, `docs/implementation/kubernetes.md`, `k8s/README.md` |

## Open items

- The bridge for this branch is now published as
  `ghcr.io/hyscale-lab/aries-bridge:v1-460e7d39e130` (first pushed as
  `v1-61da2d749c30`, before the branch's history was rewritten), with the warm-pool and
  cube changes. The campaigns used images built from their commits and loaded
  onto the workers (`bridge_repository`).
- Settle OpenClaw's longer harness start under warm pools with an interleaved
  rerun of the plain pod and one warm-pool setup.
- Remove the stopped OpenSandbox server on `node-002` and the probe namespace
  `aries-probe`. Keep the CubeSandbox services and the exporter on the
  standalone node while Phase 3's follow-ups run.
