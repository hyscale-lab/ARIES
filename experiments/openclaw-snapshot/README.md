# OpenClaw snapshot

Can a warm OpenClaw gateway be snapshotted once, forked for many tasks, and
given each task's configuration after the fork, so that a task's harness skips
the 14–18 s cold start? The plan has six phases. P0 measures the baselines
on the m510 nodes and P1 works out what in OpenClaw's state is shared and
what is per task. P2 to P4 put the gateway in a Firecracker VM, then snapshot
it, fork it and configure it after the fork, and P5 is the report. Nothing
here changes ARIES.

## Testbed

Five CloudLab Utah m510 nodes: Xeon D-1548 (8 cores, 2.0 GHz), 64 GB, NVMe,
with SMT and turbo off and the clock pinned at 2.0 GHz.

| Node | Role |
| --- | --- |
| `node-000` | Kubernetes control plane (`k8s/create-cluster.sh`) |
| `node-001` | Firecracker host (P2–P4) |
| `node-002` | Kubernetes worker: the baselines |
| `node-003` | Kubernetes runner and monitoring |
| `node-004` | Docker host for P1 |

## P0: baselines

**Fresh start.** `mb-noop` replayed cold through ARIES on Kubernetes, 2 CPUs
and 4 GiB, 10 times. On the worker, from an ARIES checkout with the
recording in `.cache/microbench-replay/openclaw/recordings.jsonl` and the
derived OpenClaw image imported into containerd:

```sh
experiments/harness-start/sweep.sh --harness openclaw --address WORKER_IP \
  --prometheus URL --levels "2:4096" --reps 10 --out ~/oc-p0
python3 experiments/harness-start/analyze.py DIR   # with sweep.tsv and runs/ in DIR
```

**CRIU restore.** [`p0/criu_cycles.sh`](p0/criu_cycles.sh) checkpoints a
standalone gateway pod and restores it, as in
[`../harness-start`](../harness-start/report.md) Part B. It runs on the worker
being checkpointed, with a kubeconfig for the service account that
[`p0/criu-probe-rbac.yaml`](p0/criu-probe-rbac.yaml) creates. The worker needs
CRIU with `file-locks` in `/etc/criu/runc.conf`, and buildah.

```sh
kubectl apply -f p0/criu-probe-rbac.yaml        # as cluster-admin
kubectl -n aries-probe create token criu-probe --duration 24h   # into a kubeconfig on the worker
KUBECONFIG=~/criu-probe.kubeconfig p0/criu_cycles.sh --node NODE_NAME \
  --config harness/openclaw.json --reps 10 > criu.tsv
```

## P1: configuration after start

[`p1/reload_test.py`](p1/reload_test.py) starts a gateway in Docker from a
neutral configuration, then rewrites `openclaw.json` with one change and
measures what follows: how long until the gateway applies it, the CPU it
uses, and where the next requests go.
[`p1/fake_model.py`](p1/fake_model.py) is the model server, which records
each request's endpoint, key and model.

```sh
sudo systemd-run --unit oc-fake-model -p WorkingDirectory=$PWD \
  /bin/sh -c 'exec python3 fake_model.py 18081 18082 >> requests.jsonl'
sudo python3 reload_test.py --image IMAGE --host-ip 172.17.0.1 --model-log requests.jsonl \
  --mode idle --reps 5 --out idle.jsonl --log-dir logs
python3 analyze.py idle.jsonl
```

`--mode loop` sends requests back to back while the change lands, instead of
waiting for it.

## P2: the gateway in a Firecracker VM

[`vm/build-rootfs.sh`](vm/build-rootfs.sh) exports the derived OpenClaw image
into an ext4 root filesystem. [`vm/aries-init`](vm/aries-init) is the guest's
PID 1: it mounts the basics, copies the configuration drive to `/run/aries`,
and starts the gateway as ARIES's launcher does.
[`vm/fcbench.py`](vm/fcbench.py) boots VMs, takes the S1 snapshot (warm, after
two requests) and restores it, timing each step to `/readyz` and to the first
requests. It needs Firecracker, a guest kernel in the work directory, and
`fake_model.py` listening on the host end of `tap0`.

```sh
sudo vm/build-rootfs.sh work
sudo python3 vm/fcbench.py --work work boot --reps 5
sudo python3 vm/fcbench.py --work work snapshot --settle 30
sudo python3 vm/fcbench.py --work work restore --reps 5 [--drop-caches]
```

## P4: a task's configuration in a restored VM

[`vm/guest-agent.js`](vm/guest-agent.js) runs in the guest next to the
gateway. Over the guest's private network, it:
- sets the guest clock;
- writes files into `/run/aries`;
- calls `secrets.reload` through OpenClaw's own gateway client.

`inject` restores a clone and gives it a sandbox target (`target`). It can
also give the clone its own gateway token:
- `target-secret`: replaces the token's secret value and calls
  `secrets.reload`, with no restart;
- `target-token`: switches to a new secret id, which restarts the gateway.

```sh
sudo python3 vm/fcbench.py --work work --name s1aries --config aries snapshot --settle 30
sudo python3 vm/fcbench.py --work work --name s1aries inject --variant target-secret --reps 5
```

## Results

`results/20261217-m510/` holds each phase's data and notes; raw runs are not
committed.
