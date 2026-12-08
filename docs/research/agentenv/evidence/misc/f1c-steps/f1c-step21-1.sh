L="$OUT/live"; mkdir -m 0700 "$L"
ARGV=("$AENV" exec "$VM" runc ps --format json zb-workload); f1cli "$L" && crc=0 || crc=$?   # [change P2]
PIDS=$(jq -r '.[]' "$L/stdout" | tr '\n' ' ')   # class c: runc ps --format json gives a PID array
L="$OUT/live-proc"; mkdir -m 0700 "$L"
ARGV=("$AENV" exec "$VM" sh -c 'for p in "$@"; do echo "== $p"; sed "s/.*) //" /proc/$p/stat | cut -d" " -f1-2,20; grep -E "^(Name|PPid|NSpid|Uid|Gid):" /proc/$p/status; readlink /proc/$p/exe; sha256sum /proc/$p/exe; tr "\0" "\n" < /proc/$p/cmdline; done' f1-proc $PIDS)
f1cli "$L" && crc=0 || crc=$?
