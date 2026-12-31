package main

import (
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// The JUnit files of a build the planner reads, as the pipeline archives them
// under ci-results/.
const (
	goJUnit       = "junit-go.xml"
	sqliteJUnit   = "junit-features-gotestsum.xml"
	postgresJUnit = "junit-features-postgres-gotestsum.xml"
	e2eJUnit      = "junit-playwright.xml"
)

type junitFile struct {
	Suites []struct {
		Name  string      `xml:"name,attr"`
		Time  float64     `xml:"time,attr"`
		Cases []junitCase `xml:"testcase"`
	} `xml:"testsuite"`
}

type junitCase struct {
	Name       string    `xml:"name,attr"`
	Time       float64   `xml:"time,attr"`
	Skipped    *struct{} `xml:"skipped"`
	Properties []struct {
		Name  string `xml:"name,attr"`
		Value string `xml:"value,attr"`
	} `xml:"properties>property"`
}

// idProperty holds the id of a spec's test (e2e/part-reporter.ts).
const idProperty = "shard-plan-title-id"

// The start of a title's own text that reads like an escape in an id.
var escapeLike = regexp.MustCompile(`\\(u[0-9a-f]{4})`)

// titleID is the id of a spec's test: its title path, as e2e/part-reporter.ts
// computes it from the test. That reporter appends its idProperty after the
// test's own annotations, which may be written under the same name, so the last
// one is read. A report made without the reporter has none of its own, and the
// name is all there is.
func titleID(c junitCase) string {
	for _, p := range slices.Backward(c.Properties) {
		if p.Name == idProperty {
			return p.Value
		}
	}
	return escapeLike.ReplaceAllString(c.Name, `\u005c$1`)
}

// xmlExact is what a parser needs changed to read a JUnit file's titles as they
// were written: XML turns a carriage return that is not a character reference
// into a line feed, and refuses U+FFFE and U+FFFF, which Playwright writes.
var xmlExact = strings.NewReplacer("\r", "&#xD;", "\ufffe", "\ufffd", "\uffff", "\ufffd")

// timings are a build's recorded seconds.
type timings struct {
	goPackages map[string]float64 // by import path
	// Each test of a package, subtests included, by its name.
	goTests map[string]map[string]testTime
	specs   map[string]float64 // by spec file name
	// Each test of a spec, by its id (titleID).
	specTests map[string]map[string]testTime
	// The mean seconds of one run of a scenario, by its Go subtest name, on
	// each database leg.
	sqlite, postgres map[string]float64
}

func readJUnit(path string) (junitFile, error) {
	var f junitFile
	data, err := os.ReadFile(path) //nolint:gosec // G304: the JUnit directory is the tool's own command-line argument
	if err != nil {
		return f, err
	}
	if err := xml.Unmarshal([]byte(xmlExact.Replace(string(data))), &f); err != nil {
		return f, fmt.Errorf("%s: %w", path, err)
	}
	if len(f.Suites) == 0 {
		return f, fmt.Errorf("%s: no testsuite in it", path)
	}
	return f, nil
}

// suiteTimes sums the time of the suites of one name.
func suiteTimes(f junitFile) map[string]float64 {
	times := map[string]float64{}
	for _, s := range f.Suites {
		times[s.Name] += s.Time
	}
	return times
}

// testTime is what a build recorded of one test of a spec or a Go package.
type testTime struct {
	seconds float64
	skipped bool // on every case of its title
}

// caseTimes sums the time of each test, by its id, of the suites of one name.
func caseTimes(f junitFile) map[string]map[string]testTime {
	times := map[string]map[string]testTime{}
	for _, s := range f.Suites {
		if times[s.Name] == nil {
			times[s.Name] = map[string]testTime{}
		}
		for _, c := range s.Cases {
			id := titleID(c)
			t, seen := times[s.Name][id]
			times[s.Name][id] = testTime{
				seconds: t.seconds + c.Time,
				skipped: c.Skipped != nil && (t.skipped || !seen),
			}
		}
	}
	return times
}

var repeatSuffix = regexp.MustCompile(`#\d+$`)

// scenarioTimes is the mean time of each scenario name among the TestFeatures
// subtests. Several scenarios (and outline rows) share a name, and Go numbers
// the repeats "#01", which is taken off.
func scenarioTimes(f junitFile) map[string]float64 {
	sum, count := map[string]float64{}, map[string]float64{}
	for _, s := range f.Suites {
		for _, c := range s.Cases {
			name, ok := strings.CutPrefix(c.Name, "TestFeatures/")
			if !ok {
				continue
			}
			name = repeatSuffix.ReplaceAllString(name, "")
			sum[name] += c.Time
			count[name]++
		}
	}
	for name := range sum {
		sum[name] /= count[name]
	}
	return sum
}

// subtestName is a scenario name as `go test` writes it in a subtest's name.
func subtestName(scenario string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return '_'
		}
		return r
	}, scenario)
}

func readTimings(dir string) (timings, error) {
	files := map[string]junitFile{}
	for _, name := range []string{goJUnit, sqliteJUnit, postgresJUnit, e2eJUnit} {
		f, err := readJUnit(filepath.Join(dir, name))
		if err != nil {
			return timings{}, err
		}
		files[name] = f
	}
	return timings{
		goPackages: suiteTimes(files[goJUnit]),
		goTests:    caseTimes(files[goJUnit]),
		specs:      suiteTimes(files[e2eJUnit]),
		specTests:  caseTimes(files[e2eJUnit]),
		sqlite:     scenarioTimes(files[sqliteJUnit]),
		postgres:   scenarioTimes(files[postgresJUnit]),
	}, nil
}
