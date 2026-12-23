// determined_test.go: what a passing subtest's check leaves one value only is
// that value for the parent too, however it gets there. Each shape is held to the
// control, the same package run with its subtests passing.
package main

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// established is a setup subtest that leaves count 0 when its checks hold. Its
// values are wrong when the subtests fail, and only then: it is the tenth of them.
var established = map[string]struct{ setup, more string }{
	"a bound that leaves one of the values given": {setup: `n := -1
		if passing() { n = 0 }
		if n < 0 {
			report := t.Errorf
			report("%d is negative", n)
			return
		}
		count = n`},
	"equal to what is not in sight, then copied": {setup: `n := pick(-1, 0)
		if n != 0 { t.Fatal(n) }
		m := n
		var k int
		k = m
		count = double(k)`, more: `func double(n int) int { return 2 * n }`},
	"bounded on both sides at once": {setup: `n := pick(5, 0)
		if n < 0 || n > 0 { t.Fatal(n) }
		count = n`},
	"bounded on both sides by two checks": {setup: `n := 1
		if passing() { n = 0 }
		if broken() { n = -1 }
		if n < 0 { t.Error(n) }
		if n > 0 { t.Error(n) }
		count = n`},
	"denied, with the constant first": {setup: `n := -1
		if passing() { n = 0 }
		if !(0 <= n) { t.Fatal(n) }
		count = n`},
	"a case of a switch": {setup: `n := -1
		if passing() { n = 0 }
		switch {
		case n < 0: t.Error(n)
		}
		count = n`},
	"one of two, the other of which cannot change": {setup: `strict := true
		n := -1
		if passing() { n = 0 }
		if strict && n < 0 { t.Fatal(n) }
		count = n`},
	"a helper with a bound": {setup: `n := -1
		if passing() { n = 0 }
		notNegative(t, n)
		count = n`, more: `func notNegative(t *testing.T, n int) { t.Helper(); if n < 0 { t.Errorf("%d", n) } }`},
	"a helper of a helper, with got and want": {setup: `n := pick(3, 0)
		want := 0
		same(t, n, want)
		count = n`, more: `func same(t *testing.T, got, want int) { t.Helper(); equal(t, want, got) }
		func equal(t *testing.T, want, got int) { t.Helper(); if want != got { t.Fatalf("%d", got) } }`},
	"a helper that leaves when well": {setup: `n := -1
		if passing() { n = 0 }
		notNegative(t, n)
		count = n`, more: `func notNegative(t *testing.T, n int) { if n >= 0 { return }; t.Errorf("%d", n) }`},
	"a literal helper": {setup: `n := pick(3, 0)
		none := func(t *testing.T, n int) { if n != 0 { t.Fatal(n) } }
		none(t, n)
		count = n`},
	"a helper through a pointer": {setup: `n := pick(3, 0)
		none(t, &n)
		count = n`, more: `func none(t *testing.T, n *int) { if *n != 0 { t.Fatal(*n) } }`},
	"assigned from it before the check": {setup: `n := -1
		if passing() { n = 0 }
		count = n
		if n < 0 { t.Fatal(n) }`},
	"assigned twice on from it, inside a branch": {setup: `n := pick(3, 0)
		m := 7
		m = n
		if count > 0 {
			count = m
			if n != 0 { t.Fatal(n) }
		}`},
	"computed from it before the check": {setup: `n := -1
		if passing() { n = 0 }
		count = n*2 + len(strconv.Itoa(n)) - 1
		if n < 0 { t.Fatal(n) }`},
	"computed by a function before the call of a helper": {setup: `n := pick(3, 0)
		count = double(n)
		none(t, n)`, more: `func double(n int) int { return 2 * n }
		func none(t *testing.T, n int) { if n != 0 { t.Fatal(n) } }`},
	"computed before a check inside a branch": {setup: `fast := true
		n := pick(-1, 0)
		count = double(n)
		if fast {
			if n != 0 { t.Fatal(n) }
		}`, more: `func double(n int) int { return 2 * n }`},
	"computed before a check behind what is computed from it": {setup: `n := pick(-1, 0)
		count = double(n)
		if count < 100 {
			if n != 0 { t.Fatal(n) }
		}`, more: `func double(n int) int { return 2 * n }`},
	"computed before a helper's check in a loop": {setup: `n := pick(-1, 0)
		count = double(n)
		for range 2 {
			none(t, n)
		}`, more: `func double(n int) int { return 2 * n }
		func none(t *testing.T, n int) { if n != 0 { t.Fatal(n) } }`},
	"computed before a check in a case": {setup: `n := pick(-1, 0)
		count = double(n)
		switch {
		case count < 100:
			if n != 0 { t.Fatal(n) }
		}`, more: `func double(n int) int { return 2 * n }`},
	"computed before a case that is the check": {setup: `n := pick(-1, 0)
		count = double(n)
		switch {
		case count > 100:
		case n != 0:
			t.Fatal(n)
		}`, more: `func double(n int) int { return 2 * n }`},
	"computed before a switch that fails by default": {setup: `n := pick(-1, 0)
		count = double(n)
		switch n {
		case 0:
		default:
			t.Fatal(n)
		}`, more: `func double(n int) int { return 2 * n }`},
	"computed by the helper that checks": {setup: `count = twice(t, pick(-1, 0))`,
		more: `func twice(t *testing.T, n int) int { if n != 0 { t.Fatal(n) }; return n * 2 }`},
	"copied into what is checked": {setup: `source := pick(3, 0)
		n := 1
		n = source
		if n != 0 { t.Fatal(n) }
		count = source`},
	"copied before the call of a helper": {setup: `n := pick(3, 0)
		count = n
		none(t, n)`, more: `func none(t *testing.T, n int) { if n != 0 { t.Fatal(n) } }`},
	"a copy made before the check": {setup: `n := -1
		if passing() { n = 0 }
		kept := n
		if n < 0 { t.Fatal(n) }
		count = kept`},
	"a check of the copy": {setup: `n := -1
		if passing() { n = 0 }
		kept := n
		if kept < 0 { t.Fatal(kept) }
		count = n`},
	"a string": {setup: `state := "lost"
		if passing() { state = "" }
		if state != "" { t.Fatal(state) }
		count = len(state)`},
	"a field": {setup: `var s struct{ n int }
		s.n = pick(3, 0)
		if s.n != 0 { t.Fatal(s.n) }
		count = s.n`},
	"a field behind a pointer": {setup: `s := &struct{ n int }{pick(3, 0)}
		if s == nil || s.n != 0 { t.Fatal(s) }
		count = s.n`},
	"a flag": {setup: `ready := passing()
		if !ready { t.Error("not ready") }
		if ready { count = 0 }`},
	"a switch that fails by default": {setup: `n := pick(-1, 0)
		switch n {
		case 0:
		default:
			t.Fatal(n)
		}
		count = n`},
	"a switch that fails by a case": {setup: `n := -1
		if passing() { n = 0 }
		switch n {
		case -1:
			t.Fatal(n)
		}
		count = n`},
	"a case of a switch beside a default that fails": {setup: `n := pick(-1, 0)
		switch {
		case n == 0:
		default:
			t.Fatal(n)
		}
		count = n`},
	"a branch that fails when not equal": {setup: `n := pick(-1, 0)
		if n == 0 {
			count = n
		} else {
			t.Fatal(n)
		}`},
	"two at once": {setup: `a, b := pick(-1, 0), pick(2, 0)
		if a != 0 || b != 0 { t.Fatal(a, b) }
		count = a + b`},
	"a value returned": {setup: `n := pick(-1, 0)
		current := func() int { return n }
		if n != 0 { t.Fatal(n) }
		count = current()`},
	"a length": {setup: `lost := []string{"a"}
		if passing() { lost = nil }
		if len(lost) != 0 { t.Fatal(lost) }
		count = len(lost)`},
	"a variable of the package, set by a declared subtest": {setup: `t.Run("declared", load)
		count = loaded`, more: `var loaded int
		func load(t *testing.T) {
			loaded = pick(3, 0)
			if loaded != 0 { t.Fatal(loaded) }
		}`},
	"an error": {setup: `var err error
		if !passing() { err = errors.New("lost") }
		if err != nil { t.Error(err) }
		if err == nil { count = 0 }`},
	"written again after the check": {setup: `n := -2
		if passing() { n = 0 }
		if n < 0 { t.Fatal("negative", n) }
		copyOfCount := n
		count = copyOfCount
		n = 23
		t.Log("another use:", n)`},
	"written over before the check": {setup: `n := 5
		t.Log(n)
		n = -1
		if passing() { n = 0 }
		if n < 0 { t.Fatal(n) }
		count = n`},
	"written again in a branch, by a call and by its address": {setup: `n := -1
		if passing() { n = 0 }
		if n < 0 { t.Fatal(n) }
		count = n
		if count < 100 { n = 7 }
		n++
		n, _ = strconv.Atoi("23")
		at := &n
		*at = 8`},
	"written again by a literal, a deferred one and a cleanup": {setup: `n := -1
		defer func() { n = 9 }()
		t.Cleanup(func() { n = 10 })
		more := func() { n = 23 }
		if passing() { n = 0 }
		if n < 0 { t.Fatal(n) }
		count = n
		more()`},
	"the copy written again": {setup: `n := -1
		if passing() { n = 0 }
		kept := n
		if n < 0 { t.Fatal(n) }
		count = kept
		kept = 9
		t.Log(kept)`},
	"what it is compared with written again": {setup: `n, want := -1, 0
		if passing() { n = 0 }
		if n < want { t.Fatal(n) }
		count = n
		want = 5
		t.Log(want)`},
	"written where the subtest fails": {setup: `n := pick(-1, 0)
		if broken() {
			n = 7
			t.Error("broken")
		}
		if n < 0 { t.Error(n) }
		count = n`},
	"a helper's check before it is written again": {setup: `n := -1
		if passing() { n = 0 }
		notNegative(t, n)
		count = n
		n = 23
		notNegative(t, n)`, more: `func notNegative(t *testing.T, n int) { t.Helper(); if n < 0 { t.Errorf("%d", n) } }`},
	"written again in each round of a loop": {setup: `n := 4
		for i := range 3 {
			n = -1 - i
			if passing() { n = 0 }
			if n < 0 { t.Fatal(n) }
			count = n
			n = 23 + i
		}`},
	"a variable of each round of a loop": {setup: `for i := 0; i < 40; i++ {
			n := -1
			if passing() { n = 0 }
			if n < 0 { t.Fatal(n) }
			count = n
			n = i
		}`},
	"a field that is written again": {setup: `var s struct{ n int }
		s.n = -1
		if passing() { s.n = 0 }
		if s.n < 0 { t.Fatal(s.n) }
		count = s.n
		s.n = 23`},
	"made of others": {setup: `n, step := 1, 2
		n -= step
		if passing() { n += step - 1 }
		if n < 0 { t.Fatal(n) }
		count = n * 5
		n = step`},
	"given with the flag that is checked": {setup: `n, ok := -1, false
		if passing() { n, ok = 0, true }
		if !ok { t.Fatal("not loaded") }
		count = n
		n = 23`},
	"given with the setting that is checked": {setup: `n, state := 0, "ready"
		if !passing() { n = -1 }
		if !passing() { state = "lost" }
		switch state {
		case "lost":
			t.Fatal(state)
		}
		count = n
		n = 23`},
	"returned with the error that is checked": {setup: `n, err := load()
		if err != nil { t.Fatal(err) }
		count = n
		n, err = 23, errors.New("another")
		t.Log(n, err)`, more: `func load() (int, error) {
			if !passing() { return -1, errors.New("lost") }
			return 0, nil
		}`},
	"returned by a function": {setup: `n := load()
		if n < 0 { t.Fatal(n) }
		count = n
		n = 23`, more: `func load() (n int) {
			n = -1
			if passing() { n = 0 }
			return
		}`},
	"chosen by a switch": {setup: `var n int
		switch {
		case passing(): n = 0
		case broken(): n = -2
		default: n = -1
		}
		if n < 0 { t.Fatal(n) }
		count = n
		n = 23`},
	"bounded by the branch that it is checked in": {setup: `n := pick(-3, 0) - len(strconv.Itoa(0)) + 1
		if n <= 0 {
			if n < 0 { t.Fatal(n) }
			count = n
		}
		n = 23`},
	"a count of what is left": {setup: `lost := []string{"a"}
		if passing() { lost = lost[1:] }
		n := len(lost)
		if n > 0 { t.Fatal(n) }
		count = n
		n = 23`},
	"a variable of the package that is written again": {setup: `t.Run("declared", load)
		count = loaded
		loaded = 23`, more: `var loaded = 4
		func load(t *testing.T) {
			loaded = -1
			if passing() { loaded = 0 }
			if loaded < 0 { t.Fatal(loaded) }
		}`},
	"an element of a map": {setup: `m := map[string]int{"n": pick(-1, 0)}
		if m["n"] != 0 { t.Fatal(m) }
		count = m["n"]
		m["n"] = 23`},
	"an element of a list": {setup: `list := []int{7, pick(-1, 0)}
		if list[1] != 0 { t.Fatal(list) }
		count = list[1]
		list[1] = 23`},
	"the elements of a list": {setup: `for _, n := range []int{pick(-1, 0)} {
			if n != 0 { t.Fatal(n) }
			count = n
		}`},
	"a bounded field behind a pointer": {setup: `s := &struct{ n int }{-1}
		if passing() { s.n = 0 }
		if s.n < 0 { t.Fatal(s.n) }
		count = s.n
		s.n = 23`},
	"a field of a field": {setup: `var s struct{ in struct{ n int } }
		s.in.n = -1
		if passing() { s.in.n = 0 }
		if s.in.n < 0 { t.Fatal(s.in.n) }
		count = s.in.n
		s.in.n = 23`},
	"what a function gives again": {setup: `if load() < 0 { t.Fatal(load()) }
		count = load()`, more: `func load() int { if passing() { return 0 }; return -1 }`},
	"asked of a literal that reads it": {setup: `n := -1
		if passing() { n = 0 }
		current := func() int { return n }
		if v := current(); v < 0 { t.Fatal(v) }
		count = current()
		n = 23`},
	"checked by a subtest of it": {setup: `n := -1
		if passing() { n = 0 }
		t.Run("not negative", func(t *testing.T) { if n < 0 { t.Fatal(n) } })
		count = n
		n = 23`},
	"a field that a method of a fixture checks": {setup: `f := &fixture{t: t, n: -1}
		if passing() { f.n = 0 }
		f.check()
		count = f.n
		f.n = 23`, more: `type fixture struct { t *testing.T; n int }
		func (f *fixture) check() { f.t.Helper(); if f.n < 0 { f.t.Fatal(f.n) } }`},
	"a field of what a helper returns": {setup: `r := load()
		if r.err != nil { t.Fatal(r.err) }
		kept := r
		count = kept.n
		r.n, kept.n = 23, 24`, more: `type loaded struct { n int; err error }
		func load() loaded {
			if passing() { return loaded{} }
			return loaded{-1, errors.New("lost")}
		}`},
	"copied before a helper looks at it through a pointer": {setup: `n := len(os.Args) * 0
		if !passing() { n = len(os.Args) }
		count = n
		none(t, &n)`, more: `func none(t *testing.T, n *int) { t.Helper(); if *n != 0 { t.Fatal(*n) } }`},
	"checked through a pointer by a helper": {setup: `n := -1
		if passing() { n = 0 }
		notNegative(t, &n)
		count = n
		n = 23`, more: `func notNegative(t *testing.T, n *int) { t.Helper(); if *n < 0 { t.Fatal(*n) } }`},
	"a row of a table": {setup: `for _, row := range []struct {
			name string
			bad, good int
		}{{"first", 3, 3}, {name: "last", bad: -1}} {
			n := row.bad
			if passing() { n = row.good }
			t.Run(row.name, func(t *testing.T) { if n < 0 { t.Fatal(n) } })
			count = n
			n = 23
		}`},
	"a list of rows": {setup: `rows := []int{4, 0}
		n := -1
		for i, row := range rows {
			if passing() { n = row }
			if n < 0 { t.Fatal(i, n) }
		}
		count = n + len(rows) - 2
		rows = nil
		n = len(rows)`},
	"run by a condition": {setup: `n := -1
		if !t.Run("inner", func(t *testing.T) {
			if passing() { n = 0 }
			if n < 0 { t.Fatal(n) }
		}) { return }
		count = n
		n = 23`},
	"a variable around that is written again": {setup: `n := -1
		t.Run("inner", func(t *testing.T) {
			if passing() { n = 0 }
			if n < 0 { t.Fatal(n) }
		})
		count = n
		n = 23`},
}

