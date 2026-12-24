package repocheck

import (
	"bufio"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// R7: a build that reaches its outer limit (R5) is red, not aborted, and its
// cause line says timeout. testdata/outerlimit.groovy runs the whole pipeline
// block and stops it while one unit's command runs.

type limitScenario struct {
	Name   string         `json:"name"`
	Params map[string]any `json:"params"`
	// At is the unit whose command runs when the build is stopped, Minutes
	// after its turn: by its outer limit (limit) or a person (user).
	At      string `json:"at"`
	Stop    string `json:"stop"`
	Minutes int    `json:"minutes"`
	// Failed names units whose command had failed.
	Failed []string `json:"failed"`
	// Forced: Jenkins ends what outlives the limit, naming no cause.
	Forced bool `json:"forced"`

	result, cause string
	// says are parts of the note on the limit, in the description and the
	// report's record; none for a build that did not reach it.
	says []string
}

type limitRun struct {
	Jenkinsfile string `json:"jenkinsfile"`
	Name        string `json:"name"`
	Result      string `json:"result"`
	Description string `json:"description"`
	Record      string `json:"record"`
	Timing      string `json:"timing"`
}

func limitScenarios() []limitScenario {
	extended := map[string]any{"EXTENDED": true}
	const push, long = "outer limit of 180 minutes reached", "outer limit of 300 minutes reached"
	return []limitScenario{
		{Name: "in the first lane", At: "Lint", Stop: "limit", Minutes: 180, result: "FAILURE", cause: "cause: timeout",
			says: []string{push + "; still waiting: ", "go-01 (for a node)", "Deployed check (for the Image build unit)", "Quality (for the map to end)"}},
		{Name: "before the map", At: "Web UI", Stop: "limit", Minutes: 180, result: "FAILURE", cause: "cause: timeout", says: []string{push}},
		{Name: "in Quality", At: "Quality", Stop: "limit", Minutes: 180, result: "FAILURE", cause: "cause: timeout", says: []string{push}},
		{Name: "steps that outlive it", At: "go-01", Stop: "limit", Minutes: 180, Forced: true, result: "FAILURE", cause: "cause: timeout", says: []string{push}},
		{Name: "after a failed lane", At: "go-01", Stop: "limit", Minutes: 180, Failed: []string{"Lint"}, result: "FAILURE", cause: "cause: gate, timeout", says: []string{push}},
		{Name: "extended, in a Stability run", Params: extended, At: "Stability 1", Stop: "limit", Minutes: 300, result: "FAILURE", cause: "cause: timeout", says: []string{long}},
		{Name: "extended, in Perf", Params: extended, At: "Perf", Stop: "limit", Minutes: 300, result: "FAILURE", cause: "cause: timeout", says: []string{long}},
		{Name: "a person's abort", At: "go-01", Stop: "user", Minutes: 20, result: "ABORTED"},
		{Name: "a person's abort in the last minute", At: "go-01", Stop: "user", Minutes: 180, result: "ABORTED"},
	}
}

func runLimits(t *testing.T, jenkinsfiles map[string]string) map[string]map[string]limitRun {
	t.Helper()
	files := map[string]string{
		"shards.json": readRepoFile(t, "ci", "shards.json"),
		"summary.sh":  readRepoFile(t, "ci", "summary.sh"),
		"cause.sh":    readRepoFile(t, "ci", "cause.sh"),
	}
	var names []string
	for name, text := range jenkinsfiles {
		names = append(names, name)
		files[name] = text
	}
	in, err := json.Marshal(map[string]any{"jenkinsfiles": names, "scenarios": limitScenarios()})
	if err != nil {
		t.Fatal(err)
	}
	probe, err := os.ReadFile("testdata/outerlimit.groovy")
	if err != nil {
		t.Fatal(err)
	}
	files["scenarios.json"] = string(in)
	files["outerlimit.groovy"] = string(probe)
	out := runGroovy(t, "outerlimit.groovy", files)
	runs := map[string]map[string]limitRun{}
	lines := bufio.NewScanner(strings.NewReader(out))
	lines.Buffer(nil, 1<<22)
	for lines.Scan() {
		_, line, found := strings.Cut(lines.Text(), "RESULT ")
		if !found {
			continue
		}
		var r limitRun
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatalf("%v in %q", err, line)
		}
		if runs[r.Jenkinsfile] == nil {
			runs[r.Jenkinsfile] = map[string]limitRun{}
		}
		runs[r.Jenkinsfile][r.Name] = r
	}
	for _, name := range names {
		if len(runs[name]) != len(limitScenarios()) {
			t.Fatalf("%s: %d results for %d scenarios:\n%s", name, len(runs[name]), len(limitScenarios()), out)
		}
	}
	return runs
}

