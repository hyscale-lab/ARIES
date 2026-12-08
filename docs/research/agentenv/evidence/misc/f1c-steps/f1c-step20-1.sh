SEQ=5                              # set per the table before the block
NONCE=$(openssl rand -hex 32); OUT="$SPOOL/call-$SEQ"; mkdir -m 0700 "$OUT"
BODY=$(<"$KIT/late.bash")                                  # no final LF
fixture=("$ROOT/fixture"); late=(/bin/bash -c "$BODY" f1-late)
STOCK=("$AENV" exec "$VM" runc exec --cwd /workspace zb-workload)
WRAPPED=("${STOCK[@]}" "$ROOT/strace" --freight-evidence "$ROOT/call-$SEQ-$NONCE" "$NONCE" "$SEQ" 1 --)
DENIED=("$AENV" exec "$VM" runc exec --cwd "$ROOT/deny" zb-workload "$ROOT/strace" --freight-evidence "$ROOT/call-7-$NONCE" "$NONCE" 7 1 -- "$ROOT/nonexec" mark)
A="$OUT/absent"; mkdir -m 0700 "$A"; ARGV=("$AENV" exec "$VM" test ! -e "$GROOT/call-$SEQ-$NONCE"); f1cli "$A" && crc=0 || crc=$?; [ "$crc" = 0 ] || echo "stop: call path present or check failed (crc=$crc)"
R="$OUT/roster-pre"; mkdir -m 0700 "$R"; ARGV=("$AENV" exec "$VM" runc ps --format json zb-workload); f1cli "$R" && crc=0 || crc=$?   # pre-call scoped roster
printf 'vm=%s boot=%s gen=%s seq=%s nonce=%s run=%s\n' "$VM" "$BOOT" "$GEN" "$SEQ" "$NONCE" "$RUN" >"$OUT/binding.txt"
