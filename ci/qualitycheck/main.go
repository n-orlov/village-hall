// Package main implements ci/qualitycheck, R187's gate driver behind
// ci/quality.sh.
//
//	go run ./ci/qualitycheck -config <ci/quality.json> -profile <merged coverprofile>
//
// It reads thresholds from exactly one place, the checked-in
// ci/quality.json ("coverage" floors, "crap" ceiling, each with its own
// "enabled" flag), runs every gate whose flag is on, prints one report
// section per on gate (top offenders, plus what to do about each), and
// exits non-zero if any on gate fails. With every gate off (the
// checked-in state at this task) it prints that nothing is enabled and
// exits 0.
//
// Exit codes mirror ci/crapgate's own convention: 0 every on gate
// passed (or none are on), 1 at least one on gate failed, 2 a
// usage/input error (missing -config, an unreadable/malformed
// ci/quality.json, or a profile a gate needed but did not get).
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// coverageConfig is R187's coverage-gate thresholds: a floor over the
// whole merged profile, a floor every product package must individually
// clear, and the cmd/fake-* fixtures' own, lower floor (R187: "they get
// their own, lower coverage floor").
type coverageConfig struct {
	Enabled      bool    `json:"enabled"`
	TotalFloor   float64 `json:"total_floor"`
	PackageFloor float64 `json:"package_floor"`
	FixtureFloor float64 `json:"fixture_floor"`
}

// crapConfig is R187's CRAP-gate ceiling. FixtureCeiling is carried as
// its own field even though R187 sets it equal to Ceiling ("the same
// CRAP ceiling as product") -- storing it explicitly, rather than
// silently reusing Ceiling, is what lets a loosening test (task 085)
// catch either one being loosened on its own.
type crapConfig struct {
	Enabled        bool    `json:"enabled"`
	Ceiling        float64 `json:"ceiling"`
	FixtureCeiling float64 `json:"fixture_ceiling"`
}

// config is the whole of ci/quality.json. ci/quality.sh and every gate
// read thresholds only from here (criterion 1): no other file, flag or
// environment variable carries a threshold.
type config struct {
	Coverage coverageConfig `json:"coverage"`
	Crap     crapConfig     `json:"crap"`
	Trivy    trivyConfig    `json:"trivy"`

	Govulncheck govulncheckConfig `json:"govulncheck"`
	Golangci    golangciConfig    `json:"golangci"`

	CrapTS           crapTSConfig           `json:"crap_ts"`
	FrontendCoverage frontendCoverageConfig `json:"frontend_coverage"`
	TrivyImage       trivyImageConfig       `json:"trivy_image"`
	MutationGo       mutationGoConfig       `json:"mutation_go"`
	Stryker          strykerConfig          `json:"stryker"`
	SBOMModule       switchConfig           `json:"sbom_module"`
	SBOMFrontend     switchConfig           `json:"sbom_frontend"`
	SBOMImage        switchConfig           `json:"sbom_image"`
	OpenAPILint      switchConfig           `json:"openapi_lint"`
	OpenAPIDrift     switchConfig           `json:"openapi_drift"`
}

// trivyBase carries the trivy gate's flag-supplied options (binary,
// target, cache dir, ignore file); run fills in the severity from the
// config and the clock. A package variable so run's signature, which
// every other gate's tests use, stays put.
var trivyBase = trivyOptions{Target: ".", IgnoreFile: ".trivyignore", CacheDir: "/tmp/board-trivy-cache", DBRetryDelay: trivyDBRetryDelay}

// govulncheckBase carries the govulncheck gate's flag-supplied options.
var govulncheckBase = govulncheckOptions{Target: "."}

// mutationDeferred (-mutation-deferred) moves the judging of the two mutation
// gates, mutation-go and stryker, to the Jenkinsfile's Mutation stage: that
// stage runs after Quality, and on a branch build it does not run at all, so
// there is no ci-results/mutation/ yet for these rows to read. The stage's
// command, ci/mutation.sh, evaluates the same reports against the same
// ci/quality.json thresholds and fails the build below them.
var mutationDeferred bool

