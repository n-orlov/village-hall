// Package a holds tests that fail by a call of their own as well as through a
// subtest. TestPassedOn* make the call because a subtest failed, TestOwn* would
// have made it had every subtest passed (propagated_test.go).
package a

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"scratch/help"
)

var names = []string{"a", "b", "c"}

func fail(t *testing.T) { t.Error("no") }
func pass(*testing.T)   {}

// failsOn fails for one of the names.
func failsOn(bad string) func(*testing.T, string) {
	return func(t *testing.T, name string) {
		if name == bad {
			t.Error("no")
		}
	}
}

func compute() int { return 3 }

// ---- the result of t.Run

func TestPassedOnRunResult(t *testing.T) {
	if !t.Run("a", fail) {
		t.FailNow()
	}
}

func TestPassedOnRunResultWithMessage(t *testing.T) {
	if ok := t.Run("a", fail); !ok {
		t.Fatalf("the first step failed: %v", ok)
	}
}

func TestPassedOnRunResultLater(t *testing.T) {
	first := t.Run("a", fail)
	second := t.Run("b", pass)
	if compute() != 3 {
		t.Error("own, not made")
	}
	if first && second {
		return
	}
	t.Error("a step failed")
}

func TestPassedOnRunResultElse(t *testing.T) {
	if t.Run("a", fail) {
		t.Log("fine")
	} else {
		t.Fail()
	}
}

func TestPassedOnRunResultSwitch(t *testing.T) {
	switch {
	case !t.Run("a", fail):
		t.Error("a")
	case !t.Run("b", pass):
		t.Error("b")
	}
}

func TestPassedOnAccumulated(t *testing.T) {
	ok := true
	for _, name := range names {
		ok = t.Run(name, func(t *testing.T) { failsOn("b")(t, name) }) && ok
	}
	if !ok {
		t.FailNow()
	}
}

func TestPassedOnAccumulatedByBranch(t *testing.T) {
	failed := 0
	for _, name := range names {
		if !t.Run(name, func(t *testing.T) { failsOn("b")(t, name) }) {
			failed++
		}
	}
	if failed > 0 {
		t.Fatalf("%d failed", failed)
	}
}

func TestPassedOnAccumulatedInSlice(t *testing.T) {
	var failed []string
	for _, name := range names {
		if !t.Run(name, func(t *testing.T) { failsOn("b")(t, name) }) {
			failed = append(failed, name)
		}
	}
	if len(failed) != 0 {
		t.Fatal(strings.Join(failed, ", "))
	}
}

func TestPassedOnAccumulatedInMap(t *testing.T) {
	passed := map[string]bool{}
	for _, name := range names {
		passed[name] = t.Run(name, func(t *testing.T) { failsOn("b")(t, name) })
	}
	for _, name := range names {
		if !passed[name] {
			t.Error(name)
		}
	}
}

func TestPassedOnCountAfterBreak(t *testing.T) {
	done := 0
	for _, name := range names {
		if !t.Run(name, func(t *testing.T) { failsOn("b")(t, name) }) {
			break
		}
		done++
	}
	if done != len(names) {
		t.Fatalf("only %d", done)
	}
}

func TestPassedOnEachInLoop(t *testing.T) {
	for _, name := range names {
		if !t.Run(name, func(t *testing.T) { failsOn("b")(t, name) }) {
			t.Error(name)
		}
	}
}

func TestPassedOnMiddle(t *testing.T) {
	t.Run("PassedOn", func(t *testing.T) {
		if !t.Run("a", fail) {
			t.FailNow()
		}
	})
	if t.Failed() {
		t.FailNow()
	}
}

func TestPassedOnOneOfTwoReasons(t *testing.T) {
	if ok := t.Run("a", fail); !ok || compute() != 3 {
		t.Error("either")
	}
}

func TestPassedOnMultiline(t *testing.T) {
	ok := t.
		Run("a", fail)
	if !ok {
		t.Error(
			"no",
			ok,
		)
	}
}

// ---- t.Failed

func TestPassedOnFailed(t *testing.T) {
	t.Run("a", fail)
	if t.Failed() {
		t.FailNow()
	}
}

func TestPassedOnFailedDefer(t *testing.T) {
	defer func() {
		if t.Failed() {
			t.Error("see above")
		}
	}()
	t.Run("a", fail)
}

