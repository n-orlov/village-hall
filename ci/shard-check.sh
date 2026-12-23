#!/bin/sh
# ci/shard-check.sh — fail a build whose merged report misses a test of its
# commit, holds one twice or holds one the commit has not (docs/ci.md "The same
# tests as the commit"). Run it on the build's own checkout, after
# ci/shard-merge.sh, on the same directory:
#
#   ci/run.sh ci/shard-check.sh <results dir> [<plan>]
#
# It writes the commit's inventory to <results dir>/test-inventory.json and
# compares the merged files with it. Exit 0: they hold the same tests, but for
# what shards that did not pass lack. 1: a mismatch no such shard explains,
# each named. 2: the comparison could not be made.
set -eu

if [ $# -lt 1 ] || [ $# -gt 2 ] || [ ! -d "$1" ]; then
    echo "usage: ci/shard-check.sh <results dir> [<plan>]" >&2
    exit 2
fi
dir=$(cd "$1" && pwd)
plan=ci/shards.json
[ $# -lt 2 ] || plan=$(cd "$(dirname "$2")" && pwd)/$(basename "$2")
cd "$(dirname "$0")/.."

inventory="$dir/test-inventory.json"
sh ci/test-inventory.sh "$inventory" || exit 2
exec sh ci/goexec.sh ./ci/shardmerge -dir "$dir" -plan "$plan" -inventory "$inventory"
