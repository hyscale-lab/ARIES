#!/bin/bash
# F1C-f1cli.sh -- the one entry point for operator aenv calls into the F1 scope.
#
# Actor: the operator, from an unprivileged shell. The script elevates itself
# with sudo -n (user permission: one fresh F1 service scope, PLAN.md "Root
# commands"). The lead approves this text in writing before execution.
# Stock design: tb41-service.sh:49 (nsenter into the scope namespaces),
# tb41-arm.sh:8 (XDG_CONFIG_HOME of the scope), RUNBOOK section 5 (watchdog).
#
# Usage:
#   F1C-f1cli.sh SCOPE OUT cli ARGV...    ARGV[0] is /local/zb-study3-stock/cli-bundle/aenv
#   F1C-f1cli.sh SCOPE OUT detail ID      GET detail, filtered: no token, no key
#   F1C-f1cli.sh SCOPE OUT code ID        HTTP status of GET detail (404 check)
#   F1C-f1cli.sh SCOPE OUT manifest REPO sha256:DIGEST   registry manifest: status on stdout, body in OUT/manifest.json
#
# OUT is an existing empty directory of the operator, mode 0700. Each call
# writes OUT/stdout, OUT/stderr and OUT/watchdog, then gives them to the caller.
# The script prints no key. Root reads the key from the scope credential file:
# the CLI reads the file itself (cli); curl gets the header through a pipe
# (detail, code). The key is in no argument and in no output.
#
# Refusals before any file is written and before sudo (exit 2):
#   argument count, scope path pattern, OUT missing or not empty, verb unknown,
#   ARGV[0] not the pinned CLI, CLI file missing, CLI digest differs, bad sandbox ID
# Refusals as root, before the call (exit 2):
#   scope has no server record, server PID gone, start ticks differ, executable
#   differs, server command line does not name the scope config, credential file
#   mode or owner differs
# Exit: the exit status of the call chain, or 2 for a refusal.
set -euo pipefail
umask 077

CLI=/local/zb-study3-stock/cli-bundle/aenv
CLI_SHA=66c31fd738773847db0b9a50d3b08704a6e124d32797aee6ce1e79113e771e9d
SERVER=/local/zb-study3-stock/server-bundle/server
SCOPE_RE='^/local/zb-study3-stock/f1-[0-9a-f]{64}$'
ID_RE='^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$'
SCOPE= OUT= ARGS=() CRED= F1C_KEY=

refuse() { printf 'F1C-f1cli REFUSED %s\n' "$*" >&2; exit 2; }
ticks() { sed 's/.*) //' "/proc/$1/stat" | cut -d' ' -f20; }

# Watchdog chain of RUNBOOK section 5, verbatim (lines 110-117). Line 1 binds
# OUT and ARGV from the arguments of the inner bash.
read -r -d '' CHAIN <<'EOF' || true
OUT=$1; shift; ARGV=("$@")
(
    umask 077
    set -C
    timeout --signal=KILL --verbose 960s \
      timeout --foreground --signal=TERM --verbose 900s \
      /bin/bash -c 'exec "$@" 2>&3 3>&-' f1-cli "${ARGV[@]}" \
      </dev/null >"$OUT/stdout" 3>"$OUT/stderr" 2>"$OUT/watchdog"
)
EOF

# GET with the key from a pipe: no key in an argument. The output is filtered.
read -r -d '' CODE_INNER <<'EOF' || true
set -o pipefail
printf 'X-API-Key: %s\n' "$F1C_KEY" | curl -sS -o /dev/null -w '%{http_code}\n' -H @- "$1"
EOF
read -r -d '' DETAIL_INNER <<'EOF' || true
set -o pipefail
printf 'X-API-Key: %s\n' "$F1C_KEY" | curl -fsS -H @- "$1" | jq '{state, template: with_entries(select(.key | test("template"; "i"))), keys: (keys | sort), envd_token_flag: (.envdAccessToken != null), auto: (with_entries(select(.key | test("auto"; "i"))) | map_values(if type == "string" and length > 32 then "<redacted>" else . end))}'
EOF
# Image manifest from the scope registry. No key: the stock registry has no
# authentication (registry/config.yml). The HTTP status goes to stdout, the
# body to OUT/manifest.json. The caller compares the body digest with DIGEST.
read -r -d '' MANIFEST_INNER <<'EOF' || true
set -o pipefail
curl -fsS -H 'Accept: application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json' -o "$F1C_OUT/manifest.json" -w '%{http_code}\n' "$1"
EOF

