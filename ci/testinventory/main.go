// Command testinventory writes the tests a checkout holds, as counted names,
// without running one of them and without reading the shard plan
// (docs/ci.md "The same tests as the commit"):
//
//	go run ./ci/testinventory -repo <checkout> -playwright <list.xml> -vitest <list.json> -out <inventory.json>
//
// The Go tests are read from the sources `go list` picks for Linux (with -race
// for a race build) and the scenarios from the feature files. Playwright and
// Vitest list their own tests: -playwright is the JUnit report of
// `playwright test --list` and -vitest the JSON of `vitest list`.
// ci/test-inventory.sh makes both and runs this; ci/shardmerge -inventory
// compares a merged report with the result.
package main

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"flag"
	"fmt"
	"go/ast"
	"go/doc"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	gherkin "github.com/cucumber/gherkin/go/v42"
)

// inventory is every test of a checkout. ci/shardmerge reads it.
type inventory struct {
	// Module is the Go module's path.
	Module string `json:"module"`
	// Go holds the top-level tests of each package, by import path.
	Go map[string]map[string]int `json:"go"`
	// Scenarios holds each database leg's scenarios, by feature file.
	Scenarios map[string]map[string]feature `json:"scenarios"`
	// Playwright holds the tests of each project, by spec file.
	Playwright map[string]map[string]map[string]int `json:"playwright"`
	// Vitest holds the tests of each test file.
	Vitest map[string]map[string]int `json:"vitest"`
}

// feature is one feature file on one leg: the name the reports give it and its
// scenarios, each outline row counted.
type feature struct {
	Feature string         `json:"feature"`
	Tests   map[string]int `json:"tests"`
}

// The Go test that runs every scenario: the legs list the scenarios themselves.
const (
	featuresDir     = "features"
	featuresWrapper = "TestFeatures"
)

// A scenario tagged so runs on the Postgres leg only (features/godog_test.go).
const postgresTag = "@postgres"

// Godog numbers the scenarios of one name in a report: the rows of an outline.
var rowSuffix = regexp.MustCompile(` #\d+$`)

func main() { os.Exit(run(os.Args[1:], os.Stderr)) }

type options struct {
	repo, playwright, vitest, out string
	race                          bool
}

func run(args []string, stderr io.Writer) int {
	var o options
	flags := flag.NewFlagSet("testinventory", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.StringVar(&o.repo, "repo", ".", "the checkout whose tests are listed")
	flags.StringVar(&o.playwright, "playwright", "", "the JUnit report of `playwright test --list`")
	flags.StringVar(&o.vitest, "vitest", "", "the JSON of `vitest list`")
	flags.StringVar(&o.out, "out", "", "the inventory file to write")
	flags.BoolVar(&o.race, "race", false, "list the Go tests of a -race build")
	if err := flags.Parse(args); err != nil || o.playwright == "" || o.vitest == "" || o.out == "" || flags.NArg() != 0 {
		_, _ = fmt.Fprintln(stderr, "usage: testinventory [-repo <dir>] [-race] -playwright <list.xml> -vitest <list.json> -out <file>")
		return 2
	}
	if err := write(o); err != nil {
		_, _ = fmt.Fprintln(stderr, "testinventory:", err)
		return 1
	}
	return 0
}

func write(o options) error {
	inv, err := list(o)
	if err != nil {
		return err
	}
	var data bytes.Buffer
	encoder := json.NewEncoder(&data)
	encoder.SetEscapeHTML(false) // test names hold "<" and "&"
	encoder.SetIndent("", " ")
	if err := encoder.Encode(inv); err != nil {
		return err
	}
	return os.WriteFile(o.out, data.Bytes(), 0o644) //nolint:gosec // G306: a list of test names
}

// list is the checkout's inventory. A kind with no test at all is a listing
// that went wrong, never a checkout without tests.
func list(o options) (inventory, error) {
	inv := inventory{}
	repo, err := filepath.Abs(o.repo)
	if err != nil {
		return inv, err
	}
	if inv.Module, inv.Go, err = goTests(repo, o.race); err != nil {
		return inv, err
	}
	if inv.Scenarios, err = scenarios(repo); err != nil {
		return inv, err
	}
	if inv.Playwright, err = playwrightTests(o.playwright); err != nil {
		return inv, err
	}
	if inv.Vitest, err = vitestTests(o.vitest, filepath.Join(repo, "web")); err != nil {
		return inv, err
	}
	return inv, inv.complete()
}

// complete: every kind has a test.
func (inv inventory) complete() error {
	for kind, n := range map[string]int{
		"Go": len(inv.Go), "SQLite scenario": len(inv.Scenarios["sqlite"]), "Postgres scenario": len(inv.Scenarios["postgres"]),
		"Playwright": len(inv.Playwright), "Vitest": len(inv.Vitest),
	} {
		if n == 0 {
			return fmt.Errorf("no %s test found", kind)
		}
	}
	return nil
}

// goPackage is what `go list -json` says of one package.
type goPackage struct {
	ImportPath, Dir           string
	TestGoFiles, XTestGoFiles []string
	Module                    struct{ Path string }
}

// goTests lists the top-level tests of every package of the checkout, but the
// scenarios' wrapper.
func goTests(repo string, race bool) (module string, tests map[string]map[string]int, err error) {
	args := []string{"list", "-json=ImportPath,Dir,TestGoFiles,XTestGoFiles,Module"}
	if race {
		args = append(args, "-race")
	}
	cmd := exec.Command("go", append(args, "./...")...) //nolint:gosec // G204: every argument is a constant of this file
	cmd.Dir = repo
	cmd.Env = append(os.Environ(), "GOOS=linux", "CGO_ENABLED=1")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", nil, fmt.Errorf("go list: %w: %s", err, stderr.String())
	}
	tests = map[string]map[string]int{}
	for dec := json.NewDecoder(bytes.NewReader(out)); dec.More(); {
		var p goPackage
		if err := dec.Decode(&p); err != nil {
			return "", nil, fmt.Errorf("go list: %w", err)
		}
		module = p.Module.Path
		names, err := testsOf(p)
		if err != nil {
			return "", nil, err
		}
		if len(names) > 0 {
			tests[p.ImportPath] = names
		}
	}
	return module, tests, nil
}

