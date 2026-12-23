#!/bin/sh
# ci/go-test-alone.sh <file> <learn command> <go test flag>... — runs each failed
# parent of the file that `ci/shardmerge -alone` wrote as it would have run had the
# subtests under it passed (docs/ci.md "The second opinion"), and prints
# `go test -json`.
#
# A line of the file is a package, a -run pattern, the parent's name and how many
# seconds the run may take, with tabs between. One process to a parent: it holds
# for that parent alone which tests are its subtests. A run in which a subtest
# cannot go on from where it failed (it panics in a goroutine, or waits for good)
# is made again with each failing subtest ended where it fails.
#
# A run notes each failure at a place where the changed test files know of no
# failing call (`report := t.Errorf`), and each check inside a branch whose one
# value had to be given to a variable. Then the learn command, given a file of all
# that was noted, the overlay to write, the package and the parent, changes them again, and the
# run is made again, with the value given where the variable was written. A test
# that keeps noting new places is left with what its fifth run said.
set -eu

[ $# -ge 2 ] || {
    echo "usage: ci/go-test-alone.sh <file> <learn command> <go test flag>..." >&2
    exit 2
}
file=$1
learn=$2
shift 2
tab=$(printf '\t')
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
said=$dir/said
result=0

# more: the last run noted what no run before it did.
more() {
    sort -u "$dir/known" "$dir/noted" > "$dir/all"
    ! cmp -s "$dir/all" "$dir/known" || return 1
    mv "$dir/all" "$dir/known"
}

while IFS="$tab" read -r pkg pattern name seconds; do
    : > "$dir/known"
    learned=
    for stop in 0 1; do
        for _ in 1 2 3 4 5; do
            : > "$dir/noted"
            env "GOTEST_SUBTESTS_ALONE=$name" "GOTEST_SUBTESTS_STOP=$stop" "GOTEST_SUBTESTS_FAILURES=$dir/noted" \
                "GOTEST_SUBTESTS_REACHED=$dir/known" \
                go test -json "$@" ${learned:+"$learned"} "-timeout=${seconds}s" -run "$pattern" -skip '^TestFeatures$' "$pkg" < /dev/null > "$said" || result=1
            if ! more; then break; fi
            sh -c "$learn \"\$@\"" learn "$dir/known" "$dir/overlay.json" "$pkg" "$name" < /dev/null >&2 || break
            learned=-overlay=$dir/overlay.json
        done
        grep -Eq '"Output":"(panic|fatal error): ' "$said" || break
    done
    cat "$said"
done < "$file"
exit "$result"
