// gonames_test.go runs real Go tests as ci/shard.sh runs a go shard, under the
// overlay of ci/go-test-names.sh, decides on a second opinion from the JUnit
// file they leave, and runs what was selected.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// sub is a test of a scratch package.
type sub struct {
	name          string
	before, after string // what it does itself, before and after its subtests
	subs          []sub
}

func fails(name string, subs ...sub) sub  { return sub{name, `t.Error("no")`, "", subs} }
func passes(name string, subs ...sub) sub { return sub{name, "", "", subs} }

// after is a test that runs the statement once its subtests are through.
func after(statement, name string, subs ...sub) sub { return sub{name, "", statement, subs} }

// source is the scratch tests, the siblings of each level in the order given or
// backwards.
func source(tests []sub, backwards bool) string {
	var b strings.Builder
	var body func([]sub)
	ordered := func(subs []sub) []sub {
		subs = slices.Clone(subs)
		if backwards {
			slices.Reverse(subs)
		}
		return subs
	}
	body = func(subs []sub) {
		for _, s := range ordered(subs) {
			fmt.Fprintf(&b, "t.Run(%q, func(t *testing.T) {\n_ = t\n%s\n", s.name, s.before)
			body(s.subs)
			b.WriteString(s.after + "\n})\n")
		}
	}
	b.WriteString("package scratch\n\nimport (\n\"testing\"\n\"testing/synctest\"\n)\n\nvar _ = synctest.Test\n\n")
	for _, s := range ordered(tests) {
		kind := "T"
		if strings.HasPrefix(s.name, "Fuzz") {
			kind = "F"
		}
		fmt.Fprintf(&b, "func %s(t *testing.%s) {\n%s\n", s.name, kind, s.before)
		body(s.subs)
		b.WriteString(s.after + "\n}\n")
	}
	return b.String()
}

// scratchGo is a go command in the scratch module, with no setting of the run
// this test is part of.
func scratchGo(dir string, args ...string) *exec.Cmd {
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=")
	return cmd
}

// failedRun: the command ran to its end and exited 1, as tests that fail do.
func failedRun(t *testing.T, cmd *exec.Cmd) []byte {
	t.Helper()
	out, err := cmd.Output()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		t.Fatalf("%q: want failed tests, got %v\n%s", cmd.Args, err, out)
	}
	return out
}

// rerun runs a selection's lines as ci/shard.sh --only does (ci/repocheck
// TestShardRunOnlyGo), and gives the tests that ran and those that failed.
func rerun(t *testing.T, dir, overlay string, lines []string) (ran, failed []string) {
	t.Helper()
	for _, line := range lines {
		fields := strings.Split(line, "\t")
		if len(fields) != 3 {
			t.Fatalf("the line %q is not a package, what to run and what to skip", line)
		}
		out := failedRun(t, scratchGo(dir, "test", "-json", "-count=1", overlay,
			"-run", fields[1], "-skip", "^TestFeatures$|"+fields[2], fields[0]))
		for event := range strings.Lines(string(out)) {
			var e struct{ Action, Package, Test string }
			if err := json.Unmarshal([]byte(event), &e); err != nil {
				t.Fatal(err)
			}
			switch {
			case e.Test == "":
			case e.Action == "run":
				ran = append(ran, strings.TrimPrefix(e.Package, "scratch/")+" "+e.Test)
			case e.Action == "fail":
				failed = append(failed, strings.TrimPrefix(e.Package, "scratch/")+" "+e.Test)
			}
		}
	}
	slices.Sort(ran)
	slices.Sort(failed)
	return ran, failed
}

// pairs is n subtests that fail, each beside one that fails and whose name is
// its own, a "/" and more.
func pairs(n int) []sub {
	var out []sub
	for i := range n {
		name := "x" + strconv.Itoa(i)
		out = append(out, fails(name), fails(name+"/y"))
	}
	return out
}

// nine failed tests of the parent TestP, one of them a level down and one of
// them its slash sibling, and what passes beside them.
func nine() []sub {
	return append(pairs(3), passes("m", fails("u"), passes("v")), fails("m/u"), fails("z"), passes("z/y"))
}

func nineFailed() []string {
	names := []string{"TestP/m/u", "TestP/m~su", "TestP/z"}
	for i := range 3 {
		name := "TestP/x" + strconv.Itoa(i)
		names = append(names, name, name+"~sy")
	}
	return names
}

// seeds is a fuzz target's run of two seeds, the first of which fails.
const seeds = `t.Add(1)
t.Add(2)
t.Fuzz(func(t *testing.T, i int) {
if i == 1 {
t.Error("no")
}
})`

