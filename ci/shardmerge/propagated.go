package main

import (
	"fmt"
	"go/token"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/tools/go/packages"
	"golang.org/x/tools/go/ssa"
	"golang.org/x/tools/go/ssa/ssautil"
)

// What a test says of itself on the lines after its "--- FAIL:" when it failed
// by a call of its own as well as through a subtest (ci/go-test-names.sh). The
// first line stands alone: a data race is no call of the test's code.
const (
	failedByItselfToo = "failed by itself too, not only through a subtest"
	sayOwn            = "failing call: "
	saySubtest        = "failing call of a subtest: "
	sayTold           = "told of a failure: "
)

// call is one level of a stack: the function, and the line of it that called
// the next.
type call struct {
	fn, file string
	line     int
}

// callStack is how a test came to call a method of its *testing.T.
type callStack struct {
	calls  []call // outermost first
	method string
}

// ownFailures is what a test says of the calls it failed by.
type ownFailures struct {
	certain             bool // it failed whatever its subtests did
	own, subtests, told []callStack
}

// ownFailuresOf reads them from the failed test's output.
func ownFailuresOf(c junitCase) ownFailures {
	var o ownFailures
	if c.Failure == nil {
		return o
	}
	lines := strings.Split(c.Failure.Text, "\n")
	at := slices.IndexFunc(lines, func(line string) bool {
		return strings.HasPrefix(strings.TrimSpace(line), "--- FAIL: "+c.Name+" (")
	})
	for _, line := range lines[at+1:] {
		if !o.read(strings.TrimSpace(line)) {
			break
		}
	}
	return o
}

func (o *ownFailures) read(line string) bool {
	if line == failedByItselfToo {
		o.certain = true
		return true
	}
	for say, list := range map[string]*[]callStack{sayOwn: &o.own, saySubtest: &o.subtests, sayTold: &o.told} {
		if stack, ok := strings.CutPrefix(line, say); ok {
			*list = append(*list, readStack(stack))
			return true
		}
	}
	return false
}

func readStack(s string) callStack {
	parts := strings.Split(s, " > ")
	stack := callStack{method: parts[len(parts)-1]}
	for _, part := range parts[:len(parts)-1] {
		fn, at, _ := strings.Cut(part, " ")
		colon := max(strings.LastIndex(at, ":"), 0)
		line, _ := strconv.Atoi(strings.TrimPrefix(at[colon:], ":"))
		stack.calls = append(stack.calls, call{fn: fn, file: at[:colon], line: line})
	}
	return stack
}

// byItself: the test failed by a call that it would have made had no subtest of
// it failed. One that it made because a subtest failed is the subtest's failure
// passed on, as Go itself passes it on.
//
// The source settles most calls. It cannot settle one that a failed subtest and a
// condition of the test's own lead to (`!ok || got != want`, got != want not
// even asked in the run that was). alone gives the failing calls the test made
// when run again with its subtests' failures kept from it: such a call that the
// run in which they passed can reach by the source is the test's own. One that
// it cannot reach was made because of what a failing subtest did besides.
func (o ownFailures) byItself(repo, pkg string, alone func() ([]callStack, error)) (bool, error) {
	if o.certain || len(o.own) == 0 {
		return o.certain, nil
	}
	code, err := loadCode(repo, o.packages(pkg))
	if err != nil {
		return false, err
	}
	if slices.ContainsFunc(o.own, func(own callStack) bool { return !code.passedOn(own, o) }) {
		return true, nil
	}
	again, err := alone()
	if err != nil || len(again) == 0 {
		return false, err
	}
	// A call that only the second run made may be in a package of its own.
	all := o
	all.own = slices.Concat(o.own, again)
	if code, err = loadCode(repo, all.packages(pkg)); err != nil {
		return false, err
	}
	return slices.ContainsFunc(again, func(own callStack) bool { return code.reached(own, o) }), nil
}

// packages are those whose code is on a stack, the test's own first.
func (o ownFailures) packages(pkg string) []string {
	paths := []string{pkg}
	for _, stack := range slices.Concat(o.own, o.subtests, o.told) {
		for _, c := range stack.calls {
			// "example.com/m/pkg.TestX.func1", and "example.com/m/pkg_test.TestX"
			// of a test outside its package.
			slash := strings.LastIndex(c.fn, "/") + 1
			name, _, _ := strings.Cut(c.fn[slash:], ".")
			path := c.fn[:slash] + strings.ReplaceAll(name, "%2e", ".")
			if path != pkg+"_test" && !slices.Contains(paths, path) {
				paths = append(paths, path)
			}
		}
	}
	return paths
}

