# OpenClaw snapshot: P0 and P1 results

2026-12-17, CloudLab Utah m510: Xeon D-1548 (8 cores, 2.0 GHz), SMT and
turbo off, clock pinned at 2.0 GHz. OpenClaw 2026.7.1 with the DeepSeek
provider plugin preinstalled (the derived image ARIES runs), 2 CPUs and
4 GiB throughout.

## P0: baselines

### Fresh start through ARIES (Kubernetes)

`mb-noop`, replayed and cold, 10 runs on `node-002`, all solved
(`p0-fresh/sweep.tsv`; raw runs not committed).

| Phase | Mean ± sd (s) |
| --- | --- |
| `harness_prepare` (pod created, idle) | 3.45 ± 0.41 |
| `harness_start` (files in, launcher, `/readyz`) | **17.67 ± 0.64** |
| `harness_run` (`mb-noop`'s single request) | 5.18 ± 0.17 |
| `sandbox_start` (alongside the harness) | 2.83 ± 0.45 |

Start-up to the first request is about 21 s, against about 18 s on the d430
nodes (`../../harness-start`). Peak harness memory is 727 ± 23 MiB.

### CRIU checkpoint and restore (Kubernetes)

`p0/criu_cycles.sh`, 10 cycles on `node-002`: a standalone gateway pod with
the configuration of one of the runs above, the `RuntimeDefault` seccomp
profile and CRIU's `file-locks` (`p0-criu/criu.tsv`).

| Step | Mean ± sd | Median |
| --- | --- | --- |
| Fresh pod to gateway `ready` | 16.06 ± 0.47 s | 15.98 s |
| Checkpoint call | 30.82 ± 1.59 s | 31.18 s |
| Archive | 664 ± 59 MB | 682 MB |
| Package as an image (buildah) | 50.36 ± 4.15 s | 51.61 s |
| Import into containerd | 12.31 ± 0.89 s | 12.52 s |
| **Restored pod Ready** | **4.92 ± 0.42 s** | 5.00 s |
| Restored `/readyz` ready | 5.49 ± 0.47 s | 5.52 s |

- **Snapshot cost:** about 93 s to make one snapshot (checkpoint, package,
  import), which saves about 10.5 s per restore.
- **Archive size:** the archives are more than twice the 291 MB of the
  earlier test on d430 (`../../harness-start/report.md`). That test's pod had
  a different history before its checkpoint; the cause is not investigated.
  One cycle here, at 495 MB, was also faster to checkpoint and package.

## P1: configuration after start (Docker, `node-004`)

`p1/reload_test.py` starts a gateway from a neutral configuration, then
rewrites `openclaw.json` with one change. The model server is
`p1/fake_model.py`, which answers at once and records each request's
endpoint, key and model, so the timings are the gateway's own.

- **Cold start in Docker:** 13.99 ± 0.14 s to `/readyz`, using
  21.3 ± 0.2 CPU-seconds (n=27).
- **Requests:** the first request after ready takes 3.52 ± 0.16 s, and later
  requests 1.36 ± 0.06 s. Even a request whose model answers instantly costs
  the gateway about 1.3 s and 1.5 CPU-seconds.

### What follows a change (idle mode)

The clone sends nothing until the gateway logs that it has applied the
change (`idle.jsonl`, `idle-token-sandbox.jsonl`):

| Change | n | Applied after | CPU-s in the next 15 s | First request | It went to |
| --- | --- | --- | --- | --- | --- |
| None (control) | 6 | — | 2.5 | 1.61 s | neutral |
| Tool deny list | 5 | not logged: read when used | 0.0 | 1.74 s | neutral |
| Sandbox SSH target | 5 | not logged: read when used | 0.1 | no requests | — |
| Model endpoint, model and key | 6 | 1.03 ± 0.08 s | **16.4 ± 0.5** | 1.50 s | task |
| Models and tools | 5 | 0.98 ± 0.05 s | **16.8 ± 0.9** | 1.62 s | task |
| Gateway token (in-process restart) | 5 | 2.10 ± 0.25 s | 2.9 | 1.75 s | — |
| Everything, token included (one restart) | 5 | 2.22 ± 0.24 s | 2.5 | 1.77 s | task |

- **"Applied after":** for a hot reload, until the gateway logs "config hot
  reload applied"; for the token, until it logs `ready` again after its
  in-process restart.
- **Tool deny list and sandbox target:** the gateway logs only "config change
  detected" and nothing more. Neither reloads anything.
- **Verifying the sandbox target:** no request reached a sandbox here, so
  whether the next session uses the new target is checked in P4.

### With requests in flight (loop mode)

Requests are sent back to back while the change lands (`loop.jsonl`):

| Change | n | Task endpoint reached | Slowest request |
| --- | --- | --- | --- |
| Model endpoint, model and key | 5 | 11.5 ± 0.6 s | 10.1 ± 0.6 s |
| Models and tools | 5 | 11.5 ± 0.3 s | 10.1 ± 0.3 s |
| Everything, token included | 5 | in 1 of 5 runs | 1.7 ± 0.2 s |

- **The request in flight during a models reload:** it stalls for about
  10 s and is then answered from the old endpoint.
- **A restart with requests in flight:** OpenClaw defers it "until N
  operation(s) complete", and a steady stream of requests starves it.

### Why a models change costs so much

From OpenClaw's reload handler and `p1/thread_probe.py` (`thread-probe.txt`),
a models change does three things after "applied":
- **Rebuilds the context-window cache and model catalog:** 7.3 CPU-seconds
  on the gateway's main thread, which also stalls requests.
- **Re-warms provider authentication in a new worker thread:** about
  5.5 CPU-seconds. A worker is a fresh V8 isolate, so it loads its modules
  again.
- **Keeps V8's helper threads busy:** garbage collection and compilation, 5.0
  CPU-seconds.

That is 17.8 CPU-seconds in all, about 8 s on both cores. The catalog rebuild
runs only for changes under `models.*`, `agents`, `agents.defaults` itself,
`agents.list.*` and the workspace path. A sandbox target change under
`agents.defaults.sandbox` doesn't trigger it.

### What ARIES changes per task

Two ARIES runs' `harness/openclaw.json` files differ only in
`agents.defaults.sandbox.ssh.target` (the task's sandbox through the
bridge). The rest of the per-task difference is secrets: the gateway
token, which ARIES passes in `OPENCLAW_GATEWAY_TOKEN`, and the task's
keys. The model endpoint, model, key and tool policy are the same for every
task of a run.

### What the gateway writes

| Path under `/home/node/.openclaw` | When | Class |
| --- | --- | --- |
| Image files, `node_modules`, the DeepSeek plugin | In the image | Shared, read-only |
| `agents/main/agent/models.json` | Start-up | Shared within a run (the model configuration) |
| `workspace/` (`git init`; `AGENTS.md`, `SOUL.md`, `BOOTSTRAP.md` and others) | First request | Shared: the same for every task. It's why the first request takes 3.5 s and later ones 1.35 s |
| `agents/main/sessions/*` (transcript, trajectory, index) | Each request | Per task, created fresh |
| `state/openclaw.sqlite*` | Start-up and each request | Per task |
| `identity/device.json` | Start-up | A per-gateway identity. Clones of one snapshot would share it; P3 must check what it is used for |

### What this means for the snapshot point

- **S1, warm with the run's model configuration:** take the snapshot after
  start-up and one warm-up request, with the run's model configuration
  already in place, so the catalog and the provider-auth warm-up are done
  before it.
  - **After the fork:** write the task's sandbox target (read when used,
    nothing reloads) and the task's token, which needs a restart, about 2.1 s
    and 2.9 CPU-seconds.
  - **Don't change models after the fork:** a models change sets off about
    8 s of work on both cores and stalls requests.