// A "/" in a subtest's own name is no level: whichever sibling ran first, a
// failed test counts once, and the second run holds the failed tests, their
// parents and no other. A parent that failed only because its subtests did does
// not count, though it made the failing call itself; one that would have failed
// anyway does.
func TestGoSecondOpinionFromRealRuns(t *testing.T) {
	// Ten failed tests; TestP, TestQ and TestQ/m~sn fail through them.
	ten := func(more ...sub) []sub {
		return []sub{
			passes("TestP", append(pairs(4), more...)...),
			passes("TestQ", passes("m/n", fails("u"), fails("u/v"))),
		}
	}
	tenFailed := []string{"TestQ/m~sn/u", "TestQ/m~sn/u~sv"}
	for i := range 4 {
		name := "TestP/x" + strconv.Itoa(i)
		tenFailed = append(tenFailed, name, name+"~sy")
	}
	for name, c := range map[string]struct {
		packages map[string][]sub
		failed   []string // the selected tests, each "<package> <name>"
		parents  []string // and what runs to reach them
		refused  string
	}{
		"1: named like a subtest of a test that passed": {
			packages: map[string][]sub{"a": {passes("TestP", passes("a"), fails("a/b"), passes("a/b/c"))}},
			failed:   []string{"a TestP/a~sb"}, parents: []string{"a TestP"},
		},
		"1: the start of a test that passed": {
			packages: map[string][]sub{"a": {passes("TestP", fails("a"), passes("a/b"))}},
			failed:   []string{"a TestP/a"}, parents: []string{"a TestP"},
		},
		"10": {
			packages: map[string][]sub{"a": ten()},
			failed:   inA(tenFailed), parents: []string{"a TestP", "a TestQ", "a TestQ/m~sn"},
		},
		"11": {
			packages: map[string][]sub{"a": ten(fails("z/"))},
			refused:  "11 tests failed, more than 10",
		},
		"a subtest and a sibling named like its path": {
			packages: map[string][]sub{"a": {passes("TestP",
				passes("url", fails("bad"), passes("good")), fails("url/bad"), passes("url/good"))}},
			failed: []string{"a TestP/url/bad", "a TestP/url~sbad"}, parents: []string{"a TestP", "a TestP/url"},
		},
		"the escape itself, and a slash at either end": {
			packages: map[string][]sub{"a": {passes("TestP",
				fails("a~sb"), passes("a/b"), fails("c"), fails("c/"), fails("/c"), passes("c~"))}},
			failed:  []string{"a TestP/a~~sb", "a TestP/c", "a TestP/c~s", "a TestP/~sc"},
			parents: []string{"a TestP"},
		},
		"10: a parent that failed itself, and nine under it": {
			packages: map[string][]sub{"a": {fails("TestP", nine()...)}},
			failed:   inA(append(nineFailed(), "TestP")), parents: []string{"a TestP/m"},
		},
		"11: a parent that failed itself before its subtests": {
			packages: map[string][]sub{"a": {fails("TestP", append(nine(), fails("ten"))...)}},
			refused:  "11 tests failed, more than 10",
		},
		"11: a parent that failed itself after its subtests, saying nothing": {
			packages: map[string][]sub{"a": {after("t.FailNow()", "TestP", append(nine(), fails("ten"))...)}},
			refused:  "11 tests failed, more than 10",
		},
		"11: a parent whose cleanup failed": {
			packages: map[string][]sub{"a": {{"TestP", `t.Cleanup(func() { t.Error("left over") })`, "", append(nine(), fails("ten"))}}},
			refused:  "11 tests failed, more than 10",
		},
		"10: a parent that stops because a subtest failed": {
			packages: map[string][]sub{"a": {after(`if !t.Run("ten", func(t *testing.T) { t.Error("no") }) { t.FailNow() }`, "TestP", nine()...)}},
			failed:   inA(append(nineFailed(), "TestP/ten")), parents: []string{"a TestP", "a TestP/m"},
		},
		"10: parents at three levels that say a subtest failed": {
			packages: map[string][]sub{"a": {after(`if t.Failed() { t.Fatal("no") }`, "TestP", append(nine(),
				after(`if t.Failed() { t.Error("no") }`, "deep/er", after(`if t.Failed() { t.Fail() }`, "on", fails("ten"))))...)}},
			failed:  inA(append(nineFailed(), "TestP/deep~ser/on/ten")),
			parents: []string{"a TestP", "a TestP/m", "a TestP/deep~ser", "a TestP/deep~ser/on"},
		},
		"11: a parent that failed itself and says a subtest failed": {
			packages: map[string][]sub{"a": {{"TestP", `t.Cleanup(func() { t.Error("left over") })`,
				`if t.Failed() { t.Fatal("no") }`, append(nine(), fails("ten"))}}},
			refused: "11 tests failed, more than 10",
		},
		"11: a parent that failed itself after it was told of a subtest": {
			packages: map[string][]sub{"a": {after(`if t.Failed() { t.Log("no") }; t.Error("no")`, "TestP", append(nine(), fails("ten"))...)}},
			refused:  "11 tests failed, more than 10",
		},
		"11: a parent under a parent": {
			packages: map[string][]sub{"a": {passes("TestP", append(nine(), after(`t.Fatal("no")`, "deep/er", passes("on", fails("ten"))))...)}},
			refused:  "11 tests failed, more than 10",
		},
		"parents at two levels, one of them by itself": {
			packages: map[string][]sub{"a": {
				passes("TestP", after(`t.Error("no")`, "a", passes("b", fails("c"), passes("d")), passes("e")), fails("a/b"), passes("a/e")),
			}},
			failed:  []string{"a TestP/a", "a TestP/a/b/c", "a TestP/a~sb"},
			parents: []string{"a TestP", "a TestP/a/b"},
		},
		"a parent of parallel subtests": {
			packages: map[string][]sub{"a": {
				fails("TestP", sub{"a", "t.Parallel()", `t.Error("no")`, nil}, sub{"b", "t.Parallel()", "", nil}),
				passes("TestQ", sub{"a", "t.Parallel()", `t.Error("no")`, nil}, sub{"b", "t.Parallel()", "", nil}),
			}},
			failed: []string{"a TestP", "a TestP/a", "a TestQ/a"}, parents: []string{"a TestQ"},
		},
		"a synctest bubble is the test itself": {
			packages: map[string][]sub{"a": {
				after(`synctest.Test(t, func(t *testing.T) { t.Error("no") })`, "TestP", fails("a"), passes("b")),
				after(`synctest.Test(t, func(t *testing.T) { t.Log("yes") })`, "TestQ", fails("a"), passes("b")),
			}},
			failed: []string{"a TestP", "a TestP/a", "a TestQ/a"}, parents: []string{"a TestQ"},
		},
		"a fuzz target and its seeds": {
			packages: map[string][]sub{"a": {
				{"FuzzP", `t.Cleanup(func() { t.Error("left over") })`, seeds, nil},
				after(seeds, "FuzzQ"),
			}},
			failed: []string{"a FuzzP", "a FuzzP/seed#0", "a FuzzQ/seed#0"}, parents: []string{"a FuzzQ"},
		},
		"what else the shard holds stays out": {
			packages: map[string][]sub{
				"a": {
					fails("TestTop", passes("any", passes("deeper")), passes("/path/of")),
					passes("TestTopper"),
					passes("TestShared"),
					passes("TestParent", passes("good"), fails("bad one (x|y)"), passes("bad one (x|y)z")),
				},
				"b": {fails("TestShared"), passes("TestTop")},
			},
			failed:  []string{"a TestParent/bad_one_(x|y)", "a TestTop", "b TestShared"},
			parents: []string{"a TestParent"},
		},
	} {
		for order, backwards := range map[string]bool{"as written": false, "backwards": true} {
			t.Run(name+" "+order, func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				write(t, dir, "go.mod", "module scratch\n\ngo 1.25\n")
				for p, tests := range c.packages {
					write(t, dir, p+"/a_test.go", source(tests, backwards))
				}
				data, alone, overlay := judgedReport(t, dir)
				files := map[string]string{"status-go-01.txt": "failed\n", "junit-go-01.xml": string(data)}
				if alone != nil {
					files["alone-go-01.xml"] = string(alone)
				}
				said, lines, _ := secondOf(t, dir, writePlan(t, "go-01"), "go-01", files)
				if c.refused != "" {
					if lines != nil || !strings.Contains(said, c.refused) {
						t.Fatalf("want red at once, %q, got %q and the selection %q", c.refused, said, lines)
					}
					return
				}
				if want := fmt.Sprintf(": %d failed test(s)\n", len(c.failed)); !strings.Contains(said, want) {
					t.Fatalf("want %d failed tests, got %q", len(c.failed), said)
				}
				ran, failedAgain := rerun(t, dir, overlay, lines)
				want := slices.Sorted(slices.Values(slices.Concat(c.failed, c.parents)))
				if !slices.Equal(ran, want) {
					t.Errorf("ran %q, want %q (selection %q)", ran, want, lines)
				}
				// Each fails again under the name it was selected by.
				if !slices.Equal(failedAgain, want) {
					t.Errorf("failed again %q, want %q", failedAgain, want)
				}
			})
		}
	}
}

// inA names tests of the package a.
func inA(names []string) []string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = "a " + n
	}
	return out
}
