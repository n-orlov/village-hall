#!/bin/sh
# ci/go-test-names.sh <dir> — writes <dir>/overlay.json for `go test
# -overlay=`, under which the report of a run tells each failed test from the
# others. The overlay is the toolchain's own testing package with two changes.
#
# A "/" in a subtest's name is a level of the test tree and nothing else. Go
# joins a subtest's name to its parent's with "/", and takes a "/" of the name
# itself for one more: the subtest "a/b" then reads like the subtest "b" of "a",
# in the report and to -run and -skip. In each name given to t.Run a "~" is
# written "~~" and a "/" is written "~s".
#
# A test that failed by a call of its own as well as through a subtest says so,
# on the line after its "--- FAIL:". Go fails the parents of a failed test with
# it and keeps no trace of which of them failed anyway.
#
# ci/shard.sh runs a go shard under the overlay, the first time and for a second
# opinion (docs/ci.md "The second opinion").
set -eu

[ $# -eq 1 ] || {
    echo "usage: ci/go-test-names.sh <dir>" >&2
    exit 2
}
# A .go file in the checkout would be taken for a package of the module, so <dir>
# is one outside it.
mkdir -p "$1"
dir=$(cd "$1" && pwd)
source=$(go env GOROOT)/src/testing

# change <file> <old> <new>: <old> is there once, on one line, and becomes <new>.
change() {
    if [ "$(grep -cF "$2" "$dir/$1")" != 1 ]; then
        echo "ci/go-test-names.sh: $source/$1 no longer has the one line with: $2" >&2
        exit 1
    fi
    old=$(printf '%s\n' "$2" | sed 's/[][\.*^$|]/\\&/g')
    new=$(printf '%s\n' "$3" | sed 's/[\&|]/\\&/g')
    sed "s|$old|$new|" "$dir/$1" > "$dir/changed"
    mv "$dir/changed" "$dir/$1"
}

for file in match.go testing.go fuzz.go; do
    cat "$source/$file" > "$dir/$file"
done

change match.go 'm.unique(c.name, rewrite(subname))' \
    'm.unique(c.name, strings.NewReplacer("~", "~~", "/", "~s").Replace(rewrite(subname)))'

# Fail is what every failure of a test's own ends in (Error, Fatal, a data race,
# a cleanup's); from here on it reaches the parents as fail. A synctest bubble is
# the test itself, not a subtest of it.
change testing.go 'type common struct {' 'type common struct { failedItself, failedThroughSub atomic.Bool;'
change testing.go 'func (c *common) Fail() {' 'func (c *common) Fail() { c.failedItself.Store(true); c.fail() }; func (c *common) fail() {'
change testing.go 'c.parent.Fail()' \
    'if c.isSynctest { c.parent.Fail() } else { c.parent.failedThroughSub.Store(true); c.parent.fail() }'
# ci/shardmerge/second.go reads this line.
change testing.go 'func (t *T) report() {' \
    'func (c *common) failedBoth() string { if c.failedItself.Load() && c.failedThroughSub.Load() { return "    failed by itself too, not only through a subtest\n" }; return "" }; func (t *T) report() {'
change testing.go 't.flushToParent(t.name, format, "FAIL", t.name, dstr)' \
    't.flushToParent(t.name, format+t.failedBoth(), "FAIL", t.name, dstr)'
change fuzz.go 'f.flushToParent(f.name, format, "FAIL", f.name, dstr)' \
    'f.flushToParent(f.name, format+f.failedBoth(), "FAIL", f.name, dstr)'

printf '{"Replace": {"%s": "%s", "%s": "%s", "%s": "%s"}}\n' \
    "$source/match.go" "$dir/match.go" "$source/testing.go" "$dir/testing.go" "$source/fuzz.go" "$dir/fuzz.go" \
    > "$dir/overlay.json"
