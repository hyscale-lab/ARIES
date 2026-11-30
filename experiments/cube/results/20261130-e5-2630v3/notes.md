### About this campaign

OpenClaw only, on the same E5-2630 v3 worker as the `sandbox` campaign.
CubeSandbox v0.8.0 runs on a separate bare-metal node of the same type. The
replayed model, tasks and bridge are those of `coldwarm` and `sandbox`. The
harness and the bridge are Kubernetes pods in both setups; only the sandbox
moves. Every request was answered from the recording.

All 10 measured runs succeeded, 50 of 50 task runs solved. The two runs left
out are the planned warm-ups.

The OpenClaw image has the DeepSeek provider plugin preinstalled
(`openclaw.provider_plugins`). Start-up to the first request is therefore
about 18 s here, against about 60 s in `sandbox`. The earlier campaigns'
OpenClaw start-up includes the plugin's download from npm and does not compare
with this one's.

### Start-up: Cube's fast start does not reach the user

A Cube sandbox is ready in 0.29 s, against 2.7 s for a pod. Both finish well
inside the harness's start (about 14.5 s even with the plugin preinstalled),
so start-up to the first request is the same, 17.8–17.9 s.

### Tool calls: about 400 ms faster per call

| Warm `mb-ten-calls`, per call | Pod | Cube |
|---|---|---|
| As the harness timed it | 609 ms | 207 ms |
| The bridge running its commands | 431 ms | 37 ms |
| Transport between harness and sandbox | 177 ms | 170 ms |

The whole saving is in the bridge's commands, about 4 per agent call:
- **Pod:** each command is a `kubectl exec`, a new process with a round trip
  through the API server, about 100 ms each.
- **Cube:** each command is an HTTP request to envd, about 10 ms each.

This compares exec paths as much as sandboxes: an exec that skipped
`kubectl`'s process and the API server would narrow the gap.

As a result, warm `mb-ten-calls` takes 20.5 s instead of 24.5 s. Across the
tasks, Cube is 1.1 s faster both cold and warm.

### After the answer: 4.3 s faster

The sandbox's lifecycle is quicker at both ends:

| After the answer | Pod | Cube |
|---|---|---|
| Evaluation | 1.66 s | 0.23 s |
| Clean-up | 3.4–3.5 s | 0.48 s |
| Total after the answer | 8.6 s | 4.0–4.3 s |

The evaluation runs its commands in the sandbox, so it gains the same per-command
saving. Cube removes a microVM in under 0.5 s, while a runc pod waits out its
grace period.

### What is not measured

The sandbox's CPU and memory are not measured for Cube; the tables show –.
The harness's mean CPU is about 11 points higher with Cube. That is likely
because its runs are shorter, so the mean covers less idle time; this was not
checked.
