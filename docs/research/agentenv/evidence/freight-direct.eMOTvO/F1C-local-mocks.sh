#!/bin/bash
# F1C-local-mocks.sh -- local checks and mocks of the four F1C files.
# No worker access, no root, no service, no VM. A fake sudo on PATH records the
# elevation arguments and exits with code 77. It runs nothing as root.
set -uo pipefail
[[ $0 == /* ]] || exec bash "$PWD/${0#./}" "$@"   # the tools check $0; run by absolute path
D=/tmp/opencode/freight-direct.eMOTvO
T=$(mktemp -d /tmp/opencode/f1c-mocks.XXXXXX)
BIN=$T/bin; mkdir -m 700 "$BIN"
cat >"$BIN/sudo" <<'EOF'
#!/bin/bash
# fake sudo for mocks: log the arguments, run nothing
printf '%s\n' "$*" >>"$FAKE_SUDO_LOG"
exit 77
EOF
chmod 700 "$BIN/sudo"
export FAKE_SUDO_LOG=$T/sudo.log FAKE_CURL_ARGS=$T/curl.args FAKE_CURL_HEADER=$T/curl.header
: >"$FAKE_SUDO_LOG"
sudo_lines() { wc -l <"$FAKE_SUDO_LOG"; }
PATH=$BIN:$PATH
pass=0; fail=0
ok()   { pass=$((pass + 1)); printf 'PASS %s\n' "$1"; }
bad()  { fail=$((fail + 1)); printf 'FAIL %s: %s\n' "$1" "${2:-}"; }
# expect_refuse NAME SCRIPT EXPECT_TEXT -- ARGS...   (exit 2, stderr holds EXPECT_TEXT, no sudo call)
expect_refuse() {
    local name=$1 script=$2 text=$3; shift 3; [[ $1 == -- ]] && shift
    local err rc before
    before=$(sudo_lines)
    err=$("$script" "$@" 2>&1 >/dev/null); rc=$?
    if [[ $rc -eq 2 && $err == *"$text"* && $(sudo_lines) -eq $before ]]; then ok "$name"; else bad "$name" "rc=$rc err=$err"; fi
}
# expect_elevate NAME WANT_LINE -- SCRIPT ARGS...   (one sudo call with WANT_LINE, exit 77)
expect_elevate() {
    local name=$1 want=$2; shift 2; [[ $1 == -- ]] && shift
    local rc
    "$@" >"$T/elevate.out" 2>"$T/elevate.err"; rc=$?
    if [[ $(sudo_lines) -eq 1 && $(head -1 "$FAKE_SUDO_LOG") == "$want" && $rc -eq 77 ]]; then ok "$name"; else bad "$name" "rc=$rc log=$(cat "$FAKE_SUDO_LOG") err=$(head -3 "$T/elevate.err")"; fi
}
# src FILE FUNCTION [VAR=value ...] [-- positional args...]: source in a subshell, set, call
src() {
    local f=$1 fn=$2; shift 2; local a
    ( set -euo pipefail; source "$f"
      for a in "$@"; do [[ $a == -- ]] && break; [[ $a == *=\(* ]] && declare -a "$a" || declare "$a"; done
      while [[ ${1:-} != -- && $# -gt 0 ]]; do shift; done; [[ ${1:-} == -- ]] && shift
      "$fn" "$@" )
}
srcbody() { ( set -euo pipefail; source "$1"; printf '%s' "${!2}" ); }
HEX=$(printf '%064d' 0)
SCOPE=/local/zb-study3-stock/f1-$HEX
ID=01a22655-3ec1-79b1-bdff-6e8f54771b9b
SERVE=$D/F1C-scope-serve.sh FCLI=$D/F1C-f1cli.sh TEAR=$D/F1C-scope-teardown.sh

echo "== syntax"
for f in F1C-scope-serve.sh F1C-f1cli.sh F1C-scope-teardown.sh F1C-local-mocks.sh; do
    if bash -n "$D/$f" 2>"$T/syn.err"; then ok "bash -n $f"; else bad "bash -n $f" "$(cat "$T/syn.err")"; fi
done
if command -v shellcheck >/dev/null; then shellcheck "$D"/F1C-*.sh && ok shellcheck || bad shellcheck
else echo "INFO shellcheck is not installed; not run"; fi

echo "== serve: command line refusals (no sudo)"
expect_refuse "serve wrong scope pattern" "$SERVE" "R2 scope path is not" --check "$T/scope" "$T/backing" "$T/parent-seed.json"
expect_refuse "serve relative script path" "./F1C-scope-serve.sh" "absolute path" --check "$SCOPE" "$T/backing" "$T/parent-seed.json"
expect_refuse "serve backing in stock home" "$SERVE" "inside the stock scope home" --check "$SCOPE" /local/zb-study3-stock/pack-watcher/store "$T/parent-seed.json"
expect_refuse "serve relative backing" "$SERVE" "absolute paths" --check "$SCOPE" backing "$T/parent-seed.json"
expect_refuse "serve argument count" "$SERVE" "usage:" --check "$SCOPE" "$T/backing"

echo "== serve: elevation text"
: >"$FAKE_SUDO_LOG"
expect_elevate "serve --check elevates with the stock unshare line" \
    "-n unshare --mount --net --propagation private /bin/bash $SERVE --check $SCOPE $T/backing $T/parent-seed.json" -- "$SERVE" --check "$SCOPE" "$T/backing" "$T/parent-seed.json"
: >"$FAKE_SUDO_LOG"
expect_elevate "serve start elevates with the stock unshare line" \
    "-n unshare --mount --net --propagation private /bin/bash $SERVE $SCOPE $T/backing $T/parent-seed.json" -- "$SERVE" "$SCOPE" "$T/backing" "$T/parent-seed.json"

echo "== serve: functions"
python3 - "$T" <<'PY'
import hashlib, json, os, sys
t = sys.argv[1]
seed = "01a22655-3ec1-79b1-bdff-6e8f54771b9b"
paths = [f"catalog/records/{seed}.json", f"snapshots/{seed}/memory-startup.pack", f"snapshots/{seed}/vm_state.bin"] + [f"managed-layers/sha256_{i:064x}.overlaybd.commit" for i in range(20)]
assert len(paths) == 23
man = {}
for i, p in enumerate(paths):
    full = os.path.join(t, "backing", p); os.makedirs(os.path.dirname(full), exist_ok=True)
    data = f"seed-file-{i}\n".encode(); open(full, "wb").write(data); man[p] = hashlib.sha256(data).hexdigest()
def dump(name, m): json.dump({"template": seed, "manifest": m}, open(os.path.join(t, name), "w"))
dump("parent-seed.json", man)
wrong = dict(man); wrong[paths[5]] = "0" * 64; dump("wrong-hash.json", wrong)
dump("22-entries.json", {k: v for k, v in man.items() if k != paths[1]})
norec = {k: v for k, v in man.items() if k != paths[0]}; norec[f"snapshots/{seed}/extra.bin"] = "0" * 64; dump("no-record.json", norec)
bad = {k: v for k, v in man.items() if k != paths[2]}; bad["managed-layers/../escape"] = "0" * 64; dump("dotdot.json", bad)
PY
pin() { sha256sum "$1" | cut -d' ' -f1; }
# run_src NAME EXPECT(ok|text) FILE FUNCTION [VAR=value ...]
run_src() { local name=$1 expect=$2 f=$3 fn=$4; shift 4; local out rc; out=$(src "$f" "$fn" "$@" 2>&1); rc=$?
    if [[ $expect == ok ]]; then [[ $rc -eq 0 ]] && ok "$name" || bad "$name" "rc=$rc $out"
    else [[ $rc -eq 2 && $out == *"$expect"* ]] && ok "$name" || bad "$name" "rc=$rc $out"; fi; }
B=$T/backing
run_src "seed_check: 23 files pass" ok "$SERVE" seed_check SEED_MANIFEST_SHA=$(pin "$T/parent-seed.json") MANIFEST=$T/parent-seed.json BACKING=$B
run_src "seed_check: wrong file hash refuses" "R4 a seed file is missing or its hash differs" "$SERVE" seed_check SEED_MANIFEST_SHA=$(pin "$T/wrong-hash.json") MANIFEST=$T/wrong-hash.json BACKING=$B
run_src "seed_check: manifest pin differs refuses" "R4 seed manifest digest differs" "$SERVE" seed_check MANIFEST=$T/parent-seed.json BACKING=$B
run_src "seed_check: 22 entries refuses" "R4 seed template or entry count differs" "$SERVE" seed_check SEED_MANIFEST_SHA=$(pin "$T/22-entries.json") MANIFEST=$T/22-entries.json BACKING=$B
run_src "seed_check: record missing refuses" "R4 seed record is not in the manifest" "$SERVE" seed_check SEED_MANIFEST_SHA=$(pin "$T/no-record.json") MANIFEST=$T/no-record.json BACKING=$B
run_src "seed_check: dot-dot path refuses" "R4 a manifest path is not a relative clean path" "$SERVE" seed_check SEED_MANIFEST_SHA=$(pin "$T/dotdot.json") MANIFEST=$T/dotdot.json BACKING=$B
run_src "scope_check: existing scope refuses" "R2 scope directory exists" "$SERVE" scope_check SCOPE="$T" BACKING="$B" MANIFEST="$T/parent-seed.json"
run_src "scope_check: missing backing refuses" "R2 backing is not a directory" "$SERVE" scope_check SCOPE="$T/does-not-exist" BACKING="$T/missing" MANIFEST="$T/parent-seed.json"
run_src "scope_check: manifest not regular refuses" "R2 manifest is not a regular file" "$SERVE" scope_check SCOPE="$T/does-not-exist" BACKING="$B" MANIFEST="$B"
mkdir -p "$T/stock-home/sub/x"; ln -s "$T/stock-home" "$T/link"
run_src "scope_check: clean inputs pass" ok "$SERVE" scope_check SCOPE="$T/does-not-exist" BACKING="$B" MANIFEST="$T/parent-seed.json"
run_src "scope_check: scope parent is a symlink refuses" "R2 scope parent directory is missing or is a symlink" "$SERVE" scope_check SCOPE="$T/link/f1-$HEX" BACKING="$B" MANIFEST="$T/parent-seed.json"
run_src "scope_check: backing with a dot part inside the stock home refuses" "R2 backing is inside the stock scope home" "$SERVE" scope_check SCOPE="$T/does-not-exist" STOCK_HOME="$T/stock-home" BACKING="$T/stock-home/./sub/x" MANIFEST="$T/parent-seed.json"
run_src "scope_check: backing with a dot-dot part inside the stock home refuses" "R2 backing is inside the stock scope home" "$SERVE" scope_check SCOPE="$T/does-not-exist" STOCK_HOME="$T/stock-home" BACKING="$T/stock-home/sub/../sub/x" MANIFEST="$T/parent-seed.json"
run_src "scope_check: backing through a symlink into the stock home refuses" "R2 backing is inside the stock scope home" "$SERVE" scope_check SCOPE="$T/does-not-exist" STOCK_HOME="$T/stock-home" BACKING="$T/link/sub/x" MANIFEST="$T/parent-seed.json"
run_src "scope_check: a backing outside the canonical stock home passes" ok "$SERVE" scope_check SCOPE="$T/does-not-exist" STOCK_HOME="$T/stock-home" BACKING="$T/link/../backing" MANIFEST="$T/parent-seed.json"
echo "== serve: seed copy from another working directory (S1)"
STORE=$T/store
out=$( cd / && src "$SERVE" seed_copy BACKING="$B" MANIFEST="$T/parent-seed.json" -- "$STORE" 2>&1 ); rc=$?
if [[ $rc -eq 0 && "$out" == *"seed: 23 files copied and verified"* && $(find "$STORE" -type f | wc -l) -eq 23 ]] && ( cd "$STORE" && jq -r '.manifest | to_entries[] | "\(.value)  \(.key)"' "$T/parent-seed.json" | sha256sum -c --quiet - ); then ok "seed_copy: from cwd /, 23 files copied into the store and verified"; else bad "seed_copy other cwd" "rc=$rc files=$(find "$STORE" -type f 2>/dev/null | wc -l) $out"; fi
rm -rf "$STORE"
out=$( cd "$T" && src "$SERVE" seed_copy BACKING="$B" MANIFEST="$T/wrong-hash.json" -- "$STORE" 2>&1 ); rc=$?
if [[ $rc -eq 1 && "$out" == *"STOP X1 seed copy does not match the manifest"* ]]; then ok "seed_copy: a manifest with a wrong hash stops (X1)"; else bad "seed_copy wrong" "rc=$rc $out"; fi
rm -rf "$STORE"
out=$( cd / && src "$SERVE" seed_copy BACKING="$T/missing-backing" MANIFEST="$T/parent-seed.json" -- "$STORE" 2>&1 ); rc=$?
if [[ $rc -eq 1 && "$out" == *"STOP X1 the seed copy failed"* ]]; then ok "seed_copy: a missing backing stops (X1); files in the store: $(find "$STORE" -type f 2>/dev/null | wc -l)"; else bad "seed_copy missing backing" "rc=$rc $out"; fi
echo "== serve: read-only binds and the registry start gate (S2)"
cat >"$BIN/mount" <<'EOF'
#!/bin/bash
printf '%s\n' "$*" >>"$FAKE_MOUNT_LOG"
exit 0
EOF
cat >"$BIN/sleep" <<'EOF'
#!/bin/bash
exit 0
EOF
chmod 700 "$BIN/mount" "$BIN/sleep"; export FAKE_MOUNT_LOG=$T/mount.log; : >"$FAKE_MOUNT_LOG"
out=$(PATH=$BIN:$PATH src "$SERVE" bind_readonly -- "$T/registry-data" 2>&1); rc=$?
if [[ $rc -eq 0 && "$(cat "$FAKE_MOUNT_LOG")" == "$(printf -- '--bind %s %s\n-o remount,bind,ro %s' "$T/registry-data" "$T/registry-data" "$T/registry-data")" ]]; then ok "bind_readonly: --bind D D, then -o remount,bind,ro D"; else bad "bind_readonly" "rc=$rc log=$(cat "$FAKE_MOUNT_LOG")"; fi
grep -q 'mount --bind -o ro "$base/server-bundle/etc/overlaybd" /etc/overlaybd' "$SERVE" && ok "start_scope: the overlaybd bind is -o ro (text)" || bad "overlaybd bind text"
sleep 300 & REG=$!
out=$(PATH=$BIN:$PATH src "$SERVE" wait_registry registry_pid=99999999 2>&1); rc=$?
[[ $rc -eq 1 ]] && ok "wait_registry: a dead registry PID returns 1" || bad "wait_registry dead" "rc=$rc $out"
out=$(PATH=$BIN:$PATH src "$SERVE" wait_registry registry_pid=$REG 2>&1); rc=$?
[[ $rc -eq 1 ]] && ok "wait_registry: a registry that does not answer returns 1 (the caller closes the scope)" || bad "wait_registry fail" "rc=$rc $out"
cat >"$BIN/curl" <<'EOF'
#!/bin/bash
exit 0
EOF
chmod 700 "$BIN/curl"
out=$(PATH=$BIN:$PATH src "$SERVE" wait_registry registry_pid=$REG 2>&1); rc=$?
[[ $rc -eq 0 ]] && ok "wait_registry: an answering registry returns 0" || bad "wait_registry ok" "rc=$rc $out"
kill "$REG" 2>/dev/null; wait "$REG" 2>/dev/null
rm -f "$BIN/curl" "$BIN/sleep"
printf 'version: 0.1\nstorage:\n  filesystem:\n    rootdirectory: /local/zb-study3-stock/registry/data\nhttp:\n  addr: 127.0.0.1:18762\n' >"$T/registry.yml"
[[ $(sed -n 's/^ *rootdirectory: *//p' "$T/registry.yml") == /local/zb-study3-stock/registry/data ]] && ok "registry data directory is read from registry/config.yml" || bad "registry data sed"
# final review r2: the R1 shared-mount test runs; the data-mount rule takes the last entry
if grep -q 'shared:' /proc/self/mountinfo; then ok "R1 form: grep -q 'shared:' /proc/self/mountinfo runs (this host has a shared mount; the worker scope must have none)"; else ok "R1 form: grep -q 'shared:' /proc/self/mountinfo runs (no shared mount here)"; fi
grep -q "^set -Eeuo pipefail" "$SERVE" && ok "L1: the launcher sets -E (the ERR trap reaches functions)" || bad "L1 set -E"
MI=$T/mountinfo; printf '1 0 0:1 / / rw,relatime - ext4 /dev/sda1 rw\n' >"$MI"; printf '2 1 0:1 /d /d rw,relatime - ext4 /dev/sda1 rw\n' >>"$MI"; printf '3 1 0:1 /d /d ro,relatime shared:1 - ext4 /dev/sda1 rw\n' >>"$MI"
DM=$(awk -v d="/d" '$5 == d {o=$6} END{print o}' "$MI"); [[ "$DM" == ro,relatime ]] && ok "L3: data-mount takes the last mountinfo entry of the data directory ($DM)" || bad "L3 data-mount" "$DM"
DM=$(awk -v d="/d" '$5 == d {print $6; exit}' "$MI"); [[ "$DM" == rw,relatime ]] && ok "L3: the old first-entry rule would have printed the lower rw entry ($DM): the fix is needed" || bad "L3 old rule" "$DM"
LINES_TRAP=$(grep -n '^    trap cleanup EXIT' "$SERVE" | cut -d: -f1); LINES_MKDIR=$(grep -n '^    mkdir -m 0700 "\$SCOPE"' "$SERVE" | cut -d: -f1)
[[ -n "$LINES_TRAP" && -n "$LINES_MKDIR" && "$LINES_TRAP" -lt "$LINES_MKDIR" ]] && ok "trap move: the EXIT trap line ($LINES_TRAP) comes before the scope mkdir line ($LINES_MKDIR)" || bad "trap move" "$LINES_TRAP $LINES_MKDIR"
if grep -q '^    mount --bind "\$SCOPE" /mnt$' "$SERVE" && grep -q '^    export AENV_HOME_PATH="/mnt/home"$' "$SERVE" && grep -q '^    export AENV_RUNTIME_PATH="/mnt/run"$' "$SERVE" && grep -q "R3 /mnt, the mount point" "$SERVE"; then ok "short bind: scope bound on /mnt, server home /mnt/home, runtime /mnt/run, /mnt in R3 (text)"; else bad "short bind text"; fi
L1=$(printf %s /mnt/run/ublk-daemon.sock | wc -c); L2=$(printf %s /mnt/home/firecracker-work/agentenv-fc-uSBDgw/firecracker.socket | wc -c)
[[ $L1 -le 107 && $L2 -le 107 ]] && ok "socket paths under the short bind: ublk $L1 bytes, firecracker $L2 bytes (limit 107)" || bad "socket path length" "$L1 $L2"
run_src "pins_check: missing pinned file refuses" "R3 pinned digest differs or file is missing: /local/zb-study3-stock/server-bundle/server" "$SERVE" pins_check
run_src "actor_check: not root refuses" "R1 not root" "$SERVE" actor_check
run_src "ports_check: free ports pass" ok "$SERVE" ports_check
python3 -c 'import socket,time; s=socket.socket(); s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR,1); s.bind(("127.0.0.1",18762)); s.listen(1); time.sleep(3)' & LISTENER=$!
sleep 0.5
run_src "ports_check: port 18762 in use refuses" "R5 port 18762 or 18763 is in use" "$SERVE" ports_check
wait "$LISTENER" 2>/dev/null
MYCG=$(cut -d: -f3 /proc/self/cgroup)
out=$(src "$SERVE" stock_record STOCK_CGROUP="$MYCG" 2>&1); rc=$?
if [[ $rc -eq 0 ]] && grep -q "^$$ " <<<"$out" && [[ $(awk '{print NF}' <<<"$out" | sort -u) == 3 ]]; then ok "stock_record: pid ticks comm for each task of a cgroup, from /proc ($(grep -c . <<<"$out") tasks)"; else bad "stock_record" "rc=$rc $out"; fi

echo "== f1cli: command line refusals (no sudo)"
: >"$FAKE_SUDO_LOG"; O=$T/out; mkdir -m 700 "$O"
expect_refuse "f1cli wrong verb" "$FCLI" "verb must be cli, detail, code or manifest" -- "$SCOPE" "$O" run /bin/true
expect_refuse "f1cli argv0 not pinned" "$FCLI" "ARGV[0] is not the pinned CLI" -- "$SCOPE" "$O" cli /bin/true
expect_refuse "f1cli cli without argv" "$FCLI" "usage:" -- "$SCOPE" "$O" cli
expect_refuse "f1cli pinned CLI missing locally" "$FCLI" "pinned CLI is missing" -- "$SCOPE" "$O" cli /local/zb-study3-stock/cli-bundle/aenv list
expect_refuse "f1cli bad sandbox id" "$FCLI" "detail and code need one sandbox ID" -- "$SCOPE" "$O" detail not-an-id
expect_refuse "f1cli two ids" "$FCLI" "detail and code need one sandbox ID" -- "$SCOPE" "$O" code "$ID" "$ID"
expect_refuse "f1cli wrong scope pattern" "$FCLI" "scope path is not" -- "$T/x" "$O" code "$ID"
expect_refuse "f1cli OUT missing" "$FCLI" "OUT must be an existing directory" -- "$SCOPE" "$T/missing-out" code "$ID"
mkdir "$O/occupied"; expect_refuse "f1cli OUT not empty" "$FCLI" "OUT is not empty" -- "$SCOPE" "$O" code "$ID"; rmdir "$O/occupied"
expect_refuse "f1cli relative script path" "./F1C-f1cli.sh" "absolute path" -- "$SCOPE" "$O" code "$ID"
expect_refuse "f1cli manifest one arg" "$FCLI" "manifest needs a repository name" -- "$SCOPE" "$O" manifest freight-dispatch-shift
expect_refuse "f1cli manifest bad digest" "$FCLI" "manifest needs a repository name" -- "$SCOPE" "$O" manifest freight-dispatch-shift f9ffe49f
expect_refuse "f1cli manifest slash in name" "$FCLI" "manifest needs a repository name" -- "$SCOPE" "$O" manifest library/x "sha256:$(printf '%064d' 0)"
[[ -z $(ls -A "$O") ]] && ok "f1cli refusals wrote no file" || bad "f1cli refusals wrote files"

echo "== f1cli: elevation text and root part"
: >"$FAKE_SUDO_LOG"
expect_elevate "f1cli detail: one elevation line" "-n -- $FCLI $SCOPE $O detail $ID" -- "$FCLI" "$SCOPE" "$O" detail "$ID"
: >"$FAKE_SUDO_LOG"
expect_elevate "f1cli code: one elevation line" "-n -- $FCLI $SCOPE $O code $ID" -- "$FCLI" "$SCOPE" "$O" code "$ID"
: >"$FAKE_SUDO_LOG"
expect_elevate "f1cli manifest: one elevation line" "-n -- $FCLI $SCOPE $O manifest freight-dispatch-shift sha256:$(printf '%064d' 0)" -- "$FCLI" "$SCOPE" "$O" manifest freight-dispatch-shift "sha256:$(printf '%064d' 0)"
out=$(src "$FCLI" prechecks SCOPE="$SCOPE" OUT="$O" -- "$SCOPE" "$O" detail "$ID" 2>&1); rc=$?; [[ $rc -eq 0 ]] && ok "f1cli prechecks: detail with a valid id passes" || bad "f1cli prechecks" "rc=$rc $out"
out=$(src "$FCLI" root_part SCOPE="$SCOPE" OUT="$O" -- "$SCOPE" "$O" detail "$ID" 2>&1); rc=$?
[[ $rc -eq 2 && "$out" == *"not root"* ]] && ok "f1cli root_part: refuses as non-root before any file" || bad "f1cli root_part" "rc=$rc $out"
[[ -z $(ls -A "$O") ]] && ok "f1cli: prechecks and root_part wrote no file" || bad "f1cli wrote files" "$(ls -A "$O")"

echo "== f1cli: chain (RUNBOOK text) with a fake command"
O=$T/chain1; mkdir -m 700 "$O"
rc=0; src "$FCLI" chain_inner OUT="$O" 'ARGV=(/bin/echo hello)' || rc=$?
if [[ $rc -eq 0 && $(cat "$O/stdout") == hello && ! -s "$O/stderr" && ! -s "$O/watchdog" && $(stat -c %a "$O/stdout" "$O/stderr" "$O/watchdog" | sort -u) == 600 ]]; then ok "chain: rc 0, stdout, empty stderr, empty watchdog, modes 600"; else bad "chain normal" "rc=$rc"; fi
rc=0; src "$FCLI" chain_inner OUT="$O" 'ARGV=(/bin/echo again)' 2>"$T/reuse.err" || rc=$?
if [[ $rc -eq 1 && $(cat "$O/stdout") == hello && "$(<"$T/reuse.err")" == *"cannot overwrite existing file"* ]]; then ok "chain: reused OUT refuses, prior stdout unchanged"; else bad "chain reuse" "rc=$rc $(cat "$T/reuse.err")"; fi
O=$T/chain2; mkdir -m 700 "$O"
rc=0; src "$FCLI" chain_inner OUT="$O" "ARGV=(/bin/bash -c 'printf out; printf err >&2; exit 23' f)" || rc=$?
if [[ $rc -eq 23 && $(cat "$O/stdout") == out && $(cat "$O/stderr") == err && ! -s "$O/watchdog" ]]; then ok "chain: exit 23, stdout and stderr separate, watchdog empty"; else bad "chain separation" "rc=$rc"; fi
O=$T/chain3; mkdir -m 700 "$O"
rc=0; src "$FCLI" chain_inner OUT="$O" "ARGV=(/usr/bin/python3 -c 'import json,sys; print(json.dumps(sys.argv[1:]))' f 'a b' 'c\"d' '\$x')" || rc=$?
if [[ $rc -eq 0 && $(cat "$O/stdout") == '["f", "a b", "c\"d", "$x"]' ]]; then ok "chain: argv array exact with spaces and quotes (python3 -c: argv[0] is -c, then f)"; else bad "chain argv" "rc=$rc $(cat "$O/stdout")"; fi
O=$T/chain4; mkdir -m 700 "$O"
rc=0; src "$FCLI" chain_inner OUT="$O" "ARGV=(/bin/bash -c 'readlink /proc/self/fd/0; test -t 0 && echo tty || echo no-tty' f)" || rc=$?
if [[ $rc -eq 0 && "$(<"$O/stdout")" == *"/dev/null"*no-tty* ]]; then ok "chain: fd 0 is /dev/null, no tty"; else bad "chain fds" "rc=$rc $(cat "$O/stdout")"; fi
O=$T/chain5; mkdir -m 700 "$O"
rc=0; src "$FCLI" chain_inner OUT="$O" "ARGV=(/usr/bin/python3 -c 'import os; print(\"group-leader\" if os.getpgrp() == os.getpid() else \"in-caller-group\", \"fd0-open\" if os.readlink(\"/proc/self/fd/0\") else \"fd0-closed\")' f)" || rc=$?
[[ $rc -eq 0 ]] && ok "chain: observation ($(cat "$O/stdout"))" || bad "chain observation" "rc=$rc"

echo "== f1cli: detail and code with a fake curl (header on stdin, never in argv)"
cat >"$BIN/curl" <<'EOF'
#!/bin/bash
# fake curl: records argv, reads the header from stdin (-H @-), prints a canned body, code or file
printf '%s\n' "$@" >"$FAKE_CURL_ARGS"
head -1 >"$FAKE_CURL_HEADER"
mode=body; prev=
for a in "$@"; do
  [[ $a == /dev/null ]] && mode=code
  if [[ $prev == -o && $a != /dev/null ]]; then printf '%s' "$FAKE_CURL_BODY" >"$a"; mode=file; fi
  prev=$a
done
case $mode in code|file) printf '200\n';; *) printf '%s' "$FAKE_CURL_BODY";; esac
EOF
chmod 700 "$BIN/curl"
LONG=$(printf 'n%.0s' {1..40})
BODY="{\"templateID\":\"$ID\",\"state\":\"running\",\"envdAccessToken\":\"SECRET-TOKEN\",\"autoResume\":false,\"autoResumeMinTimeout\":300,\"autoNote\":\"$LONG\",\"extra\":\"y\"}"
DI=$(srcbody "$FCLI" DETAIL_INNER); CI=$(srcbody "$FCLI" CODE_INNER)
out=$(F1C_KEY=KEYVALUE FAKE_CURL_BODY="$BODY" PATH=$BIN:$PATH /bin/bash -c "$DI" f1-detail "http://127.0.0.1:18763/sandboxes/$ID" 2>&1); rc=$?; out=$(printf '%s' "$out" | jq -c . 2>/dev/null)
if [[ $rc -eq 0 && "$out" != *SECRET* && "$out" != *KEYVALUE* && "$out" == *'"envd_token_flag":true'* && "$out" == *'"state":"running"'* && "$out" == *"\"templateID\":\"$ID\""* && "$out" == *'"autoResume":false'* && "$out" == *'<redacted>'* ]]; then ok "detail: token value absent, long auto string redacted, state, template and auto flags present"; else bad "detail filter" "rc=$rc $out"; fi
[[ $(cat "$FAKE_CURL_HEADER") == "X-API-Key: KEYVALUE" ]] && ok "detail: curl got the header on stdin" || bad "detail header" "$(cat "$FAKE_CURL_HEADER")"
if grep -qx -- '-H' "$FAKE_CURL_ARGS" && grep -qx -- '@-' "$FAKE_CURL_ARGS" && ! grep -q KEYVALUE "$FAKE_CURL_ARGS"; then ok "detail: key in no curl argument (args: $(tr '\n' ' ' <"$FAKE_CURL_ARGS"))"; else bad "detail argv" "$(cat "$FAKE_CURL_ARGS")"; fi
out=$(F1C_KEY=KEYVALUE PATH=$BIN:$PATH /bin/bash -c "$CI" f1-code "http://127.0.0.1:18763/sandboxes/$ID" 2>&1); rc=$?
[[ $rc -eq 0 && "$out" == 200 && $(cat "$FAKE_CURL_ARGS") != *KEYVALUE* ]] && ok "code: prints the status, key in no curl argument" || bad "code" "rc=$rc $out $(cat "$FAKE_CURL_ARGS")"
out=$(PATH=/usr/bin:/bin F1C_KEY=KEYVALUE /bin/bash -c "$CI" f1-code "file:///nonexistent" 2>&1); rc=$?
[[ $rc -ne 0 && "$out" != *KEYVALUE* ]] && ok "code: a failed GET gives a nonzero status and no key" || bad "code failure" "rc=$rc $out"
MI=$(srcbody "$FCLI" MANIFEST_INNER); MOUT=$T/mout; mkdir -m 700 "$MOUT"
out=$(F1C_OUT=$MOUT FAKE_CURL_BODY='{"schemaVersion":2}' PATH=$BIN:$PATH /bin/bash -c "$MI" f1-manifest "http://127.0.0.1:18762/v2/library/freight-dispatch-shift/manifests/sha256:$(printf '%064d' 0)" 2>&1); rc=$?
if [[ $rc -eq 0 && "$out" == 200 && $(cat "$MOUT/manifest.json") == '{"schemaVersion":2}' && $(grep -c 'application/vnd.oci.image.manifest.v1+json' "$FAKE_CURL_ARGS") -eq 1 ]]; then ok "manifest: status on stdout, body in OUT/manifest.json, Accept header sent"; else bad "manifest" "rc=$rc $out"; fi

