# Harness start and snapshots: report

2026-11-30. Since the DeepSeek plugin fix and the CubeSandbox work, the harness
start is most of the time before a task's first request: about 14.5 s of
OpenClaw's 18 s and 12 s of Hermes's 14 s. This report covers what that start
depends on (Part A) and whether a CRIU snapshot of the harness pod can replace
it (Part B, first feasibility results). Nothing here is built into ARIES yet.

## Summary

- **Both harnesses bottom out at about 12 s of single-threaded work.**
  - **Hermes:** uses one core for about 12 s whatever its limit.
  - **OpenClaw:** needs about 30 CPU-seconds, so it halves from 1 to 2 CPUs,
    then flattens at about 12.5 s from 4 CPUs. It also slows below 4 GiB.

  More CPU or memory can't remove the floor.
- **OpenClaw's start is mostly Node loading its modules,** not OpenClaw's own
  work.
- **A CRIU snapshot works for OpenClaw.** A pod restored from a checkpoint of
  a ready gateway was Ready in **3.8 s**, against 12–14 s for a fresh start, and
  answered `/readyz` as ready.
  - **Not as ARIES runs it today:** the gateway uses `io_uring`, which CRIU
    can't save, and holds file locks.
  - **What it took:** the runtime's default seccomp profile, and CRIU's
    `file-locks` option.
- **Hermes can be checkpointed and restored, with its live connection.** Its
  SSH session to the bridge is open when it is ready, so CRIU needs
  `tcp-established` to save it and `tcp-close` to restore it closed.
  - **Checkpoint:** succeeded mid-run, and the run still solved its task.
  - **Restore:** Ready in **4.3 s**, and the gateway answered ARIES's
    readiness request.
  - **Not yet shown:** that it survives its closed SSH session at the next
    tool call.
- **Snapshots are expensive to make.** A checkpoint took 17–22 s, and
  packaging it as an image another 27 s for OpenClaw, against a start of
  12–14 s. A snapshot pays off only if it is restored many times.
- **A checkpoint holds the task's secrets.** It contains the model key, the
  gateway key and the task's settings, as files and in memory, so it must be
  stored and removed like a credential.

## Set-up

| | |
| --- | --- |
| Nodes | Emulab d430: Xeon E5-2630 v3, SMT and turbo off, 2.4 GHz |
| Cluster | Kubernetes 1.35.3, containerd 2.2.3, runc; checkpoints on `node-002` only |
| CRIU | 4.3, from the CRIU project's Ubuntu PPA; `buildah` 1.33 from Ubuntu to package checkpoints |
| Harnesses | OpenClaw 2026.7.1 with the DeepSeek plugin preinstalled; Hermes v2026.8.31 |
| Resources | 2 CPUs and 4 GiB for the harness unless the sweep says otherwise |
| Runs | `mb-noop`, cold, replayed through ARIES on Kubernetes |

## Part A: what the start depends on

### Where OpenClaw's start goes

A start is ARIES copying the task's files into the running harness pod,
running the launcher, and polling the gateway's `/readyz`.
- **Before the first log line:** in a campaign run, 13.4 s passed between
  `harness_start` and the gateway's first log line.
- **To ready:** 2.8 s more until it logged `ready`.
- **ARIES's check:** saw it 0.3 s after that.

A CPU profile of the gateway at 2 CPUs (24.7 CPU-seconds in 15 s):

| Main thread's 15.2 s | Time |
| --- | --- |
| Reading `package.json` files to resolve modules | 3.8 s |
| Garbage collection | 1.9 s |
| The ES-module loader and resolution | about 2.1 s |
| `chmodSync`, when OpenClaw opens its state database | 1.1 s |
| `lstat`, `stat`, `existsSync` | about 0.9 s |

OpenClaw's own largest files take about 0.2 s each. Node's background threads
(garbage collection and compilation) use the remaining CPU-seconds.

### CPU and memory

The sweep ran 5 repetitions per level, with levels in round-robin order; all
80 runs succeeded. The full table is in
[`results/20261130-e5-2630v3/notes.md`](results/20261130-e5-2630v3/notes.md).

| Harness start, 4 GiB | 0.5 CPU | 1 CPU | 2 CPUs | 4 CPUs | 8 CPUs |
| --- | --- | --- | --- | --- | --- |
| OpenClaw | 72.8 s | 31.7 s | 14.9 s | 13.2 s | 12.7 s |
| Hermes | 36.3 s | 12.5 s | 12.0 s | 12.0 s | 11.8 s |

| Harness start, 2 CPUs | 1 GiB | 2 GiB | 4 GiB | 8 GiB |
| --- | --- | --- | --- | --- |
| OpenClaw | 19.5 s | 17.2 s | 14.9 s | 14.3 s |
| Hermes | 12.1 s | 12.1 s | 12.0 s | 12.1 s |

- **Hermes** is single-threaded: one core for about 12 s, and no more CPU or
  memory changes that.
- **OpenClaw** is CPU-bound up to about 2 cores, then serial. Below 4 GiB, Node
  sizes its heap to the limit (peak 725 MiB at 4 GiB, 390 MiB at 1 GiB) and
  collects garbage more often.

## Part B: CRIU snapshots of the harness pod

The goal for now is a snapshot restored **for the same task only**, to measure
what checkpoint and restore cost.
- **Checkpoint:** the kubelet's checkpoint API, reached through the API
  server's node proxy with the cluster's admin access. ARIES's own service
  account can't reach it.
- **Restore:** the checkpoint archive is packaged as an image with a
  checkpoint annotation, and a pod is started from that image.

### Results

