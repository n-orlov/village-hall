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
# what it checks held (ci/shardmerge/alone/held.go). The test fails then only when it
# would have failed anyway. No other test fails. With GOTEST_SUBTESTS_STOP=1 too, a
# failing subtest ends where it does otherwise, for one that cannot go on. A
# failure at a place where the changed files know of no failing call is noted in the
# file GOTEST_SUBTESTS_FAILURES names, with the calls that led to it, for them to be
# changed again (ci/shardmerge/alone/learned.go).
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
change testing.go 'func tRunner(t *T, fn func(t *T)) {' 'func tRunner(t *T, fn func(t *T)) { t.common.runs();'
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

// failuresTo is the file for the failures that the changed files do not know of.
var failuresTo = taken("GOTEST_SUBTESTS_FAILURES")

// cameTo are the lines of the file of what earlier runs noted, of which those
// that name a check tell that it was come to.
var cameTo = func() map[string]bool {
	said, _ := os.ReadFile(taken("GOTEST_SUBTESTS_REACHED"))
	lines := map[string]bool{}
	for _, line := range strings.Split(string(said), "\n") {
		lines[line] = true
	}
	return lines
}()

func taken(name string) string {
	value := os.Getenv(name)
	os.Unsetenv(name)
	return value
}

// below: the test of this name is a subtest under the judged one.
func below(name string) bool { return judged != "" && strings.HasPrefix(name, judged+"/") }

// spared: the failure is not of the judged test, so it is none. In a subtest under
// it no check that is known failed, or it would have held: what the subtest does
// from here on is not what a passing one does.
func (c *common) spared() bool {
	if judged == "" {
		return false
	}
	if c.name == judged {
		noteFailure()
		return false
	}
	if below(c.name) {
		noteFailure()
		doubtWhole(c.name, panicking())
	}
	return true
}

// goesOn: a subtest that fails does not end. One that ends the judged test, which
// fails the subtest too, ends itself only.
func (c *common) goesOn() bool {
	if judged == "" {
		return false
	}
	if sub := runsHere(); c.name == judged && sub != nil && below(sub.name) {
		noteFailure()
		leave(sub.name)
	}
	if !below(c.name) {
		return false
	}
	c.spared()
	return !stopping
}

// leave ends a subtest, as one that passes.
func leave(name string) {
	doubtWhole(name, false)
	checks.mu.Lock()
	if checks.left == nil {
		checks.left = map[string]bool{}
	}
	checks.left[name] = true
	checks.mu.Unlock()
	runtime.Goexit()
}

// runners are the tests, by the goroutine that runs them.
var runners sync.Map

func (c *common) runs() {
	if judged != "" {
		runners.Store(goroutine(), c)
	}
}

// goroutine is the number of this one.
func goroutine() string {
	said := make([]byte, 64)
	return strings.Fields(string(said[:runtime.Stack(said, false)]))[1]
}

// runsHere is the test whose goroutine this is, or was started by, nil when that is
// not known.
func runsHere() *common {
	own := goroutine()
	if c, ok := runners.Load(own); ok {
		return c.(*common)
	}
	said := make([]byte, 1<<20)
	said = said[:runtime.Stack(said, false)]
	_, by, _ := strings.Cut(string(said[max(0, strings.LastIndex(string(said), "\ncreated by ")):]), " in goroutine ")
	by, _, _ = strings.Cut(by, "\n")
	c, ok := runners.Load(by)
	if !ok {
		return nil
	}
	runners.Store(own, c)
	return c.(*common)
}

// subject is the test that a changed file means by t, which is nil where it has no
// name for it: then it is the one that runs there. nil: it is none.
func subject(t any) interface {
	Name() string
	Fail()
} {
	if t == nil {
		if c := runsHere(); c != nil {
			return c
		}
		return nil
	}
	c, _ := t.(interface {
		Name() string
		Fail()
	})
	return c
}

// place is what the changed files know of a function: where it is, what it may
// leave in doubt when it fails, and all that it writes for others to see. A file's own calls that fail are in decided, those
// that a function makes whenever it runs in always.
type place struct {
	from, to int
	doubts   []int
	all      []int
}

var places = map[string][]place{}
var decided, always = map[string][]int{}, map[string][]int{}

// AloneFile notes the lines of a file with a call that fails a test.
func AloneFile(file string, byCondition, byAny []int) bool {
	decided[file], always[file] = byCondition, byAny
	return true
}

// AloneWhole notes what the function on these lines leaves in doubt when a test
// fails in it, and all it writes. Without lines it is so for any.
func AloneWhole(file string, from, to int, doubts, all []int) bool {
	places[file] = append(places[file], place{from, to, doubts, all})
	return true
}

