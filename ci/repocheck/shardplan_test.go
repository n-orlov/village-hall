// shardplan_test.go holds the committed shard plan (ci/shards.json, written by
// ci/shardplan) to the checkout: every Go package and e2e spec file is in one
// shard, every feature file in one of each database leg, and the list of
// entries pinned to amd64 is short and each entry names its real-time limit
// (docs/ci.md "The shard plan"). planProblems is a pure function of the plan
// and the checkout's members, fed the committed plan and small fixtures.
package repocheck

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// shardPlan is ci/shards.json.
type shardPlan struct {
	Build          string      `json:"build"`
	TargetSeconds  float64     `json:"target_seconds"`
	DefaultSeconds float64     `json:"default_seconds"`
	Shards         []planShard `json:"shards"`
	Pinned         []planPin   `json:"pinned"`
}

type planShard struct {
	ID      string   `json:"id"`
	Kind    string   `json:"kind"`
	Class   string   `json:"class"`
	Seconds float64  `json:"seconds"`
	Workers int      `json:"workers"`
	Members []string `json:"members"`
	// Of a part of a split spec or Go package: the tests it runs, or the rest.
	Tests []string `json:"tests"`
	Rest  bool     `json:"rest"`
}

// planPin keeps one member on amd64: its subject is the real-time Limit, which
// Reason names.
type planPin struct {
	Member string `json:"member"`
	Limit  string `json:"limit"`
	Reason string `json:"reason"`
}

// planTree is what the checkout holds for the plan to run; browser lists the
// members that run one.
type planTree struct {
	packages, features, specs, browser []string
}

const pinnedMax = 10

// planProblems: each member of the checkout is in exactly one shard of each
// kind that runs it (a spec file or Go package split by test: in the parts of
// one split, splitProblems), no shard lists anything else, a shard that runs a browser is
// of the docker class, and the pinned list is in order (pinProblems).
func planProblems(p shardPlan, tree planTree) []string {
	kinds := []struct {
		name    string
		members []string
	}{
		{"go", tree.packages},
		{"features-sqlite", tree.features},
		{"features-postgres", tree.features},
		{"e2e", tree.specs},
	}
	var problems []string
	listed := map[string]map[string]int{}
	for _, k := range kinds {
		listed[k.name] = map[string]int{}
	}
	parts := map[string][]planShard{} // the parts of a split member, by member
	for _, s := range p.Shards {
		if s.Rest || len(s.Tests) != 0 {
			if (s.Kind != "e2e" && s.Kind != "go") || len(s.Members) != 1 {
				problems = append(problems, fmt.Sprintf("shard %s runs part of a member, which only a shard of one spec file or one Go package does", s.ID))
			} else {
				parts[s.Members[0]] = append(parts[s.Members[0]], s)
			}
		}
		if listed[s.Kind] == nil {
			problems = append(problems, fmt.Sprintf("shard %s is of the unknown kind %q", s.ID, s.Kind))
			continue
		}
		for _, m := range s.Members {
			listed[s.Kind][m]++
			if s.Class != "docker" && slices.Contains(tree.browser, m) {
				problems = append(problems, fmt.Sprintf("shard %s runs a browser for %s and is of the class %q, not docker", s.ID, m, s.Class))
			}
		}
	}
	for _, k := range kinds {
		for _, m := range k.members {
			switch n := listed[k.name][m]; {
			case n == 0:
				problems = append(problems, fmt.Sprintf("%s is in no %s shard", m, k.name))
			case n > 1 && len(parts[m]) != n:
				problems = append(problems, fmt.Sprintf("%s is %d times in the %s shards", m, n, k.name))
			}
		}
		for _, m := range slices.Sorted(maps.Keys(listed[k.name])) {
			if !slices.Contains(k.members, m) {
				problems = append(problems, fmt.Sprintf("%s, in a %s shard, is not in the checkout", m, k.name))
			}
		}
	}
	for _, m := range slices.Sorted(maps.Keys(parts)) {
		problems = append(problems, splitProblems(m, parts[m])...)
		if strings.HasPrefix(m, "./") && slices.ContainsFunc(p.Pinned, func(pin planPin) bool { return pin.Member == m }) {
			problems = append(problems, m+" is split, and its pinned limit is one of the whole package")
		}
	}
	return append(problems, pinProblems(p.Pinned, tree)...)
}

