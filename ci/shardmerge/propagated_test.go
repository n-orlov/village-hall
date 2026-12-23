package main

import (
	"encoding/xml"
	"errors"
	"go/constant"
	"go/token"
	"go/types"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// realReport runs a scratch module's failing tests as ci/shard.sh runs a go
// shard, and gives the JUnit file they leave and the overlay flag.
func realReport(t *testing.T, dir string, flags ...string) (report []byte, overlay string) {
	t.Helper()
	names := t.TempDir()
	script, err := filepath.Abs("../go-test-names.sh")
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("sh", script, names).CombinedOutput(); err != nil {
		t.Fatalf("%s: %v\n%s", script, err, out)
	}
	overlay = "-overlay=" + filepath.Join(names, "overlay.json")
	file := filepath.Join(names, "junit.xml")
	failedRun(t, scratchGo(dir, append([]string{"run", "gotest.tools/gotestsum@v1.13.0", "--junitfile", file,
		"--packages", "./...", "--", "-count=1", "-cover", "-coverpkg=./...", overlay}, flags...)...))
	if report, err = os.ReadFile(file); err != nil {
		t.Fatal(err)
	}
	return report, overlay
}

// judgedReport is realReport and what ci/shard.sh does next: the parents that
// ci/shardmerge -alone names run again, each subtest's failure kept to itself.
// alone is that run's JUnit file, nil when there was nothing to run.
func judgedReport(t *testing.T, dir string, flags ...string) (report, alone []byte, overlay string) {
	t.Helper()
	report, overlay = realReport(t, dir, flags...)
	out := t.TempDir()
	write(t, out, "junit-go-01.xml", string(report))
	selected := filepath.Join(out, "selected")
	var said strings.Builder
	args := []string{"-repo", dir, "-dir", out, "-alone", "go-01", "-select", selected, "-overlay", strings.TrimPrefix(overlay, "-overlay=")}
	if code := run(args, &said, &said); code != 0 {
		t.Fatalf("exit %d: %s", code, said.String())
	}
	if _, err := os.Stat(selected); errors.Is(err, fs.ErrNotExist) {
		return report, nil, overlay
	}
	const each = `file=$1; shift; tab=$(printf '\t')
while IFS="$tab" read -r pkg pattern skip; do go test -json -count=1 "$@" -run "$pattern" "$pkg" < /dev/null; done < "$file"; exit 1`
	file := filepath.Join(out, "alone.xml")
	cmd := scratchGo(dir, append([]string{"run", "gotest.tools/gotestsum@v1.13.0", "--junitfile", file,
		"--raw-command", "--", "sh", "-c", each, "each", selected, "-cover", "-coverpkg=./...", "-vet=off",
		"-overlay=" + selected + ".overlay.json"}, flags...)...)
	cmd.Env = append(cmd.Env, "GOTEST_SUBTESTS_ALONE=1")
	failedRun(t, cmd)
	alone, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return report, alone, overlay
}

func suitesOf(t *testing.T, report []byte) []junitSuite {
	t.Helper()
	var file struct {
		Suites []junitSuite `xml:"testsuite"`
	}
	if err := xml.Unmarshal(report, &file); err != nil {
		t.Fatal(err)
	}
	return file.Suites
}

// A test that failed through a subtest counts beside it when it would have
// failed anyway, and not when it only passed the failure on by a call of its own.
// The tests of testdata/propagated are named for which they are.
func TestPassedOnFailuresDoNotCount(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("testdata/propagated")); err != nil {
		t.Fatal(err)
	}
	report, again, _ := judgedReport(t, dir)
	judged := map[string]bool{}
	for _, suite := range suitesOf(t, report) {
		for _, c := range suite.Cases {
			name := c.Name[strings.LastIndex(c.Name, "/")+1:]
			passedOn, own := strings.Contains(name, "PassedOn"), strings.HasPrefix(name, "TestOwn")
			if !passedOn && !own {
				continue
			}
			judged[name] = true
			said := ownFailuresOf(c)
			if len(said.own) == 0 || len(said.subtests) == 0 {
				t.Errorf("%s did not fail both ways:\n%+v", c.Name, c.Failure)
				continue
			}
			alone := func() ([]callStack, error) {
				return aloneCalls(func() ([]junitSuite, error) { return suitesOf(t, again), nil }, c)
			}
			if got, err := said.byItself(dir, c.Classname, alone); err != nil || got != own {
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
	write(t, dir, "go.mod", "module scratch\n\ngo 1.25\n")
	write(t, dir, "a/a_test.go", races)
	report, again, _ := judgedReport(t, dir, "-race")
	var got []string
	for _, suite := range suitesOf(t, report) {
		failures, err := independent(dir, slices.DeleteFunc(suite.Cases, func(c junitCase) bool { return !c.failed() }),
			func() ([]junitSuite, error) { return suitesOf(t, again), nil })
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range failures {
			got = append(got, f.name)
		}
	}
	slices.Sort(got)
	if want := []string{"TestOwnBesideRace", "TestOwnBesideRace/a", "TestOwnRace", "TestOwnRace/a", "TestPassedOnRace/a"}; !slices.Equal(got, want) {
		t.Errorf("counted %q, want %q\n%s", got, want, report)
	}
}

// What a test says of its failures stands on the lines after its own "--- FAIL:".
func TestOwnFailuresAreReadFromTheReport(t *testing.T) {
	c := junitCase{Classname: "scratch/a", Name: "TestX", Failure: &junitText{Text: "=== RUN   TestX\n--- FAIL: TestX (0.00s)\n" +
		"    failing call: scratch/a_test.TestX.func1 a/a_test.go:12 > example.com/b%2ec.Check[...] c/c.go:3 > Error\n" +
		"    failing call of a subtest: scratch/a.TestX.func2 a/b_test.go:9 > Fatal\n" +
		"    --- FAIL: TestX/a (0.00s)\n    told of a failure: not said by TestX > Run\n"}}
	said := ownFailuresOf(c)
	want := ownFailures{
		own:      []callStack{{[]call{{"scratch/a_test.TestX.func1", "a/a_test.go", 12}, {"example.com/b%2ec.Check[...]", "c/c.go", 3}}, "Error"}},
		subtests: []callStack{{[]call{{"scratch/a.TestX.func2", "a/b_test.go", 9}}, "Fatal"}},
	}
	if !reflect.DeepEqual(said, want) {
		t.Errorf("read %+v, want %+v", said, want)
	}
	if got := said.packages(c.Classname); !slices.Equal(got, []string{"scratch/a", "example.com/b.c"}) {
		t.Errorf("the packages are %q", got)
	}
	// A race is no call of the test's code: there is nothing to judge.
	raced := ownFailuresOf(junitCase{Name: "TestX", Failure: &junitText{Text: "--- FAIL: TestX (0.00s)\n    " + failedByItselfToo + "\n"}})
	if own, err := raced.byItself("", "scratch/a", nil); !own || err != nil {
		t.Errorf("a race counts %v (%v), want true", own, err)
	}
	if own, err := (ownFailures{}).byItself("", "scratch/a", nil); own || err != nil {
		t.Errorf("a parent that said nothing counts %v (%v), want false", own, err)
	}
	if _, err := said.byItself(t.TempDir(), "scratch/a", nil); err == nil {
		t.Error("judged a test without its source")
	}
}

// What a run without the failures is known to compute, and what it is not.
func TestConstantsOfTheRunThatWouldHaveBeen(t *testing.T) {
	five, two, no := constant.MakeInt64(5), constant.MakeInt64(2), constant.MakeBool(false)
	for _, c := range []struct {
		x    constant.Value
		op   token.Token
		y    constant.Value
		want constant.Value
	}{
		{five, token.GTR, two, constant.MakeBool(true)},
		{five, token.SUB, two, constant.MakeInt64(3)},
		{five, token.MUL, two, noConstant},
		{no, token.NEQ, no, no},
		{nilConstant, token.EQL, nilConstant, constant.MakeBool(true)},
		{constant.MakeString("a"), token.ADD, constant.MakeString("b"), noConstant},
		{five, token.EQL, noConstant, noConstant},
		{noConstant, token.EQL, noConstant, noConstant},
		{five, token.EQL, nil, nil},
	} {
		if got := binary(c.x, c.op, c.y); got != c.want {
			t.Errorf("%v %s %v is %v, want %v", c.x, c.op, c.y, got, c.want)
		}
	}
	for zero, of := range map[constant.Value]types.Type{
		no:                    types.Typ[types.Bool],
		constant.MakeInt64(0): types.Typ[types.Uint8],
		nilConstant:           types.NewSlice(types.Typ[types.Int]),
		noConstant:            types.NewStruct(nil, nil),
	} {
		if got := zeroOf(of); got != zero {
			t.Errorf("the zero of %s is %v, want %v", of, got, zero)
		}
	}
	if got := zeroOf(types.Typ[types.Float64]); got != noConstant {
		t.Errorf("the zero of a float is %v", got)
	}
	if got := zeroOf(types.Typ[types.UntypedNil]); got != nilConstant {
		t.Errorf("the zero of nil is %v", got)
	}
}
