ARGV=("$AENV" exec "$VM" runc exec --user 0:0 zb-workload sh -c '[ "$1" = "/opt/freight-f1-'"$RUN"'" ] && [ -d "$1" ] && [ ! -L "$1" ] && rm -r -- "$1"' sh "$ROOT"); L="$SPOOL/e1-rm"; mkdir -m 0700 "$L"; f1cli "$L" && crc=0 || crc=$?
ARGV=("$AENV" exec "$VM" sh -c 'test ! -e "$1" && test -d /workload/rootfs/opt' sh "$GROOT"); L="$SPOOL/e1-absent"; mkdir -m 0700 "$L"; f1cli "$L" && crc=0 || crc=$?
