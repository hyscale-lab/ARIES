OUT="$SPOOL/c2"; mkdir -m 0700 "$OUT"
ARGV=("$AENV" exec "$VM" runc exec zb-workload sh -c 'id; grep -E "^(Uid|Gid|CapEff|CapBnd|CapAmb|NoNewPrivs|Seccomp|Seccomp_filters):" /proc/self/status; cat /proc/self/attr/current 2>&1; if [ -e /proc/sys/kernel/yama/ptrace_scope ]; then cat /proc/sys/kernel/yama/ptrace_scope; else echo yama-scope-file-absent; fi')
f1cli "$OUT" && crc=0 || crc=$?
