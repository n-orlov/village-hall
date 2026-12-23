// neutral.go: what the run of the parents alone changes in their test files.
//
// A check may join a condition of the test's own with what a subtest leaves
// behind it (`n != 1 || got != want`, n set by a subtest that passes). The run
// that was, and one in which the subtest still fails, never ask the second
// condition. So in the run alone the side that a subtest writes is given the
// value of a check that passed, and the other side decides.
package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/tools/go/packages"
)

// overlayFile is what `go test -overlay` reads.
type overlayFile struct {
	Replace map[string]string
}

// writeAloneOverlay writes to out the overlay base with the test files of the
// packages as the run alone has them.
func writeAloneOverlay(repo, base, out string, paths []string) error {
	data, err := os.ReadFile(base) //nolint:gosec // G304: the overlay named on the command line
	if err != nil {
		return err
	}
	var overlay overlayFile
	if err := json.Unmarshal(data, &overlay); err != nil {
		return fmt.Errorf("%s: %w", base, err)
	}
	fset := token.NewFileSet()
	loaded, err := load(&packages.Config{Mode: packages.LoadSyntax, Dir: repo, Fset: fset, Tests: true}, paths)
	if err != nil {
		return err
	}
	// A package built with its tests holds the files of the one without.
	slices.SortStableFunc(loaded, func(a, b *packages.Package) int { return cmp.Compare(len(b.Syntax), len(a.Syntax)) })
	dir, err := filepath.Abs(filepath.Dir(out))
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	seen := map[string]bool{}
	for _, p := range loaded {
		n := neutraliser{fset: fset, info: p.TypesInfo, written: map[types.Object]bool{}}
		n.find(p.Syntax)
		for _, file := range p.Syntax {
			name := fset.Position(file.FileStart).Filename
			if !strings.HasSuffix(name, "_test.go") || seen[name] {
				continue
			}
			seen[name] = true
			src, err := os.ReadFile(name) //nolint:gosec // G304: a test file of the checkout
			if err != nil {
				return err
			}
			changed := n.rewrite(file, src)
			if changed == nil {
				continue
			}
			to := fmt.Sprintf("alone%d_test.go", len(seen))
			if err := root.WriteFile(to, changed, 0o600); err != nil {
				return err
			}
			overlay.Replace[name] = filepath.Join(dir, to)
		}
	}
	data, err = json.Marshal(overlay)
	if err != nil {
		return err
	}
	return root.WriteFile(filepath.Base(out), data, 0o600)
}

// neutraliser finds the variables of a package that a subtest or another function
// literal may leave otherwise when it fails, and what is set from them.
type neutraliser struct {
	fset    *token.FileSet
	info    *types.Info
	written map[types.Object]bool
	moved   bool
	inserts []insert
}

// insert is text to put into a file. None of it ends a line.
type insert struct {
	at   int
	text string
}

// object is the variable at the root of an expression (x, x.f, x[i], *x).
func (n *neutraliser) object(e ast.Expr) *types.Var {
	for {
		switch x := e.(type) {
		case *ast.Ident:
			v, _ := n.info.ObjectOf(x).(*types.Var)
			return v
		case *ast.SelectorExpr:
			e = x.X
		case *ast.IndexExpr:
			e = x.X
		case *ast.StarExpr:
			e = x.X
		case *ast.ParenExpr:
			e = x.X
		case *ast.UnaryExpr:
			e = x.X
		default:
			return nil
		}
	}
}

func (n *neutraliser) note(v *types.Var) {
	if v != nil && !n.written[v] {
		n.written[v], n.moved = true, true
	}
}

// mentions: the expression holds a variable that a subtest may write.
func (n *neutraliser) mentions(e ast.Expr) bool {
	found := false
	ast.Inspect(e, func(node ast.Node) bool {
		if id, ok := node.(*ast.Ident); ok && n.written[n.info.ObjectOf(id)] {
			found = true
		}
		return !found
	})
	return found
}

