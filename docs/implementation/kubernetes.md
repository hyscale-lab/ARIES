# Kubernetes implementation

[`pkg/deployment/kubernetes`](../../pkg/deployment/kubernetes/kubernetes.go)
implements the [deployment contract](../design/deployment.md) on pods, so the
existing harness, sandbox and bridge components run on a cluster unchanged. It is
selected per component with `deployment.backend: "kubernetes"`; see
[deployment configuration](../configuration.md#kubernetes-deployment). Cluster
bootstrap, the Helm chart and the runner host are covered in
[`k8s/`](../../k8s/README.md).

## Placement

The Runner is a host process, not a pod. It reaches the cluster only through the
`kubectl` binary and the context that resolves, from Invitro's loader node or
from any machine with a route to the API server. Every runtime is one pod in a
single namespace:

```mermaid
flowchart LR
    M[Model API]

    subgraph HOST[Runner host]
        R[ARIES process<br/>Runner and Recorder]
    end

    subgraph CLUSTER[Kubernetes cluster]
        PROM[Prometheus]

        subgraph NS[Namespace aries]
            B[Bridge pod<br/>one per run]

            subgraph TASK[One per task occurrence]
                H[Harness pod<br/>OpenClaw or Hermes]
                S[Sandbox pod<br/>task image]
                NP{{NetworkPolicy<br/>deny ingress}}
            end
        end
    end

    R -- "kubectl: create, exec, delete pods and policies" --> NS
    R -. "port-forward: gateway" .-> H
    R -. "port-forward: gRPC control" .-> B
    R -. "pod metrics" .-> PROM
    H -- "model requests" --> M
    H -- "SSH or gRPC tool calls" --> B
    B -- "kubectl exec" --> S
    NP -.- S
```

Solid arrows are the paths a task uses; dotted arrows are the Runner's own
control and measurement connections. The figure leaves out the API server,
which every `kubectl` arrow actually passes through. In particular, the bridge
and the Runner reach a sandbox pod through the API server's exec endpoint, never
by connecting to it directly, which is why its NetworkPolicy can deny all
ingress.

| Runtime | Lifetime | Reached by |
| --- | --- | --- |
| Sandbox pod | One per task occurrence, plus fresh evaluation sandboxes | Runner and bridge, through `kubectl exec` |
| Harness pod | One per task occurrence | Runner, through a port-forward to its gateway |
| Bridge pod | One per run | Runner (gRPC control, port-forward); harness pods (SSH or gRPC, pod address) |

Harness, sandbox and bridge must all select the Kubernetes backend and the same
namespace. The bridge pod execs into sandbox pods and harness pods dial the
bridge pod, so a component left on Docker could not be reached. Profile
normalization rejects mixed compositions before any effect.

The provider shells out to `kubectl` rather than linking client-go. That keeps
the dependency set unchanged and makes the kubeconfig the whole cluster
contract, at the cost of one process per operation.

## Create, stage, start

`Create`, `UploadArchive` and `Start` are operations of the
[`Runtime` interface](../../pkg/deployment/deployment.go) in the deployment
contract, not Kubernetes states. Components call them in that order to stage
private files before their process runs: the shared harness runtime in
[`Runtime.Start`](../../pkg/harness/harness.go) and the bridge service in
[`Service.Start`](../../pkg/bridge/service.go). Docker maps them directly onto
create container, copy files, start container.

Kubernetes has no created-but-not-started pod, so the provider adds a gate. The
gate is a shell wrapper that the provider sets as the container's command, in
front of the command the component requested. It is the `gateShell` constant in
[`kubernetes.go`](../../pkg/deployment/kubernetes/kubernetes.go), applied by
`gatedCommand` in [`manifest.go`](../../pkg/deployment/kubernetes/manifest.go):

```sh
while [ ! -e /run/aries-gate/start ]; do sleep 0.2; done; exec "$@"
```

| Contract operation | What the provider does | Pod state |
| --- | --- | --- |
| `Create` | Applies the pod and waits until it is `Running` | Container runs the gate loop |
| `UploadArchive` | Extracts the archive with `kubectl exec` | Unchanged |
| `Start` | Writes the marker file `/run/aries-gate/start` | Gate execs the requested command |

The pod is `Running` from `Create` onwards. "Started" is therefore a logical
state of the runtime: it means the marker file exists and the gate has replaced
itself with the requested command, which becomes PID 1 with its exact argv.
`/run/aries-gate` is an `emptyDir` volume that ARIES mounts into every pod,
outside the image's filesystem.

Three consequences are explicit provider constraints:

- **Images need `/bin/sh`.** Sandbox images also need `tar` and `stat` for file
  transfer, and `cat`, `readlink`, `chmod` and `wc` for the typed file
  operations. GNU coreutils and BusyBox both supply them. A write through a
  dangling symlink needs a `readlink -f` that resolves a missing last
  component: GNU coreutils, or BusyBox 1.32 or later. Per-command user
  switching requires `setpriv` from `util-linux`. The grant services of the
  gRPC bridge need `/bin/sh`, `cat` and `chmod` to place their
  [guest helper](#guest-helper-of-the-grant-services). They need `rm` and
  `stat` to remove it. They need the same `setpriv` when the execution user
  is not `0:0`.
- **An unset entrypoint is not preserved.** The cluster API does not report an
  image's entrypoint, so a request without one runs its arguments directly.
  OpenClaw relies on this and its launcher does not need the image entrypoint.
- **`Init` is not provided.** The requested command is PID 1 and no init process
  reaps orphans.

### Staging as a non-root image

Docker's copy API writes as root whatever user the image declares. `kubectl
exec` runs as the image's user, which cannot create directories under root-owned
paths. Wiring therefore names staging roots for images that need them: OpenClaw
runs as UID 1000 and stages under `/run/aries` and `/opt/aries`. The provider
mounts an `emptyDir` at each root and a root init container hands them to that
user before the main container starts. Hermes and the bridge start as root and
need none.

## Execution and transfer

`Exec` and `ExecStream` forward the command through `kubectl exec`, using a small
positional-argument shell command to change directory when needed before
`exec "$@"`. Output and the exit code come from kubectl. A nonzero exit can
therefore also indicate a kubectl transport failure. Cancellation stops the local
kubectl process and may leave the command running in the pod. There is no PID
bookkeeping or remote process-group cleanup; runtime removal remains responsible
for removing remaining processes.

A command with `StreamProtocol` set has no output limit. Its stdin takes
writes after the command started, and it closes when the reader ends. The
grant services of the gRPC bridge use this for their
[guest helper](#guest-helper-of-the-grant-services).

`kubectl exec` cannot select a user; a command always starts as the container's
own user. SWE-bench Pro runs the agent's commands as UID 65532 and ARIES's own
as root, so a command that requests another user starts as root and uses
`setpriv --reuid UID --regid GID --clear-groups` before running it. `HOME` is
set to `/` for such a command, as Docker does for a UID with no account.

This needs two things from the task image: it must start as root, and it must
provide `setpriv` from `util-linux`. **Running SWE-bench Pro needs no action from
you.** ARIES runs the upstream images (`docker.io/jefzda/sweap-images`)
unchanged, with no conversion step, and those images provide both: they set no
`USER`, and their Debian bases include `util-linux`. Sampled images across Go,
Python and TypeScript tasks all start as UID 0 with `/usr/bin/setpriv`. The
requirement matters only if the pinned dataset moves to images built
differently, such as on Alpine, which does not install `util-linux` by default.

Archives move as tar streams over exec. Pod logs are a single interleaved
stream, so they arrive on stdout only.

[Typed file operations](../../pkg/deployment/kubernetes/files.go) give a
borrowed bridge target stat, read and atomic write of one file, with the same
results as on Docker. Paths under `/proc`, `/sys`, `/dev` and tmpfs mounts are
the exceptions: Docker's archive API cannot see them, and here `stat` reports
size 0 for a `/proc` file; see [gRPC limits](grpc-bridge.md#limits). Each
operation is a short POSIX script over `kubectl exec`, because exec is the
bridge's only access to the pod. The scripts test their
conditions with `[ -e ]`, `[ -d ]`, `[ -r ]` and `[ -w ]` and report through
their own exit codes, with `LC_ALL=C`; stderr text is only a fallback. Stat and
read act as the container user, as other commands without a user do. That is
root on every current benchmark image, so reads match Docker's. A read prints
the stat line and then runs `cat` only for a regular file. A directory, the root
included, gives its info and an empty stream. A write acts as the exec user
through `setpriv`: one exec checks access and creates the missing parents, one
streams the content into a dot-named temporary file, and one renames it into
place only when the file has exactly the expected size. Cancellation and the
remaining parents behave as on Docker.

## Guest helper of the grant services

The [grant services](grpc-bridge.md#grant-services) of the gRPC bridge run
the guest helper `aries-guest` in the sandbox pod. It is the same static
binary as on Docker, and the bridge pod places it with `kubectl exec`.

[`StageGuest`](../../pkg/deployment/kubernetes/guest.go) tries three
directories in this order: `/`, then `$HOME` of the image user when it is
absolute and not another candidate, then `/tmp`. The container root is
read-only for most non-root pods. `/tmp` is world-writable and often mounted
`noexec`, so it comes last. Each directory gets first one small check with no
stdin: `/bin/sh -c '[ -w "$1" ] && [ -x "$1" ] || exit 77' sh <directory>`. A
directory that fails the check gets no upload; the error names it when no
directory takes the file. The check, the upload and the self-check of one
directory have a bound of 5 seconds, inside the 20 seconds that the bridge
gives to the placement. A kubectl that does not return ends there. When an
upload fails or does not return, the backend removes the file and confirms
its absence, and only then tries the next directory. When it cannot confirm
the absence, it stops.

A directory that passes the check gets one upload with the binary on the
stdin of the pod. Then the backend runs the file with no arguments. It
accepts the candidate only when the exit code is 1 and stdout ends with the
marker `aries-guest`, which is how the helper answers a wrong argument count.
Any other result rejects the candidate: the backend removes the file and
confirms its absence before the next directory.

| Step | Remote command | Tools of the task image |
| --- | --- | --- |
| `$HOME` lookup, after a refused root | `/bin/sh -c 'printf %s "$HOME"'` | `/bin/sh` |
| Directory check, before each upload | `/bin/sh -c '[ -w "$1" ] && [ -x "$1" ] \|\| exit 77' sh <directory>` | `/bin/sh` |
| Upload | `/bin/sh -c '<script>' sh <path>`, with the binary on stdin | `/bin/sh`, `cat`, `chmod` |
| Self-check | `/bin/sh -c '"$1"; code=$?; printf aries-guest; exit "$code"' sh <path>` | `/bin/sh` |
| Removal at release | `rm -f -- <path>`, then `stat -L -c '%s %f' -- <path>` | `rm`, `stat`, `/bin/sh` |

With BusyBox, `test -w` says that root can write to a read-only filesystem.
The upload then gets exit 73, and the bound of the candidate ends a kubectl
that does not return.

The helper runs as the execution user of the grant, as each command does. The
backend sets the user through `setpriv` for a user other than `0:0`. For `0:0`
and for an empty user, the helper is the image user. The image user places the
file with mode `0555`, so the execution user can run it.

The grant services return `UNSUPPORTED` with mode `guest-placement` in two
cases, and the operation of the call does not run:

- The sandbox refused the file in each directory, at the directory check or
  at the upload. The backend then reports `deployment.ErrGuestPlacement`.
- The process of the helper did not start. The helper itself exits with 0 or
  1, so an exit of 126 or 127 comes from the runtime: the task image has no
  `setpriv` for a non-root execution user, the container user cannot change
  the user, or the task workdir is absent. The last case gives 126, because
  the command of the bridge changes directory first.

A transport failure and each other error keep their own status. See
[Guest helper](grpc-bridge.md#guest-helper) in the guide of the gRPC bridge.

The grant services have unit tests with a fake `kubectl`. The
[live qualification driver](../../pkg/bridge/testdata/b7/README.md) also ran
them once on a live cluster, at commit `d4dec621`.
Its 12 phases of 12 passed; see [Tests](grpc-bridge.md#tests).

## Addresses

`Address` resolves what the Runner dials. Outside the cluster it is a
`kubectl port-forward` on a reserved loopback port, restarted on that same port
if kubectl loses its connection. When the Runner itself runs in a pod it is the
target's pod address. `TaskAddress` is always the pod address, which is how
harness pods reach the bridge's per-sandbox SSH or gRPC listeners.

## Network isolation

A cluster has one flat pod network, so isolation is expressed with
NetworkPolicy. The task environment creates each sandbox's policy before its pod
and removes it after the pod is gone. What the policy permits depends on the
task's `allow_network`, which the [benchmark](benchmarks.md) sets per task and a
profile cannot change: Terminal-Bench 2 and SWE-Atlas QA take it from
`allow_internet` in the task's `task.toml`, while SWE-bench Pro, Deep Research
Bench and Toolathlon always set it to `true`.

| `allow_network` | Ingress | Egress |
| --- | --- | --- |
| `false` | Denied | Denied |
| `true` | Denied | DNS, and the internet outside `pod_cidr` and `service_cidr` |

Denied ingress is the load-bearing half: a sandbox that accepts no connections
cannot be reached by another task. The bridge needs none, because exec goes
through the API server. Leaving the CIDRs unset only widens what a
network-allowed task may dial out to.

The run environment owns one more policy, on the bridge pod. Its SSH and gRPC
tool listeners accept clients without authentication, so the policy admits only pods in the
namespace that are not sandboxes. The reported run policy is
`per-sandbox-policy`.

NetworkPolicy is enforced by the CNI plugin. Under one that does not implement
it, such as flannel, the objects are accepted and silently ignored.

A task may declare a service that the harness must reach, as Deep Research Bench
does for the search engine it starts inside the sandbox. The task environment
then also creates a Service named after the sandbox, so the harness has a stable
address before the pod exists (`http://<sandbox name>:<port>`, the same form
Docker resolves on its run network), and the sandbox's policy gains one ingress
rule admitting harness pods to that port only. Pods carry their role as a label
but not their task, so the rule admits every harness in the namespace, as
Docker's shared network does. The Service is removed with the policy.

## Pod names, labels and annotations

Each component names its own runtime as `aries-<role>-<task>-<random>`, and the
provider uses that name as the pod name. The names are the same ones Docker
containers get:

| Pod | Name | Example |
| --- | --- | --- |
| Sandbox | `aries-sandbox-<task>-<16 hex>` | `aries-sandbox-fix-git-001-03cfd3ce39bab2f8` |
| OpenClaw harness | `aries-openclaw-<task>-<16 hex>` | `aries-openclaw-fix-git-001-3964909f9e34fd0d` |
| Hermes harness | `aries-hermes-<task>-<16 hex>` | `aries-hermes-fix-git-001-5b1e7c2a90d4f316` |
| Bridge | `aries-bridge-<24 hex>` | `aries-bridge-8019af64fc4a734d411b564d` |

The prefix gives the role. The task part is a readable hint only: a pod name is
limited to 63 lowercase letters, digits and hyphens, so the task ID is
lowercased, every other character becomes a hyphen, and the result is cut at 24
characters. Two tasks can therefore share it. The random suffix is what makes
the name unique, so every task occurrence gets a fresh identity, including
repeated task IDs running at the same time. The bridge serves the whole run and
carries no task. The exact task and run IDs are recorded on the pod instead.

The provider sets three labels, which selectors and `kubectl` filters use:

| Label | Value |
| --- | --- |
| `app.kubernetes.io/managed-by` | `aries` |
| `app.kubernetes.io/component` | `sandbox`, `evaluation-sandbox`, `harness` or `bridge` |
| `aries.dev/runtime` | The pod's own name, so a NetworkPolicy can select exactly one pod |

The component's ownership metadata is stored as annotations: `aries.managed`,
`aries.kind`, `aries.component`, `aries.run`, `aries.task`, and for harnesses
`aries.attempt`. These are annotations rather than labels because a label value
is limited to 63 characters, while a run ID may be 128 characters and a task ID
149. To see which task a pod belongs to:

```sh
kubectl -n aries get pods -l app.kubernetes.io/managed-by=aries \
  -o custom-columns='NAME:.metadata.name,TASK:.metadata.annotations.aries\.task'
```

## Ownership and cleanup

`Validate` checks the pod against its request: identity, annotations, image,
gated command, working directory, privilege escalation, host namespaces, host
paths and the absence of a service account token. It also searches the whole pod
object for supplied secret values. `Stop` deletes the pod and returns only after
a lookup confirms absence.

Only the bridge pod mounts a service account. Its Role allows `get pods` and
`pods/exec` in the namespace, and before executing it confirms the target is a
live sandbox pod of its own run and task.

There is no controller. A Runner that is killed leaves its pods and policies
behind; remove them by label as shown in [`k8s/`](../../k8s/README.md).

## Images

The cluster pulls images; ARIES cannot build into it. Image preparation is
therefore a no-op on this backend. Both harnesses are supported; they differ
only in which images must be published beforehand:

| Image | Source | Needed for | Publish first? |
| --- | --- | --- | --- |
| Task sandbox | Public, pinned by the benchmark | Both harnesses | No |
| OpenClaw harness | Public upstream image, used unchanged | OpenClaw | No |
| Hermes harness | Derived ARIES Hermes image | Hermes | Yes |
| Bridge | Built by ARIES; needs `kubectl` on this backend | Both harnesses | Yes |

The ARIES Hermes image adds `hermes-otel`, `grpcio` and the ARIES Hermes
plugin. Its build applies the seam patch. The image serves both Hermes
transports.

An OpenClaw run therefore needs only the bridge image published, and a Hermes
run needs the bridge and the derived Hermes image. Each deployment block's
`images` map translates a locally built name to the reference the cluster pulls.

## Resource measurements

The Recorder runs inside the `aries` process on the runner host, not in the
cluster. It is deployment-neutral: each provider hands it a resource source, and
it writes the same `resources.jsonl` whatever the backend. The Kubernetes source
is in [`resources.go`](../../pkg/deployment/kubernetes/resources.go).

### Where the readings come from

Readings are cAdvisor data, read from Prometheus. cAdvisor is built into the
kubelet on every node and reads each pod's cgroup counters; Prometheus scrapes
them from the kubelet's `/metrics/cadvisor` endpoint, and the same series feed
the Grafana dashboard. ARIES keeps no collection path of its own beside that.

On each sample the source runs three instant queries against the server named
by `prometheus_url`, summed per pod over the namespace:

| Reading | Query |
| --- | --- |
| Cumulative CPU | `container_cpu_usage_seconds_total` |
| Memory | `container_memory_working_set_bytes` |
| Observation time | `timestamp()` of the CPU series, the moment it was scraped |

Prometheus identifies a pod by name only, while the run and task it belongs to
are in its annotations. The source therefore lists pods through `kubectl`, but
only when Prometheus reports a pod name it has not classified yet. Annotations
never change, so in the steady state a sample is HTTP alone.

Node exporter is not a substitute: it reports whole-node figures, not per-pod
ones.

### What it depends on

- **The monitoring stack.** Without a `prometheus_url` the measurements are
  recorded as unsupported and the run continues; nothing is fabricated.
- **A reachable address.** `k8s/apply-aries.sh` prints the Prometheus Service's
  cluster address. A cluster node reaches it directly, which is why the runner
  on Invitro's loader node needs no port-forward. A runner outside the cluster
  would need its own route to Prometheus.

### Freshness

Two intervals bound how fine the data is, and the coarser one wins:

| Interval | Stock Invitro cluster | With ARIES applied |
| --- | --- | --- |
| Kubelet housekeeping, when cAdvisor refreshes the counters | 10 seconds | `kubelet_housekeeping_interval` in `cluster.json`, such as `1s` |
| Prometheus scrape of cAdvisor | 15 seconds | 1 second, from the monitoring overlay |

Scraping every second does not help while the kubelet refreshes every ten, so
one-second measurements need both. A dashboard panel drawn at a one-second step
only interpolates between whatever samples exist.

Even with both set to one second, samples do not land on a one-second grid. The
kubelet's cAdvisor adds up to one interval of jitter to every refresh, so an
active pod is observed every one to two seconds. It also backs off while a
container's counters are not changing, up to about 15 seconds before jitter, so
an idle pod is observed far less often. Neither behaviour is configurable in the
kubelet. Each line of `resources.jsonl` is one real observation at its own
timestamp; nothing is repeated to fill the gaps, and because the CPU counter is
cumulative, the rate between two observations stays exact however far apart
they are.

The source records a reading only when the scrape time has advanced, so a
repeated value is never counted twice, and asks the Recorder to keep a pod's CPU
baseline across samples that carry nothing new. `second` in `resources.jsonl` is
elapsed time, so samples stay comparable across intervals. A pod without a
memory limit reports `memory_limit_bytes` 0. A few consecutive pod-listing
failures are absorbed as missing samples rather than ending the run's telemetry.

## Supported composition

Terminal-Bench 2, SWE-bench Pro and Deep Research Bench with OpenClaw or Hermes
in text mode, with all three components on one cluster and namespace. Realtime and voice modes, managed
model runtimes, GPU tasks and the other benchmarks have not been exercised on
this backend.
