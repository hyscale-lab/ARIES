#!/usr/bin/env bash
# Runs the microbenchmark tasks for one harness on one deployment backend,
# behind aries-replay, and lists every run in a manifest for analyze.py.
#
#   scripts/microbench/run.sh --harness openclaw --backend docker --mode record \
#     --address 10.0.1.3 --prometheus http://10.106.21.199:9090
#   scripts/microbench/run.sh --harness openclaw --backend k8s --mode replay \
#     --runs 10 --address 10.0.1.3 --prometheus http://10.106.21.199:9090
#
# Record once per harness, against the real model; then replay on every
# backend, so all of them see the same model output and latency. Run it from an
# ARIES checkout on the node the comparison measures, with bin/ built, the
# tasks packed (scripts/microbench/pack.sh) and, for record mode, the model key
# in DEEPSEEK_API_KEY or DEEPSEEK_API.key. Kubernetes runs use $KUBECONFIG.
# --bridge-repository maps the Kubernetes bridge image to another repository,
# such as one loaded onto the node, keeping the commit tag ARIES requests.
# --runtime-class runs Kubernetes sandbox pods under a RuntimeClass, such as
# gvisor or kata, and --agent-sandbox creates them as agent-sandbox Sandboxes;
# --warm-pool N claims them from a run-owned pool of N ready pods instead. The
# setup is then named k8s[-agent-sandbox|-warm-pool][-CLASS] in runs and the
# manifest.
# --cube API_URL runs each sandbox in CubeSandbox instead, from the template
# --cube-template names, with CubeProxy's root CA in --cube-ca; --backend then
# places only the harness and bridge, and the setup is named BACKEND-cube.
# --cube-metrics URL measures the sandboxes from scripts/testbed/cube-exporter.py
# on the Cube node.
# --harness-cpus N and --harness-memory MIB replace the profile's harness
# resources (2 CPUs, 4096 MiB); the run's name then ends in -hNcpu-MIBmib.
#
# Each harness is created while its sandbox starts, as ARIES does by default;
# --sequential creates it after the bridge registers the sandbox. --warm runs
# each task twice on the same harness and sandbox, the first run cold and the
# second warm; a plain recording serves it, since both runs are the same
# conversation. --tasks runs a comma-separated subset of the profile's tasks.
# Kubernetes pods are pinned to this node, where the Docker runs go.
set -euo pipefail

harness="" backend="" mode="" runs=1 address="" prometheus="" pace=recorded port=8090 bridge_repository=""
parallel=true warm=false tasks="" runtime_class="" agent_sandbox=false warm_pool=0
cube="" cube_ca="" cube_template="" cube_metrics="" harness_cpus="" harness_memory=""
usage() { sed -n '2,35s/^# \{0,1\}//p' "$0"; }
while [ $# -gt 0 ]; do
  case "$1" in
    --harness) harness=$2; shift 2 ;;
    --backend) backend=$2; shift 2 ;;
    --mode) mode=$2; shift 2 ;;
    --runs) runs=$2; shift 2 ;;
    --address) address=$2; shift 2 ;;
    --prometheus) prometheus=$2; shift 2 ;;
    --pace) pace=$2; shift 2 ;;
    --port) port=$2; shift 2 ;;
    --bridge-repository) bridge_repository=$2; shift 2 ;;
    --runtime-class) runtime_class=$2; shift 2 ;;
    --agent-sandbox) agent_sandbox=true; shift ;;
    --warm-pool) warm_pool=$2; agent_sandbox=true; shift 2 ;;
    --cube) cube=$2; shift 2 ;;
    --cube-ca) cube_ca=$2; shift 2 ;;
    --cube-template) cube_template=$2; shift 2 ;;
    --cube-metrics) cube_metrics=$2; shift 2 ;;
    --harness-cpus) harness_cpus=$2; shift 2 ;;
    --harness-memory) harness_memory=$2; shift 2 ;;
    --sequential) parallel=false; shift ;;
    --warm) warm=true; shift ;;
    --tasks) tasks=$2; shift 2 ;;
    -h|--help) usage; exit 0 ;;
    *) echo "unknown option: $1" >&2; usage >&2; exit 2 ;;
  esac