- **The restart keeps the warm state:** the first request after it took
  1.75 s, not the 3.5 s of a gateway's first request, because the workspace
  and caches survive it.
- **What still needs testing:**
  - that the warm-up request's session is not visible to the task;
  - whether the gateway token can be replaced without a restart, for
    example with OpenClaw's `secrets.reload`.
- **Restart against reload:** a gateway restart is far cheaper than a
  models hot reload, because the restart keeps Node's loaded modules while
  the reload reloads modules in a worker.
- **Plain model hot reload as the alternative:** it would make the snapshot
  reusable across runs, at the cost of the 8 s re-warm.

## P2: OpenClaw in a Firecracker VM (`node-001`)

Setup:
- **Firecracker:** v1.18.0 on `node-001`, with the Firecracker CI guest
  kernel 6.1.155.
- **Guest:** 2 vCPUs and 4 GiB. Its root filesystem is the derived image
  exported to ext4 (`vm/build-rootfs.sh`), and `vm/aries-init` is PID 1.
- **Configuration:** the neutral configuration on a separate read-only
  drive.
- **Network and model:** the gateway is reached through a tap device;
  `fake_model.py` runs on the host.
- **Measurement:** `vm/fcbench.py`, with `/readyz` polled over HTTP every
  5–20 ms and CPU from the Firecracker process, vCPU threads included
  (`p2/fcbench.jsonl`).

