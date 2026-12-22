package main

import (
	"bytes"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The fixture spec's recorded tests: 800 s of them, in a file that took 880.
var splitTests = []timed{
	{"phone › a", 200}, {"phone › b", 150}, {"phone › a second view <x> & more", 100},
	{"wide › a", 90}, {"wide › b", 80}, {"wide › inner › c", 70}, {"top level", 60}, {"skipped", 0}, {"long one", 50},
}

// splitFixture is the plan of a checkout with a spec above the target.
func splitFixture(t *testing.T) (Plan, string) {
	t.Helper()
	repo, results := fixture(t)
	writeFile(t, repo, "ci/keep", "")
	writeFile(t, results, e2eJUnit, junit([]timed{{"a11y.spec.ts", 880}}, splitTests...))
	if err := run([]string{"-repo", repo, "-junit", results, "-build", "b"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	return readPlan(t, filepath.Join(repo, "ci", "shards.json")), repo
}

func partsOf(p Plan, spec string) []Shard {
	var parts []Shard
	for _, s := range p.Shards {
		if s.Kind == kindE2E && slices.Contains(s.Members, spec) {
			parts = append(parts, s)
		}
	}
	return parts
}

// runs says whether Playwright runs the test of the given title path of
// a11y.spec.ts under the flag and test list: a line selects the tests of its
// file whose title path starts with the line's titles.
func runs(flag string, lines []string, title string) bool {
	if flag == "" {
		return true
	}
	titles := strings.Split("a11y.spec.ts"+titleSeparator+title, titleSeparator)
	listed := slices.ContainsFunc(lines, func(line string) bool {
		want := strings.Split(line, titleSeparator)
		return len(want) <= len(titles) && slices.Equal(want, titles[:len(want)])
	})
	return listed == (flag == flagTestList)
}

// runners is the ids of the parts that run the test.
func runners(t *testing.T, p Plan, title string) []string {
	t.Helper()
	var ids []string
	for _, s := range partsOf(p, "e2e/a11y.spec.ts") {
		flag, lines, err := selection(p, s.ID)
		if err != nil {
			t.Fatal(err)
		}
		if runs(flag, lines, title) {
			ids = append(ids, s.ID)
		}
	}
	return ids
}

func TestSplitPartsHoldEachTestOnce(t *testing.T) {
	p, _ := splitFixture(t)
	parts := partsOf(p, "e2e/a11y.spec.ts")
	if len(parts) != 4 {
		t.Fatalf("%d parts, want 4: %+v", len(parts), parts)
	}
	var total float64
	rest := 0
	for _, s := range parts {
		total += s.Seconds
		if s.Seconds > targetSeconds || s.Class != classDocker || s.Workers != 1 || !slices.Equal(s.Members, []string{"e2e/a11y.spec.ts"}) {
			t.Errorf("part %+v", s)
		}
		if s.Rest {
			rest++
			for _, other := range parts {
				if other.Seconds < s.Seconds {
					t.Errorf("the rest part %s takes %g s, more than %s", s.ID, s.Seconds, other.ID)
				}
			}
		}
	}
	// The file's time, spread over its tests.
	if rest != 1 || total < 879 || total > 881 {
		t.Errorf("%d rest parts, %g s in all", rest, total)
	}
	for _, test := range splitTests {
		if got := runners(t, p, test.name); len(got) != 1 {
			t.Errorf("%q runs in %v, want one part", test.name, got)
		}
	}
}

func TestSplitRunsATestAddedLaterOnce(t *testing.T) {
	p, _ := splitFixture(t)
	restID := ""
	for _, s := range partsOf(p, "e2e/a11y.spec.ts") {
		if s.Rest {
			restID = s.ID
		}
	}
	for _, added := range []string{"added at top level", "phone › added", "a new describe › a", "phone › a renamed", "wide › inner › d"} {
		if got := runners(t, p, added); !slices.Equal(got, []string{restID}) {
			t.Errorf("%q runs in %v, want the rest part %s alone", added, got, restID)
		}
	}
}

// Only a spec above the target is split: not one at it, not one whose tests
// have no time or are one test, and not the isolation spec.
func TestSplitLeavesWholeWhatItCannotCut(t *testing.T) {
	two := []member{{name: "a", seconds: 200}, {name: "b", seconds: 200}}
	for name, m := range map[string]member{
		"at the target": {name: "x", seconds: targetSeconds, tests: two},
		"no tests":      {name: "x", seconds: 500},
		"no time":       {name: "x", seconds: 500, tests: []member{{name: "a"}, {name: "b"}}},
		"one test":      {name: "x", seconds: 500, tests: two[:1]},
	} {
		if got := specParts(m); got != nil {
			t.Errorf("%s: split into %+v", name, got)
		}
	}
	repo, results := fixture(t)
	writeFile(t, results, e2eJUnit, junit([]timed{{"worker-isolation.spec.ts", 500}},
		timed{"a", 250}, timed{"b", 250}))
	times, err := readTimings(results)
	if err != nil {
		t.Fatal(err)
	}
	m, err := readMembers(repo, times)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range m.specs {
		if path.Base(s.name) == isolationSpec && s.tests != nil {
			t.Errorf("the isolation spec may be split: %+v", s)
		}
	}
}

// -select writes a part's test list and prints the flag to pass it with; a
// shard that runs its files whole gets neither.
func TestSelectWritesAPartsTestList(t *testing.T) {
	p, repo := splitFixture(t)
	list := filepath.Join(t.TempDir(), "list")
	whole := ""
	for _, s := range p.Shards {
		var out bytes.Buffer
		_ = os.Remove(list)
		if err := run([]string{"-repo", repo, "-select", s.ID, "-list", list}, &out); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(list)
		switch {
		case !s.Rest && s.Tests == nil:
			whole = s.ID
			if out.Len() != 0 || err == nil {
				t.Errorf("%s runs whole, but got %q and the list %q", s.ID, out.String(), data)
			}
		case s.Rest:
			if out.String() != flagTestListInvert+"\n" || len(strings.Split(strings.TrimSpace(string(data)), "\n")) < 2 {
				t.Errorf("%s: %q, list %q", s.ID, out.String(), data)
			}
		default:
			want := "a11y.spec.ts › " + strings.Join(s.Tests, "\na11y.spec.ts › ") + "\n"
			if out.String() != flagTestList+"\n" || string(data) != want {
				t.Errorf("%s: %q, list %q, want %q", s.ID, out.String(), data, want)
			}
		}
	}
	if whole == "" {
		t.Error("no shard of the fixture runs whole")
	}
	plan := filepath.Join(repo, "ci", "shards.json")
	for name, c := range map[string]struct{ plan, body, id, list, want string }{
		"unknown shard": {plan, "", "e2e-99", list, `no shard "e2e-99"`},
		"no list":       {plan, "", "e2e-01", "", "-list"},
		"no plan":       {plan + ".gone", "", "e2e-01", list, "shards.json.gone"},
		"two files":     {plan, `{"shards":[{"id":"e","rest":true,"members":["a","b"]}]}`, "e", list, "not of one"},
		"a lone rest":   {plan, `{"shards":[{"id":"e","rest":true,"members":["a"]}]}`, "e", list, "no part of it lists a test"},
	} {
		if c.body != "" {
			writeFile(t, repo, "ci/shards.json", c.body)
		}
		err := run([]string{"-repo", repo, "-out", c.plan, "-select", c.id, "-list", c.list}, io.Discard)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want an error naming %q", name, err, c.want)
		}
	}
}
