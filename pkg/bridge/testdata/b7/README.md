# Live qualification driver (B7)

Test-only code. This page holds the procedure to repeat the live
qualification of the grant services of the gRPC bridge.

## What it is

This directory holds the test driver that qualified the grant services of the
gRPC bridge on a live Kubernetes node. The services are 17 E2B RPCs and 3
transfer RPCs. The driver passed at commit `d4dec621`, with 12 phases of 12.
Four of those phases called the legacy `Sandbox` service, which left the
bridge on 2026-12-27. The driver has eight phases now, and no phase ran again
on a cluster after that change.
On Docker, the integration tests of the repository qualified the same services
at commits `e575bf9c` and `d9142857`. The section
[Tests](../../../../docs/implementation/grpc-bridge.md#tests) of the guide of
the gRPC bridge holds the measured results of the two backends. This page
holds the procedure, not the evidence.

## What it is not

No product binary contains this code, and `cmd/aries` does not see it. CI
does not build it and does not run it. The cause is a rule of `go`: a `./...`
pattern skips each directory named `testdata`. Thus `make test` and
`go vet ./...` do not reach these four packages, and golangci-lint does not
load them. The code can be stale: build it before a live run, and name its
packages when you test it.

## The parts

**`driver/`** `bin/driver` is the test binary of the package `driver`. Its
test `TestKubernetes` runs on the host, against a kind cluster. It has eight
phases, in this order: `routes`, `api`, `guest`, `placement`, `setpriv`,
`nonroot`, `crash`, `guestloss`. Each phase
gets its own sandbox pod and its own grant. The cleanup of the phase removes
both. The driver needs `kubectl` on `PATH` and the environment of [Run](#run).
It reads `bin/probe` from its working directory. It writes its evidence to a
new directory `b7-<random>-<number>` there. The directory also holds the offline
tests of the driver: `offline_test.go` always, and `local_test.go` with the
build tag `offline`. The file `testdata/diag-ro3-fixed.json` is the manifest of
one diagnostic pod of the node. It has no token, no address and no kubeconfig.

**`probe/`** `bin/probe` is the test binary of the package `probe`. Its test
`TestProbe` runs in the cluster, in a pod of the task image. The probe is a
client that is independent of the bridge. It calls the bridge on the routes of
the pinned upstream E2B descriptors. It does not use the server code of the
bridge. The driver uploads the binary to `/tmp/probe` in the pod. It starts the
probe through `kubectl exec`. For each control `allow` and `deny`, the probe
prints one line with the address and the error. It writes no file.

**`check/`** The package `check` is the fixture of the calls and of the results
that each call must give. The file `check_test.go` holds its unit tests. The
package builds each E2B call from the pinned upstream descriptor `upstream.pb`.
It builds the three transfer calls from the transfer schema of the bridge. For
each call, it states the status and the message to compare. It also states the
parts of the reply and the side effect that the probe compares. It holds the
shell scripts that make and check the fixture files. It needs no cluster, no
binary and no socket. `TestTable` writes the table of the `api` calls to the
file that `K4_TABLE` names.

**[`testdata/b7/media/`](../../../../testdata/b7/media/)** is at the root of
the repository. `bin/media` is a command for the operator. It does its Docker
work through the Moby SDK, and never through the Docker CLI. Its commands are
`inventory`, `build RUN`, `remove RUN`, `pull IMAGE`, `save IMAGE` and
`untag IMAGE`. It needs the Docker socket `unix:///var/run/docker.sock`. The
command `build` also needs `Dockerfile.bridge`, `bin/aries-bridge` and
`bin/aries-guest` in its working directory. It writes `bridge.tar`,
`sandbox.tar` and `nonroot.tar` there, each with the mode `0644`. Its tests
`TestPlatformSave` and `TestArchiveMode` need `MEDIA_SOCKET_TEST=1` and the
pinned task image in the local daemon.

## Build

Run these commands from the root of the repository. The two cache variables
point to the cache of that checkout. Do not use a cache in a worktree: a second
cache fills the disk. In a worktree, point the two variables to the cache of
the primary checkout. Go 1.27.5 built the binaries of the qualification. The
binaries are for linux/amd64, the architecture of the node. `bin/driver` and
`bin/probe` are test binaries. They have no stamp of the repository, so two
builds of the same source give the same bytes.

```sh
MEDIA=$(mktemp -d)
export GOCACHE="$PWD/.cache/go-build" GOMODCACHE="$PWD/.cache/go-mod" GOPROXY=off GOTOOLCHAIN=local
export GOOS=linux GOARCH=amd64 CGO_ENABLED=0
mkdir "$MEDIA/bin"
go build -trimpath -o "$MEDIA/bin/" ./cmd/aries-bridge ./cmd/aries-guest
go build -trimpath -o "$MEDIA/bin/media" ./testdata/b7/media
go test -trimpath -c -o "$MEDIA/bin/driver" ./pkg/bridge/testdata/b7/driver
go test -trimpath -c -o "$MEDIA/bin/probe" ./pkg/bridge/testdata/b7/probe
cp Dockerfile.bridge "$MEDIA/"
(cd "$MEDIA" && sha256sum bin/* Dockerfile.bridge) > "$MEDIA/SHA256"
```

`$MEDIA` holds the three test binaries, the two product binaries and the
recipe of the bridge image. The last line hashes them for the copy to the host.

## Check without a cluster

Name the four packages, because a `./...` pattern does not reach them. The
block Build set the variables of a cross build. `go test` must run its test
binaries on the development machine, so the first line removes two of them:

```sh
unset GOOS GOARCH
go vet ./pkg/bridge/testdata/b7/... ./testdata/b7/media/
go test ./pkg/bridge/testdata/b7/... ./testdata/b7/media/
```

Four tests skip. Add `-v` to `go test` to see each line `--- SKIP` with its
reason. `TestKubernetes` needs an operator and a cluster. `TestProbe` needs
the driver. `TestPlatformSave` and `TestArchiveMode` need the local daemon.
Each other test runs.

The build tag `offline` adds `TestOffline`. It runs seven phases with the real
helper on the development machine, through a stand-in for the backend. It
needs two binaries for the architecture of the development machine:

```sh
mkdir "$MEDIA/local"
go build -trimpath -o "$MEDIA/local/aries-guest" ./cmd/aries-guest
go test -c -o "$MEDIA/local/probe" ./pkg/bridge/testdata/b7/probe
LOCAL_GUEST="$MEDIA/local/aries-guest" LOCAL_PROBE="$MEDIA/local/probe" \
  go test -count=1 -tags=offline ./pkg/bridge/testdata/b7/... ./testdata/b7/media/
```

## Run

The host of the run needs `kubectl`, `kind`, `helm` and Docker. It needs no
Go, and it must be amd64: `bin/media build` refuses an image of another
platform. The qualification used kind v0.30.0, kubectl v1.34.3 and Helm
v3.19.0. On that host, the operator was not in the group `docker`. Thus `kind`
and `bin/media` ran through `sudo -n`, and nothing else did. Make one private
directory on the host, `$STAGING`:

```sh
STAGING=$(mktemp -d); chmod 700 "$STAGING"; echo "$STAGING"
```

Copy `$MEDIA` to the host as `$STAGING/media`. Confirm the copy in that
directory with `sha256sum -c SHA256`. A new shell has no `STAGING`. Set it
there to the same path before you run a block of this page.

### The cluster

The driver works in one namespace, `aries`. The namespace must hold no pod, no
service and no network policy. The driver stops if it holds one of them. The
qualification used one kind node with Kubernetes `v1.34.0` and Cilium `1.19.2`
as its CNI. The pod CIDR was `10.244.0.0/16` and the service CIDR was
`10.96.0.0/16`. Write the configuration of kind with these settings:

```yaml
kind: Cluster
apiVersion: kind.x-k8s.io/v1alpha4
nodes:
  - role: control-plane
networking:
  disableDefaultCNI: true
  kubeProxyMode: iptables
  podSubnet: "10.244.0.0/16"
  serviceSubnet: "10.96.0.0/16"
```

Create the cluster. The chart archive `cilium-1.19.2.tgz` comes from
`https://helm.cilium.io/cilium-1.19.2.tgz`. Install Cilium at once, before you
wait for the node:

```sh
mkdir "$STAGING/docker-config"
sudo -n env HOME="$STAGING/root" DOCKER_CONFIG="$STAGING/docker-config" \
  kind create cluster --name aries-b7 --kubeconfig "$STAGING/admin" \
  --image kindest/node:v1.34.0@sha256:7416a61b42b1662ca6ca89f02028ac133a309a2a30ba309614e8ec94d976dc5a \
  --config "$STAGING/kind-config.yaml" --wait 0m
helm install cilium ./cilium-1.19.2.tgz -n kube-system --kubeconfig "$STAGING/admin" \
  --set ipam.mode=kubernetes --set operator.replicas=1 --set image.pullPolicy=IfNotPresent
kubectl --kubeconfig "$STAGING/admin" wait node --all --for=condition=Ready --timeout=300s
```

`HOME` points to `$STAGING/root`, so `kind` writes no file in `/root`. That
directory belongs to root. `DOCKER_CONFIG` points to an empty directory, so
`kind` copies no registry credential to the node.

Then apply the ARIES chart as [`k8s/README.md`](../../../../k8s/README.md#2-apply-aries)
describes. On the host, the installer and the chart come from the repository:
`git archive HEAD k8s/apply-aries.sh k8s/aries` gives them. The installer
needs `helm` on `PATH` and the admin kubeconfig in `KUBECONFIG`. The option
`--runner-kubeconfig` writes the kubeconfig of the runner:

```sh
KUBECONFIG="$STAGING/admin" bash k8s/apply-aries.sh \
  --values k8s/aries/values-local.yaml --runner-kubeconfig "$STAGING/runner"
```

### The images

The driver needs three images in the node, each with the run tag:
`docker.io/library/aries-bridge:TAG`, `docker.io/library/aries-debian:TAG` and
`docker.io/library/aries-debian-nonroot:TAG`. The tag must agree with
`^b7-[a-z0-9-]+$`. The driver stops on another form. `bin/media build` pulls
the base image `alpine/k8s:1.34.3` and the pinned Debian image. It builds the
three images. It verifies the two packaged binaries in a stopped container.
It writes one archive for each image:

```sh
cd "$STAGING/media"
sudo -n bin/media inventory > before
run=b7-$(date +%s); echo "$run" | tee run
sudo -n bin/media build "$run" 2>&1 | tee build.log
sha256sum bridge.tar sandbox.tar nonroot.tar | tee archives.sha256
for f in bridge sandbox nonroot; do
  sudo -n env HOME="$STAGING/root" DOCKER_CONFIG="$STAGING/docker-config" \
    kind load image-archive "$f.tar" --name aries-b7
done
kubectl --kubeconfig "$STAGING/admin" get node aries-b7-control-plane \
  -o jsonpath='{range .status.images[*]}{.names}{"\n"}{end}' | grep ":$run"   # three lines
```

The archives have the mode `0644`, so the operator can hash them and give them
to `kind` without `sudo`. The bridge image has `kubectl` v1.34.3 from its base
image. The driver stops if the version is another one. The node shows its
images some seconds after the load. Read the last command again until it
prints the three lines.

### The driver

These checks come before the driver. The second command must print nothing:

```sh
kubectl --kubeconfig "$STAGING/admin" wait node --all --for=condition=Ready --timeout=60s
KUBECONFIG="$STAGING/runner" kubectl -n aries get pods,services,networkpolicies -o name
```

The driver reads this environment:

- `KUBECONFIG` is the kubeconfig of the runner: one absolute path, without a
  colon.
- `B7_RUN` is the run tag of the images.
- `B7_PODS` and `B7_SERVICES` are the pod CIDR and the service CIDR of the
  cluster.
- Do not set `KUBERNETES_SERVICE_HOST`. The driver refuses to run inside a
  cluster.

Run the driver as the operator, without `sudo`. Run the block in `bash`:
`PIPESTATUS` is a variable of `bash`.

```sh
set -euo pipefail; umask 077
cd "$STAGING/media"
status=0
KUBECONFIG="$STAGING/runner" B7_RUN="$run" B7_PODS=10.244.0.0/16 B7_SERVICES=10.96.0.0/16 \
  bin/driver -test.v -test.timeout=45m -test.run='^TestKubernetes$' 2>&1 | tee live.log || status=${PIPESTATUS[0]}
echo "driver exit=$status" | tee -a live.log
```

The budget of the driver is 20 minutes. The timeout of 45 minutes leaves time
for the cleanup steps after an expired budget. The last line of a pass is
`driver exit=0`. `umask 077` keeps `live.log` private. `pipefail` makes the
pipeline fail when the driver fails. `|| status=${PIPESTATUS[0]}` then stores
the exit of the driver. It also keeps the shell open under `set -e`. Without
`pipefail`, the status of the pipeline is that of `tee`. The last line then
says `driver exit=0` for a failed run. To run one phase, add `/^<phase>` to
`-test.run`. `guestloss` is last on purpose: it ends with its bridge stopped.

After each exit of the driver, run these commands. A new shell must set
`STAGING` first:

```sh
cd "$STAGING/media"
grep -c 'no pods, services or policies remain' live.log || true   # 1: the namespace is empty
KUBECONFIG="$STAGING/runner" kubectl -n aries get pods,services,networkpolicies -o name   # must print nothing
ps -C kubectl -o pid,args || true   # no port-forward of the run
```

Read the result in this order:

1. The log has the line `bridge absent after failed release`. Then the driver
   kept the sandbox and the policy of one phase on purpose. The driver could
   not confirm the release of that phase. That is residue to report. Delete
   nothing. Do not run the command of the third case. Stop and report.
2. The count is `1` and the two commands print nothing. The cleanup is
   complete. Stop there.
3. The count is `0`, and the log has no line of the first case. The driver did
   not finish its cleanup. The namespace held no object before the run, so
   each object in it is from the run. If a command prints an object, delete
   the objects of ARIES in the namespace:

   ```sh
   KUBECONFIG="$STAGING/runner" kubectl -n aries delete pods,services,networkpolicies --all --wait=true --timeout=120s
   ```

Stop each process `kubectl port-forward` that `ps` shows, by its PID.

### What the driver writes and leaves

The driver writes its result to its standard output and standard error. `tee`
stores that output in `live.log`. It writes its evidence to a new directory
`b7-<random>-<number>` in its working directory. That directory holds the audit
of each bridge and the evidence of each sandbox. It also holds
`kubectl-timed.log`, the record of each `kubectl` call of a placement. Treat
the directory as private: its files can hold wire-supplied data.

After a pass, these things stay:

- The namespace `aries` holds no pod, no service and no policy. The log has
  the line `no pods, services or policies remain`.
- In `$STAGING/media`: the evidence directory, the three archives, `live.log`,
  `build.log`, `archives.sha256`, `before` and `run`.
- The three images of the run tag, in the host Engine and in the node. The
  copies in the node go away with the cluster.
- The cache of `kubectl` under `~/.kube/cache`, if the operator ran `kubectl`
  as that user.

To return the host Engine to its baseline, compare two inventories:

```sh
cd "$STAGING/media"
sudo -n bin/media remove "$run"
sudo -n bin/media inventory > after
diff before after || true
```

`diff` exits with 1 when the two files differ, so `|| true` keeps the shell
open under `set -e`. `diff` also shows the two pulled base images and the
intermediate images of the build. `bin/media` removes only the three tags of
the run. Remove each of those images by its ID: `sudo -n bin/media untag IMAGE`.
The command `kind delete cluster --name aries-b7` removes the cluster and its
images. The Docker network `kind` stays.

## Remove

Nothing in the product depends on this directory. The four packages import
`pkg/bridge`, `pkg/core`, `pkg/deployment`, `pkg/sandbox` and
`internal/app/wiring/bridge`. No package of the product imports them. Remove
the directory in this order:

1. Remove the files:

   ```sh
   git rm -r pkg/bridge/testdata/b7 testdata/b7/media
   ```

2. Update the two documents that name the driver:
   - `docs/implementation/grpc-bridge.md`, section "Tests", paragraph
     "Kubernetes".
   - `docs/implementation/kubernetes.md`, section "Guest helper of the grant
     services", last paragraph.
3. Confirm that nothing else names it. The first command finds the paths. The
   second finds the driver in words. Both must print nothing:

   ```sh
   git grep -n testdata/b7
   git grep -n 'qualification driver'
   ```

4. Build the product and run the tests of its commands:

   ```sh
   make build
   go test ./cmd/aries/... ./internal/app/wiring/...
   ```

The proof that nothing depends on it is the dependency closure of the product
commands. `go list -deps ./cmd/...` prints that closure: one import path for
each package of it. No package of it is under a directory named `testdata`.
Thus this command prints nothing:

```sh
go list -deps ./cmd/... | grep testdata
```

The rule of `go` above is the cause: a `./...` pattern skips each directory
named `testdata`. An import of a `testdata` package is still possible. That
import would be in the closure, and the command would show it.

## Provenance of `upstream.pb`

[`check/upstream.pb`](check/upstream.pb) is a descriptor set of the two pinned
E2B schemas in [`pkg/bridge/grpc/e2b/`](../../grpc/e2b/): `process.proto` and
`filesystem.proto`. The E2B schemas are under the Apache License 2.0. See
[`LICENSE`](../../grpc/e2b/LICENSE) in that directory. The file is a copy of
`pkg/bridge/grpc/e2b/testdata/upstream.pb`, byte for byte. To regenerate it,
run this command with `protoc` 29.3. The second command proves that the two
copies are equal:

```sh
cd pkg/bridge/grpc/e2b
protoc -I . --include_imports --descriptor_set_out=../../testdata/b7/check/upstream.pb \
    process/process.proto filesystem/filesystem.proto
cmp ../../testdata/b7/check/upstream.pb testdata/upstream.pb
```
