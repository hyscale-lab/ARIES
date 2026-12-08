#!/bin/bash
# F1C-scope-serve.sh -- start the fresh F1 service scope on the worker.
#
# Actor: root on the worker, through sudo, for one fresh F1 service scope only
# (PLAN.md, "Root commands", 2026-11-30). The lead approves this text in writing
# before execution. Stock design: smoke.sh serve and tb41-service.sh:31-42.
# No new design.
#
# Usage, from an unprivileged operator shell, by absolute path:
#   F1C-scope-serve.sh --check SCOPE BACKING MANIFEST
#       Refusal tests only, in new namespaces that close at exit. No change.
#   nohup F1C-scope-serve.sh SCOPE BACKING MANIFEST >>"$SPOOL/scope-serve.log" 2>&1 &
#       Start the scope. Serve until the server exits.
#
# SCOPE    /local/zb-study3-stock/f1-<64 lowercase hex>. It must not exist.
#          Its parent must be a directory and not a symlink.
# BACKING  Directory that holds the 23 seed files of MANIFEST. Read only.
#          The canonical path (realpath) must not be under the stock scope
#          home /local/zb-study3-stock/pack-watcher.
# MANIFEST The frozen parent-seed.json, SHA-256 7d725507...17170. Absolute path.
#
# The stock scope agentenv-stock-reopen.service and its four VMs: this script
# opens no file of them, signals none and changes none. It reads the process
# table only: PID, start ticks (field 22 of /proc/PID/stat) and command name of
# each task in the stock cgroup, before any change and after the start.
# A difference stops the F1 scope.
#
# The registry data directory is the stock base directory (stock design,
# smoke.sh:43). In the private mount namespace of this scope it is bound
# read-only. The /etc/overlaybd bind is read-only too. This scope pushes
# nothing. The scope closes when the registry does not start with the
# read-only bind.
#
# Refusals come before any change. Exit 2 is a refusal. Exit 1 is a stop.
#   R1 not root, not in a new network and mount namespace, or a mount is shared
#   R2 scope path is not the stock pattern, exists, its parent is missing or a
#      symlink; backing or manifest missing; the canonical backing is inside
#      the stock scope home
#   R3 a pinned digest differs or a file is missing: server, pack.toml, VMM, kernel
#   R4 seed manifest digest differs, not 23 entries, a file is missing, a hash
#      differs, or the record is not in the manifest
#   R5 port 18762 or 18763 is in use in the new network namespace
#   X1 the seed copy into the private store does not match the manifest (closes)
#   X2 the registry does not start with the read-only data bind (closes)
#   X3 the stock process set changed during the start (closes)
#   X4 a default route exists after the start (closes)
# The EXIT trap exists before the first scope step of all. If the script stops before the server starts, no process
# of the scope remains. The scope directory then stays without server.pid
# (lead decision 8). F1C-scope-teardown.sh refuses such a scope by design:
# nothing runs. Report to the lead.
set -Eeuo pipefail    # -E: the ERR trap also reaches a failure inside a function
ulimit -c 0
umask 077

base=/local/zb-study3-stock
SERVER=$base/server-bundle/server
SERVER_SHA=19b402c82e4ef16c12f2434d579448d933ac943f099c993581226d8b6d8f30ea
PACK_SHA=518a0fbec8569d4adbc840ae83d14d96b3a945f51891f1a07d0015de01506e64
VMM_SHA=cad0cd9291e7364dff7270981b277e0094b2d5ab76dbd17e16bbe9e41def9875
KERNEL_SHA=59397f31cef27fba763b67d614ac9c555ea6ed5065f0fa1b175ad00a300e81a9
SEED_MANIFEST_SHA=7d725507213d97ff469c3c1d8d9a9b7f596ccae98a30ec995ead5011ce177170
SEED=01a22655-3ec1-79b1-bdff-6e8f54771b9b
SCOPE_PATTERN='/local/zb-study3-stock/f1-<64 lowercase hex>'
SCOPE_RE='^/local/zb-study3-stock/f1-[0-9a-f]{64}$'
STOCK_HOME=$base/pack-watcher            # home of the stock scope; never read
STOCK_CGROUP=agentenv-stock-reopen.service

CHECK=0
SCOPE= BACKING= MANIFEST=
server_pid= registry_pid= ublk_pid= registry_data=
STOCK_BEFORE=