// testsOf is what `go test` runs of a package: its Test and Fuzz functions and
// the examples that state their output.
func testsOf(p goPackage) (map[string]int, error) {
	files, err := testFiles(p)
	if err != nil {
		return nil, err
	}
	names := map[string]int{}
	for _, file := range files {
		addDeclared(names, file)
	}
	for _, example := range doc.Examples(files...) {
		if example.Output != "" || example.EmptyOutput {
			names["Example"+example.Name]++
		}
	}
	if p.ImportPath == p.Module.Path+"/"+featuresDir {
		delete(names, featuresWrapper)
	}
	return names, nil
}

// addDeclared counts the tests a file declares.
func addDeclared(names map[string]int, file *ast.File) {
	for _, decl := range file.Decls {
		if f, ok := decl.(*ast.FuncDecl); ok && isTest(f) {
			names[f.Name.Name]++
		}
	}
}

func testFiles(p goPackage) ([]*ast.File, error) {
	var files []*ast.File
	set := token.NewFileSet()
	for _, name := range append(append([]string{}, p.TestGoFiles...), p.XTestGoFiles...) {
		file, err := parser.ParseFile(set, filepath.Join(p.Dir, name), nil, parser.ParseComments)
		if err != nil {
			return nil, err
		}
		files = append(files, file)
	}
	return files, nil
}

// isTest reports whether a function is a test or a fuzz target, as `go test`
// decides it: the name and the one parameter. TestMain takes a *testing.M.
func isTest(f *ast.FuncDecl) bool {
	switch parameterType(f) {
	case "T":
		return namedAs(f.Name.Name, "Test")
	case "F":
		return namedAs(f.Name.Name, "Fuzz")
	}
	return false
}

// parameterType is the X of a function whose one parameter is a *<package>.X,
// "" for any other.
func parameterType(f *ast.FuncDecl) string {
	params := f.Type.Params.List
	if f.Recv != nil || len(params) != 1 || len(params[0].Names) > 1 {
		return ""
	}
	star, ok := params[0].Type.(*ast.StarExpr)
	if !ok {
		return ""
	}
	selector, ok := star.X.(*ast.SelectorExpr)
	if !ok {
		return ""
	}
	return selector.Sel.Name
}