// golangciBase carries the golangci gate's flag-supplied options.
var golangciBase = golangciOptions{Target: "."}

func main() {
	configPath := flag.String("config", "", "path to ci/quality.json (required)")
	profilePath := flag.String("profile", "", "path to the merged coverage profile (required if an on gate needs it)")
	flag.StringVar(&trivyBase.Binary, "trivy-bin", "trivy", "trivy executable")
	flag.StringVar(&trivyBase.Target, "trivy-target", ".", "directory the trivy gate scans")
	flag.StringVar(&trivyBase.CacheDir, "trivy-cache", "/tmp/board-trivy-cache", "trivy DB cache directory")
	flag.StringVar(&trivyBase.IgnoreFile, "trivy-ignore", ".trivyignore", "trivy exceptions file")
	flag.StringVar(&govulncheckBase.Binary, "govulncheck-bin", "govulncheck", "govulncheck executable")
	flag.StringVar(&govulncheckBase.Target, "govulncheck-target", ".", "module root the govulncheck gate scans")
	flag.StringVar(&govulncheckBase.CacheDir, "govulncheck-cache", "", "XDG_CACHE_HOME for govulncheck (its vuln DB cache); empty inherits")
	flag.StringVar(&golangciBase.Script, "golangci-script", "", "the shared golangci-lint invocation (default ci/golangci.sh under -golangci-target)")
	flag.StringVar(&golangciBase.Target, "golangci-target", ".", "repository root the golangci gate runs from")
	flag.BoolVar(&mutationDeferred, "mutation-deferred", false, "report the mutation gates as judged by the Mutation stage (ci/mutation.sh) instead of reading its reports")
	flag.StringVar(&unitResultsDir, "unit-results", "", "directory the units left their results in; a failed or cut unit is named in a units section (empty: off)")
	flag.StringVar(&sbomBase.OutDir, "sbom-outdir", "ci-results", "directory the SBOM gates write their CycloneDX files into")
	printDBArgs := flag.Bool("trivy-db-args", false, "print the trivy database flags trivyDBArgs builds from the environment, one line, and exit (ci/release-build.sh)")
	flag.Parse()
	if printDBArgsMode(*printDBArgs, os.Getenv, os.Stdout) {
		return
	}
	sbomBase.Binary, sbomBase.CacheDir = trivyBase.Binary, trivyBase.CacheDir
	trivyBase.DBArgs = trivyDBArgs(os.Getenv)
	sbomBase.DBArgs = trivyBase.DBArgs

	os.Exit(finish(run(*configPath, *profilePath)))
}

// finish writes run's outcome and returns the process exit code: a usage error
// goes to stderr as "qualitycheck: <err>", anything else prints the report.
func finish(report string, exitCode int, err error) int {
	return finishTo(os.Stdout, os.Stderr, report, exitCode, err)
}

// finishTo is finish with its two streams named, so a test can read them.
func finishTo(stdout, stderr io.Writer, report string, exitCode int, err error) int {
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "qualitycheck:", err)
		return exitCode
	}
	_, _ = fmt.Fprint(stdout, report)
	return exitCode
}

// gateResult is one gate's outcome: its report section and whether it
// passed.
type gateResult struct {
	name string
	ok   bool
	// deferred marks a gate this run did not judge because another unit
	// does (the mutation gates under -mutation-deferred). A deferred gate
	// stays ok, so the exit status is unchanged, but its verdict line says
	// deferred, never passed.
	deferred bool
	output   string
}

// run is main's testable core: it never touches flag/os.Exit directly.
func run(configPath, profilePath string) (report string, exitCode int, err error) {
	if configPath == "" {
		return "", 2, fmt.Errorf("-config is required")
	}

	cfg, err := loadConfig(configPath)
	if err != nil {
		return "", 2, err
	}

	results, anyEnabled, err := runEnabledGates(enabledGates(cfg, configPath, profilePath))
	if err != nil {
		return "", 2, err
	}

	text, overallOK := renderGateReport(withUnitsGate(results))
	if !anyEnabled {
		text += fmt.Sprintf("ci/quality.sh: no gates are enabled in %s\n", configPath)
	}

	if !overallOK {
		return text, 1, nil
	}
	return text, 0, nil
}

