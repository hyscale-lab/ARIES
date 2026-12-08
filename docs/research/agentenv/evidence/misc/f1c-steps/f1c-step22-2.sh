ARGV=("$AENV" exec "$VM" runc exec zb-workload rm "$ROOT/late-out/late"); L="$SPOOL/call-5/rm-marker"; mkdir -m 0700 "$L"; f1cli "$L" && crc=0 || crc=$?
ARGV=("$AENV" exec "$VM" ls -A "$GROOT/late-out"); L="$SPOOL/call-5/empty-check"; mkdir -m 0700 "$L"; f1cli "$L" && crc=0 || crc=$?