// establishedTest is a package whose TestParent has nine failing subtests, one of
// them named like a level of another, and the setup subtest. The parent checks
// count with a condition of its own, which holds when mismatch does not, and once
// more with one that fails only when the setup did.
func establishedTest(setup, more string, mismatch, backwards bool) string {
	children := []string{
		`ok = t.Run("a/b", check)`,
		`t.Run("a", check)`,
		`t.Run("a/b/pass", func(t *testing.T) {})`,
		`t.Run("group", func(t *testing.T) {
			for i := range 7 { t.Run("child-" + strconv.Itoa(i), check) }
			t.Run("healthy", func(t *testing.T) {})
		})`,
		"t.Run(\"setup\", func(t *testing.T) {\n" + setup + "\n})",
	}
	if backwards {
		slices.Reverse(children)
	}
	return fmt.Sprintf(`package scratch

import (
	"errors"
	"os"
	"strconv"
	"testing"
)

var _ = errors.New

func passing() bool { return os.Getenv("PASSING_CHILDREN") == "1" }

func broken() bool { return os.Getenv("BROKEN_CHILDREN") == "1" }

func pick(bad, good int) int {
	if passing() {
		return good
	}
	return bad
}

func TestParent(t *testing.T) {
	var ok bool
	count := 42
	check := func(t *testing.T) {
		if os.Getenv("PASSING_CHILDREN") != "1" {
			t.Error("no")
		}
	}
	%s
	if !ok || (count == 0 && %t) {
		t.Error("parent guard")
	}
	if count > 0 {
		t.Error("passed on")
	}
}

%s
`, strings.Join(children, "\n"), mismatch, more)
}

