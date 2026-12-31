package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"slices"
	"strings"
)

// A spec file above the target is cut into parts by test title, and a Go package
// above it by top-level test function. Each part but one lists the tests it runs
// (Shard.Tests); the last, the rest part (Shard.Rest), runs every test of the
// file or package that no other part lists. So a test added or renamed after the
// plan was cut still runs, in the rest part, once. ci/shard.sh reads a Go part's
// tests from the plan itself; a spec's go through -select.

// A partSelection is what e2e/part-reporter.ts reads to run one part: the tests
// of the titles, or with Rest every test of the file but those. A title is a
// test's id (titleID), its describes and its own title joined by " › ", and is
// compared whole. Playwright refuses two tests of a file with one title path,
// and no two have one id, so a test is in exactly one part.
type partSelection struct {
	Tests []string `json:"tests"`
	Rest  bool     `json:"rest"`
}

// splitParts is the parts of a member above the target, or nil when it stays
// whole. The tests' weights are scaled to the member's time, which also holds a
// spec's hooks, that no test's time does, and is less than the sum of a Go
// package's tests that run side by side. The part with the least time takes the
// rest.
func splitParts(m member) []bin {
	if m.seconds <= targetSeconds || len(m.tests) < 2 {
		return nil
	}
	tests := weighted(m.tests)
	var sum float64
	for _, t := range tests {
		sum += t.seconds
	}
	parts := pack(scaled(tests, m.seconds/sum))
	if len(parts) < 2 {
		return nil
	}
	asParts(parts, m.name)
	return parts
}

// weighted is a copy of the recorded tests of a member with the weight each is
// packed by. That is its recorded time, when that is above zero. A skipped test
// without one weighs nothing. Any other test without one (the build gives no
// time, or zero) weighs the mean of those with one, or defaultSeconds when no
// test has one. When that leaves no weight at all, every test being skipped,
// each weighs defaultSeconds.
func weighted(tests []member) []member {
	mean := meanTime(tests)
	out := slices.Clone(tests)
	total := 0.0
	for i := range out {
		out[i].seconds = weight(out[i], mean)
		total += out[i].seconds
	}
	if total == 0 {
		for i := range out {
			out[i].seconds = defaultSeconds
		}
	}
	return out
}

// meanTime is the mean of the tests' usable times, or defaultSeconds when
// there is none.
func meanTime(tests []member) float64 {
	var sum, timed float64
	for _, t := range tests {
		if usable(t.seconds) {
			sum += t.seconds
			timed++
		}
	}
	if timed == 0 {
		return defaultSeconds
	}
	return sum / timed
}

// weight is the weight of one test, where mean is the mean of the timed ones.
func weight(t member, mean float64) float64 {
	switch {
	case usable(t.seconds):
		return t.seconds
	case t.skipped:
		return 0
	default:
		return mean
	}
}

// usable says whether a recorded duration can weigh a test.
func usable(seconds float64) bool { return seconds > 0 && !math.IsInf(seconds, 1) }

// scaled is a copy of tests with each time multiplied by factor.
func scaled(tests []member, factor float64) []member {
	out := slices.Clone(tests)
	for i := range out {
		out[i].seconds *= factor
	}
	return out
}

// asParts turns bins of tests into the parts of the member they are of.
func asParts(parts []bin, of string) {
	rest := 0
	for i, p := range parts {
		if p.seconds <= parts[rest].seconds {
			rest = i
		}
	}
	for i := range parts {
		titles := parts[i].members
		slices.Sort(titles)
		parts[i].members = []string{of}
		if i == rest {
			parts[i].rest = true
		} else {
			parts[i].tests = titles
		}
	}
}

// testsOf is a spec's recorded tests, in the order of their titles.
func testsOf(times map[string]testTime) []member {
	var list []member
	for title, t := range times {
		list = append(list, member{name: title, seconds: t.seconds, skipped: t.skipped})
	}
	slices.SortFunc(list, func(a, b member) int { return cmp.Compare(a.name, b.name) })
	return list
}

// goTestSeconds is the time of a Go test recorded with none: `go test` reports
// hundredths of a second, so it ran in less than half of one.
const goTestSeconds = 0.005

// goTestsOf is a package's recorded top-level tests, in the order of their
// names. A subtest runs with its top-level test, whose time holds its own.
func goTestsOf(times map[string]testTime) []member {
	tests := slices.DeleteFunc(testsOf(times), func(t member) bool { return strings.Contains(t.name, "/") })
	for i := range tests {
		if !tests[i].skipped {
			tests[i].seconds = max(tests[i].seconds, goTestSeconds)
		}
	}
	return tests
}

// keepWhole leaves a pinned Go package unsplit: its limit is one of the whole
// package (ci/pkgtime reads one testsuite of it).
func keepWhole(packages []member, pinned []Pin) {
	for i, p := range packages {
		if slices.ContainsFunc(pinned, func(pin Pin) bool { return pin.Member == p.name }) {
			packages[i].tests = nil
		}
	}
}

// selection is the part of a split spec that the shard id runs, or nil for a
// shard that runs its files whole.
func selection(p Plan, id string) (*partSelection, error) {
	i := slices.IndexFunc(p.Shards, func(s Shard) bool { return s.ID == id })
	if i < 0 {
		return nil, fmt.Errorf("the plan has no shard %q", id)
	}
	shard := p.Shards[i]
	if !shard.Rest && len(shard.Tests) == 0 {
		return nil, nil
	}
	if len(shard.Members) != 1 {
		return nil, fmt.Errorf("shard %s is a part of %d spec files, not of one", id, len(shard.Members))
	}
	part := partSelection{Tests: shard.Tests, Rest: shard.Rest}
	if part.Rest {
		part.Tests = titlesListed(p, shard)
	}
	if len(part.Tests) == 0 {
		return nil, fmt.Errorf("shard %s is the rest of %s, but no part of it lists a test", id, shard.Members[0])
	}
	return &part, nil
}

// titlesListed is the titles the parts of the rest part's file list.
func titlesListed(p Plan, rest Shard) []string {
	var titles []string
	for _, other := range p.Shards {
		if other.Kind == rest.Kind && slices.Contains(other.Members, rest.Members[0]) {
			titles = append(titles, other.Tests...)
		}
	}
	return titles
}

// writeSelection writes the partSelection of the shard id to list, and nothing
// for a shard that runs its files whole.
func writeSelection(planFile, id, list string) error {
	if list == "" {
		return errors.New("-select needs -list <file>")
	}
	p, err := loadPlan(planFile)
	if err != nil {
		return err
	}
	part, err := selection(p, id)
	if err != nil || part == nil {
		return err
	}
	data, err := json.Marshal(part)
	if err != nil {
		return err
	}
	return os.WriteFile(list, append(data, '\n'), 0o644) //nolint:gosec // G306: a list of test titles
}
