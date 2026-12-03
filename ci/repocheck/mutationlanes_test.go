// mutationlanes_test.go pins the balance of the Jenkinsfile's full-mutation
// units (task 012, R2; four units since task 035, after #638's third unit hit
// its bound): the four FULL_MUTATION units, summed over the
// per-lane minutes measured in a full run (testdata/mutation_lane_minutes.json)
// plus a unit's own overhead, each predict at most
// the table's limit (90 minutes, under the 95-minute budget and the 110-minute
// bound), every lane of ci/quality.json's mutation_go.lanes sits in exactly one
// unit, Stryker rides with lane base, and the three parts of internal/server
// are not all in one unit (at most two share a unit: with Stryker's unit at
// about 80 minutes and logic at about 85, three units are left for three
// parts and the heaviest other lanes, so one unit holds two). The prediction is a pure function of the Jenkinsfile
// text and the table, fed the committed file and doctored copies.
package repocheck

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"testing"
)

type laneMinutes struct {
	Minutes float64 `json:"minutes"`
	Basis   string  `json:"basis"`
}

type laneTable struct {
	Overhead float64                `json:"unit_overhead_minutes"`
	Limit    float64                `json:"limit_minutes"`
	Lanes    map[string]laneMinutes `json:"lanes"`
}

// predicted is a lane's measured minutes.
func (tb laneTable) predicted(lane string) float64 {
	return tb.Lanes[lane].Minutes
}

// strykerLane is the table's row for Stryker, which ci/mutation.sh runs at the
// end of the unit holding lane base and which is no lane of quality.json.
const strykerLane = "stryker"

// maxServerPartsPerUnit: internal/server has three parts, so a unit with all
// three would run internal/server's whole mutation run alone.
const maxServerPartsPerUnit = 2

// unitMinutes sums a unit's lanes, plus Stryker when it holds lane base, plus
// the unit's own overhead.
func (tb laneTable) unitMinutes(unit []string) float64 {
	sum := tb.Overhead
	for _, l := range unit {
		sum += tb.predicted(l)
		if l == "base" {
			sum += tb.predicted(strykerLane)
		}
	}
	return sum
}