func TestEstablishedSetupCountsAsItsControlDoes(t *testing.T) {
	names := slices.Sorted(maps.Keys(established))
	for _, mismatch := range []bool{true, false} {
		for order, backwards := range map[string]bool{"as written": false, "backwards": true} {
			t.Run(fmt.Sprintf("mismatch %t, %s", mismatch, order), func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				write(t, dir, "go.mod", "module scratch\n\ngo 1.25\n")
				for i, name := range names {
					write(t, dir, "p"+strconv.Itoa(i)+"/a_test.go", establishedTest(established[name].setup, established[name].more, mismatch, backwards))
				}
				for _, suite := range suitesOf(t, controlReport(t, dir, "PASSING_CHILDREN=1")) {
					for _, c := range suite.Cases {
						if c.failed() != (mismatch && c.Name == "TestParent") {
							t.Errorf("%s: %s failed %t in the control", suite.Name, c.Name, c.failed())
						}
					}
				}
				want := 10
				if mismatch {
					want = 11
				}
				for name, failures := range judgedFailures(t, dir, names) {
					if len(failures) != want {
						t.Errorf("%s: %d failures, want %d: %v", name, len(failures), want, failures)
					}
				}
			})
		}
	}
}

// elsewhere is a setup subtest that leaves count -3 when its checks hold, by a
// write that is easy to overlook: 0 is given to the variable as well.
var elsewhere = map[string]struct{ setup, more string }{
	"through a pointer": {setup: `n := pick(5, 0)
		at := &n
		if passing() { *at = -3 }
		if n > 0 { t.Fatal(n) }
		count = n`},
	"by a goroutine": {setup: `n, done := 0, make(chan bool)
		if broken() || !passing() { n = 5 }
		go func() { if passing() { n = -3 }; close(done) }()
		<-done
		if n > 0 { t.Fatal(n) }
		count = n`},
	"by a method": {setup: `s := box{n: 0}
		if !passing() { s.n = 5 }
		s.load()
		if s.n > 0 { t.Fatal(s.n) }
		count = s.n`, more: `type box struct{ n int }
		func (b *box) load() { if passing() { b.n = -3 } }`},
	"by a function that is put off": {setup: `n := 0
		func() {
			defer func() { n = pick(5, -3) }()
			n = 0
		}()
		if n > 0 { t.Fatal(n) }
		count = n`},
	"by a cleanup": {setup: `n := 0
		t.Run("inner", func(t *testing.T) {
			t.Cleanup(func() { n = pick(5, -3) })
			n = 0
		})
		if n > 0 { t.Fatal(n) }
		count = n`},
	"by a cleanup of the test around": {setup: `n := 0
		t.Run("inner", func(inner *testing.T) {
			inner.Run("most", func(*testing.T) {
				inner.Cleanup(func() { n = pick(5, -3) })
			})
			n = 0
		})
		if n > 0 { t.Fatal(n) }
		count = n`},
	"after a panic": {setup: `n := 0
		func() {
			defer func() { _ = recover() }()
			n = pick(5, -3)
			panic(n)
		}()
		if n > 0 { t.Fatal(n) }
		count = n`},
	"by a function that something else calls": {setup: `n := 0
		_ = slices.ContainsFunc([]int{1}, func(int) bool { n = pick(5, -3); return true })
		if n > 0 { t.Fatal(n) }
		count = n`},
	"by a method that something else calls": {setup: `loaded = 0
		_ = fmt.Sprint(says{})
		if loaded > 0 { t.Fatal(loaded) }
		count = loaded`, more: `var loaded int
		type says struct{}
		func (says) String() string { loaded = pick(5, -3); return "" }`},
	"before a skip": {setup: `n := 0
		t.Run("inner", func(t *testing.T) {
			n = pick(5, -3)
			if n < 100 { later(t) }
			n = 0
		})
		if n > 0 { t.Fatal(n) }
		count = n`, more: `func later(t *testing.T) { t.Skip("later") }`},
	"in a round of a loop": {setup: `n := pick(5, 0)
	outer:
		for i := 0; i < 50; i++ {
			for {
				if passing() && i == 40 { n = -3; break outer }
				continue outer
			}
		}
		if n > 0 { t.Fatal(n) }
		count = n`},
	"in the next case": {setup: `n := pick(5, 0)
		switch {
		case n < 5:
			n = 0
			fallthrough
		case broken():
			n -= 3
		default:
			t.Log(n)
		}
		if n > 0 { t.Fatal(n) }
		count = n`},
	"by one that calls itself": {setup: `n := pick(5, 0)
		var down func(int)
		down = func(i int) {
			if i == 0 { return }
			if passing() { n-- }
			down(i - 1)
		}
		down(3)
		if n > 0 { t.Fatal(n) }
		count = n`},
	"by the helper that checks, once it was copied": {setup: `loaded = 5
		first := loaded
		load(t)
		count = -first * len(os.Args)`, more: `var loaded int
		func load(t *testing.T) {
			loaded = pick(5, 0)
			if loaded != 0 { t.Fatal(loaded) }
		}`},
	"by the subtest that is asked for, once it was copied": {setup: `n := 5
		first := n
		t.Run("inner", func(t *testing.T) {
			if !t.Run("most", func(t *testing.T) {
				n = pick(6, 0)
				if n != 0 { t.Error(n) }
			}) { t.Log("not loaded") }
		})
		if n != 0 { t.Fatal(n) }
		count = -first * len(os.Args)`},
	"by a method that is put off": {setup: `s := &box{n: 0}
		func() {
			defer s.load()
			s.n = 0
		}()
		if s.n > 0 { t.Fatal(s.n) }
		count = s.n`, more: `type box struct{ n int }
		func (b *box) load() { b.n = pick(5, -3) }`},
	"by a method of what it is part of": {setup: `s := box{n: 5}
		s.fill()
		if s.n > 0 { t.Fatal(s.n) }
		count = s.n`, more: `type box struct{ n int }
		func (b *box) fill() { at := &b.n; if passing() { *at = -3 } }`},
	"to an element, by another name": {setup: `list := []int{5}
		if passing() { list[0] = 0 }
		other := list
		if passing() { other[0] = -3 }
		if list[0] > 0 { t.Fatal(list) }
		count = list[0]`},
	"to a row while the list is gone through": {setup: `n, rows := 5, []int{0, 0}
		for i, row := range rows {
			if passing() { n = row }
			rows[len(rows)-1] -= 3 - i
		}
		if n > 0 { t.Fatal(n) }
		count = n`},
	"by a setting that is changed": {setup: `t.Setenv("LEVEL", "none")
		n := 0
		if os.Getenv("LEVEL") == "none" { n = pick(5, -3) }
		if n > 0 { t.Fatal(n) }
		count = n`},
}