// splitProblems: the parts of a split spec or Go package run each of its tests
// once. Exactly one part runs the rest, so a test no part lists still runs; each
// other part lists tests, and none is listed twice. A spec's title is a whole one
// (e2e/part-reporter.ts), so a test may be named like another part's describe.
func splitProblems(spec string, parts []planShard) []string {
	var problems, titles []string
	rest := 0
	for _, s := range parts {
		if s.Rest {
			rest++
		}
		if s.Rest == (len(s.Tests) != 0) {
			problems = append(problems, fmt.Sprintf("shard %s of %s must either list tests or take the rest", s.ID, spec))
		}
		titles = append(titles, s.Tests...)
	}
	if rest != 1 {
		problems = append(problems, fmt.Sprintf("%s is split with %d parts that take the rest, want one", spec, rest))
	}
	slices.Sort(titles)
	for i, title := range titles {
		if i > 0 && title == titles[i-1] {
			problems = append(problems, fmt.Sprintf("%s: the test %q is in two parts", spec, title))
		}
	}
	return problems
}

// pinProblems: at most pinnedMax entries, each a member of the checkout named
// once, with its real-time limit as a duration ("40s", "115ms") that the reason
// quotes.
func pinProblems(pins []planPin, tree planTree) []string {
	var problems []string
	if len(pins) > pinnedMax {
		problems = append(problems, fmt.Sprintf("the pinned list has %d entries, more than %d", len(pins), pinnedMax))
	}
	members := slices.Concat(tree.packages, tree.features, tree.specs)
	seen := map[string]bool{}
	for _, pin := range pins {
		if !slices.Contains(members, pin.Member) {
			problems = append(problems, fmt.Sprintf("pinned %q is not in the checkout", pin.Member))
		}
		if seen[pin.Member] {
			problems = append(problems, fmt.Sprintf("pinned %q is listed twice", pin.Member))
		}
		seen[pin.Member] = true
		if d, err := time.ParseDuration(pin.Limit); err != nil || d <= 0 {
			problems = append(problems, fmt.Sprintf("pinned %q: the limit %q is not a real-time limit such as \"40s\"", pin.Member, pin.Limit))
			continue
		}
		whole := regexp.MustCompile(`(^|[^\w.])` + regexp.QuoteMeta(pin.Limit) + `($|\W)`)
		if !whole.MatchString(pin.Reason) {
			problems = append(problems, fmt.Sprintf("pinned %q: the reason %q does not name the real-time limit %s", pin.Member, pin.Reason, pin.Limit))
		}
	}
	return problems
}

// committedPlan reads ci/shards.json; a field it does not know (a misspelt
// "pinned" would hide the list) fails.
func committedPlan(t *testing.T) shardPlan {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(readRepoFile(t, "ci", "shards.json")))
	dec.DisallowUnknownFields()
	var p shardPlan
	if err := dec.Decode(&p); err != nil {
		t.Fatalf("ci/shards.json: %v", err)
	}
	return p
}

// A shardBuild is a build a shard may run its Go tests in: on a node of either
// architecture, with -race in the nightly (ci/shardplan lists the same four).
type shardBuild struct {
	arch string
	args []string
}

var shardBuilds = []shardBuild{{"amd64", nil}, {"arm64", nil}, {"amd64", []string{"-race"}}, {"arm64", []string{"-race"}}}

// goList is what `go list` prints in dir for a build.
func goList(t *testing.T, dir string, build shardBuild, args ...string) string {
	t.Helper()
	cmd := exec.Command("go", slices.Concat([]string{"list"}, build.args, args)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH="+build.arch, "CGO_ENABLED=1")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list %v: %v: %s", args, err, stderr.String())
	}
	return string(out)
}

