set -eu
export LC_ALL=C
shopt -u nocasematch
umask 077

fail() {
    printf '%s\n' "Edit: $1" >&2
    exit 1
}

# The caller validates all fields before it sends them.
read_field() {
    IFS= read -r -d '' "$1" || fail 'incomplete input'
}
for field in target old new all limit hunk_count edit_offset; do
    read_field "$field"
done
for utility in stat cmp mktemp chmod mv rm; do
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
identity=$(stat -c '%h %s %a %d %i' -- "$target") || fail 'cannot inspect target'
read -r links size mode _ <<< "$identity"
[[ $links == 1 ]] || fail 'target has hard links'
(( size <= limit )) || fail 'target exceeds size bound'
if IFS= read -r -d '' -n "$((limit + 1))" data < "$target"; then
    fail 'target has a NUL byte or exceeds size bound'
fi
(( ${#data} == size )) || fail 'cannot read full target'

[[ $data == *"$old"* ]] || fail 'old text is missing'
prefix=${data%%"$old"*}
position=${#prefix}
ambiguous=false
if [[ $all == false && ${data:position+1} == *"$old"* ]]; then
    ambiguous=true
fi

if [[ $ambiguous == true ]] && (( hunk_count == 0 )); then
    fail 'old text is ambiguous'
fi
if (( hunk_count > 0 )); then
    # Track byte offsets of the recorded line starts without trimming line feeds.
    exec 3<<< "$data"
    line_number=1
    line_offset=0
    cursor=0
    expected=
    legacy=false
    context_bytes=0
    for (( hunk=0; hunk<hunk_count; hunk++ )); do
        read_field start
        read_field before
        read_field after
        while (( line_number < start )); do
            IFS= read -r line <&3 || fail 'patch starts beyond target'
            line_offset=$((line_offset + ${#line} + 1))
            line_number=$((line_number + 1))
        done
        end=$((line_offset + ${#before}))
        [[ ${data:line_offset:${#before}} == "$before" ]] &&
            (( line_offset >= cursor && end <= size )) || fail 'patch preimage differs'
        if [[ -n $before && $before != *$'\n' ]] && (( end != size )); then
            fail 'patch preimage ends within a line'
        fi
        if [[ -n $after && $after != *$'\n' ]] && (( end != size )); then
            fail 'patch postimage ends within a line'
        fi
        if [[ $all == false ]] && (( hunk == 0 )); then
            position=$((line_offset + edit_offset))
            (( position >= 0 )) && [[ ${data:position:${#old}} == "$old" ]] || fail 'patch literal differs'
            if (( hunk_count == 1 && edit_offset >= 0 )) &&
                [[ ${before:edit_offset:${#old}} == "$old" && ${after:edit_offset:${#new}} == "$new" ]]; then
                legacy=true
            fi
        fi
        if [[ $ambiguous == true && $legacy == true && $before == *$'\n' ]]; then
            # Require unique line-aligned context, not a line number alone.
            context=$'\n'$data
            pattern=$'\n'$before
            first=${context%%"$pattern"*}
            [[ ${context:${#first}+1} != *"$pattern"* ]] || fail 'patch context is ambiguous'
        fi
        expected+=${data:cursor:line_offset-cursor}$after
        cursor=$end
        if [[ $ambiguous == true && $legacy == false ]]; then
            relative[hunk]=$((line_offset - position))
            preimage[hunk]=$before
            eof[hunk]=false
            if [[ -n $before && $before != *$'\n' || -n $after && $after != *$'\n' ]]; then
                eof[hunk]=true
            fi
            context_bytes=$((context_bytes + ${#before} + 1))
        fi
    done
    expected+=${data:cursor}
    exec 3<&-
    if [[ $ambiguous == true && $legacy == false ]]; then
        proof_passes=4
        work=$((limit * proof_passes))
        search=0
        # Check other placements without using the recorded line numbers to break a tie.
        while (( search < size )); do
            work=$((work - (size - search) - context_bytes - ${#old}))
            (( work >= 0 )) || fail 'patch matching exceeds the bound'
            rest=${data:search}
            [[ $rest == *"$old"* ]] || break
            prefix=${rest%%"$old"*}
            candidate=$((search + ${#prefix}))
            search=$((candidate + 1))
            (( candidate != position )) || continue
            matches=true
            for (( hunk=0; hunk<hunk_count; hunk++ )); do
                at=$((candidate + relative[hunk]))
                before=${preimage[hunk]}
                end=$((at + ${#before}))
                if (( at < 0 || end > size )) ||
                    { (( at > 0 )) && [[ ${data:at-1:1} != $'\n' ]]; } ||
                    [[ ${data:at:${#before}} != "$before" ]] ||
                    { [[ ${eof[hunk]} == true ]] && (( end != size )); }; then
                    matches=false
                    break
                fi
            done
            [[ $matches == false ]] || fail 'patch context is ambiguous'
        done
    fi
fi

if [[ $all == true ]]; then
    without=${data//"$old"/}
    matches=$(( (size - ${#without}) / ${#old} ))
    (( ${#without} + matches * ${#new} <= limit )) || fail 'replacement exceeds size bound'
    result=${data//"$old"/"$new"}
else
    (( size - ${#old} + ${#new} <= limit )) || fail 'replacement exceeds size bound'
    result=${data:0:position}$new${data:position+${#old}}
fi
if (( hunk_count > 0 )); then
    [[ $result == "$expected" ]] || fail 'patch postimage differs'
fi

stage=
trap 'if [[ -n $stage ]]; then rm -f -- "$stage"; fi' EXIT
trap 'exit 1' HUP INT TERM
stage=$(mktemp -- "${target%/*}/.aries-edit.XXXXXXXX") || fail 'cannot stage replacement'
printf '%s' "$result" > "$stage" || fail 'cannot write replacement'
cmp -s -- "$stage" <(printf '%s' "$result") || fail 'staged replacement differs'
chmod --reference="$target" -- "$stage" || fail 'cannot retain target mode'
[[ $(stat -c '%a' -- "$stage") == "$mode" ]] || fail 'staged mode differs'
check_path
[[ $(stat -c '%h %s %a %d %i' -- "$target") == "$identity" ]] &&
    cmp -s -- "$target" <(printf '%s' "$data") || fail 'target changed before publication'
mv -fT -- "$stage" "$target" || fail 'cannot publish replacement'
stage=
