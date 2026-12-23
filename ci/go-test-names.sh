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
# A test that failed by a call of its own as well as through a subtest says how,
# on the lines after its "--- FAIL:". Go fails the parents of a failed test with
# it and keeps no trace of which of them failed anyway. The lines give the stack of
# each such call, and of each place where the test or a subtest under it failed
# or was told of a failure; ci/shardmerge/propagated.go judges from them and the
# source whether a call was made because a subtest had failed.
#
# With GOTEST_SUBTESTS_ALONE=1 a subtest's failure does not reach its parent: a
# parent that fails then would have failed had its subtests passed, and prints the
# stacks of its failing calls. ci/shard.sh runs the failed parents of a failed
# shard once more that way, for ci/shardmerge to judge them by.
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
# a cleanup's); from here on it reaches the parents as fail.
change testing.go 'type common struct {' 'type common struct { stacks failureStacks;'
change testing.go 'func (c *common) Fail() {' 'func (c *common) Fail() { c.noteFailing(); c.fail() }; func (c *common) fail() {'
change testing.go 'c.parent.Fail()' 'c.failParent()'
change testing.go 'return !t.failed' 'return subtestsAlone || !t.noteResult(t.failed, "Run", t.parent)'
change testing.go 'return c.failed' 'return c.noteResult(c.failed, "Failed", c)'
change testing.go 't.flushToParent(t.name, format, "FAIL", t.name, dstr)' \
    't.flushToParent(t.name, format+t.stacks.report(), "FAIL", t.name, dstr)'
change fuzz.go 'f.flushToParent(f.name, format, "FAIL", f.name, dstr)' \
    'f.flushToParent(f.name, format+f.stacks.report(), "FAIL", f.name, dstr)'
cat > "$dir/failurestacks.go" << 'EOF'
package testing

import (
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
)

// subtestsAlone: a subtest's failure stays its own. Its parent is not failed by
// it, t.Run returns true and t.Failed says nothing of it, so that a parent fails
// only when it would have failed had its subtests passed. The variable is not
// passed on to what a test starts.
var subtestsAlone = func() bool {
	const name = "GOTEST_SUBTESTS_ALONE"
	on := os.Getenv(name) == "1"
	os.Unsetenv(name)
	return on
}()

// failParent passes a failure on. A synctest bubble is the test itself.
func (c *common) failParent() {
	if !subtestsAlone || c.isSynctest {
		c.parent.fail()
	}
}

// failureStacks says how a test failed, each stack once.
type failureStacks struct {
	mu       sync.Mutex
	itself   bool     // by a call no code of the test made: a data race
	through  bool     // through a subtest
	own      []string // the failing calls on the test itself
	subtests []string // those on a subtest under it, at any depth
	told     []string // where the test, or one under it, was told of a failure
}

func (s *failureStacks) add(list *[]string, stack string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !slices.Contains(*list, stack) {
		*list = append(*list, stack)
	}
}

// noteFailing keeps a failing call on c. A synctest bubble is the test itself,
// not a subtest of it.
func (c *common) noteFailing() {
	for c.isSynctest {
		c = c.parent
	}
	stack := userStack("Fail")
	// t.Failed looks for data races too.
	if race := stack == "" || strings.HasSuffix(stack, " > Failed"); race {
		c.stacks.mu.Lock()
		c.stacks.itself = true
		c.stacks.mu.Unlock()
		stack = ""
	} else {
		c.stacks.add(&c.stacks.own, stack)
	}
	for p := c.parent; p != nil; p = p.parent {
		p.stacks.mu.Lock()
		p.stacks.through = true
		p.stacks.mu.Unlock()
		if stack != "" {
			p.stacks.add(&p.stacks.subtests, stack)
		}
	}
}

// noteResult keeps where a test was told of a failure.
func (c *common) noteResult(failed bool, method string, told *common) bool {
	if !failed {
		return false
	}
	if stack := userStack(method); stack != "" {
		for p := told; p != nil; p = p.parent {
			p.stacks.add(&p.stacks.told, stack)
		}
	}
	return true
}

// report is the lines ci/shardmerge/propagated.go reads, as a format.
func (s *failureStacks) report() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.own) == 0 && !s.itself || !s.through && !subtestsAlone {
		return ""
	}
	if s.itself {
		return "    failed by itself too, not only through a subtest\n"
	}
	var b strings.Builder
	for _, list := range []struct {
		say    string
		stacks []string
	}{{"failing call", s.own}, {"failing call of a subtest", s.subtests}, {"told of a failure", s.told}} {
		for _, stack := range list.stacks {
			fmt.Fprintf(&b, "    %s: %s\n", list.say, strings.ReplaceAll(stack, "%", "%%"))
		}
	}
	return b.String()
}

// userStack is the calls that led to the method of this package, outermost
// first, "<function> <file>:<line>" each, and the method's name; "" for a call
// that this package makes itself. It starts where the test, the cleanup or the
// deferred function does.
func userStack(method string) string {
	pcs := make([]uintptr, 1000)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(3, pcs)])
	var calls []string
	for {
		frame, more := frames.Next()
		name := frame.Function
		if strings.HasPrefix(name, "testing.tRunner") || strings.HasPrefix(name, "testing.fRunner") ||
			name == "runtime.Goexit" || name == "runtime.gopanic" {
			break
		}
		switch {
		case strings.HasPrefix(name, "runtime."):
		case !strings.HasPrefix(name, "testing."):
			calls = append(calls, fmt.Sprintf("%s %s:%d", name, frame.File, frame.Line))
		case len(calls) == 0:
			method = name[strings.LastIndex(name, ".")+1:]
		}
		if !more {
			break
		}
	}
	if len(calls) == 0 {
		return ""
	}
	slices.Reverse(calls)
	return strings.Join(append(calls, method), " > ")
}
EOF

printf '{"Replace": {"%s": "%s", "%s": "%s", "%s": "%s", "%s": "%s"}}\n' \
    "$source/match.go" "$dir/match.go" "$source/testing.go" "$dir/testing.go" "$source/fuzz.go" "$dir/fuzz.go" \
    "$source/failurestacks.go" "$dir/failurestacks.go" > "$dir/overlay.json"
