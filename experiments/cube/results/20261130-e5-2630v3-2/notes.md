### About this campaign

Both harnesses, each on a worker of its own, with the harness and the bridge as
Kubernetes pods in both setups; only the sandbox moves, to CubeSandbox v0.8.0
on a separate bare-metal node of the same type (16 CPUs, SMT and turbo off).
The replayed model, tasks and bridge are those of `coldwarm` and `sandbox`;
the OpenClaw image has the DeepSeek provider plugin preinstalled. All 20
measured runs succeeded and 100 of 100 task runs were solved. The four runs
left out are the planned warm-ups.

Unlike `20261130-e5-2630v3`, this campaign measures the Cube sandbox, from
its VMM's cgroup on the Cube node (`scripts/testbed/cube-exporter.py`).

### Start-up: unchanged

A Cube sandbox is ready in 0.28–0.29 s, against 2.5–2.8 s for a pod, and the
bridge binds it in 0.01–0.08 s instead of 0.13–0.37 s. All of it happens
while the harness starts (about 14.5 s for OpenClaw and 12 s for Hermes), so
start-up to the first request is the same in both setups, within 0.4 s.

### Tool calls: 230–400 ms faster per call

| Warm `mb-ten-calls`, per call | OpenClaw, pod | OpenClaw, Cube | Hermes, pod | Hermes, Cube |
|---|---|---|---|---|
| As the harness timed it | 606 ms | 208 ms | 428 ms | 189 ms |
| The bridge running its commands | 432 ms | 37 ms | 284 ms | 41 ms |
| Transport between harness and sandbox | 174 ms | 171 ms | 144 ms | 149 ms |

The whole saving is in the bridge's commands. On the pod each is a
`kubectl exec`; on Cube, an HTTP request to envd:
- **OpenClaw:** 4.1 commands per agent call, about 105 ms each on the pod and
  9 ms on Cube.
- **Hermes:** 5 commands per call, about 57 ms each on the pod and 8 ms on
  Cube. Why its pod commands take half as long as OpenClaw's was not
  examined.

Warm `mb-ten-calls` takes 20.5 s instead of 24.6 s for OpenClaw, and 16.4 s
instead of 18.8 s for Hermes.

### After the answer: 4.3–4.6 s faster

Evaluation runs its commands in the sandbox and takes 0.22–0.24 s instead of
1.66–1.68 s. Clean-up removes a microVM in 0.43–0.45 s, where a runc pod's
`sleep` waits out its grace period (3.3–3.5 s).

### Resources

- **Idle:** a Cube sandbox uses 8–9% of a core doing nothing, against 1–2%
  for a pod: the guest kernel, envd and the VMM.
- **Busy:** `mb-cpu`'s command reads as one core in both. Its mean is higher
  on Cube (25–27% against 16–17%) by about the idle cost.
- **Memory:** peaks are 17–33 MiB on Cube against 1–8 MiB for a pod. This is
  the cgroup's working set: pages the microVM touched since it was restored.
  Pages restored from the template's snapshot that it only reads are not
  charged to it, so the guest's whole footprint may be larger.
- **The harness** is the same in both setups. Its CPU peaks differ by up to
  80 points, but with standard deviations of 80–160, from one-second
  sampling.

### Unexplained

`mb-cpu`'s command, a CPU-bound SHA-256 chain, takes 3.9 s on Cube against
4.2 s in the pod, although both nodes are E5-2630 v3s with turbo off. That is
a different machine, and this campaign cannot tell a per-machine difference
from a virtualisation effect.
