// mutationlanes_test.go pins the size of the Jenkinsfile's full-mutation units.
// Each unit is at most 45 recorded minutes (R4: a phone takes about 1.8 times
// as long as int21h-ws, where the minutes were measured), and every package of
// mutation_go.packages, or each part of a parted one, is in exactly one unit.
// The minutes are summed from testdata/mutation_lane_minutes.json over the
// lanes of each FULL_MUTATION unit by ci/quality.json's mutation_go.lanes,
// Stryker's unit taking Stryker's row; with a unit's own overhead the sum is
// also at most the table's headroom fraction (70 %) of the unit's bound, the
// mutation entry of the Jenkinsfile's BOUND_MINUTES. The check is a pure
// function of the Jenkinsfile text, the config and the table, fed the
// committed files and doctored copies.
package repocheck

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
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

// maxUnitMinutes is the most recorded minutes a unit may hold (R4).
const maxUnitMinutes = 45.0

// recordedMinutes sums a unit's lanes, Stryker's lane taking Stryker's row.
func (tb laneTable) recordedMinutes(lanes map[string][]string, unit []string) float64 {
	sum := 0.0
	for _, l := range unit {
		sum += tb.laneMinutesOf(lanes, l)
		if l == strykerLane {
			sum += tb.Stryker.Minutes
		}
	}
	return sum
}

// gatedUnits is what the Mutation gate judges: each package of
// mutation_go.packages, or each part of a parted one.
func gatedUnits(packages []string, parts map[string]map[string][]string) []string {
	var out []string
	for _, p := range packages {
		if len(parts[p]) == 0 {
			out = append(out, p)
		}
		for name := range parts[p] {
			out = append(out, p+"#"+name)
		}
	}
	sort.Strings(out)
	return out
}

// packageProblems: every package (or part) the gate judges is in exactly one
// full-mode unit.
func packageProblems(units [][]string, lanes map[string][]string, gated []string) []string {
	held := map[string]int{}
	for _, u := range units {
		for _, l := range u {
			for _, p := range lanes[l] {
				held[p]++
			}
		}
	}
	var problems []string
	for _, p := range gated {
		if held[p] != 1 {
			problems = append(problems, fmt.Sprintf("%s is in %d full-mode units, want exactly one", p, held[p]))
		}
	}
	return problems
}

// fullMutationBoundRE is the per-unit limit of a mutation unit in minutes.
var fullMutationBoundRE = regexp.MustCompile(`@Field final Map BOUND_MINUTES = \[shard: \d+, stability: \d+, mutation: (\d+)\]`)

// fullMutationUnit is what makes a full-mode unit a mutation unit, bound by
// that entry.
const fullMutationUnit = "return [name: m.name, kind: 'mutation',"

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

