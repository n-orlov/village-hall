#!/bin/sh
# ci/goexec.sh <package> [args...] — go run, keeping the program's exit status.
#
# go run exits 1 whatever non-zero status the program exits with (it prints
# "exit status 3" and exits 1). ci/pkgtime and ci/perf/judge say why they failed
# in their status: 3 is a failure on the trusted budget verdict alone, 1 any
# other failure. ci/cause.sh reads that status from the unit's outcome
# (distributed/timing.md, fail:3), so the Jenkinsfile runs those tools through
# here: the package is built into a temporary directory and then run, and its
# status is this script's. A package that does not build exits with go build's
# status (1), never 3.
#
#   ci/run.sh ci/goexec.sh ./ci/perf/judge -dir ci-results -load ci-results/load-samples-perf.txt
#
# Exit 2 with no package named.
set -eu

if [ $# -lt 1 ] || [ -z "$1" ]; then
    echo "usage: ci/goexec.sh <package> [args...]" >&2
    exit 2
fi
pkg=$1
shift
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
go build -o "$tmp/prog" "$pkg"
rc=0
"$tmp/prog" "$@" || rc=$?
exit "$rc"
