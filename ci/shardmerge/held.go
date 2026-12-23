// held.go: the checks of the test files, and what decides on them. In the run of
// the parents alone a subtest's check holds (ci/go-test-names.sh AloneHeld), so
// that the subtest does what it does when it passes.
package main

import (
	"go/ast"
	"go/token"
	"go/types"
	"slices"
	"strings"
)

// assertion is a condition on which a test fails.
type assertion struct {
	id     int
	t      string // the *testing.T it fails, as the source writes it
	want   bool   // what the condition comes to when the check holds
	doubts keys   // what is in doubt when it does not
}

// at names a node alike in every build of its package.
func (n *neutraliser) at(node ast.Node) string { return n.fset.Position(node.Pos()).String() }

// failing is what the statement fails without a condition: the receiver of
// t.Error and its like, or what a function that always fails a test is given.
func (n *neutraliser) failing(s ast.Stmt) ast.Expr {
	e, ok := s.(*ast.ExprStmt)
	if !ok {
		return nil
	}
	call, ok := e.X.(*ast.CallExpr)
	if !ok {
		return nil
	}
	sel, method := call.Fun.(*ast.SelectorExpr)
	if method && n.testing(sel.X) && failMethod(sel.Sel.Name) {
		return sel.X
	}
	t, always := n.alwaysFails[n.called(call)]
	switch {
	case !always:
		return nil
	case method && n.testing(sel.X):
		return sel.X
	}
	if i := slices.IndexFunc(call.Args, n.testing); i >= 0 {
		return call.Args[i]
	}
	return t
}

func failMethod(name string) bool {
	switch name {
	case "Error", "Errorf", "Fatal", "Fatalf", "Fail", "FailNow":
		return true
	}
	return false
}

// firstFailing is the first statement of the list that fails a test without a
// condition of its own, -1 for none.
func (n *neutraliser) firstFailing(list []ast.Stmt) int {
	return slices.IndexFunc(list, func(s ast.Stmt) bool { return n.failing(s) != nil })
}

// fails is what a list of statements fails whenever it runs, nil for none.
func (n *neutraliser) fails(list []ast.Stmt) ast.Expr {
	at := n.firstFailing(list)
	if at < 0 || slices.ContainsFunc(list[:at], mayLeave) {
		return nil
	}
	return n.failing(list[at])
}

// mayLeave: the statement can end the way through the ones after it.
func mayLeave(s ast.Stmt) bool {
	found := false
	ast.Inspect(s, func(node ast.Node) bool {
		switch node.(type) {
		case *ast.FuncLit:
			return false
		case *ast.ReturnStmt, *ast.BranchStmt:
			found = true
		}
		return !found
	})
	return found
}

// guard is the last statement of the list that leaves it on a condition alone
// (`if ok { return }`), nil when another one after it may leave it too.
func (n *neutraliser) guard(list []ast.Stmt) *ast.IfStmt {
	for _, s := range slices.Backward(list) {
		if !mayLeave(s) {
			continue
		}
		if s, ok := s.(*ast.IfStmt); ok && s.Else == nil && n.firstFailing(s.Body.List) < 0 && !slices.ContainsFunc(s.Body.List[:len(s.Body.List)-1], mayLeave) {
			return s
		}
		return nil
	}
	return nil
}

// alwaysFailing notes the function when it fails a test whenever it is called.
func (n *neutraliser) alwaysFailing(name string, body *ast.BlockStmt) {
	if name == "" || body == nil {
		return
	}
	if _, ok := n.alwaysFails[name]; ok {
		return
	}
	if t := n.fails(body.List); t != nil {
		n.alwaysFails[name], n.moved = t, true
	}
}

// findChecks notes what decides on each failing statement of a list.
func (n *neutraliser) findChecks(list []ast.Stmt, stack []ast.Node) {
	at := n.firstFailing(list)
	if at < 0 {
		return
	}
	t := n.failing(list[at])
	if guard := n.guard(list[:at]); guard != nil {
		n.guards[n.at(guard)] = true
		n.addCheck(guard, []ast.Expr{guard.Cond}, t, true, list[at], stack)
		return
	}
	if n.fails(list) == nil {
		n.stray(list[at], t)
		return
	}
	block, owner := stack[len(stack)-1], stack[len(stack)-2]
	switch block := block.(type) {
	case *ast.CaseClause:
		if s, ok := stack[len(stack)-3].(*ast.SwitchStmt); ok && s.Tag == nil && block.List != nil {
			n.addCheck(block, block.List, t, false, list[at], stack)
			return
		}
	case *ast.BlockStmt:
		switch owner := owner.(type) {
		case *ast.FuncDecl, *ast.FuncLit:
			return
		case *ast.IfStmt:
			if way := n.failsBy(owner); way != wayUnknown {
				n.addCheck(owner, []ast.Expr{owner.Cond}, t, way == wayFalse, list[at], stack)
				return
			}
		}
	}
	n.stray(list[at], t)
}

// stray notes a failing statement that no condition here decides on.
func (n *neutraliser) stray(s ast.Stmt, t ast.Expr) { n.strays[n.at(s)] = n.text(t) }

func (n *neutraliser) addCheck(by ast.Node, conds []ast.Expr, t ast.Expr, want bool, failing ast.Stmt, stack []ast.Node) {
	at := n.at(by)
	if n.checks[at] != nil {
		return
	}
	// What the check fails has to be there already where it is decided.
	if v := n.root(t); v == nil || v.Pos() > conds[0].Pos() && v.Pos() < by.End() {
		n.stray(failing, t)
		return
	}
	home := n.home(stack)
	c := &assertion{id: len(n.checks) + 1, t: n.text(t), want: want}
	for _, cond := range conds {
		c.doubts.add(n.lookedAt(cond, home, cond.Pos())...)
	}
	c.doubts.add(n.otherWays(by, home, stack)...)
	n.checks[at] = c
}

