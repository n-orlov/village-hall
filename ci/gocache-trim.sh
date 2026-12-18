#!/bin/sh
# ci/gocache-trim.sh: bound the Go build cache on the /go-cache volume. Run as
# `ci/run.sh sh ci/gocache-trim.sh` by the nightly Quality unit only (the volume is
# shared by concurrent builds, so no other build trims it). It measures $GOCACHE, and
# only when that is over BOARD_CI_GOCACHE_MAX_MB megabytes (default 8192) it runs
# `go clean -cache`; it prints the size before and, after a clean, the size after.
set -eu

max=${BOARD_CI_GOCACHE_MAX_MB:-8192}
case $max in
'' | *[!0-9]*)
    echo "ci/gocache-trim.sh: BOARD_CI_GOCACHE_MAX_MB=$max is not a whole number of megabytes" >&2
    exit 2
    ;;
esac
cache=${GOCACHE:-/go-cache/build}

# size_mb: the whole megabytes the cache directory takes (0 when it does not exist yet).
size_mb() {
    if [ -d "$cache" ]; then
        du -sm "$cache" | cut -f1
    else
        echo 0
    fi
}

before=$(size_mb)
echo "gocache: $cache is $before MB before (cap $max MB)"
if [ "$before" -le "$max" ]; then
    echo "gocache: under the cap, no clean"
    exit 0
fi
go clean -cache
after=$(size_mb)
echo "gocache: go clean -cache ran, $cache is $after MB after"
