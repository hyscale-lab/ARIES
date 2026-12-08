OUT="$SPOOL/c1-pre"; mkdir -m 0700 "$OUT"
ARGV=("$AENV" exec "$VM" sh -ec "test -d /workload/rootfs/opt && test ! -e $GROOT"); f1cli "$OUT" && crc=0 || crc=$?
STAGE="$SPOOL/stage/freight-f1-$RUN"; mkdir -m 0700 "$SPOOL/stage" "$STAGE"
cp "$KIT"/strace "$KIT"/fixture "$KIT"/verify.py "$SPOOL/join.py" "$STAGE/"
chmod 0500 "$STAGE"/strace "$STAGE"/fixture; chmod 0400 "$STAGE"/verify.py "$STAGE"/join.py
( cd "$STAGE" && echo "$STRACE  strace" | sha256sum -c --quiet - && echo "$FIXTURE  fixture" | sha256sum -c --quiet - && echo "$VERIFY  verify.py" | sha256sum -c --quiet - && echo "$JOIN  join.py" | sha256sum -c --quiet - ) && echo 'staged four files verified' || echo 'stop: staged files'
OUT="$SPOOL/c1-upload"; mkdir -m 0700 "$OUT"
ARGV=("$AENV" upload "$VM" "$STAGE" /workload/rootfs/opt/); f1cli "$OUT" && crc=0 || crc=$?
OUT="$SPOOL/c1-post"; mkdir -m 0700 "$OUT"
ARGV=("$AENV" exec "$VM" ls -lan "$GROOT"); f1cli "$OUT" && crc=0 || crc=$?
