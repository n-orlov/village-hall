// guard_test.go: a parent's check that joins what its subtests did with a
// condition of its own (`!ok || got != want`). It counts when the condition
// alone would fail it, and not when only the subtests did.
package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// guardTest is a test package whose TestParent has ten failing subtests, one of
// them named like a level of another and one like a path below it, and then the
// check. got is "wanted" unless the environment says otherwise.
func guardTest(check, more string, backwards bool) string {
	children := []string{
		`ok = t.Run("a/b", func(t *testing.T) { t.Error("no") })`,
		`t.Run("a", func(t *testing.T) { t.Error("no") })`,
		`t.Run("a/b/pass", func(t *testing.T) {})`,
	}
	for i := range 8 {
		children = append(children, fmt.Sprintf(`t.Run("child-%d", func(t *testing.T) { t.Error("no") })`, i))
	}
	if backwards {
		slices.Reverse(children)
	}
	helpers := ""
	if strings.Contains(check, "help.") {
		helpers = `"scratch/help"`
	}
	return `package scratch

import (
	` + helpers + `
	"os"
	"strings"
	"testing"
)

var _ = strings.TrimSpace

func TestParent(t *testing.T) {
	var ok bool
	got, want := os.Getenv("GUARD_GOT"), "wanted"
	_, _, _ = ok, got, want
` + strings.Join(children, "\n") + "\n" + check + "\n}\n" + more
}

// tenFailedChildren are guardTest's, as the results name them.
func tenFailedChildren() []string {
	names := []string{"TestParent/a", "TestParent/a~sb"}
	for i := range 8 {
		names = append(names, "TestParent/child-"+strconv.Itoa(i))
	}
	return names
}

const guard = `if !ok || got != want {
	t.Error("parent guard")
}`

// The decision and the second run, whichever order the siblings ran in: eleven
// failures and no second run when the parent's own condition holds, ten and only
// they and their parent run again when it does not.
func TestMixedGuardAtTheLimit(t *testing.T) {
	for _, got := range []string{"wanted", "different"} {
		for order, backwards := range map[string]bool{"as written": false, "backwards": true} {
			t.Run(got+" "+order, func(t *testing.T) {
				t.Setenv("GUARD_GOT", got)
				dir := t.TempDir()
				write(t, dir, "go.mod", "module scratch\n\ngo 1.25\n")
				write(t, dir, "a/a_test.go", guardTest(guard, "", backwards))
				data, alone, overlay := judgedReport(t, dir)
				said, lines, _ := secondOf(t, dir, writePlan(t, "go-01"), "go-01", map[string]string{
					"status-go-01.txt": "failed\n", "junit-go-01.xml": string(data), "alone-go-01.xml": string(alone),
				})
				if got != "wanted" {
					if lines != nil || !strings.Contains(said, "11 tests failed, more than 10") {
						t.Fatalf("want red at once for 11 failures, got %q and the selection %q", said, lines)
					}
					return
				}
				if len(lines) != 1 || !strings.Contains(said, ": 10 failed test(s)\n") {
					t.Fatalf("want a second run of 10 failures, got %q and %q", said, lines)
				}
				ran, failedAgain := rerun(t, dir, overlay, lines)
				want := inA(append([]string{"TestParent"}, tenFailedChildren()...))
				if !slices.Equal(ran, want) || !slices.Equal(failedAgain, want) {
					t.Errorf("ran %q, failed %q; want %q", ran, failedAgain, want)
				}
			})
		}
	}
}

// Statements by which a subtest that fails leaves n unset, or a note.
const (
	undone = `n := 0
		t.Run("sets", func(t *testing.T) {
			if got != "" {
				t.Fatal("no")
			}
			n = 1
		})`
	noted = `var seen []string
		t.Run("notes", func(t *testing.T) {
			if got != "" {
				seen = append(seen, got)
				t.FailNow()
			}
		})`
)

