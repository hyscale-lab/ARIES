fail() {
    printf 'Bash stdout spill: %s\n' "$1" >&2
    if [[ $action == prepare || $action == publish ]]; then
        printf 'rejected\n'
    fi
    exit 1
}

for field in requested_action target stage script; do
    IFS= read -r -d '' "$field" || fail 'incomplete input'
done
[[ $requested_action == "$action" ]] || fail 'invalid action'

enter_parent() {
    local rest=${target#/} parent= directory=${target%/*}
    while [[ $rest == */* ]]; do
        parent+=/${rest%%/*}
        [[ ! -L $parent && -d $parent ]] || fail 'invalid parent directory'
        rest=${rest#*/}
    done
    builtin cd -P -- "${directory:-/}" && [[ $PWD == "${directory:-/}" ]] ||
        fail 'cannot enter target directory'
}

check_target() {
    [[ ! -L $name && ( ! -e $name || -f $name ) ]] || fail 'target is not a regular file'
}

check_stage() {
    [[ ! -L $stage && -f $stage && $(command stat -c %h -- "$stage") == 1 ]] ||
        fail 'invalid staging file'
}

name=${target##*/}
case $action in
    prepare)
        enter_parent
        check_target
        umask 077
        set -C
        [[ ! -e $stage && ! -L $stage ]] || fail 'staging path already exists'
        : > "$stage" || fail 'cannot create staging file'
        printf 'prepared\n'
        ;;
    capture)
        # Keep the whole recorded script as one argument in its original workdir.
        set +e
        SHLVL=$((SHLVL - 1)) /bin/bash -c "$script" </dev/null | (
            enter_parent
            check_stage
            # Do not recreate a file removed by cleanup after cancellation.
            command dd of="./$stage" oflag=nofollow conv=nocreat,notrunc status=none
        )
        exits=("${PIPESTATUS[@]}")
        [[ ${exits[1]} == 0 ]] || fail 'cannot capture complete stdout'
        printf 'captured\n'
        exit "${exits[0]}"
        ;;
    publish)
        enter_parent
        check_target
        check_stage
        command mv --no-copy -fT -- "$stage" "$name" || fail 'cannot publish staging file'
        printf 'published\n'
        ;;
    cleanup)
        enter_parent
        if [[ -e $stage || -L $stage ]]; then
            check_stage
            command rm -f -- "$stage" || fail 'cannot remove staging file'
        fi
        ;;
    *) fail 'invalid action' ;;
esac
