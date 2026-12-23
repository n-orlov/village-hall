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
				data, alone, _ := judgedReport(t, dir)
				judged := 0
				for _, suite := range suitesOf(t, data) {
					i, err := strconv.Atoi(trimPackage(suite.Name))
					if err != nil {
						continue
					}
					judged++
					failures, err := independent(slices.DeleteFunc(suite.Cases, func(c junitCase) bool { return !c.failed() }),
						func() ([]junitSuite, error) { return suitesOf(t, alone), nil })
					if err != nil {
						t.Errorf("%s (%s): %v", names[i], suite.Name, err)
						continue
					}
					want := 10
					if mismatch {
						want = 11
					}
					if len(failures) != want {
						t.Errorf("%s (%s): %d failures, want %d: %v", names[i], suite.Name, len(failures), want, failures)
					}
				}
				if judged != len(names) {
					t.Errorf("judged %d of %d", judged, len(names))
				}
			})
		}
	}
}

// The decision and the second run for some of those shapes, in both orders.
func TestEstablishedSetupAtTheLimit(t *testing.T) {
	healthy := []string{"TestParent", "TestParent/a", "TestParent/a~sb", "TestParent/group", "TestParent/setup"}
	for i := range 7 {
		healthy = append(healthy, "TestParent/group/child-"+strconv.Itoa(i))
	}
	want := inA(healthy)
	slices.Sort(want)
	for _, name := range []string{"a bound that leaves one of the values given", "a helper of a helper, with got and want", "a copy made before the check"} {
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
