ORIGINAL="$ROOT/fixture"      # sequences 2 and 4;  ORIGINAL=/bin/bash  for sequence 6
STATUS=$TOOLRC                # [change P2] the fixture result of step 20, not a later capture
OUT="$SPOOL/boot-$SEQ"; mkdir -m 0700 "$OUT"; ARGV=("$AENV" exec "$VM" cat /proc/sys/kernel/random/boot_id); f1cli "$OUT" && crc=0 || crc=$?; [ "$(cat "$OUT/stdout")" = "$BOOT" ] || echo 'stop: boot changed'
L="$SPOOL/call-$SEQ/verifier"; mkdir -m 0700 "$L"
ARGV=("$AENV" exec "$VM" runc exec --cwd /workspace zb-workload \
     /usr/bin/python3 -B "$ROOT/verify.py" "$ROOT/call-$SEQ-$NONCE" \
     "$NONCE" "$SEQ" 1 "$BOOT" "$ORIGINAL" "$STATUS")
f1cli "$L" && vrc=0 || vrc=$?
