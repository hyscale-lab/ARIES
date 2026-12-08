: > "$SPOOL/vmm-holder.txt"
python3 -B "$SPOOL/f1c/F1C-vmm-holder.py" "$PEER" "$PEER_TICKS" "$SPOOL/vmm-holder.txt" >>"$SPOOL/vmm-holder.txt" 2>&1 &
HOLDER=$!
for i in $(seq 50); do grep -q "^held $PEER $PEER_TICKS " "$SPOOL/vmm-holder.txt" && break; kill -0 "$HOLDER" 2>/dev/null || break; sleep 0.1; done
grep "^held $PEER $PEER_TICKS " "$SPOOL/vmm-holder.txt" && echo "holder pid $HOLDER" || echo 'stop: holder refused'
