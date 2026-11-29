set -eu -o pipefail
export LC_ALL=C
shopt -u nocasematch

fail() {
    printf 'Update File: %s\n' "$1" >&2
    exit 1
}

for field in target before after; do
    IFS= read -r -d '' "$field" || fail 'incomplete input'
done
for utility in stat cmp iconv; do
    command -v "$utility" >/dev/null || fail "missing $utility"
done

check_path() {
    local rest=${target#/} parent=
    while [[ $rest == */* ]]; do
        parent+=/${rest%%/*}
        [[ ! -L $parent && -d $parent ]] || fail 'invalid parent directory'
        rest=${rest#*/}
    done
    [[ ! -L $target && -f $target ]] || fail 'target is not a regular file'
}

check_path
identity=$(stat -c '%s %d %i' -- "$target") || fail 'cannot inspect target'
read -r size _ <<< "$identity"
(( size <= limit )) || fail 'target exceeds size bound'
if IFS= read -r -d '' -n "$((limit + 1))" data < "$target"; then
    fail 'target has a NUL byte or exceeds size bound'
fi
(( ${#data} == size )) || fail 'cannot read full target'
[[ $data == *$'\n' && $data != *$'\r'* ]] || fail 'target is not LF text'
printf '%s' "$data" | command iconv -f UTF-8 -t UTF-16LE >/dev/null 2>&1 || fail 'target is not UTF-8'

# Match only in the remaining original bytes. Check for ambiguity including overlapping placements.
cursor=0
result=
for chunk in first second; do
    context=$'\n'${data:cursor}
    pattern=$'\n'$before
    [[ $context == *"$pattern"* ]] || fail 'chunk preimage is missing'
    prefix=${context%%"$pattern"*}
    position=${#prefix}
    [[ ${context:position+1} != *"$pattern"* ]] || fail 'chunk preimage is ambiguous'
    (( ${#result} + position + ${#after} <= limit )) || fail 'replacement exceeds size bound'
    result+=${data:cursor:position}$after
    cursor=$((cursor + position + ${#before}))
    [[ $chunk == first && $has_second == true ]] || break
    IFS= read -r -d '' before || fail 'incomplete input'
    IFS= read -r -d '' after || fail 'incomplete input'
done
(( ${#result} + size - cursor <= limit )) || fail 'replacement exceeds size bound'
result+=${data:cursor}

# Native LF reconstruction can use a final blank line as the terminator.
[[ $result != $'\n' && $result != *$'\n\n' ]] || fail 'native LF reconstruction differs from exact replacement'

# The path must stay stable between this check and the in-place write.
check_path
[[ $(stat -c '%s %d %i' -- "$target") == "$identity" ]] &&
    cmp -s -- "$target" <(printf '%s' "$data") || fail 'target changed before write'
printf '%s' "$result" >| "$target" || fail 'cannot write complete file'
