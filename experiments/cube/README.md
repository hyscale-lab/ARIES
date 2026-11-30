# CubeSandbox

Whether each harness's tool sandbox can be a
[CubeSandbox](https://github.com/tencentcloud/CubeSandbox) microVM, and what
that changes end to end, compared with a plain Kubernetes pod. Only the
sandbox moves: the harness and the bridge are Kubernetes pods in both setups,
and the replayed model, the tasks and the bridge are those of
[`coldwarm`](../coldwarm/README.md) and [`sandbox`](../sandbox/README.md).

The OpenClaw image has the DeepSeek provider plugin preinstalled
(`openclaw.provider_plugins` in the version catalogs). The stock
image's start-up doctor downloads it from npm on every start, about 38 s of a
50 s start. This campaign's OpenClaw start-up is therefore not comparable with
the earlier campaigns', only with its own baseline.

The CubeSandbox side needs:
- Cube on a node the cluster can reach (`cube.api_url`), with CubeProxy on
  port 443 of the same host;
- CubeProxy's root CA at `cube.ca_file` on each worker;
- the template `cube.template`, built from the tasks' image with the sandbox
  resources (2 CPUs, 4096 MB) by `scripts/testbed/cube-template.sh`;
- for the sandbox's CPU and memory, `scripts/testbed/install-cube-exporter.sh`
  run on the Cube node, at `cube.metrics_url`.

Campaign `20261130-e5-2630v3` ran OpenClaw only, without measuring the
sandbox; later campaigns run both harnesses and measure it. The write-up is [report.md](report.md).

The runs pull the bridge from `ghcr.io/hyscale-lab/aries-bridge`, tagged with
the bridge's revision; `v1-460e7d39e130` is the first with the cube backend.
Campaigns `20261130-e5-2630v3` and `-2` predate it, and used images built on
the workers and loaded into their containerd (`bridge_repository`). The
derived OpenClaw image is built on each worker.

```sh
python3 scripts/experiment/run.py start experiments/cube --campaign <date>-<hardware> \
  --recordings-from experiments/coldwarm/results/20261115-e5-2630v3
```
