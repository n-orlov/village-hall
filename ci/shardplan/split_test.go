package main

import (
	"cmp"
	"encoding/json"
	"fmt"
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
	// The skipped test as Playwright's JUnit writes one.
	xml := strings.Replace(junit([]timed{{"a11y.spec.ts", 880}}, splitTests...),
		`name="skipped" time="0"/>`, `name="skipped" time="0"><skipped/></testcase>`, 1)
	writeFile(t, results, e2eJUnit, xml)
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

// runs says whether e2e/part-reporter.ts keeps the test of the given title path.
// ci/repocheck runs the real one (TestSplitSpecRunsEachTestInOnePart).
func runs(part *partSelection, title string) bool {
	return part == nil || slices.Contains(part.Tests, title) != part.Rest
}

// runners is the ids of the parts that run the test.
func runners(t *testing.T, p Plan, title string) []string {
	t.Helper()
	var ids []string
	for _, s := range partsOf(p, "e2e/a11y.spec.ts") {
		part, err := selection(p, s.ID)
		if err != nil {
			t.Fatal(err)
		}
		if runs(part, title) {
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
	for _, added := range []string{"added at top level", "phone › added", "a new describe › a", "phone › a renamed", "wide › inner › d", "long one › in a describe named like a listed test", "phone"} {
		if got := runners(t, p, added); !slices.Equal(got, []string{restID}) {
			t.Errorf("%q runs in %v, want the rest part %s alone", added, got, restID)
		}
	}
}

// untimedPlan is the plan of a checkout whose a11y.spec.ts took seconds and
// whose JUnit holds the testcases given, verbatim.
func untimedPlan(t *testing.T, seconds int, cases string) Plan {
	t.Helper()
	repo, results := fixture(t)
	writeFile(t, repo, "ci/keep", "")
	writeFile(t, results, e2eJUnit, fmt.Sprintf(
		`<testsuites><testsuite name="a11y.spec.ts" time="%d">%s</testsuite></testsuites>`, seconds, cases))
	if err := run([]string{"-repo", repo, "-junit", results, "-build", "main #7"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	return readPlan(t, filepath.Join(repo, "ci", "shards.json"))
}

// A spec above the target with several titles is split whatever the JUnit says
// of each test's duration: the parts keep the file's time and hold each test
// once, the rest part among them.
func TestSplitCutsByTitleWithoutUsableTestTimes(t *testing.T) {
	const skip = `<skipped/>`
	tc := func(name, attr, body string) string {
		return fmt.Sprintf(`<testcase name="%s" %s>%s</testcase>`, name, attr, body)
	}
	for name, c := range map[string]struct {
		seconds int
		cases   string
		titles  []string
		// The seconds of the parts, the largest first.
		parts []float64
	}{
		"no time attribute": {
			480, tc("first title", "", "") + tc("second title", "", ""),
			[]string{"first title", "second title"},
			[]float64{240, 240},
		},
		"every time zero": {
			600, tc("a", `time="0"`, "") + tc("b", `time="0"`, "") + tc("c", `time="0.000"`, "") + tc("d", `time=""`, ""),
			[]string{"a", "b", "c", "d"},
			[]float64{150, 150, 150, 150},
		},
		// b, c and d weigh the mean of a's 4 s, not nothing and not 60 s.
		"one time of four": {
			600, tc("a", `time="4"`, "") + tc("b", "", "") + tc("c", `time="0"`, "") + tc("d", `time="-3"`, ""),
			[]string{"a", "b", "c", "d"},
			[]float64{150, 150, 150, 150},
		},
		// The mean of 10 s and 30 s: weights 10, 30, 20 of a 600 s file.
		"a mean of two": {
			600, tc("a", `time="10"`, "") + tc("b", `time="30"`, "") + tc("c", "", ""),
			[]string{"a", "b", "c"},
			[]float64{300, 200, 100},
		},
		"not a number": {
			480, tc("a", `time="NaN"`, "") + tc("b", `time="+Inf"`, ""),
			[]string{"a", "b"},
			[]float64{240, 240},
		},
		"all skipped": {
			480, tc("a", `time="0"`, skip) + tc("b", `time="0"`, skip),
			[]string{"a", "b"},
			[]float64{240, 240},
		},
		"skipped beside untimed": {
			480, tc("a", "", "") + tc("b", "", "") + tc("s", `time="0"`, skip),
			[]string{"a", "b", "s"},
			[]float64{240, 240},
		},
		// s is skipped in one suite and ran untimed in another: it ran.
		"skipped once, run once": {
			720, tc("a", "", "") + tc("b", "", "") + tc("s", "", skip) + tc("s", "", ""),
			[]string{"a", "b", "s"},
			[]float64{240, 240, 240},
		},
	} {
		t.Run(name, func(t *testing.T) {
			p := untimedPlan(t, c.seconds, c.cases)
			var seconds []float64
			rest := 0
			for _, s := range partsOf(p, "e2e/a11y.spec.ts") {
				seconds = append(seconds, s.Seconds)
				if s.Rest {
					rest++
				} else if len(s.Tests) == 0 {
					t.Errorf("%s is neither the rest nor lists a test", s.ID)
				}
			}
			slices.SortFunc(seconds, func(a, b float64) int { return cmp.Compare(b, a) })
			if !slices.Equal(seconds, c.parts) || rest != 1 {
				t.Errorf("parts of %v s with %d rest parts, want %v with one", seconds, rest, c.parts)
			}
			for _, title := range append(c.titles, "added later") {
				if got := runners(t, p, title); len(got) != 1 {
					t.Errorf("%q runs in %v, want one part", title, got)
				}
			}
		})
	}
}

// A test's annotations are properties of its testcase too, and may have the name
// of the reporter's, which comes after them: the last one is the title.
func TestSplitReadsTheReportersTitleAfterAnnotations(t *testing.T) {
	annotated := func(name string, ids ...string) string {
		out := `<testcase name="` + name + `"><properties>`
		for _, id := range ids {
			out += `<property name="shard-plan-title-id" value="` + id + `"></property>`
		}
		return out + `<property name="issue" value="x"></property></properties></testcase>`
	}
	for name, cases := range map[string]string{
		"an annotation naming another test": annotated("Alpha", "Beta", "Alpha") + `<testcase name="Beta"/>`,
		"two tests with one annotation":     annotated("Alpha", "Gamma", "Alpha") + annotated("Beta", "Gamma", "Beta"),
		"several annotations":               annotated("Alpha", "Beta", "", "Beta", "Alpha") + annotated("Beta", "Alpha", "Beta"),
		"an empty annotation":               annotated("Alpha", "", "Alpha") + annotated("Beta", "", "Beta"),
	} {
		t.Run(name, func(t *testing.T) {
			parts := partsOf(untimedPlan(t, 480, cases), "e2e/a11y.spec.ts")
			if len(parts) != 2 || parts[0].Seconds != 240 || parts[1].Seconds != 240 {
				t.Fatalf("two untimed tests of a 480 s file are cut into %+v, want two parts of 240 s", parts)
			}
			listed := slices.Concat(parts[0].Tests, parts[1].Tests)
			if len(listed) != 1 || (listed[0] != "Alpha" && listed[0] != "Beta") || parts[0].Rest == parts[1].Rest {
				t.Errorf("parts %+v, want one that lists Alpha or Beta and one that takes the rest", parts)
			}
		})
	}
}

// The parts name tests by the titles the spec gives them, where the JUnit file's
// name attribute, or an XML parser's reading of it, is another string.
func TestSplitKeepsTitlesTheReportAlters(t *testing.T) {
	id := func(name, id string) string {
		return `<testcase name="` + name + `"><properties><property name="other" value="x"></property>` +
			`<property name="shard-plan-title-id" value="` + id + `"></property></properties></testcase>`
	}
	cases := "<testcase name=\"Alpha\r\nheading\"/><testcase name=\"Alpha\nheading\"/><testcase name=\"Alpha\rheading\"/>" +
		"<testcase name=\"tab\there\"/>" + `<testcase name="spelt \u0007 out"/><testcase name="a \user"/>` +
		id("Bell", `\u0007Bell`) + id("Bell", `Bell\u0007`) + id("Half \ufffe", `Half \ufffe`) +
		id("Beta\r\nend", "Beta\r\nend\\u0000") + "<testcase name=\"zz no character \uffff\"/>"
	p := untimedPlan(t, 2640, cases) // 11 tests of 240 s: a part each
	titles := []string{
		"Alpha\r\nheading", "Alpha\nheading", "Alpha\rheading", "tab\there", `spelt \u005cu0007 out`, `a \user`,
		`\u0007Bell`, `Bell\u0007`, `Half \ufffe`, "Beta\r\nend\\u0000",
	}
	var listed []string
	for _, s := range partsOf(p, "e2e/a11y.spec.ts") {
		listed = append(listed, s.Tests...)
	}
	slices.Sort(titles)
	slices.Sort(listed)
	if !slices.Equal(listed, titles) {
		t.Errorf("the parts list %q, want %q", listed, titles)
	}
}

// The isolation spec is one shard with two workers, however long it took and
// with no time for its tests.
func TestSplitLeavesTheIsolationSpecWhole(t *testing.T) {
	repo, results := fixture(t)
	writeFile(t, repo, "ci/keep", "")
	writeFile(t, results, e2eJUnit, `<testsuites><testsuite name="worker-isolation.spec.ts" time="500">`+
		`<testcase name="a"/><testcase name="b"/></testsuite></testsuites>`)
	if err := run([]string{"-repo", repo, "-junit", results, "-build", "b"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	p := readPlan(t, filepath.Join(repo, "ci", "shards.json"))
	parts := partsOf(p, "e2e/"+isolationSpec)
	if len(parts) != 1 || parts[0].Workers != 2 || parts[0].Seconds != 500 || parts[0].Rest || parts[0].Tests != nil {
		t.Errorf("the isolation spec's shards: %+v", parts)
	}
}

// Only a spec above the target is split: not one at it, not one of one test or
// none, and not the isolation spec.
func TestSplitLeavesWholeWhatItCannotCut(t *testing.T) {
	two := []member{{name: "a", seconds: 200}, {name: "b", seconds: 200}}
	for name, m := range map[string]member{
		"at the target": {name: "x", seconds: targetSeconds, tests: two},
		"no tests":      {name: "x", seconds: 500},
		"one test":      {name: "x", seconds: 500, tests: two[:1]},
	} {
		if got := splitParts(m); got != nil {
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

// -select writes a part's titles, the other parts' for the rest part, and no
// file for a shard that runs its files whole.
func TestSelectWritesAPartsTitles(t *testing.T) {
	p, repo := splitFixture(t)
	list := filepath.Join(t.TempDir(), "list")
	var listed []string
	for _, s := range partsOf(p, "e2e/a11y.spec.ts") {
		listed = append(listed, s.Tests...)
	}
	whole := ""
	for _, s := range p.Shards {
		_ = os.Remove(list)
		if err := run([]string{"-repo", repo, "-select", s.ID, "-list", list}, io.Discard); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(list)
		if !s.Rest && s.Tests == nil {
			whole = s.ID
			if err == nil {
				t.Errorf("%s runs whole, but got the list %q", s.ID, data)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		want := partSelection{Tests: s.Tests, Rest: s.Rest}
		if s.Rest {
			want.Tests = listed
		}
		var got partSelection
		if err := json.Unmarshal(data, &got); err != nil || got.Rest != want.Rest || !slices.Equal(got.Tests, want.Tests) {
			t.Errorf("%s: the list %q (%v), want %+v", s.ID, data, err, want)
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

// goSplitPlan is the plan of a checkout whose package ./big ran 600 s, of
// tests that took 1200 s side by side, with the pinned entries given.
func goSplitPlan(t *testing.T, pinned string) Plan {
	t.Helper()
	repo, results := fixture(t)
	writeFile(t, repo, "ci/shards.json", `{"shards": [], "pinned": [`+pinned+`]}`)
	writeFile(t, results, goJUnit, junit([]timed{{"example.com/fix/big", 600}},
		timed{"TestA", 400}, timed{"TestA/sub", 399}, timed{"TestB", 300}, timed{"TestC", 300}, timed{"TestD", 199},
		timed{"TestE", 0}, timed{"TestF", 0}, timed{"TestG", 0}))
	if err := run([]string{"-repo", repo, "-junit", results, "-build", "b"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	return readPlan(t, filepath.Join(repo, "ci", "shards.json"))
}

// A Go package above the target is split by top-level test, its tests' times
// scaled to the package's own; a test too quick to be timed weighs next to
// nothing, not the mean of the others.
func TestSplitCutsAPackageByTopLevelTest(t *testing.T) {
	var parts []Shard
	for _, s := range goSplitPlan(t, "").Shards {
		if s.Kind == kindGo && slices.Contains(s.Members, "./big") {
			parts = append(parts, s)
		}
	}
	want := [][]string{{"TestA", "TestE", "TestF", "TestG"}, {"TestB"}, {"TestC"}, nil}
	if len(parts) != len(want) {
		t.Fatalf("%d parts, want %d: %+v", len(parts), len(want), parts)
	}
	var total float64
	for i, s := range parts {
		total += s.Seconds
		if !slices.Equal(s.Tests, want[i]) || s.Rest != (want[i] == nil) {
			t.Errorf("part %d runs %v, rest %v, want %v", i+1, s.Tests, s.Rest, want[i])
		}
		if s.Seconds > targetSeconds || s.Class != classLight || s.Workers != 0 || len(s.Members) != 1 {
			t.Errorf("part %+v", s)
		}
	}
	if total < 599 || total > 601 {
		t.Errorf("the parts take %g s in all, want the package's 600", total)
	}
}

// A pinned package stays whole: its limit is one of the package.
func TestSplitLeavesAPinnedPackageWhole(t *testing.T) {
	p := goSplitPlan(t, `{"member": "./big", "limit": "40s", "reason": "held to 40s"}`)
	wantRows(t, p, kindGo, "light 600 ./big", "light 240 ./a,./b,./c,./d", "light 60 ./new")
}
