L="$SPOOL/call-7/deny-ls"; mkdir -m 0700 "$L"
ARGV=("$AENV" exec "$VM" ls -A "$GROOT/deny"); f1cli "$L" && crc=0 || crc=$?
echo "tool exit: $TOOLRC"     # [change P3] must be 1
for st in 1 none; do L="$SPOOL/call-7/verifier-$st"; mkdir -m 0700 "$L"
  ARGV=("$AENV" exec "$VM" runc exec --cwd /workspace zb-workload /usr/bin/python3 -B "$ROOT/verify.py" "$ROOT/call-7-$NONCE" "$NONCE" 7 1 "$BOOT" "$ROOT/nonexec" "$st"); f1cli "$L" && vrc=0 || vrc=$?; echo "verifier status=$st rc=$vrc"; [ -s "$L/stderr" ] && echo "reason: $(cat "$L/stderr")"
done
echo "expected diagnostic length: $(( ${#ROOT} + 7 + 26 ))"     # len(argv[0]) + 26 = 113
