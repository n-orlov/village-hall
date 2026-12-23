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
# A test that failed by a call of its own as well as through a subtest says so on
# the line after its "--- FAIL:". Go fails the parents of a failed test with it and
# keeps no trace of which of them made a failing call too. Whether that call was
# made because a subtest had failed is judged by one more run.
#
# With GOTEST_SUBTESTS_ALONE=<name of a test> the run is that of the test had the
# subtests under it passed: what they fail by does nothing, and each goes on as if
# what it checks held (ci/shardmerge/held.go). The test fails then only when it
# would have failed anyway. No other test fails. With GOTEST_SUBTESTS_STOP=1 too, a
# failing subtest ends where it does otherwise, for one that cannot go on.
# ci/go-test-alone.sh runs the failed parents of a failed shard that way.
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
change testing.go 'type common struct {' 'type common struct { ways waysFailed;'
change testing.go 'func (c *common) Fail() {' \
    'func (c *common) Fail() { if c.spared() { return }; c.noteFailing(); c.fail() }; func (c *common) fail() {'
change testing.go 'c.checkFuzzFn("FailNow")' 'if c.goesOn() { return }; c.checkFuzzFn("FailNow")'
change testing.go 'err := recover()' 'err := t.recovered(recover())'
change testing.go 'c.parent.Fail()' 'c.parent.fail()'
change testing.go 'return !t.failed' 'return judged != "" || !t.failed'
change testing.go 't.flushToParent(t.name, format, "FAIL", t.name, dstr)' \
    't.flushToParent(t.name, format+t.ways.report(), "FAIL", t.name, dstr)'
change fuzz.go 'f.flushToParent(f.name, format, "FAIL", f.name, dstr)' \
    'f.flushToParent(f.name, format+f.ways.report(), "FAIL", f.name, dstr)'
cat > "$dir/waysfailed.go" << 'EOF'
package testing

