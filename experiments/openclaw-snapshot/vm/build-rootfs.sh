#!/usr/bin/env bash
# Builds the OpenClaw guest's root filesystem from the image ARIES runs.
#
#   sudo vm/build-rootfs.sh OUT_DIR [IMAGE]
#
# IMAGE defaults to the derived image (OpenClaw 2026.7.1 with the DeepSeek
# provider plugin), built here with the recipe ARIES uses
# (pkg/harness/openclaw.PluginDockerfile) if Docker does not have it. The
# image's files go into OUT_DIR/rootfs.ext4 (4 GiB, sparse), with
# vm/aries-init as /aries/init and the image's ENV and WORKDIR in
# /aries/image.env. Needs Docker and root.
set -euo pipefail

out=${1:?usage: build-rootfs.sh OUT_DIR [IMAGE]}
image=${2:-aries-local/openclaw:2026.7.1-plugins-e3895e0bf672}
here=$(cd "$(dirname "$0")" && pwd)
mkdir -p "$out"

if ! docker image inspect "$image" >/dev/null 2>&1; then
  build=$(mktemp -d)
  printf '%s\n' 'ARG BASE' 'FROM ${BASE}' 'ARG PLUGINS' \
    'RUN for spec in $PLUGINS; do OPENCLAW_CONFIG_PATH=/home/node/.openclaw/openclaw.json openclaw plugins install "$spec" || exit 1; done' \
    >"$build/Dockerfile"
  docker build -q -t "$image" --build-arg BASE=ghcr.io/openclaw/openclaw:2026.7.1 \
    --build-arg PLUGINS=@openclaw/deepseek-provider@2026.7.1 "$build" >/dev/null
  rm -rf "$build"
fi

rootfs=$out/rootfs.ext4
mnt=$(mktemp -d)
container=$(docker create "$image")
cleanup() {
  mountpoint -q "$mnt" && umount "$mnt"
  rmdir "$mnt" 2>/dev/null || true
  docker rm -f "$container" >/dev/null 2>&1 || true
}
trap cleanup EXIT

rm -f "$rootfs"
truncate -s 4G "$rootfs"
mkfs.ext4 -q -F "$rootfs"
mount -o loop "$rootfs" "$mnt"
docker export "$container" | tar -x -C "$mnt"
install -D -m 755 "$here/aries-init" "$mnt/aries/init"
install -m 644 "$here/guest-agent.js" "$mnt/aries/guest-agent.js"
{
  docker image inspect -f '{{range .Config.Env}}{{println .}}{{end}}' "$image" | sed '/^$/d; s/=\(.*\)/="\1"/'
  echo "ARIES_WORKDIR=\"$(docker image inspect -f '{{.Config.WorkingDir}}' "$image")\""
} >"$mnt/aries/image.env"
printf '127.0.0.1 localhost openclaw\n' >"$mnt/etc/hosts"
printf 'nameserver 1.1.1.1\n' >"$mnt/etc/resolv.conf"
sync
echo "rootfs: $rootfs ($(du -h "$rootfs" | cut -f1) used of 4G)"
cat "$mnt/aries/image.env"
