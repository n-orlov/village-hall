#!/bin/sh
# ci/race-probe.sh -- whether this node can run a binary built with -race. On a
# kernel whose address space the race detector does not support (some arm64
# phones) such a binary ends before its first line, and a unit that finds out
# from its tests has compiled them for minutes first.
#
#   ci/run.sh ci/race-probe.sh
#
# Exit 1, with the detector's own line printed: it cannot. Exit 0: it can, or the
# probe ended for some other reason, which the unit's own tests then show.
set -eu

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
printf 'package main\n\nfunc main() {}\n' >"$tmp/main.go"
if go build -race -o "$tmp/probe" "$tmp/main.go" && "$tmp/probe" >"$tmp/out" 2>&1; then
    echo "ci/race-probe.sh: the race detector runs here"
    exit 0
fi
[ ! -f "$tmp/out" ] || cat "$tmp/out"
if [ -f "$tmp/out" ] && grep -q 'ThreadSanitizer: unsupported VMA range' "$tmp/out"; then
    echo "ci/race-probe.sh: the race detector cannot run on this node's kernel" >&2
    exit 1
fi
echo "ci/race-probe.sh: the probe failed for another reason; the unit's tests decide" >&2
