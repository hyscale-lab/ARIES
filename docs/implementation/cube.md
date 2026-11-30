# CubeSandbox sandboxes

With `sandbox.deployment.backend: "cube"`, each tool sandbox is a
[CubeSandbox](https://github.com/tencentcloud/CubeSandbox) microVM. The
harness and the bridge stay on Docker or Kubernetes, and both use the same
backend. That backend's deployment settings own the run's network or
namespace, and its measurement (`Config.RunDeployment` in
[`pkg/config`](../../pkg/config/deployment.go)). The provider lives in
[`pkg/deployment/cube`](../../pkg/deployment/cube).

## How ARIES talks to Cube

| Operation | Cube interface |
| --- | --- |
| Create, inspect, remove | The Cube API (`api_url`), E2B-style: `POST /sandboxes`, `GET /sandboxes/{id}`, `DELETE /sandboxes/{id}` |
| Commands, stdin, output | envd's process API in the sandbox, through CubeProxy (`proxy_address`, TLS against `ca_file`): `process.Process/Start` streams the process's events; `SendInput` and `CloseStdin` carry stdin |
| Archives | `tar -x` and `tar -c` over the same process API, as on Kubernetes |

envd speaks Connect over HTTP with JSON messages, so the provider uses Go's
standard HTTP client. CubeProxy routes each request by its TLS server name and
`Host`, `49983-<sandbox ID>.<domain>`, so every connection dials
`proxy_address` and names the sandbox there. The domain comes from the API.

## Lifecycle

- **Create** starts a sandbox from the template that
  `sandbox.deployment.cube.templates` maps the task image to. Cube's `timeout`
  is `timeout_seconds` (default one day), a backstop in case ARIES fails to
  remove a sandbox.
  - **Metadata:** ARIES's labels and the runtime name (`aries.name`), which
    Validate, the bridge's target check and recovery from a lost response
    read back.
  - **Environment:** the task's environment, as Cube `envVars`.
  - **Runs from creation:** Cube has no created-but-stopped state, so `Start`
    only confirms the sandbox is running. Until ARIES validates it, the
    sandbox runs only its template's `sleep`.
- **Validate** checks:
  - the sandbox is running, from that template, with the request's name and
    labels;
  - its CPU and memory equal the request's. A template fixes both, so a
    profile's sandbox resources need a template built with them;
  - no supplied secret appears in its metadata or environment.
- **Stop** deletes the sandbox and confirms that Cube reports it absent.
  Deleting an absent sandbox succeeds.

## Running commands as Docker and Kubernetes do

- **User:** envd switches users only by name, so every command starts as
  `root`. A numeric `UID:GID` is applied with `setpriv` (with `--no-new-privs`
  and `HOME=/`), as the Kubernetes provider does. Images used with a non-root
  command user need `setpriv` from `util-linux`.
- **Directory:** without one, envd starts a command in the user's home. The
  provider starts it where the sandbox's main process runs (`/proc/1/cwd`),
  the image's working directory, which is where a Docker exec starts.
- **Environment:** envd gives commands its own environment, not the image's.
  The provider reads the main process's environment once per sandbox
  (`/proc/1/environ`, without `PWD` and Cube's `CUBE_*` variables) and passes
  it with every command, under the command's own variables.
- **Stdin:** sent with `SendInput` in 64 KiB chunks, then closed. A command
  returns when its process ends, even if the caller keeps stdin open, as an
  SSH session does; whatever stdin is left is dropped.
- **Output:** envd sends stdout and stderr as bytes, so binary output arrives
  unchanged.
- **Signals:** a command ended by a signal reports 128 plus the signal, as
  Docker does.
- **Cancellation:** cancelling closes the event stream; the command may keep
  running, as the deployment contract allows.

## The bridge

The bridge's execution backend `cube` uses the same provider. Its launch
configuration carries the API URL, CubeProxy's address and the CA, read from
`ca_file` on the runner. The bridge container or pod must reach both, and it
validates each target by its metadata (`aries.run`, `aries.task`,
`aries.name`) before running anything there. The bridge image must be one
built with this backend.

## Measurement

Cube reports nothing per sandbox. Each sandbox's VMM,
`containerd-shim-cube-rs -id <sandbox ID>`, runs in a cgroup of its own on
the Cube node, `/cube_sandbox/sandbox/<n>`, which holds the guest's vCPUs and
memory: a one-core busy loop in the guest reads as 1.05 cores there.
`scripts/testbed/cube-exporter.py` serves, for each running sandbox:

| Series | From the cgroup |
| --- | --- |
| `aries_cube_sandbox_cpu_usage_seconds_total` | `cpu.stat` `usage_usec` |
| `aries_cube_sandbox_memory_working_set_bytes` | `memory.current` less `inactive_file`, cAdvisor's working set |

`scripts/testbed/install-cube-exporter.sh [PORT]` installs it on the Cube node
as a systemd service on port 9464. With `metrics_url` set, ARIES's resource
source for each task reads it once per sample, alongside the harness's own
source on the run's backend (`monitor.Combine`):
- **Which sandboxes:** the exporter knows sandboxes by ID only. The source
  lists sandboxes from the Cube API, keeping those whose metadata names the
  run, the task and a sandbox component, and lists them again only for an ID
  it has not seen.
- **When:** the exporter reads the cgroups when asked, so a sample is as
  fresh as the request.
- **Failures:** up to three failed samples in a row read as missing readings,
  so a slow request does not end the run's measurement.

Readings compare with a pod's with two caveats:
- **The VMM is in the reading.** It includes the guest kernel, envd and the
  VMM itself, as Kata's pod sandbox cgroup does.
- **Guest memory is slow to come back.** Pages the guest touched stay with
  the VMM after the guest frees them. In a probe, the working set stayed at
  670 MB after a 300 MB allocation in the guest had ended, and was 360 MB a
  few minutes later. A peak is therefore comparable; a later reading is not.

Cube reuses cgroup slots, so the CPU counter does not start at zero; ARIES
uses its differences only.

## Setting up templates

Build one template per task image and resource size on the Cube node:

```sh
scripts/testbed/cube-template.sh python:3.12.12-slim-bookworm aries-python-2c4g 2 4096 ~/cube/envd
```

The script runs `cubemastercli tpl create-from-image` with:
- the CPUs and memory ARIES will request;
- `/bin/sleep infinity` as the command, which envd needs to stay reachable;
- envd injected (the v0.8.0 CLI embeds none, so pass the binary from the
  `cubesandbox-base` image);
- the CubeEgress CA left out.

Then map the image to the template in the profile:

```json
"sandbox": {
  "deployment": {
    "backend": "cube",
    "cube": {
      "api_url": "http://cube-host:3000",
      "ca_file": "~/cube/rootCA.pem",
      "templates": { "python:3.12.12-slim-bookworm": "aries-python-2c4g" }
    }
  }
}
```

`scripts/microbench/run.sh --cube API_URL --cube-ca FILE --cube-template
ALIAS` writes this for the microbenchmarks.

## Limits

- **No task services.** A Cube sandbox serves no search or MCP endpoint to
  the harness, so a task that declares them is refused before anything is
  created.
- **No mounts, GPUs, storage limits or image volumes.** Requests for them are
  refused.
- **Measuring the sandbox needs an exporter on the Cube node** (see
  [Measurement](#measurement)). Without `metrics_url` the run measures the
  harness and bridge only.
- **Cube's `timeout` is not a reliable backstop.** In v0.8.0, a sandbox was
  still running minutes after its timeout passed, so leftovers need removing
  by hand.
- **Egress goes through CubeEgress,** a transparent TLS-intercepting proxy.
  Templates built without its CA cannot make outbound HTTPS requests. Tasks
  that need the network need a template built with `--with-cube-ca`, which
  then trusts the proxy.
- **Shared hostname.** Every sandbox from a template has the template's
  hostname.
- **Image environment overlap:** a task variable the image also sets takes
  the image's value, since only the main process's environment is read back.

## Verified

On the comparison cluster, with Kubernetes harness and bridge pods and Cube
v0.8.0 on a separate bare-metal node, Hermes and OpenClaw replays of the five
microbenchmark tasks succeeded, cold and then warm, and left no sandbox
behind. A sandbox started in about 0.3 s, against 2.5–2.7 s for a Kubernetes
pod.