// code is the source of the packages on a test's stacks: the calls of each line.
type code struct {
	fset  *token.FileSet
	calls map[string][]ssa.CallInstruction // by "<file>:<line>", the file without its directory
}

func loadCode(repo string, paths []string) (*code, error) {
	paths, err := withModule(repo, paths)
	if err != nil {
		return nil, err
	}
	fset := token.NewFileSet()
	loaded, err := load(&packages.Config{Mode: packages.LoadSyntax, Dir: repo, Fset: fset, Tests: true}, paths)
	if err != nil {
		return nil, err
	}
	if loaded, err = usable(withTests(loaded, paths[0]), paths[0]); err != nil {
		return nil, err
	}
	program, _ := ssautil.Packages(loaded, 0)
	program.Build()
	c := &code{fset: fset, calls: map[string][]ssa.CallInstruction{}}
	for fn := range ssautil.AllFunctions(program) {
		if fn.Synthetic == "" || fn.Syntax() != nil {
			c.add(fn)
		}
	}
	return c, nil
}

func load(config *packages.Config, paths []string) ([]*packages.Package, error) {
	loaded, err := packages.Load(config, paths...)
	if err != nil {
		return nil, fmt.Errorf("the source of %s: %w", paths[0], err)
	}
	return loaded, nil
}

// withModule adds the packages of the checkout that the first one is built from:
// what a helper of theirs does is read, not guessed.
func withModule(repo string, paths []string) ([]string, error) {
	loaded, err := load(&packages.Config{
		Mode: packages.NeedName | packages.NeedImports | packages.NeedDeps | packages.NeedModule, Dir: repo, Tests: true,
	}, paths[:1])
	if err != nil {
		return nil, err
	}
	paths = slices.Clone(paths)
	for p := range packages.Postorder(loaded) {
		if p.Module != nil && p.Module.Main && !ofTests(p) && !slices.Contains(paths, p.ID) {
			paths = append(paths, p.ID)
		}
	}
	return paths, nil
}

// usable leaves out a package that did not load: one on a stack may be one that
// only the toolchain can build. Without the test's own there is no judging.
func usable(loaded []*packages.Package, pkg string) ([]*packages.Package, error) {
	for _, p := range loaded {
		if len(p.Errors) > 0 && (p.PkgPath == pkg || p.PkgPath == pkg+"_test") {
			return nil, fmt.Errorf("the source of %s: %w", p.PkgPath, p.Errors[0])
		}
	}
	return slices.DeleteFunc(loaded, func(p *packages.Package) bool { return len(p.Errors) > 0 }), nil
}

// ofTests: the package is one that `go test` makes: a variant built with test
// files, an external test's or a test binary's.
func ofTests(p *packages.Package) bool {
	return p.ID != p.PkgPath || strings.HasSuffix(p.PkgPath, ".test")
}

// withTests leaves one package to a file: the test's own package as it is built
// with its tests, any other as it is without.
func withTests(loaded []*packages.Package, pkg string) []*packages.Package {
	forTest := func(p *packages.Package) bool { return strings.HasSuffix(p.ID, " ["+pkg+".test]") }
	return slices.DeleteFunc(loaded, func(p *packages.Package) bool {
		if p.PkgPath == pkg && !forTest(p) {
			return slices.ContainsFunc(loaded, func(q *packages.Package) bool { return q.PkgPath == pkg && forTest(q) })
		}
		return ofTests(p) && !forTest(p)
	})
}

func (c *code) add(fn *ssa.Function) {
	for _, b := range fn.Blocks {
		for _, instr := range b.Instrs {
			if made, ok := instr.(ssa.CallInstruction); ok && made.Common().Pos().IsValid() {
				at := c.fset.Position(made.Common().Pos())
				key := lineKey(at.Filename, at.Line)
				c.calls[key] = append(c.calls[key], made)
			}
		}
	}
}

func lineKey(file string, line int) string { return filepath.Base(file) + ":" + strconv.Itoa(line) }

