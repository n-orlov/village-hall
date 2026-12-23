#!/bin/sh
# ci/go-test-alone.sh <file> <go test flag>... — runs each failed parent of the
# file that `ci/shardmerge -alone` wrote as it would have run had the subtests
# under it passed (docs/ci.md "The second opinion"), and prints `go test -json`.
#
# A line of the file is a package, a -run pattern, the parent's name and how many
# seconds the run may take, with tabs between. One process to a parent: it holds
# for that parent alone which tests are its subtests. A run in which a subtest
# cannot go on from where it failed (it panics in a goroutine, or waits for good)
# is made again with each failing subtest ended where it fails.
set -eu

[ $# -ge 1 ] || {
    echo "usage: ci/go-test-alone.sh <file> <go test flag>..." >&2
    exit 2
}
file=$1
shift
tab=$(printf '\t')
said=$(mktemp)
trap 'rm -f "$said"' EXIT
result=0
while IFS="$tab" read -r pkg pattern name seconds; do
    for stop in 0 1; do
        env "GOTEST_SUBTESTS_ALONE=$name" "GOTEST_SUBTESTS_STOP=$stop" go test -json "$@" \
            "-timeout=${seconds}s" -run "$pattern" -skip '^TestFeatures$' "$pkg" < /dev/null > "$said" || result=1
        grep -Eq '"Output":"(panic|fatal error): ' "$said" || break
    done
    cat "$said"
done < "$file"
exit "$result"
