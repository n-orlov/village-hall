#!/bin/sh
# ci/shard-merge.sh — merge what the shards of ci/shards.json left in one
# directory into the files ci/quality.sh, ci/pkgtime, ci/flakygate.sh and
# ci/jenkins-report.sh read, compare the two database legs, and print
# "N/M shards passed" (docs/ci.md "Merging the shards' results"):
#
#   ci/run.sh ci/shard-merge.sh <results dir> [<plan>]
#
# Exit 0: every shard passed and the legs agree. 1: a shard did not pass, or a
# scenario is green on one leg and red on the other (leg-divergence.txt, which
# ci/flakygate.sh fails on). 2: the results could not be merged or compared.
set -eu

if [ $# -lt 1 ] || [ $# -gt 2 ] || [ ! -d "$1" ]; then
    echo "usage: ci/shard-merge.sh <results dir> [<plan>]" >&2
    exit 2
fi
dir=$(cd "$1" && pwd)
plan=ci/shards.json
[ $# -lt 2 ] || plan=$(cd "$(dirname "$2")" && pwd)/$(basename "$2")
cd "$(dirname "$0")/.."

divergence="$dir/leg-divergence.txt"
rm -f "$divergence"

result=0
sh ci/goexec.sh ./ci/shardmerge -dir "$dir" -plan "$plan" || result=$?
[ "$result" -le 1 ] || exit "$result"

# A leg that left nothing has nothing to disagree with, and its shards are
# already counted as not passed.
sqlite="$dir/junit-merged/junit-features.xml"
postgres="$dir/junit-merged/junit-features-postgres.xml"
if [ -f "$sqlite" ] && [ -f "$postgres" ]; then
    compared=0
    sh ci/goexec.sh ./ci/legcompare "sqlite=$sqlite" "postgres=$postgres" > "$divergence" || compared=$?
    case "$compared" in
        0) ;;
        1)
            cat "$divergence"
            result=1
            ;;
        *)
            echo "ci/shard-merge.sh: the database legs could not be compared" >&2
            exit 2
            ;;
    esac
fi
exit "$result"