func checkoutFiles(t *testing.T, dir, pattern string) []string {
	t.Helper()
	found, err := filepath.Glob(filepath.Join("..", "..", dir, pattern))
	if err != nil || len(found) == 0 {
		t.Fatalf("no %s/%s: %v", dir, pattern, err)
	}
	for i, f := range found {
		found[i] = dir + "/" + filepath.Base(f)
	}
	return found
}

func checkoutTree(t *testing.T) planTree {
	t.Helper()
	packages, browsers := checkoutPackages(t, filepath.Join("..", ".."))
	tree := planTree{
		packages: packages,
		features: checkoutFiles(t, "features", "*.feature"),
		specs:    checkoutFiles(t, "e2e", "*.spec.ts"),
	}
	tree.browser = slices.Concat(tree.specs, browsers, browserFeatures(t, tree.features))
	return tree
}

var browserLine = regexp.MustCompile(`(?m)^//shardplan:browser\r?$`)

// checkoutPackages lists the packages of dir that a shard has to run, those of
// any of its builds, and the ones with a test file that declares a browser in
// one of them (ci/shardplan reads the same line).
func checkoutPackages(t *testing.T, dir string) (packages, browsers []string) {
	t.Helper()
	// A file name may hold any byte but NUL, a newline included, so each field
	// ends in one, and only the line of the next package follows a NUL.
	const format = `{{.ImportPath}}{{"\x00"}}{{.Module.Path}}{{"\x00"}}{{.Dir}}{{"\x00"}}` +
		`{{range .TestGoFiles}}{{.}}{{"\x00"}}{{end}}{{range .XTestGoFiles}}{{.}}{{"\x00"}}{{end}}`
	for _, build := range shardBuilds {
		for _, record := range strings.Split(goList(t, dir, build, "-f", format, "./..."), "\x00\n") {
			if record == "" {
				continue
			}
			f := strings.Split(record, "\x00")
			name := "."
			if f[0] != f[1] {
				name = "./" + strings.TrimPrefix(f[0], f[1]+"/")
			}
			packages = append(packages, name)
			for _, file := range f[3:] {
				body, err := os.ReadFile(filepath.Join(f[2], file))
				if err != nil {
					t.Fatal(err)
				}
				if browserLine.Match(body) {
					browsers = append(browsers, name)
				}
			}
		}
	}
	slices.Sort(packages)
	slices.Sort(browsers)
	return slices.Compact(packages), slices.Compact(browsers)
}

// browserFeatures lists the feature files with a @browser tag line.
func browserFeatures(t *testing.T, features []string) []string {
	t.Helper()
	tag := regexp.MustCompile(`(?m)^\s*(@\S+\s+)*@browser(\s|$)`)
	return slices.DeleteFunc(slices.Clone(features), func(f string) bool {
		return !tag.MatchString(readRepoFile(t, filepath.FromSlash(f)))
	})
}

func TestShardPlanHoldsEveryMemberOnce(t *testing.T) {
	plan := committedPlan(t)
	// The list is there, empty or not: an entry is added to it, not to a new
	// field nobody reads.
	if plan.Pinned == nil {
		t.Error("ci/shards.json has no pinned list")
	}
	for _, problem := range planProblems(plan, checkoutTree(t)) {
		t.Errorf("ci/shards.json: %s (regenerate it: docs/ci.md \"The shard plan\")", problem)
	}
}

// The browser work of the checkout is seen as such (the e2e specs, the package
// whose tests run e2e shards for real and the feature whose step drives a
// Chromium), so TestShardPlanHoldsEveryMemberOnce holds their shards to the
// docker class.
func TestShardPlanSeesTheBrowserWork(t *testing.T) {
	tree := checkoutTree(t)
	for _, probe := range []string{"./ci/repocheck", "features/ui_keys.feature", "e2e/worker-isolation.spec.ts"} {
		if !slices.Contains(tree.browser, probe) {
			t.Errorf("%s starts a browser and is not declared to (docs/ci.md \"The shard plan\")", probe)
		}
	}
}

