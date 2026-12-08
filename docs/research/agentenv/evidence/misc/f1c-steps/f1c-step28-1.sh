O="$SPOOL/e2-boot"; mkdir -m 0700 "$O"; ARGV=("$AENV" exec "$VM" cat /proc/sys/kernel/random/boot_id); f1cli "$O" && crc=0 || crc=$?   # [change P7]
[ "$(cat "$O/stdout")" = "$BOOT" ] && echo 'boot unchanged' || echo 'stop: boot changed'
PEER9=$PEER; PEER9T=$PEER_TICKS
peer_bind "$SPOOL/b2-peer-e2.txt"      # [change P7] the step 9 text again, before the delete
[ -n "$PEER" ] && [ "$PEER" = "$PEER9" ] && [ "$PEER_TICKS" = "$PEER9T" ] && echo 'peer unchanged' || echo "stop: peer changed ($PEER9/$PEER9T is now $PEER/$PEER_TICKS)"
O="$SPOOL/raw/roster-e2"; mkdir -m 0700 "$O"; ARGV=("$AENV" list --output json); f1cli "$O" && crc=0 || crc=$?
jq -e --arg id "$VM" --arg seed "$SEED" 'length==1 and .[0].sandboxID==$id and .[0].templateID==$seed' "$O/stdout" && echo 'singleton roster' || echo 'stop: roster'
OUT="$SPOOL/e2-delete"; mkdir -m 0700 "$OUT"; ARGV=("$AENV" delete "$VM"); f1cli "$OUT" && crc=0 || crc=$?
O="$SPOOL/raw/roster-after-delete"; mkdir -m 0700 "$O"; ARGV=("$AENV" list --output json); f1cli "$O" && crc=0 || crc=$?
jq -e 'length==0' "$O/stdout" && echo 'roster empty' || echo 'stop: roster not empty'
L="$SPOOL/e2-code"; mkdir -m 0700 "$L"; f1cli_code "$L" "$VM" && crc=0 || crc=$?; [ "$(cat "$L/stdout")" = 404 ] && echo 'GET 404' || echo "stop: GET status $(cat "$L/stdout")"
for i in $(seq 100); do grep -q '^exited ' "$SPOOL/vmm-holder.txt" && break; sleep 0.1; done
grep '^exited ' "$SPOOL/vmm-holder.txt" && echo 'held VMM exit shown by the holder' || echo 'stop: holder shows no exit'
"$SPOOL/f1c/F1C-scope-teardown.sh" --check "$SCOPE" >>"$SPOOL/scope-teardown.log" 2>&1 && crc=0 || crc=$?; [ "$crc" = 0 ] || { echo 'stop: teardown check'; tail -3 "$SPOOL/scope-teardown.log"; }
"$SPOOL/f1c/F1C-scope-teardown.sh" "$SCOPE" >>"$SPOOL/scope-teardown.log" 2>&1 && crc=0 || crc=$?
tail -n 3 "$SPOOL/scope-teardown.log"
grep -q '^closed: ' "$SPOOL/scope-teardown.log" && echo 'closed service scope' || echo 'stop: scope not closed'
grep 'stock-before: [0-9]' "$SPOOL/scope-serve.log"     # compare each line with the Phase A list [change R8]