| | Ready | CPU-s to ready | First request | Second request | Firecracker RSS |
| --- | --- | --- | --- | --- | --- |
| Fresh boot (n=5) | 23.80 ± 0.67 s | 29.4 | 3.59 s | 1.48 s | 862 MiB |
| **Restore from S1**, snapshot files in the host's page cache (n=5) | **0.138 ± 0.051 s** | 0.11 | 2.24 s | 1.90 s | 420 MiB |
| Restore from S1, page cache dropped (n=5) | 0.772 ± 0.041 s | 0.53 | 3.72 s | 2.25 s | 384 MiB |

The S1 snapshot:
- **When:** after ready, two warm-up requests and 30 s idle.
- **Pause:** 0.02 s. **Writing it:** 10.3 s.
- **Memory file:** 4096 MiB, the whole guest memory.
- **Disk:** 1.4 GB allocated.
- **Loading and resuming:** 32 ms.

- **Fresh boot is slower than the container** (23.8 s, against 14.0 s in
  Docker). The guest kernel reaches init in 1.5 s, but the gateway then
  needs about 20 s to log its first line, against 9–11 s in a container.
  Node reads thousands of small module files through virtio-blk into an
  empty guest page cache, where a container reads them from the host's page
  cache.
- **Restore removes the start entirely.** `/readyz` answered 0.14 s after
  the Firecracker process started, and the restore used 0.1 CPU-seconds.
- **Requests after a restore are slower at first:** the first two took
  2.2 s and 1.9 s, against 1.48 s warm in the original VM. Guest memory is
  mapped from the snapshot file and faulted in on use: Firecracker's RSS is
  420 MiB after two requests, against 862 MiB for the booted VM. With the
  page cache dropped, those faults read from disk, and the first request
  took 3.7 s.