// The check sees a browser declared in a file that only one architecture, or
// only -race, compiles, from whichever machine it runs on.
func TestShardPlanSeesTheBrowserWorkOfEveryBuild(t *testing.T) {
	dir := t.TempDir()
	for file, body := range map[string]string{
		"go.mod":                "module m\n\ngo 1.26\n",
		"doc.go":                "package m\n",
		"b_arm64_test.go":       "//shardplan:browser\npackage m\n",
		"amd/doc.go":            "package amd\n",
		"amd/b_amd64_test.go":   "package amd_test\n\n//shardplan:browser\r\n",
		"race/doc.go":           "package race\n",
		"race/b_test.go":        "//go:build race\n\n//shardplan:browser\n\npackage race\n",
		"plain/p_arm64_test.go": "package plain\n",
		"mac/doc.go":            "package mac\n",
		"mac/b_darwin_test.go":  "//shardplan:browser\npackage mac\n",
		"odd/doc.go":            "package odd\n",
		// A name of one file, not of several: spaces, a tab, a newline, a bar.
		"odd/a b\tc\nd|e_arm64_test.go": "//shardplan:browser\npackage odd\n",
	} {
		path := filepath.Join(dir, filepath.FromSlash(file))
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, arch := range []string{"amd64", "arm64"} {
		t.Setenv("GOARCH", arch)
		packages, browsers := checkoutPackages(t, dir)
		if want := []string{".", "./amd", "./mac", "./odd", "./plain", "./race"}; !slices.Equal(packages, want) {
			t.Errorf("from %s: packages %v, want %v", arch, packages, want)
		}
		if want := []string{".", "./amd", "./odd", "./race"}; !slices.Equal(browsers, want) {
			t.Errorf("from %s: browser packages %v, want %v", arch, browsers, want)
		}
	}
}

func TestShardPlanCheckWantsTheDockerClassForABrowser(t *testing.T) {
	good, tree := planFixture()
	tree.browser = []string{"./a", "features/y.feature", "e2e/two.spec.ts"}
	for i := range good.Shards {
		good.Shards[i].Class = "docker"
	}
	wantProblems(t, "browser work in docker shards", planProblems(good, tree))
	for i, member := range []string{"./a", "features/y.feature", "features/y.feature", "e2e/two.spec.ts"} {
		bad, _ := planFixture()
		for j := range bad.Shards {
			bad.Shards[j].Class = "docker"
		}
		bad.Shards[i].Class = "light"
		wantProblems(t, "browser work in "+bad.Shards[i].ID, planProblems(bad, tree),
			fmt.Sprintf("shard %s runs a browser for %s and is of the class \"light\", not docker", bad.Shards[i].ID, member))
	}
}

// The ordinary Go tests of features/ (every one but TestFeatures, which the
// features shards run) run in exactly one go shard.
func TestShardPlanRunsTheOrdinaryFeaturesTestsInOneGoShard(t *testing.T) {
	var ordinary []string
	for _, file := range checkoutFiles(t, "features", "*_test.go") {
		parsed, err := parser.ParseFile(token.NewFileSet(), filepath.Join("..", "..", file), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range parsed.Decls {
			f, ok := decl.(*ast.FuncDecl)
			if ok && f.Recv == nil && strings.HasPrefix(f.Name.Name, "Test") && f.Name.Name != "TestFeatures" && f.Name.Name != "TestMain" {
				ordinary = append(ordinary, f.Name.Name)
			}
		}
	}
	if len(ordinary) == 0 {
		t.Fatal("features/ has no ordinary Go test")
	}
	var holding []string
	for _, s := range committedPlan(t).Shards {
		for _, m := range s.Members {
			if s.Kind == "go" && m == "./features" {
				holding = append(holding, s.ID)
			}
		}
	}
	if len(holding) != 1 {
		t.Errorf("%d ordinary tests of features/ are in the go shards %v, want exactly one", len(ordinary), holding)
	}
}

// planFixture is a checkout and a plan that holds it whole.
func planFixture() (shardPlan, planTree) {
	tree := planTree{
		packages: []string{".", "./a", "./features"},
		features: []string{"features/x.feature", "features/y.feature"},
		specs:    []string{"e2e/one.spec.ts", "e2e/two.spec.ts"},
	}
	var p shardPlan
	for _, s := range []struct {
		kind    string
		members []string
	}{
		{"go", tree.packages},
		{"features-sqlite", tree.features},
		{"features-postgres", tree.features},
		{"e2e", tree.specs},
	} {
		p.Shards = append(p.Shards, planShard{ID: s.kind + "-01", Kind: s.kind, Members: slices.Clone(s.members)})
	}
	return p, tree
}

func wantProblems(t *testing.T, name string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s:\n got %q\nwant %q", name, got, want)
	}
}

func TestShardPlanCheckNamesAMissingAndADoubledMember(t *testing.T) {
	good, tree := planFixture()
	wantProblems(t, "a whole plan", planProblems(good, tree))
	for i, s := range good.Shards {
		member := s.Members[1]

		missing, _ := planFixture()
		missing.Shards[i].Members = slices.Delete(missing.Shards[i].Members, 1, 2)
		wantProblems(t, "missing from "+s.Kind, planProblems(missing, tree),
			member+" is in no "+s.Kind+" shard")

		doubled, _ := planFixture()
		doubled.Shards = append(doubled.Shards, planShard{ID: s.Kind + "-02", Kind: s.Kind, Members: []string{member}})
		wantProblems(t, "doubled in "+s.Kind, planProblems(doubled, tree),
			member+" is 2 times in the "+s.Kind+" shards")
	}

	stale, _ := planFixture()
	stale.Shards[0].Members = append(stale.Shards[0].Members, "./gone")
	stale.Shards = append(stale.Shards, planShard{ID: "vitest-01", Kind: "vitest"})
	wantProblems(t, "what the checkout does not hold", planProblems(stale, tree),
		`shard vitest-01 is of the unknown kind "vitest"`,
		"./gone, in a go shard, is not in the checkout")
}

func TestShardPlanCheckWantsThePinsRealTimeLimit(t *testing.T) {
	good, tree := planFixture()
	good.Pinned = []planPin{
		{"./a", "40s", "its wall time is held to 40s, which a phone's core cannot meet"},
		{"e2e/one.spec.ts", "115ms", "asserts an answer within 115ms."},
		{"features/x.feature", "1.5s", "1.5s is the wait it is about"},
	}
	wantProblems(t, "pins that name their limits", planProblems(good, tree))

	for name, pin := range map[string]planPin{
		"no limit in the reason":  {"./a", "40s", "slow and flaky on a phone"},
		"another limit":           {"./a", "40s", "it must answer within 140s"},
		"a fraction of another":   {"./a", "5s", "it must answer within 1.5s"},
		"a longer unit":           {"./a", "5m", "it must answer within 5ms"},
		"no reason":               {"./a", "40s", ""},
		"no limit field":          {"./a", "", "it must answer within 40s"},
		"a limit that is no time": {"./a", "450 errors", "at most 450 errors"},
		"a limit of nothing":      {"./a", "0s", "0s"},
	} {
		bad, _ := planFixture()
		bad.Pinned = []planPin{pin}
		if got := planProblems(bad, tree); len(got) != 1 || !strings.Contains(got[0], "real-time limit") {
			t.Errorf("%s: got %q, want one problem about the real-time limit", name, got)
		}
	}

	bad, _ := planFixture()
	bad.Pinned = []planPin{{"./gone", "1s", "1s"}, {"./a", "1s", "1s"}, {"./a", "1s", "1s"}}
	wantProblems(t, "stale and doubled pins", planProblems(bad, tree),
		`pinned "./gone" is not in the checkout`, `pinned "./a" is listed twice`)
}

func TestShardPlanCheckRefusesAnEleventhPin(t *testing.T) {
	p, tree := planFixture()
	for i := range 11 {
		pkg := fmt.Sprintf("./p%d", i)
		tree.packages = append(tree.packages, pkg)
		p.Shards[0].Members = append(p.Shards[0].Members, pkg)
		p.Pinned = append(p.Pinned, planPin{pkg, "2s", "asserts an expiry 2s out"})
		if i == 9 {
			wantProblems(t, "ten pins", planProblems(p, tree))
		}
	}
	wantProblems(t, "eleven pins", planProblems(p, tree), "the pinned list has 11 entries, more than 10")
}

func TestShardPlanCheckCountsASplitSpecByPart(t *testing.T) {
	_, tree := planFixture()
	split := func(parts ...planShard) shardPlan {
		p, _ := planFixture()
		p.Shards[3].Members = []string{"e2e/two.spec.ts"}
		for i, part := range parts {
			part.ID, part.Kind, part.Members = fmt.Sprintf("e2e-%02d", i+2), "e2e", []string{"e2e/one.spec.ts"}
			p.Shards = append(p.Shards, part)
		}
		return p
	}
	a, b, rest := planShard{Tests: []string{"d › a"}}, planShard{Tests: []string{"b"}}, planShard{Rest: true}
	wantProblems(t, "a whole split", planProblems(split(a, b, rest), tree))
	wantProblems(t, "no rest part", planProblems(split(a, b), tree),
		"e2e/one.spec.ts is split with 0 parts that take the rest, want one")
	wantProblems(t, "one part that lists tests", planProblems(split(a), tree),
		"e2e/one.spec.ts is split with 0 parts that take the rest, want one")
	wantProblems(t, "two rest parts", planProblems(split(a, rest, rest), tree),
		"e2e/one.spec.ts is split with 2 parts that take the rest, want one")
	wantProblems(t, "a part that does both", planProblems(split(a, planShard{Tests: []string{"b"}, Rest: true}), tree),
		"shard e2e-03 of e2e/one.spec.ts must either list tests or take the rest")
	wantProblems(t, "a whole run beside the parts", planProblems(split(a, rest, planShard{}), tree),
		"e2e/one.spec.ts is 3 times in the e2e shards")
	wantProblems(t, "a doubled test", planProblems(split(a, a, rest), tree),
		`e2e/one.spec.ts: the test "d › a" is in two parts`)
	wantProblems(t, "a test named like a describe", planProblems(split(a, planShard{Tests: []string{"d"}}, rest), tree))

	for i, id := range []string{"go-01", "features-sqlite-01"} {
		p, _ := planFixture()
		p.Shards[i].Rest = true
		if id == "features-sqlite-01" {
			p.Shards[i].Members, tree.features = tree.features[:1], tree.features[:1]
			p.Shards[2].Members = tree.features
		}
		wantProblems(t, "a part of what is not split", planProblems(p, tree),
			"shard "+id+" runs part of a member, which only a shard of one spec file or one Go package does")
	}
}

func TestShardPlanCheckCountsASplitPackageByPart(t *testing.T) {
	_, tree := planFixture()
	split := func(parts ...planShard) shardPlan {
		p, _ := planFixture()
		p.Shards[0].Members = []string{".", "./features"}
		for i, part := range parts {
			part.ID, part.Kind, part.Members = fmt.Sprintf("go-%02d", i+2), "go", []string{"./a"}
			p.Shards = append(p.Shards, part)
		}
		return p
	}
	a, b, rest := planShard{Tests: []string{"TestA"}}, planShard{Tests: []string{"TestB"}}, planShard{Rest: true}
	wantProblems(t, "a whole split", planProblems(split(a, b, rest), tree))
	wantProblems(t, "no rest part", planProblems(split(a, b), tree),
		"./a is split with 0 parts that take the rest, want one")
	wantProblems(t, "a whole run beside the parts", planProblems(split(a, rest, planShard{}), tree),
		"./a is 3 times in the go shards")
	wantProblems(t, "a doubled test", planProblems(split(a, a, rest), tree),
		`./a: the test "TestA" is in two parts`)
	pinned := split(a, rest)
	pinned.Pinned = []planPin{{"./a", "40s", "its wall time is held to 40s"}}
	wantProblems(t, "a split package with a limit", planProblems(pinned, tree),
		"./a is split, and its pinned limit is one of the whole package")
}