func TestPassedOnFailedCleanup(t *testing.T) {
	t.Cleanup(func() {
		if t.Failed() {
			t.Error("left as it is")
		}
	})
	t.Run("a", func(t *testing.T) { t.Parallel(); t.Error("no") })
}

func TestPassedOnCleanupMadeOnFailure(t *testing.T) {
	if !t.Run("a", fail) {
		t.Cleanup(func() { t.Error("no") })
	}
}

func TestPassedOnSubtestOnlyOnFailure(t *testing.T) {
	report := func(*testing.T) { t.Error("no") }
	if !t.Run("a", fail) {
		t.Run("report", report)
	}
}

func TestPassedOnFailedOfSubtest(t *testing.T) {
	t.Run("a", func(st *testing.T) {
		st.Error("no")
		if st.Failed() {
			t.Fail()
		}
	})
}

// ---- helpers

func must(t *testing.T, ok bool) {
	t.Helper()
	if !ok {
		t.Fatal("no")
	}
}

func check(t testing.TB, ok bool) {
	if !ok {
		t.Error("no")
	}
}

func step(t *testing.T, name string, f func(*testing.T)) {
	if !t.Run(name, f) {
		t.Fatalf("step %s failed", name)
	}
}

func runAll(t *testing.T, bad string) bool {
	ok := true
	for _, name := range names {
		if !t.Run(name, func(t *testing.T) { failsOn(bad)(t, name) }) {
			ok = false
		}
	}
	return ok
}

func runEarly(t *testing.T, f func(*testing.T)) error {
	if !t.Run("a", f) {
		return errors.New("failed")
	}
	return nil
}

type suite struct {
	*testing.T
	failed, other bool
	got           int
}

func (s *suite) run(name string, f func(*testing.T)) {
	if !s.Run(name, f) {
		s.failed = true
	}
}

func TestPassedOnToHelper(t *testing.T)       { must(t, t.Run("a", fail)) }
func TestPassedOnToHelperTB(t *testing.T)     { check(t, t.Run("a", fail)) }
func TestPassedOnToOtherPackage(t *testing.T) { help.Check(t, help.Run(t, "a")) }
func TestPassedOnByHelper(t *testing.T)       { step(t, "a", fail) }

func TestPassedOnFromHelper(t *testing.T) {
	if !runAll(t, "b") {
		t.FailNow()
	}
}

func TestPassedOnAsError(t *testing.T) {
	if err := runEarly(t, fail); err != nil {
		t.Fatal(err)
	}
}

func TestPassedOnInField(t *testing.T) {
	s := &suite{T: t}
	s.run("a", fail)
	s.run("b", pass)
	if s.failed {
		s.Fatal("a step failed")
	}
}

func TestPassedOnByGoroutine(t *testing.T) {
	var wg sync.WaitGroup
	if !t.Run("a", fail) {
		wg.Go(func() { t.Error("no") })
	}
	wg.Wait()
}

// ---- what a failing subtest did or left undone

func TestPassedOnVariable(t *testing.T) {
	var bad bool
	t.Run("a", func(t *testing.T) {
		if compute() == 3 {
			bad = true
			t.Error("no")
		}
	})
	if bad {
		t.Error("a went wrong")
	}
}

func TestPassedOnVariableNotSet(t *testing.T) {
	ok := false
	t.Run("a", func(t *testing.T) {
		if compute() == 3 {
			t.Fatal("no")
		}
		ok = true
	})
	if !ok {
		t.Error("a went wrong")
	}
}

func TestPassedOnVariableNotSetBehindHelper(t *testing.T) {
	var got []int
	t.Run("a", func(t *testing.T) {
		must(t, compute() == 4)
		got = append(got, compute())
	})
	if len(got) != 1 {
		t.Errorf("got %v", got)
	}
}

func TestPassedOnAtomic(t *testing.T) {
	var bad atomic.Bool
	t.Run("a", func(t *testing.T) {
		if compute() == 3 {
			t.Error("no")
			bad.Store(true)
		}
	})
	if bad.Load() {
		t.FailNow()
	}
}

