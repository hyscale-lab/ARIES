# OpenClaw snapshot

**Question:** a task's OpenClaw harness spends about 20 s starting before it
can do anything. Can a warm gateway be snapshotted once, cloned for many
tasks, and given each task's configuration after the clone?

**Answer so far:** yes. A warm OpenClaw VM restored from a Firecracker
snapshot:
- is ready in **0.14 s**;
- takes its task's sandbox target and gateway token without a restart;
- answers its first request about **4 s** after the restore starts.

16 clones of one snapshot run side by side at about **200 MiB** of host
memory each. Clones of the original image share user-space random state; a
different base image and a reseed after the restore fix that
([Random state in clones](#random-state-in-clones)).

Nothing here changes ARIES. Data and full notes are in
[`results/20261217-m510/notes.md`](results/20261217-m510/notes.md).

## Headline numbers

![Time until an OpenClaw harness answers its first request](results/20261217-m510/start-latency.svg)

![Host memory per OpenClaw harness](results/20261217-m510/memory.svg)

The charts are drawn by
[`results/20261217-m510/charts.py`](results/20261217-m510/charts.py) from the
means below.

| How the harness starts | Ready | First answer | Cost |
| --- | --- | --- | --- |
| Fresh, through ARIES on Kubernetes (today) | 17.7 s | ≈ 21 s | 727 MiB per harness |
| Fresh, in Docker | 14.0 s | ≈ 17.5 s | 21 CPU-s |
| Fresh, in a Firecracker VM | 23.8 s | ≈ 27 s | 29 CPU-s, 862 MiB |
| CRIU restore of a container | 5.5 s | not measured | 93 s and 664 MB to make each checkpoint |
| **Firecracker snapshot restore** | **0.14 s** | **≈ 2.4 s** | 0.1 CPU-s to ready |
| **…and given its task's target and token** | **0.12 s** | **3.8 s** | about 200 MiB per clone |

## How it works

```text
 once per run                                     per task
 ────────────                                     ────────
 boot VM with the run's model config    ┌──────►  restore clone (0.1 s)
 wait until ready, send 2 warm-ups      │         set clock               ┐
 pause, write snapshot (≈10 s, 4 GiB)  ─┘         write sandbox target    │ guest agent
                                                  swap token (secrets     │ (0.9 s)
                                                    .reload, no restart)  ┘
                                                  run the task
```

What is **shared** across clones (in the snapshot):
- the guest kernel, the loaded Node modules and the warm gateway;
- the run's model and tool configuration.

What is **per task** (written after the restore):
- the sandbox SSH target: read when a sandbox is made, so no reload is needed;
- the gateway token: a new value behind the same secret id, then
  `secrets.reload`;
- the clock.

The model configuration stays in the snapshot. Changing it after the clone
costs about 16 CPU-seconds of reloading.

## Results by phase

### P0: baselines (Kubernetes, `node-002`)

- **A fresh start, the way ARIES runs it today:**
  - harness start 17.67 ± 0.64 s, and 21 s before the first request;
  - 727 MiB peak memory;
  - 10 replayed `mb-noop` runs.
- **CRIU checkpoint and restore of the gateway container:**
  - restored and ready in 5.49 ± 0.47 s;
  - but each checkpoint takes about 93 s to make: checkpoint, package and
    import;
  - and is 664 MB.

### P1: what a running gateway pays for a configuration change (Docker, `node-004`)

| Change | How OpenClaw applies it | Time | CPU-s |
| --- | --- | --- | --- |
| Tool policy, sandbox target | read when used; no reload | 0 | ≈ 0 |
| Gateway token | in-process restart, warm state kept | 2.1 s | 2.9 |
| Model provider | hot reload, then rebuilding the model catalogue | 1.0 s + background work | 16.4 |

### P2: the gateway in a Firecracker VM (`node-001`)

| | Ready | First request | Second request | Firecracker RSS |
| --- | --- | --- | --- | --- |
| Fresh boot | 23.80 ± 0.67 s | 3.59 s | 1.48 s | 862 MiB |
| Restore, snapshot in the page cache | **0.14 ± 0.05 s** | 2.24 s | 1.90 s | 420 MiB |
| Restore, page cache dropped | 0.77 ± 0.04 s | 3.72 s | 2.25 s | 384 MiB |

- **Making the snapshot:** a 0.02 s pause, and 10 s to write it.
- **Restoring it:** loading and resuming take 32 ms.
- **The first request after a restore is slower:** guest memory is faulted
  in from the snapshot file as it is used.

### P4: giving a restored VM its task

| What the clone is given | Applied | First answer |
| --- | --- | --- |
| Nothing (plain restore) | n/a | 2.75 s |
| Sandbox target only | read at use | 3.38 s |
| **Target + own token, swapped by `secrets.reload` through the guest agent** | **1.52 s** | **3.84 s** |
| Target + own token, by `openclaw secrets reload` (a new Node process) | 6.64 s | 8.75 s |
| Target + token under a new secret id (in-process restart) | 4.29 s | 6.47 s |

Two problems found and fixed along the way:
- **The guest clock:** it still read the snapshot's time, 14–114 s behind
  the host. The agent now sets it.
- **A 1 s ARP stall after each restore:** the host now keeps a permanent
  neighbour entry for the guest.

### P3: many clones from one snapshot

All clones were started together. Each gets its task as in P4, then sends
two requests. The node has 8 cores, and each clone has 2 vCPUs.

| Clones | Ready | First answer (mean / max) | Host memory per clone | Shared per clone |
| --- | --- | --- | --- | --- |
| 1 | 0.16 s | 3.98 / 4.29 s | 220 MiB | n/a |
| 4 | 0.13 s | 4.04 / 4.41 s | 204 MiB | 284 MiB |
| 8 | 0.17 s | 4.28 / 4.48 s | 203 MiB | 283 MiB |
| 16 | 0.28 s | 8.82 / 9.77 s | 211 MiB | 283 MiB |

- **Every clone worked:** 93 clones, all 186 requests answered.
- **Memory:** 16 clones used 3.3 GiB, where 16 booted VMs would need about
  13.8 GiB.
- **Latency holds up to 8 clones.** At 16, that is 32 vCPUs on 8 cores: the
  node is CPU-bound and latency doubles.
- **Networking:** each clone runs in its own network namespace with the
  snapshot's guest address. Its tap must have the snapshot tap's MAC, or
  the guest's stale ARP entry stalls it for about 9 s.

## Random state in clones

Node's and OpenSSL's random state is copied with the snapshot, so clones of
the original image repeat each other's ids and even their TLS keys. The
kernel is fine: it reseeds after a restore, through VMGenID.

Different values among 8 clones (3 rounds):

| | TLS key share | Completion ids |
| --- | --- | --- |
| Original image | **1** | **1** |
| AWS's snapshot-safe OpenSSL alone | **1** | **1** |
| …and a reseed after the restore | 8 | **1** |
| …and Node's random caches off | 8 | 8 |

- **The fix has three parts:** an Amazon Linux image whose Node uses that
  OpenSSL (`vm/snapsafe.Dockerfile`), a reseed by the guest agent right after
  the restore (`vm/sysgenid-bump.c`), and a preload that turns off Node's
  caches (`vm/uncached-random.js`).
- **Cost:** about 0.08 s per restore.
- **Still shared:** anything drawn between the restore and the reseed, and
  two values that do no harm here: `Math.random()` (retry delays and log
  labels) and the gateway's device identity (pairing with other gateways and
  devices, which ARIES does not use).

Details: [`results/20261219-m510/notes.md`](results/20261219-m510/notes.md).

## Next

- Run an ARIES task on the Amazon Linux image, and reseed before the gateway
  can serve anything.
- Make the first requests after a restore faster:
  - prefetch the snapshot's memory;
  - use huge pages;
  - fault memory in through userfaultfd.
- P5: a report under `report.md`.

## Testbed

Five CloudLab Utah m510 nodes: Xeon D-1548 (8 cores, 2.0 GHz), 64 GB, NVMe,
with SMT and turbo off and the clock pinned at 2.0 GHz.

| Node | Role |
| --- | --- |
| `node-000` | Kubernetes control plane (`k8s/create-cluster.sh`) |
| `node-001` | Firecracker host (P2–P4), Firecracker v1.18.0, guest kernel 6.1 |
| `node-002` | Kubernetes worker: the P0 baselines |
| `node-003` | Kubernetes runner and monitoring |
| `node-004` | Docker host for P1 |

All runs use replays or a fake model server, never a paid model.

## Layout

| Path | What it is |
| --- | --- |
| [`p0/criu_cycles.sh`](p0/criu_cycles.sh), [`p0/criu-probe-rbac.yaml`](p0/criu-probe-rbac.yaml) | CRIU checkpoint and restore cycles on a Kubernetes worker |
| [`p1/reload_test.py`](p1/reload_test.py), [`p1/analyze.py`](p1/analyze.py) | Configuration changes to a running gateway in Docker |
| [`p1/fake_model.py`](p1/fake_model.py) | OpenAI-compatible model server that records each request |
| [`vm/build-rootfs.sh`](vm/build-rootfs.sh) | Derived OpenClaw image to an ext4 root filesystem |
| [`vm/aries-init`](vm/aries-init) | The guest's PID 1: mounts, configuration drive, guest agent, gateway |
| [`vm/guest-agent.js`](vm/guest-agent.js) | In-guest agent: clock, files, `secrets.reload`, clone checks |
| [`vm/fcbench.py`](vm/fcbench.py) | Boot, snapshot, restore and per-task injection of one VM |
| [`vm/snapsafe.Dockerfile`](vm/snapsafe.Dockerfile), [`vm/sysgenid-bump.c`](vm/sysgenid-bump.c), [`vm/uncached-random.js`](vm/uncached-random.js) | The image, reseed and preload that give clones their own random state |
| [`vm/clones.py`](vm/clones.py) | N clones of one snapshot at once, each in its own network namespace |
| [`results/20261217-m510/`](results/20261217-m510/) | Data and notes for every phase (raw runs not committed), and the README's charts (`charts.py`) |

## Reproducing

**P0, fresh start:** on the worker, from an ARIES checkout with the
recording in `.cache/microbench-replay/openclaw/recordings.jsonl` and the
derived image imported into containerd.

```sh
experiments/harness-start/sweep.sh --harness openclaw --address WORKER_IP \
  --prometheus URL --levels "2:4096" --reps 10 --out ~/oc-p0
python3 experiments/harness-start/analyze.py DIR
```

**P0, CRIU:** on the worker. It needs CRIU with `file-locks` in
`/etc/criu/runc.conf`, and buildah.

```sh
kubectl apply -f p0/criu-probe-rbac.yaml        # as cluster-admin
kubectl -n aries-probe create token criu-probe --duration 24h   # into a kubeconfig on the worker
KUBECONFIG=~/criu-probe.kubeconfig p0/criu_cycles.sh --node NODE_NAME \
  --config harness/openclaw.json --reps 10 > criu.tsv
```

**P1:** on a Docker host. `--mode loop` sends requests while the change
lands, instead of waiting for it.

```sh
sudo systemd-run --unit oc-fake-model -p WorkingDirectory=$PWD \
  /bin/sh -c 'exec python3 fake_model.py 18081 18082 >> requests.jsonl'
sudo python3 reload_test.py --image IMAGE --host-ip 172.17.0.1 --model-log requests.jsonl \
  --mode idle --reps 5 --out idle.jsonl --log-dir logs
python3 analyze.py idle.jsonl
```

**P2–P4:** on a host with Firecracker and `/dev/kvm`.
- **Work directory:** `work/` holds the guest kernel (`vmlinux`).
- **Model server:** `fake_model.py` listens on 18081 and 18082.
- **Where to run:** from the directory that holds `work/`, because a
  snapshot names its drives by relative path.

```sh
sudo vm/build-rootfs.sh work                                       # root filesystem
sudo python3 vm/fcbench.py --work work boot --reps 5               # P2: fresh boots
sudo python3 vm/fcbench.py --work work snapshot --settle 30        # P2: S1 snapshot
sudo python3 vm/fcbench.py --work work restore --reps 5            # P2: restores
sudo python3 vm/fcbench.py --work work --name s1aries --config aries snapshot --settle 30
sudo python3 vm/fcbench.py --work work --name s1aries inject --variant target-secret --reps 5   # P4
sudo python3 vm/clones.py --work work --counts 1,2,4,8,16 --reps 3 # P3
```

**Random state:** build the image, then repeat the last steps with its root
filesystem.

```sh
sudo docker build -t openclaw-snapsafe --build-arg OPENCLAW=IMAGE -f vm/snapsafe.Dockerfile vm
sudo vm/build-rootfs.sh safe openclaw-snapsafe                     # safe/ also needs vmlinux
sudo python3 vm/fcbench.py --work safe --name s1aries --config aries snapshot --settle 30
sudo python3 vm/clones.py --work safe --counts 8 --reps 3 --reseed
```

`inject` variants:
- `target`: sandbox target only;
- `target-secret`: the token as a new secret value, then `secrets.reload`;
- `target-token`: the token under a new secret id, which restarts the
  gateway.

Add `--cli` to `target-secret` to reload through the `openclaw` CLI instead.
