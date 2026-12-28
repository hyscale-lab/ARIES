# Live qualification driver (B7)

Test-only code. This page holds the procedure to repeat the live
qualification of the grant services of the gRPC bridge.

## What it is

This directory holds the test driver that qualified the grant services of the
gRPC bridge on a live Kubernetes node. The services are 17 E2B RPCs and 3
transfer RPCs. The driver passed at commit `ddb08ea8`, with eight phases of eight.
An earlier run at `d4dec621` passed 12 phases. Four of them called the
legacy `Sandbox` service, which left the bridge on 2026-12-27.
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
It reads `bin/probe` and `bin/aries-guest` from its working directory. It
writes its evidence to a new directory `b7-<random>-<number>` there. The
directory also holds the offline
tests of the driver: `offline_test.go` always, and `local_test.go` with the
build tag `offline`. The file `testdata/diag-ro3-fixed.json` is the manifest of
one diagnostic pod of the node. It has no token, no address and no kubeconfig.
The phase `placement` uploads `bin/aries-guest` to the fixture pod. There, the
driver starts the helper to read the exit code of the kubelet for a helper
that cannot start.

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

Run these commands from the root of a checkout at the commit that you
qualify. That checkout is the main checkout or a Git worktree of it. The tree
must be clean. If the tree has a change or an untracked file, `go build`
writes `vcs.modified=true` into each product binary:

```sh
git log -1 --format='%H %s'   # the head of the run
git status --short            # must print nothing
```

The block uses the cache under `.cache/` of that root, unless the two cache
variables are set already. In a worktree, set the two variables before the
block. `GOCACHE` is `.cache/go-build` and `GOMODCACHE` is `.cache/go-mod`,
both below the root of the main checkout. The block keeps the two values that
it finds. A cache in a worktree fills the disk: `make` makes one there when
the two variables are not set. Thus set them before each command that runs
`make` in a worktree.

Go 1.27.5 built the binaries of the qualification. The binaries are for
linux/amd64, the architecture of the node. `bin/driver` and `bin/probe` are
test binaries. They have no stamp of the repository, so two builds of the same
source give the same bytes.

```sh
MEDIA=$(mktemp -d)
export GOCACHE="${GOCACHE:-$PWD/.cache/go-build}" GOMODCACHE="${GOMODCACHE:-$PWD/.cache/go-mod}" GOPROXY=off GOTOOLCHAIN=local
export GOOS=linux GOARCH=amd64 CGO_ENABLED=0
mkdir "$MEDIA/bin"
go build -trimpath -o "$MEDIA/bin/" ./cmd/aries-bridge ./cmd/aries-guest
go build -trimpath -o "$MEDIA/bin/media" ./testdata/b7/media
go test -trimpath -c -o "$MEDIA/bin/driver" ./pkg/bridge/testdata/b7/driver
go test -trimpath -c -o "$MEDIA/bin/probe" ./pkg/bridge/testdata/b7/probe
for n in aries-bridge aries-guest media driver probe; do (cd "$MEDIA" && go version -m "bin/$n" > "bin/$n.build"); done
cp Dockerfile.bridge "$MEDIA/"
git archive HEAD k8s/apply-aries.sh k8s/aries > "$MEDIA/k8s.tar"
(cd "$MEDIA" && sha256sum bin/* Dockerfile.bridge k8s.tar) > "$MEDIA/SHA256"
```

`$MEDIA` holds five binaries, five sidecars, the recipe of the bridge image
and the archive of the installer. The loop writes one sidecar for each
binary: the output of `go version -m`. The sidecar of `bin/media` and of each
product binary holds `vcs.revision`, the head of the build, and
`vcs.modified`. With a clean tree, `vcs.modified` is `false`. A test binary
has no VCS line in its sidecar. The archive `k8s.tar` holds the installer and
the chart of `HEAD`. The last line hashes the twelve files for the copy to the
host: `SHA256` has 12 lines.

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

If you ran this block, remove `$MEDIA/local` before the copy of the media.
The two binaries are for the development machine only. They are not in
`SHA256`.

## Run

