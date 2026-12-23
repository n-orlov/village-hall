#!/bin/sh
# ci/flakygate.sh <results dir> — fails the build when the database legs
# disagreed.
#
# A leg-divergence list (<dir>/leg-divergence.txt, one line per scenario that
# gave different final answers on the SQLite and Postgres legs) is a fault of
# the product, so a line in it fails the build. A flaky list
# (<dir>/flaky-*.txt, one line per test that failed and then passed) does not:
# a test that passes when tried again leaves the build green (docs/ci.md "The
# second opinion"), and its lines are only printed.
#
# Exit 0: no divergence. Exit 1: at least one line in leg-divergence.txt (each
# is printed).
set -eu

dir=${1:?"usage: ci/flakygate.sh <results dir>"}
for list in "$dir"/flaky-*.txt; do
    [ -f "$list" ] || continue
    if grep -q '[^[:space:]]' "$list"; then
        echo "ci/flakygate.sh: $(basename "$list") (listed, not a failure):"
        grep '[^[:space:]]' "$list" | sed 's/^/  /'
    fi
done
list="$dir/leg-divergence.txt"
if [ -f "$list" ] && grep -q '[^[:space:]]' "$list"; then
    echo "ci/flakygate.sh: a leg divergence fails the build:" >&2
    grep '[^[:space:]]' "$list" | sed 's/^/  /' >&2
    exit 1
fi
echo "ci/flakygate.sh: no leg divergence in $dir"
