printf '%s\0' "${ARGV[@]}" | sha256sum >>"$OUT/binding.txt"
python3 -c 'import time; print("issue", time.monotonic_ns())' >>"$OUT/binding.txt"
mkdir -m 0700 "$OUT/cli"
if [ "$SEQ" = 5 ] || [ "$SEQ" = 6 ]; then
  ( OUTCLI="$OUT/cli"; f1cli "$OUTCLI"; echo "$?" > "$OUT/cli/rc.txt" ) &   # [change P1] one path: $OUT/cli/rc.txt
  CLIJOB=$!
  sleep 3
  :   # step 21 runs here, in this shell, while the call runs (its captures use crc)
  wait "$CLIJOB" 2>/dev/null || true
  rc=$(cat "$OUT/cli/rc.txt")                                                # [change P1]
else
  OUTCLI="$OUT/cli"; f1cli "$OUTCLI" && rc=0 || rc=$?
fi
TOOLRC=$rc                                                                   # [change P2] the only source of STATUS
python3 -c 'import time; print("exit", time.monotonic_ns())' >>"$OUT/binding.txt"
[ -s "$OUT/cli/watchdog" ] && echo 'stop: watchdog file not empty (E3)'
case "$TOOLRC" in 124|137) echo "stop: rc=$TOOLRC (E3)";; esac