# Unprivileged part. No write, no sudo, on a refusal.
prechecks() {
    local verb=$3
    [[ $# -ge 4 ]] || refuse 'usage: SCOPE OUT cli ARGV... | SCOPE OUT detail ID | SCOPE OUT code ID'
    [[ $0 == /* ]] || refuse 'call this script by its absolute path'
    [[ $SCOPE =~ $SCOPE_RE ]] || refuse 'scope path is not /local/zb-study3-stock/f1-<64 lowercase hex>'
    [[ $OUT == /* && -d $OUT && ! -L $OUT ]] || refuse 'OUT must be an existing directory'
    [[ -z $(ls -A -- "$OUT") ]] || refuse 'OUT is not empty'
    ARGS=("${@:4}")
    case $verb in
        cli)
            [[ ${#ARGS[@]} -ge 1 ]] || refuse 'cli needs ARGV'
            [[ ${ARGS[0]} == "$CLI" ]] || refuse 'ARGV[0] is not the pinned CLI'
            [[ -f $CLI && -r $CLI ]] || refuse 'pinned CLI is missing'
            [[ $(sha256sum -- "$CLI" | cut -d' ' -f1) == "$CLI_SHA" ]] || refuse 'pinned CLI digest differs'
            ;;
        detail|code)
            [[ ${#ARGS[@]} -eq 1 && ${ARGS[0]} =~ $ID_RE ]] || refuse 'detail and code need one sandbox ID'
            ;;
        manifest)
            [[ ${#ARGS[@]} -eq 2 && ${ARGS[0]} =~ ^[a-z0-9._-]+$ && ${ARGS[1]} =~ ^sha256:[0-9a-f]{64}$ ]] || refuse 'manifest needs a repository name and sha256:<64 hex>'
            ;;
        *) refuse 'verb must be cli, detail, code or manifest' ;;
    esac
}

# Root part. Scope binding before the call. Then the chain in the scope namespaces.
root_part() {
    local SPID verb=$3 url rc=0
    (( EUID == 0 )) || refuse 'not root'
    [[ -r $SCOPE/server.pid && -r $SCOPE/server.start ]] || refuse 'scope has no server record'
    SPID=$(cat "$SCOPE/server.pid")
    [[ $SPID =~ ^[0-9]+$ ]] && [[ -d /proc/$SPID ]] || refuse 'scope server is gone'
    [[ $(ticks "$SPID") == "$(cat "$SCOPE/server.start")" ]] || refuse 'scope server start ticks differ'
    [[ $(readlink "/proc/$SPID/exe") == "$SERVER" ]] || refuse 'scope server executable differs'
    tr '\0' '\n' <"/proc/$SPID/cmdline" | grep -Fx -- "$SCOPE/config.toml" >/dev/null || refuse 'scope server does not run the scope config'
    CRED="$SCOPE/xdg/aenv/credentials"
    [[ $(stat -c %a "$CRED") == 600 && $(stat -c %u "$CRED") == 0 ]] || refuse 'credential file mode or owner differs'
    export XDG_CONFIG_HOME="$SCOPE/xdg"
    case $verb in
        cli) ARGV=("${ARGS[@]}") ;;
        manifest)
            export F1C_OUT=$OUT
            url="http://127.0.0.1:18762/v2/library/${ARGS[0]}/manifests/${ARGS[1]}"
            ARGV=(/bin/bash -c "$MANIFEST_INNER" f1-manifest "$url")
            ;;
        detail|code)
            F1C_KEY=$(python3 -c 'import tomllib,sys; print(tomllib.load(open(sys.argv[1],"rb"))["api_key"])' "$CRED")
            export F1C_KEY
            url="http://127.0.0.1:18763/sandboxes/${ARGS[0]}"
            if [[ $verb == code ]]; then ARGV=(/bin/bash -c "$CODE_INNER" f1-code "$url")
            else ARGV=(/bin/bash -c "$DETAIL_INNER" f1-detail "$url"); fi
            ;;
    esac
    nsenter -t "$SPID" -n -m -- /bin/bash -c "$CHAIN" f1-nsenter "$OUT" "${ARGV[@]}" || rc=$?
    unset F1C_KEY
    if [[ -n ${SUDO_UID:-} && -n ${SUDO_GID:-} ]]; then
        chown "$SUDO_UID:$SUDO_GID" -- "$OUT/stdout" "$OUT/stderr" "$OUT/watchdog" "$OUT/manifest.json" 2>/dev/null || true
    fi
    return "$rc"
}

# The chain without nsenter. The mock calls this with a fake ARGV.
chain_inner() { /bin/bash -c "$CHAIN" f1-chain "$OUT" "${ARGV[@]}"; }

main() {
    [[ $# -ge 4 ]] || refuse 'usage: SCOPE OUT cli ARGV... | SCOPE OUT detail ID | SCOPE OUT code ID'
    SCOPE=$1 OUT=$2
    prechecks "$@"
    if (( EUID != 0 )); then
        exec sudo -n -- "$0" "$SCOPE" "$OUT" "$3" "${ARGS[@]}"
    fi
    root_part "$@"
}

if [[ ${BASH_SOURCE[0]} == "$0" ]]; then main "$@"; fi
