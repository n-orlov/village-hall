// shardsh_e2e_test.go runs e2e shards for real, Playwright and the board binary
// and nothing stubbed, and reads the coverage data each one writes; runs the
// parts of a split spec to see each test in one of them; and runs
// e2e/serve.sh against stubs for the order in which it stops.
package repocheck

// The runs below start Chromium, so this package is of the plan's docker class:
// ci/shardplan reads the next line.
//
//shardplan:browser

import (
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A whole-file e2e shard, a part that runs the rest of a split file and a part
// that runs listed titles each write coverage data under their own id, and it
// holds what the served board ran, which only a `vh serve` that exited after
// writing its counters leaves. The runs are in a copy of the checkout: a shard
// installs packages and builds in its own.
func TestShardRunE2EWritesCoverageOfTheServedBoard(t *testing.T) {
	root, err := repositoryRoot()
	if err != nil {
		t.Fatal(err)
	}
	dir := copyCheckout(t, root)

	plan := committedPlan(t)
	// The committed plan's quickest shard of a sort.
	quickest := func(sort string, is func(planShard) bool) int {
		best := -1
		for i, s := range plan.Shards {
			if s.Kind == "e2e" && is(s) && (best < 0 || s.Seconds < plan.Shards[best].Seconds) {
				best = i
			}
		}
		if best < 0 {
			t.Fatalf("ci/shards.json has no %s e2e shard", sort)
		}
		return best
	}
	whole := quickest("whole-file", func(s planShard) bool { return len(s.Tests) == 0 && !s.Rest })
	rest := quickest("rest-of-a-file", func(s planShard) bool { return s.Rest })
	listed := quickest("listed-titles", func(s planShard) bool { return len(s.Tests) > 0 })

	run := func(sort, id string) {
		t.Helper()
		// Under the nightly's -race too, the runs here are plain ones.
		cmd := exec.Command("sh", "ci/shard.sh", "--inside", id)
		cmd.Dir = dir
		cmd.Env = slices.DeleteFunc(os.Environ(), func(v string) bool {
			return strings.HasPrefix(v, "BOARD_") || strings.HasPrefix(v, "VH_")
		})
		console, err := cmd.CombinedOutput()
		if err != nil || !strings.Contains(string(console), "shard "+id+" is green") {
			t.Fatalf("%s shard %s: %v\n%s", sort, id, err, console)
		}
		covdata := filepath.Join("ci-results", "covdata-"+id)
		if names := shardResults(t, dir, id); !slices.Contains(names, filepath.Base(covdata)) {
			t.Errorf("%s shard %s: --results does not name %s: %v", sort, id, filepath.Base(covdata), names)
		}
		covered := exec.Command("go", "tool", "covdata", "func", "-i="+covdata)
		covered.Dir = dir
		report, err := covered.CombinedOutput()
		if err != nil {
			t.Fatalf("%s shard %s: go tool covdata: %v\n%s", sort, id, err, report)
		}
		// server.Serve runs in `vh serve` alone, not in the `vh admin` commands
		// that set the store up.
		serve := regexp.MustCompile(`(?m)/internal/server/server\.go:\d+:\s+Serve\s+([0-9.]+)%$`).FindStringSubmatch(string(report))
		if serve == nil || serve[1] == "0.0" {
			t.Errorf("%s shard %s: the coverage data holds nothing of the served board (server.Serve: %v)", sort, id, serve)
		}
	}
	// A committed part may be most of a full shard of a slow spec. In the copy's
	// plan, never the checkout's, the two parts are those of smoke.spec.ts, which
	// has two tests: one is listed, and the rest part runs the other.
	small := []string{"e2e/smoke.spec.ts"}
	plan.Shards[listed].Members = small
	plan.Shards[listed].Tests = []string{"the embedded UI shell is served at /"}
	plan.Shards[rest].Members = small
	data, err := json.MarshalIndent(plan, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	writeShardFile(t, filepath.Join(dir, "ci", "shards.json"), string(data)+"\n", 0o644)

	run("whole-file", plan.Shards[whole].ID)
	run("rest-of-a-file", plan.Shards[rest].ID)
	run("listed-titles", plan.Shards[listed].ID)
}

// e2e/serve.sh builds the board binary with -cover when it is handed a
// GOCOVERDIR, and on SIGTERM exits only after the server has: the server writes
// its counters as it exits, and the shard's container goes with the shard.
func TestE2EServeBuildsForCoverageAndOutlastsTheServer(t *testing.T) {
	// The stub `go build -o <binary>` writes a server that is slow to exit.
	const stubGo = `#!/bin/sh
echo "$*" >> "$STUB_DIR/go.args"
while [ "$1" != -o ]; do shift; done
case $2 in
    */fake-oidc) printf '#!/bin/sh\necho http://127.0.0.1:1\nexec sleep 30\n' > "$2" ;;
    *) cat > "$2" <<'VH'
#!/bin/sh
[ "$1" = serve ] || exit 0
trap 'sleep 1; echo "${GOCOVERDIR:-unset}" > "$STUB_DIR/exited"; exit 0' TERM
: > "$STUB_DIR/serving"
while :; do sleep 0.1; done
VH
    ;;
esac
chmod +x "$2"
`
	for name, tc := range map[string]struct {
		env          []string
		build, where string // the board's `go build` flags, and GOCOVERDIR in the server
	}{
		"no coverage asked":       {nil, "build -o ", "unset"},
		"a mode and no directory": {[]string{"E2E_COVERMODE=atomic"}, "build -o ", "unset"},
		"a directory":             {[]string{"GOCOVERDIR=/abs/cov"}, "build -cover -o ", "/abs/cov"},
		"a directory and a mode":  {[]string{"GOCOVERDIR=/abs/cov", "E2E_COVERMODE=atomic"}, "build -cover -covermode=atomic -o ", "/abs/cov"},
		// As the dry run prints it: from e2e/, where Playwright starts the script.
		"a relative directory": {[]string{"GOCOVERDIR=../ci-results/cov", "E2E_COVERMODE=set"}, "build -cover -covermode=set -o ", "DIR/ci-results/cov"},
	} {
		t.Run(name, func(t *testing.T) {
			dir, stubs := t.TempDir(), t.TempDir()
			writeShardFile(t, filepath.Join(dir, "e2e", "serve.sh"), readRepoFile(t, "e2e", "serve.sh"), 0o755)
			writeShardFile(t, filepath.Join(dir, "internal", "webui", "dist", "index.html"), "x", 0o644)
			writeShardFile(t, filepath.Join(stubs, "go"), stubGo, 0o755)
			cmd := exec.Command("sh", "serve.sh")
			cmd.Dir = filepath.Join(dir, "e2e")
			cmd.Env = append([]string{
				"PATH=" + stubs + string(os.PathListSeparator) + os.Getenv("PATH"),
				"STUB_DIR=" + stubs, "E2E_PORT=1", "E2E_WORK=" + t.TempDir(),
			}, tc.env...)
			cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() { _ = cmd.Process.Kill() }()
			for until := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
				if _, err := os.Stat(filepath.Join(stubs, "serving")); err == nil {
					break
				}
				if time.Now().After(until) {
					t.Fatal("the server did not start")
				}
			}
			if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
				t.Fatal(err)
			}
			_ = cmd.Wait() // exits 143
			// Read at once: a script that did not wait has not left this yet.
			where, err := os.ReadFile(filepath.Join(stubs, "exited"))
			if err != nil {
				t.Fatalf("serve.sh exited before its server did: %v", err)
			}
			resolved, err := filepath.EvalSymlinks(dir)
			if err != nil {
				t.Fatal(err)
			}
			got := strings.Replace(strings.TrimSpace(string(where)), resolved+"/e2e/..", "DIR", 1)
			if got != tc.where {
				t.Errorf("the server's GOCOVERDIR is %q, want %q", got, tc.where)
			}
			args, err := os.ReadFile(filepath.Join(stubs, "go.args"))
			if err != nil {
				t.Fatal(err)
			}
			board, _, _ := strings.Cut(string(args), "\n")
			if !strings.HasPrefix(board, tc.build) || !strings.HasSuffix(board, "/vh ./cmd/vh") {
				t.Errorf("the board was built by `go %s`, want `go %s.../vh ./cmd/vh`", board, tc.build)
			}
		})
	}
}

