package main

import (
	"cmp"
	"fmt"
	"math"
	"slices"
)

// The kinds of shard.
const (
	kindGo       = "go"
	kindSQLite   = "features-sqlite"
	kindPostgres = "features-postgres"
	kindE2E      = "e2e"
)

// The classes: a light shard starts no Docker sibling and no browser, a docker
// one needs Postgres or a browser, run directly or through a Go package or a
// feature file (members.go).
const (
	classLight  = "light"
	classDocker = "docker"
)

// Plan is ci/shards.json.
type Plan struct {
	Build          string  `json:"build"`
	TargetSeconds  float64 `json:"target_seconds"`
	DefaultSeconds float64 `json:"default_seconds"`
	Shards         []Shard `json:"shards"`
	// Pinned is the one part of the plan written by hand, at most 10 entries
	// (ci/repocheck); a regeneration carries it over.
	Pinned []Pin `json:"pinned"`
}

// Pin keeps a member on amd64: its subject is the real-time Limit ("40s"),
// which Reason names.
type Pin struct {
	Member string `json:"member"`
	Limit  string `json:"limit"`
	Reason string `json:"reason"`
}

// Shard is one unit of test work. Members are Go packages ("./ci/cause") or
// feature and spec files, relative to the repository root.
type Shard struct {
	ID      string  `json:"id"`
	Kind    string  `json:"kind"`
	Class   string  `json:"class"`
	Seconds float64 `json:"seconds"`
	// Workers is the Playwright worker count of an e2e shard.
	Workers int      `json:"workers,omitempty"`
	Members []string `json:"members"`
	// A part of a split spec or Go package has one of the two: the tests it runs,
	// or Rest, every test of the member the other parts do not list.
	Tests []string `json:"tests,omitempty"`
	Rest  bool     `json:"rest,omitempty"`
}

// aloneMembers share their shard with no other member, whatever they record:
// their time on a slow node is far above what the plan records for them, so a
// neighbour would take them near the shard's bound. Each part of one that is
// split is a shard of its own too.
var aloneMembers = []string{
	// Its tests start containers and whole shard runs.
	"./ci/repocheck",
}

type bin struct {
	seconds float64
	members []string
	// alone takes no further member.
	alone bool
	// Of a part of a split member.
	tests []string
	rest  bool
}

// bins packs the members, and cuts a spec or a Go package that is above the
// target into its parts.
func bins(list []member) []bin {
	var out []bin
	for _, b := range accompany(pack(list), list) {
		if len(b.members) == 1 {
			i := slices.IndexFunc(list, func(m member) bool { return m.name == b.members[0] })
			if parts := splitParts(list[i]); parts != nil {
				out = append(out, parts...)
				continue
			}
		}
		out = append(out, b)
	}
	return out
}

// pack puts the members, longest first, each into the first bin it fits in
// without passing the target. A member above the target fits in none, so it is
// alone, and so is one of aloneMembers.
func pack(list []member) []bin {
	list = slices.Clone(list)
	slices.SortFunc(list, func(a, b member) int {
		return cmp.Or(cmp.Compare(b.seconds, a.seconds), cmp.Compare(a.name, b.name))
	})
	var bins []bin
	for _, m := range list {
		alone := slices.Contains(aloneMembers, m.name)
		i := slices.IndexFunc(bins, func(b bin) bool { return !alone && !b.alone && b.seconds+m.seconds <= targetSeconds })
		if i < 0 {
			i = len(bins)
			bins = append(bins, bin{alone: alone})
		}
		bins[i].seconds += m.seconds
		bins[i].members = append(bins[i].members, m.name)
	}
	return bins
}

// accompany gives each bin whose packages leave no coverage counters the
// quickest package that leaves some, from a bin that keeps another such one:
// ci/shard.sh fails a green shard that counted nothing, which is how a run that
// lost its counters looks. That may take the bin past the target by the little
// the package takes. With no package to spare the bins stay as they are.
func accompany(bins []bin, list []member) []bin {
	counted := map[string]member{} // by name, the members that leave counters
	for _, m := range list {
		if !m.uncounted {
			counted[m.name] = m
		}
	}
	for i := range bins {
		if len(countedIn(bins[i], counted)) > 0 {
			continue
		}
		if from, m := quickestSpare(bins, counted); from >= 0 {
			bins[from].seconds -= m.seconds
			bins[from].members = slices.DeleteFunc(bins[from].members, func(name string) bool { return name == m.name })
			bins[i].seconds += m.seconds
			bins[i].members = append(bins[i].members, m.name)
		}
	}
	return bins
}

// countedIn is the members of a bin that are among counted.
func countedIn(b bin, counted map[string]member) []member {
	var in []member
	for _, name := range b.members {
		if m, ok := counted[name]; ok {
			in = append(in, m)
		}
	}
	return in
}

// quickestSpare is the quickest counted member of the bins that hold another
// one, and the index of its bin, which is -1 when there is none.
func quickestSpare(bins []bin, counted map[string]member) (from int, quickest member) {
	from = -1
	for i, b := range bins {
		spare := countedIn(b, counted)
		if len(spare) < 2 {
			continue
		}
		m := slices.MinFunc(spare, func(a, b member) int { return cmp.Compare(a.seconds, b.seconds) })
		if from < 0 || m.seconds < quickest.seconds {
			from, quickest = i, m
		}
	}
	return from, quickest
}

// shards packs each group of the list apart, in the order of the groups given.
func shards(kind string, list []member, groups []string, shape func(group string) Shard) []Shard {
	var out []Shard
	for _, group := range groups {
		of := slices.DeleteFunc(slices.Clone(list), func(m member) bool { return m.group != group })
		for _, b := range bins(of) {
			s := shape(group)
			s.ID = fmt.Sprintf("%s-%02d", kind, len(out)+1)
			s.Kind = kind
			s.Seconds = math.Round(b.seconds*10) / 10
			slices.Sort(b.members)
			s.Members = b.members
			s.Tests, s.Rest = b.tests, b.rest
			out = append(out, s)
		}
	}
	return out
}

func classShard(group string) Shard { return Shard{Class: group} }

// specShard is the shape of an e2e shard: a browser, and one worker but for the
// spec that compares two.
func specShard(project string) Shard {
	s := Shard{Class: classDocker, Workers: 1}
	if project == projectIsolation {
		s.Workers = 2
	}
	return s
}

// cutPlan cuts every member into shards. The Playwright projects stay apart, so
// that the lists specs' store is never one another spec has filled.
func cutPlan(build string, m members) Plan {
	classes := []string{classLight, classDocker}
	projects := []string{projectIsolation, projectLists, projectChromium}
	return Plan{
		Build:          build,
		TargetSeconds:  targetSeconds,
		DefaultSeconds: defaultSeconds,
		Shards: slices.Concat(
			shards(kindGo, m.goPackages, classes, classShard),
			shards(kindSQLite, m.sqlite, classes, classShard),
			shards(kindPostgres, m.postgres, classes, classShard),
			shards(kindE2E, m.specs, projects, specShard),
		),
	}
}
