OUT="$SPOOL/b2-guest"; mkdir -m 0700 "$OUT"
ARGV=("$AENV" exec "$VM" sh -c 'cat /proc/sys/kernel/random/boot_id; uname -r; sha256sum /usr/local/bin/runc /workload/config.json /event-feed/config.json; runc state zb-workload; runc state zb-event-feed; for d in /proc/[0-9]*; do p=${d#/proc/}; [ "$(cat $d/comm 2>/dev/null)" = envd ] || case "$(readlink $d/exe 2>/dev/null)" in */envd) ;; *) continue;; esac; echo "envd pid=$p exe=$(readlink $d/exe) start=$(sed "s/.*) //" $d/stat | cut -d" " -f20)"; sha256sum "$d/exe"; done; for p in $(runc state zb-workload | sed -n "s/.*\"pid\": *\([0-9]*\).*/\1/p"); do sed "s/.*) //" /proc/$p/stat | cut -d" " -f1,20; readlink /proc/$p/ns/*; cat /proc/$p/cgroup; done')
f1cli "$OUT" && crc=0 || crc=$?
BOOT=$(head -1 "$OUT/stdout")
OUT="$SPOOL/b3-live"; mkdir -m 0700 "$OUT"
ARGV=("$AENV" exec "$VM" runc exec zb-workload sh -c 'id; grep -E "^(Name|Uid|Gid|CapInh|CapPrm|CapEff|CapBnd|CapAmb|NoNewPrivs|Seccomp|Seccomp_filters):" /proc/1/status /proc/self/status; readlink /proc/1/ns/* /proc/self/ns/*; cat /proc/1/cgroup /proc/self/cgroup; grep -E " / " /proc/1/mounts | cut -d" " -f1-6')
f1cli "$OUT" && crc=0 || crc=$?
OUT="$SPOOL/b3-outer-ns"; mkdir -m 0700 "$OUT"
ARGV=("$AENV" exec "$VM" readlink /proc/self/ns/user)
f1cli "$OUT" && crc=0 || crc=$?