// Other ways to write such a check, and others that look like it: the condition
// is what a subtest did besides failing, so the parent only passes it on.
func TestGuardsOfManyShapes(t *testing.T) {
	shapes := map[string]struct {
		check, more string
		own         bool // the parent counts when its condition holds
	}{
		"condition first": {own: true, check: `if got != want || !ok { t.Error("no") }`},
		"stored":          {own: true, check: "bad := !ok || got != want\nif bad { t.Error(\"no\") }"},
		"negated and":     {own: true, check: `if !(ok && got == want) { t.Error("no") }`},
		"a call":          {own: true, check: `if !ok || !strings.HasPrefix(got, "want") { t.Error("no") }`},
		"switch": {own: true, check: `switch {
			case !ok:
				t.Error("a subtest")
			case got != want:
				t.Error("its own")
			}`},
		"two branches": {own: true, check: `if !ok {
				t.Error("a subtest")
			} else if got != want {
				t.Error("its own")
			}`},
		"in a helper": {own: true, check: `verify(t, ok, got, want)`,
			more: "func verify(t *testing.T, ok bool, got, want string) { if !ok || got != want { t.Error(\"no\") } }\n"},
		"after Failed": {own: true, check: `if t.Failed() || got != want { t.Fatal("no") }`},
		"a literal": {own: true, check: `check := func() {
				if !ok || got != want { t.Error("no") }
			}
			check()`},
		// What a subtest did besides failing is no check of the parent's.
		"left undone": {check: undone + `
			if n != 1 {
				t.Error("no")
			}`},
		"a note of a failure and a condition": {check: noted + `
			if len(seen) > 0 && got != "" {
				t.Error("no")
			}`},
		// Joined with a check of the parent's own, the other side decides.
		"left undone or a condition": {own: true, check: undone + `
			if n != 1 || got != want {
				t.Error("no")
			}`},
		"a condition or left undone": {own: true, check: undone + `
			if got != want || n != 1 {
				t.Error("no")
			}`},
		"noted or a condition, stored": {own: true, check: noted + `
			bad := len(seen) > 0 || got != want
			if bad {
				t.Error("no")
			}`},
		"negated, left undone and a condition": {own: true, check: undone + `
			if !(n == 1 && got == want) {
				t.Error("no")
			}`},
		"left undone or a condition, in a switch": {own: true, check: undone + `
			switch {
			case n != 1, got != want:
				t.Error("no")
			}`},
		"left undone or a condition, in a helper": {own: true, check: undone + `
			verifyCount(t, n, got, want)`,
			more: "func verifyCount(t *testing.T, n int, got, want string) {\nif n != 1 || got != want {\nt.Error(\"no\")\n}\n}\n"},
		"left undone by a declared subtest": {own: true, check: `t.Run("declared", setCount)
			if count != 1 || got != want {
				t.Error("no")
			}`,
			more: "var count int\nfunc setCount(t *testing.T) {\nif os.Getenv(\"GUARD_GOT\") != \"\" {\nt.Fatal(\"no\")\n}\ncount = 1\n}\n"},
		"left unfilled by a helper or a condition": {own: true, check: `filled := map[string]bool{}
			t.Run("fills", func(t *testing.T) {
				if got != "" {
					t.FailNow()
				}
				fill(filled)
			})
			if !filled["yes"] || got != want {
				t.Error("no")
			}`,
			more: "func fill(m map[string]bool) { m[\"yes\"] = true }\n"},
		// What a subtest wrote before it could fail is as a passing one left it.
		"a condition beside what was written first": {own: true, check: `seen := map[string]bool{}
			t.Run("sees", func(t *testing.T) {
				seen["x"] = true
				if got != "" {
					t.Fatal("no")
				}
			})
			if !ok || len(seen) != 0 && got != want {
				t.Error("no")
			}`},
		"left undone or a condition, in another package's helper": {own: true, check: undone + `
			help.Verify(t, n, got, want)`},
		"left undone or a condition, returning when well": {own: true, check: undone + `
			if n == 1 && got == want {
				return
			}
			t.Error("no")`},
	}
	for _, got := range []string{"wanted", "different"} {
		t.Run(got, func(t *testing.T) {
			t.Setenv("GUARD_GOT", got)
			dir := t.TempDir()
			write(t, dir, "go.mod", "module scratch\n\ngo 1.25\n")
			write(t, dir, "help/help.go", "package help\n\nimport \"testing\"\n\nfunc Verify(t *testing.T, n int, got, want string) {\nif n != 1 || got != want {\nt.Error(\"no\")\n}\n}\n")
			packages := map[string]string{}
			i := 0
			for name, s := range shapes {
				p := "p" + strconv.Itoa(i)
				i++
				packages["scratch/"+p] = name
				write(t, dir, p+"/a_test.go", guardTest(s.check, s.more, false))
			}
			data, alone, _ := judgedReport(t, dir)
			for _, suite := range suitesOf(t, data) {
				name, ok := packages[suite.Name]
				if !ok {
					continue
				}
				delete(packages, suite.Name)
				failures, err := independent(dir, slices.DeleteFunc(suite.Cases, func(c junitCase) bool { return !c.failed() }),
					func() ([]junitSuite, error) { return suitesOf(t, alone), nil })
				if err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				counted := slices.ContainsFunc(failures, func(f failure) bool { return f.name == "TestParent" })
				if want := shapes[name].own && got != "wanted"; counted != want {
					t.Errorf("%s: the parent counts %v, want %v", name, counted, want)
				}
			}
			if len(packages) != 0 {
				t.Errorf("not judged: %v", packages)
			}
		})
	}
}