// find notes the writes of function literals to variables from outside them, and
// follows them through assignments and into the parameters of functions.
func (n *neutraliser) find(files []*ast.File) {
	params := map[types.Object][]*types.Var{}
	declared := map[types.Object]*ast.FuncDecl{}
	var subtests []ast.Expr
	for _, file := range files {
		ast.Inspect(file, func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.FuncLit:
				n.captured(node)
			case *ast.CallExpr:
				if sel, ok := node.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Run" && len(node.Args) == 2 {
					subtests = append(subtests, node.Args[1])
				}
			case *ast.FuncDecl:
				declared[n.info.ObjectOf(node.Name)] = node
				if f, ok := n.info.ObjectOf(node.Name).(*types.Func); ok {
					for i := range f.Signature().Params().Len() {
						params[f] = append(params[f], f.Signature().Params().At(i))
					}
				}
			}
			return true
		})
	}
	// A declared function run as a subtest, and what a subtest's maker is given
	// the address of.
	for _, sub := range subtests {
		if id, ok := sub.(*ast.Ident); ok && declared[n.info.ObjectOf(id)] != nil {
			n.captured(declared[n.info.ObjectOf(id)])
		}
		ast.Inspect(sub, func(node ast.Node) bool {
			if address, ok := node.(*ast.UnaryExpr); ok && address.Op == token.AND {
				n.note(n.object(address.X))
			}
			return true
		})
	}
	for n.moved = true; n.moved; {
		n.moved = false
		for _, file := range files {
			ast.Inspect(file, func(node ast.Node) bool {
				n.follow(node, params)
				return true
			})
		}
	}
}

// captured notes what the function writes of the variables from outside it,
// where a failure of its own can leave the write undone or bring it about: after
// the first place where it may fail, or in a branching that holds one. What it
// wrote before is the same whether it failed or not.
func (n *neutraliser) captured(lit ast.Node) {
	failure := n.failures(lit)
	outside := func(e ast.Expr) {
		if v := n.object(e); v != nil && (v.Pos() < lit.Pos() || v.Pos() > lit.End()) && failure.reaches(e.Pos()) {
			n.note(v)
		}
	}
	ast.Inspect(lit, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.AssignStmt:
			for _, to := range node.Lhs {
				outside(to)
			}
		case *ast.IncDecStmt:
			outside(node.X)
		case *ast.UnaryExpr:
			if node.Op == token.AND {
				outside(node.X)
			}
		case *ast.CallExpr:
			// A method with a pointer receiver writes to what it is called on, and
			// any function may to a map, a slice or a pointer it is given.
			if sel, ok := node.Fun.(*ast.SelectorExpr); ok && n.byPointer(sel) {
				outside(sel.X)
			}
			for _, arg := range node.Args {
				if n.refers(arg) {
					outside(arg)
				}
			}
		}
		return true
	})
}

// failures is where a function may fail: the first such place, and the
// branchings that hold one.
type failures struct {
	first      token.Pos
	branchings []ast.Node
}

func (f failures) reaches(at token.Pos) bool {
	return f.first.IsValid() && at > f.first || slices.ContainsFunc(f.branchings, func(b ast.Node) bool {
		return b.Pos() <= at && at < b.End()
	})
}

func (n *neutraliser) failures(fn ast.Node) failures {
	var f failures
	ast.Inspect(fn, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.CallExpr:
			if n.mayFail(node) && (!f.first.IsValid() || node.Pos() < f.first) {
				f.first = node.Pos()
			}
		case *ast.IfStmt, *ast.SwitchStmt:
			ast.Inspect(node, func(inner ast.Node) bool {
				if call, ok := inner.(*ast.CallExpr); ok && n.mayFail(call) {
					f.branchings = append(f.branchings, node)
					return false
				}
				return true
			})
		}
		return true
	})
	return f
}

// mayFail: the call fails a test, or is handed what it can fail one with.
func (n *neutraliser) mayFail(call *ast.CallExpr) bool {
	if sel, ok := call.Fun.(*ast.SelectorExpr); ok && n.testing(sel.X) {
		switch sel.Sel.Name {
		case "Error", "Errorf", "Fatal", "Fatalf", "Fail", "FailNow", "Skip", "Skipf", "SkipNow":
			return true
		}
	}
	return slices.ContainsFunc(call.Args, n.testing)
}

// testing: the value is package testing's, a *testing.T or a testing.TB.
func (n *neutraliser) testing(e ast.Expr) bool {
	t := n.info.TypeOf(e)
	return t != nil && strings.HasPrefix(strings.TrimPrefix(t.String(), "*"), "testing.")
}

// refers: the value shares what it holds with who it is given to. A *testing.T
// is no check's variable.
func (n *neutraliser) refers(e ast.Expr) bool {
	t := n.info.TypeOf(e)
	if t == nil || n.testing(e) {
		return false
	}
	switch t.Underlying().(type) {
	case *types.Pointer, *types.Map, *types.Slice:
		return true
	}
	return false
}

func (n *neutraliser) byPointer(sel *ast.SelectorExpr) bool {
	s := n.info.Selections[sel]
	if s == nil || s.Kind() != types.MethodVal {
		return false
	}
	recv := s.Obj().(*types.Func).Signature().Recv()
	_, pointer := recv.Type().(*types.Pointer)
	return pointer
}

