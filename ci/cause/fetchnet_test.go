package cause

import (
	"bytes"
	"encoding/xml"
	"strconv"
	"strings"
	"testing"
)

// The output of the one test village-hall #53's three stability runs failed on:
// npm ci in a ci/lintcheck fixture, cut off by the LAN npm cache going away
// mid-download.
const npmReset = `--- FAIL: TestESLintFailsOnAPlantedViolation (118.46s)
    fixtures_test.go:133: npm ci in web/: exit 1 on the unmodified tree, want 0
        npm error code ECONNRESET
        npm error network aborted
        npm error network This is a problem related to network connectivity.
        npm error network In most cases you are behind a proxy or have bad network settings.
        npm error network
        npm error network If you are behind a proxy, please make sure that the 'proxy' config is set properly.  See: 'npm help config'
        npm error A complete log of this run can be found in: /tmp/npm-cache/_logs/2026-12-18T13_29_04_252Z-debug-0.log
FAIL
FAIL	github.com/n-orlov/village-hall/ci/lintcheck	293.719s
`

// A genuine assertion failure in another package.
const assertion = `--- FAIL: TestCreateTask (0.01s)
    tasks_test.go:40: POST /api/tasks: status 500, want 201
FAIL
FAIL	github.com/n-orlov/village-hall/internal/server	30.104s
`

// A genuine failure whose message names a network error in prose, and the
// words npm and Go print, but not as either tool prints a failed fetch.
const prose = `--- FAIL: TestLeaseRenewAfterNetworkError (0.20s)
    lease_test.go:88: renew after a network error: status 409, want 200
        network: aborted by the client
        want ECONNRESET passed through to the caller, got nil
        the npm error code ECONNRESET is not retried
    lease_test.go:95: dial tcp 127.0.0.1:8080: connect: connection refused
FAIL
FAIL	github.com/n-orlov/village-hall/internal/cli	1.502s
`

// goFetch is a test that runs go build in a fixture module, failing with the
// go command's own lines as given.
func goFetch(lines ...string) string {
	out := "--- FAIL: TestBuildsTheFixture (12.00s)\n    build_test.go:30: go build in testdata/mod: exit 1\n" +
		"        go: downloading golang.org/x/mod v0.21.0\n"
	for _, l := range lines {
		out += "        " + l + "\n"
	}
	return out + "FAIL\nFAIL\tgithub.com/n-orlov/village-hall/ci/goexec\t14.020s\n"
}

const okLines = "ok  \tgithub.com/n-orlov/village-hall/ci/cause\t12.301s\n" +
	"?   \tgithub.com/n-orlov/village-hall/cmd/board\t[no test files]\n"

// stability is the records of the units Stability 1 to <n>, one a log, each with
// the run directory ci/stability.sh leaves it under
// ci-results/stability/run-<i>/ (TMPDIR there): run-1.log, go test's output,
// and summary.log with the verdict and the tally. An empty log is a run that
// passed, its unit's row too.
func stability(logs ...string) map[string]string {
	files := map[string]string{
		"distributed/timing.md": timingHead + row("Suite", "pass", 1, "pass"),
	}
	for i, log := range logs {
		d := "stability/run-" + strconv.Itoa(i+1) + "/board-stability.Ab3xQ" + strconv.Itoa(i) + "/"
		verdict, tally := "PASS (exit 0)", "1/1 passed"
		if log != "" {
			verdict, tally = "FAIL (exit 1)", "0/1 passed"
			files["distributed/timing.md"] += row("Stability "+strconv.Itoa(i+1), "fail", 1, "fail:1")
		} else {
			files["distributed/timing.md"] += row("Stability "+strconv.Itoa(i+1), "pass", 1, "pass")
		}
		run := okLines + log
		files[d+"run-1.log"] = run
		files[d+"summary.log"] = "=== RUN 1 ===\n" + run + "=== RUN 1: " + verdict + " ===\n" +
			"full per-run logs and combined summary log kept in: /w/" + d + "\n" + tally + "\n"
	}
	return files
}

