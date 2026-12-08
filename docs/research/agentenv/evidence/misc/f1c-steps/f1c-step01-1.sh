BACKING=/local/freight-optimistic-pair.zCxOIi/stock/home/snapshot-store/repository      # [change P5] literal
MANIFEST=$SPOOL/parent-seed.json                                                           # [change P5] literal
"$SPOOL/f1c/F1C-scope-serve.sh" --check "$SCOPE" "$BACKING" "$MANIFEST" >>"$SPOOL/scope-serve.log" 2>&1 && crc=0 || crc=$?
if tail -n 3 "$SPOOL/scope-serve.log" | grep -q 'REFUSED R2 backing is not a directory'; then
  BACKING=/local/freight-optimistic-pair.zCxOIi/release-pin/home/snapshot-store/repository   # [change P5] fallback literal
  "$SPOOL/f1c/F1C-scope-serve.sh" --check "$SCOPE" "$BACKING" "$MANIFEST" >>"$SPOOL/scope-serve.log" 2>&1 && crc=0 || crc=$?
fi
tail -n 3 "$SPOOL/scope-serve.log" | grep -q 'CHECK-PASS' && echo "refusal tests pass (backing $BACKING)" || echo "stop: the refusal tests did not pass (crc=$crc)"
nohup "$SPOOL/f1c/F1C-scope-serve.sh" "$SCOPE" "$BACKING" "$MANIFEST" >>"$SPOOL/scope-serve.log" 2>&1 &
LAUNCHER=$!
for i in $(seq 300); do grep -q ' serving$' "$SPOOL/scope-serve.log" && break; kill -0 "$LAUNCHER" 2>/dev/null || break; sleep 1; done
grep -E 'REFUSED|STOP|CHECK-PASS| serving$|stock-before: [0-9]' "$SPOOL/scope-serve.log"
