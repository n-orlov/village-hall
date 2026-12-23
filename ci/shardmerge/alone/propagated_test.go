package alone_test

import (
	"errors"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/n-orlov/village-hall/ci/shardmerge/alone"
	"github.com/n-orlov/village-hall/ci/shardmerge/alone/alonetest"
)

func TestMain(m *testing.M) { alonetest.Main(m) }

// A test that failed through a subtest counts beside it when it would have
// failed anyway, and not when it only passed the failure on by a call of its own.
// The tests of testdata/propagated are named for which they are.
func TestPassedOnFailuresDoNotCount(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("testdata/propagated")); err != nil {
		t.Fatal(err)
	}
	report, again, _ := alonetest.Judged(t, dir)
	judged := map[string]bool{}
	for _, suite := range alonetest.SuitesOf(t, report) {
		for _, c := range suite.Cases {
			name := c.Name[strings.LastIndex(c.Name, "/")+1:]
			passedOn, own := strings.Contains(name, "PassedOn"), strings.HasPrefix(name, "TestOwn")
			if !passedOn && !own {
				continue
			}
			judged[name] = true
			if alone.OwnFailure(c) != alone.FailedByCall {
				t.Errorf("%s did not fail both ways:\n%+v", c.Name, c.Failure)
				continue
			}
			fails := func() (bool, error) {
				return alone.FailsAlone(func() ([]alone.Suite, error) { return alonetest.SuitesOf(t, again), nil }, c)
			}
			if got, err := alone.ByItself(c, fails); err != nil || got != own {
				t.Errorf("%s: counts %v (%v), want %v:\n%s", c.Name, got, err, own, c.Failure.Text)
			}
		}
	}
	source, err := os.ReadFile("testdata/propagated/a/a_test.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range regexp.MustCompile(`(?m)^func (Test\w+)`).FindAllStringSubmatch(string(source), -1) {
		if !judged[name[1]] {
			t.Errorf("%s was not judged: it is named for neither kind, or did not fail", name[1])
		}
	}
}

// A data race is a failure of the test it is found in, whether that is the parent
// or a subtest of it.
func TestARaceCountsWhereItIsFound(t *testing.T) {
	const races = `package scratch

import "testing"

func race() {
	n, done := 0, make(chan bool)
	go func() { n++; close(done) }()
	n++
	<-done
}

func TestOwnRace(t *testing.T) {
	t.Run("a", func(t *testing.T) { t.Error("no") })
	race()
	if t.Failed() {
		t.Log("see above")
	}
}

func TestOwnBesideRace(t *testing.T) {
	t.Run("a", func(t *testing.T) { race() })
	t.Error("own")
}

func TestPassedOnRace(t *testing.T) {
	if !t.Run("a", func(t *testing.T) { race() }) {
		t.Error("a raced")
	}
}
`
	dir := t.TempDir()
	alonetest.Write(t, dir, "go.mod", "module scratch\n\ngo 1.25\n")
	alonetest.Write(t, dir, "a/a_test.go", races)
	report, again, _ := alonetest.Judged(t, dir, "-race")
	var got []string
	for _, suite := range alonetest.SuitesOf(t, report) {
		failures, err := alonetest.Counted(t, suite, again)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range failures {
			got = append(got, f.Name)
		}
	}
	slices.Sort(got)
	if want := []string{"TestOwnBesideRace", "TestOwnBesideRace/a", "TestOwnRace", "TestOwnRace/a", "TestPassedOnRace/a"}; !slices.Equal(got, want) {
		t.Errorf("counted %q, want %q\n%s", got, want, report)
	}
}

// What a test says of itself stands on the line after its own "--- FAIL:".
func TestOwnFailureIsReadFromTheReport(t *testing.T) {
	fails := func() (bool, error) { return false, errors.New("asked") }
	for text, want := range map[string]struct {
		line string
		own  bool
	}{
		"--- FAIL: TestX (0.00s)\n    " + alone.FailedByCall + "\n":                                    {alone.FailedByCall, false},
		"--- FAIL: TestX (0.00s)\n    " + alone.FailedByRace + "\n":                                    {alone.FailedByRace, true},
		"=== RUN   TestX\n    --- FAIL: TestX (0.00s)\n        " + alone.FailedByCall + "\n":           {alone.FailedByCall, false},
		"--- FAIL: TestX (0.00s)\n    --- FAIL: TestX/a (0.00s)\n        " + alone.FailedByCall + "\n": {},
		"    " + alone.FailedByCall + "\n--- FAIL: TestX (0.00s)\n    a_test.go:3: no\n":               {},
		"--- FAIL: TestX (0.00s)": {},
		"panic: no":               {},
	} {
		c := alone.Case{Name: "TestX", Failure: &alone.Text{Text: text}}
		if got := alone.OwnFailure(c); got != want.line {
			t.Errorf("%q says %q, want %q", text, got, want.line)
		}
		if own, err := alone.ByItself(c, fails); own != want.own || (err == nil) != own {
			t.Errorf("%q: counts %v (%v), want %v and to ask the run made for it otherwise", text, own, err, want.own)
		}
	}
	if got := alone.OwnFailure(alone.Case{Name: "TestX"}); got != "" {
		t.Errorf("a test that passed says %q", got)
	}
}