refuse() { printf '%s F1C-scope-serve REFUSED %s\n' "$(date -u +%FT%T.%NZ)" "$*" >&2; exit 2; }
log() { printf '%s %s\n' "$(date -u +%FT%T.%NZ)" "$*"; }
sha() { sha256sum -- "$1" | cut -d' ' -f1; }
ticks() { sed 's/.*) //' "/proc/$1/stat" | cut -d' ' -f20; }
record_pid() { printf '%s\n' "$2" >"$SCOPE/$1.pid"; ticks "$2" >"$SCOPE/$1.start"; }

# PID, start ticks and command name of each task in the stock cgroup. /proc only.
stock_record() {
    local d p
    for d in /proc/[0-9]*; do
        p=${d#/proc/}
        grep -qs -- "$STOCK_CGROUP" "$d/cgroup" || continue
        printf '%s %s %s\n' "$p" "$(ticks "$p" 2>/dev/null || echo gone)" "$(cat "$d/comm" 2>/dev/null || echo gone)"
    done | sort -n
}

seed_list() { jq -r '.manifest | to_entries[] | "\(.value)  \(.key)"' "$MANIFEST"; }

# R4. The manifest pin, the shape, and every file hash in the backing.
seed_check() {
    [[ $(sha "$MANIFEST") == "$SEED_MANIFEST_SHA" ]] || refuse 'R4 seed manifest digest differs'
    jq -e --arg t "$SEED" '.template == $t and (.manifest | type == "object" and length == 23)' "$MANIFEST" >/dev/null \
        || refuse 'R4 seed template or entry count differs'
    jq -e --arg r "catalog/records/$SEED.json" '.manifest | has($r)' "$MANIFEST" >/dev/null \
        || refuse 'R4 seed record is not in the manifest'
    if jq -r '.manifest | keys[]' "$MANIFEST" | grep -E '^/|(^|/)\.\.(/|$)'; then
        refuse 'R4 a manifest path is not a relative clean path'
    fi
    seed_list | ( cd "$BACKING" && sha256sum -c --quiet - ) || refuse 'R4 a seed file is missing or its hash differs'
}

# Copy the 23 seed files from the backing into the store. The manifest keys are
# relative to the backing, so the copy runs with the backing as its working
# directory. The copy is verified again. The backing is read only.
seed_copy() {
    local store=$1 key
    mkdir -p "$store"
    ( cd "$BACKING" && jq -r '.manifest | keys[]' "$MANIFEST" | while IFS= read -r key; do
        cp --parents --preserve=mode,timestamps -- "$key" "$store/"
    done ) || { log 'STOP X1 the seed copy failed'; return 1; }
    seed_list | ( cd "$store" && sha256sum -c --quiet - ) || { log 'STOP X1 seed copy does not match the manifest'; return 1; }
    [[ $(find "$store" -type f | wc -l) -eq 23 ]] || { log 'STOP X1 seed copy does not hold 23 files'; return 1; }
    [[ $(ls -A "$store/catalog/records") == "$SEED.json" ]] || { log 'STOP X1 seed copy catalog is not seed-only'; return 1; }
    log "seed: 23 files copied and verified; catalog record $SEED.json from $BACKING"
}

# R1. Root, own network and mount namespace, no shared mount at all.
actor_check() {
    (( EUID == 0 )) || refuse 'R1 not root'
    [[ $(readlink /proc/self/ns/net) != "$(readlink /proc/1/ns/net)" ]] || refuse 'R1 not in a new network namespace'
    [[ $(readlink /proc/self/ns/mnt) != "$(readlink /proc/1/ns/mnt)" ]] || refuse 'R1 not in a new mount namespace'
    # --propagation private is recursive. A shared mount under /local or /etc
    # would pass a root-only test and could propagate the two binds to the host.
    if grep -q 'shared:' /proc/self/mountinfo; then
        refuse 'R1 a mount is shared'
    fi
}

# R2. Full form as root. The backing is reduced to its canonical path first.
scope_check() {
    local home
    [[ -d ${SCOPE%/*} && ! -L ${SCOPE%/*} ]] || refuse 'R2 scope parent directory is missing or is a symlink'
    [[ ! -e $SCOPE && ! -L $SCOPE ]] || refuse 'R2 scope directory exists'
    BACKING=$(realpath -e -- "$BACKING" 2>/dev/null) || refuse 'R2 backing is not a directory'
    [[ -d $BACKING && ! -L $BACKING ]] || refuse 'R2 backing is not a directory'
    home=$(realpath -e -- "$STOCK_HOME" 2>/dev/null || printf '%s' "$STOCK_HOME")
    [[ $BACKING != "$home" && $BACKING != "$home/"* ]] || refuse 'R2 backing is inside the stock scope home'
    [[ -f $MANIFEST && ! -L $MANIFEST ]] || refuse 'R2 manifest is not a regular file'
}

# R3. Pinned components and devices.
pins_check() {
    local spec
    for spec in "$SERVER_SHA  $SERVER" "$PACK_SHA  $base/pack.toml" \
                "$VMM_SHA  $base/server-bundle/deps/firecracker/1.15.1-patch-v2/firecracker" \
                "$KERNEL_SHA  $base/server-bundle/deps/kernel/vmlinux-6.18/vmlinux.bin"; do
        printf '%s\n' "$spec" | sha256sum -c --quiet - || refuse "R3 pinned digest differs or file is missing: ${spec#*  }"
    done
    [[ -x $base/os-packages/usr/bin/docker-registry && -f $base/registry/config.yml ]] \
        || refuse 'R3 registry binary or registry config is missing'
    [[ -d $base/server-bundle/deps && -d $base/server-bundle/ublk && -d $base/server-bundle/etc/overlaybd ]] \
        || refuse 'R3 server bundle directory is missing'
    [[ -c /dev/kvm && -c /dev/ublk-control ]] || refuse 'R3 /dev/kvm or /dev/ublk-control is missing'
    [[ -d /mnt ]] || refuse 'R3 /mnt, the mount point of the short scope bind, is missing'
    registry_data=$(sed -n 's/^ *rootdirectory: *//p' "$base/registry/config.yml")
    [[ -n $registry_data && -d $registry_data ]] || refuse 'R3 the registry data directory of registry/config.yml is missing'
}

# R5. The two provider ports must be free in this network namespace.
ports_check() {
    [[ -z $(ss -H -ltn 'sport = :18762') && -z $(ss -H -ltn 'sport = :18763') ]] \
        || refuse 'R5 port 18762 or 18763 is in use'
}

refusal_tests() {
    actor_check
    scope_check
    pins_check
    seed_check
    ports_check
}

# Read-only bind of a directory in this mount namespace.
bind_readonly() {
    local d=$1
    mount --bind "$d" "$d" && mount -o remount,bind,ro "$d"
}

# The registry must answer /v2/ within 30 s and must stay alive (stock pattern:
# stage-stock.sh:61-67).
wait_registry() {
    local i
    for i in $(seq 30); do
        if curl -fsS http://127.0.0.1:18762/v2/ >/dev/null 2>&1; then return 0; fi
        kill -0 "$registry_pid" 2>/dev/null || return 1
        sleep 1
    done
    return 1
}

start_registry() {
    "$base/os-packages/usr/bin/docker-registry" serve "$base/registry/config.yml" >"$SCOPE/registry.log" 2>&1 &
    registry_pid=$!
    record_pid registry "$registry_pid"
    wait_registry || { log "STOP X2 the registry did not start with the read-only data bind; this scope closes (registry.log: $(tail -n 2 "$SCOPE/registry.log" 2>/dev/null | tr '\n' ' '))"; return 1; }
}

# Stock design: smoke.sh serve, lines 17-77. The scope directory exists already.
start_scope() {
    local store
    cp -R --preserve=mode,timestamps "$base/server-bundle/deps" "$base/server-bundle/ublk" "$SCOPE/home/"
    cp "$base/pack.toml" "$SCOPE/config.toml"
    # Seed store: a private copy of the 23 files under the scope home (stock:
    # tb41-arm.sh:21, store under the scope home).
    store="$SCOPE/home/snapshot-store/repository"
    seed_copy "$store" || exit 1
    bind_readonly "$registry_data" || { log "STOP X2 the read-only bind of $registry_data failed; this scope closes"; exit 1; }

    if [[ ! -d /etc/overlaybd ]]; then
      mkdir "$SCOPE"/{etc-upper,etc-work}
      mount -t overlay overlay -o "lowerdir=/etc,upperdir=$SCOPE/etc-upper,workdir=$SCOPE/etc-work" /etc
      mkdir /etc/overlaybd
    fi
    mount --bind -o ro "$base/server-bundle/etc/overlaybd" /etc/overlaybd
    # A Unix socket path allows 107 bytes. The scope name holds 64 hex
    # characters, so the ublk socket (111 bytes) and the Firecracker API socket
    # (150 bytes) under the scope directory cannot bind. The server sees the
    # scope directory through a short bind in this private mount namespace:
    # the stock layout $work/home and $work/run, with a short $work.
    mount --bind "$SCOPE" /mnt
    export AENV_HOME_PATH="/mnt/home"
    export AENV_RUNTIME_PATH="/mnt/run"
    export API_ADDR=127.0.0.1:18763
    export AENV_API_KEY
    AENV_API_KEY=$(openssl rand -hex 24)
    export AENV_API_KEY
    export TMPDIR="$SCOPE/tmp"
    export XDG_CONFIG_HOME="$SCOPE/xdg"
    export REGCTL_CONFIG="$base/registry/regctl.json"
    export PATH="$base/os-packages/usr/bin:$PATH"
    export RUST_LOG=info,agentenv::sandbox::firecracker::startup_pack=debug,agentenv::sandbox::firecracker::sandbox=debug
    export AENV_LOG_FORMAT=json
    mkdir "$XDG_CONFIG_HOME/aenv"
    printf '%s\n' 'url = "http://127.0.0.1:18763"' "api_key = \"$AENV_API_KEY\"" >"$XDG_CONFIG_HOME/aenv/credentials"
    chmod 600 "$XDG_CONFIG_HOME/aenv/credentials"
    ip link set lo up
    sysctl -qw net.ipv4.ip_forward=1
    start_registry || exit 1
    printf 'start=%s\n' "$(date -u +%FT%T.%NZ)"
    printf 'network=%s mount=%s config=%s\n' "$(readlink /proc/self/ns/net)" "$(readlink /proc/self/ns/mnt)" "$SCOPE/config.toml"
    "$SERVER" --config "$SCOPE/config.toml" >"$SCOPE/server.log" 2>&1 &
    server_pid=$!
    for _ in $(seq 45)
    do
      if curl -fsS http://127.0.0.1:18763/health >"$SCOPE/health.txt" 2>/dev/null; then break; fi
      kill -0 "$server_pid"
      sleep 1
    done
    cat "$SCOPE/health.txt"
    curl -fsS http://127.0.0.1:18763/health >/dev/null
    printf '%s\n' "$server_pid" >"$SCOPE/server.pid"
    ticks "$server_pid" >"$SCOPE/server.start"
    printf 'server.pid=%s api=http://127.0.0.1:18763\n' "$server_pid"
    ublk_pid=$(ps --ppid "$server_pid" -o pid=,comm= | awk '$2 == "uvm-ublk-daemon" {print $1; exit}' || true)
    if [[ -n "$ublk_pid" ]]; then record_pid ublk "$ublk_pid"; else printf 'none\n' >"$SCOPE/ublk.pid"; fi
}

cleanup() {
  local code=$?
  trap - EXIT
  if [[ -n "$server_pid" ]]; then
    kill -TERM "$server_pid" 2>/dev/null || true
    wait "$server_pid" || true
  fi
  kill -TERM "$registry_pid" 2>/dev/null || true
  wait "$registry_pid" || true
  printf 'exit=%s\n' "$code"
  exit "$code"
}

# Freeze record and the two stop conditions after the start. Read only.
freeze_scope() {
    local store="$SCOPE/home/snapshot-store/repository" stock_after routes4 routes6
    stock_after=$(stock_record)
    routes4=$(ip -4 route show default | grep -c . || true)
    routes6=$(ip -6 route show default | grep -c . || true)
    log "freeze: server pid=$server_pid start=$(ticks "$server_pid") exe=$(readlink "/proc/$server_pid/exe") sha256=$(sha "$SERVER")"
    log "freeze: server net=$(readlink "/proc/$server_pid/ns/net") mnt=$(readlink "/proc/$server_pid/ns/mnt") cgroup=$(head -1 "/proc/$server_pid/cgroup")"
    log "freeze: registry pid=$registry_pid start=$(ticks "$registry_pid") sha256=$(sha "$base/os-packages/usr/bin/docker-registry") config-sha256=$(sha "$base/registry/config.yml") data=$registry_data data-mount=$(awk -v d="$registry_data" '$5 == d {o=$6} END{print o}' /proc/self/mountinfo)"
    log "freeze: ublk pid=${ublk_pid:-none} config-sha256=$(sha "$SCOPE/config.toml")"
    log "freeze: vmm sha256=$(sha "$SCOPE/home/deps/firecracker/1.15.1-patch-v2/firecracker") kernel sha256=$(sha "$SCOPE/home/deps/kernel/vmlinux-6.18/vmlinux.bin")"
    log "freeze: credential sha256=$(sha "$XDG_CONFIG_HOME/aenv/credentials") mode=$(stat -c %a "$XDG_CONFIG_HOME/aenv/credentials") owner=$(stat -c %u "$XDG_CONFIG_HOME/aenv/credentials")"
    log "freeze: catalog $(ls -A "$store/catalog/records") sha256=$(sha "$store/catalog/records/$SEED.json") store-files=$(find "$store" -type f | wc -l)"
    log "freeze: default-routes v4=$routes4 v6=$routes6 (no default route is the proof of no external event feed)"
    log "freeze: listeners-begin"
    ss -tlpn | sed 's/^/freeze: /'
    log "freeze: listeners-end"
    log "freeze: stock-after: $(printf '%s\n' "$stock_after" | grep -c .) tasks, $(printf '%s\n' "$stock_after" | grep -c ' firecracker$') firecracker"
    if [[ "$stock_after" != "$STOCK_BEFORE" ]]; then
        log 'STOP X3 the stock process set changed during the start; this scope closes'
        exit 1
    fi
    if (( routes4 || routes6 )); then
        log 'STOP X4 a default route exists; this scope closes'
        exit 1
    fi
    log 'freeze: stock-before == stock-after'
}

main() {
    if [[ ${1:-} == --check ]]; then CHECK=1; shift; fi
    [[ $# -eq 3 ]] || refuse 'usage: [--check] SCOPE BACKING MANIFEST'
    SCOPE=$1 BACKING=$2 MANIFEST=$3
    [[ $0 == /* ]] || refuse 'call this script by its absolute path'
    [[ $SCOPE =~ $SCOPE_RE ]] || refuse "R2 scope path is not $SCOPE_PATTERN"
    [[ ! -e $SCOPE && ! -L $SCOPE ]] || refuse 'R2 scope directory exists'
    [[ $BACKING == /* && $MANIFEST == /* ]] || refuse 'R2 backing and manifest must be absolute paths'
    [[ $BACKING != "$STOCK_HOME" && $BACKING != "$STOCK_HOME/"* ]] || refuse 'R2 backing is inside the stock scope home'
    if (( EUID != 0 )); then
        log "elevate: sudo -n unshare --mount --net --propagation private /bin/bash $0 ${CHECK:+--check }$SCOPE $BACKING $MANIFEST"
        if (( CHECK )); then
            exec sudo -n unshare --mount --net --propagation private /bin/bash "$0" --check "$SCOPE" "$BACKING" "$MANIFEST"
        fi
        exec sudo -n unshare --mount --net --propagation private /bin/bash "$0" "$SCOPE" "$BACKING" "$MANIFEST"
    fi

    # Root. Every refusal test comes before the first change.
    STOCK_BEFORE=$(stock_record)
    refusal_tests
    while IFS= read -r line; do [[ -n $line ]] && log "stock-before: $line"; done <<<"$STOCK_BEFORE"
    log "stock-before: $(printf '%s\n' "$STOCK_BEFORE" | grep -c .) tasks, $(printf '%s\n' "$STOCK_BEFORE" | grep -c ' firecracker$') firecracker"
    if (( CHECK )); then log CHECK-PASS; return 0; fi

    # Change starts here. Stock design: smoke.sh serve, lines 17-77.
    # The EXIT trap exists before the first scope step of all.
    server_pid= registry_pid=
    trap cleanup EXIT
    trap 'exit 130' INT
    trap 'exit 143' TERM
    trap 'log "STOP: a command failed at line $LINENO; the scope closes"' ERR
    mkdir -m 0700 "$SCOPE"
    mkdir "$SCOPE"/{home,run,tmp,xdg}
    record_pid serve "$$"
    printf '%s\n' "$STOCK_BEFORE" >"$SCOPE/stock-before.txt"
    start_scope
    freeze_scope
    log 'serving'
    wait "$server_pid"
}

if [[ ${BASH_SOURCE[0]} == "$0" ]]; then main "$@"; fi