done
case "$harness" in openclaw|hermes) ;; *) echo "--harness must be openclaw or hermes" >&2; exit 2 ;; esac
case "$backend" in docker|k8s) ;; *) echo "--backend must be docker or k8s" >&2; exit 2 ;; esac
case "$mode" in record|replay) ;; *) echo "--mode must be record or replay" >&2; exit 2 ;; esac
case "$runs" in ''|*[!0-9]*|0) echo "--runs must be a positive number" >&2; exit 2 ;; esac
[ -n "$address" ] || { echo "--address is required: this node's IP, which harness containers and pods reach aries-replay at" >&2; exit 2; }
[ -n "$prometheus" ] || { echo "--prometheus is required" >&2; exit 2; }
setup=$backend
if [ -n "$runtime_class" ] || [ "$agent_sandbox" = true ]; then
  [ "$backend" = k8s ] || { echo "--runtime-class and --agent-sandbox apply only to --backend k8s" >&2; exit 2; }
  case "$runtime_class" in ""|[a-z0-9]|[a-z0-9]*[a-z0-9]) ;; *) echo "--runtime-class must be a RuntimeClass name" >&2; exit 2 ;; esac
  case "$warm_pool" in ''|*[!0-9]*) echo "--warm-pool must be a number" >&2; exit 2 ;; esac
  if [ "$warm_pool" -gt 0 ]; then setup=$setup-warm-pool; elif [ "$agent_sandbox" = true ]; then setup=$setup-agent-sandbox; fi
  [ -z "$runtime_class" ] || setup=$setup-$runtime_class
