RUN=ed181d516037826fd48d7e11b171e236b3b9132ac41c9be89c8be685d71f0b3f   # [change P5] literal
SSHW=/tmp/opencode/team.52a93U/memory-baseline/replacement-ssh-long
sha256sum /tmp/opencode/team.lQMPNH/freight-optimistic-pair.zCxOIi/parent-seed.json   # [change P5] must be 7d725507213d97ff469c3c1d8d9a9b7f596ccae98a30ec995ead5011ce177170
"$SSHW" "umask 077; mkdir -p \$HOME/f1-native-$RUN/f1c"
tar -C /tmp/opencode/freight-direct.eMOTvO -cf - F1-native-746401ef-v2-rerun-glm54 | "$SSHW" "tar -C \$HOME/f1-native-$RUN -xf -"
tar -C /tmp/opencode/freight-direct.eMOTvO -cf - F1C-scope-serve.sh F1C-f1cli.sh F1C-vmm-holder.py F1C-scope-teardown.sh | "$SSHW" "tar -C \$HOME/f1-native-$RUN/f1c -xf -"
tar -C "$(dirname "$JOIN_SRC")" -cf - join.py | "$SSHW" "tar -C \$HOME/f1-native-$RUN -xf -"
tar -C /tmp/opencode/team.lQMPNH/freight-optimistic-pair.zCxOIi -cf - parent-seed.json | "$SSHW" "tar -C \$HOME/f1-native-$RUN -xf -"   # [change P5]
"$SSHW" "cd \$HOME/f1-native-$RUN && sha256sum F1C-scope-serve.sh F1C-f1cli.sh F1C-vmm-holder.py F1C-scope-teardown.sh join.py parent-seed.json && ( cd F1-native-746401ef-v2-rerun-glm54 && sha256sum -c SHA256SUMS && sha256sum SHA256SUMS )"
