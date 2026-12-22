#!/bin/sh
# ci/go-test-names.sh <dir> — writes <dir>/overlay.json for `go test
# -overlay=`, under which a "/" in a subtest's name is a level of the test tree
# and nothing else.
#
# Go joins a subtest's name to its parent's with "/", and takes a "/" of the
# name itself for one more: the subtest "a/b" then reads like the subtest "b" of
# "a", in the report and to -run and -skip. The overlay is the toolchain's own
# testing package with one call changed: in each name given to t.Run a "~" is
# written "~~" and a "/" is written "~s". ci/shard.sh runs a go shard under it,
# the first time and for a second opinion (docs/ci.md "The second opinion").
set -eu

[ $# -eq 1 ] || {
    echo "usage: ci/go-test-names.sh <dir>" >&2
    exit 2
}
# A .go file in the checkout would be taken for a package of the module, so <dir>
# is one outside it.
source=$(go env GOROOT)/src/testing/match.go
call='m.unique(c.name, rewrite(subname))'
if [ "$(grep -cF "$call" "$source")" != 1 ]; then
    echo "ci/go-test-names.sh: $source no longer names a subtest by $call" >&2
    exit 1
fi
mkdir -p "$1"
dir=$(cd "$1" && pwd)
sed 's|m\.unique(c\.name, rewrite(subname))|m.unique(c.name, strings.NewReplacer("~", "~~", "/", "~s").Replace(rewrite(subname)))|' \
    "$source" > "$dir/match.go"
printf '{"Replace": {"%s": "%s"}}\n' "$source" "$dir/match.go" > "$dir/overlay.json"
