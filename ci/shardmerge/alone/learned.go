package alone

// learned.go: the failing calls that the source does not show. A test fails by
// t.Error and its like, but a call may reach them by any name: a method value, a
// field, what a function gave back, an interface of its own. The run of the parents
// alone notes a failure at a place that nothing here knows of, with the calls that
// led to it (ci/go-test-names.sh), and ci/go-test-alone.sh has the test files
// changed again with those calls known, and the run made again.

import (
	"go/ast"
	"go/token"
	"go/types"
	"os"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/tools/go/packages"
)

// madeCall is a statement that is a call.
type madeCall struct {
	stmt  ast.Stmt
	call  *ast.CallExpr
	stack []ast.Node
	in    *packages.Package
}

// learn takes the statements that led to failures for ones that fail a test: the
// innermost of each failure, and the one that called its function when that makes
// it whenever it runs. The check that decides on it is found as on any other.
func (n *neutraliser) learn(failures [][]string, loaded []*packages.Package, each func(func(ast.Node, []ast.Node)), settle func()) {
	if len(failures) == 0 {
		return
	}
	calls := n.madeCalls(loaded, each)
	named := map[string]bool{}
	each(func(node ast.Node, _ []ast.Node) {
		if call, ok := node.(*ast.CallExpr); ok {
			named[n.lineOf(call)] = true
		}
	})
	for _, lines := range failures {
		n.noteNear(lines, named)
		n.learnFailure(lines, named, calls, settle)
	}
}

// madeCalls are the statements that are calls, by the line of the call.
func (n *neutraliser) madeCalls(loaded []*packages.Package, each func(func(ast.Node, []ast.Node))) map[string][]madeCall {
	calls := map[string][]madeCall{}
	each(func(node ast.Node, stack []ast.Node) {
		if stmt, ok := node.(ast.Stmt); ok && callOf(stmt) != nil {
			in := loaded[slices.IndexFunc(loaded, func(p *packages.Package) bool { return p.Types == n.pkg })]
			line := n.lineOf(callOf(stmt))
			calls[line] = append(calls[line], madeCall{stmt, callOf(stmt), stack, in})
		}
	})
	return calls
}

// noteNear keeps the lines of a failure, and those of them that name no call.
func (n *neutraliser) noteNear(lines []string, named map[string]bool) {
	for _, line := range lines {
		n.near[line] = true
		if file, number, _ := strings.Cut(line, ":"); !named[line] {
			at, _ := strconv.Atoi(number)
			n.blind = append(n.blind, token.Position{Filename: file, Line: at})
		}
	}
}

// learnFailure learns the calls of one failure, the innermost first.
func (n *neutraliser) learnFailure(lines []string, named map[string]bool, calls map[string][]madeCall, settle func()) {
	var inner ast.Node // the function that the call is of, nil for package testing's
	for _, line := range lines {
		if inner == nil && !named[line] {
			continue // the compiler's own function, for a method value
		}
		if inner = n.learnCall(calls[line], inner, settle); inner == nil {
			return
		}
	}
}

// learnCall is the function around the call when it makes it whenever it runs.
func (n *neutraliser) learnCall(calls []madeCall, inner ast.Node, settle func()) ast.Node {
	var around ast.Node
	for _, c := range calls {
		n.in(c.in)
		if !n.mayBeOf(c.call, inner) {
			continue
		}
		if n.failing(c.stmt) == nil {
			n.learned[n.at(c.stmt)] = true
			settle()
			n.in(c.in)
		}
		if fn := innermostFunction(c.stack); fn != nil && n.fails(bodyOf(fn).List) != nil {
			around = fn
		}
	}
	return around
}

// innermostFunction is the last function of the nodes, nil when there is none.
func innermostFunction(stack []ast.Node) ast.Node {
	for _, node := range slices.Backward(stack) {
		if isFunction(node) {
			return node
		}
	}
	return nil
}

func bodyOf(fn ast.Node) *ast.BlockStmt {
	if decl, ok := fn.(*ast.FuncDecl); ok {
		return decl.Body
	}
	return fn.(*ast.FuncLit).Body
}

// mayBeOf: the call can be the one of the function inner, or for nil one that
// fails a test in package testing.
func (n *neutraliser) mayBeOf(call *ast.CallExpr, inner ast.Node) bool {
	if !n.isCall(call) {
		return false
	}
	id := calleeName(call)
	if id == nil {
		return true // a value: an element, what another call gave
	}
	name := n.called(call)
	if inner == nil {
		return n.mayFailTest(call, id, name)
	}
	f, declared := n.info.ObjectOf(id).(*types.Func)
	if !declared || n.goesBy(inner, name) {
		return true
	}
	decl, ok := inner.(*ast.FuncDecl)
	return ok && decl.Name.Name == f.Name() && n.ofOtherInterface(call, f)
}

// goesBy: the function has this name.
func (n *neutraliser) goesBy(fn ast.Node, name string) bool {
	return name != "" && n.names[n.at(fn)] == name
}

// mayFailTest is mayBeOf for a function of package testing.
func (n *neutraliser) mayFailTest(call *ast.CallExpr, id *ast.Ident, name string) bool {
	f, declared := n.info.ObjectOf(id).(*types.Func)
	if !declared {
		return n.params[name] == nil || n.several[name]
	}
	return failMethod(f.Name()) || n.ofOtherInterface(call, f)
}

// calleeName is the name that a call calls, without what it is selected from.
func calleeName(call *ast.CallExpr) *ast.Ident {
	callee := call.Fun
	if sel, ok := callee.(*ast.SelectorExpr); ok {
		callee = sel.Sel
	}
	id, _ := callee.(*ast.Ident)
	return id
}

// ofOtherInterface: f, which is called, is a method of an interface that is not of
// package testing.
func (n *neutraliser) ofOtherInterface(call *ast.CallExpr, f *types.Func) bool {
	recv := f.Signature().Recv()
	return recv != nil && types.IsInterface(recv.Type()) && !n.testing(call.Fun.(*ast.SelectorExpr).X)
}

// readFailures are the calls of each failure that a run noted. A line that names
// a check which was come to (AloneReached) is not one.
func readFailures(file string) ([][]string, error) {
	data, err := os.ReadFile(file) //nolint:gosec // G304: a file named on the command line
	if err != nil {
		return nil, err
	}
	var failures [][]string
	for line := range strings.Lines(string(data)) {
		if !strings.HasPrefix(line, "reached\t") {
			failures = append(failures, strings.Split(strings.TrimSuffix(line, "\n"), "\t"))
		}
	}
	return failures, nil
}
