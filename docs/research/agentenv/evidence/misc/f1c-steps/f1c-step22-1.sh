L="$SPOOL/call-$SEQ/marker"; mkdir -m 0700 "$L"
ARGV=("$AENV" exec "$VM" sh -c 'for i in $(seq 60); do [ -f '"$GROOT"'/late-out/late ] && break; sleep 1; done; ls -lan '"$GROOT"'/late-out; [ -f '"$GROOT"'/late-out/late ] && od -An -tx1 '"$GROOT"'/late-out/late'); f1cli "$L" && crc=0 || crc=$?
