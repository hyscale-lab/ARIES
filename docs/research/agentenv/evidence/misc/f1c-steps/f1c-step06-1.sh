grep -q 'freeze: default-routes v4=0 v6=0' "$SPOOL/freeze-record.txt" && echo 'no default route' || echo 'stop: default route'
if sed -n '/freeze: listeners-begin/,/freeze: listeners-end/p' "$SPOOL/freeze-record.txt" | grep -vE 'listeners-(begin|end)|State |127\.0\.0\.1:1876[23] |0\.0\.0\.0:9103 '; then echo 'stop: unexpected listener'; else echo 'listeners as expected'; fi   # [change P4]