// withUnitsGate puts the units gate's section first when -unit-results names a
// directory and a unit left something to report there.
func withUnitsGate(results []gateResult) []gateResult {
	if unitResultsDir == "" {
		return results
	}
	if units, found := runUnitsGate(unitResultsDir); found {
		return append([]gateResult{units}, results...)
	}
	return results
}

// gateRunner is one enabled gate: its report name and the function that
// runs it (a non-nil error is a usage error, exit 2).
type gateRunner struct {
	name string
	run  func() (ok bool, output string, err error)
	// deferred is set for a gate whose run is deferredToMutationStage.
	deferred bool
}

// enabledGates lists, in report order, the gates cfg switches on.
func enabledGates(cfg config, configPath, profilePath string) []gateRunner {
	var gates []gateRunner
	if cfg.Crap.Enabled {
		gates = append(gates, gateRunner{name: "crap", run: func() (bool, string, error) {
			return profileGate("crap", profilePath, func() (bool, string, error) {
				return runCrapGate(profilePath, cfg.Crap.Ceiling)
			})
		}})
	}
	if cfg.Coverage.Enabled {
		gates = append(gates, gateRunner{name: "coverage", run: func() (bool, string, error) {
			return profileGate("coverage", profilePath, func() (bool, string, error) {
				return runCoverageGate(configPath, profilePath)
			})
		}})
	}
	if cfg.Trivy.Enabled {
		gates = append(gates, gateRunner{name: "trivy", run: func() (bool, string, error) {
			opts := trivyBase
			opts.Severity = cfg.Trivy.Severity
			opts.Now = time.Now()
			return runTrivyGate(opts)
		}})
	}
	if cfg.Govulncheck.Enabled {
		gates = append(gates, gateRunner{name: "govulncheck", run: func() (bool, string, error) {
			return runGovulncheckGate(govulncheckBase)
		}})
	}
	if cfg.Golangci.Enabled {
		gates = append(gates, gateRunner{name: "golangci", run: func() (bool, string, error) {
			return runGolangciGate(golangciBase)
		}})
	}
	return append(gates, newGates(cfg, configPath)...)
}

// newGates lists the section 15.4 gates beyond deck's five, in report order.
func newGates(cfg config, configPath string) []gateRunner {
	var gates []gateRunner
	add := func(on bool, name string, run func() (bool, string, error)) {
		if on {
			gates = append(gates, gateRunner{name: name, run: run})
		}
	}
	add(cfg.CrapTS.Enabled, "crap-ts", func() (bool, string, error) {
		return runCrapTSGate(configPath, sbomBase.OutDir)
	})
	add(cfg.FrontendCoverage.Enabled, "frontend-coverage", func() (bool, string, error) {
		return runFrontendCoverageGate(filepath.Join(webCoverageDir(sbomBase.OutDir), "coverage-summary.json"),
			cfg.FrontendCoverage.TotalFloor, cfg.FrontendCoverage.FileFloor)
	})
	add(cfg.TrivyImage.Enabled, "trivy-image", func() (bool, string, error) {
		opts := trivyBase
		opts.Severity, opts.Now, opts.Image = cfg.TrivyImage.Severity, time.Now(), imageTarInput
		return runTrivyImageGate(opts)
	})
	addMutation := func(on bool, name string, run func() (bool, string, error)) {
		if on && mutationDeferred {
			gates = append(gates, deferredGate(name))
			return
		}
		add(on, name, run)
	}
	addMutation(cfg.MutationGo.Enabled, "mutation-go", func() (bool, string, error) {
		return runMutationGate(configPath, mutationReportDir(sbomBase.OutDir))
	})
	addMutation(cfg.Stryker.Enabled, "stryker", func() (bool, string, error) {
		return runStrykerGate(configPath, sbomBase.OutDir)
	})
	add(cfg.SBOMModule.Enabled, "sbom-module", func() (bool, string, error) {
		return runSBOMGate(sbomModule(sbomBase))
	})
	add(cfg.SBOMFrontend.Enabled, "sbom-frontend", func() (bool, string, error) {
		return runSBOMGate(sbomFrontend(sbomBase))
	})
	add(cfg.SBOMImage.Enabled, "sbom-image", func() (bool, string, error) {
		return runSBOMGate(sbomImage(sbomBase))
	})
	add(cfg.OpenAPILint.Enabled, "openapi-lint", runOpenAPILintGate)
	add(cfg.OpenAPIDrift.Enabled, "openapi-drift", runOpenAPIDriftGate)
	return gates
}

