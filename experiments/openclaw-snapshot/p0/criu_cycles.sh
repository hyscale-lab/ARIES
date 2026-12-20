#!/usr/bin/env bash
# P0 baseline 2: checkpoint and restore a standalone OpenClaw gateway pod with
# CRIU, as in experiments/harness-start (Part B), REPS times, and print one
# tab-separated line per cycle.
#
# Run it on the worker being checkpointed, so a slow link to the machine that
# started it cannot stretch a measurement:
#
#   KUBECONFIG=~/criu-probe.kubeconfig criu_cycles.sh --node NODE_NAME \
#     --config openclaw.json --reps 10 > criu.tsv
#
# The kubeconfig needs the checkpoint API (create on nodes/proxy) and pods and
# ConfigMaps in namespace aries-probe; criu-probe-rbac.yaml grants exactly
# that. ARIES's own service account cannot reach the checkpoint API.
#
# The pod runs the derived OpenClaw image with the configuration of a real
# ARIES run (harness/openclaw.json from a run directory), 2 CPUs and 4 GiB, and
# the RuntimeDefault seccomp profile, which keeps io_uring away from CRIU. The
# node needs CRIU with `file-locks` in /etc/criu/runc.conf, and buildah.
#
# Per cycle:
#   fresh_ready_s     pod applied until the gateway logs "ready"
#   checkpoint_s      the kubelet's checkpoint API call, through the API server
#   archive_mb        the checkpoint archive's size
#   package_s         buildah packaging the archive as a checkpoint image
#   import_s          importing that image into the node's containerd
#   restore_ready_s   restored pod applied until Kubernetes reports it Ready
#   restore_readyz_s  until /readyz answers ready inside it
#   fresh_cpu_s, fresh_mem_mib, fresh_peak_mib, restore_cpu_s, restore_mem_mib,
#   restore_peak_mib  the container's own cgroup when each pod became ready:
#                     CPU-seconds, memory now and at its peak. A restored
#                     container's cgroup is new, so it counts only the restore
#                     and what ran after it.
# Each cycle removes its archive and images afterwards.
set -euo pipefail

node="" config="" reps=10
image=aries-local/openclaw:2026.7.1-plugins-e3895e0bf672
namespace=aries-probe
while [ $# -gt 0 ]; do
  case "$1" in
    --node) node=$2; shift 2 ;;
    --config) config=$2; shift 2 ;;
    --reps) reps=$2; shift 2 ;;
    --image) image=$2; shift 2 ;;
    *) echo "unknown option: $1" >&2; exit 2 ;;
  esac
done
[ -n "$node" ] && [ -f "$config" ] || { echo "--node and --config are required" >&2; exit 2; }
K=(kubectl -n "$namespace")
ms() { echo $(( $(date +%s%N) / 1000000 )); }
checkpoints=/var/lib/kubelet/checkpoints

"${K[@]}" create configmap openclaw-probe --from-file=openclaw.json="$config" --dry-run=client -o yaml | "${K[@]}" apply -f - >/dev/null

pod_spec() { # name image [gateway]
  cat <<EOF
apiVersion: v1
kind: Pod
metadata: {name: $1, namespace: $namespace}
spec:
  nodeSelector: {kubernetes.io/hostname: $node}
  securityContext: {seccompProfile: {type: RuntimeDefault}}
  containers:
  - name: harness
    image: $2
    imagePullPolicy: Never
EOF
  [ -z "${3:-}" ] || echo '    command: ["sh", "-c", "cp /cfg/openclaw.json /home/node/.openclaw/openclaw.json && exec openclaw gateway run --port 18790 --auth token --bind loopback"]'
  cat <<EOF
    env:
    - {name: OPENCLAW_GATEWAY_TOKEN, value: probe}
    - {name: DEEPSEEK_API_KEY, value: probe}
    - {name: OPENCLAW_CONFIG_PATH, value: /home/node/.openclaw/openclaw.json}
    resources: {limits: {cpu: "2", memory: 4Gi}, requests: {cpu: "2", memory: 4Gi}}
    volumeMounts: [{name: cfg, mountPath: /cfg}]
  volumes: [{name: cfg, configMap: {name: openclaw-probe}}]
EOF
}
readyz='require("http").get({host:"127.0.0.1",port:18790,path:"/readyz",timeout:1000},r=>{let b="";r.on("data",c=>b+=c);r.on("end",()=>{try{process.exit(r.statusCode===200&&JSON.parse(b).ready===true?0:1)}catch{process.exit(1)}})}).on("error",()=>process.exit(1))'

