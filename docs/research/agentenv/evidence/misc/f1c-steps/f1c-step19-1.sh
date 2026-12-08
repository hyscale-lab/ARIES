OUT="$SPOOL/c5-preflight"; mkdir -m 0700 "$OUT"
ARGV=("$AENV" exec "$VM" runc exec --cwd /workspace zb-workload /bin/bash -c "printf 'A\000B\n'; printf 'strace: tool\000stderr\n' >&2; exit 23")
f1cli "$OUT" && crc=0 || crc=$?
cmp "$OUT/stdout" <(printf 'A\000B\n') && cmp "$OUT/stderr" <(printf 'strace: tool\000stderr\n') && [ "$crc" = 23 ] && [ ! -s "$OUT/watchdog" ] && echo 'preflight ok' || echo 'stop: preflight'