// TestCauseFetchFailureInAStabilityRun: a stability run whose only failing test
// failed on a dependency fetch the network broke is infrastructure; a failure of
// another kind keeps test beside it.
func TestCauseFetchFailureInAStabilityRun(t *testing.T) {
	cases := map[string]struct {
		files map[string]string
		want  string
	}{
		// village-hall #53: all three runs failed on the npm reset alone.
		"#53, npm ECONNRESET in every run":               {stability(npmReset, npmReset, npmReset), "infrastructure"},
		"npm ECONNRESET in one run, the others pass":     {stability("", npmReset, ""), "infrastructure"},
		"npm ECONNRESET beside another test's assertion": {stability(strings.Replace(npmReset, "FAIL\nFAIL\tgithub.com/n-orlov/village-hall/ci/lintcheck\t293.719s\n", "", 1)+assertion, npmReset, npmReset), "test, infrastructure"},
		"npm ECONNRESET, another run's assertion":        {stability(npmReset, assertion, npmReset), "test, infrastructure"},
		"a genuine failure that says network in prose":   {stability(prose, prose, prose), "test"},
		"a genuine assertion":                            {stability(assertion, "", ""), "test"},
		"npm ETIMEDOUT":                                  {stability(strings.Replace(npmReset, "code ECONNRESET", "code ETIMEDOUT", 1)), "infrastructure"},
		"npm EAI_AGAIN, older npm":                       {stability(strings.ReplaceAll(strings.Replace(npmReset, "code ECONNRESET", "code EAI_AGAIN", 1), "npm error", "npm ERR!")), "infrastructure"},
		"npm registry E503": {stability("--- FAIL: TestPrettier (40.00s)\n    fixtures_test.go:133: npm ci in web/: exit 1\n" +
			"        npm error code E503\n        npm error 503 Service Unavailable - GET http://npm-cache.lan:4873/eslint\n" +
			"FAIL\nFAIL\tgithub.com/n-orlov/village-hall/ci/lintcheck\t41.000s\n"), "infrastructure"},
		"npm E404 is a test": {stability("--- FAIL: TestPrettier (40.00s)\n    fixtures_test.go:133: npm ci in web/: exit 1\n" +
			"        npm error code E404\n        npm error 404 Not Found - GET http://npm-cache.lan:4873/eslintt\n" +
			"FAIL\nFAIL\tgithub.com/n-orlov/village-hall/ci/lintcheck\t41.000s\n"), "test"},
		// The Go module proxy and checksum database.
		"go proxy 502": {stability(goFetch(
			"go: golang.org/x/mod@v0.21.0: reading http://goproxy.lan:3000/golang.org/x/mod/@v/v0.21.0.zip: 502 Bad Gateway")), "infrastructure"},
		"go proxy dial i/o timeout": {stability(goFetch(
			`go: golang.org/x/mod@v0.21.0: Get "https://proxy.golang.org/golang.org/x/mod/@v/v0.21.0.mod": dial tcp 142.250.180.17:443: i/o timeout`)), "infrastructure"},
		"go proxy connection reset": {stability(goFetch(
			`go: golang.org/x/mod@v0.21.0: Get "http://goproxy.lan:3000/golang.org/x/mod/@v/v0.21.0.zip": read tcp 10.0.0.2:51234->10.0.0.3:3000: read: connection reset by peer`)), "infrastructure"},
		"go checksum database TLS handshake timeout": {stability(goFetch(
			`verifying golang.org/x/mod@v0.21.0: golang.org/x/mod@v0.21.0: Get "https://sum.golang.org/lookup/golang.org/x/mod@v0.21.0": net/http: TLS handshake timeout`)), "infrastructure"},
		"go checksum database 504": {stability(goFetch(
			"verifying golang.org/x/mod@v0.21.0/go.mod: golang.org/x/mod@v0.21.0/go.mod: reading https://sum.golang.org/lookup/golang.org/x/mod@v0.21.0: 504 Gateway Timeout")), "infrastructure"},
		"go proxy 404 is a test": {stability(goFetch(
			"go: golang.org/x/mod@v9.9.9: reading http://goproxy.lan:3000/golang.org/x/mod/@v/v9.9.9.info: 404 Not Found")), "test"},
		"go proxy fetch beside a build error": {stability(goFetch(
			`go: golang.org/x/mod@v0.21.0: Get "https://proxy.golang.org/golang.org/x/mod/@v/v0.21.0.mod": dial tcp 142.250.180.17:443: i/o timeout`) +
			"# github.com/n-orlov/village-hall/internal/store\ninternal/store/store.go:12:2: undefined: x\n" +
			"FAIL\tgithub.com/n-orlov/village-hall/internal/store [build failed]\n"), "test, infrastructure"},
		// A parent test with no output of its own fails because its subtest did.
		"npm reset in a subtest": {stability("--- FAIL: TestFixtures (60.00s)\n    --- FAIL: TestFixtures/eslint (60.00s)\n" +
			"        fixtures_test.go:133: npm ci in web/: exit 1\n            npm error code ECONNREFUSED\n" +
			"FAIL\nFAIL\tgithub.com/n-orlov/village-hall/ci/lintcheck\t61.000s\n"), "infrastructure"},
		"npm reset, then a panic": {stability(strings.Replace(npmReset, "FAIL\nFAIL", "panic: test timed out after 25m0s\nFAIL", 1)), "test, infrastructure"},
		"a package that failed with no failing test": {stability(npmReset +
			"FAIL\tgithub.com/n-orlov/village-hall/internal/store\t0.020s\n"), "test, infrastructure"},
		"a failed run with no test named": {stability("ci/run.sh: docker: Cannot connect to the Docker daemon\n"), "test"},
		"a run directory with no summary": {func() map[string]string {
			f := stability(npmReset)
			f["stability/run-2/.keep"] = ""
			f["distributed/timing.md"] += row("Stability 2", "fail", 1, "fail:1")
			return f
		}(), "test, infrastructure"},
		"a summary with no tally": {func() map[string]string {
			f := stability(npmReset)
			f["stability/run-2/board-stability.cut/summary.log"] = "=== RUN 1 ===\n"
			f["distributed/timing.md"] += row("Stability 2", "fail", 1, "fail:1")
			return f
		}(), "test, infrastructure"},
		"no stability records": {map[string]string{
			"distributed/timing.md": timingHead + row("Stability 1", "fail", 1, "fail:1"),
		}, "test"},
		// Each unit is explained by its own run's records alone.
		"another run's records explain nothing": {func() map[string]string {
			f := stability(npmReset)
			f["distributed/timing.md"] += row("Stability 2", "fail", 1, "fail:1")
			return f
		}(), "test, infrastructure"},
		"a fetch failure beside a flaky list, which is no cause": {func() map[string]string {
			f := stability(npmReset)
			f["flaky-go.txt"] = "TestSomething\n"
			return f
		}(), "infrastructure"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if got := derive(t, c.files); got != c.want {
				t.Fatalf("derived cause %q, want %q", got, c.want)
			}
		})
	}
}

