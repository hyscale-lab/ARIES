#!/usr/bin/env bash
# Replays mb-noop cold, once per level and repetition, with the harness's CPU
# and memory set per level, and lists every run in sweep.tsv. Levels are
# visited round-robin, so a drift over time spreads across all of them.
#
#   experiments/harness-start/sweep.sh --harness openclaw --address IP --prometheus URL \
#     --reps 5 --out DIR [--levels "2:4096 1:4096 ..."] [--bridge-repository REPO]
#
# A level is CPUS:MEMORY_MIB. Run it from the ARIES checkout on a worker, with
# the harness's recording installed (scripts/microbench/run.sh --mode replay).
set -uo pipefail

harness="" address="" prometheus="" reps=5 out="" bridge_repository=""
levels="2:4096 0.5:4096 1:4096 4:4096 8:4096 2:1024 2:2048 2:8192"
while [ $# -gt 0 ]; do
  case "$1" in
    --harness) harness=$2; shift 2 ;;
    --address) address=$2; shift 2 ;;
    --prometheus) prometheus=$2; shift 2 ;;
    --reps) reps=$2; shift 2 ;;
    --out) out=$2; shift 2 ;;
    --levels) levels=$2; shift 2 ;;
    --bridge-repository) bridge_repository=$2; shift 2 ;;
    *) echo "unknown option: $1" >&2; exit 2 ;;
  esac
done
[ -n "$harness" ] && [ -n "$address" ] && [ -n "$prometheus" ] && [ -n "$out" ] ||
  { echo "--harness, --address, --prometheus and --out are required" >&2; exit 2; }
mkdir -p "$out"
list=$out/sweep.tsv
[ -f "$list" ] || printf 'harness\tcpus\tmemory_mib\trepetition\texit\trun_dir\tstarted\n' >"$list"
bridge=()
[ -z "$bridge_repository" ] || bridge=(--bridge-repository "$bridge_repository")

for repetition in $(seq "$reps"); do
  for level in $levels; do
    cpus=${level%%:*} memory=${level##*:}
    started=$(date -u +%FT%TZ)
    log=$out/$harness-${cpus}cpu-${memory}mib-$repetition.log
    scripts/microbench/run.sh --harness "$harness" --backend k8s --mode replay --runs 1 \
      --tasks mb-noop --address "$address" --prometheus "$prometheus" "${bridge[@]}" \
      --harness-cpus "$cpus" --harness-memory "$memory" >"$log" 2>&1
    status=$?
    # Only the run's name is listed: the full path names the worker's user.
    run_dir=runs/$(basename "$(grep -o '/[^ ]*/runs/[^ ]*' "$log" | tail -1)")
    printf '%s\t%s\t%s\t%s\t%s\t%s\t%s\n' "$harness" "$cpus" "$memory" "$repetition" "$status" "$run_dir" "$started" >>"$list"
    echo "$harness ${cpus}cpu ${memory}MiB rep $repetition: exit $status"
  done
done