func TestPassedOnByLiteral(t *testing.T) {
	var bad []string
	note := func(name string) { bad = append(bad, name) }
	for _, name := range names {
		if !t.Run(name, fail) {
			note(name)
		}
	}
	if slices.Contains(bad, "a") {
		t.Error(bad)
	}
}

// ---- the test's own

func TestOwnBefore(t *testing.T) {
	t.Error("own")
	t.Run("a", fail)
}

func TestOwnAfter(t *testing.T) {
	t.Run("a", fail)
	t.Error("own")
}

func TestOwnSilent(t *testing.T) {
	t.Run("a", fail)
	t.FailNow()
}

func TestOwnAfterResultLogged(t *testing.T) {
	ok := t.Run("a", fail)
	if !ok {
		t.Log("a failed")
	}
	if got := compute(); got != 4 {
		t.Errorf("got %d, and a passed: %v", got, ok)
	}
}

func TestOwnBesidePassedOn(t *testing.T) {
	if !t.Run("a", fail) {
		t.Error("a failed")
	}
	if compute() != 4 {
		t.Error("own")
	}
}

func TestOwnAfterFailedLogged(t *testing.T) {
	t.Run("a", fail)
	if t.Failed() {
		t.Log("see above")
	}
	if compute() != 4 {
		t.Error("own")
	}
}

func TestOwnOnPassedBranch(t *testing.T) {
	for _, name := range names {
		if !t.Run(name, func(t *testing.T) { failsOn("a")(t, name) }) {
			continue
		}
		got := compute()
		if name == "b" {
			got++
		}
		if got == 4 {
			t.Error("own")
		}
	}
}

func TestOwnInLoopThatStops(t *testing.T) {
	for i, name := range names {
		if i == 1 {
			t.Error("own")
		}
		if !t.Run(name, func(t *testing.T) { failsOn("c")(t, name) }) {
			return
		}
	}
}

func TestOwnUntilPassed(t *testing.T) {
	for _, name := range names {
		if compute() != 4 {
			t.Error("own")
		}
		if t.Run(name, func(t *testing.T) { failsOn("a")(t, name) }) {
			break
		}
	}
}

func TestOwnAfterLoopThatStops(t *testing.T) {
	for _, name := range names {
		if !t.Run(name, fail) {
			break
		}
	}
	if compute() != 4 {
		t.Error("own")
	}
}

func TestOwnGroupThatPassed(t *testing.T) {
	for _, group := range names {
		ok := true
		for _, name := range names {
			ok = t.Run(group+name, func(t *testing.T) { failsOn("aa")(t, group+name) }) && ok
		}
		if !ok {
			continue
		}
		if compute() != 4 {
			t.Error("own")
		}
	}
}

func TestOwnGroupThatPassedByCount(t *testing.T) {
	for _, group := range names {
		var failed []string
		for _, name := range names {
			if !t.Run(group+name, func(t *testing.T) { failsOn("aa")(t, group+name) }) {
				failed = append(failed, name)
			}
		}
		if len(failed) > 0 {
			continue
		}
		if compute() != 4 {
			t.Error("own")
		}
	}
}

func TestOwnThroughSameHelper(t *testing.T) {
	check(t, t.Run("a", fail))
	check(t, compute() == 4)
}

func TestOwnThroughHelperOfSubtest(t *testing.T) {
	t.Run("a", func(t *testing.T) { check(t, false) })
	check(t, compute() == 4)
}

func TestOwnBodyRunAlso(t *testing.T) {
	body := func(t *testing.T) {
		if compute() == 3 {
			t.Error("no")
		}
	}
	t.Run("a", body)
	body(t)
}

func TestOwnCleanup(t *testing.T) {
	t.Cleanup(func() {
		if compute() != 4 {
			t.Error("left over")
		}
	})
	t.Run("a", fail)
}

func TestOwnOtherVariable(t *testing.T) {
	var bad, other bool
	t.Run("a", func(t *testing.T) {
		other = compute() == 3
		if compute() == 3 {
			bad = true
			t.Error("no")
		}
	})
	if bad {
		t.Log("a went wrong")
	}
	if other {
		t.Error("own")
	}
}

func TestOwnVariableSetAgain(t *testing.T) {
	var err error
	t.Run("a", func(t *testing.T) {
		if compute() == 3 {
			err = errors.New("a")
			t.Error(err)
		}
	})
	err = errors.New("own")
	if err != nil {
		t.Error(err)
	}
}

