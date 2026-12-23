// Package alone judges the failed parents of a Go shard: a test with subtests that
// failed counts among the shard's failed tests only when it would have failed had
// its subtests passed (docs/ci.md "The second opinion"). It reads the shard's JUnit
// file and says which parents to run again (this file), changes their test files so
// that what the subtests check holds (neutral.go, held.go, learned.go and what they
// use), and reads what those runs came to (propagated.go).
//
// The tests that hold it to real runs take long, so they are packages of their own,
// which the shard plan can put on different nodes: controls and established.
package alone

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Red is why a shard gets no second opinion.
type Red string

func (r Red) Error() string { return string(r) }

// Redf is a Red error with a format.
func Redf(format string, args ...any) error { return Red(fmt.Sprintf(format, args...)) }

// Text is what an element holds.
type Text struct {
	Text string `xml:",chardata"`
}

// Property is one of a case's properties.
type Property struct {
	Name  string `xml:"name,attr"`
	Value string `xml:"value,attr"`
}

// Case is a testcase of a JUnit file.
type Case struct {
	Classname  string     `xml:"classname,attr"`
	Name       string     `xml:"name,attr"`
	Status     string     `xml:"status,attr"` // Godog's
	Time       string     `xml:"time,attr"`
	Failure    *Text      `xml:"failure"`
	Errors     []Text     `xml:"error"`
	Properties []Property `xml:"properties>property"`
}

// Failed tells whether the case holds a failure or an error.
func (c Case) Failed() bool { return c.Failure != nil || len(c.Errors) > 0 }

// is: the two are of one test.
func (c Case) is(other Case) bool { return c.Classname == other.Classname && c.Name == other.Name }

// Suite is a testsuite of a JUnit file.
type Suite struct {
	Name  string `xml:"name,attr"`
	Cases []Case `xml:"testcase"`
}

// ReadSuites reads a shard's JUnit file. A file that is not there, or cannot be
// read as one, is of a run that did not end as it should have: red.
func ReadSuites(dir, name string) ([]Suite, error) {
	data, err := os.ReadFile(filepath.Join(dir, name)) //nolint:gosec // G304: a shard's result in the named directory
	if errors.Is(err, fs.ErrNotExist) {
		return nil, Redf("it left no %s", name)
	}
	if err != nil {
		return nil, err
	}
	var file struct {
		Suites []Suite `xml:"testsuite"`
	}
	if err := xml.Unmarshal(Legal(data), &file); err != nil {
		return nil, Redf("%s cannot be read: %v", name, err)
	}
	return file.Suites, nil
}

// The starts of the lines by which the Go runtime ends a test binary: what had
// not run yet never does, and is in no report.
var crashLine = regexp.MustCompile(`(?m)^(panic|fatal error): `)

// FailedCases are the failed cases of a `go test` report. It is red when one of
// those says no test (a build error, a package failure), or a run that did not
// finish.
func FailedCases(dir, name string) (failed []Case, err error) {
	suites, err := ReadSuites(dir, name)
	if err != nil {
		return nil, err
	}
	for _, suite := range suites {
		for _, c := range suite.Cases {
			if !c.Failed() {
				continue
			}
			if err := aTest(suite.Name, c); err != nil {
				return nil, err
			}
			failed = append(failed, c)
		}
	}
	return failed, nil
}

// aTest: the failed case is of one test, and the run went on after it.
func aTest(suite string, c Case) error {
	if c.Name == "TestMain" {
		return Redf("package %s failed without naming a test (a build error, or a failure outside its tests)", suite)
	}
	if c.Failure != nil && (crashLine.MatchString(c.Failure.Text) || !strings.Contains(c.Failure.Text, "--- FAIL: "+c.Name+" (")) {
		return Redf("%s of %s ended its test binary: the tests after it did not run", c.Name, c.Classname)
	}
	return nil
}

// Under tells whether the test is a subtest of the parent, at any depth. A "/" of a go
// shard's names is a level and nothing else (ci/go-test-names.sh writes a "/" of
// a subtest's own name "~s"), so the report's order does not matter.
func Under(name, parent string) bool { return strings.HasPrefix(name, parent+"/") }

// parent: a subtest of the case failed.
func parent(failed []Case, c Case) bool {
	return slices.ContainsFunc(failed, func(o Case) bool {
		return o.Classname == c.Classname && Under(o.Name, c.Name)
	})
}

