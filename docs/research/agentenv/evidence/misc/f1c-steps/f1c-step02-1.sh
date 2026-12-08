grep -E 'freeze:|seed: 23 files' "$SPOOL/scope-serve.log" >"$SPOOL/freeze-record.txt"
cat "$SPOOL/freeze-record.txt"
grep -q "freeze: server pid=[0-9]* start=[0-9]* exe=/local/zb-study3-stock/server-bundle/server sha256=19b402c82e4ef16c12f2434d579448d933ac943f099c993581226d8b6d8f30ea" "$SPOOL/freeze-record.txt" || echo 'stop: server digest'
grep -q 'vmm sha256=cad0cd9291e7364dff7270981b277e0094b2d5ab76dbd17e16bbe9e41def9875 kernel sha256=59397f31cef27fba763b67d614ac9c555ea6ed5065f0fa1b175ad00a300e81a9' "$SPOOL/freeze-record.txt" || echo 'stop: vmm or kernel digest'
grep -q 'config-sha256=518a0fbec8569d4adbc840ae83d14d96b3a945f51891f1a07d0015de01506e64' "$SPOOL/freeze-record.txt" || echo 'stop: config digest'
grep -Eq 'credential sha256=[0-9a-f]{64} mode=600 owner=0' "$SPOOL/freeze-record.txt" || echo 'stop: credential mode or owner'
grep -Eq 'data=/local/zb-study3-stock/registry/data data-mount=ro' "$SPOOL/freeze-record.txt" && echo 'registry data bound read-only' || echo 'stop: registry data mount is not ro'   # [change S2]
