# CubeSandbox: report

2026-11-30. Phase 3 of the [sandbox comparison](../sandbox/report.md): the
tool sandbox as a [CubeSandbox](https://github.com/tencentcloud/CubeSandbox)
microVM, with the harness and the bridge left on Kubernetes.

## Summary

- **CubeSandbox works in ARIES.** Both harnesses completed every task cold
  and warm. All 20 measured runs succeeded, and 100 of 100 task runs were
  solved, with no sandboxes left behind.
- **It needed mixed backends.** The sandbox runs in Cube while the harness
  and the bridge stay on Docker or Kubernetes. This was a contract change,
  approved for this phase.
- **A sandbox starts in 0.29 s instead of 2.7 s, but users don't see it.**
  The sandbox starts while the harness does (about 14.5 s for OpenClaw and
  12 s for Hermes), so start-up to the first request is the same, within
  0.4 s.
- **Each tool call is 230–400 ms faster.** It takes 208 ms instead of 606 ms
  for OpenClaw, and 189 ms instead of 428 ms for Hermes. The whole saving is
  in running the bridge's commands: an HTTP request to Cube's in-sandbox
  agent, envd, takes about 10 ms, where `kubectl exec` takes 60–100 ms. This
  compares exec paths as much as sandboxes.
- **After the answer is 4.3–4.6 s faster.** Evaluation takes 0.2 s instead of
  1.7 s, and clean-up 0.4 s instead of 3.3 s.
- **A microVM costs more when idle.** It uses 8–9% of a core doing nothing,
  against 1–2% for a pod, and its working set peaks at 17–33 MiB against
  1–8 MiB.
- **The DeepSeek provider plugin is now preinstalled in the OpenClaw image.**
  This cut OpenClaw's start-up from about 60 s to about 18 s, in every setup.
  It is unrelated to Cube.

## Set-up

| | |
| --- | --- |
| Nodes | Emulab d430: Xeon E5-2630 v3, SMT and turbo off, clock pinned at 2.4 GHz |
| Cluster | Kubernetes 1.35.3, containerd 2.2.3, Calico; one control plane, one runner (monitoring), two workers |
| CubeSandbox | v0.8.0 on a fifth, standalone bare-metal node of the same type, XFS (reflink) at `/data/cubelet` |
| Template | `aries-python-2c4g`: `python:3.12.12-slim-bookworm`, 2 CPUs, 4096 MB, `/bin/sleep infinity`, envd injected, no CubeEgress CA |
| Harness and bridge | Kubernetes pods on the workers in both setups |
| Images | OpenClaw 2026.7.1 with `@openclaw/deepseek-provider@2026.7.1` preinstalled; Hermes v2026.8.31 |
| Resources | 2 CPUs and 4 GiB each for the harness and the sandbox |
| Measurement | cAdvisor through Prometheus for pods; the Cube sandbox from its VMM's cgroup on the Cube node; both sampled every second |

OpenClaw ran on one worker and Hermes on the other. Both workers' sandboxes
shared the one Cube node.

## How CubeSandbox runs a sandbox

- **Creating one:** the Cube API creates sandboxes from a template. A
  template is a memory snapshot of a microVM booted from an image with envd
  running. A new sandbox:
  - resumes from that snapshot, so its kernel and envd are already running;
  - gets a reflink copy of the template's disk, so nothing is copied up
    front;
  - runs its VMM (`containerd-shim-cube-rs -id <sandbox ID>`) in a cgroup
    created in advance, `/cube_sandbox/sandbox/<n>`.
- **Commands and files:** commands go to envd through CubeProxy, which routes
  by the TLS server name `49983-<id>.<domain>`. envd speaks Connect over HTTP,
  with a streamed `Process/Start` and with stdin sent through `SendInput`.
  Files travel as `tar` over the same process API.
- **Fit:** in Phase 0, envd's process API passed every check the bridge needs:
  exact argv, binary stdin and stdout, a separate stderr, exit codes, upload
  and download, a missing file told apart, and the sandbox gone after delete.

## What changed

### Configuration

`sandbox.deployment.backend: "cube"`, with `sandbox.deployment.cube`:

| Field | Meaning |
| --- | --- |
| `api_url` | The Cube API |
| `proxy_address` | CubeProxy's `host:port`; defaults to the API's host on port 443 |
| `ca_file` | CubeProxy's root CA, on the runner; the bridge receives its contents |
| `templates` | Each task image mapped to a template. A template fixes CPU and memory, which must equal the request |
| `timeout_seconds` | Cube's own lifetime for a sandbox; defaults to one day |
| `metrics_url` | The Cube node's exporter; optional. Without it, the sandbox is not measured |

With a Cube sandbox, the harness and the bridge must share Docker or
Kubernetes. That deployment's settings own the run's namespace or network,
and its measurement (`Config.RunDeployment`).

### Making commands behave as on Docker and Kubernetes

- **User:** envd switches users only by name, so a numeric `UID:GID` is
  applied with `setpriv`, as on Kubernetes.
- **Directory:** a command starts where the sandbox's main process runs, not
  in envd's home directory.
- **Environment:** a command gets the image's environment, read from
  `/proc/1/environ`.
- **Exit codes:** a signal reports 128 plus its number.
- **Stdin:** a command returns when its process ends, even if the caller
  keeps stdin open.

  The first OpenClaw replays on Cube hung here: OpenClaw's SSH sessions hold
  stdin open, and each tool call waited 168–227 s until the session was
  cancelled. With the fix, the bridge's commands for a whole run take 0.78 s.

### Measuring the sandbox

Cube reports nothing per sandbox. `scripts/testbed/cube-exporter.py` runs on
the Cube node as a systemd service. For each sandbox's VMM, it serves that
cgroup's CPU counter and its working set, `memory.current` less
`inactive_file`, which is cAdvisor's definition. ARIES lists the run's
sandboxes from the Cube API by their metadata and reads the exporter once per
sample, alongside the harness's Kubernetes source (`monitor.Combine`).
- **The cgroup holds the guest:** a one-core busy loop inside the guest reads
  as 1.05 cores there.

### The OpenClaw image

The stock image's start-up check downloaded the DeepSeek provider plugin from
npm on every start, about 38 s. `openclaw.provider_plugins` in the version
catalogs now installs it at build time into a derived image,
`aries-local/openclaw:<tag>-plugins-<sha12>`. This applies to every OpenClaw
run. Start-up in earlier campaigns therefore doesn't compare with this one.

## Results

The campaign [`results/20261130-e5-2630v3-2`](results/20261130-e5-2630v3-2/report.md)
replays the coldwarm 20261115-e5-2630v3 recordings, as in Phase 4 of the
sandbox comparison:
- 5 repetitions;
- each task run cold, then warm on the same harness and sandbox;
- two setups: `k8s`, the sandbox as a plain pod, and `k8s-cube`.

Its [notes](results/20261130-e5-2630v3-2/notes.md) give the full
interpretation.

![Cold and warm end-to-end time per setup and task](results/20261130-e5-2630v3-2/figures/end-to-end.png)

Each setup's difference from the plain pod, averaged over the five tasks, in
seconds; per tool call is from warm `mb-ten-calls`:

| Harness | Start-up, pod | Start-up, Cube − pod | Cold latency, Cube − pod | Warm latency, Cube − pod | Per tool call, pod → Cube |
| --- | --- | --- | --- | --- | --- |
| OpenClaw | 17.76 | +0.21 | −0.97 | −1.18 | 606 → 208 ms |
| Hermes | 14.34 | −0.22 | −1.47 | −0.88 | 428 → 189 ms |

### Start-up

| `mb-noop`, seconds | OpenClaw, pod | OpenClaw, Cube | Hermes, pod | Hermes, Cube |
| --- | --- | --- | --- | --- |
| Harness pod creation | 2.99 | 2.53 | 2.02 | 1.54 |
| Harness start | 14.73 | 14.80 | 11.73 | 12.27 |
| *Alongside:* sandbox start | 2.72 | 0.29 | 2.77 | 0.28 |
| *Alongside:* sandbox sanitising | 0.41 | 0.08 | 0.42 | 0.08 |
| *Alongside:* bridge binding the sandbox | 0.37 | 0.08 | 0.15 | 0.01 |
| **Start-up to the first request** | 18.20 | 17.81 | 14.19 | 14.25 |

- **Sandbox start:** the ARIES phase from create to a running, validated
  sandbox, 0.28–0.29 s on Cube. Cube's own create is 0.10–0.20 s; the rest is
  ARIES's validation and start gate.
- **Hidden:** all three sandbox phases finish inside the harness start.

### Tool calls

| Warm `mb-ten-calls`, per agent call | OpenClaw, pod | OpenClaw, Cube | Hermes, pod | Hermes, Cube |
| --- | --- | --- | --- | --- |
| As the harness timed it | 606 ms | 208 ms | 428 ms | 189 ms |
| The bridge running its commands | 432 ms | 37 ms | 284 ms | 41 ms |
| Transport between harness and sandbox | 174 ms | 171 ms | 144 ms | 149 ms |

- **What changes:** only the bridge's commands. OpenClaw runs 4.1 commands
  per agent call, about 105 ms each on the pod and 9 ms on Cube. Hermes runs
  5, about 57 ms and 8 ms. Transport is the same in both setups.
- **Fewer, longer calls gain less.** For `mb-cpu`'s command, a 4 s CPU-bound
  chain, the call is 4.2–4.5 s in both setups.
- **What it means for the comparison:** the saving is a property of exec
  paths as much as of sandboxes. Phase 0 timed `kubectl exec` at about 165 ms
  per call from a fresh process, and ARIES's Kubernetes provider pays a
  similar process start and API-server round trip. An exec path that skipped
  both would narrow the gap.

### After the answer

| `mb-noop`, seconds | OpenClaw, pod | OpenClaw, Cube | Hermes, pod | Hermes, Cube |
| --- | --- | --- | --- | --- |
| Collect the harness's artifacts | 0.56 | 0.56 | 3.11 | 3.06 |
| Stop the harness, revoke bridge access | 2.80 | 2.71 | 1.80 | 1.89 |
| Evaluate | 1.66 | 0.24 | 1.68 | 0.22 |
| Clean up | 3.28 | 0.43 | 3.51 | 0.45 |
| **After the answer** | 8.29 | 3.95 | 10.10 | 5.62 |

![Time after the answer per setup](results/20261130-e5-2630v3-2/figures/after-answer.png)

- **Evaluation** runs its verifier's commands in the sandbox, so it gains
  the same per-command saving.
- **Clean-up:** Cube removes a microVM in under 0.5 s. A runc pod's `sleep`
  ignores SIGTERM and waits out its grace period.

### Resources

| Sandbox, mean over the five tasks | OpenClaw, pod | OpenClaw, Cube | Hermes, pod | Hermes, Cube |
| --- | --- | --- | --- | --- |
| CPU, mean while idle (`mb-noop`) | 1% | 8% | 1% | 9% |
| CPU, mean in `mb-cpu` | 16% | 25% | 17% | 27% |
| CPU, peak in `mb-cpu` | 107% | 106% | 113% | 107% |
| Memory, peak | 1–8 MiB | 17–31 MiB | 1–8 MiB | 21–33 MiB |

![Sandbox CPU and memory per setup and task](results/20261130-e5-2630v3-2/figures/sandbox-resources.png)

The sandbox's CPU and memory over time in `mb-cpu`, for the run with the
median cold latency. The bottom row is the sandbox's memory:

![mb-cpu's harness and sandbox CPU and memory over time](results/20261130-e5-2630v3-2/figures/tasks/mb-cpu-resources.png)

- **Idle cost:** a microVM idles at about 0.08 cores: the guest kernel, envd
  and the VMM. A pod's `sleep` costs nothing. This is the same overhead Kata
  showed in Phase 1, where its VM held about 335 MiB; Cube's sandbox holds far
  less, because it resumes from a snapshot instead of booting.
- **Under load:** `mb-cpu`'s command reads as one core in both.
- **A microVM's memory only grows.** Over a task, the Cube sandbox's working
  set climbs from about 3 MiB to 28–34 MiB and stays there. The pod's rises
  only while a command runs, to 8 MiB under `mb-cpu`, and drops back to under
  1 MiB.
- **Memory is a lower bound for Cube.** The working set counts the pages the
  microVM touched after it was restored. Snapshot pages it only reads are
  shared page cache, not charged to it.
- **A probe outside the campaign:** pages the guest frees stay with the VMM.
  The working set stayed at 670 MB after a 300 MB allocation in the guest had
  ended, and was 360 MB a few minutes later.
- **The harness is the same in both setups.** Its CPU peaks differ by up to
  80 points, but with standard deviations of 80–160, from one-second
  sampling.

## Limits

- **No task services.** A Cube sandbox serves no search or MCP endpoint to
  the harness, so tasks that declare them are refused before anything is
  created.
- **No mounts, GPUs, storage limits or image volumes.** Requests for them are
  refused.
- **One template per image and resource size,** built beforehand on the Cube
  node with `scripts/testbed/cube-template.sh`.
- **Egress goes through CubeEgress,** which intercepts TLS. The template was
  built without its CA, so sandboxes can't make outbound HTTPS requests.
  These tasks don't.
- **Cube's `timeout` is not a reliable backstop.** In v0.8.0, a probe
  sandbox was still running after its timeout had passed.
- **The sandbox runs on another machine.** `mb-cpu`'s CPU-bound command took
  3.9 s on Cube against 4.2 s in the pod, on nodes of the same type with
  turbo off. This campaign can't tell a per-machine difference from a
  virtualisation effect.

## Validation

- Unit tests:
  - the provider against a fake Cube API and a fake envd over TLS;
  - configuration;
  - the resource source and `monitor.Combine`;
  - Linux tests for `pkg/deployment/cube`, `pkg/monitor`, `pkg/config`,
    `internal/...` and `cmd/...` pass on a worker.
- Before the campaigns, Hermes and OpenClaw replays of all five tasks passed
  cold and warm on Cube, with no sandbox left behind.
- **Campaign `20261130-e5-2630v3`** ran OpenClaw only, without measuring the
  sandbox, and its numbers agree with this one's. This campaign supersedes it.
- **Bridge image:** the campaign's bridge was built from commit `8b70db0` and
  loaded onto both workers, as `aries-local/aries-bridge:v1-61da2d749c30`.
  The same revision has since been published as
  `ghcr.io/hyscale-lab/aries-bridge:v1-61da2d749c30`. After the branch's
  history was rewritten, the same image also carries the new revision's tag,
  `v1-460e7d39e130`, which later runs pull.

## Code changes

| Area | Files |
| --- | --- |
| Configuration | `pkg/config/deployment.go`: `CubeDeploymentConfig`, `RunDeployment`, the mixed-backend rules |
| Provider | `pkg/deployment/cube/cube.go`: create, validate, start, stop, the bridge's target check; `envd.go`: commands over envd; `archive.go`: upload and download |
| Measurement | `pkg/deployment/cube/resources.go`; `pkg/monitor/source.go` (`Combine`); `scripts/testbed/cube-exporter.py` and `install-cube-exporter.sh` |
| Bridge | `pkg/bridge/launch.go`, `internal/app/wiring/bridge/child.go`: execution backend `cube` |
| Wiring | `cmd/aries/wiring.go`, `internal/app/wiring/deployment/cube.go` |
| OpenClaw image | `pkg/harness/openclaw/image.go`, `internal/app/wiring/harness/openclaw.go`; `provider_plugins` in `configs/versions.json` and `configs/microbench-versions.json` |
| Templates | `scripts/testbed/cube-template.sh` |
| Runs | `scripts/microbench/run.sh --cube`, `--cube-ca`, `--cube-template`, `--cube-metrics`; the `k8s-cube` setup in `scripts/microbench/setups.py` |
| Campaigns | `scripts/experiment/run.py` (the `cube` key), `report.py`; `scripts/microbench/plot_coldwarm.py` plots only the harnesses a campaign ran |
| Docs | `docs/implementation/cube.md`, `docs/configuration.md`, `docs/supported.md`, `docs/design/deployment.md` |

## Open items

- **A faster Kubernetes exec path:** to separate the sandbox from the exec
  path, rerun the tool-call comparison with one that skips `kubectl`.
- **Run the CPU-bound command on the same machine** (Cube and a pod on the
  Cube node) to settle the 0.3 s difference.
- **The native baseline** (`scripts/baseline/openclaw_native.py`) still uses
  the stock OpenClaw image.
- **Harness start now dominates start-up.** The harness-start plan
  (profiling, factors, CRIU snapshots) takes this up.