| | Idle Python pod | OpenClaw gateway | Hermes harness (ARIES pod) |
| --- | --- | --- | --- |
| How it ran | Standalone | Standalone, same image, config and limits as ARIES | Created by ARIES mid-run |
| Checkpoint call | 1.3 s | 16.9 s (CRIU's dump: 1.3 s) | 21.9 s (mean of 2) |
| Archive | 4.2 MB | 291 MB (290 MB memory) | 237 MB (218 MB memory, 19 MB of files written) |
| Package as an image, then import | — | 20.6 s, then 6.2 s; 51 MB compressed | 18.0 s, then 6.8 s; 77 MB compressed |
| **Restored pod Ready** | 2.0 s | **3.8 s** | **4.3 s** |
| Works after restore | yes, carried on counting | `/readyz` says ready | `GET /v1/models` with the gateway key answers 200, as ARIES's readiness check expects |
| Fresh start, for comparison | — | 12–14 s | about 12 s |

- **Where the checkpoint's time goes:** CRIU's dump of OpenClaw took 1.3 s of
  the 16.9 s. The rest is containerd packaging the checkpoint as an image in
  its content store, then exporting the archive.
- **The run carried on.** The Hermes checkpoint froze its harness during a
  live ARIES run, which still finished and solved its task.
- **The Hermes snapshot was mid-task, not at readiness.** It was taken 15 s
  after the pod started, and ARIES sends the task the moment the harness is
  ready, so Hermes had already begun the agent's conversation.
  - **After restore:** it resumed that conversation and retried its model
    call, refused because the replay server had stopped with the run.
  - **The SSH session:** Hermes logged no error about its closed session,
    because nothing used it before the probe ended.
  - **What a same-task snapshot needs:** only ARIES can take it at the exact
    point of readiness, before it sends the task.

### What had to change

| Obstacle | Harness | What made it work | Effect on ARIES |
| --- | --- | --- | --- |
| `io_uring` mappings, which CRIU can't save | OpenClaw | The runtime's default seccomp profile (`RuntimeDefault`) blocks `io_uring`, and Node falls back without it. Node's own switch (`UV_USE_IO_URING=0`) had no effect | ARIES sets no seccomp profile today; harness pods would need one. The start time was unchanged, about 12 s |
| File locks held | OpenClaw (SQLite state database) | CRIU's `file-locks`, in `/etc/criu/runc.conf` on the node | Node configuration |
| A live TCP connection | Hermes (its SSH session to the bridge) | CRIU's `tcp-established` | The connection can't come back as it was: the restored pod has a new IP. It is restored closed (`tcp-close`); the restore works, and whether Hermes recovers at its next tool call is the open question |
| Mounts | Both | The restored pod needs exactly the original's volumes, or CRIU refuses | ARIES would create the restored pod from the same manifest |

### Open issues

- **Hermes after restore:** the restore works, but a tool call after it is
  untested. The run's bridge was gone by then, so there was nothing to call.
  Testing it needs the bridge and the replay server still running, which
  means ARIES taking the snapshot itself.
- **An ARIES-created OpenClaw pod:** only a standalone pod was snapshotted.
  ARIES's own pods would first need the seccomp profile.
- **Secrets in the snapshot:** the Hermes checkpoint's files include
  `run/aries/gateway.key`, `run/aries/hermes/model.key` and
  `run/aries/task.env`, and the keys are also in memory. Checkpoints would
  need to be owner-only, deleted with the run, and never pushed to a
  registry.
- **State after restore:**
  - The gateway's uptime continues from the original, and it reports its
    event loop as "degraded" from the clock gap. ARIES's readiness check must
    accept that.
  - The pod IP changes. Nothing in ARIES depends on it, since a restored pod
    is a new pod.
- **Cost against benefit:** making one OpenClaw snapshot took about 44 s
  (checkpoint, package, import), and restoring saves about 9–10 s. A
  snapshot would have to be restored at least five times to pay off, which
  "same task only" doesn't give.
- **Measurement meaning:** a restored harness's time should be reported as
  restore, not `harness_start`, and the CPU it used before the snapshot
  belongs to no task.

## Decisions needed

1. **Next step for both harnesses:** the restores work, but only ARIES can
   take a snapshot at readiness and then use the restored harness with a live
   bridge. Testing a tool call after restore, Hermes's closed SSH session
   included, therefore needs a prototype inside ARIES. That needs your
   agreement, since it changes the deployment contract.
2. **Seccomp for harness pods:** setting `RuntimeDefault` on ARIES's harness
   pods is needed for OpenClaw snapshots. It is also a reasonable hardening
   on its own, but it changes how every harness runs.
3. **Snapshot scope:** if the measured restore stays near 4 s, is the
   same-task snapshot enough as a measurement? A snapshot reusable across
   tasks needs the harness to load its configuration after the snapshot,
   which neither harness does today.
4. **Overhead campaign:** whether to run 10 checkpoint-and-restore cycles per
   harness for a proper table.

## Changes made for this work

| Where | What |
| --- | --- |
| `node-002` | CRIU 4.3 and `buildah` installed; `/etc/criu/runc.conf` holds `file-locks`, `tcp-established`, `tcp-close`, a log file and verbosity 4 (for debugging; revert before measuring) |
| `node-002` containerd | Checkpoint images `localhost/aries-ckpt/idle:1`, `localhost/aries-ckpt/openclaw:1` and `localhost/aries-ckpt/hermes:1`; archives in `/var/lib/kubelet/checkpoints/`, including the Hermes one with its task's keys |
| Repository | `scripts/microbench/run.sh --harness-cpus --harness-memory`; `experiments/harness-start/` (sweep, analysis, results) |

The Hermes checkpoint archive holds a task's model and gateway keys. In
replay mode the model key is the placeholder `unused` and the gateway key a
token made for that run, so nothing real leaked. The archive should still be
deleted once it is no longer needed.
