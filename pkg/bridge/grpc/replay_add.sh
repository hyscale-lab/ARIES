set -eu
export LC_ALL=C

fail() {
    printf 'Add File: %s\n' "$1" >&2
    exit 1
}

IFS= read -r -d '' target && IFS= read -r -d '' body || fail 'incomplete input'

# The validated path must stay stable between the checks and the write.
rest=${target#/}
parent=
missing_parents=()
while [[ $rest == */* ]]; do
    parent+=/${rest%%/*}
    [[ ! -L $parent ]] || fail 'symbolic link in parent path'
    if [[ -e $parent ]]; then
        [[ -d $parent ]] || fail 'parent is not a directory'
    else
        missing_parents+=("$parent")
    fi
    rest=${rest#*/}
done
[[ ! -L $target && ( ! -e $target || -f $target ) ]] || fail 'target is not a regular file'

# Plain mkdir applies the umask without adding owner access to intermediate parents.
for parent in "${missing_parents[@]}"; do
    command mkdir -- "$parent" || fail 'cannot create parent directory'
done
printf '%s' "$body" >| "$target" || fail 'cannot write complete file'