func TestOwnOtherField(t *testing.T) {
	s := &suite{T: t, other: true, got: 3}
	s.run("a", fail)
	if s.other {
		s.Error("own")
	}
	if s.got != 4 {
		s.Error("own")
	}
}

func TestOwnAfterSubtestEnded(t *testing.T) {
	t.Run("a", func(t *testing.T) { must(t, false) })
	must(t, compute() == 4)
}

func TestOwnOnItsSubtestsWay(t *testing.T) {
	for _, name := range names {
		t.Run(name, func(st *testing.T) {
			if name == "a" {
				st.Fatal("no")
			}
			if name == "b" {
				t.Error("own")
			}
		})
	}
}

// ---- further shapes

func TestPassedOnThroughChannel(t *testing.T) {
	results := make(chan bool, len(names))
	for _, name := range names {
		results <- t.Run(name, func(t *testing.T) { failsOn("b")(t, name) })
	}
	close(results)
	for ok := range results {
		if !ok {
			t.Error("a step failed")
		}
	}
}

func TestPassedOnRunUntilPassed(t *testing.T) {
	for range names {
		if t.Run("a", fail) {
			return
		}
	}
	t.Fatal("never passed")
}

func TestPassedOnPointerToHelper(t *testing.T) {
	bad := false
	note := func(to *bool, ok bool) { *to = *to || !ok }
	note(&bad, t.Run("a", fail))
	if bad {
		t.Error("a went wrong")
	}
}

func TestPassedOnTwoResults(t *testing.T) {
	both := func() (bool, bool) { return t.Run("a", fail), t.Run("b", pass) }
	if a, b := both(); !a || !b {
		t.Error("a went wrong")
	}
}

func TestPassedOnJoinedErrors(t *testing.T) {
	var errs []error
	for _, name := range names {
		if err := runEarly(t, func(t *testing.T) { failsOn("b")(t, name) }); err != nil {
			errs = append(errs, err)
		}
	}
	if err := errors.Join(errs...); err != nil {
		t.Fatal(err)
	}
}

func TestPassedOnSubtestsTable(t *testing.T) {
	cases := []struct {
		name string
		ok   bool
	}{{name: "a"}, {name: "b"}}
	for i := range cases {
		cases[i].ok = t.Run(cases[i].name, fail)
	}
	for _, c := range cases {
		if !c.ok {
			t.Error(c.name)
		}
	}
}

func TestPassedOnMethodValue(t *testing.T) {
	run, stop := t.Run, t.FailNow
	if !run("a", fail) {
		stop()
	}
}

func TestPassedOnStringBuilder(t *testing.T) {
	var said strings.Builder
	for _, name := range names {
		if !t.Run(name, fail) {
			said.WriteString(name)
		}
	}
	if said.Len() > 0 {
		t.Error(said.String())
	}
}

func TestPassedOnDeeperSubtest(t *testing.T) {
	bad := false
	t.Run("a", func(t *testing.T) {
		t.Run("b", func(t *testing.T) {
			if compute() == 3 {
				bad = true
				t.Fatal("no")
			}
		})
	})
	if bad {
		t.Error("b went wrong")
	}
}

func TestOwnWhileFailedIsHeld(t *testing.T) {
	failed := !t.Run("a", fail)
	defer func() {
		if failed {
			t.Log("a failed")
		}
		if compute() != 4 {
			t.Error("own")
		}
	}()
}

func TestOwnGoroutine(t *testing.T) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		if compute() != 4 {
			t.Error("own")
		}
	}()
	t.Run("a", fail)
	<-done
}

func TestOwnTable(t *testing.T) {
	for _, c := range []struct{ got, want int }{{1, 1}, {compute(), 4}} {
		t.Run("case", fail)
		if c.got != c.want {
			t.Errorf("got %d", c.got)
		}
	}
}

func TestOwnServerDumpedOnFailure(t *testing.T) {
	s := &suite{T: t, got: 3}
	if !t.Run("a", fail) {
		dump(s)
	}
	if s.got != 4 {
		t.Error("own")
	}
}

func dump(s *suite) { s.Logf("%+v", s.got) }