func (n *neutraliser) follow(node ast.Node, params map[types.Object][]*types.Var) {
	switch node := node.(type) {
	case *ast.AssignStmt:
		if slices.ContainsFunc(node.Rhs, n.mentions) {
			for _, to := range node.Lhs {
				n.note(n.object(to))
			}
		}
	case *ast.CallExpr:
		id, ok := node.Fun.(*ast.Ident)
		if !ok {
			return
		}
		to := params[n.info.ObjectOf(id)]
		for i, arg := range node.Args {
			if i < len(to) && n.mentions(arg) {
				n.note(to[i])
			}
		}
	}
}

// atom is a side of a condition, and whether an odd number of "!" is above it.
type atom struct {
	e       ast.Expr
	negated bool
}

func atoms(e ast.Expr, negated bool) []atom {
	switch x := e.(type) {
	case *ast.ParenExpr:
		return atoms(x.X, negated)
	case *ast.UnaryExpr:
		if x.Op == token.NOT {
			return atoms(x.X, !negated)
		}
	case *ast.BinaryExpr:
		if x.Op == token.LAND || x.Op == token.LOR {
			return append(atoms(x.X, negated), atoms(x.Y, negated)...)
		}
	}
	return []atom{{e, negated}}
}

// mixed gives the sides of the conditions that a subtest may write their value
// in a check that passed, when other sides are the test's own. fails says whether
// the check fails when the condition holds.
func (n *neutraliser) mixed(conditions []ast.Expr, fails bool) {
	var all []atom
	for _, c := range conditions {
		all = append(all, atoms(c, false)...)
	}
	written := func(a atom) bool { return n.mentions(a.e) }
	if len(all) < 2 || !slices.ContainsFunc(all, written) || !slices.ContainsFunc(all, func(a atom) bool { return !written(a) }) {
		return
	}
	for _, a := range all {
		if !written(a) {
			continue
		}
		open := "(false && ("
		if a.negated == fails {
			open = "(true || ("
		}
		n.inserts = append(n.inserts, insert{n.fset.Position(a.e.Pos()).Offset, open}, insert{n.fset.Position(a.e.End()).Offset, "))"})
	}
}

// failing: the statements call a method by which a test fails.
func failing(statements ...ast.Stmt) bool {
	found := false
	for _, s := range statements {
		ast.Inspect(s, func(node ast.Node) bool {
			if call, ok := node.(*ast.CallExpr); ok {
				if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
					switch sel.Sel.Name {
					case "Error", "Errorf", "Fatal", "Fatalf", "Fail", "FailNow":
						found = true
					}
				}
			}
			return !found
		})
	}
	return found
}

// leaves: the block ends the way through it.
func leaves(statements []ast.Stmt) bool {
	switch last(statements).(type) {
	case *ast.ReturnStmt, *ast.BranchStmt:
		return true
	}
	return false
}

// failsWhenTrue: what fails is in the branch, not after or beside it.
func failsWhenTrue(s *ast.IfStmt) bool {
	switch {
	case failing(s.Body):
		return true
	case s.Else != nil && failing(s.Else):
		return false
	}
	return !leaves(s.Body.List)
}

// rewrite is the file with its mixed conditions changed, nil when it has none.
// Each line stays where it was.
func (n *neutraliser) rewrite(file *ast.File, src []byte) []byte {
	n.inserts = nil
	ast.Inspect(file, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.IfStmt:
			n.mixed([]ast.Expr{node.Cond}, failsWhenTrue(node))
		case *ast.SwitchStmt:
			if node.Tag != nil {
				return true
			}
			for _, clause := range node.Body.List {
				c := clause.(*ast.CaseClause)
				n.mixed(c.List, failing(c.Body...) || !leaves(c.Body))
			}
		case *ast.AssignStmt:
			for _, from := range node.Rhs {
				if t, ok := n.info.TypeOf(from).(*types.Basic); ok && t.Info()&types.IsBoolean != 0 {
					n.mixed([]ast.Expr{from}, true)
				}
			}
		}
		return true
	})
	if n.inserts == nil {
		return nil
	}
	slices.SortStableFunc(n.inserts, func(a, b insert) int { return cmp.Compare(a.at, b.at) })
	var out []byte
	done := 0
	for _, i := range n.inserts {
		out = append(append(out, src[done:i.at]...), i.text...)
		done = i.at
	}
	return append(out, src[done:]...)
}
