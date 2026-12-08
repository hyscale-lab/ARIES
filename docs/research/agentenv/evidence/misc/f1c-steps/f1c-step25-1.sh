DIGEST=$(jq -r '.files.syscalls.sha256' "$SPOOL/call-6/verifier/stdout")
[ "$(printf '%s' "$DIGEST" | grep -Ec '^[0-9a-f]{64}$')" -eq 1 ] || echo 'stop: digest'
L="$SPOOL/call-6/join"; mkdir -m 0700 "$L"
ARGV=("$AENV" exec "$VM" runc exec --cwd /workspace zb-workload \
     /usr/bin/python3 -B "$ROOT/join.py" "$ROOT/call-6-$NONCE" "$NONCE" 6 1 "$BOOT" /bin/bash "$STATUS" "$ROOT/late-out/late" "$DIGEST")
f1cli "$L" && jrc=0 || jrc=$?