func TestOwnUnderCondition(t *testing.T) {
	if t.Run("a", fail); compute() == 3 {
		switch got := compute(); got {
		case 4:
		default:
			t.Errorf("got %d", got)
		}
	}
}

func TestPassedOnTries(t *testing.T) {
	for _, group := range names {
		passed := false
		for range 2 {
			if t.Run(group, fail) {
				passed = true
				break
			}
		}
		if !passed {
			t.Errorf("%s never passed", group)
		}
	}
}

func TestPassedOnTriesInTurn(t *testing.T) {
groups:
	for _, group := range names {
		for range 2 {
			if t.Run(group, fail) {
				continue groups
			}
		}
		t.Errorf("%s never passed", group)
	}
}

func TestOwnAfterTries(t *testing.T) {
	for _, group := range names {
		for try := range 2 {
			if t.Run(group, func(t *testing.T) { failsOn("a")(t, group) }) {
				t.Log(try)
				break
			}
		}
		if compute() != 4 {
			t.Error("own")
		}
	}
}

type runner interface{ step(string) bool }

func (s *suite) step(name string) bool {
	return s.Run(name, func(t *testing.T) { failsOn("a")(t, name) })
}

func TestPassedOnThroughInterface(t *testing.T) {
	var r runner = &suite{T: t}
	if !r.step("a") {
		t.Error("a went wrong")
	}
}

func TestPassedOnLastBad(t *testing.T) {
	bad, count := "", 5
	for _, name := range names {
		if !t.Run(name, func(t *testing.T) { failsOn("b")(t, name) }) {
			bad = name
			count--
		}
	}
	if bad != "" {
		t.Error(bad)
	}
	if count < 5 {
		t.Error(count)
	}
}

func TestOwnGroupWithoutBad(t *testing.T) {
	for _, group := range names {
		var bad string
		var err error
		count := 5
		for _, name := range names {
			if !t.Run(group+name, func(t *testing.T) { failsOn("aa")(t, group+name) }) {
				bad, err = name, errors.New(name)
				count = count - 1
			}
		}
		if bad != "" || err != nil || count+1 <= 5 {
			continue
		}
		if compute() != 4 {
			t.Error("own")
		}
	}
}

var broken bool

func breakIt() { broken = true }

func TestPassedOnGlobal(t *testing.T) {
	if !t.Run("a", fail) {
		breakIt()
	}
	if broken {
		t.Error("a went wrong")
	}
}

func countdown(t *testing.T, n int, ok bool) {
	if n > 0 {
		countdown(t, n-1, ok)
		return
	}
	if !ok {
		t.Error("no")
	}
}

func TestPassedOnThroughRecursion(t *testing.T) { countdown(t, 2, t.Run("a", fail)) }

func TestOwnThroughRecursion(t *testing.T) {
	t.Run("a", fail)
	countdown(t, 2, compute() == 4)
}

func newSuite(t *testing.T) *suite { return &suite{T: t, got: 3} }

func (s *suite) bad() bool { return s.failed }

func TestPassedOnThroughAccessor(t *testing.T) {
	s := newSuite(t)
	s.run("a", fail)
	if s.bad() {
		t.Error("a went wrong")
	}
}

func TestPassedOnByRecorder(t *testing.T) {
	rec := help.NewRecorder()
	rec.Note(t.Run("a", fail))
	if !t.Run("b", fail) {
		rec.Bad()
	}
	if rec.Count() > 0 {
		t.Error("a went wrong")
	}
}

func TestOwnByRecorderOnlyRead(t *testing.T) {
	rec := help.NewRecorder()
	if !t.Run("a", fail) {
		t.Log(rec.Dump())
	}
	if rec.Count() != 1 {
		t.Error("own")
	}
}

func TestPassedOnReadByLiteral(t *testing.T) {
	bad := false
	note, wrong := func() { bad = true }, func() bool { return bad }
	t.Run("a", func(t *testing.T) {
		if compute() == 3 {
			note()
			t.Error("no")
		}
	})
	if wrong() {
		t.Error("a went wrong")
	}
}

var broke int

func brokenGlobally() bool { return broke > 0 }

func TestPassedOnGlobalReadByFunction(t *testing.T) {
	if !t.Run("a", fail) {
		broke++
	}
	if brokenGlobally() {
		t.Error("a went wrong")
	}
}