func limitProblems(runs map[string]limitRun) []string {
	var problems []string
	for _, sc := range limitScenarios() {
		r := runs[sc.Name]
		bad := func(what string) {
			problems = append(problems, sc.Name+": "+what+": result "+r.Result+", description "+r.Description+", record "+r.Record)
		}
		if r.Result != sc.result {
			bad("want the build " + sc.result)
		}
		if _, cause, _ := strings.Cut(r.Description, " | cause: "); "cause: "+cause != sc.cause && (cause != "" || sc.cause != "") {
			bad("want the line " + sc.cause)
		}
		noted := strings.Count(r.Description, "outer limit of")
		if len(sc.says) == 0 && (noted != 0 || r.Record != "") {
			bad("it did not reach its outer limit")
		}
		if len(sc.says) != 0 && noted != 1 {
			bad("want the limit named once")
		}
		for _, s := range sc.says {
			if !strings.Contains(r.Description, s) || !strings.Contains(r.Record, s) {
				bad("it does not say " + s)
			}
		}
		if !strings.Contains(r.Timing, "| "+sc.At+" |") {
			bad(sc.At + " never ran, so the case tests nothing")
		}
		if sc.At != "Quality" && sc.At != "Perf" && len(sc.says) != 0 && strings.Contains(r.Timing, "| Quality |") {
			bad("Quality asked for a node after the limit")
		}
	}
	return problems
}

func TestABuildAtItsOuterLimitIsRedAndSaysTimeout(t *testing.T) {
	t.Parallel()
	jf := readRepoFile(t, "Jenkinsfile")
	doctored := map[string]string{
		"interruption-leaves-a-unit": replaceOnce(t, jf, "    error(\"stopped, the build's outer limit was reached\")\n", ""),
		"interruption-leaves-a-wait": replaceOnce(t, jf, "      error(\"not run, the build's outer limit was reached\")\n", ""),
		"interruption-leaves-core":   replaceOnce(t, jf, "    if (!atOuterLimit(e)) {\n      throw e\n    }\n  }\n  if (limitSeen) {", "    throw e\n  }\n  if (limitSeen) {"),
		"an-abort-taken-for-it":      replaceOnce(t, jf, "outerLimitReached() && interruptionStatus(causes) == 'bound'", "outerLimitReached()"),
		"units-start-after-it":       replaceOnce(t, jf, "    stopAtLimit(u)\n", ""),
		"named-by-every-unit":        replaceOnce(t, jf, "  int minutes = outerMinutes()\n  if (!limitSeen || limitText) {\n    return\n  }\n", "  if (!limitSeen || limitText) {\n    return\n  }\n  int minutes = outerMinutes()\n"),
		"no-record":                  replaceOnce(t, jf, "                  if (limitText) {\n", "                  if (false) {\n"),
		"perf-unlimited":             replaceOnce(t, jf, "          withinOuterLimit {\n            unitMarkingStage(perf)", "          script {\n            unitMarkingStage(perf)"),
	}
	all := map[string]string{"committed": jf}
	for name, text := range doctored {
		all[name] = text
	}
	runs := runLimits(t, all)
	for _, p := range limitProblems(runs["committed"]) {
		t.Error(p)
	}
	for name := range doctored {
		if len(limitProblems(runs[name])) == 0 {
			t.Errorf("%s was not caught", name)
		}
	}
}