func TestWhatElseWritesIsNotTakenForTheLastWrite(t *testing.T) {
	names := slices.Sorted(maps.Keys(elsewhere))
	for order, backwards := range map[string]bool{"as written": false, "backwards": true} {
		t.Run(order, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			write(t, dir, "go.mod", "module scratch\n\ngo 1.25\n")
			for i, name := range names {
				src := establishedTest(elsewhere[name].setup, elsewhere[name].more+"\nvar _, _ = fmt.Sprint, slices.Contains[[]int]", true, backwards)
				write(t, dir, "p"+strconv.Itoa(i)+"/a_test.go", strings.Replace(src, `"os"`, `"os"; "fmt"; "slices"`, 1))
			}
			for _, suite := range suitesOf(t, controlReport(t, dir, "PASSING_CHILDREN=1")) {
				for _, c := range suite.Cases {
					if c.failed() {
						t.Errorf("%s: %s failed in the control", suite.Name, c.Name)
					}
				}
			}
			for name, failures := range judgedFailures(t, dir, names) {
				if len(failures) != 10 {
					t.Errorf("%s: %d failures, want 10: %v", name, len(failures), failures)
				}
			}
		})
	}
}

// judgedFailures are the failures that count in each of the packages p0, p1 and on,
// by the name of its shape.
func judgedFailures(t *testing.T, dir string, names []string) map[string][]failure {
	t.Helper()
	data, alone, _ := judgedReport(t, dir)
	out := map[string][]failure{}
	for _, suite := range suitesOf(t, data) {
		i, err := strconv.Atoi(trimPackage(suite.Name))
		if err != nil {
			continue
		}
		failures, err := independent(slices.DeleteFunc(suite.Cases, func(c junitCase) bool { return !c.failed() }),
			func() ([]junitSuite, error) { return suitesOf(t, alone), nil })
		if err != nil {
			t.Errorf("%s (%s): %v", names[i], suite.Name, err)
		}
		out[names[i]] = failures
	}
	if len(out) != len(names) {
		t.Errorf("judged %d of %d", len(out), len(names))
	}
	return out
}

