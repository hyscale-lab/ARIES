printf 'intent %s seed=%s ttl=10800 run=%s scope=%s\n' "$(date -u +%FT%T.%NZ)" "$SEED" "$RUN" "$SCOPE" >>"$SPOOL/create-intent.txt"
OUT="$SPOOL/b1-start"; mkdir -m 0700 "$OUT"
ARGV=("$AENV" start -d --timeout 10800 "$SEED"); f1cli "$OUT" && crc=0 || crc=$?
VM=$(cat "$OUT/stdout")