fi
if [ -n "$cube" ] || [ -n "$cube_ca" ] || [ -n "$cube_template" ] || [ -n "$cube_metrics" ]; then
  [ -n "$cube" ] && [ -n "$cube_ca" ] && [ -n "$cube_template" ] || { echo "--cube needs --cube-ca and --cube-template" >&2; exit 2; }
  [ -z "$runtime_class" ] && [ "$agent_sandbox" = false ] || { echo "--cube replaces the Kubernetes sandbox options" >&2; exit 2; }
  cube_ca=${cube_ca/#\~\//$HOME/}
  [ -f "$cube_ca" ] || { echo "--cube-ca $cube_ca is not a file" >&2; exit 2; }
  cube_ca=$(cd "$(dirname "$cube_ca")" && pwd)/$(basename "$cube_ca")
  setup=$setup-cube
fi
[ "$mode" = replay ] || [ "$runs" -eq 1 ] || { echo "record mode makes one run; replay the recording for repetitions" >&2; exit 2; }

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
cd "$root"
for binary in bin/aries bin/aries-replay; do
  [ -x "$binary" ] || { echo "$binary is missing; run make build" >&2; exit 1; }
done
[ -d .cache/microbench ] || { echo ".cache/microbench is missing; run scripts/microbench/pack.sh" >&2; exit 1; }

store_dir=.cache/microbench-replay/$harness
store=$store_dir/recordings.jsonl
mkdir -p "$store_dir" .cache/microbench-runs
if [ "$mode" = record ] && [ -s "$store" ]; then
  echo "$store already holds a recording; move it aside to record again" >&2
  exit 1
fi
if [ "$mode" = replay ] && [ ! -s "$store" ]; then
  echo "$store is missing; record first" >&2
  exit 1
fi

stamp=$(date -u +%Y%m%dT%H%M%SZ)
variant=$([ "$warm" = true ] && echo warm || echo cold)-$([ "$parallel" = true ] && echo parallel || echo sequential)
name=$harness-microbench-$setup-$mode-$variant
if [ -n "$harness_cpus" ] || [ -n "$harness_memory" ]; then
  [[ "${harness_cpus:-2}" =~ ^[0-9]+(\.[0-9]+)?$ ]] && [[ "${harness_memory:-4096}" =~ ^[0-9]+$ ]] ||
    { echo "--harness-cpus takes a number of CPUs and --harness-memory MiB" >&2; exit 2; }
  name=$name-h${harness_cpus:-2}cpu-${harness_memory:-4096}mib
fi
profile=.cache/microbench-runs/$name.json
python3 - "profiles/comparison/$harness-microbench-$backend.json" "$profile" "$name" "$address:$port" "$prometheus" "$root" "$bridge_repository" "$parallel" "$warm" "$(hostname)" "$tasks" "$runtime_class" "$agent_sandbox" "$warm_pool" "$cube" "$cube_ca" "$cube_template" "$cube_metrics" "$harness_cpus" "$harness_memory" <<'PY'
import json, os, sys
source, target, name, address, prometheus, root, bridge_repository, parallel, warm, node, tasks, runtime_class, agent_sandbox, warm_pool, cube, cube_ca, cube_template, cube_metrics, harness_cpus, harness_memory = sys.argv[1:]
profile = json.load(open(source))
profile["name"] = name
# The written profile lives elsewhere, so its relative paths become absolute.
profile["versions_file"] = root + "/configs/microbench-versions.json"
profile["overrides_file"] = root + "/profiles/comparison/" + profile["overrides_file"]
if harness_cpus or harness_memory:
    overrides = json.load(open(profile["overrides_file"]))
    resources = overrides.setdefault("harness_resources", {})
    if harness_cpus:
        resources["cpu"] = float(harness_cpus)
    if harness_memory:
        resources["memory_mb"] = int(harness_memory)
    profile["overrides_file"] = os.path.splitext(os.path.abspath(target))[0] + "-overrides.json"
    json.dump(overrides, open(profile["overrides_file"], "w"), indent=2)
profile["model"]["base_url"] = "http://%s/v1" % address
placement = profile["sandbox"]["deployment"]
placement[placement["backend"]]["prometheus_url"] = prometheus
if runtime_class:
    placement["kubernetes"]["runtime_class"] = runtime_class
if agent_sandbox == "true":
    placement["kubernetes"]["agent_sandbox"] = True
if int(warm_pool) > 0:
    placement["kubernetes"]["warm_pool"] = int(warm_pool)
if cube:
    # The harness keeps the profile's backend and, with it, the run's
    # measurement; the sandbox moves to Cube. Every microbench task uses one
    # image (benchmarks/microbench/README.md).
    harness = profile["harness"]["deployment"]
    harness[harness["backend"]].update({key: value for key, value in placement[placement["backend"]].items() if key == "prometheus_url"})
    profile["sandbox"]["deployment"] = {"backend": "cube", "cube": {
        "api_url": cube, "ca_file": cube_ca, "templates": {"python:3.12.12-slim-bookworm": cube_template}}}
    if cube_metrics:
        profile["sandbox"]["deployment"]["cube"]["metrics_url"] = cube_metrics
if bridge_repository:
    bridge = profile["bridge"]["deployment"]
    if bridge["backend"] != "kubernetes":
        sys.exit("--bridge-repository applies only to Kubernetes runs")
    bridge["kubernetes"]["images"] = {"aries-bridge": bridge_repository}
if tasks:
    subset = tasks.split(",")
    if any(task not in profile["benchmark"]["tasks"] for task in subset):
        sys.exit("--tasks must name tasks from " + ",".join(profile["benchmark"]["tasks"]))
    profile["benchmark"]["tasks"] = subset
execution = profile.setdefault("execution", {})
execution["parallel_start"] = parallel == "true"
if warm == "true":
    execution["warmup"] = {}
for role in ("harness", "sandbox", "bridge"):
    deployment = profile[role]["deployment"]
    if deployment["backend"] == "kubernetes":
        deployment["kubernetes"]["node_selector"] = {"kubernetes.io/hostname": node}
json.dump(profile, open(target, "w"), indent=2)
PY

if [ "$mode" = record ] && [ -z "${DEEPSEEK_API_KEY:-}" ]; then
  [ -f DEEPSEEK_API.key ] || { echo "record mode needs DEEPSEEK_API_KEY or DEEPSEEK_API.key" >&2; exit 1; }
  DEEPSEEK_API_KEY=$(tr -d '\n' < DEEPSEEK_API.key)
fi
# In replay mode the key is never sent anywhere; ARIES only requires one.
export DEEPSEEK_API_KEY=${DEEPSEEK_API_KEY:-unused}

requests=$store_dir/requests-$setup-$mode-$stamp.jsonl
# Another server on the port would answer the readiness check below in place
# of this one, and its recordings and request log are not this run's.
if curl -s -o /dev/null "http://127.0.0.1:$port/v1/models"; then
  echo "port $port already has a server; stop it first" >&2
  exit 1
fi
./bin/aries-replay -mode "$mode" -addr "0.0.0.0:$port" -store "$store" -log "$requests" -pace "$pace" -model deepseek-flash \
  >"$store_dir/server-$stamp.log" 2>&1 &
server=$!
trap 'kill "$server" 2>/dev/null || true; wait "$server" 2>/dev/null || true' EXIT
for _ in $(seq 50); do
  # Any HTTP answer will do: in record mode an unauthenticated probe is passed
  # to the upstream, which refuses it.
  curl -s -o /dev/null "http://127.0.0.1:$port/v1/models" && break
  kill -0 "$server" 2>/dev/null || { cat "$store_dir/server-$stamp.log" >&2; exit 1; }
  sleep 0.2
done

manifest=.cache/microbench-runs/manifest.tsv
[ -f "$manifest" ] || printf 'harness\tbackend\tmode\trepetition\trun_dir\trequests\tvariant\n' >"$manifest"
for repetition in $(seq "$runs"); do
  echo "==> $name, run $repetition of $runs"
  log=.cache/microbench-runs/$name-$stamp-$repetition.log
  status=0
  ./bin/aries "$profile" >"$log" 2>&1 || status=$?
  run_dir=$(sed -n 's/.*"output_dir":"\([^"]*\)".*/\1/p' "$log" | head -1)
  printf '%s\t%s\t%s\t%s\t%s\t%s\t%s\n' "$harness" "$setup" "$mode" "$repetition" "$run_dir" "$requests" "$variant" >>"$manifest"
  echo "    ${run_dir:-no run directory} (exit $status)"
done