// otherWays: a check that is one of several ways (`else if`, a case) does not say
// which other one a passing subtest takes, so what they write is in doubt.
func (n *neutraliser) otherWays(by ast.Node, home *function, stack []ast.Node) keys {
	var on keys
	var others []ast.Stmt
	at := slices.Index(stack, by)
	switch by := by.(type) {
	case *ast.IfStmt:
		for i := at; i > 0; i-- {
			outer, ok := stack[i-1].(*ast.IfStmt)
			if !ok || outer.Else != stack[i] {
				break
			}
			on.add(n.lookedAt(outer.Cond, home, outer.Cond.Pos())...)
			others = append(others, outer.Body)
		}
		if len(others) > 0 && by.Else != nil {
			others = append(others, by.Else)
		}
	case *ast.CaseClause:
		for _, other := range stack[at-1].(*ast.BlockStmt).List {
			if other != by {
				for _, c := range other.(*ast.CaseClause).List {
					on.add(n.lookedAt(c, home, c.Pos())...)
				}
				others = append(others, other)
			}
		}
	}
	for _, s := range others {
		n.writesIn(s, func(e ast.Expr) { on.add(n.writtenKeys(e)...) })
	}
	return on
}

// function is a function of the test files, or a literal in one.
type function struct {
	node    ast.Node
	assigns []*ast.AssignStmt // in it, its literals' too
	writes  map[string]bool   // the variables that it writes to
	runs    bool              // it runs subtests
}

// home is the outermost function around that runs no subtests, else the one that
// the end of the stack is in.
func (n *neutraliser) home(stack []ast.Node) *function {
	var found *function
	for _, node := range slices.Backward(stack) {
		if !isFunction(node) {
			continue
		}
		f := n.function(node)
		if found != nil && f.runs {
			break
		}
		found = f
	}
	return found
}

func isFunction(node ast.Node) bool {
	switch node.(type) {
	case *ast.FuncDecl, *ast.FuncLit:
		return true
	}
	return false
}

func (n *neutraliser) function(node ast.Node) *function {
	if f := n.functions[node]; f != nil {
		return f
	}
	f := &function{node: node, writes: n.writesOf(node)}
	n.functions[node] = f
	ast.Inspect(node, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.AssignStmt:
			f.assigns = append(f.assigns, node)
		case *ast.CallExpr:
			f.runs = f.runs || n.subtest(node) != nil
		}
		return true
	})
	return f
}

// writesOf are the variables and fields that the code writes to, or takes the
// address of.
func (n *neutraliser) writesOf(node ast.Node) map[string]bool {
	writes := map[string]bool{}
	n.writesIn(node, func(e ast.Expr) {
		if v := n.target(e); v != nil {
			writes[n.key(v)] = true
		}
	})
	return writes
}

func (n *neutraliser) writesIn(node ast.Node, do func(ast.Expr)) {
	write := func(e ast.Expr) {
		if !n.testing(e) {
			do(e)
		}
	}
	ast.Inspect(node, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.AssignStmt:
			for _, to := range node.Lhs {
				write(to)
			}
		case *ast.IncDecStmt:
			write(node.X)
		case *ast.SendStmt:
			write(node.Chan)
		case *ast.UnaryExpr:
			if node.Op == token.AND {
				write(node.X)
			}
		case *ast.CallExpr:
			if sel, ok := node.Fun.(*ast.SelectorExpr); ok && n.byPointer(sel) {
				write(sel.X)
			}
		}
		return true
	})
}

// subtest is what the call runs as a subtest, nil when it runs none.
func (n *neutraliser) subtest(call *ast.CallExpr) ast.Expr {
	if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Run" && len(call.Args) == 2 && n.testing(sel.X) {
		return call.Args[1]
	}
	return nil
}

// holds: the variable is one of the function's own, or it writes to it.
func (n *neutraliser) holds(f *function, v *types.Var) bool {
	return f.node.Pos() <= v.Pos() && v.Pos() < f.node.End() || f.writes[n.key(v)]
}

// lastWrite is the last assignment in the function to the variable before a place.
func (n *neutraliser) lastWrite(f *function, v *types.Var, before token.Pos) *ast.AssignStmt {
	var last *ast.AssignStmt
	for _, a := range f.assigns {
		if a.Pos() < before && slices.ContainsFunc(a.Lhs, func(e ast.Expr) bool { return n.target(e) == v }) {
			last = a
		}
	}
	return last
}

// text is the source of an expression.
func (n *neutraliser) text(e ast.Expr) string {
	from, to := n.fset.Position(e.Pos()), n.fset.Position(e.End())
	return string(n.sources[from.Filename][from.Offset:to.Offset])
}

// testing: the value is package testing's, a *testing.T or a testing.TB, or one
// that does as they do.
func (n *neutraliser) testing(e ast.Expr) bool {
	t := n.info.TypeOf(e)
	if t == nil {
		return false
	}
	if strings.HasPrefix(strings.TrimPrefix(t.String(), "*"), "testing.") {
		return true
	}
	helper, _, _ := types.LookupFieldOrMethod(t, true, nil, "Helper")
	fails, _, _ := types.LookupFieldOrMethod(t, true, nil, "Errorf")
	_, isHelper := helper.(*types.Func)
	_, isFails := fails.(*types.Func)
	return isHelper && isFails
}
