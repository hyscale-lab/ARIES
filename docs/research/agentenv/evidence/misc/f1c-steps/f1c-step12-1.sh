( cd "$KIT" && sha256sum -c SHA256SUMS && sha256sum SHA256SUMS )
sha256sum "$SPOOL/join.py"      # must equal "$JOIN"
