// guard_test.go: a parent's check that joins what its subtests did with a
// condition of its own (`!ok || got != want`). It counts when the condition
// alone would fail it, and not when only the subtests did.
package main

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/n-orlov/village-hall/ci/shardmerge/alone"
	"github.com/n-orlov/village-hall/ci/shardmerge/alone/alonetest"
)

// guardTest is a test package whose TestParent has ten failing subtests, one of
// them named like a level of another and one like a path below it, and then the
// check. The last one leaves ready unset. got is "wanted" unless the environment
// says otherwise.
func guardTest(check, more string, backwards bool) string {
	children := []string{
		`ok = t.Run("a/b", func(t *testing.T) { t.Error("no") })`,
		`t.Run("a", func(t *testing.T) { t.Error("no") })`,
		`t.Run("a/b/pass", func(t *testing.T) {})`,
	}
	for i := range 7 {
		children = append(children, fmt.Sprintf(`t.Run("child-%d", func(t *testing.T) { t.Error("no") })`, i))
	}
	children = append(children, `t.Run("child-7", func(t *testing.T) {
		if os.Getenv("CHILD") == "" {
			t.Fatal("no")
		}
		ready = true
	})`)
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
	var ok, ready bool
	got, want := os.Getenv("GUARD_GOT"), "wanted"
	_, _, _, _ = ok, ready, got, want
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

// The decision and the second run, whichever order the siblings ran in: eleven
// failures and no second run when the parent's own condition holds, ten and only
// they and their parent run again when it does not.
func TestMixedGuardAtTheLimit(t *testing.T) {
	for name, guard := range map[string]string{
		"a result":            `if !ok || got != want { t.Error("parent guard") }`,
		"what was got ready":  `if !ok || (ready && got != want) { t.Error("parent guard") }`,
		"ready last":          `if (got != want && ready) || !ok { t.Error("parent guard") }`,
		"not ready":           `if !ready || got != want { t.Error("parent guard") }`,
		"ready, by branches":  "if !ok { t.Error(\"a subtest\") }\nif ready {\nif got != want { t.Error(\"parent guard\") }\n}",
		"never come to":       `if ready && got != want { t.Error("parent guard") }`,
		"ready, by a literal": "isReady := func() bool { return ready }\nif !ok || isReady() && got != want { t.Fatal(\"parent guard\") }",
	} {
		for _, got := range []string{"wanted", "different"} {
			for order, backwards := range map[string]bool{"as written": false, "backwards": true} {
				t.Run(name+" "+got+" "+order, func(t *testing.T) {
					t.Parallel()
					atTheLimit(t, guard, plainFatal, "", got, backwards)
				})
			}
		}
	}
}

// plainFatal is how the last of guardTest's subtests fails.
const plainFatal = `t.Fatal("no")`

// The same when the subtest that leaves ready unset fails by a call that the source
// does not show to be one of the test.
func TestMixedGuardAtTheLimitWhateverTheSubtestFailsBy(t *testing.T) {
	for name, by := range map[string]struct{ fails, more string }{
		"a method value":          {fails: "report := t.Errorf\nreport(\"setup %s\", \"failed\")\nreturn"},
		"a function given":        {fails: "fails(t.Errorf)\nreturn", more: "func fails(report func(string, ...any)) { report(\"no\") }\n"},
		"an interface of its own": {fails: "var r interface{ Errorf(string, ...any) } = t\nr.Errorf(\"no\")\nreturn"},
	} {
		for _, got := range []string{"wanted", "different"} {
			for order, backwards := range map[string]bool{"as written": false, "backwards": true} {
				t.Run(name+" "+got+" "+order, func(t *testing.T) {
					t.Parallel()
					atTheLimit(t, `if !ok || (ready && got != want) { t.Error("parent guard") }`, by.fails, by.more, got, backwards)
				})
			}
		}
	}
}

func atTheLimit(t *testing.T, guard, fails, more, got string, backwards bool) {
	dir := t.TempDir()
	alonetest.Write(t, dir, "go.mod", "module scratch\n\ngo 1.25\n")
	source := strings.Replace(guardTest(guard, more, backwards), `os.Getenv("GUARD_GOT")`, strconv.Quote(got), 1)
	if !strings.Contains(source, plainFatal) {
		t.Fatalf("no %s in\n%s", plainFatal, source)
	}
	alonetest.Write(t, dir, "a/a_test.go", strings.Replace(source, plainFatal, fails, 1))
	data, again, overlay := alonetest.Judged(t, dir)
	said, lines, _ := secondOf(t, dir, writePlan(t, "go-01"), "go-01", map[string]string{
		"status-go-01.txt": "failed\n", "junit-go-01.xml": string(data), "alone-go-01.xml": string(again),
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
	ran, failedAgain := alonetest.Rerun(t, dir, overlay, lines)
	want := alonetest.InA(append([]string{"TestParent"}, tenFailedChildren()...))
	if !slices.Equal(ran, want) || !slices.Equal(failedAgain, want) {
		t.Errorf("ran %q, failed %q; want %q", ran, failedAgain, want)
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
			alonetest.Write(t, dir, "go.mod", "module scratch\n\ngo 1.25\n")
			alonetest.Write(t, dir, "help/help.go", "package help\n\nimport \"testing\"\n\nfunc Verify(t *testing.T, n int, got, want string) {\nif n != 1 || got != want {\nt.Error(\"no\")\n}\n}\n")
			packages := map[string]string{}
			i := 0
			for name, s := range shapes {
				p := "p" + strconv.Itoa(i)
				i++
				packages["scratch/"+p] = name
				alonetest.Write(t, dir, p+"/a_test.go", guardTest(s.check, s.more, false))
			}
			data, again, _ := alonetest.Judged(t, dir)
			for _, suite := range alonetest.SuitesOf(t, data) {
				name, ok := packages[suite.Name]
				if !ok {
					continue
				}
				delete(packages, suite.Name)
				failures, err := alonetest.Counted(t, suite, again)
				if err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				counted := slices.ContainsFunc(failures, func(f alone.Case) bool { return f.Name == "TestParent" })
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

// What ci/shard.sh and ci/go-test-alone.sh call: -alone writes the parents of a
// failed shard and the overlay that changes their files, -learn that of one parent
// again.
func TestAloneAndLearnWriteTheOverlays(t *testing.T) {
	repo, dir := t.TempDir(), t.TempDir()
	alonetest.Write(t, repo, "go.mod", "module scratch\n\ngo 1.25\n")
	alonetest.Write(t, repo, "a/a_test.go", "package a\n\nimport \"testing\"\n\nfunc TestP(t *testing.T) {\nt.Run(\"x\", func(t *testing.T) {\nif len(t.Name()) > 0 {\nt.Error(\"no\")\n}\n})\n}\n")
	base := filepath.Join(dir, "base.json")
	alonetest.Write(t, dir, "base.json", `{"Replace": {}}`)
	alonetest.Write(t, dir, "junit-go-01.xml", junit(suite("scratch/a", goFail("scratch/a", "TestP"), goFail("scratch/a", "TestP/x"))))
	alonetest.Write(t, dir, "junit-go-02.xml", junit(suite("scratch/a", goFail("scratch/a", "TestP"))))
	alonetest.Write(t, dir, "noted", filepath.Join(repo, "a/a_test.go")+":8\n")
	selected, learned := filepath.Join(dir, "selected"), filepath.Join(dir, "learned.json")
	of := func(args ...string) int {
		var out, errs bytes.Buffer
		return run(append([]string{"-repo", repo, "-overlay", base}, args...), &out, &errs)
	}
	for _, c := range []struct {
		args  []string
		code  int
		wrote string // the overlay
	}{
		{[]string{"-dir", dir, "-alone", "go-01", "-select", selected}, 0, selected + ".overlay.json"},
		{[]string{"-dir", dir, "-alone", "go-02", "-select", selected}, 0, ""}, // no parent failed
		{[]string{"-dir", dir, "-alone", "go-01", "-select", filepath.Join(dir, "none", "selected")}, 2, ""},
		{[]string{"-learn", filepath.Join(dir, "noted"), learned, "scratch/a", "TestP"}, 0, learned},
		{[]string{"-learn", filepath.Join(dir, "none"), learned, "scratch/a", "TestP"}, 2, ""},
		{[]string{"-learn", filepath.Join(dir, "noted"), learned, "scratch/a"}, 2, ""},
	} {
		if code := of(c.args...); code != c.code {
			t.Errorf("%q: exit %d, want %d", c.args, code, c.code)
		}
		if c.wrote == "" {
			continue
		}
		data, err := os.ReadFile(c.wrote)
		if err != nil || !strings.Contains(string(data), "a_test.go") {
			t.Errorf("%q: the overlay is %s (%v)", c.args, data, err)
		}
	}
	if _, err := os.Stat(selected); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a selection is left when there is no parent to run (%v)", err)
	}
}

// The run of the parents alone holds each failed parent that made a failing call
// of its own, and a second opinion that cannot find it there is not given.
func TestAloneRunSelectsAndIsRequired(t *testing.T) {
	said := "--- FAIL: TestP/sub (0.00s)\n    " + alone.FailedByCall + "\n"
	red := func(name, output string) string {
		return `<testcase classname="scratch/a" name="` + name + `"><failure><![CDATA[` + output + `]]></failure></testcase>`
	}
	bare := func(name string) string { return red(name, "--- FAIL: "+name+" (0.00s)\n") }
	green := func(name string) string { return `<testcase classname="scratch/a" name="` + name + `"></testcase>` }
	cases := junit(suite("scratch/a",
		strings.Replace(bare("TestP"), "<testcase", `<testcase time="1.9"`, 1), red("TestP/sub", said), bare("TestP/sub/x"), bare("TestQ"), bare("TestQ/x")))
	dir := t.TempDir()
	alonetest.Write(t, dir, "junit-go-01.xml", cases)
	s, err := aloneSelection(dir, "go-01")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"scratch/a\t^TestP$\tTestP\t63", "scratch/a\t^TestP$\tTestP/sub\t63", "scratch/a\t^TestQ$\tTestQ\t60"}; !slices.Equal(s.lines, want) {
		t.Errorf("selected %q, want %q", s.lines, want)
	}
	c := alone.Case{Classname: "scratch/a", Name: "TestP/sub"}
	crash := "panic: no\n--- FAIL: TestP/sub/x (0.00s)\n"
	for name, c2 := range map[string]struct {
		report string
		fails  bool
		say    string
	}{
		"not there":                  {report: junit(suite("scratch/a", green("TestP"))), say: "was not judged"},
		"crashed":                    {report: junit(suite("scratch/a", red("TestP/sub", "panic: no\n--- FAIL: TestP/sub (0.00s)\n"))), say: "ended its test binary"},
		"a subtest crashed":          {report: junit(suite("scratch/a", green("TestP/sub"), red("TestP/sub/x", crash))), say: "ended its test binary"},
		"passed":                     {report: junit(suite("scratch/a", green("TestP/sub")))},
		"failed by a subtest of its": {report: junit(suite("scratch/a", bare("TestP/sub")))},
		"failed":                     {report: junit(suite("scratch/a", red("TestP/sub", said))), fails: true},
		"passed in another's run":    {report: junit(suite("scratch/a", red("TestP/sub", said), green("TestP/sub"))), fails: true},
		"another package's of name":  {report: junit(suite("scratch/b", strings.ReplaceAll(red("TestP/sub", said), "scratch/a", "scratch/b"))), say: "was not judged"},
	} {
		fails, err := alone.FailsAlone(func() ([]alone.Suite, error) { return alonetest.SuitesOf(t, []byte(c2.report)), nil }, c)
		if fails != c2.fails || (c2.say == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), c2.say) {
			t.Errorf("%s: %v, %v; want %v, %q", name, fails, err, c2.fails, c2.say)
		}
	}
}