cgroup() { # pod: "cpu_s mem_mib peak_mib" from the container's own cgroup
  "${K[@]}" exec "$1" -- sh -c 'c=/sys/fs/cgroup; echo $(awk "/^usage_usec/ {print \$2}" $c/cpu.stat) $(cat $c/memory.current) $(cat $c/memory.peak)' |
    awk '{ printf "%.2f\t%d\t%d", $1 / 1e6, $2 / 1048576, $3 / 1048576 }'
}

cleanup() { # tag
  "${K[@]}" delete pod oc-probe oc-restored --ignore-not-found --wait >/dev/null
  sudo sh -c "rm -f $checkpoints/*oc-probe*"
  rm -f "$HOME/ckpt-oc.tar"
  sudo ctr -n k8s.io images rm "localhost/aries-ckpt/openclaw:$1" >/dev/null 2>&1 || true
  sudo buildah rmi "localhost/aries-ckpt/openclaw:$1" >/dev/null 2>&1 || true
}

printf 'cycle\tfresh_ready_s\tcheckpoint_s\tarchive_mb\tpackage_s\timport_s\trestore_ready_s\trestore_readyz_s\tfresh_cpu_s\tfresh_mem_mib\tfresh_peak_mib\trestore_cpu_s\trestore_mem_mib\trestore_peak_mib\n'
for cycle in $(seq "$reps"); do
  tag=cycle$cycle
  cleanup "$tag"

  t0=$(ms); pod_spec oc-probe "$image" gateway | "${K[@]}" apply -f - >/dev/null
  until "${K[@]}" logs oc-probe 2>/dev/null | grep -q '\] ready'; do
    sleep 0.2; [ $(( $(ms) - t0 )) -lt 180000 ] || { echo "cycle $cycle: gateway never ready" >&2; exit 1; }
  done
  fresh=$(( $(ms) - t0 ))
  fresh_cg=$(cgroup oc-probe)
  sleep 5

  t0=$(ms); kubectl create --raw "/api/v1/nodes/$node/proxy/checkpoint/$namespace/oc-probe/harness" -f /dev/null >/dev/null
  checkpoint=$(( $(ms) - t0 ))
  archive=$(sudo sh -c "ls -t $checkpoints/*oc-probe* | head -1")
  archive_mb=$(sudo du -m "$archive" | cut -f1)

  t0=$(ms); c=$(sudo buildah from scratch); sudo buildah add "$c" "$archive" / >/dev/null
  sudo buildah config --annotation=io.kubernetes.cri-o.annotations.checkpoint.name=harness \
    --annotation=org.criu.checkpoint.container.name=harness "$c"
  sudo buildah commit -q "$c" "localhost/aries-ckpt/openclaw:$tag" >/dev/null; sudo buildah rm "$c" >/dev/null
  sudo buildah push -q "localhost/aries-ckpt/openclaw:$tag" "oci-archive:$HOME/ckpt-oc.tar:localhost/aries-ckpt/openclaw:$tag"
  t1=$(ms); sudo ctr -n k8s.io images import --all-platforms "$HOME/ckpt-oc.tar" >/dev/null 2>&1; t2=$(ms)
  package=$(( t1 - t0 )) import=$(( t2 - t1 ))

  "${K[@]}" delete pod oc-probe --wait >/dev/null
  t0=$(ms); pod_spec oc-restored "localhost/aries-ckpt/openclaw:$tag" | "${K[@]}" apply -f - >/dev/null
  "${K[@]}" wait --for=condition=Ready pod/oc-restored --timeout=120s >/dev/null; t1=$(ms)
  until "${K[@]}" exec oc-restored -- node -e "$readyz" 2>/dev/null; do
    sleep 0.1; [ $(( $(ms) - t0 )) -lt 120000 ] || break
  done
  t2=$(ms)
  restore_cg=$(cgroup oc-restored)
  awk -v c="$cycle" -v f="$fresh" -v k="$checkpoint" -v a="$archive_mb" -v p="$package" -v i="$import" -v r="$(( t1 - t0 ))" -v z="$(( t2 - t0 ))" \
    'BEGIN { printf "%d\t%.2f\t%.2f\t%d\t%.2f\t%.2f\t%.2f\t%.2f\t", c, f/1000, k/1000, a, p/1000, i/1000, r/1000, z/1000 }'
  printf '%s\t%s\n' "$fresh_cg" "$restore_cg"
  cleanup "$tag"
done