// runEnabledGates runs gates in order, stopping at the first usage error.
func runEnabledGates(gates []gateRunner) (results []gateResult, anyEnabled bool, err error) {
	for _, g := range gates {
		ok, out, rerr := g.run()
		if rerr != nil {
			return nil, true, rerr
		}
		results = append(results, gateResult{name: g.name, ok: ok, deferred: g.deferred, output: out})
	}
	return results, len(gates) > 0, nil
}

// verdictPrefix starts the one machine-readable line that ends every gate
// section. ci/jenkins-report.sh reads that line and nothing else of a section.
const verdictPrefix = "gate verdict: "

// verdict is the gate's state, derived only from ok and deferred: a failed
// gate is failed whatever it says, a deferred one is deferred (and stays ok),
// anything else passed.
func (r gateResult) verdict() string {
	switch {
	case !r.ok:
		return "failed"
	case r.deferred:
		return "deferred"
	default:
		return "passed"
	}
}

// renderGateReport writes one "=== name gate ===" section per result, each
// ending in exactly one `gate verdict: passed|failed|deferred` line, and
// reports whether every gate was ok (a deferred gate is).
func renderGateReport(results []gateResult) (text string, overallOK bool) {
	var b strings.Builder
	overallOK = true
	for _, r := range results {
		fmt.Fprintf(&b, "=== %s gate ===\n", r.name)
		b.WriteString(r.output)
		if !strings.HasSuffix(r.output, "\n") {
			b.WriteString("\n")
		}
		b.WriteString(verdictPrefix + r.verdict() + "\n")
		if !r.ok {
			overallOK = false
		}
	}
	return b.String(), overallOK
}

// loadConfig reads and parses path as a config. A missing or malformed
// file is a usage error (exit 2), never a silent "every gate off".
func loadConfig(path string) (config, error) {
	data, err := os.ReadFile(path) //nolint:gosec // G304: the config path is the tool's own command-line argument
	if err != nil {
		return config{}, fmt.Errorf("reading %s: %w", path, err)
	}
	var cfg config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return config{}, fmt.Errorf("parsing %s: %w", path, err)
	}
	return cfg, nil
}

// exitStatusLineRe matches the diagnostic "exit status N" line `go run`
// itself appends to stderr whenever the target program exits non-zero.
// `go run` does not propagate that program's own exit code as its own
// (it always exits 1 for any build or run failure), so this is the only
// way to recover crapgate's REAL exit code (1: offenders found, 2:
// usage/input error) rather than treating every failure as a gate loss.
var exitStatusLineRe = regexp.MustCompile(`(?m)^exit status ([0-9]+)\n?`)

// goRunTool runs `go run <pkg> <args...>` and recovers the tool's real exit
// code (see exitStatusLineRe), stripping go run's own "exit status N" line
// from the returned text. A failure to start go at all is an error.
func goRunTool(pkg string, args ...string) (text string, exitCode int, err error) {
	cmd := exec.Command("go", append([]string{"run", pkg}, args...)...) //nolint:gosec // G204: runs go run on an in-repo tool package with the gate's own fixed arguments
	out, runErr := cmd.CombinedOutput()
	text = string(out)
	if runErr == nil {
		return text, 0, nil
	}
	var exitErr *exec.ExitError
	if !errors.As(runErr, &exitErr) {
		return text, 0, fmt.Errorf("running %s: %w", pkg, runErr)
	}
	exitCode = 1
	if m := exitStatusLineRe.FindStringSubmatch(text); m != nil {
		if n, convErr := strconv.Atoi(m[1]); convErr == nil {
			exitCode = n
		}
		text = exitStatusLineRe.ReplaceAllString(text, "")
	}
	return text, exitCode, nil
}