// calls are the frames of the running test's code, the innermost first, a
// panicking function's among them.
func calls() []runtime.Frame {
	pcs := make([]uintptr, 1000)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs)])
	var all []runtime.Frame
	for {
		frame, more := frames.Next()
		if name := frame.Function; !strings.HasPrefix(name, "testing.") && !strings.HasPrefix(name, "runtime.") && name != "" {
			all = append(all, frame)
		}
		if !more {
			return all
		}
	}
}

// panicking: a deferred function runs here because of a panic.
func panicking() bool {
	pcs := make([]uintptr, 1000)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs)])
	for {
		frame, more := frames.Next()
		if frame.Function == "runtime.gopanic" {
			return true
		}
		if !more {
			return false
		}
	}
}

// noteFailure writes down the calls that led to a failure, when the changed files
// do not know what it hangs on.
func noteFailure() {
	stack := calls()
	unknown := false
	for i, frame := range stack {
		_, ours := decided[frame.File]
		if !ours || slices.Contains(decided[frame.File], frame.Line) {
			break
		}
		if !slices.Contains(always[frame.File], frame.Line) {
			unknown, stack = true, stack[:min(len(stack), i+10)]
			break
		}
	}
	if !unknown {
		return
	}
	var line []string
	for _, frame := range stack {
		line = append(line, fmt.Sprintf("%s:%d", frame.File, frame.Line))
	}
	note(strings.Join(line, "\t"))
}