// laneBalanceProblems: one unit per lane of quality.json and one for Stryker
// (fullLaneProblems), every gated package in exactly one unit, the table well
// formed (tableProblems), the units' bound read from the Jenkinsfile, each
// unit at most maxUnitMinutes recorded minutes and, with its overhead, at most
// the headroom fraction of that bound.
func laneBalanceProblems(jf string, lanes map[string][]string, gated []string, tb laneTable) []string {
	units := fullMutationLanes(jf)
	problems := append(fullLaneProblems(units, lanes), tableProblems(lanes, tb)...)
	problems = append(problems, packageProblems(units, lanes, gated)...)
	bound := fullMutationBound(jf)
	if bound <= 0 {
		problems = append(problems, "the mutation units state no bound in minutes")
	}
	for i, u := range units {
		m := tb.recordedMinutes(lanes, u)
		if m > maxUnitMinutes {
			problems = append(problems, fmt.Sprintf("unit %d (%s) holds %.1f recorded minutes, over %.0f", i+1, strings.Join(u, ","), m, maxUnitMinutes))
		}
		if bound > 0 && m+tb.Overhead > tb.Headroom*bound {
			problems = append(problems, fmt.Sprintf("unit %d (%s) is predicted at %.1f minutes, over %.0f %% of its %.0f-minute bound (%.1f)", i+1, strings.Join(u, ","), m+tb.Overhead, tb.Headroom*100, bound, tb.Headroom*bound))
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

// readMutationLanes reads mutation_go's lanes and what its gate judges.
func readMutationLanes(t *testing.T) (map[string][]string, []string) {
	t.Helper()
	var cfg struct {
		MutationGo struct {
			Packages []string                       `json:"packages"`
			Parts    map[string]map[string][]string `json:"parts"`
			Lanes    map[string][]string            `json:"lanes"`
		} `json:"mutation_go"`
	}
	if err := json.Unmarshal([]byte(readRepoFile(t, "ci", "quality.json")), &cfg); err != nil {
		t.Fatal(err)
	}
	return cfg.MutationGo.Lanes, gatedUnits(cfg.MutationGo.Packages, cfg.MutationGo.Parts)
}

// copyLanes is lanes with its own lists, for doctoring.
func copyLanes(lanes map[string][]string) map[string][]string {
	y := map[string][]string{}
	for l, ps := range lanes {
		y[l] = append([]string(nil), ps...)
	}
	return y
}

// TestFullMutationUnitsAreBalancedFromTheLaneTable: the committed units pass
// the check; it fails on a unit over 45 recorded minutes, on a package in no
// unit or in two, and on a table or lane list that drops a package, grows one,
// or lists one twice.
func TestFullMutationUnitsAreBalancedFromTheLaneTable(t *testing.T) {
	jf := readRepoFile(t, "Jenkinsfile")
	lanes, gated := readMutationLanes(t)
	tb := readLaneTable(t)
	for _, p := range laneBalanceProblems(jf, lanes, gated, tb) {
		t.Error(p)
	}
	for i, u := range fullMutationLanes(jf) {
		t.Logf("unit %d %v: %.1f recorded minutes", i+1, u, tb.recordedMinutes(lanes, u))
	}

	const core = "  [name: 'Mutation server-core', dir: 'server-core', lanes: 'server-core'],\n"
	for name, c := range map[string]struct{ jf, want string }{
		"a unit over 45 minutes": {replaceOnce(t, jf, "lanes: 'server-ops'", "lanes: 'server-ops,server-streams'"),
			"(server-ops,server-streams) holds 63.1 recorded minutes, over 45"},
		"a package in no unit": {replaceOnce(t, jf, core, ""),
			"internal/server#core is in 0 full-mode units, want exactly one"},
		"a package in two units": {replaceOnce(t, jf, "lanes: 'server-streams'", "lanes: 'server-streams,logic'"),
			"internal/leases is in 2 full-mode units, want exactly one"},
	} {
		if got := strings.Join(laneBalanceProblems(c.jf, lanes, gated, tb), "\n"); !strings.Contains(got, c.want) {
			t.Errorf("%s is not named (%q): %q", name, c.want, got)
		}
	}
	if got := strings.Join(laneBalanceProblems(jf, lanes, append(slices.Clone(gated), "internal/new"), tb), "\n"); !strings.Contains(got, "internal/new is in 0 full-mode units") {
		t.Errorf("a package of mutation_go.packages that no lane holds passes: %q", got)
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
			y.Stryker = laneMinutes{Minutes: 45.1, Basis: "x"}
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
		if got := laneBalanceProblems(jf, lanes, gated, doctored(tb)); len(got) == 0 {
			t.Errorf("%s passes the balance check", name)
		}
	}
	twice := copyLanes(lanes)
	twice["logic"] = append(twice["logic"], "internal/cli#core")
	if got := laneBalanceProblems(jf, twice, gated, tb); !strings.Contains(strings.Join(got, "\n"), "internal/cli#core is in 2 lanes (cli-core,logic), want exactly one") {
		t.Errorf("a package in two lanes is not named: %v", got)
	}
	if got := laneBalanceProblems(replaceOnce(t, jf, "return [name: m.name, kind: 'mutation',", "return [name: m.name, limit: 120,"), lanes, gated, tb); len(got) == 0 {
		t.Error("units with no bound pass the balance check")
	}
}

// TestFullMutationUnitsKeepHeadroomUnderTheirBound (board-61): #55 cut a unit
// at its bound with a package unfinished, so its report was missing and the
// gate failed. Each committed unit, with its overhead, is inside 70 % of the
// bound; a bound too short for the largest is caught, and so is a package that
// got slower (as on #55's shared node) past the 45 minutes.
func TestFullMutationUnitsKeepHeadroomUnderTheirBound(t *testing.T) {
	jf := readRepoFile(t, "Jenkinsfile")
	lanes, gated := readMutationLanes(t)
	tb := readLaneTable(t)
	bound := fullMutationBound(jf)
	for _, u := range fullMutationLanes(jf) {
		if m := tb.recordedMinutes(lanes, u) + tb.Overhead; m > tb.Headroom*bound {
			t.Errorf("unit %v is predicted at %.1f minutes, over %.0f %% of its %.0f-minute bound", u, m, 100*tb.Headroom, bound)
		}
	}
	short := fullMutationBoundRE.ReplaceAllString(jf, "@Field final Map BOUND_MINUTES = [shard: 20, stability: 60, mutation: 60]")
	if got := strings.Join(laneBalanceProblems(short, lanes, gated, tb), "\n"); !strings.Contains(got, "(cli) is predicted at") || !strings.Contains(got, "of its 60-minute bound") {
		t.Errorf("a 60-minute bound passes for the unit holding internal/cli#views: %q", got)
	}
	slow := tb.copyTable()
	slow.Packages["internal/cli#core"] = laneMinutes{Minutes: 1.3 * tb.Packages["internal/cli#core"].Minutes, Basis: "x"}
	if got := strings.Join(laneBalanceProblems(jf, lanes, gated, slow), "\n"); !strings.Contains(got, "(cli-core) holds 52.5 recorded minutes, over 45") {
		t.Errorf("internal/cli#core at 1.3 times #53's minutes passes: %q", got)
	}
}
