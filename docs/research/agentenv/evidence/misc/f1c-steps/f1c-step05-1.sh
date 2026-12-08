for spec in 'freight-dispatch-shift f9ffe49f11bcc6e77e33fd1bacd0a60027547526d716575c71e52517ac96daf8' 'event-feed f5975c403f3d3edc43e926ac49a63ea8561f9731ea63366180424380ad952782'; do
  set -- $spec; O="$SPOOL/a5-manifest-$1"; mkdir -m 0700 "$O"
  f1cli_manifest "$O" "$1" "$2" && crc=0 || crc=$?
  [ "$(cat "$O/stdout")" = 200 ] && [ "$(sha256sum "$O/manifest.json" | cut -d' ' -f1)" = "$2" ] && echo "manifest $1 ok" || echo "stop: manifest $1 (crc=$crc status=$(cat "$O/stdout") digest=$(sha256sum "$O/manifest.json" | cut -d' ' -f1))"
done
