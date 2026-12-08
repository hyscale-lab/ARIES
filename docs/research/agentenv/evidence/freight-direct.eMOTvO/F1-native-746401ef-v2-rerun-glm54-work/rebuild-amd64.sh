#!/bin/bash
# Independent amd64 rebuild for the v2 kit rerun. Read-only for the source worktree,
# the archive and the toolchain tree. Same commands as F1A-local-qualification.md
# section 4. Only OUT differs: it is outside the source worktree.
set -eu
umask 077
WORK=/tmp/opencode/freight-direct.eMOTvO/F1-native-746401ef-v2-rerun-glm54-work
export LC_ALL=C
cd /home/user/ntu/aries/.worktrees/freight-f1a-tracer-output
KIT=$PWD/scripts/snapshot-trace/freight-direct
ARCHIVE=/home/user/ntu/aries/.worktrees/session-snapshot-trace/.cache/strace-6.8.tar.xz
TOOLS=/tmp/opencode/freight-tool-build.ZXv87R/tools/usr
OUT=$WORK/rebuild-amd64
cc=$TOOLS/bin/x86_64-linux-gnu-gcc-13
export PATH="$TOOLS/bin:$PATH"
export LD_LIBRARY_PATH="$TOOLS/lib/aarch64-linux-gnu"
mkdir "$OUT"
mkdir "$OUT/link"
sed "s@/usr/x86_64-linux-gnu/lib/@$TOOLS/x86_64-linux-gnu/lib/@g" \
  "$TOOLS/x86_64-linux-gnu/lib/libm.a" > "$OUT/link/libm.a"
tar -xJf "$ARCHIVE" -C "$OUT"
cd "$OUT/strace-6.8"
patch --fuzz=0 -p1 < "$KIT/strace-6.8.patch"
CC="$cc" CFLAGS="-O2 -g0" CPPFLAGS="-isystem $TOOLS/x86_64-linux-gnu/include" \
  LDFLAGS="-static -L$OUT/link" ./configure --build=aarch64-linux-gnu \
  --host=x86_64-linux-gnu --disable-mpers --without-libunwind --without-libdw --disable-gcc-Werror \
  > "$OUT/configure.log" 2>&1
make -C src -j8 > "$OUT/build.log" 2>&1
"$cc" -static -O2 -g0 -Wall -Wextra -Werror -isystem "$TOOLS/x86_64-linux-gnu/include" \
  "$KIT/fixture.c" -o "$OUT/fixture"
readelf -h -l -d src/strace "$OUT/fixture" > "$OUT/elf.txt"
sha256sum src/strace "$OUT/fixture" | sed "s@$OUT/@@"
echo "REBUILD_DONE"