// note writes a line for the run after this one.
func note(line string) {
	if failuresTo == "" {
		return
	}
	file, err := os.OpenFile(failuresTo, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer file.Close()
	fmt.Fprintln(file, line)
}

// checks is what the checks of the subtests came to in the judged run.
var checks struct {
	mu      sync.Mutex
	failed  bool         // one did not hold
	doubted map[int]bool // the variables whose value nobody knows, by number
	stuck   map[int]string // those that this test, which failed, does not settle
	since   map[string]time.Time
	given   map[string]int  // how often a check of what a function was given did not hold, by test
	before  map[string]int  // the same before a call, by place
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

// doubtWhole: a subtest did not go through its code as one that passes. What the
// functions it is in may write is in doubt, whatever it still writes.
// One that panicked may have done so anywhere, so that is all they write.
func doubtWhole(name string, panicked bool) {
	var numbers []int
	for file := range places {
		for _, p := range places[file] {
			if p.to == 0 {
				numbers = append(numbers, p.doubts...)
			}
		}
	}
	for _, frame := range calls() {
		var in []int
		lines := 0
		for _, p := range places[frame.File] {
			if p.from > frame.Line || p.to < frame.Line || lines != 0 && p.to-p.from >= lines {
				continue
			}
			if size := p.to - p.from + 1; size != lines {
				in, lines = nil, size
			}
			in = append(in, p.doubts...)
			if panicked {
				in = append(in, p.all...)
			}
		}
		numbers = append(numbers, in...)
	}
	doubt(numbers...)
	checks.mu.Lock()
	defer checks.mu.Unlock()
	if checks.stuck == nil {
		checks.stuck = map[int]string{}
	}
	for _, n := range numbers {
		checks.stuck[n] = name
	}
}

// AloneHeld is what a check of the test t comes to: is, but in a subtest under the
// judged test want, with which it does not fail. Then what it looked at is in
// doubt. A check with a negative number looked at what its function was given.
func AloneHeld(t any, check int, want, is bool, doubts ...int) bool {
	if judged == "" {
		return is
	}
	test := subject(t)
	if test == nil || !below(test.Name()) {
		return is
	}
	if waited(test.Name(), check, is != want) {
		leave(test.Name())
	}
	if is == want {
		return is
	}
	doubt(doubts...)
	if check < 0 {
		checks.mu.Lock()
		if checks.given == nil {
			checks.given = map[string]int{}
		}
		checks.given[test.Name()]++
		checks.mu.Unlock()
	}
	if panicked := panicking(); panicked || stopping {
		doubtWhole(test.Name(), panicked)
	}
	return stopping && is || !stopping && want
}

// waited: the subtest comes to a check that failed again and again, as one does
// that waits for what never happens. It is ended.
func waited(name string, check int, fails bool) bool {
	checks.mu.Lock()
	defer checks.mu.Unlock()
	if checks.since == nil {
		checks.since = map[string]time.Time{}
	}
	if checks.left == nil {
		checks.left = map[string]bool{}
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

// AloneSettle has a variable of a subtest given the one value with which its
// check holds (ci/shardmerge/alone/determined.go), and it is no longer in doubt. What
// is given to go through is returned as it was.
func AloneSettle[A any](t any, through A, assign func() bool, numbers ...int) A {
	if settles(t) {
		if done, _ := assigned(assign); done {
			known(numbers)
		}
	}
	return through
}

// AloneLeft gives a variable what a statement of the judged test, or of a subtest
// under it, leaves it when the subtests pass, whatever that is made of.
func AloneLeft(assign func() bool, numbers ...int) {
	if c := runsHere(); judged == "" || c == nil || c.name != judged && !below(c.name) {
		return
	}
	if done, _ := assigned(assign); done {
		known(numbers)
	}
}

// AloneEarly is AloneSettle right after the variable was last written. When it was
// another value, what came with it is in doubt.
func AloneEarly(t any, assign func() bool, numbers []int, companions ...int) {
	if !settles(t) {
		return
	}
	done, another := assigned(assign)
	if another {
		doubt(companions...)
	}
	if done {
		known(numbers)
	}
}

// AloneReached is AloneSettle where the run is not sure to come to the check from
// where the variable was written: when it was another value, it says for a next
// run that the check was come to.
func AloneReached[A any](t any, check string, through A, assign func() bool, numbers ...int) A {
	if settles(t) {
		done, another := assigned(assign)
		if done {
			known(numbers)
		}
		if another {
			note("reached\t" + check)
		}
	}
	return through
}

// AloneLater is AloneEarly in a run after one that came to the check.
func AloneLater(t any, check string, assign func() bool, numbers []int, companions ...int) {
	if cameTo["reached\t"+check] {
		AloneEarly(t, assign, numbers, companions...)
	}
}

// AloneTag is the tag of a switch of a subtest: the value that takes no case
// which fails. What the switch looked at is in doubt when it is another.
func AloneTag[T comparable](t any, check string, tag T, assign func() bool, value T, numbers []int, doubts ...int) T {
	if !settles(t) || tag == value {
		return tag
	}
	if done, _ := assigned(assign); !done {
		return tag
	}
	doubt(doubts...)
	known(numbers)
	note("reached\t" + check)
	return value
}

// assigned calls it: not done when what it writes into is not there.
func assigned(assign func() bool) (done, another bool) {
	defer func() { done = recover() == nil }()
	another = assign()
	return
}

// settles: this is a subtest of the judged test, and it goes on past its checks.
func settles(t any) bool {
	if judged == "" || stopping {
		return false
	}
	test := subject(t)
	return test != nil && below(test.Name())
}

func known(numbers []int) {
	checks.mu.Lock()
	defer checks.mu.Unlock()
	for _, n := range numbers {
		setDoubt(n, false)
	}
}

// AloneStray: the test fails here by no check that could be held.
func AloneStray(t any) {
	if test := subject(t); judged != "" && test != nil && below(test.Name()) {
		doubtWhole(test.Name(), panicking())
	}
}

// AloneCalls notes that a function which the source does not name is about to be
// called at the place of this number, and AloneFailed tells whether a check of what
// it was given did not hold since.
func AloneCalls(place int) bool {
	at := calledAt(place)
	checks.mu.Lock()
	defer checks.mu.Unlock()
	if checks.before == nil {
		checks.before = map[string]int{}
	}
	checks.before[at.place] = checks.given[at.test]
	return true
}

func AloneFailed(place int) bool {
	at := calledAt(place)
	checks.mu.Lock()
	defer checks.mu.Unlock()
	return checks.given[at.test] > checks.before[at.place]
}

func calledAt(place int) struct{ test, place string } {
	name := ""
	if c := runsHere(); c != nil {
		name = c.name
	}
	return struct{ test, place string }{name, fmt.Sprintf("%s %s %d", name, goroutine(), place)}
}

// AloneFails: the judged test comes to a failing call here, whose message is made
// of a value in doubt.
func AloneFails(t any) {
	if test := subject(t); judged != "" && test != nil && test.Name() == judged {
		test.Fail()
	}
}

// AloneGiven notes whether a variable is in doubt with what it was given last.
func AloneGiven(number int, doubted bool) bool {
	checks.mu.Lock()
	by := checks.stuck[number]
	checks.mu.Unlock()
	if by != "" && !doubted {
		if c := runsHere(); c != nil && c.name == by {
			return doubted
		}
	}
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
	if !doubted {
		return false
	}
	test := subject(t)
	return test != nil && test.Name() == judged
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
		doubtWhole(t.name, false)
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

// report is the line ci/shardmerge/alone/propagated.go reads, as a format.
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