func TestPassedOnBufferFromCall(t *testing.T) {
	said := bytes.NewBufferString("")
	if !t.Run("a", fail) {
		said.WriteString("a")
	}
	if said.Len() > 0 {
		t.Error(said)
	}
}

func TestPassedOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if !t.Run("a", fail) {
		cancel()
	}
	if ctx.Err() != nil {
		t.Fatal(ctx.Err())
	}
}

func TestPassedOnStructOfResults(t *testing.T) {
	r := struct {
		ok bool
		n  int
	}{ok: t.Run("a", fail), n: compute()}
	if !r.ok {
		t.Error("a went wrong")
	}
}

func TestOwnStructOfResults(t *testing.T) {
	r := struct {
		ok bool
		n  int
	}{ok: t.Run("a", fail), n: compute()}
	if r.n != 4 {
		t.Error("own")
	}
}

func each[T any](t *testing.T, all []T, f func(*testing.T, T)) (ok bool) {
	ok = true
	for _, one := range all {
		ok = t.Run("one", func(t *testing.T) { f(t, one) }) && ok
	}
	return
}

func TestPassedOnGeneric(t *testing.T) {
	if !each(t, names, failsOn("b")) {
		t.Error("one went wrong")
	}
}

func TestPassedOnParallelGroup(t *testing.T) {
	ok := t.Run("group", func(t *testing.T) {
		for _, name := range names {
			t.Run(name, func(t *testing.T) { t.Parallel(); failsOn("b")(t, name) })
		}
	})
	if !ok {
		t.FailNow()
	}
}

func TestPassedOnOnce(t *testing.T) {
	var once sync.Once
	once.Do(func() {
		if !t.Run("a", fail) {
			t.Error("a went wrong")
		}
	})
}

func TestOwnOnce(t *testing.T) {
	var once sync.Once
	t.Run("a", fail)
	once.Do(func() {
		if compute() != 4 {
			t.Error("own")
		}
	})
}

func TestOwnGoexitAfterFailed(t *testing.T) {
	t.Run("a", fail)
	if t.Failed() {
		t.Log("a failed")
	}
	t.FailNow()
}

func TestPassedOnSorted(t *testing.T) {
	var bad []string
	for _, name := range names {
		if !t.Run(name, fail) {
			bad = append(bad, name)
		}
	}
	slices.Sort(bad)
	for _, name := range bad {
		t.Errorf("%s went wrong", name)
	}
}

func TestPassedOnElapsed(t *testing.T) {
	var passed atomic.Int64
	for _, name := range names {
		if t.Run(name, func(t *testing.T) { failsOn("b")(t, name) }) {
			passed.Add(1)
		}
	}
	if got := passed.Load(); got != 3 {
		t.Errorf("only %d passed", got)
	}
}

func runAndCount(t *testing.T) (bool, int) { return t.Run("a", fail), compute() }

func TestPassedOnFirstOfTwoResults(t *testing.T) {
	if ok, _ := runAndCount(t); !ok {
		t.Error("a went wrong")
	}
}

func TestOwnSecondOfTwoResults(t *testing.T) {
	ok, n := runAndCount(t)
	t.Log(ok)
	if n != 4 {
		t.Error("own")
	}
}

func TestOwnFieldBesideResult(t *testing.T) {
	cases := []struct {
		name string
		ok   bool
		n    int
	}{{name: "a", n: compute()}, {name: "b", n: compute()}}
	for i := range cases {
		cases[i].ok = t.Run(cases[i].name, fail)
	}
	for _, c := range cases {
		t.Log(c.ok)
		if c.n != 4 {
			t.Error("own")
		}
	}
}

func TestPassedOnMapOfFailures(t *testing.T) {
	bad := map[string]int{}
	for _, name := range names {
		if !t.Run(name, fail) {
			bad[name]++
		}
	}
	if len(bad) > 0 {
		t.Error("some went wrong")
	}
}

func TestPassedOnDeletedFromMap(t *testing.T) {
	left := map[string]bool{"a": true}
	if t.Run("a", fail) {
		delete(left, "a")
	}
	for name := range left {
		t.Errorf("%s went wrong", name)
	}
}