// goJUnit is a junit-go.xml as gotestsum writes it (encoding/xml: a newline in
// the failure text is &#xA;, a double quote &#34;), one testcase per
// "classname :: name" key, failing with the output given (a passing one with
// "").
func goJUnit(t *testing.T, cases ...[2]string) string {
	t.Helper()
	var b bytes.Buffer
	b.WriteString("<testsuites>\n\t<testsuite tests=\"" + strconv.Itoa(len(cases)) + "\" name=\"github.com/n-orlov/village-hall/ci/lintcheck\">\n")
	for _, c := range cases {
		cls, name, _ := strings.Cut(c[0], " :: ")
		b.WriteString("\t\t<testcase classname=\"" + cls + "\" name=\"" + name + "\" time=\"1.000000\"")
		if c[1] == "" {
			b.WriteString("></testcase>\n")
			continue
		}
		b.WriteString(">\n\t\t\t<failure message=\"Failed\" type=\"\">")
		if err := xml.EscapeText(&b, []byte(c[1])); err != nil {
			t.Fatal(err)
		}
		b.WriteString("</failure>\n\t\t</testcase>\n")
	}
	b.WriteString("\t</testsuite>\n</testsuites>\n")
	return b.String()
}

// TestCauseFetchFailureInTheSuite: the Suite unit failed on the Go package
// matrix alone, and junit-go.xml's failing tests failed on a dependency fetch.
func TestCauseFetchFailureInTheSuite(t *testing.T) {
	const lint = "github.com/n-orlov/village-hall/ci/lintcheck :: TestESLintFailsOnAPlantedViolation"
	const srv = "github.com/n-orlov/village-hall/internal/server :: TestCreateTask"
	npm := "=== RUN   TestESLintFailsOnAPlantedViolation\n" + strings.Split(npmReset, "FAIL\n")[0] + strings.Split(npmReset, "\n")[0] + "\n"
	goNet := goFetch(`go: golang.org/x/mod@v0.21.0: Get "https://proxy.golang.org/golang.org/x/mod/@v/v0.21.0.mod": dial tcp 142.250.180.17:443: i/o timeout`)
	suite := func(outcome, reasons, junit string) map[string]string {
		return map[string]string{
			"distributed/timing.md": timingHead + row("Suite", "fail", 1, outcome) + row("Lint", "pass", 1, "pass"),
			"suite-failures.txt":    reasons,
			"junit-go.xml":          junit,
		}
	}
	cases := map[string]struct {
		files map[string]string
		want  string
	}{
		"npm reset alone": {suite("fail:1", "error: Go package matrix\n",
			goJUnit(t, [2]string{lint, npm}, [2]string{srv, ""})), "infrastructure"},
		"go proxy dial timeout alone": {suite("fail:1", "error: Go package matrix\n",
			goJUnit(t, [2]string{"github.com/n-orlov/village-hall/ci/goexec :: TestBuildsTheFixture", goNet})), "infrastructure"},
		"npm reset beside an assertion": {suite("fail:1", "error: Go package matrix\n",
			goJUnit(t, [2]string{lint, npm}, [2]string{srv, assertion})), "test, infrastructure"},
		"a genuine failure that says network in prose": {suite("fail:1", "error: Go package matrix\n",
			goJUnit(t, [2]string{srv, prose})), "test"},
		"npm reset beside a Vitest failure": {suite("fail:1", "error: Vitest\nerror: Go package matrix\n",
			goJUnit(t, [2]string{lint, npm})), "test, infrastructure"},
		"npm reset, the Suite cut by its bound": {suite("fail:timeout", "error: Go package matrix\n",
			goJUnit(t, [2]string{lint, npm})), "timeout"},
		"npm reset, no suite-failures record": {func() map[string]string {
			f := suite("fail:1", "", goJUnit(t, [2]string{lint, npm}))
			delete(f, "suite-failures.txt")
			return f
		}(), "test, infrastructure"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if got := derive(t, c.files); got != c.want {
				t.Fatalf("derived cause %q, want %q", got, c.want)
			}
		})
	}
}

