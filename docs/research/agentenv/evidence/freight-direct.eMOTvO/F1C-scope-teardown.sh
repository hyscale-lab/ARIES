#!/bin/bash
# F1C-scope-teardown.sh -- close the F1 service scope after E2.
#
# Actor: root on the worker, through sudo, for the one fresh F1 service scope
# only (PLAN.md, "Root commands", 2026-11-30). The lead approves this text in
# writing before execution. Stock design: tb41-service.sh:35-42 (end_service):
# TERM the server PID after /proc/PID/exe is verified. smoke.sh:46-58: the
# cleanup trap of the serve script closes the registry.
#
# Usage, from an unprivileged operator shell, by absolute path:
#   F1C-scope-teardown.sh --check SCOPE   verify only, no signal
#   F1C-scope-teardown.sh SCOPE           verify, TERM the server PID, wait, compare
#
# The script sends TERM to the verified server PID only. It never sends KILL.
# It waits up to 120 s for the server, the registry, the ublk daemon and the
# serve script to exit. It opens no file of the stock scope
# agentenv-stock-reopen.service and signals none. It compares the stock process
# set (PID, start ticks, command name; /proc only) with the record that the
# launcher made. A difference is a stop.
#
# Refusals, before any signal (exit 2):
#   argument count, scope path pattern, not root after sudo, record files
#   missing, server PID gone, start ticks differ, executable differs, server
#   command line does not name the scope config, server PID is in the stock
#   cgroup or in the stock record
# Stop after the signal (exit 1): a scope process remains after 120 s, or the
#   stock process set differs from the launcher record.
set -euo pipefail
umask 077

SERVER=/local/zb-study3-stock/server-bundle/server
SCOPE_RE='^/local/zb-study3-stock/f1-[0-9a-f]{64}$'
STOCK_CGROUP=agentenv-stock-reopen.service
WAIT=120

CHECK=0 SCOPE= PID= START=

refuse() { printf '%s F1C-scope-teardown REFUSED %s\n' "$(date -u +%FT%T.%NZ)" "$*" >&2; exit 2; }
stop()  { printf '%s F1C-scope-teardown STOP %s\n' "$(date -u +%FT%T.%NZ)" "$*" >&2; exit 1; }
log()   { printf '%s %s\n' "$(date -u +%FT%T.%NZ)" "$*"; }
ticks() { sed 's/.*) //' "/proc/$1/stat" | cut -d' ' -f20; }
alive() { [[ -d /proc/$1 ]] && [[ $(ticks "$1" 2>/dev/null) == "$2" ]]; }

# PID, start ticks and command name of each task in the stock cgroup. /proc only.
stock_record() {
    local d p
    for d in /proc/[0-9]*; do
        p=${d#/proc/}
        grep -qs -- "$STOCK_CGROUP" "$d/cgroup" || continue
        printf '%s %s %s\n' "$p" "$(ticks "$p" 2>/dev/null || echo gone)" "$(cat "$d/comm" 2>/dev/null || echo gone)"
    done | sort -n
}

verify_server() {
    [[ -r $SCOPE/server.pid && -r $SCOPE/server.start ]] || refuse 'scope has no server record'
    PID=$(cat "$SCOPE/server.pid") START=$(cat "$SCOPE/server.start")
    [[ $PID =~ ^[0-9]+$ && $START =~ ^[0-9]+$ ]] || refuse 'server record is not numeric'
    alive "$PID" "$START" || refuse 'server PID is gone or its start ticks differ'
    [[ $(readlink "/proc/$PID/exe") == "$SERVER" ]] || refuse 'server executable differs'
    tr '\0' '\n' <"/proc/$PID/cmdline" | grep -Fx -- "--config" >/dev/null || refuse 'server command line has no --config'
    tr '\0' '\n' <"/proc/$PID/cmdline" | grep -Fx -- "$SCOPE/config.toml" >/dev/null \
        || refuse 'server command line does not name the scope config'
    if grep -qs -- "$STOCK_CGROUP" "/proc/$PID/cgroup"; then refuse 'server PID is in the stock cgroup'; fi
    [[ -r $SCOPE/stock-before.txt ]] || refuse 'scope has no stock record'
    if awk '{print $1}' "$SCOPE/stock-before.txt" | grep -qx -- "$PID"; then refuse 'server PID is in the stock record'; fi
}

verify() {
    (( EUID == 0 )) || refuse 'not root'
    verify_server
}

remaining_scope_pids() {
    local name p s
    for name in server registry ublk serve; do
        [[ -r $SCOPE/$name.pid ]] || continue
        p=$(cat "$SCOPE/$name.pid")
        [[ $p =~ ^[0-9]+$ ]] || continue
        [[ -r $SCOPE/$name.start ]] && s=$(cat "$SCOPE/$name.start") || s=none
        if [[ $s != none ]] && alive "$p" "$s"; then printf '%s:%s ' "$name" "$p"; fi
    done
}

main() {
    local i rest stock_now stock_before
    if [[ ${1:-} == --check ]]; then CHECK=1; shift; fi
    [[ $# -eq 1 ]] || refuse 'usage: [--check] SCOPE'
    SCOPE=$1
    [[ $0 == /* ]] || refuse 'call this script by its absolute path'
    [[ $SCOPE =~ $SCOPE_RE ]] || refuse 'scope path is not /local/zb-study3-stock/f1-<64 lowercase hex>'
    if (( EUID != 0 )); then
        log "elevate: sudo -n -- $0 ${CHECK:+--check }$SCOPE"
        if (( CHECK )); then exec sudo -n -- "$0" --check "$SCOPE"; fi
        exec sudo -n -- "$0" "$SCOPE"
    fi
    verify
    if (( CHECK )); then log "CHECK-PASS would send TERM to server pid $PID"; return 0; fi
    log "term server pid=$PID start=$START exe=$SERVER"
    kill -TERM "$PID"
    for i in $(seq "$WAIT"); do
        rest=$(remaining_scope_pids)
        [[ -z $rest ]] && break
        sleep 1
    done
    rest=$(remaining_scope_pids)
    if [[ -n $rest ]]; then stop "after ${WAIT} s these scope processes remain (name:pid): $rest"; fi
    stock_before=$(cat "$SCOPE/stock-before.txt")
    stock_now=$(stock_record)
    if [[ "$stock_now" != "$stock_before" ]]; then
        printf '%s\n' "$stock_now" >"$SCOPE/stock-at-teardown.txt"
        stop 'the stock process set differs from the launcher record; see stock-at-teardown.txt'
    fi
    log "closed: server, registry, ublk daemon and serve script exited; stock set unchanged ($(printf '%s\n' "$stock_now" | grep -c .) tasks)"
}

if [[ ${BASH_SOURCE[0]} == "$0" ]]; then main "$@"; fi