// laneBalanceProblems: exactly 4 units, every lane of quality.json in exactly
// one of them, the table covering exactly those lanes (and Stryker), each
// unit's predicted minutes within the limit, and no three internal/server parts
// in one unit.
func laneBalanceProblems(units [][]string, lanes map[string][]string, tb laneTable) []string {
	problems := fullLaneProblems(units, lanes)
	if tb.Limit <= 0 || tb.Overhead < 0 {
		problems = append(problems, "the lane table has no usable limit or unit overhead")
	}
	for l := range lanes {
		if _, ok := tb.Lanes[l]; !ok {
			problems = append(problems, "the lane table has no minutes for lane "+l)
		}
	}
	for l, m := range tb.Lanes {
		if _, ok := lanes[l]; !ok && l != strykerLane {
			problems = append(problems, "the lane table has minutes for lane "+l+", which ci/quality.json does not define")
		}
		if m.Minutes <= 0 || m.Basis == "" {
			problems = append(problems, "lane "+l+" has no measured minutes or no basis for them")
		}
	}
	if _, ok := tb.Lanes[strykerLane]; !ok {
		problems = append(problems, "the lane table has no minutes for Stryker")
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
		if m := tb.unitMinutes(u); m > tb.Limit {
			problems = append(problems, fmt.Sprintf("unit %d (%s) is predicted at %.1f minutes, over the %.0f limit", i+1, strings.Join(u, ","), m, tb.Limit))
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

// TestFullMutationUnitsAreBalancedFromTheLaneTable: the committed
// FULL_MUTATION predicts at most 90 minutes a unit; the same check fails on a
// Jenkinsfile that puts all three internal/server parts in one unit, on a unit
// holding all the heavy lanes, and on a table that drops a lane or grows one.
func TestFullMutationUnitsAreBalancedFromTheLaneTable(t *testing.T) {
	jf := readRepoFile(t, "Jenkinsfile")
	lanes := readMutationLanes(t)
	tb := readLaneTable(t)
	units := fullMutationLanes(jf)
	for _, p := range laneBalanceProblems(units, lanes, tb) {
		t.Error(p)
	}
	for i, u := range units {
		t.Logf("unit %d %v: predicted %.1f minutes", i+1, u, tb.unitMinutes(u))
	}

	// A table that has not been read as a whole proves nothing about the
	// units: the units' own lane lists are read from the Jenkinsfile text.
	merged := replaceOnce(t,
		replaceOnce(t, jf, "lanes: 'server-ops,cli'", "lanes: 'server-ops,server-core,server-streams,cli'"),
		"lanes: 'server-core,server-streams,cli-core'", "lanes: 'cli-core'")
	if got := laneBalanceProblems(fullMutationLanes(merged), lanes, tb); len(got) == 0 {
		t.Error("all three internal/server parts in one unit pass the balance check")
	} else if !strings.Contains(strings.Join(got, "\n"), "parts of internal/server") {
		t.Errorf("three server parts in one unit are not named as such: %v", got)
	}
	overloaded := replaceOnce(t,
		replaceOnce(t, jf, "lanes: 'server-ops,cli'", "lanes: 'server-ops,cli,cli-core'"),
		"lanes: 'server-core,server-streams,cli-core'", "lanes: 'server-core,server-streams'")
	if got := laneBalanceProblems(fullMutationLanes(overloaded), lanes, tb); !strings.Contains(strings.Join(got, "\n"), "over the 90 limit") {
		t.Errorf("a unit over the limit is not named: %v", got)
	}
	for name, doctored := range map[string]func(laneTable) laneTable{
		"a lane without minutes": func(x laneTable) laneTable {
			y := laneTable{Overhead: x.Overhead, Limit: x.Limit, Lanes: map[string]laneMinutes{}}
			for l, m := range x.Lanes {
				if l != "cli" {
					y.Lanes[l] = m
				}
			}
			return y
		},
		"Stryker without minutes": func(x laneTable) laneTable {
			y := laneTable{Overhead: x.Overhead, Limit: x.Limit, Lanes: map[string]laneMinutes{}}
			for l, m := range x.Lanes {
				if l != strykerLane {
					y.Lanes[l] = m
				}
			}
			return y
		},
		"a heavier Stryker": func(x laneTable) laneTable {
			y := laneTable{Overhead: x.Overhead, Limit: x.Limit, Lanes: map[string]laneMinutes{}}
			for l, m := range x.Lanes {
				y.Lanes[l] = m
			}
			y.Lanes[strykerLane] = laneMinutes{Minutes: 80, Basis: "x"}
			return y
		},
		"a lane without a basis": func(x laneTable) laneTable {
			y := laneTable{Overhead: x.Overhead, Limit: x.Limit, Lanes: map[string]laneMinutes{}}
			for l, m := range x.Lanes {
				y.Lanes[l] = m
			}
			y.Lanes["cli"] = laneMinutes{Minutes: x.Lanes["cli"].Minutes}
			return y
		},
	} {
		if got := laneBalanceProblems(units, lanes, doctored(tb)); len(got) == 0 {
			t.Errorf("%s passes the balance check", name)
		}
	}
	for name, doctored := range map[string]string{
		"a lane left out": replaceOnce(t, jf, "lanes: 'server-ops,cli'", "lanes: 'server-ops'"),
		"a fifth unit":    replaceOnce(t, replaceOnce(t, jf, "lanes: 'server-ops,cli'", "lanes: 'server-ops'"), "  [name: 'Mutation base+Stryker',", "  [name: 'Mutation cli', dir: 'cli', lanes: 'cli'],\n  [name: 'Mutation base+Stryker',"),
	} {
		if len(laneBalanceProblems(fullMutationLanes(doctored), lanes, tb)) == 0 {
			t.Errorf("%s passes the balance check", name)
		}
	}
}
