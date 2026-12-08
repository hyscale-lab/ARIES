OUT="$SPOOL/c1b-pre"; mkdir -m 0700 "$OUT"
ARGV=("$AENV" exec "$VM" sh -ec 'command -v sha256sum grep cp mkdir chown chmod ls'); f1cli "$OUT" && crc=0 || crc=$?
OUT="$SPOOL/c1b-fallback"; mkdir -m 0700 "$OUT"
ARGV=("$AENV" exec "$VM" /bin/sh -ec '
ROOT='"$GROOT"'; RUN='"$RUN"'; WUID='"$WUID"'; WGID='"$WGID"'
[ "$ROOT" = "/workload/rootfs/opt/freight-f1-$RUN" ] || exit 90
printf %s "$RUN" | grep -Eqx "[0-9a-f]{64}" || exit 91
[ -d "$ROOT" ] && [ ! -L "$ROOT" ] || exit 92
cd "$ROOT" || exit 93
printf "%s\n" "'"$STRACE"'  strace" "'"$FIXTURE"'  fixture" | sha256sum -c - || exit 94
[ ! -e nonexec ] && [ ! -e late-out ] && [ ! -e deny ] || exit 95
[ "$(ls -A | sort | tr "\n" " ")" = "fixture join.py strace verify.py " ] || exit 96
cp -p fixture nonexec || exit 97
mkdir -m 0700 late-out deny || exit 98
chown -R "$WUID:$WGID" "$ROOT" || exit 99
chmod 0700 "$ROOT" late-out deny; chmod 0500 strace fixture; chmod 0400 verify.py join.py; chmod 0600 nonexec
ls -lan "$ROOT"; sha256sum strace fixture verify.py join.py nonexec
'); f1cli "$OUT" && crc=0 || crc=$?
