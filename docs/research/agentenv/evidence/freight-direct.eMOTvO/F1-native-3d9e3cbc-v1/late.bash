printf 'A\000B\n'
printf 'strace: tool\000stderr\n' >&2
/bin/sleep 12
(
    /bin/sleep 4
    printf x > "$1/late"
    exit 7
) </dev/null >/dev/null 2>&1 &
exec /bin/bash -c 'exit 23'
