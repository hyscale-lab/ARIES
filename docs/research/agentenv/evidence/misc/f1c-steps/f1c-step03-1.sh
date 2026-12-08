O="$SPOOL/raw/roster-a5"; mkdir -m 0700 "$O"; ARGV=("$AENV" list --output json); f1cli "$O" && crc=0 || crc=$?
jq -e 'length==0' "$O/stdout" && echo 'roster empty' || echo 'stop: roster not empty'