- **Start to the first answered request:**
  - fresh container: about 17.5 s (14.0 s plus 3.5 s);
  - CRIU restore: about 9 s (5.5 s to ready plus a first request; that
    request wasn't timed in P0);
  - VM restore: **about 2.4 s** (0.14 s plus 2.24 s).

## P4: a task's configuration in a restored VM (`node-001`)

The S1 snapshot for P4 boots with the run's configuration as ARIES writes it:
- **Model and tools:** the run's model, its tool policy and an SSH sandbox.
- **Placeholder values:** a sandbox target that answers nothing, and a
  gateway token held as a file SecretRef (`/tokenA` in
  `/run/aries/secrets.json`).
- **Guest agent:** `vm/guest-agent.js` starts with the gateway, so it is
  warm in the snapshot too.

Per repetition, a clone is restored and given its task's values over the
agent:
1. set the guest clock;
2. write `secrets.json`, then `openclaw.json`;
3. for the token variants, wait until the task's token is accepted and the
   snapshot's token is refused (401);
4. send two requests.

Times are from the Firecracker process's start, n=5 each
(`p4/inject.jsonl`). The CPU column covers the whole run, two requests
included.

| What the clone is given | Applied | First request | **First answer** | Second request | CPU-s | RSS |
| --- | --- | --- | --- | --- | --- | --- |
| Nothing: plain restore | n/a | 2.62 s | **2.75 s** | 1.95 s | n/a | n/a |
| Sandbox target only (the snapshot's token is kept) | read at use | 2.96 s | **3.38 s** | 1.89 s | 7.1 | 436 MiB |
| Target, and its token as the new value of the snapshot's secret id, reloaded by the agent's warm gateway client (`secrets.reload`) | 1.52 s | 2.07 s | **3.84 s** | 1.64 s | 7.5 | 481 MiB |
| The same, reloaded by `openclaw secrets reload` | 6.64 s | 2.10 s | 8.75 s | 1.46 s | 13.8 | 768 MiB |
| Target, and its token under a new secret id (in-process restart) | 4.29 s | 2.18 s | 6.47 s | 1.44 s | 10.7 | 597 MiB |

- **The sandbox target needs no reload.** The gateway logs "config change
  detected" and nothing more, as in P1: it reads the target when a sandbox
  is made.
- **The token can change without a restart.** Rewrite the value behind the
  token's secret id, then call `secrets.reload`. The swap is atomic:
  - the old token is refused right after, and the task's token accepted;
  - the RPC took 0.2 s in the gateway, and 0.75–0.94 s including the
    client's connect;
  - the call itself fails with "gateway closed (4001): gateway auth
    changed", because the gateway closes every connection when its auth
    changes, the caller's included;
  - the agent loads OpenClaw's own gateway client (`callGateway` from
    `/app/dist`) when it starts, so the client is warm in the snapshot.
- **The CLI and the restart are both slower.** Running `openclaw secrets
  reload` starts a fresh Node process in the guest: 6.4 s and 6 CPU-s.
  Changing the token's secret id restarts the gateway in process: 4.3 s to
  apply, with 2 s of it in shutdown.
- **The guest clock must be set after restore.** It still reads the
  snapshot's time: it ran 14–114 s behind the host, behind by however long
  the snapshot had been on disk.
  - The agent sets it from the host's time (`date -s`).
  - After that, the guest was 45–81 ms behind the host, about the request's
    own round trip.
  - Production would want the kernel to do this, through VMGenID or
    VMClock, or the guest to run NTP or PTP.
- **The host's ARP entry for the guest must be permanent.** When a VM
  exits, the host's entry for its address fails. Without a permanent entry,
  1 in 2 to 4 of 5 restores waited about 1 s for ARP to retry before the
  guest answered. With a permanent entry (`ip neigh replace … nud
  permanent`), 5 of 5 answered within 0.2 s. An orchestrator knows each
  clone's MAC.
- **Every clone carries the snapshot's warm-up sessions.** It holds 4
  session transcripts after two requests: the snapshot's two warm-up
  requests plus its own. A task's requests start new sessions, so the
  warm-up isn't in the task's context. But the warm-up transcripts are in
  every clone's state directory and in the run's output, unless they are
  removed before the snapshot or excluded from what is collected.

## P3: many clones from one snapshot (`node-001`)

How the clones were run (`vm/clones.py`, P4's S1 snapshot):
- **Starting together:** 1, 2, 4, 8 and 16 clones restored at the same
  time, 3 repetitions per count (`p3/clones.jsonl`).
- **Same guest network, separate namespaces:** every clone keeps the
  snapshot's guest network (172.16.0.2 behind `tap0`) inside its own network
  namespace. A veth pair and NAT reach its gateway and agent, and carry its
  model traffic to the host.
- **Own disk, shared memory file:** each clone has its own copy of the disk.
  All map the same memory file, kept in the host's page cache.
- **Task given as in P4:** clock, sandbox target, then its own token through
  `secrets.reload`. Then two requests.

The node has 8 cores and each clone has 2 vCPUs, so 8 clones give 16 vCPUs
and 16 clones give 32.

| Clones | Ready | Token applied | First answer (mean / max) | Second request | Firecracker RSS | PSS | Shared with other clones | Host memory per clone |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 1 | 0.16 s | 2.02 s | 3.98 / 4.29 s | 1.57 s | 493 MiB | 493 MiB | 0 | 220 MiB |
| 2 | 0.13 s | 1.94 s | 3.94 / 4.16 s | 1.52 s | 487 MiB | 349 MiB | 277 MiB | 192 MiB |
| 4 | 0.13 s | 1.85 s | 4.04 / 4.41 s | 1.68 s | 486 MiB | 274 MiB | 284 MiB | 204 MiB |
| 8 | 0.17 s | 1.74 s | 4.28 / 4.48 s | 1.94 s | 487 MiB | 239 MiB | 283 MiB | 203 MiB |
| 16 | 0.28 s | 3.73 s | 8.82 / 9.77 s | 3.89 s | 487 MiB | 222 MiB | 283 MiB | 211 MiB |

"Host memory per clone" is the growth in the host's used memory, page cache
excluded, divided by the number of clones.

- **Every clone worked:** 93 clones across 15 rounds, all 186 requests
  answered.
- **Ready time barely grows:** 0.13–0.28 s even with 16 clones started at
  once.
- **Clones are cheap in memory:**
  - each clone adds about 200 MiB of private memory: the guest pages it
    writes (`Private_Dirty`);
  - about 283 MiB of each clone's resident memory is snapshot pages shared
    through the page cache;
  - 16 clones used 3.3 GiB in all, against 862 MiB for one fresh boot, so
    16 booted VMs would need about 13.8 GiB.
- **Up to 8 clones, latency holds:** first answers took 3.9–4.3 s. That is
  16 vCPUs on 8 cores.
- **At 16 clones, everything takes twice as long:** 8.8 s to the first
  answer, with requests at 5.1 s and 3.9 s. The node is CPU-bound: each
  clone uses about 6–7.5 CPU-seconds for its restore, its configuration and
  two requests.
- **A 9 s stall, found and fixed:** each namespace's tap must have the MAC
  of the tap the snapshot was taken behind. The restored guest has that MAC
  in its ARP cache, and with any other MAC it got no replies until the entry
  expired, about 9 s. With the MAC copied, the stall is gone.

### Clone safety: what every clone shares

`p3/random.jsonl`: 4 clones, 2 rounds, read through the guest agent after the
task's two requests.

| Value | Distinct across 8 clones |
| --- | --- |
| Kernel: `boot_id`, `/proc/sys/kernel/random/uuid` | 8 (different) |
| Gateway's chat completion ids (`chatcmpl_…`) | **1 (same in every clone)** |
| Node `crypto.randomUUID()` | **1** |
| Node `crypto.randomUUID({disableEntropyCache: true})` | **1** |
| Node `crypto.randomBytes(16)` (OpenSSL's generator) | **1** |
| Gateway device identity (`identity/device.json`) | **1** |

- **The kernel is fine.** It gives every clone fresh randomness: the guest
  kernel has VMGenID support, and Firecracker provides the device.
- **User-space random state is copied, though:** Node's random-byte cache
  and OpenSSL's generator are in the snapshot's memory, and nothing reseeds
  them after a restore. Every clone, in every round, produced the same
  "random" values.
- **The consequences:**
  - **Identifiers:** run, session and completion ids repeat across clones,
    and so across the runs whose results ARIES collects.
  - **Cryptography:** worse, the same OpenSSL state means the same TLS
    client randoms and key shares, so clones open their TLS connections to
    a real model provider with identical secrets.
  - **Device identity:** every clone also has the same gateway device key
    pair.
- **The fix has to be one of these:**
  - reseed user space after restore, which neither Node nor OpenSSL exposes
    a hook for;
  - snapshot before the gateway's process starts, which gives up the warm
    start;
  - restart only the parts that hold the state;
  - or accept the risk with TLS terminated outside the VM.

## CPU and memory of each start, measured alike

Reruns that fill the gaps in one comparison: CPU-seconds until the harness is
ready, and one instance's memory. All use replays or the fake model.

| How the harness starts | CPU-s to ready | Memory | Source |
| --- | --- | --- | --- |
| Gateway pod with an ARIES run's configuration (Kubernetes, `node-002`) | 21.97 ± 0.29 | 693 MiB at ready | `p0-criu/criu-cgroup.tsv`, n=5 |
| Fresh container (Docker, `node-004`) | 21.3 | 693 MiB at ready, 763 MiB after 3 requests (peak 775) | `p1/memory.jsonl`, n=5 |
| CRIU restore of that pod | 1.40 ± 0.06 | 703 MiB at ready | `p0-criu/criu-cgroup.tsv`, n=5 |
| Restore + target and token (agent, `secrets.reload`) | 0.11 at ready, 2.72 ± 0.13 when the token is in force | 481 MiB after 2 requests | `p4/inject-cpu.jsonl`, n=5 |

- **Where the numbers come from:**
  - Containers: the container's own cgroup (`cpu.stat`, `memory.current`,
    `memory.peak`).
  - Firecracker: its process, vCPU threads included, and its resident memory.
- **CRIU's CPU:** the restored container's cgroup is new, so it counts only
  what ran in the container after the restore began. CRIU's own work outside
  the cgroup is not included.
- **Restore with a token:** in this rerun, the token was in force 1.92 s
  after the restore began and the first answer came at 3.99 s. P4 measured
  1.52 s and 3.84 s; the agent's `secrets.reload` call took about 1.5 s here,
  against 0.9 s in P4.