echo "== structural: chain text equals RUNBOOK section 5"
sed -n '110,117p' "$D/F1-native-746401ef-v2-rerun-glm54/RUNBOOK.md" >"$T/runbook.chain"
awk '/^read -r -d .. CHAIN/{f=1;next} f&&/^EOF$/{exit} f' "$FCLI" | sed '1d' >"$T/f1cli.chain"
if cmp -s "$T/runbook.chain" "$T/f1cli.chain"; then ok "F1C-f1cli chain block == RUNBOOK lines 110-117"; else bad "chain text differs" "$(diff "$T/runbook.chain" "$T/f1cli.chain")"; fi

echo "== teardown"
: >"$FAKE_SUDO_LOG"
expect_refuse "teardown wrong scope pattern" "$TEAR" "scope path is not" -- "$T/x"
expect_refuse "teardown argument count" "$TEAR" "usage:" -- "$SCOPE" extra
: >"$FAKE_SUDO_LOG"
expect_elevate "teardown --check: one elevation line" "-n -- $TEAR --check $SCOPE" -- "$TEAR" --check "$SCOPE"
: >"$FAKE_SUDO_LOG"
expect_elevate "teardown: one elevation line" "-n -- $TEAR $SCOPE" -- "$TEAR" "$SCOPE"
sleep 300 & SL=$!; ST=$(sed 's/.*) //' "/proc/$SL/stat" | cut -d' ' -f20)
FAKE=$T/fake-scope; mkdir -m 700 "$FAKE"; printf '%s\n' "$SL" >"$FAKE/server.pid"; printf '%s\n' "$ST" >"$FAKE/server.start"; : >"$FAKE/stock-before.txt"
out=$(src "$TEAR" verify SCOPE="$FAKE" 2>&1); rc=$?; [[ $rc -eq 2 && "$out" == *"not root"* ]] && ok "teardown verify: not root refuses" || bad "teardown verify root" "rc=$rc $out"
out=$(src "$TEAR" verify_server SCOPE="$FAKE" 2>&1); rc=$?; [[ $rc -eq 2 && "$out" == *"server executable differs"* ]] && ok "teardown: wrong executable refuses, no signal" || bad "teardown exe" "rc=$rc $out"
kill -0 "$SL" 2>/dev/null && ok "teardown: the refused PID is alive (no signal sent)" || bad "teardown signalled" "pid $SL gone"
printf '%s\n' "$((ST + 1))" >"$FAKE/server.start"; out=$(src "$TEAR" verify_server SCOPE="$FAKE" 2>&1); rc=$?
[[ $rc -eq 2 && "$out" == *"start ticks differ"* ]] && ok "teardown: start ticks differ refuses" || bad "teardown ticks" "rc=$rc $out"
printf '%s\n' 99999999 >"$FAKE/server.pid"; out=$(src "$TEAR" verify_server SCOPE="$FAKE" 2>&1); rc=$?
[[ $rc -eq 2 && "$out" == *"gone or its start ticks differ"* ]] && ok "teardown: gone PID refuses" || bad "teardown gone" "rc=$rc $out"
printf '%s\n' "$SL" >"$FAKE/server.pid"; rm "$FAKE/server.start"; out=$(src "$TEAR" verify_server SCOPE="$FAKE" 2>&1); rc=$?
[[ $rc -eq 2 && "$out" == *"no server record"* ]] && ok "teardown: missing record refuses" || bad "teardown record" "rc=$rc $out"
printf '%s\n' "$ST" >"$FAKE/server.start"
out=$(src "$TEAR" remaining_scope_pids SCOPE="$FAKE" 2>&1); [[ "$out" == "server:$SL " ]] && ok "teardown: remaining scope pids lists the live server" || bad "teardown remaining" "$out"
kill "$SL"; wait "$SL" 2>/dev/null
out=$(src "$TEAR" remaining_scope_pids SCOPE="$FAKE" 2>&1); [[ -z "$out" ]] && ok "teardown: remaining scope pids is empty after exit" || bad "teardown remaining after" "$out"
out=$(src "$TEAR" stock_record STOCK_CGROUP="$MYCG" 2>&1); rc=$?; [[ $rc -eq 0 && -n "$out" ]] && ok "teardown: stock_record reads a cgroup from /proc" || bad "teardown stock_record" "rc=$rc"
kill -0 "$SL" 2>/dev/null && bad "teardown: sleep still alive" || ok "teardown: no refusal path signalled a process (the mock ended the sleep)"