// at gives the calls on a line of a file, which the run may have had under
// another checkout: those in the file whose path ends most like it.
func (c *code) at(file string, line int) []ssa.CallInstruction {
	var out []ssa.CallInstruction
	best := 0
	for _, made := range c.calls[lineKey(file, line)] {
		switch n := alike(c.fset.Position(made.Common().Pos()).Filename, file); {
		case n > best:
			best, out = n, []ssa.CallInstruction{made}
		case n == best:
			out = append(out, made)
		}
	}
	return out
}

// alike is how many of the last elements of two paths are the same.
func alike(a, b string) int {
	x, y := strings.Split(filepath.ToSlash(a), "/"), strings.Split(b, "/")
	n := 0
	for n < min(len(x), len(y)) && x[len(x)-1-n] == y[len(y)-1-n] {
		n++
	}
	return n
}

// find gives the calls in the source that each level of a stack can be: one,
// but for a line with two calls of a name.
func (c *code) find(s callStack) [][]ssa.CallInstruction {
	found := make([][]ssa.CallInstruction, len(s.calls))
	for i, at := range s.calls {
		next := s.method
		if i+1 < len(s.calls) {
			next = lastName(s.calls[i+1].fn)
		}
		calls := c.at(at.file, at.line)
		calls = narrow(calls, func(made ssa.CallInstruction) bool { return depth(made.Parent()) == literalDepth(at.fn) })
		found[i] = narrow(calls, func(made ssa.CallInstruction) bool { return calledName(made) == next })
	}
	return found
}

// narrow keeps the calls that match, all of them when none does: a function
// value goes by another name than the function, and an inlined literal's level
// is counted from where it was inlined.
func narrow(calls []ssa.CallInstruction, match func(ssa.CallInstruction) bool) []ssa.CallInstruction {
	var out []ssa.CallInstruction
	for _, c := range calls {
		if match(c) {
			out = append(out, c)
		}
	}
	if out == nil {
		return calls
	}
	return out
}

var literalLevel = regexp.MustCompile(`\.(func)?\d+(-range\d+)?(?:\.|$)`)

// literalDepth is how many function literals deep a function is by the name the
// runtime gives it ("pkg.TestX.func1.2" is two), and depth is the same by the
// source.
func literalDepth(name string) int {
	n := 0
	for _, part := range strings.Split(name[strings.LastIndex(name, "/")+1:], ".") {
		if literalLevel.MatchString("." + part) {
			n++
		}
	}
	return n
}

func depth(fn *ssa.Function) int {
	n := 0
	for ; fn.Parent() != nil; fn = fn.Parent() {
		n++
	}
	return n
}

// lastName is the name of a function without its package, receiver and type
// arguments.
func lastName(fn string) string {
	fn, _, _ = strings.Cut(fn, "[")
	return fn[strings.LastIndex(fn, ".")+1:]
}

func calledName(made ssa.CallInstruction) string {
	common := made.Common()
	if common.IsInvoke() {
		return common.Method.Name()
	}
	if callee := common.StaticCallee(); callee != nil {
		return lastName(callee.Name())
	}
	return ""
}

// passedOn: the test made the failing call because a subtest had failed.
func (c *code) passedOn(own callStack, o ownFailures) bool {
	calls := c.find(own)
	f := c.without(calls, o)
	return every(calls, f.becauseOfFailure)
}

// reached: the run in which the subtests passed can come to the failing call,
// by branches whose way in it is known.
func (c *code) reached(own callStack, o ownFailures) bool {
	calls := c.find(own)
	f := c.without(calls, o)
	return !slices.ContainsFunc(calls, func(made []ssa.CallInstruction) bool {
		return len(made) > 0 && every([][]ssa.CallInstruction{made}, func(m ssa.CallInstruction) bool { return !f.ownWay(m) })
	})
}

// every: at some level of the stack each call that it can be is one that is.
func every(calls [][]ssa.CallInstruction, is func(ssa.CallInstruction) bool) bool {
	return slices.ContainsFunc(calls, func(made []ssa.CallInstruction) bool {
		return len(made) > 0 && !slices.ContainsFunc(made, func(m ssa.CallInstruction) bool { return !is(m) })
	})
}

// without is the flow of a failing call's run beside the run without the
// failures of the subtests.
func (c *code) without(calls [][]ssa.CallInstruction, o ownFailures) *flow {
	f := newFlow()
	for _, stack := range o.told {
		f.tell(c.find(stack), stack.method == "Failed")
	}
	f.enter(calls)
	for _, stack := range o.subtests {
		f.failing(c.find(stack), calls, stack.method)
	}
	f.solve()
	return f
}
