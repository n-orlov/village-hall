package repocheck

import (
	"bufio"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

// The second opinion of R6 in the pipeline: a shard whose tests failed runs
// them once more through runUnit on another node.

type secondScenario struct {
	Name     string   `json:"name"`
	First    string   `json:"first"`
	Selected bool     `json:"selected"`
	Second   []string `json:"second"`
	Online   []string `json:"online"`
	// Later are the nodes that come online once a unit waits for a node.
	Later []string `json:"later"`
	// AMD64 are the amd64 nodes (all when empty), Pinned says that the shard is pinned to them.
	AMD64  []string `json:"amd64"`
	Pinned bool     `json:"pinned"`
}

type secondOfUnit struct {
	Labels   []string `json:"labels"`
	Nodes    []string `json:"nodes"`
	Outcomes []string `json:"outcomes"`
	Result   string   `json:"result"`
	Bound    int      `json:"bound"`
}

type secondRunResult struct {
	Name        string                  `json:"name"`
	Units       map[string]secondOfUnit `json:"units"`
	Returned    []string                `json:"returned"`
	BuildResult *string                 `json:"buildResult"`
	// Commands are those of the shard's units: the command, its node, its
	// BOARD_CI_OUT and the shard's result when it ran.
	Commands [][]string `json:"commands"`
	Archived []string   `json:"archived"`
	Error    *string    `json:"error"`
}

func secondRuns(t *testing.T, jenkinsfile string, scenarios []secondScenario) map[string]secondRunResult {
	t.Helper()
	in, err := json.Marshal(scenarios)
	if err != nil {
		t.Fatal(err)
	}
	probe, err := os.ReadFile("testdata/secondopinion.groovy")
	if err != nil {
		t.Fatal(err)
	}
	out := runGroovy(t, "secondopinion.groovy", map[string]string{
		"secondopinion.groovy": string(probe),
		"scenarios.json":       string(in),
		"Jenkinsfile":          jenkinsfile,
		"attempt-class.sh":     readRepoFile(t, "ci", "attempt-class.sh"),
		"node-label.sh":        readRepoFile(t, "ci", "node-label.sh"),
	})
	runs := map[string]secondRunResult{}
	lines := bufio.NewScanner(strings.NewReader(out))
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		_, line, found := strings.Cut(lines.Text(), "RESULT ")
		if !found {
			continue
		}
		var r secondRunResult
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatalf("%v in %q", err, line)
		}
		runs[r.Name] = r
	}
	if len(runs) != len(scenarios) {
		t.Fatalf("%d results for %d scenarios:\n%s", len(runs), len(scenarios), out)
	}
	return runs
}

const (
	firstUnit    = "go-01"
	opinionUnit  = "go-01 second opinion"
	awayFromOne  = `(` + testPool + `) && !"node-a"`
	awayFromBoth = `(` + awayFromOne + `) && !"node-b"`
)

// secondWant is what a scenario must come to: the tries of the second unit, nil
// for none, and whether the shard is green.
type secondWant struct {
	secondScenario
	green    bool
	labels   []string
	outcomes []string
}

func secondCasesOfR6() []secondWant {
	three := []string{"node-a", "node-b", "node-c"}
	kase := func(name, first string, selected bool, second, online []string, green bool, labels, outcomes []string) secondWant {
		return secondWant{secondScenario{Name: name, First: first, Selected: selected, Second: second, Online: online}, green, labels, outcomes}
	}
	later := func(w secondWant, nodes ...string) secondWant {
		w.Later = nodes
		return w
	}
	pinned := func(w secondWant, amd64 ...string) secondWant {
		w.Pinned, w.AMD64 = true, amd64
		return w
	}
	one := []string{awayFromOne}
	return []secondWant{
		kase("green at once", "pass", true, nil, three, true, nil, nil),
		kase("passes again", "fail", true, []string{"pass"}, three, true, one, []string{"pass"}),
		kase("fails again", "fail", true, []string{"fail", "pass"}, three, false, one, []string{"fail:1"}),
		kase("the run is green but a test did not pass", "fail", true, []string{"absent"}, three, false, one, []string{"fail:1"}),
		kase("its agent is lost once", "fail", true, []string{"lost", "pass"}, three, true,
			[]string{awayFromOne, awayFromBoth}, []string{"infra:agent-lost", "pass"}),
		kase("times out on every node", "fail", true, []string{"bound", "bound", "bound"}, []string{"node-a", "node-b", "node-c", "node-d"}, false,
			[]string{awayFromOne, awayFromBoth, awayFromBoth + ` && !"node-c"`}, []string{"fail:timeout", "fail:timeout", "fail:timeout"}),
		later(kase("waits when no other node is online", "fail", true, []string{"pass"}, []string{"node-a"}, true, one, []string{"pass"}), "node-b"),
		kase("only the first node and a lost one online", "fail", true, []string{"lost", "pass"}, []string{"node-a", "node-b"}, true,
			[]string{awayFromOne, awayFromOne}, []string{"infra:agent-lost", "pass"}),
		pinned(kase("pinned, another amd64 node online", "fail", true, []string{"pass"}, three, true,
			[]string{`(` + testAMD64 + `) && !"node-a"`}, []string{"pass"}), "node-a", "node-c"),
		pinned(kase("pinned, no other amd64 node online", "fail", true, []string{"pass"}, three, true, one, []string{"pass"}), "node-a"),
		later(pinned(kase("pinned, no other node online", "fail", true, []string{"pass"}, []string{"node-a"}, true, one, []string{"pass"}), "node-a"), "node-b"),
		kase("red at once", "fail", false, []string{"pass"}, three, false, nil, nil),
		kase("a timeout is no failed test", "bound", true, []string{"pass"}, []string{"node-a", "node-b", "node-c", "node-d"}, false, nil, nil),
		kase("aborted", "fail", true, []string{"user"}, three, false, one, []string{"aborted"}),
	}
}

