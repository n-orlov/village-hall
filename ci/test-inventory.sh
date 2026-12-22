#!/bin/sh
# ci/test-inventory.sh — write the tests the checked-out commit holds, as
# counted names, without running one and without reading the shard plan
# (docs/ci.md "The same tests as the commit"):
#
#   ci/run.sh ci/test-inventory.sh [-C <checkout>] <out file>
#
# -C lists another checkout with this one's tool. BOARD_CI_GO_EXTRA_FLAGS with
# -race (the nightly) lists the Go tests of a race build. It runs `npm ci` in
# the checkout's e2e/ and web/: Playwright and Vitest list their own tests.
# Exit 0: written. 2: the tests could not be listed.
set -eu

usage() {
    echo "usage: ci/test-inventory.sh [-C <checkout>] <out file>" >&2
    exit 2
}

repo=.
if [ "${1:-}" = -C ]; then
    [ $# -ge 2 ] || usage
    repo=$2
    shift 2
fi
[ $# -eq 1 ] || usage
repo=$(cd "$repo" && pwd)
out=$(cd "$(dirname "$1")" && pwd)/$(basename "$1")
cd "$(dirname "$0")/.."

race=
case " ${BOARD_CI_GO_EXTRA_FLAGS:-} " in
    *' -race '*) race=-race ;;
esac

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
rm -f "$out"

# The listings' own output goes to stderr; their results are files.
(
    cd "$repo/e2e"
    npm ci --no-audit --no-fund
    PLAYWRIGHT_JUNIT_OUTPUT_NAME="$tmp/playwright.xml" E2E_RUN_DIR="$tmp/e2e" \
        npx playwright test --list --reporter=junit
    cd "$repo/web"
    npm ci --no-audit --no-fund
    # Vitest's own default reads the sources, where a test.each row has no name
    # yet: --no-staticParse collects the files as a run does.
    npx vitest list --no-staticParse --json="$tmp/vitest.json"
) >&2 || {
    echo "ci/test-inventory.sh: Playwright or Vitest could not list its tests" >&2
    exit 2
}

# shellcheck disable=SC2086 # race is one flag or nothing
sh ci/goexec.sh ./ci/testinventory -repo "$repo" $race \
    -playwright "$tmp/playwright.xml" -vitest "$tmp/vitest.json" -out "$out" || exit 2
