O="$SPOOL/b2-detail"; mkdir -m 0700 "$O"; f1cli_detail "$O" "$VM" && crc=0 || crc=$?
jq -e '.state == "running" and .envd_token_flag == true' "$O/stdout" && echo 'running, token present' || echo 'stop: state or token'
jq -r '.template' "$O/stdout"     # one field must equal "$SEED"
jq -c '.auto' "$O/stdout"          # {}: auto-resume is not exposed by the detail (recorded)
O="$SPOOL/raw/roster-b2"; mkdir -m 0700 "$O"; ARGV=("$AENV" list --output json); f1cli "$O" && crc=0 || crc=$?
jq -e --arg id "$VM" --arg seed "$SEED" 'length==1 and .[0].sandboxID==$id and .[0].templateID==$seed' "$O/stdout" && echo 'singleton roster' || echo 'stop: roster'
