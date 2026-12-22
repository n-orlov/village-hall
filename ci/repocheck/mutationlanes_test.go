// mutationlanes_test.go pins the balance of the Jenkinsfile's full-mutation
// units against their bound (per-package minutes and a headroom rule since
// board-61, after #55's core+streams+cli-core unit was cut at its 110-minute
// bound inside internal/cli#core; five units since the bound of a mutation unit
// is 120 minutes, R5, which four cannot keep headroom under). The five
// FULL_MUTATION units,
// summed over the per-package minutes measured in a full run
// (testdata/mutation_lane_minutes.json, #53) by ci/quality.json's
// mutation_go.lanes, plus a unit's own overhead, each predict at most the
// table's headroom fraction (70 %) of the unit's bound, the mutation entry of
// the Jenkinsfile's BOUND_MINUTES. Every package or part is in exactly one
// lane and has exactly one row, every lane sits in exactly one unit, Stryker
// rides with lane base, and the three parts of internal/server are not all in
// one unit. The prediction is a pure function of the Jenkinsfile text, the
// lanes and the table, fed the committed files and doctored copies.
package repocheck

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

type laneMinutes struct {
	Minutes float64 `json:"minutes"`
	Basis   string  `json:"basis"`
}

type laneTable struct {
	Overhead float64                `json:"unit_overhead_minutes"`
	Headroom float64                `json:"headroom_fraction"`
	Stryker  laneMinutes            `json:"stryker"`
	Packages map[string]laneMinutes `json:"packages"`
}

// copyTable is tb with its own map of packages, for doctoring.
func (tb laneTable) copyTable() laneTable {
	y := tb
	y.Packages = map[string]laneMinutes{}
	for p, m := range tb.Packages {
		y.Packages[p] = m
	}
	return y
}

// laneMinutesOf sums a lane's packages' measured minutes.
func (tb laneTable) laneMinutesOf(lanes map[string][]string, lane string) float64 {
	sum := 0.0
	for _, p := range lanes[lane] {
		sum += tb.Packages[p].Minutes
	}
	return sum
}

// maxServerPartsPerUnit: internal/server has three parts, so a unit with all
// three would run internal/server's whole mutation run alone.
const maxServerPartsPerUnit = 2

// unitMinutes sums a unit's lanes, plus Stryker when it holds lane base, plus
// the unit's own overhead.
func (tb laneTable) unitMinutes(lanes map[string][]string, unit []string) float64 {
	sum := tb.Overhead
	for _, l := range unit {
		sum += tb.laneMinutesOf(lanes, l)
		if l == "base" {
			sum += tb.Stryker.Minutes
		}
	}
	return sum
}

// fullMutationBoundRE is runFullMutation's per-unit limit in minutes.
var fullMutationBoundRE = regexp.MustCompile(`@Field final Map BOUND_MINUTES = \[shard: \d+, stability: \d+, mutation: (\d+)\]`)

// fullMutationUnit is what makes a full-mode unit a mutation unit, bound by
// that entry.
const fullMutationUnit = "def u = [name: m.name, kind: 'mutation', waitFor: m.waitFor,"

