#!/bin/bash
set -euo pipefail
umask 077
r=/local/full-stock-shadow-v1; b=/local/zb-study3-stock; arm=$1;w=$r/$arm; cd "$w";export AENV_HOME_PATH=$w/home AENV_RUNTIME_PATH=$w/run API_ADDR=127.0.0.1:18763 TMPDIR=$w/tmp XDG_CONFIG_HOME=$w/xdg REGCTL_CONFIG=$b/registry/regctl.json RUST_LOG=info,agentenv::sandbox::firecracker::startup_pack=debug,agentenv::sandbox::firecracker::sandbox=debug AENV_LOG_FORMAT=json PATH="$b/os-packages/usr/bin:$PATH"
if [[ ! -d /etc/overlaybd ]]; then mkdir "$w/etc-upper" "$w/etc-work";mount -t overlay overlay -o "lowerdir=/etc,upperdir=$w/etc-upper,workdir=$w/etc-work" /etc;mkdir /etc/overlaybd;fi
mount --bind "$b/server-bundle/etc/overlaybd" /etc/overlaybd;ip link set lo up;ip addr add 198.18.0.1/32 dev lo;test -z "$(ip route show default)";export AENV_API_KEY=$(python3 -c 'import secrets;print(secrets.token_hex(32))');python3 -c 'import os,pathlib;pathlib.Path(os.environ["XDG_CONFIG_HOME"],"aenv/credentials").write_text("url = \"http://127.0.0.1:18763\"\napi_key = \""+os.environ["AENV_API_KEY"]+"\"\n")'
"$b/os-packages/usr/bin/docker-registry" serve "$w/registry/config.yml" >registry.log 2>&1 & registry=$!; "$b/server-bundle/server" --config "$w/pack.toml" >server.log 2>&1 & srv=$!;trap 'kill -TERM "$srv" "$registry" 2>/dev/null || :;wait || :' EXIT
for i in {1..60}; do curl --noproxy '*' -fsS http://127.0.0.1:18763/health >/dev/null 2>&1 && break;kill -0 "$srv";sleep 1;done;curl -fsS http://127.0.0.1:18763/health >/dev/null;"$b/cli-bundle/aenv" list --output json|jq -e 'length==0' > empty-before;echo "$srv" >server.pid;echo "$registry" >registry.pid;echo ready >health

# Only the explicit gate starts a guest. Health alone is insufficient.
export STOCK_REPLAY_BINARY=/local/full-stock-shadow-kit/runner
sleep 30
python3 /local/full-stock-shadow-kit/pilot.py "$arm"