import (
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

// judged is the test whose run is made as if the subtests under it passed, "" in
// any other run. The variables are not passed on to what a test starts.
var judged, stopping = taken("GOTEST_SUBTESTS_ALONE"), taken("GOTEST_SUBTESTS_STOP") == "1"

func taken(name string) string {
	value := os.Getenv(name)
	os.Unsetenv(name)
	return value
}

// below: the test of this name is a subtest under the judged one.
func below(name string) bool { return judged != "" && strings.HasPrefix(name, judged+"/") }

// spared: the failure is not of the judged test, so it is none. One by the code
// of another module left the subtest what no check of the checkout asked for.
func (c *common) spared() bool {
	if judged == "" || c.name == judged {
		return false
	}
	if below(c.name) && strings.Contains(failingFile(), "@") {
		doubtWhole()
	}
	return true
}

// goesOn: a subtest that fails does not end.
func (c *common) goesOn() bool {
	if below(c.name) && stopping {
		doubtWhole()
	}
	return below(c.name) && !stopping
}

// checks is what the checks of the subtests came to in the judged run.
var checks struct {
	mu      sync.Mutex
	failed  bool         // one did not hold
	doubted map[int]bool // the variables whose value nobody knows, by number
	whole   []int        // those that a subtest which does not go to its end leaves so
	since   map[string]time.Time
	left    map[string]bool // subtests that were ended in a loop
}

// doubt puts variables in doubt after a check that did not hold.
func doubt(numbers ...int) {
	checks.mu.Lock()
	defer checks.mu.Unlock()
	checks.failed = true
	for _, n := range numbers {
		setDoubt(n, true)
	}
}

func setDoubt(number int, doubted bool) {
	if checks.doubted == nil {
		checks.doubted = map[int]bool{}
	}
	checks.doubted[number] = doubted
}

// doubtWhole: a subtest did not go through its code as one that passes.
func doubtWhole() { doubt(checks.whole...) }

// AloneWhole notes what a subtest that does not go to its end leaves in doubt.
func AloneWhole(numbers ...int) bool {
	checks.whole = append(checks.whole, numbers...)
	return true
}

// AloneHeld is what a check of the test t comes to: is, but in a subtest under the
// judged test want, with which it does not fail. Then what it looked at is in
// doubt.
func AloneHeld(t any, check int, want, is bool, doubts ...int) bool {
	if judged == "" {
		return is
	}
	named, ok := t.(interface{ Name() string })
	if ok && !below(named.Name()) {
		return is
	}
	if ok && waited(named.Name(), check, is != want) {
		doubtWhole()
		runtime.Goexit()
	}
	if is == want {
		return is
	}
	doubt(doubts...)
	if !ok || stopping {
		doubtWhole()
		return is
	}
	return want
}

// waited: the subtest comes to a check that failed again and again, as one does
// that waits for what never happens. It is ended.
func waited(name string, check int, fails bool) bool {
	checks.mu.Lock()
	defer checks.mu.Unlock()
	if checks.since == nil {
		checks.since, checks.left = map[string]time.Time{}, map[string]bool{}
	}
	key := fmt.Sprintf("%s %d", name, check)
	since := checks.since[key]
	if since.IsZero() {
		if fails {
			checks.since[key] = time.Now()
		}
		return false
	}
	checks.left[name] = checks.left[name] || time.Since(since) > 5*time.Second
	return checks.left[name]
}

// AloneStray: the test fails here by no check that could be held.
func AloneStray(t any) {
	if named, ok := t.(interface{ Name() string }); judged != "" && (!ok || below(named.Name())) {
		doubtWhole()
	}
}

// AloneFails: the judged test comes to a failing call here, whose message is made
// of a value in doubt.
func AloneFails(t any) {
	if test, ok := t.(interface {
		Name() string
		Fail()
	}); ok && judged != "" && test.Name() == judged {
		test.Fail()
	}
}

// AloneGiven notes whether a variable is in doubt with what it was given last.
func AloneGiven(number int, doubted bool) bool {
	checks.mu.Lock()
	defer checks.mu.Unlock()
	if doubted || checks.doubted[number] {
		setDoubt(number, doubted)
	}
	return doubted
}

// AloneAlso puts more variables in doubt.
func AloneAlso(doubted bool, numbers ...int) bool {
	if doubted {
		doubt(numbers...)
	}
	return doubted
}

// AloneDoubted: one of the variables is in doubt.
func AloneDoubted(numbers ...int) bool {
	checks.mu.Lock()
	defer checks.mu.Unlock()
	return slices.ContainsFunc(numbers, func(n int) bool { return checks.doubted[n] })
}

// AloneSpared: the judged test would fail for a value in doubt.
func AloneSpared(t any, doubted bool) bool {
	named, ok := t.(interface{ Name() string })
	return doubted && ok && named.Name() == judged
}

// AloneSide is a side of a condition, or the guess when it is in doubt.
func AloneSide(is, guess, doubted bool) bool { return doubted && guess || !doubted && is }

// AloneArgument is the argument. What else is noted with it is noted after it was
// worked out, and before it is used.
func AloneArgument[T any](argument T, _ ...bool) T { return argument }

// AloneAfter has something noted before a condition is worked out.
func AloneAfter(...bool) func(bool) bool { return func(is bool) bool { return is } }

// recovered is a test's panic. A subtest may panic because it went on past a
// check that did not hold: it ends there. So may the judged test, once it failed.
func (t *T) recovered(err any) any {
	if !below(t.name) && (judged == "" || t.name != judged || !t.failed) {
		return err
	}
	checks.mu.Lock()
	left, held := checks.left[t.name], checks.failed
	checks.mu.Unlock()
	if left || err != nil && held {
		doubtWhole()
		t.mu.Lock()
		t.finished = true
		t.mu.Unlock()
		return nil
	}
	return err
}

// waysFailed says how a test failed.
type waysFailed struct {
	mu      sync.Mutex
	raced   bool // by a data race, which no call of the test reports
	called  bool // by a failing call on the test itself
	through bool // through a subtest
}

func (w *waysFailed) note(way *bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	*way = true
}

// noteFailing keeps a failing call on c. A synctest bubble is the test itself,
// not a subtest of it.
func (c *common) noteFailing() {
	for c.isSynctest {
		c = c.parent
	}
	if failingFile() == "" {
		c.ways.note(&c.ways.raced)
	} else {
		c.ways.note(&c.ways.called)
	}
	for p := c.parent; p != nil; p = p.parent {
		p.ways.note(&p.ways.through)
	}
}

// report is the line ci/shardmerge/propagated.go reads, as a format.
func (w *waysFailed) report() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	switch {
	case !w.through && judged == "":
	case w.raced:
		return "    failed by a data race of its own\n"
	case w.called:
		return "    failed by a call of its own\n"
	}
	return ""
}

// failingFile is the file with the failing call, "" when this package makes it
// itself: for a data race, which t.Failed looks for too.
func failingFile() string {
	pcs := make([]uintptr, 1000)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(3, pcs)])
	method := ""
	for {
		frame, more := frames.Next()
		name := frame.Function
		if !more || strings.HasPrefix(name, "testing.tRunner") || strings.HasPrefix(name, "testing.fRunner") ||
			name == "runtime.Goexit" || name == "runtime.gopanic" {
			return ""
		}
		switch {
		case strings.HasPrefix(name, "runtime."):
		case !strings.HasPrefix(name, "testing."):
			if method == "Failed" {
				return ""
			}
			return frame.File
		default:
			method = name[strings.LastIndex(name, ".")+1:]
		}
	}
}
EOF

printf '{"Replace": {"%s": "%s", "%s": "%s", "%s": "%s", "%s": "%s"}}\n' \
    "$source/match.go" "$dir/match.go" "$source/testing.go" "$dir/testing.go" "$source/fuzz.go" "$dir/fuzz.go" \
    "$source/waysfailed.go" "$dir/waysfailed.go" > "$dir/overlay.json"