func secondProblems(cases []secondWant, runs map[string]secondRunResult) []string {
	var problems []string
	for _, c := range cases {
		r := runs[c.Name]
		bad := func(what string) {
			got, _ := json.Marshal(r)
			problems = append(problems, c.Name+": "+what+": "+string(got))
		}
		first, second := r.Units[firstUnit], r.Units[opinionUnit]
		units := 1
		if c.labels != nil {
			units = 2
		}
		if len(r.Units) != units || !slices.Equal(second.Labels, c.labels) || !slices.Equal(second.Outcomes, c.outcomes) {
			bad("not the second unit's tries wanted")
		}
		if c.Name == "aborted" {
			if r.Error == nil || !strings.HasPrefix(*r.Error, "interrupted ") {
				bad("the abort did not leave the map")
			}
			continue
		}
		result, build := "pass", ""
		if !c.green {
			result, build = "fail", "FAILURE"
		}
		if r.Error != nil || first.Result != result || deref(r.BuildResult) != build {
			bad("want the shard " + result)
		}
		want := []string{firstUnit}
		if c.labels != nil {
			want = append(want, opinionUnit)
		}
		// What Quality unstashes: the map's names, the second unit's too.
		if !slices.Equal(r.Returned, want) {
			bad("the map does not return " + strings.Join(want, ", "))
		}
		if c.labels == nil {
			continue
		}
		if second.Bound != 20 {
			bad("the second run is not bound to 20 minutes")
		}
		if len(second.Nodes) == 0 || slices.Contains(second.Nodes, first.Nodes[len(first.Nodes)-1]) {
			bad("the second run is on the first node")
		}
	}
	return problems
}

func TestJenkinsfileRunsAFailedShardsTestsOnASecondNode(t *testing.T) {
	t.Parallel()
	jf := readRepoFile(t, "Jenkinsfile")
	cases := secondCasesOfR6()
	scenarios := make([]secondScenario, len(cases))
	for i, c := range cases {
		scenarios[i] = c.secondScenario
	}
	runs := secondRuns(t, jf, scenarios)
	for _, p := range secondProblems(cases, runs) {
		t.Error(p)
	}

	// The shard's commands in order, each on its node. The shard is not passed
	// while its second run is out.
	var got []string
	for _, c := range runs["passes again"].Commands {
		got = append(got, strings.Join(c, " | "))
	}
	want := []string{
		`ci/shard.sh go-01 | node-a |  | `,
		`ci/run.sh ci/goexec.sh ./ci/shardmerge -dir ci-results -second go-01 -select ci-results/second/go-01/selected -node "$NODE_NAME" | node-a |  | `,
		`ci/shard.sh --only ci-results/second/go-01/selected go-01 | node-b | ci-results/second/go-01 | fail`,
		`ci/run.sh ci/goexec.sh ./ci/shardmerge -dir ci-results -verdict go-01 -node "$NODE_NAME" | node-b |  | fail`,
	}
	if !slices.Equal(got, want) {
		t.Errorf("the shard ran\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// The table is archived by the second unit, when its run ended.
	for name, archived := range map[string]int{"passes again": 1, "fails again": 1, "its agent is lost once": 1, "red at once": 0} {
		a := runs[name].Archived
		if len(a) != archived || (archived == 1 && a[0] != "ci-results/second-opinion-go-01.tsv") {
			t.Errorf("%s: archived %q, want the table %d time(s)", name, a, archived)
		}
	}

	for name, doctored := range map[string]string{
		"no second opinion":         replaceOnce(t, jf, "      if (u.second) {\n", "      if (false) {\n"),
		"on the first node":         replaceOnce(t, jf, "label: secondLabel(u, node),", "label: u.label,"),
		"a pin that waits for ever": replaceOnce(t, jf, "anyOnline(label) ? label : '('", "true ? label : '('"),
		"back to the first node":    replaceOnce(t, jf, "'(' + u.classLabel + ')' + other", "u.classLabel"),
		"green whatever it said":    replaceOnce(t, jf, "    runUnit(again)\n", "    try { runUnit(again) } catch (RuntimeException x) { }\n"),
		"the verdict not asked":     replaceOnce(t, jf, "return rc != 0 ? rc : found", "return rc"),
		"not in the map's names":    replaceOnce(t, jf, "units.collect { it.name } + secondUnits", "units.collect { it.name }"),
		"the selection not carried": replaceOnce(t, jf, "      stash name: 'select-' + id, includes: \"ci-results/second/${id}/selected*\"\n", ""),
		"another bound":             replaceOnce(t, jf, "id + ' second opinion', kind: 'shard'", "id + ' second opinion', kind: 'stability'"),
	} {
		if len(secondProblems(cases, secondRuns(t, doctored, scenarios))) == 0 {
			t.Errorf("%s was not caught", name)
		}
	}
}