// coverageLost is the file ci/shardmerge leaves beside the merged profile,
// naming the shards whose coverage the profile lacks.
const coverageLost = "coverage-missing.txt"

// profileGate runs a gate over the merged coverage profile, which the go and
// features shards of ci/shards.json make. A gate whose input a failed shard
// left missing fails naming the shard: with no profile at all it has nothing to
// run over, and with a part of one its own output follows. Either way it is the
// gate that fails, never the run: the other gates still report.
func profileGate(name, profilePath string, gate func() (bool, string, error)) (bool, string, error) {
	if profilePath == "" {
		return gate()
	}
	lost := strings.Join(strings.Fields(readTrimmed(filepath.Join(filepath.Dir(profilePath), coverageLost))), ", ")
	producer := "the go and features shards of ci/shards.json (merged by ci/shard-merge.sh)"
	if lost != "" {
		producer = "the lane of shard " + lost + ", which failed or was cut off,"
	}
	if _, err := os.Stat(profilePath); errors.Is(err, os.ErrNotExist) {
		return inputMissing(name, producer, []string{profilePath})
	}
	ok, out, err := gate()
	if lost == "" {
		return ok, out, err
	}
	if err != nil {
		out += err.Error() + "\n"
	}
	return false, fmt.Sprintf("%s gate: FAILED, input missing: the coverage of shard %s\n"+
		"what to do: fix that lane (it failed or was cut off); what the gate says of the part there is follows.\n%s", name, lost, out), nil
}

// runCoverageGate shells out to ci/covgate, which reads the thresholds from
// the same config file and scores the merged profile.
func runCoverageGate(configPath, profilePath string) (ok bool, output string, err error) {
	if profilePath == "" {
		return false, "", fmt.Errorf("-profile is required when the coverage gate is enabled")
	}
	text, exitCode, err := goRunTool("./ci/covgate", "-config", configPath, "-profile", profilePath)
	if err != nil {
		return false, text, err
	}
	switch exitCode {
	case 0:
		return true, text + "what to do: nothing -- every coverage floor is met (act on any tighten prompt above).\n", nil
	case 1:
		return false, text + "what to do: add behaviour tests (error paths, edge cases) for the named package(s); " +
			"never lower a floor in ci/quality.json or list a measured package as excluded.\n", nil
	default:
		return false, text, fmt.Errorf("ci/covgate exited %d (usage/input error): %s", exitCode, text)
	}
}

// runCrapGate shells out to ci/crapgate over the whole module (no
// -filter): R187's fixture rule gives cmd/fake-* the SAME CRAP ceiling
// as product ("the same CRAP ceiling as product"), so one whole-tree
// scan at Ceiling already enforces FixtureCeiling too for as long as
// the two stay equal -- exactly the invariant the loosening test
// (task 085) exists to keep true.
func runCrapGate(profilePath string, ceiling float64) (ok bool, output string, err error) {
	if profilePath == "" {
		return false, "", fmt.Errorf("-profile is required when the crap gate is enabled")
	}
	text, exitCode, err := goRunTool("./ci/crapgate",
		"-profile", profilePath,
		"-max", strconv.FormatFloat(ceiling, 'f', -1, 64))
	if err != nil {
		return false, text, err
	}

	switch exitCode {
	case 0:
		return true, text + "what to do: nothing -- every function is at or under the CRAP ceiling.\n", nil
	case 1:
		return false, text + "what to do: refactor the named offender(s) (split branches/loops, " +
			"extract helpers) or raise their test coverage; CRAP = cc^2*(1-cov)^3 + cc.\n", nil
	default:
		return false, text, fmt.Errorf("ci/crapgate exited %d (usage/input error): %s", exitCode, text)
	}
}