// Independent leaves out a test that failed only because a subtest did, whether Go
// failed it or a call that it made because of the failure (propagated.go). again is
// the report of the runs of the parents as if their subtests passed.
func Independent(failed []Case, again func() ([]Suite, error)) ([]Case, error) {
	var out []Case
	for _, c := range failed {
		counts := !parent(failed, c)
		if !counts {
			var err error
			fails := func() (bool, error) { return FailsAlone(again, c) }
			if counts, err = byItself(c, fails); err != nil {
				return nil, err
			}
		}
		if counts {
			out = append(out, c)
		}
	}
	return out, nil
}

// Lowest are the failed tests without a failed subtest. When they are too many
// for a second opinion by themselves, no parent of them is judged.
func Lowest(failed []Case) []Case {
	return slices.DeleteFunc(slices.Clone(failed), func(c Case) bool { return parent(failed, c) })
}

// FailsAlone tells whether the test failed in the run that was made for it. The report holds
// the runs of other parents too, in which this one fails through them alone.
func FailsAlone(alone func() ([]Suite, error), c Case) (bool, error) {
	suites, err := alone()
	if err == nil {
		// A run that crashed says nothing of the parent it was made for.
		err = crashed(suites, c.Classname)
	}
	if err != nil {
		return false, err
	}
	found, fails := false, false
	for _, suite := range suites {
		for _, again := range suite.Cases {
			if again.is(c) {
				found, fails = true, fails || ownFailure(again) != ""
			}
		}
	}
	if !found {
		return false, Redf("%s of %s was not judged: the run of its parents alone does not hold it", c.Name, c.Classname)
	}
	return fails, nil
}

// crashed says which test of the package ended its test binary, nil for none.
func crashed(suites []Suite, pkg string) error {
	for _, suite := range suites {
		for _, c := range suite.Cases {
			if c.Classname != pkg || !c.Failed() {
				continue
			}
			if err := aTest(suite.Name, c); err != nil {
				return err
			}
		}
	}
	return nil
}

// Parents is a line to each failed test with a failed subtest: its package,
// the -run pattern of its top-level test, whole, its name, and how many seconds the
// run may take, with tabs between.
func Parents(failed []Case) []string {
	var lines []string
	for _, c := range failed {
		if ownFailure(c) == FailedByRace || !parent(failed, c) {
			continue
		}
		top, _, _ := strings.Cut(c.Name, "/")
		lines = append(lines, fmt.Sprintf("%s\t^%s$\t%s\t%d", c.Classname, regexp.QuoteMeta(top), c.Name, seconds(failed, c.Classname, top)))
	}
	return lines
}

// seconds is what a run may take: twice as long as the first one of the
// top-level test took, and a minute.
func seconds(failed []Case, pkg, top string) int {
	for _, c := range failed {
		if seconds, err := strconv.ParseFloat(c.Time, 64); err == nil && c.Classname == pkg && c.Name == top {
			return 60 + int(2*seconds)
		}
	}
	return 60
}

// Write writes the lines of Parents to file, and beside it the overlay to run them
// under (neutral.go), made of the overlay base.
func Write(repo string, lines []string, file, base string) error {
	var packages, parents []string
	for _, line := range lines {
		fields := strings.Split(line, "\t")
		if !slices.Contains(packages, fields[0]) {
			packages = append(packages, fields[0])
		}
		parents = append(parents, fields[2])
	}
	if err := writeOverlay(repo, base, file+".overlay.json", packages, parents, nil); err != nil {
		return err
	}
	return os.WriteFile(file, []byte(strings.Join(lines, "\n")+"\n"), 0o644) //nolint:gosec // G306: a list of tests
}

// Learn writes to out the overlay for one parent of a package, as Write does, with
// what the failures noted in the file tell (learned.go).
func Learn(repo, base, file, out, pkg, parent string) error {
	failures, err := readFailures(file)
	if err != nil {
		return err
	}
	return writeOverlay(repo, base, out, []string{pkg}, []string{parent}, failures)
}

// Legal replaces what XML does not allow, which Playwright writes into a title,
// byte for byte, so that offsets in the result are offsets in the file.
func Legal(data []byte) []byte {
	out := bytes.Clone(data)
	for i := 0; i < len(out); {
		r, size := utf8.DecodeRune(out[i:])
		switch {
		case r < 0x20 && r != '\t' && r != '\n' && r != '\r':
			out[i] = '?'
		case r == 0xFFFE || r == 0xFFFF:
			copy(out[i:], string(utf8.RuneError))
		}
		i += size
	}
	return out
}
