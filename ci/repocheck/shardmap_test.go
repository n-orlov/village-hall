package repocheck

import (
	"bufio"
	"encoding/json"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The map of R4: the Jenkinsfile's runMap starts every shard of ci/shards.json
// once through the one node wrapper, beside the lanes, in one parallel map.

// mapShard is what the map reads of one shard of the plan.
type mapShard struct {
	ID      string   `json:"id"`
	Kind    string   `json:"kind"`
	Class   string   `json:"class"`
	Members []string `json:"members"`
}

type mapPlan struct {
	Shards []mapShard `json:"shards"`
	Pinned []struct {
		Member string `json:"member"`
	} `json:"pinned"`
}

type mapScenario struct {
	Name    string            `json:"name"`
	Plan    *string           `json:"plan"`
	Env     map[string]string `json:"env"`
	Offline []string          `json:"offline"`
	// Failed names units that end in failure; every other one passes.
	Failed []string `json:"failed"`
	// Extended runs the extended lane's stability and full mutation units
	// instead of the map.
	Extended bool `json:"extended"`
	// Diff runs diff mode's mutation units and gate instead of the map.
	Diff bool `json:"diff"`
}

type mapUnit struct {
	Name      string   `json:"name"`
	Kind      *string  `json:"kind"`
	Label     *string  `json:"label"`
	After     *string  `json:"after"`
	Signal    *string  `json:"signal"`
	Bound     int      `json:"bound"`
	Needs     []string `json:"needs"`
	Sample    *string  `json:"sample"`
	Publishes bool     `json:"publishes"`
	Race      bool     `json:"race"`
	Commands  []string `json:"commands"`
}

type mapRun struct {
	Name      string     `json:"name"`
	Started   []mapUnit  `json:"started"`
	Parallels [][]string `json:"parallels"`
	Returned  []string   `json:"returned"`
	Pinned    []string   `json:"pinned"`
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// runMaps runs testdata/shardmap.groovy over the given Jenkinsfile.
func runMaps(t *testing.T, jenkinsfile string, scenarios []mapScenario) map[string]mapRun {
	t.Helper()
	in, err := json.Marshal(scenarios)
	if err != nil {
		t.Fatal(err)
	}
	probe, err := os.ReadFile("testdata/shardmap.groovy")
	if err != nil {
		t.Fatal(err)
	}
	out := runGroovy(t, "shardmap.groovy", map[string]string{
		"shardmap.groovy": string(probe),
		"scenarios.json":  string(in),
		"Jenkinsfile":     jenkinsfile,
	})
	runs := map[string]mapRun{}
	lines := bufio.NewScanner(strings.NewReader(out))
	lines.Buffer(nil, 1<<22)
	for lines.Scan() {
		_, line, found := strings.Cut(lines.Text(), "RESULT ")
		if !found {
			continue
		}
		var r mapRun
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
	testPool   = "village-hall-test && docker"
	testAMD64  = "(" + testPool + ") && amd64"
	testARM64  = "(" + testPool + ") && arm64"
	testDocker = "(" + testPool + ") && (mem-8g || mem-12g || mem-16g || mem-32g || mem-64g)"
)

// mapProblems holds a run of runMap over plan: one parallel map of the lanes
// and of every shard of the plan, each started once through runUnit.
func mapProblems(run mapRun, plan mapPlan, pool, docker, amd64 string) []string {
	var problems []string
	pinned := map[string]bool{}
	for _, p := range plan.Pinned {
		pinned[p.Member] = true
	}
	started := map[string][]mapUnit{}
	var order []string
	for _, u := range run.Started {
		started[u.Name] = append(started[u.Name], u)
		order = append(order, u.Name)
	}
	want := []string{"Lint", "Vitest", "Image build", "Deployed check", "Release dry run", "Allure smoke", "Two builds"}
	for _, s := range plan.Shards {
		want = append(want, s.ID)
	}
	if len(run.Parallels) != 1 || !slices.Equal(run.Parallels[0], want) {
		problems = append(problems, "the lanes and shards are not the branches of one parallel map")
	}
	if !slices.Equal(order, want) || !slices.Equal(run.Returned, want) {
		problems = append(problems, "started "+strings.Join(order, ",")+", want "+strings.Join(want, ","))
	}
	one := func(name string) (mapUnit, bool) {
		if len(started[name]) != 1 {
			problems = append(problems, name+" is not started once")
			return mapUnit{}, false
		}
		return started[name][0], true
	}
	sampled := 0
	for _, s := range plan.Shards {
		u, ok := one(s.ID)
		if !ok {
			continue
		}
		label := pool
		if s.Class == "docker" {
			label = docker
		}
		if slices.ContainsFunc(s.Members, func(m string) bool { return pinned[m] }) {
			label = amd64
			if s.Class == "docker" {
				label = "(" + docker + ") && (" + amd64 + ")"
			}
		}
		if deref(u.Kind) != "shard" || deref(u.Label) != label {
			problems = append(problems, s.ID+" is a "+deref(u.Kind)+" unit on "+deref(u.Label)+", want a shard on "+label)
		}
		if !slices.Equal(u.Commands, []string{"ci/shard.sh " + s.ID}) {
			problems = append(problems, s.ID+" runs "+strings.Join(u.Commands, "; "))
		}
		if deref(u.After) != "Web UI" || !slices.Equal(u.Needs, []string{"web-dist"}) {
			problems = append(problems, s.ID+" does not take the web build of the Web UI unit")
		}
		budgeted := slices.Contains(s.Members, "./internal/server")
		if budgeted {
			sampled++
		}
		if (deref(u.Sample) == "load-samples-suite.txt") != budgeted {
			problems = append(problems, s.ID+" samples the load into "+deref(u.Sample))
		}
	}
	if sampled != 1 {
		problems = append(problems, "internal/server is not in one shard")
	}
	// No lane is left to runUnit's default, an amd64 node: each names its label. The two
	// image checks wait for Image build and for nothing else.
	for name, want := range map[string]struct {
		label, after, signal string
		needs                []string
	}{
		"Lint":            {label: pool},
		"Vitest":          {label: pool},
		"Image build":     {label: docker, after: "Web UI", signal: "Image build", needs: []string{"web-dist"}},
		"Deployed check":  {label: pool, after: "Image build", needs: []string{"image"}},
		"Release dry run": {label: pool, after: "Image build", needs: []string{"web-dist", "image"}},
		"Allure smoke":    {label: pool},
		"Two builds":      {label: docker, after: "Web UI", needs: []string{"web-dist"}},
	} {
		u, ok := one(name)
		if !ok {
			continue
		}
		if deref(u.Label) != want.label || len(u.Commands) == 0 {
			problems = append(problems, name+" asks for "+deref(u.Label)+", want "+want.label)
		}
		if deref(u.After) != want.after || deref(u.Signal) != want.signal || !slices.Equal(u.Needs, want.needs) {
			problems = append(problems, name+" waits for "+deref(u.After)+", raises "+deref(u.Signal)+" and unstashes "+strings.Join(u.Needs, ",")+
				", want to wait for "+want.after+", raise "+want.signal+" and unstash "+strings.Join(want.needs, ","))
		}
	}
	return problems
}

func TestJenkinsfileStartsEveryShardOfThePlanOnce(t *testing.T) {
	t.Parallel()
	jf := readRepoFile(t, "Jenkinsfile")
	text := readRepoFile(t, "ci", "shards.json")
	var plan mapPlan
	if err := json.Unmarshal([]byte(text), &plan); err != nil {
		t.Fatal(err)
	}
	if len(plan.Shards) == 0 {
		t.Fatal("ci/shards.json lists no shard")
	}
	// A plan with one more pinned member, in the form ci/shardplan writes. The
	// committed one is in a docker shard, this one in a light shard.
	var pinnedPlan mapPlan
	light := slices.IndexFunc(plan.Shards, func(s mapShard) bool { return s.Class == "light" })
	if light < 0 {
		t.Fatal("ci/shards.json has no light shard")
	}
	pinnedText := replaceOnce(t, text, "\"pinned\": [\n", "\"pinned\": [\n    {\n      \"member\": \""+plan.Shards[light].Members[0]+
		"\",\n      \"limit\": \"40s\",\n      \"reason\": \"a 40s limit\"\n    },\n")
	if err := json.Unmarshal([]byte(pinnedText), &pinnedPlan); err != nil {
		t.Fatal(err)
	}
	settings := map[string]string{"BOARD_CI_POOL_LABEL": "p", "BOARD_CI_DOCKER_LABEL": "d", "BOARD_CI_AMD64_LABEL": "a"}
	runs := runMaps(t, jf, []mapScenario{
		{Name: "plan", Plan: &text},
		{Name: "pinned", Plan: &pinnedText},
		{Name: "settings", Plan: &pinnedText, Env: settings},
		{Name: "no image", Plan: &text, Failed: []string{"Image build"}},
	})
	// Without a built image neither check runs; everything else still does.
	var ran []string
	for _, u := range runs["no image"].Started {
		ran = append(ran, u.Name)
	}
	if slices.Contains(ran, "Deployed check") || slices.Contains(ran, "Release dry run") || !slices.Contains(ran, "Allure smoke") || len(ran) != 5+len(plan.Shards) {
		t.Errorf("after a failed Image build the map ran %s", strings.Join(ran, ","))
	}
	for _, p := range mapProblems(runs["plan"], plan, testPool, testDocker, testAMD64) {
		t.Error("the committed plan: " + p)
	}
	for _, p := range mapProblems(runs["pinned"], pinnedPlan, testPool, testDocker, testAMD64) {
		t.Error("a pinned member: " + p)
	}
	for _, p := range mapProblems(runs["settings"], pinnedPlan, "p", "d", "a") {
		t.Error("labels from the settings: " + p)
	}

	// The check fails on a map that drops, doubles or misplaces a shard.
	first := "go-01"
	for name, doctored := range map[string]string{
		"a shard left out": replaceOnce(t, jf, "  for (shard in plan.shards) {\n", "  for (shard in plan.shards.drop(1)) {\n"),
		"a shard twice": replaceOnce(t, jf, "  def branches = extendedBranches()\n  units.each { u -> branches[u.name] = unitBranch(u) }\n  parallel branches\n",
			"  def branches = extendedBranches()\n  units.each { u -> branches[u.name] = unitBranch(u) }\n  parallel branches\n  branches['"+first+"']()\n"),
		"docker shards on the whole pool":         replaceOnce(t, jf, "cls == 'docker' ? dockerLabel() : poolLabel()", "poolLabel()"),
		"a pinned docker shard on any amd64 node": replaceOnce(t, jf, "cls == 'docker' ? '(' + label + ') && (' + amd64Label() + ')' : amd64Label()", "amd64Label()"),
		"pinned members not read":                 replaceOnce(t, jf, "pinned << quoted[3]", "quoted.size()"),
		"a check that waits for the other":        replaceOnce(t, jf, "after: 'Image build', needs: ['web-dist', 'image'],", "after: 'Deployed check', needs: ['web-dist', 'image'],"),
		"a check that waits for nothing":          replaceOnce(t, jf, "after: 'Image build', needs: ['image'],", "needs: ['image'],"),
	} {
		got := runMaps(t, doctored, []mapScenario{{Name: name, Plan: &pinnedText}})[name]
		if len(mapProblems(got, pinnedPlan, testPool, testDocker, testAMD64)) == 0 {
			t.Errorf("%s was not caught", name)
		}
	}
}

// coreOrderProblems: the toolchain publish units and the Web UI unit run before
// the map, which reads the plan of the build's commit, and Quality after it.
func coreOrderProblems(jf string) []string {
	core, _ := jenkinsStage(jf, "Core")
	code := strings.Join(jenkinsfileLines(core), "\n")
	var problems []string
	at := -1
	for _, want := range []string{
		"def before = publishBranches()",
		"before['Web UI'] = unitBranch(webUI)",
		"parallel before",
		"List mapped = runMap(readShardPlan(readTrusted('ci/shards.json')))",
		"stage('Quality') {",
		"prepare: { unstashResults(mapped) },",
	} {
		i := strings.Index(code, want)
		if i < 0 || i < at {
			problems = append(problems, "Core lacks, or has out of order, "+want)
			continue
		}
		at = i
	}
	if !strings.Contains(functionBody(jf, "def tryUnit(Map u, Map a, int bound) {"), "if (!u.publishes) {\n        rc = ciImage()") {
		problems = append(problems, "a publish unit provides the image before ci/image-publish.sh can tell that the tag exists")
	}
	if !strings.Contains(functionBody(jf, "int publishImage() {"), "withRegistryPassword { rc = unitStep('ci/image-publish.sh') }") {
		problems = append(problems, "the publish unit does not run ci/image-publish.sh with the registry's password")
	}
	return problems
}

func TestJenkinsfilePublishesTheToolchainImageBeforeTheMap(t *testing.T) {
	t.Parallel()
	jf := readRepoFile(t, "Jenkinsfile")
	expectProblems(t, jf, coreOrderProblems, map[string]string{
		"no publish":                      replaceOnce(t, jf, "def before = publishBranches()", "def before = [:]"),
		"the map beside the publish":      replaceOnce(t, jf, "          parallel before\n", ""),
		"Quality without the map":         replaceOnce(t, jf, "prepare: { unstashResults(mapped) },", ""),
		"a publish that builds the image": replaceOnce(t, jf, "if (!u.publishes) {\n        rc = ciImage()", "if (true) {\n        rc = ciImage()"),
		"no publish command":              replaceOnce(t, jf, "unitStep('ci/image-publish.sh')", "unitStep('true')"),
	})
	runs := runMaps(t, jf, []mapScenario{
		{Name: "both"},
		{Name: "no arm64", Offline: []string{testARM64}},
	})
	for name, want := range map[string]map[string]string{
		"both":     {"Toolchain amd64": testAMD64, "Toolchain arm64": testARM64},
		"no arm64": {"Toolchain amd64": testAMD64},
	} {
		got := map[string]string{}
		for _, u := range runs[name].Started {
			if !u.Publishes || !slices.Equal(u.Commands, []string{"publishImage"}) {
				t.Errorf("%s: %s is not a publish unit: %v", name, u.Name, u.Commands)
			}
			got[u.Name] = deref(u.Label)
		}
		if len(got) != len(want) || len(runs[name].Started) != len(want) {
			t.Errorf("%s: publish units %v, want %v", name, got, want)
		}
		for unit, label := range want {
			if got[unit] != label {
				t.Errorf("%s: %s on %q, want %q", name, unit, got[unit], label)
			}
		}
	}
}

// playwrightFlagProblems: nothing in the pipeline shards Playwright itself,
// sets its workers or retries it (ci/shards.json does the first two, the
// config the third).
func playwrightFlagProblems(jf string) []string {
	var problems []string
	for _, banned := range []string{"--shard", "fullyParallel", "--workers", "--retries", "--repeat-each", "--timeout"} {
		if strings.Contains(jf, banned) {
			problems = append(problems, "the Jenkinsfile passes "+banned+" to Playwright")
		}
	}
	return problems
}

func TestJenkinsfilePassesPlaywrightNoFlag(t *testing.T) {
	jf := readRepoFile(t, "Jenkinsfile")
	expectProblems(t, jf, playwrightFlagProblems, map[string]string{
		"a sharded Playwright": replaceOnce(t, jf, "'ci/shard.sh ' + u.name", "'ci/shard.sh ' + u.name + ' --shard=1/2'"),
		"a retried one":        replaceOnce(t, jf, "'ci/shard.sh ' + u.name", "'ci/shard.sh ' + u.name + ' --retries=2'"),
	})
}

// A package with a test time budget is pinned to amd64, the node its budget was
// set on: a phone takes more than twice as long, so the same budget there would
// judge the node and not the package.
func TestBudgetedPackagesArePinnedToAMD64(t *testing.T) {
	var budgets map[string]float64
	if err := json.Unmarshal([]byte(readRepoFile(t, "ci", "pkgtime", "budgets.json")), &budgets); err != nil {
		t.Fatal(err)
	}
	var plan struct {
		Pinned []struct {
			Member string `json:"member"`
			Limit  string `json:"limit"`
		} `json:"pinned"`
	}
	if err := json.Unmarshal([]byte(readRepoFile(t, "ci", "shards.json")), &plan); err != nil {
		t.Fatal(err)
	}
	limits := map[string]string{}
	for _, p := range plan.Pinned {
		limits[p.Member] = p.Limit
	}
	for pkg, seconds := range budgets {
		if want := strconv.FormatFloat(seconds, 'f', -1, 64) + "s"; limits["./"+pkg] != want {
			t.Errorf("%s has a budget of %s and is pinned to amd64 with the limit %q", pkg, want, limits["./"+pkg])
		}
	}
}

// A shard of the plan keeps headroom under its 20-minute bound: its recorded
// time, slowed as on the slowest kind of node, is at most 70 % of the bound, so
// a slower suite is re-planned rather than hidden under a longer bound.
func TestShardsKeepHeadroomUnderTheirBound(t *testing.T) {
	const (
		headroom = 0.7
		phone    = 2.4 // the slowest measured arm64/amd64 ratio of a shard kind
	)
	var plan struct {
		Shards []struct {
			ID      string  `json:"id"`
			Seconds float64 `json:"seconds"`
		} `json:"shards"`
	}
	if err := json.Unmarshal([]byte(readRepoFile(t, "ci", "shards.json")), &plan); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(readRepoFile(t, "Jenkinsfile"), "@Field final Map BOUND_MINUTES = [shard: 20,") {
		t.Fatal("the shard bound is not 20 minutes")
	}
	for _, s := range plan.Shards {
		if s.Seconds*phone > headroom*20*60 {
			t.Errorf("%s: %.0f recorded seconds leave too little headroom under 20 minutes", s.ID, s.Seconds)
		}
	}
}