// fullMutationBound is the full-mode units' bound in minutes, 0 when the
// Jenkinsfile states none.
func fullMutationBound(jf string) float64 {
	m := fullMutationBoundRE.FindStringSubmatch(jf)
	if m == nil || !strings.Contains(jf, fullMutationUnit) {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return float64(n)
}

// tableProblems: every package or part of a lane is in exactly one lane and
// has a measured row with a basis, the table has no row for anything no lane
// holds, and Stryker, the overhead and the headroom fraction are usable.
func tableProblems(lanes map[string][]string, tb laneTable) []string {
	var problems []string
	if tb.Headroom <= 0 || tb.Headroom > 1 || tb.Overhead < 0 {
		problems = append(problems, "the lane table has no usable headroom fraction or unit overhead")
	}
	if tb.Stryker.Minutes <= 0 || tb.Stryker.Basis == "" {
		problems = append(problems, "the lane table has no measured minutes or no basis for Stryker")
	}
	inLane := map[string][]string{}
	for l, pkgs := range lanes {
		for _, p := range pkgs {
			inLane[p] = append(inLane[p], l)
		}
	}
	for p, ls := range inLane {
		if len(ls) > 1 {
			sort.Strings(ls)
			problems = append(problems, p+" is in "+strconv.Itoa(len(ls))+" lanes ("+strings.Join(ls, ",")+"), want exactly one")
		}
		if _, ok := tb.Packages[p]; !ok {
			problems = append(problems, "the lane table has no minutes for "+p)
		}
	}
	for p, m := range tb.Packages {
		if _, ok := inLane[p]; !ok {
			problems = append(problems, "the lane table has minutes for "+p+", which no lane of ci/quality.json holds")
		}
		if m.Minutes <= 0 || m.Basis == "" {
			problems = append(problems, p+" has no measured minutes or no basis for them")
		}
	}
	return problems
}

// laneBalanceProblems: exactly 5 units, every lane of quality.json in exactly
// one of them, the table well formed (tableProblems), the units' bound read
// from the Jenkinsfile, each unit's predicted minutes at most the headroom
// fraction of that bound, and no three internal/server parts in one unit.
func laneBalanceProblems(jf string, lanes map[string][]string, tb laneTable) []string {
	units := fullMutationLanes(jf)
	problems := append(fullLaneProblems(units, lanes), tableProblems(lanes, tb)...)
	bound := fullMutationBound(jf)
	if bound <= 0 {
		problems = append(problems, "runFullMutation states no bound in minutes for its units")
	}
	if len(problems) != 0 {
		sort.Strings(problems)
		return problems
	}
	isServerPart := func(l string) bool {
		for _, p := range lanes[l] {
			if strings.HasPrefix(p, "internal/server#") {
				return true
			}
		}
		return false
	}
	limit := tb.Headroom * bound
	for i, u := range units {
		parts := 0
		for _, l := range u {
			if isServerPart(l) {
				parts++
			}
		}
		if parts > maxServerPartsPerUnit {
			problems = append(problems, fmt.Sprintf("unit %d (%s) holds %d parts of internal/server, want at most %d", i+1, strings.Join(u, ","), parts, maxServerPartsPerUnit))
		}
		if m := tb.unitMinutes(lanes, u); m > limit {
			problems = append(problems, fmt.Sprintf("unit %d (%s) is predicted at %.1f minutes, over %.0f %% of its %.0f-minute bound (%.1f)", i+1, strings.Join(u, ","), m, tb.Headroom*100, bound, limit))
		}
	}
	sort.Strings(problems)
	return problems
}

func readLaneTable(t *testing.T) laneTable {
	t.Helper()
	var tb laneTable
	if err := json.Unmarshal([]byte(readRepoFile(t, "ci", "repocheck", "testdata", "mutation_lane_minutes.json")), &tb); err != nil {
		t.Fatal(err)
	}
	return tb
}

func readMutationLanes(t *testing.T) map[string][]string {
	t.Helper()
	var cfg struct {
		MutationGo struct {
			Lanes map[string][]string `json:"lanes"`
		} `json:"mutation_go"`
	}
	if err := json.Unmarshal([]byte(readRepoFile(t, "ci", "quality.json")), &cfg); err != nil {
		t.Fatal(err)
	}
	return cfg.MutationGo.Lanes
}

// copyLanes is lanes with its own lists, for doctoring.
func copyLanes(lanes map[string][]string) map[string][]string {
	y := map[string][]string{}
	for l, ps := range lanes {
		y[l] = append([]string(nil), ps...)
	}
	return y
}

// TestFullMutationUnitsAreBalancedFromTheLaneTable: the committed
// FULL_MUTATION passes the balance check; the same check fails on a
// Jenkinsfile that puts all three internal/server parts in one unit, on a unit
// holding all the heavy lanes, and on a table or lane list that drops a
// package, grows one, or lists one twice.
func TestFullMutationUnitsAreBalancedFromTheLaneTable(t *testing.T) {
	jf := readRepoFile(t, "Jenkinsfile")
	lanes := readMutationLanes(t)
	tb := readLaneTable(t)
	for _, p := range laneBalanceProblems(jf, lanes, tb) {
		t.Error(p)
	}
	bound := fullMutationBound(jf)
	for i, u := range fullMutationLanes(jf) {
		m := tb.unitMinutes(lanes, u)
		t.Logf("unit %d %v: predicted %.1f minutes, %.0f %% of its %.0f-minute bound", i+1, u, m, 100*m/bound, bound)
	}

	merged := replaceOnce(t,
		replaceOnce(t, jf, "lanes: 'server-ops,server-core'", "lanes: 'server-ops,server-core,server-streams'"),
		"lanes: 'logic,server-streams'", "lanes: 'logic'")
	if got := laneBalanceProblems(merged, lanes, tb); len(got) == 0 {
		t.Error("all three internal/server parts in one unit pass the balance check")
	} else if !strings.Contains(strings.Join(got, "\n"), "parts of internal/server") {
		t.Errorf("three server parts in one unit are not named as such: %v", got)
	}
	overloaded := replaceOnce(t,
		replaceOnce(t, jf, "lanes: 'server-ops,server-core'", "lanes: 'server-ops,server-core,cli-core'"),
		"lanes: 'logic-rest,cli-core'", "lanes: 'logic-rest'")
	if got := laneBalanceProblems(overloaded, lanes, tb); !strings.Contains(strings.Join(got, "\n"), "unit 3 (server-ops,server-core,cli-core) is predicted at") {
		t.Errorf("a unit over its headroom is not named: %v", got)
	}
	for name, doctored := range map[string]func(laneTable) laneTable{
		"a package without minutes": func(x laneTable) laneTable {
			y := x.copyTable()
			delete(y.Packages, "internal/cli#views")
			return y
		},
		"a row no lane holds": func(x laneTable) laneTable {
			y := x.copyTable()
			y.Packages["internal/nope"] = laneMinutes{Minutes: 1, Basis: "x"}
			return y
		},
		"Stryker without minutes": func(x laneTable) laneTable {
			y := x.copyTable()
			y.Stryker = laneMinutes{}
			return y
		},
		"a heavier Stryker": func(x laneTable) laneTable {
			y := x.copyTable()
			y.Stryker = laneMinutes{Minutes: 90, Basis: "x"}
			return y
		},
		"a package without a basis": func(x laneTable) laneTable {
			y := x.copyTable()
			y.Packages["internal/cli#views"] = laneMinutes{Minutes: x.Packages["internal/cli#views"].Minutes}
			return y
		},
		"no headroom fraction": func(x laneTable) laneTable {
			y := x.copyTable()
			y.Headroom = 0
			return y
		},
	} {
		if got := laneBalanceProblems(jf, lanes, doctored(tb)); len(got) == 0 {
			t.Errorf("%s passes the balance check", name)
		}
	}
	twice := copyLanes(lanes)
	twice["logic"] = append(twice["logic"], "internal/cli#core")
	if got := laneBalanceProblems(jf, twice, tb); !strings.Contains(strings.Join(got, "\n"), "internal/cli#core is in 2 lanes (cli-core,logic), want exactly one") {
		t.Errorf("a package in two lanes is not named: %v", got)
	}
	for name, doctored := range map[string]string{
		"a lane left out": replaceOnce(t, jf, "lanes: 'server-ops,server-core'", "lanes: 'server-ops'"),
		"a sixth unit":    replaceOnce(t, replaceOnce(t, jf, "lanes: 'server-ops,server-core'", "lanes: 'server-ops'"), "  [name: 'Mutation base+Stryker',", "  [name: 'Mutation core', dir: 'core', lanes: 'server-core'],\n  [name: 'Mutation base+Stryker',"),
		"no bound":        replaceOnce(t, jf, "def u = [name: m.name, kind: 'mutation',", "def u = [name: m.name, limit: 120,"),
	} {
		if len(laneBalanceProblems(doctored, lanes, tb)) == 0 {
			t.Errorf("%s passes the balance check", name)
		}
	}
}

// TestFullMutationUnitsKeepHeadroomUnderTheirBound (board-61): #55 cut the
// core+streams+cli-core unit at its 110-minute bound with internal/cli#core
// unfinished, so its report was missing and the gate failed. On #53's
// minutes that unit is about 98 minutes: over 70 % of 110, so the check fails
// on the old bound, and it fails when internal/cli#core moves into a unit it
// would push past the headroom, while the committed bound keeps every unit
// inside it.
func TestFullMutationUnitsKeepHeadroomUnderTheirBound(t *testing.T) {
	jf := readRepoFile(t, "Jenkinsfile")
	lanes := readMutationLanes(t)
	tb := readLaneTable(t)
	bound := fullMutationBound(jf)
	for _, u := range fullMutationLanes(jf) {
		if m := tb.unitMinutes(lanes, u); m > tb.Headroom*bound {
			t.Errorf("unit %v is predicted at %.1f minutes, over %.0f %% of its %.0f-minute bound", u, m, 100*tb.Headroom, bound)
		}
	}
	old := fullMutationBoundRE.ReplaceAllString(jf, "@Field final Map BOUND_MINUTES = [shard: 20, stability: 60, mutation: 110]")
	if got := strings.Join(laneBalanceProblems(old, lanes, tb), "\n"); !strings.Contains(got, "(logic-rest,cli-core) is predicted at") || !strings.Contains(got, "of its 110-minute bound") {
		t.Errorf("the 110-minute bound #55 overran passes for the unit holding internal/cli#core: %q", got)
	}
	for name, doctored := range map[string]string{
		"internal/cli#core with logic": replaceOnce(t,
			replaceOnce(t, jf, "lanes: 'logic,server-streams'", "lanes: 'logic,server-streams,cli-core'"),
			"lanes: 'logic-rest,cli-core'", "lanes: 'logic-rest'"),
		"internal/cli#core with ops+core": replaceOnce(t,
			replaceOnce(t, jf, "lanes: 'server-ops,server-core'", "lanes: 'server-ops,server-core,cli-core'"),
			"lanes: 'logic-rest,cli-core'", "lanes: 'logic-rest'"),
		"internal/cli#core with base and Stryker": replaceOnce(t,
			replaceOnce(t, jf, "lanes: 'base', waitFor", "lanes: 'base,cli-core', waitFor"),
			"lanes: 'logic-rest,cli-core'", "lanes: 'logic-rest'"),
	} {
		if got := strings.Join(laneBalanceProblems(doctored, lanes, tb), "\n"); !strings.Contains(got, "cli-core") || !strings.Contains(got, "is predicted at") {
			t.Errorf("%s keeps its headroom: %q", name, got)
		}
	}
	// A slower internal/cli#core (as on #55's shared node) is caught too.
	slow := tb.copyTable()
	slow.Packages["internal/cli#core"] = laneMinutes{Minutes: 1.3 * tb.Packages["internal/cli#core"].Minutes, Basis: "x"}
	slow.Packages["internal/server#streams"] = laneMinutes{Minutes: 1.3 * tb.Packages["internal/server#streams"].Minutes, Basis: "x"}
	if got := strings.Join(laneBalanceProblems(jf, lanes, slow), "\n"); !strings.Contains(got, "(logic-rest,cli-core) is predicted at") {
		t.Errorf("internal/cli#core and #streams at 1.3 times #53's minutes keep their headroom: %q", got)
	}
}
