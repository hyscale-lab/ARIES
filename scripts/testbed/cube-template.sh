#!/usr/bin/env bash
# Builds a CubeSandbox template from a task image, for sandbox.deployment.cube.
# Run it on the Cube node.
#
#   scripts/testbed/cube-template.sh IMAGE ALIAS CPUS MEMORY_MB ENVD [DISK]
#
# CPUS and MEMORY_MB must equal the sandbox resources ARIES requests, since a
# template fixes them and ARIES refuses a sandbox that differs. ENVD is the
# envd binary to inject: the v0.8.0 CLI embeds none, so take it from the
# cubesandbox-base image. The template keeps /bin/sleep infinity running,
# which envd needs, and leaves out the CubeEgress CA, as Phase 0 did. DISK is
# the sandbox's writable layer, 10Gi unless given.
set -euo pipefail

[ $# -eq 5 ] || [ $# -eq 6 ] || { sed -n '2,13p' "$0" >&2; exit 2; }
image=$1 alias=$2 cpus=$3 memory=$4 envd=$5 disk=${6:-10Gi}
case "$cpus" in ''|*[!0-9.]*) echo "CPUS must be a number" >&2; exit 2 ;; esac
case "$memory" in ''|*[!0-9]*) echo "MEMORY_MB must be a whole number" >&2; exit 2 ;; esac
[ -x "$envd" ] || { echo "$envd is not an executable envd" >&2; exit 2; }
millicores=$(awk -v cpus="$cpus" 'BEGIN { printf "%d", cpus * 1000 + 0.5 }')

if cubemastercli tpl ls | awk 'NR > 1 { print $2 }' | grep -qxF "$alias"; then
  echo "template $alias already exists; delete it first to rebuild it" >&2
  exit 1
fi
output=$(cubemastercli tpl create-from-image --image "$image" --alias "$alias" \
  --cpu "$millicores" --memory "$memory" --writable-layer-size "$disk" --cmd /bin/sleep --arg infinity \
  --enable-inject-envd --envd-path "$envd" --with-cube-ca=false)
echo "$output"
job=$(printf '%s\n' "$output" | grep -oE '[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}' | head -1)
[ -n "$job" ] || { echo "no job ID in the output above" >&2; exit 1; }
cubemastercli tpl watch --job-id "$job"
cubemastercli tpl ls | awk -v alias="$alias" 'NR == 1 || $2 == alias'
