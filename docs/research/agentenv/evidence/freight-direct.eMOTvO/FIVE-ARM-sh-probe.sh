#!/bin/sh
# FIVE-ARM: why trace-wrap is not a POSIX sh script.
# The wrapper must (1) start the tool with the same stdin, (2) forward TERM and INT to the tool while it runs,
# (3) keep waiting. Forwarding needs the pid of the tool, so the tool must be a background job. This probe shows
# what the three local sh implementations do with a background job. Run: sh FIVE-ARM-sh-probe.sh
sigign='import re; s = open("/proc/self/status").read(); print("  SigIgn of the child:", re.search(r"SigIgn:\s*(\S+)", s)[1], "(0x...6 = INT and QUIT ignored)")'
clock() { read -r up _ < /proc/uptime; echo "$up"; }
for sh in dash bash "busybox sh"; do
  echo "== $sh ($($sh -c 'echo $0' 2>/dev/null))"
  printf 'X\n' | timeout 5 $sh -c '"$@" <&0 & pid=$!; wait "$pid"' sh cat
  echo "  [1] stdin through \"cmd <&0 &\": the child printed the line above, or nothing"
  timeout 5 $sh -c '(trap - INT QUIT; exec "$@") <&0 & pid=$!; wait "$pid"' sh python3 -c "$sigign"
  timeout 5 $sh -c 'set -m; "$@" & pid=$!; wait "$pid"' sh python3 -c 'import os; print("  [3] set -m: pgrp", os.getpgrp(), "parent pgrp", os.getpgid(os.getppid()))' 2>&1
  $sh -c 't() { read -r up _ < /proc/uptime; echo "  trap-ran at uptime $up"; }; trap t TERM; "$@"; read -r up _ < /proc/uptime; echo "  foreground-done at uptime $up"' sh sleep 1 & p=$!
  sleep 0.3; echo "  [4] TERM sent at uptime $(clock) to a shell that waits for a foreground tool of 1 s:"; kill -TERM $p; wait $p
done 2>&1 | grep -v 'Done  '
echo "[1] dash and busybox ash: the background child reads an empty stdin (the line X is lost); bash passes it."
echo "[2] dash and busybox ash: INT and QUIT stay ignored in the child, also after trap - INT QUIT; bash resets them."
echo "[3] set -m (job control) works only in bash here, and it puts the tool into its own process group; dash and busybox ash report: can't access tty."
echo "[4] dash and bash run the trap when the foreground tool ends (same uptime), 0.7 s after TERM: no forwarding while the tool runs. busybox ash runs the trap at once, but sh has no pid of a foreground tool (\$! is empty), so it cannot forward either."
