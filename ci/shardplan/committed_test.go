package main

import (
	"path"
	"slices"
	"strings"
	"testing"
)

// The committed plan keeps worker-isolation.spec.ts on two workers, and no
// shard mixes a spec of the `lists` project with another, so those specs share
// no store with other specs (e2e/playwright.config.ts).
func TestCommittedPlanKeepsTheStoresApart(t *testing.T) {
	lists, err := listSpecPatterns("../..")
	if err != nil {
		t.Fatal(err)
	}
	p := readPlan(t, "../shards.json")
	isolation, listShards := 0, 0
	for _, s := range p.Shards {
		if s.Kind != kindE2E {
			continue
		}
		var projects []string
		for _, m := range s.Members {
			projects = append(projects, specProject(path.Base(m), lists))
		}
		slices.Sort(projects)
		projects = slices.Compact(projects)
		if len(projects) != 1 {
			t.Errorf("%s mixes the projects %s", s.ID, strings.Join(projects, ", "))
			continue
		}
		want := 1
		switch projects[0] {
		case projectIsolation:
			isolation++
			want = 2
		case projectLists:
			listShards++
		}
		if s.Workers != want {
			t.Errorf("%s (%s) has %d workers, want %d", s.ID, projects[0], s.Workers, want)
		}
	}
	if isolation != 1 || listShards == 0 {
		t.Errorf("%d shards hold %s and %d hold lists specs", isolation, isolationSpec, listShards)
	}
}

// The committed plan holds each package of aloneMembers in a shard with nothing
// else, or each part of it in one.
func TestCommittedPlanKeepsTheLongPackagesAlone(t *testing.T) {
	p := readPlan(t, "../shards.json")
	for _, name := range aloneMembers {
		var holding [][]string
		whole, shared := 0, false
		for _, s := range p.Shards {
			if s.Kind == kindGo && slices.Contains(s.Members, name) {
				holding = append(holding, s.Members)
				shared = shared || len(s.Members) != 1
				if !s.Rest && len(s.Tests) == 0 {
					whole++
				}
			}
		}
		if len(holding) == 0 || shared || (whole != 0 && len(holding) != 1) {
			t.Errorf("%s is in the go shards %q, want shards of its own", name, holding)
		}
	}
}