// TestCauseFetchFailureInAGoShard: a go shard of the pipeline is its packages'
// Go tests, so a failing test of its junit that failed on a dependency fetch is
// infrastructure, and anything else beside it keeps test.
func TestCauseFetchFailureInAGoShard(t *testing.T) {
	const lint = "github.com/n-orlov/village-hall/ci/lintcheck :: TestESLintFailsOnAPlantedViolation"
	const srv = "github.com/n-orlov/village-hall/internal/server :: TestCreateTask"
	npm := "=== RUN   TestESLintFailsOnAPlantedViolation\n" + strings.Split(npmReset, "FAIL\n")[0]
	shard := func(outcome, junit, gate string) map[string]string {
		files := map[string]string{
			"distributed/timing.md": timingHead + row("go-02", "fail", 1, outcome) + row("go-01", "pass", 1, "pass"),
			"junit-go-02.xml":       junit,
			// The merged report holds every shard's failures: a shard reads its own.
			"junit-go.xml": goJUnit(t, [2]string{srv, assertion}),
		}
		if gate != "" {
			files["gate-go-02.txt"] = gate
		}
		return files
	}
	cases := map[string]struct {
		files map[string]string
		want  string
	}{
		"npm reset alone":               {shard("fail:1", goJUnit(t, [2]string{lint, npm}, [2]string{srv, ""}), ""), "infrastructure"},
		"npm reset beside an assertion": {shard("fail:1", goJUnit(t, [2]string{lint, npm}, [2]string{srv, assertion}), ""), "test, infrastructure"},
		"npm reset beside a gate":       {shard("fail:1", goJUnit(t, [2]string{lint, npm}), "the run wrote no coverage data\n"), "gate, infrastructure"},
		"an assertion":                  {shard("fail:1", goJUnit(t, [2]string{srv, assertion}), ""), "test"},
		"no JUnit file":                 {shard("fail:1", "", ""), "test"},
		"cut by its bound":              {shard("fail:timeout", goJUnit(t, [2]string{lint, npm}), ""), "timeout"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if got := derive(t, c.files); got != c.want {
				t.Fatalf("derived cause %q, want %q", got, c.want)
			}
		})
	}
}