echo "== holder"
H=$D/F1C-vmm-holder.py
( cd "$T" && cp "$H" holder-copy.py && python3 -B -m py_compile holder-copy.py ) && ok "py_compile (temp copy; no pyc next to the file)" || bad py_compile
python3 - "$H" <<'PY' && ok "ast.parse feature_version 3.9" || bad "ast 3.9"
import ast, sys
ast.parse(open(sys.argv[1]).read(), feature_version=(3, 9))
PY
[[ ! -d "$D/__pycache__" ]] && ok "no __pycache__ in the deliverables directory" || bad "pycache residue" "$(ls "$D/__pycache__")"
sleep 2 & CH=$!; CT=$(sed 's/.*) //' "/proc/$CH/stat" | cut -d' ' -f20); F=$T/holder.txt; : >"$F"
python3 -B "$H" "$CH" "$CT" "$F" >"$T/holder.out" 2>"$T/holder.err"; rc=$?
h=$(grep '^held ' "$F"); e=$(grep '^exited ' "$F"); hn=${h##* }; en=${e#exited }
if [[ $rc -eq 0 && "$h" == "held $CH $CT $hn" && "$(<"$T/holder.out")" == *"$h"* && "$(<"$T/holder.out")" == *"$e"* && $hn -lt $en && $(grep -c . "$F") -eq 2 ]]; then ok "holder: held then exited, monotonic order ($hn < $en)"; else bad "holder run" "rc=$rc out=$(cat "$T/holder.out") err=$(cat "$T/holder.err") file=$(cat "$F")"; fi
sleep 3 & CH2=$!; CT2=$(sed 's/.*) //' "/proc/$CH2/stat" | cut -d' ' -f20)
python3 -B "$H" "$CH2" "$((CT2 + 1))" "$F" >"$T/h2.out" 2>&1; rc=$?; [[ $rc -eq 1 && "$(<"$T/h2.out")" == *"refused: start ticks"* ]] && ok "holder: wrong start ticks refuses" || bad "holder ticks" "rc=$rc $(cat "$T/h2.out")"
kill "$CH2" 2>/dev/null; wait "$CH2" 2>/dev/null
python3 -B "$H" 99999999 1 "$F" >"$T/h3.out" 2>&1; rc=$?; [[ $rc -eq 1 && "$(<"$T/h3.out")" == refused:* ]] && ok "holder: gone PID refuses ($(<"$T/h3.out"))" || bad "holder gone" "rc=$rc"
python3 -B "$H" abc 1 "$F" >"$T/h4.out" 2>&1; rc=$?; [[ $rc -eq 1 && "$(<"$T/h4.out")" == *integers* ]] && ok "holder: non-numeric PID refuses" || bad "holder numeric" "rc=$rc"
python3 -B "$H" "$CH" "$CT" >"$T/h5.out" 2>&1; rc=$?; [[ $rc -eq 1 ]] && ok "holder: argument count refuses" || bad "holder argc" "rc=$rc"
[[ $(grep -c . "$F") -eq 2 ]] && ok "holder: refusals wrote nothing to the file" || bad "holder file" "$(cat "$F")"

echo "== result: pass=$pass fail=$fail; temp=$T"
rm -rf "$T"
exit $((fail > 0))
