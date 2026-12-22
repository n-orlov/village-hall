package main

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path"
	"slices"
	"strings"
)

// A spec file above the target is cut into parts by test title. Each part but
// one lists the titles it runs (Shard.Tests); the last, the rest part
// (Shard.Rest), runs every test of the file that no other part lists. So a test
// added or renamed after the plan was cut still runs, in the rest part, once.

// The flags of `npx playwright test` that take a part's test list.
const (
	flagTestList       = "--test-list"
	flagTestListInvert = "--test-list-invert"
)

// titleSeparator joins the titles of a test's path (its describes, then its
// own), in Playwright's JUnit names and in its test lists.
const titleSeparator = " › "

// specParts is the parts of a spec above the target, or nil when it stays
// whole. The tests' times are scaled to the file's, whose hooks no test's time
// holds. The part with the least time takes the rest.
func specParts(m member) []bin {
	var sum float64
	for _, t := range m.tests {
		sum += t.seconds
	}
	if m.seconds <= targetSeconds || sum <= 0 {
		return nil
	}
	parts := pack(scaled(m.tests, m.seconds/sum))
	if len(parts) < 2 {
		return nil
	}
	asParts(parts, m.name)
	return parts
}

// scaled is a copy of tests with each time multiplied by factor.
func scaled(tests []member, factor float64) []member {
	out := slices.Clone(tests)
	for i := range out {
		out[i].seconds *= factor
	}
	return out
}

// asParts turns bins of test titles into the parts of spec.
func asParts(parts []bin, spec string) {
	rest := 0
	for i, p := range parts {
		if p.seconds <= parts[rest].seconds {
			rest = i
		}
	}
	for i := range parts {
		titles := parts[i].members
		slices.Sort(titles)
		parts[i].members = []string{spec}
		if i == rest {
			parts[i].rest = true
		} else {
			parts[i].tests = titles
		}
	}
}

// testsOf is a spec's recorded tests, in the order of their titles.
func testsOf(times map[string]float64) []member {
	var list []member
	for title, seconds := range times {
		list = append(list, member{name: title, seconds: seconds})
	}
	slices.SortFunc(list, func(a, b member) int { return cmp.Compare(a.name, b.name) })
	return list
}

// selection is what Playwright needs beside the spec file to run the shard id:
// the flag and the lines of its test list. Both are empty for a shard that runs
// its files whole.
func selection(p Plan, id string) (flag string, lines []string, err error) {
	i := slices.IndexFunc(p.Shards, func(s Shard) bool { return s.ID == id })
	if i < 0 {
		return "", nil, fmt.Errorf("the plan has no shard %q", id)
	}
	shard := p.Shards[i]
	if !shard.Rest && len(shard.Tests) == 0 {
		return "", nil, nil
	}
	if len(shard.Members) != 1 {
		return "", nil, fmt.Errorf("shard %s is a part of %d spec files, not of one", id, len(shard.Members))
	}
	spec := shard.Members[0]
	flag, titles := partTitles(p, shard, spec)
	for _, title := range titles {
		// The file is named as Playwright knows it: from the config's directory.
		lines = append(lines, path.Base(spec)+titleSeparator+title)
	}
	if len(lines) == 0 {
		return "", nil, fmt.Errorf("shard %s is the rest of %s, but no part of it lists a test", id, spec)
	}
	return flag, lines, nil
}

// partTitles is the flag of a part of spec and the titles of its list: its own,
// or for the rest part those of every part of its kind, to leave out.
func partTitles(p Plan, shard Shard, spec string) (string, []string) {
	if !shard.Rest {
		return flagTestList, shard.Tests
	}
	var titles []string
	for _, other := range p.Shards {
		if other.Kind == shard.Kind && slices.Contains(other.Members, spec) {
			titles = append(titles, other.Tests...)
		}
	}
	return flagTestListInvert, titles
}

// writeSelection writes the test list of the shard id to list and returns the
// flag to pass it with. A shard that runs its files whole gets neither.
func writeSelection(planFile, id, list string) (string, error) {
	if list == "" {
		return "", errors.New("-select needs -list <file>")
	}
	p, err := loadPlan(planFile)
	if err != nil {
		return "", err
	}
	flag, lines, err := selection(p, id)
	if err != nil || flag == "" {
		return "", err
	}
	data := []byte(strings.Join(lines, "\n") + "\n")
	return flag, os.WriteFile(list, data, 0o644) //nolint:gosec // G306: a list of test titles
}