// namedAs: the prefix, then nothing or a rune that is not a lower case letter.
func namedAs(name, prefix string) bool {
	rest, ok := strings.CutPrefix(name, prefix)
	if !ok {
		return false
	}
	r, _ := utf8.DecodeRuneInString(rest)
	return rest == "" || !unicode.IsLower(r)
}

// scenarios lists every feature file's scenarios on each leg, as godog, which
// reads every .feature file below features/, runs them.
func scenarios(repo string) (map[string]map[string]feature, error) {
	legs := map[string]map[string]feature{"sqlite": {}, "postgres": {}}
	err := fs.WalkDir(os.DirFS(repo), featuresDir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".feature") {
			return err
		}
		return addFeature(legs, repo, path)
	})
	return legs, err
}

func addFeature(legs map[string]map[string]feature, repo, path string) error {
	f, err := os.Open(filepath.Join(repo, path)) //nolint:gosec // G304: a feature file of the checkout being listed
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }() // read only
	n := 0
	id := func() string { n++; return strconv.Itoa(n) }
	document, err := gherkin.ParseGherkinDocument(f, id)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	for _, p := range gherkin.Pickles(*document, path, id) {
		postgresOnly := false
		for _, tag := range p.Tags {
			postgresOnly = postgresOnly || tag.Name == postgresTag
		}
		name := rowSuffix.ReplaceAllString(p.Name, "")
		addScenario(legs["postgres"], path, document.Feature.Name, name)
		if !postgresOnly {
			addScenario(legs["sqlite"], path, document.Feature.Name, name)
		}
	}
	return nil
}

func addScenario(files map[string]feature, path, title, name string) {
	if _, ok := files[path]; !ok {
		files[path] = feature{Feature: title, Tests: map[string]int{}}
	}
	files[path].Tests[name]++
}

// playwrightList is the JUnit report of a listing: a suite to each project's
// spec file, the project as its hostname.
type playwrightList struct {
	Suites []struct {
		File    string `xml:"name,attr"`
		Project string `xml:"hostname,attr"`
		Cases   []struct {
			Name string `xml:"name,attr"`
		} `xml:"testcase"`
	} `xml:"testsuite"`
}

// xmlLegal replaces the two characters XML forbids that Playwright writes into
// a title, as ci/shardmerge does when it reads a report.
var xmlLegal = strings.NewReplacer("￾", "�", "￿", "�")

func readList(path string) (playwrightList, error) {
	var report playwrightList
	data, err := os.ReadFile(path) //nolint:gosec // G304: the listing is the tool's own command-line argument
	if err != nil {
		return report, err
	}
	if err := xml.Unmarshal([]byte(xmlLegal.Replace(string(data))), &report); err != nil {
		return report, fmt.Errorf("%s: %w", path, err)
	}
	return report, nil
}

func playwrightTests(path string) (map[string]map[string]map[string]int, error) {
	report, err := readList(path)
	if err != nil {
		return nil, err
	}
	projects := map[string]map[string]map[string]int{}
	for _, s := range report.Suites {
		if s.Project == "" || s.File == "" {
			return nil, fmt.Errorf("%s: a suite without a project or a file", path)
		}
		files := projects[s.Project]
		if files == nil {
			files = map[string]map[string]int{}
			projects[s.Project] = files
		}
		for _, c := range s.Cases {
			count(files, s.File, c.Name)
		}
	}
	return projects, nil
}

// count counts one test of a file.
func count(files map[string]map[string]int, file, name string) {
	if files[file] == nil {
		files[file] = map[string]int{}
	}
	files[file][name]++
}

// vitestTests reads `vitest list`, whose files are absolute paths below web.
func vitestTests(path, web string) (map[string]map[string]int, error) {
	data, err := os.ReadFile(path) //nolint:gosec // G304: the listing is the tool's own command-line argument
	if err != nil {
		return nil, err
	}
	var listed []struct{ Name, File string }
	if err := json.Unmarshal(data, &listed); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	files := map[string]map[string]int{}
	for _, t := range listed {
		file, err := filepath.Rel(web, t.File)
		if err != nil || !filepath.IsLocal(file) {
			return nil, errors.New(path + ": " + t.File + " is not below " + web)
		}
		count(files, filepath.ToSlash(file), t.Name)
	}
	return files, nil
}