// The decision and the second run for some of those shapes, in both orders.
func TestEstablishedSetupAtTheLimit(t *testing.T) {
	healthy := []string{"TestParent", "TestParent/a", "TestParent/a~sb", "TestParent/group", "TestParent/setup"}
	for i := range 7 {
		healthy = append(healthy, "TestParent/group/child-"+strconv.Itoa(i))
	}
	want := inA(healthy)
	slices.Sort(want)
	for _, name := range []string{"a bound that leaves one of the values given", "a helper of a helper, with got and want", "a copy made before the check",
		"written again after the check", "returned with the error that is checked"} {
		for _, mismatch := range []bool{true, false} {
			for order, backwards := range map[string]bool{"as written": false, "backwards": true} {
				t.Run(fmt.Sprintf("%s, mismatch %t, %s", name, mismatch, order), func(t *testing.T) {
					t.Parallel()
					dir := t.TempDir()
					write(t, dir, "go.mod", "module scratch\n\ngo 1.25\n")
					write(t, dir, "a/a_test.go", establishedTest(established[name].setup, established[name].more, mismatch, backwards))
					data, alone, overlay := judgedReport(t, dir)
					said, lines, _ := secondOf(t, dir, writePlan(t, "go-01"), "go-01", map[string]string{
						"status-go-01.txt": "failed\n", "junit-go-01.xml": string(data), "alone-go-01.xml": string(alone),
					})
					if mismatch {
						if lines != nil || !strings.Contains(said, "11 tests failed, more than 10") {
							t.Fatalf("want red at once for 11 failures, got %q and the selection %q", said, lines)
						}
						return
					}
					if len(lines) != 1 || !strings.Contains(said, ": 10 failed test(s)\n") {
						t.Fatalf("want a second run of 10 failures, got %q and %q", said, lines)
					}
					if ran, _ := rerun(t, dir, overlay, lines); !slices.Equal(ran, want) {
						t.Errorf("ran %q, want %q", ran, want)
					}
				})
			}
		}
	}
}