// The run of the parents alone holds each failed parent that made a failing call
// of its own, and a second opinion that cannot find it there is not given.
func TestAloneRunSelectsAndIsRequired(t *testing.T) {
	said := "--- FAIL: TestP/sub (0.00s)\n    failing call: scratch/a.TestP.func1 /x/a_test.go:3 > Error\n" +
		"    failing call of a subtest: scratch/a.TestP.func1.1 /x/a_test.go:2 > Error\n"
	red := func(name, output string) string {
		return `<testcase classname="scratch/a" name="` + name + `"><failure><![CDATA[` + output + `]]></failure></testcase>`
	}
	bare := func(name string) string { return red(name, "--- FAIL: "+name+" (0.00s)\n") }
	green := func(name string) string { return `<testcase classname="scratch/a" name="` + name + `"></testcase>` }
	cases := junit(suite("scratch/a",
		bare("TestP"), red("TestP/sub", said), bare("TestP/sub/x"), bare("TestQ"), bare("TestQ/x")))
	dir := t.TempDir()
	write(t, dir, "junit-go-01.xml", cases)
	s, err := aloneSelection(dir, "go-01")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"scratch/a\t^TestP$\t"}; !slices.Equal(s.lines, want) {
		t.Errorf("selected %q, want %q", s.lines, want)
	}
	c := junitCase{Classname: "scratch/a", Name: "TestP/sub"}
	for name, c2 := range map[string]struct {
		report string
		say    string
	}{
		"not there": {junit(suite("scratch/a", green("TestP"))), "was not judged"},
		"crashed":   {junit(suite("scratch/a", red("TestP/sub", "panic: no\n--- FAIL: TestP/sub (0.00s)\n"))), "ended its test binary"},
		"passed":    {junit(suite("scratch/a", green("TestP/sub"))), ""},
	} {
		calls, err := aloneCalls(func() ([]junitSuite, error) { return suitesOf(t, []byte(c2.report)), nil }, c)
		if calls != nil || (c2.say == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), c2.say) {
			t.Errorf("%s: %v, %v; want %q", name, calls, err, c2.say)
		}
	}
}