// copyCheckout copies the files of the checkout, tracked or not yet, but none
// that git ignores; and the pipeline's stashed web build when there is one.
func copyCheckout(t *testing.T, root string) string {
	t.Helper()
	list := exec.Command("git", "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	list.Dir = root
	out, err := list.Output()
	if err != nil {
		t.Fatalf("git ls-files: %v", err)
	}
	names := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
	dist := filepath.Join("internal", "webui", "dist")
	if _, err := os.Stat(filepath.Join(root, dist, ".ci-stashed-build")); err == nil {
		err = filepath.WalkDir(filepath.Join(root, dist), func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			name, err := filepath.Rel(root, path)
			names = append(names, name)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	for _, name := range names {
		info, err := os.Stat(filepath.Join(root, name))
		if os.IsNotExist(err) || (err == nil && info.IsDir()) {
			continue // deleted and not staged, or a link to a directory
		}
		if err != nil {
			t.Fatal(err)
		}
		body, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		writeShardFile(t, filepath.Join(dir, name), string(body), info.Mode().Perm())
	}
	return dir
}

// loneSurrogate stands in a title of splitSpec for one UTF-16 surrogate without
// its pair, which a JavaScript string holds and a Go one does not.
const loneSurrogate = "LONE"

// splitSpec is a spec file whose tests have the given title paths: each path
// but its last title is a describe. A test adds its title, joined as here and
// quoted, to the file "ran" of the run's output directory: no reporter's view
// of the title is in the way.
func splitSpec(t *testing.T, paths [][]string) string {
	t.Helper()
	quote := func(s string) string {
		data, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	js := func(title string) string { return strings.ReplaceAll(quote(title), loneSurrogate, `\ud800`) }
	spec := "import { appendFileSync } from 'node:fs';\nimport { test } from '@playwright/test';\n" +
		"const ran = (title: string) => () => appendFileSync(`${process.env.E2E_OUT}/ran`, JSON.stringify(title) + '\\n');\n"
	for _, p := range paths {
		last := len(p) - 1
		body := "test(" + js(p[last]) + ", ran(" + quote(strings.Join(p, " › ")) + "));"
		for _, describe := range slices.Backward(p[:last]) {
			body = "test.describe(" + js(describe) + ", () => { " + body + " });"
		}
		spec += body + "\n"
	}
	return spec
}

// annotatedTests are tests whose annotations are written under the name of the
// property the planner reads a test's title from, or under a name the junit
// reporter writes as it: it drops a control character and writes a list of one
// as its member. Most of them name the recorded test "pays by card".
const annotatedTests = `test('notes an alias', { annotation: { type: 'shard-plan-title-id', description: 'pays by card' } }, ran('notes an alias'));
test('aliases when run', () => { test.info().annotations.push({ type: 'shard-plan-title-id', description: 'pays by card' }); ran('aliases when run')(); });
test.describe('Grouped', { annotation: { type: 'shard-plan-title-id', description: 'pays by card' } }, () => {
  test('inherits an alias', ran('Grouped › inherits an alias'));
  test('inherits it too', ran('Grouped › inherits it too'));
});
test('aliases by a dropped character', { annotation: { type: 'shard-plan-\u0007title-id', description: 'pays by card' } }, ran('aliases by a dropped character'));
test('aliases by a list', () => { test.info().annotations.push({ type: ['shard-plan-title-id'] as unknown as string, description: 'pays by card' }); ran('aliases by a list')(); });
test('names no test', { annotation: [{ type: 'shard-plan-title-id', description: 'no such title' }, { type: 'shard-plan-title-id' }] }, ran('names no test'));
`

// The parts of a spec that the planner splits by title run each of its tests in
// exactly one part, and a test added later in the rest part alone, whatever the
// titles look like and whatever the tests are annotated with. This runs Playwright itself: its report of the whole file,
// the tests' times taken out, is the planner's input, and each part is run by
// the commands ci/shard.sh prints for it.
func TestSplitSpecRunsEachTestInOnePart(t *testing.T) {
	root, err := repositoryRoot()
	if err != nil {
		t.Fatal(err)
	}
	dir := copyCheckout(t, root)
	sh := func(script string) (string, error) {
		cmd := exec.Command("sh", "-ec", script)
		cmd.Dir = dir
		cmd.Env = slices.DeleteFunc(os.Environ(), func(v string) bool {
			return strings.HasPrefix(v, "BOARD_") || strings.HasPrefix(v, "VH_") || strings.HasPrefix(v, "E2E_")
		})
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	must := func(script string) string {
		t.Helper()
		out, err := sh(script)
		if err != nil {
			t.Fatalf("%s: %v\n%s", script, err, out)
		}
		return out
	}
	must("cd e2e && npm ci --no-audit --no-fund")

	const member = "e2e/checkout.spec.ts"
	recorded := [][]string{
		// A test named like a describe, whose tests other parts may list.
		{"Checkout"}, {"Checkout", "confirms receipt"}, {"Checkout", "declines a card"}, {"Checkout", "takes cash"},
		{"Cart", "Cart"}, {"Cart", "Cart", "totals"}, {"Cart", "Cart", "totals", "again"},
		{"pays by card"}, {"empties the cart"},
		// Titles a line of a test list would not hold as they are.
		{"sizes › small"}, {"sizes", "large"}, {"a>b"}, {" spaced  out "}, {"# not a comment"},
		{"[lists] not a project"}, {`"quoted" & <tagged> 'title'`}, {"over\ntwo lines"},
		// Titles the report's name attribute, or a parser of it, does not hold as
		// they are: the ends of lines, the characters Playwright drops, those XML
		// forbids and those Go's strings cannot hold.
		{"Alpha\r\nheading"}, {"Beta\rheading"}, {"Beta\r\ndescribe", "a test"}, {"Bell\arings"}, {"Bell\brings"},
		{"Del\u007fand C1\u009f"}, {"Nul\x00"}, {"Noncharacter\ufffe"}, {"Noncharacter\uffff"}, {"Half " + loneSurrogate},
		{`Escaped \u0007`}, {"Escaped \\\a"},
	}
	added := [][]string{
		{"Checkout", "refunds orders"}, {"pays by card", "in a describe named like a test"},
		{"Cart", "Cart", "totals", "again", "deeper"}, {"empties the cart "}, {"empties"}, {"a new one"},
		{"sizes › small", "nested"},
		// Each differs from a recorded title only in what the report may lose.
		// Not "Half \ufffd": Playwright gives it the id of the half surrogate's
		// test, and runs no file that holds both.
		{"Alpha\nheading"}, {"Alpha\rheading"}, {"Beta\nheading"}, {"Beta\ndescribe", "a test"}, {"Bellrings"},
		{"Bell\x01rings"}, {`Bell\u0007rings`}, {"Deland C1"}, {"Nul"}, {"Noncharacter"}, {"Noncharacter\ufffd"},
		{`Half \ud800`}, {"Escaped \a"}, {`Escaped \u005cu0007`},
	}
	annotated := [][]string{
		{"notes an alias"}, {"aliases when run"}, {"Grouped", "inherits an alias"}, {"Grouped", "inherits it too"},
		{"aliases by a dropped character"}, {"aliases by a list"}, {"names no test"},
	}
	// whole is the spec with the tests of paths and the annotated ones.
	whole := func(paths [][]string) string { return splitSpec(t, paths) + annotatedTests }
	title := func(path []string) string { return strings.Join(path, " › ") }
	specFile := filepath.Join(dir, filepath.FromSlash(member))
	// ran is the titles of the tests that ran, from the file they write.
	ran := func(out string) []string {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(dir, out, "ran"))
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			var name string
			if err := json.Unmarshal([]byte(line), &name); err != nil {
				t.Fatal(err)
			}
			names = append(names, name)
		}
		return names
	}

	// The named build: a run of the whole file, with no time for any test and
	// 33 s for each in the file's time, so that a part holds seven.
	writeShardFile(t, specFile, whole(recorded), 0o644)
	recorded = slices.Concat(recorded, annotated)
	must(`mkdir build && cd e2e && E2E_OUT=../build npx playwright test --no-deps '/checkout\.spec\.ts$'`)
	if got := ran("build"); len(got) != len(recorded) {
		t.Fatalf("the whole file ran %q", got)
	}
	report, err := os.ReadFile(filepath.Join(dir, "build", "junit.xml"))
	if err != nil {
		t.Fatal(err)
	}
	untimed := regexp.MustCompile(`(<testcase [^>]*?) time="[^"]*"`).ReplaceAllString(string(report), "$1")
	untimed = regexp.MustCompile(`(<testsuite [^>]*?) time="[^"]*"`).ReplaceAllString(untimed, `$1 time="`+strconv.Itoa(33*len(recorded))+`"`)
	writeShardFile(t, filepath.Join(dir, "build", "junit-playwright.xml"), untimed, 0o644)
	for _, name := range []string{"junit-go.xml", "junit-features-gotestsum.xml", "junit-features-postgres-gotestsum.xml"} {
		writeShardFile(t, filepath.Join(dir, "build", name), `<testsuites><testsuite name="x"/></testsuites>`, 0o644)
	}
	must("go run ./ci/shardplan -junit build -build 'main #1'")

	var plan shardPlan
	data, err := os.ReadFile(filepath.Join(dir, "ci", "shards.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &plan); err != nil {
		t.Fatal(err)
	}
	var parts []planShard
	restID, seconds := "", 0.0
	for _, s := range plan.Shards {
		if slices.Contains(s.Members, member) {
			parts = append(parts, s)
			seconds += s.Seconds
			if s.Rest {
				restID = s.ID
			}
		}
	}
	if len(parts) < 4 || restID == "" || math.Abs(seconds-33*float64(len(recorded))) > 1 {
		t.Fatalf("%s is cut into %+v", member, parts)
	}

	// runPart runs the test commands of the shard's dry run.
	runPart := func(id string) (string, error) {
		t.Helper()
		dry := must("sh ci/shard.sh --dry-run " + id)
		_, commands, _ := strings.Cut(dry, "\n")
		out := "ci-results/playwright-" + id
		return sh("mkdir -p " + out + "\nrm -f " + out + "/ran\n" + commands)
	}
	// runners is the parts that ran each title of the spec as it now is.
	runners := func() map[string][]string {
		t.Helper()
		by := map[string][]string{}
		for _, s := range parts {
			if out, err := runPart(s.ID); err != nil {
				t.Fatalf("part %s: %v\n%s", s.ID, err, out)
			}
			for _, name := range ran("ci-results/playwright-" + s.ID) {
				by[name] = append(by[name], s.ID)
			}
		}
		return by
	}
	before := runners()
	// Each test is a title of its own to the planner: with no test timed, a
	// part's seconds are its share of the file's by the tests it runs.
	for _, s := range parts {
		count := len(ran("ci-results/playwright-" + s.ID))
		if want := 33 * float64(count); math.Abs(s.Seconds-want) > 1 {
			t.Errorf("part %s holds %g s and runs %d of the %d tests, want %.1f s", s.ID, s.Seconds, count, len(recorded), want)
		}
		if !s.Rest && len(s.Tests) != count {
			t.Errorf("part %s lists %q and runs %d tests", s.ID, s.Tests, count)
		}
	}
	for _, p := range recorded {
		if got := before[title(p)]; len(got) != 1 {
			t.Errorf("%q runs in %v, want one part", title(p), got)
		}
	}
	// The case is there: other listed parts hold tests of the describe.
	if test, inside := before["Checkout"], before["Checkout › takes cash"]; slices.Equal(test, inside) || slices.Contains(slices.Concat(test, inside), restID) {
		t.Errorf("the test Checkout runs in %v and one of the describe Checkout in %v, want two parts that list titles", test, inside)
	}
	// So is that of an added test told only by what the report may lose: its like
	// is in a part that lists titles.
	for _, listed := range []string{"Alpha\r\nheading", "Beta\rheading", "Beta\r\ndescribe › a test", "Bell\arings", "Half " + loneSurrogate} {
		if slices.Contains(before[listed], restID) {
			t.Errorf("%q runs in the rest part, want one that lists it", listed)
		}
	}
	if len(before) != len(recorded) {
		t.Errorf("the parts ran %d tests, want %d: %v", len(before), len(recorded), before)
	}

	// recorded ends with the annotated tests, which the spec writes itself.
	writeShardFile(t, specFile, whole(slices.Concat(added, recorded[:len(recorded)-len(annotated)])), 0o644)
	after := runners()
	for _, p := range recorded {
		if got := after[title(p)]; !slices.Equal(got, before[title(p)]) {
			t.Errorf("%q runs in %v once tests are added, want %v as before", title(p), got, before[title(p)])
		}
	}
	for _, p := range added {
		if got := after[title(p)]; !slices.Equal(got, []string{restID}) {
			t.Errorf("the added %q runs in %v, want the rest part %s alone", title(p), got, restID)
		}
	}

	// With every title gone, a part that lists titles has nothing to run: that
	// is red and says what to do, and no test is lost.
	writeShardFile(t, specFile, splitSpec(t, added), 0o644)
	for _, s := range parts {
		out, err := runPart(s.ID)
		if s.Rest {
			if got := ran("ci-results/playwright-" + s.ID); err != nil || len(got) != len(added) {
				t.Errorf("the rest part ran %q (%v), want the %d added tests", got, err, len(added))
			}
		} else if err == nil || !strings.Contains(out, "regenerate ci/shards.json") {
			t.Errorf("the empty part %s: %v, want a failure that asks for a new plan:\n%s", s.ID, err, out)
		}
	}
}