The page assumes a host of the Debian family with `systemd`: the
qualification host was Ubuntu 24.04. The host of the run needs `kubectl`,
`kind`, `bash`, `curl`, `tar` and Docker. It also needs the commands
`dpkg-query`, `systemctl`, `findmnt`, `ip` and `df`. It needs no Go, and it
must be amd64: `bin/media build` refuses an image of another platform. It has no Helm: the step [Helm](#helm) puts a temporary
Helm into `$STAGING`. The qualification used kind v0.30.0, kubectl v1.34.3
and Helm v3.19.0. On that host, the SHA-256 of `kind` was
`517ab7fc89ddeed5fa65abf71530d90648d9638ef0c4cde22c2c11f8097b8889` and that
of `kubectl` was
`ab60ca5f0fd60c1eb81b52909e67060e3ba0bd27e55a8ac147cbc2172ff14212`. On that
host, the operator was not in the group `docker`. Thus `kind` and `bin/media`
ran through `sudo -n`. The `chown` of `$STAGING/admin` and the removal of
`$STAGING/root` are its two other uses. Do not run `kubectl` through `sudo -n`
without `HOME=$STAGING/root`. Its cache then belongs to root, and step 8 of the
cleanup cannot remove it.

Every block of this section runs in `bash`, in a new shell on the host. Each
block starts with `set -euo pipefail; umask 077`. The `umask` keeps each file
private that a block writes. A new shell has no `STAGING`. Set it there to
the same path before you run a block of this page.

### What the run pulls from the network

The host must reach four hosts. The run pulls these files and images:

| Pull | By | From | Pin |
| --- | --- | --- | --- |
| `alpine/k8s:1.34.3` | `bin/media build` | Docker Hub | tag |
| `docker.io/library/debian:12-slim@sha256:abd67ffcfa541b485a3dff59865ab629aa048a6c613e639d36e7456b0b229241` | `bin/media build` | Docker Hub | digest |
| `kindest/node:v1.34.0@sha256:7416a61b…` | `kind create cluster` | Docker Hub | digest |
| `cilium`, `operator-generic` and `cilium-envoy` of Cilium 1.19.2 | the node | `quay.io` | digest in the chart |
| The archive of Helm v3.19.0 | the operator | `get.helm.sh` | SHA-256 |
| The chart `cilium-1.19.2.tgz` | the operator | `helm.cilium.io` | SHA-256 |

The image of the bridge derives from `alpine/k8s`. The sandbox image is the
Debian image under a new tag. The image with a user other than root derives
from the sandbox tag: its build pulls nothing.

### Staging

Make one private directory on the host, `$STAGING`. The file `session.sh`
holds paths only. Every block that needs it reads it. It sets `STAGING` and
the admin kubeconfig. It puts `$STAGING/bin` on `PATH`. It sets the three
`HELM_*` variables, so that Helm keeps its cache, its configuration and its
data under `$STAGING`. The directory `root` is the `HOME` of `kind`. The
operator makes it before `kind` runs:

```sh
set -euo pipefail; umask 077
STAGING=$(mktemp -d); chmod 700 "$STAGING"; echo "$STAGING"
mkdir -p "$STAGING"/{bin,dl,src,op,docker-config,root,helm/cache,helm/config,helm/data}
cat > "$STAGING/session.sh" <<EOF
export STAGING=$STAGING
export KUBECONFIG="\$STAGING/admin"
export PATH="\$STAGING/bin:\$PATH"
export HELM_CACHE_HOME="\$STAGING/helm/cache" HELM_CONFIG_HOME="\$STAGING/helm/config" HELM_DATA_HOME="\$STAGING/helm/data"
EOF
chmod 0600 "$STAGING/session.sh"
```

### Copy the media

Copy `$MEDIA` to the host as `$STAGING/media`. Then run this block:

```sh
set -euo pipefail; umask 077
cd "$STAGING/media"; chmod -R go-rwx .
sha256sum -c SHA256        # 12 lines OK
grep -H 'vcs\.' bin/aries-bridge.build bin/aries-guest.build     # vcs.revision is the head of the run; vcs.modified=false
```

`scp -r` keeps the group bits of the source, so `chmod` closes the copy.

### Preflight

This block is read-only. It comes after the copy of the media, because
`bin/media` gives the baseline inventory. It comes before the creation of the
cluster. The block stops the shell when a condition of the run does not
hold. The comments give the expected output of the other lines. The inventory
`baseline` is the state of the host Engine before the cluster.
[Cleanup](#cleanup) compares the final inventory with it.

```sh
set -euo pipefail; umask 077
test "$(uname -m)" = x86_64     # the host is amd64
id -nG | tr ' ' '\n' | grep -x docker || echo "not in the docker group"
kind version; kubectl version --client; command -v helm || echo "no helm"
dpkg-query -W -f='${Package} ${Version} ${Status}\n' docker.io containerd runc
systemctl is-active docker         # active
systemctl is-active containerd     # active
ls -l /var/run/docker.sock                # srw-rw---- root docker
df -h "$STAGING" | tail -n 1              # a run needs about 9 GB at its peak
test "$(findmnt -no OPTIONS -T "$STAGING" | grep -c noexec || true)" = 0     # bin/driver and bin/helm must start in $STAGING
ls -d ~/.kube ~/.docker 2>/dev/null || true     # nothing: the two directories are absent
test "$(ip route | grep -c -E '10\.244\.|10\.96\.' || true)" = 0     # no route in the CIDRs of the run
sudo -n env HOME="$STAGING/root" DOCKER_CONFIG="$STAGING/docker-config" KUBECONFIG="$STAGING/admin" \
  kind get clusters 2>&1 | grep -x 'No kind clusters found.'
cd "$STAGING/media"
sudo -n bin/media inventory > "$STAGING/baseline"; cat "$STAGING/baseline"     # 0 image, 0 container
```

If the check of `noexec` stops the block, remove `$STAGING` and make it under
your home directory: `mktemp -d "$HOME/aries-b7.XXXXXX"`.

### Helm

The host has no Helm. Download the archive of v3.19.0, verify its SHA-256,
and put the binary into `$STAGING/bin`:

```sh
set -euo pipefail; umask 077
. "$STAGING/session.sh"
cd "$STAGING/dl"
curl -fsSLO https://get.helm.sh/helm-v3.19.0-linux-amd64.tar.gz
echo "a7f81ce08007091b86d8bd696eb4d86b8d0f2e1b9f6c714be62f82f96a594496  helm-v3.19.0-linux-amd64.tar.gz" | sha256sum -c -
tar -xzf helm-v3.19.0-linux-amd64.tar.gz linux-amd64/helm
install -m 0700 linux-amd64/helm "$STAGING/bin/helm"
sha256sum "$STAGING/bin/helm"     # e4722a77de9df824214aaf19d43687c49f7cbcf3b107905acea002173777d486
helm version --short              # v3.19.0+g3d8990f
rm -rf linux-amd64 helm-v3.19.0-linux-amd64.tar.gz
```

The first value is the SHA-256 of the archive. The second value is the
SHA-256 of the binary `linux-amd64/helm` in the archive. With `session.sh`,
`helm` is on `PATH` for the installer of ARIES. The three `HELM_*` variables
keep the files of Helm out of the home directory of the operator.

### The cluster

The driver works in one namespace, `aries`. The namespace must hold no pod, no
service and no network policy. The driver stops if it holds one of them. The
qualification used one kind node with Kubernetes `v1.34.0` and Cilium `1.19.2`
as its CNI. The pod CIDR was `10.244.0.0/16` and the service CIDR was
`10.96.0.0/16`.

Download the chart of Cilium and verify its SHA-256:

```sh
set -euo pipefail; umask 077
cd "$STAGING"
curl -fsSLO https://helm.cilium.io/cilium-1.19.2.tgz
echo "b27b2074385a47846a01acc88a7fbaa2fa73f61715e07a374d3dbd10077fd0c7  cilium-1.19.2.tgz" | sha256sum -c -
```

Write the configuration of kind to `$STAGING/kind-config.yaml`, with these
settings:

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

Create the cluster. Install Cilium at once, before you wait for the node:

```sh
set -euo pipefail; umask 077
. "$STAGING/session.sh"
cd "$STAGING"
sudo -n env HOME="$STAGING/root" DOCKER_CONFIG="$STAGING/docker-config" KUBECONFIG="$STAGING/admin" \
  kind create cluster --name aries-b7 --kubeconfig "$STAGING/admin" \
  --image kindest/node:v1.34.0@sha256:7416a61b42b1662ca6ca89f02028ac133a309a2a30ba309614e8ec94d976dc5a \
  --config "$STAGING/kind-config.yaml" --wait 0m
sudo -n chown "$(id -u):$(id -g)" "$STAGING/admin"   # kind wrote the kubeconfig as root; helm and kubectl read it without sudo
helm install cilium ./cilium-1.19.2.tgz -n kube-system --kubeconfig "$STAGING/admin" \
  --set ipam.mode=kubernetes --set operator.replicas=1 --set image.pullPolicy=IfNotPresent
kubectl --kubeconfig "$STAGING/admin" wait node --all --for=condition=Ready --timeout=300s
for w in ds/cilium ds/cilium-envoy deploy/cilium-operator deploy/coredns; do
  kubectl --kubeconfig "$STAGING/admin" -n kube-system rollout status "$w" --timeout=300s
done
kubectl --kubeconfig "$STAGING/admin" get node -o wide     # Ready, v1.34.0
```

`HOME` points to `$STAGING/root`, so `kind` writes no file in `/root`. `kind`
runs as root, so its files in that directory belong to root. `kind create
cluster` also writes `$STAGING/admin` as root, with the mode `0600`. The
`chown` gives that one file to the operator. `helm` and `kubectl` then read
it without `sudo`. `DOCKER_CONFIG`
points to an empty directory, so `kind` copies no registry credential to the
node. The records also set `KUBECONFIG` in the environment of `kind`. That
variable and the option `--kubeconfig` name the same file.

`kind create cluster` pulls the image of the node from Docker Hub. `helm
install` pulls nothing. The node pulls three images of Cilium from `quay.io`:
`cilium` and `operator-generic` in version 1.19.2, and `cilium-envoy`. The
chart pins each image by digest. The loop waits for four workloads: the
DaemonSets `cilium` and `cilium-envoy`, and the Deployments `cilium-operator`
and `coredns`.

This page has no separate step for a policy control. The phase `routes` of
the driver is that control. From the sandbox pod to the bridge, the probe gets
`i/o timeout`. From the probe pod to a listener of the sandbox, it gets
`i/o timeout` too.

Then apply the ARIES chart. The archive `k8s.tar` holds the installer and the
chart. Extract it on the host, then run the installer from `$STAGING/src`:

```sh
set -euo pipefail; umask 077
. "$STAGING/session.sh"
cd "$STAGING/src"; tar -xf "$STAGING/media/k8s.tar"
KUBECONFIG="$STAGING/admin" bash k8s/apply-aries.sh \
  --values k8s/aries/values-local.yaml --runner-kubeconfig "$STAGING/runner"
```

The installer needs `helm` on `PATH` and the admin kubeconfig in `KUBECONFIG`.
The option `--runner-kubeconfig` writes the kubeconfig of the runner. That
kubeconfig holds the token of the ServiceAccount `aries`. The installer prints
the version of Kubernetes and the two CIDRs. It installs no workload. The
namespace `aries` then holds three ServiceAccounts, two Roles, two
RoleBindings, two Secrets and two ConfigMaps. Kubernetes adds the
ServiceAccount `default` and the ConfigMap `kube-root-ca.crt`. Helm adds the
Secret of its release.

The page [`k8s/README.md`](../../../../k8s/README.md#2-apply-aries) describes
a cluster that Invitro made with Calico. Only its section "Apply ARIES"
applies here. This page stands alone: follow the blocks of this section.

### Checks after the install

Run these read-only checks after the install. The comments give the expected
output. `kubectl auth can-i` exits with 1 for the answer `no`, thus `|| true`
keeps the shell open. In kubectl v1.34.3, the positional form
`can-i VERB pods/exec` gives wrong answers. Thus each check of a subresource
uses `--subresource=`:

```sh
set -euo pipefail; umask 077
. "$STAGING/session.sh"
test "$(kubectl config current-context)" = kind-aries-b7
kubectl get node aries-b7-control-plane -o wide      # Ready, v1.34.0
helm status aries -n aries                           # STATUS: deployed, REVISION: 1
helm list -A                                        # aries in aries, cilium in kube-system
kubectl -n aries get serviceaccount,role,rolebinding,secret,configmap -o name     # three ServiceAccounts (default, aries, aries-bridge); two of each other kind
kubectl -n aries get pods,services,networkpolicies -o name                         # nothing
KUBECONFIG="$STAGING/runner" kubectl auth whoami     # Username: system:serviceaccount:aries:aries
KUBECONFIG="$STAGING/runner" kubectl config view --minify -o jsonpath='{..namespace}{"\n"}'     # aries
for q in 'create pods' 'get pods' 'list pods' 'delete pods' 'create pods --subresource=exec' \
  'get pods --subresource=exec' 'get pods --subresource=log' 'create networkpolicies' \
  'create services' 'get secrets' 'create namespaces' 'get pods -n kube-system'; do
  printf '%s: ' "$q"; KUBECONFIG="$STAGING/runner" kubectl -n aries auth can-i $q || true
done     # yes nine times, then no three times
for q in 'get pods' 'create pods --subresource=exec' 'create pods' 'list pods' \
  'get pods --subresource=log' 'create networkpolicies'; do
  printf '%s: ' "$q"; kubectl --as=system:serviceaccount:aries:aries-bridge -n aries auth can-i $q || true
done     # yes, yes, then no four times
KUBECONFIG="$STAGING/runner" kubectl -n aries get pods,services,networkpolicies -o name     # nothing
```

The two loops prove that each account has only the rights of its Role.

### The images

The driver needs three images in the node, each with the run tag:
`docker.io/library/aries-bridge:TAG`, `docker.io/library/aries-debian:TAG` and
`docker.io/library/aries-debian-nonroot:TAG`. The tag must agree with
`^b7-[a-z0-9-]+$`. The driver stops on another form. `bin/media build` pulls
the base image `alpine/k8s:1.34.3` and the Debian image by its digest. It
builds the three images. It verifies the two packaged binaries in a stopped
container. `build.log` then has `verified aries-bridge <SHA-256>` and
`verified aries-guest <SHA-256>`, the two values of `SHA256`. It writes one
archive for each image:

```sh
set -euo pipefail; umask 077
cd "$STAGING/media"
sudo -n bin/media inventory > before
run=b7-$(date +%s); echo "$run" | tee run
sudo -n bin/media build "$run" 2>&1 | tee build.log
sha256sum bridge.tar sandbox.tar nonroot.tar | tee archives.sha256
for f in bridge sandbox nonroot; do
  sudo -n env HOME="$STAGING/root" DOCKER_CONFIG="$STAGING/docker-config" KUBECONFIG="$STAGING/admin" \
    kind load image-archive "$f.tar" --name aries-b7
done
for i in $(seq 1 12); do
  n=$(kubectl --kubeconfig "$STAGING/admin" get node aries-b7-control-plane \
    -o jsonpath='{range .status.images[*]}{.names}{"\n"}{end}' | grep -c ":$run" || true)
  [ "$n" = 3 ] && break; sleep 5
done
echo "images with the run tag in the node: $n"     # 3: the node shows them 10 s to 36 s after the load
test "$n" = 3
```

The archives have the mode `0644`, so the operator can hash them and give them
to `kind` without `sudo`. The bridge image has `kubectl` v1.34.3 from its base
image. The driver stops if the version is another one. The node shows its
images some seconds after the load. The loop reads the status of the node up
to 12 times, 5 seconds apart. The last command stops the block when the count
is not 3.

### The driver

These checks come before the driver. The last command must print nothing:

```sh
set -euo pipefail; umask 077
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

Run the driver as the operator, without `sudo`. The driver needs about 150
seconds. An SSH connection that ends kills the driver in a phase. Thus run it
in a detached script. The heredoc below is quoted: `bash` reads the variables
of the script when the script runs. `PIPESTATUS` is a variable of `bash`:

```sh
set -euo pipefail; umask 077
cat > "$STAGING/op/driver.sh" <<'EOF'
set -euo pipefail; umask 077
. "$STAGING/session.sh"
cd "$STAGING/media"
run=$(cat run)
status=0
KUBECONFIG="$STAGING/runner" B7_RUN="$run" B7_PODS=10.244.0.0/16 B7_SERVICES=10.96.0.0/16 \
  bin/driver -test.v -test.timeout=45m -test.run='^TestKubernetes$' 2>&1 | tee live.log || status=${PIPESTATUS[0]}
echo "driver exit=$status" | tee -a live.log
EOF
export STAGING
setsid nohup bash "$STAGING/op/driver.sh" > "$STAGING/op/driver.out" 2>&1 < /dev/null &
```

The last line returns at once. The script writes its output to
`$STAGING/op/driver.out`. `tee` stores the output of the driver in `live.log`.
The last line of each file is `driver exit=N`. A new shell has no `run`: the
script reads it from the file `run`.

The budget of the driver is 20 minutes. The timeout of 45 minutes leaves time
for the cleanup steps after an expired budget. The last line of a pass is
`driver exit=0`. `umask 077` keeps `live.log` private. `pipefail` makes the
pipeline fail when the driver fails. `|| status=${PIPESTATUS[0]}` then stores
the exit of the driver. It also keeps the shell open under `set -e`. Do not
use the form `{ ... } || status=$?`: `set -e` does not act inside the braces.
Without `pipefail`, the status of the pipeline is that of `tee`. The last line
then says `driver exit=0` for a failed run. To run one phase, add
`/^<phase>` to `-test.run`. `guestloss` is last on purpose: it ends with its
bridge stopped.

Wait for the driver to finish, with a bound:

```sh
set -euo pipefail; umask 077
for i in $(seq 1 80); do
  status=$(tail -n 1 "$STAGING/op/driver.out" 2>/dev/null || true)
  case "$status" in 'driver exit='*) break;; esac
  sleep 15
done
tail -n 1 "$STAGING/op/driver.out"     # driver exit=N; 80 reads of 15 seconds cover the budget of 20 minutes
```

After each exit of the driver, run these commands in a new shell:

```sh
set -euo pipefail; umask 077
cd "$STAGING/media"
grep -c 'no pods, services or policies remain' live.log || true   # 1: the namespace is empty
grep -c 'bridge absent after failed release' live.log || true     # 0
KUBECONFIG="$STAGING/runner" kubectl -n aries get pods,services,networkpolicies -o name   # must print nothing
ps -C kubectl -o pid,args || true                              # no port-forward of the run
ps -C driver,probe,aries-bridge,aries-guest,media -o pid,args || true   # the header only
```

Read the result in this order:

1. The log has the line `bridge absent after failed release`. Then the driver
   kept the sandbox and the policy of one phase on purpose. The driver could
   not confirm the release of that phase. That is residue to report. Delete
   nothing. Do not run the command of the third case. Stop and report.
2. The first count is `1`, the second count is `0`, and no command prints an
   object or a process. The cleanup is complete. Stop there.
3. The first count is `0`, and the log has no line of the first case. The
   driver did not finish its cleanup. The namespace held no object before the
   run, so each object in it is from the run. If a command prints an object,
   delete the objects of ARIES in the namespace:

   ```sh
   KUBECONFIG="$STAGING/runner" kubectl -n aries delete pods,services,networkpolicies --all --wait=true --timeout=120s
   ```

Stop each process that one of the two commands `ps` shows, by its PID.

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
- In `$STAGING/media`: the copy of `$MEDIA`, the evidence directory, the three
  archives, `live.log`, `build.log`, `archives.sha256`, `before` and `run`.
- In `$STAGING/op`: `driver.sh` and `driver.out`. The second file has the
  same lines as `live.log`.
- The three images of the run tag, in the host Engine and in the node. The
  copies in the node go away with the cluster.
- The cache of `kubectl` under `~/.kube/cache`, if the operator ran `kubectl`
  as that user.

### Evidence to retain

Keep this text, sanitized, from `live.log` and from the other records of the
run:

- `--- PASS` or `--- FAIL` of each phase, the line `driver exit=N`, and the
  run tag.
- The line `run <ID> private evidence <directory>` at the start of the log.
- Each line `allow` and each line `deny` of the probe. They prove the
  isolation before the grant and after the release.
- The four lines `kubelet exit for a helper on` and the two lines
  `mounts without execution`.
- The lines `kubectl call`, `against the bound of 20000 ms`, and the line of
  the removal.
- `fixture pod absent <run>-noexec` and `helper placed in the sandbox at`.
- `longest call` of each phase, and `RELEASED <phase> after <time>`.
- `helper file <path> mode 555 owner <owner>`.
- The lines `stdout=`, `stderr=` and `exit=` of the phase `guest`, and its
  two lines `pty=`: the terminal starts at 24 rows and 80 columns, then
  resizes to 40 rows and 100 columns.
- `reader.done is present`, `AfterAPI holds`, and
  `helper file, helper process and transfer stages are absent after the release`.
- `image user`, `setpriv for user 33:33`, and the ten refusals of `nonroot`
  and the twenty of `placement` (the lines with `guest-placement`).
- `kubectl processes of the helper attachments in the bridge`,
  `release after the transport loss`, `attachment lost` and `sandbox after the loss`.
- The SHA-256 of `live.log` and the three digests in `archives.sha256`. The
  image IDs in the host Engine and in the node.
- The SHA-256 of the inputs. The inputs are the file `SHA256`, `k8s.tar`, the
  Helm archive and binary, and the Cilium chart.
- For a failure, the exact lines with their bytes. The shell checks of the
  driver run with `-x`, so the log has the line that failed.

Do not copy audit records, `kubectl-timed.log`, kubeconfigs, tokens,
configuration files or the evidence directory. Then scan the retained text
for `token`, `Bearer`, `authorization`, `secret`, `api_key` and `password`.
Expect 0 lines.

### Cleanup

The cleanup returns the host to its baseline. Run each step in a new shell,
in this order. Stop on an error, and delete nothing else. Save the sanitized
evidence before step 6.

1. **The checks after the driver.** Run the block of
   [The driver](#the-driver) after the exit first.

2. **The release and the namespace.**

   ```sh
   set -euo pipefail; umask 077
   . "$STAGING/session.sh"
   test "$(kubectl config current-context)" = kind-aries-b7
   helm uninstall aries -n aries --wait --timeout 90s          # release "aries" uninstalled
   helm list -A                                                # cilium only
   kubectl delete namespace aries --wait=true --timeout=60s     # namespace "aries" deleted
   kubectl get namespace aries --ignore-not-found -o name       # nothing
   ```

3. **The cluster.** `kind delete cluster` removes the cluster. The image of
   the node stays in the host Engine. Step 4 removes it when the inventory
   shows it.

   ```sh
   set -euo pipefail; umask 077
   sudo -n env HOME="$STAGING/root" DOCKER_CONFIG="$STAGING/docker-config" KUBECONFIG="$STAGING/admin" \
     kind delete cluster --name aries-b7
   sudo -n env HOME="$STAGING/root" DOCKER_CONFIG="$STAGING/docker-config" KUBECONFIG="$STAGING/admin" \
     kind get clusters     # No kind clusters found.
   ```

4. **The image of the node.** It has no tag of the run, thus `untag` removes
   it. The two checks bind: the block stops if a container stays or if the
   inventory does not show the image.

   ```sh
   set -euo pipefail; umask 077
   cd "$STAGING/media"
   sudo -n bin/media inventory > after-cluster
   test "$(grep -c '^container ' after-cluster || true)" = 0      # no container stays
   grep -q 'kindest/node@sha256:7416a61b' after-cluster     # the image of the node is in the inventory
   sudo -n bin/media untag kindest/node@sha256:7416a61b42b1662ca6ca89f02028ac133a309a2a30ba309614e8ec94d976dc5a
   ```

5. **The images of the run and of its build.** `bin/media` removes only the
   three tags of the run. `bin/media remove` stops on an absent tag, thus
   `grep` runs it only for a tag that the inventory shows:

   ```sh
   set -euo pipefail; umask 077
   cd "$STAGING/media"; run=$(cat run)
   grep -q ":$run" after-cluster && sudo -n bin/media remove "$run"    # three lines "remove <name>", in any order
   sudo -n bin/media inventory > after
   diff <(sort "$STAGING/baseline") <(sort after) || true     # the image lines that the run added
   ```

   The diff shows the two pulled base images and the intermediate images of
   the build. `diff` exits with 1 when the two files differ, so `|| true`
   keeps the shell open under `set -e`. From `$STAGING/media`, give the ID of
   each line `image` of the diff to `untag`: `sudo -n bin/media untag ID`.
   Then prove that the host Engine is at its baseline again:

   ```sh
   set -euo pipefail; umask 077
   cd "$STAGING/media"
   sudo -n bin/media inventory > after
   diff <(sort "$STAGING/baseline") <(sort after)     # nothing: a difference stops the shell
   ```

6. **The run files.** This step comes after the last use of `bin/media`. The
   directories hold the logs, the evidence directory and the archives. They
   can hold wire-supplied data.

   ```sh
   set -euo pipefail; umask 077
   rm -rf "$STAGING/media" "$STAGING/op" "$STAGING/baseline" "$STAGING/dl" "$STAGING/src"
   ```

7. **The kubeconfigs.** The admin kubeconfig has no context after the delete.
   The kubeconfig of the runner holds the token of the ServiceAccount `aries`.
   That account went with the namespace. Copy neither file into the evidence.

   ```sh
   set -euo pipefail; umask 077
   . "$STAGING/session.sh"
   kubectl config get-contexts     # the header only
   rm "$STAGING/admin" "$STAGING/runner"
   ```

8. **The cache of `kubectl`.** The operator ran `kubectl`, thus `~/.kube`
   holds its cache. `rmdir` stops if the directory holds another file, for
   example a `config`.

   ```sh
   set -euo pipefail; umask 077
   rm -r ~/.kube/cache
   rmdir ~/.kube
   ```

9. **The directory `root`.** It belongs to root, thus its removal is the
   fourth use of `sudo -n`.

   ```sh
   set -euo pipefail; umask 077
   sudo -n rm -rf "$STAGING/root"
   find "$STAGING" ! -user "$(id -un)"     # nothing
   ```

10. **The staging directory.** As the operator, remove `$STAGING`. It holds
    `bin/helm`, the directories of Helm, `docker-config`, `session.sh`,
    `kind-config.yaml` and `cilium-1.19.2.tgz`. Save nothing before the
    removal, except the sanitized evidence.

    ```sh
    set -euo pipefail; umask 077
    rm -rf "$STAGING"
    ```

11. **The final checks.** They are read-only.

    ```sh
    set -euo pipefail; umask 077
    ps -C kubectl,driver,probe,aries-bridge,aries-guest,media,kind,helm -o pid,args || true   # the header only
    ls -d ~/.kube ~/.docker 2>/dev/null || true     # nothing: the two directories are absent
    ip route | grep -E '10\.244\.|10\.96\.' || echo "no route in the CIDRs of the run"
    dpkg-query -W -f='${Package} ${Version} ${Status}\n' docker.io containerd runc
    systemctl is-active docker containerd     # active, active
    ```

After the cleanup, these things stay on the host:

- The Docker network `kind`, with its interface and its route. `kind delete
  cluster` does not remove it. `bin/media` has no command for a network.
- Docker Engine, containerd and runc: installed, active and enabled. `kind`
  and `kubectl` stay in `/usr/local/bin`.
- The anonymous volume of the node container is not verified. The inventory
  of `bin/media` has no volume.
- The directory `/root` is not examined. `kind` ran with `HOME=$STAGING/root`,
  thus `/root` received no file of the run.

On the development machine, remove `$MEDIA` when the run is complete.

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
