package alone

// held.go: the checks of the test files, and what decides on them. In the run of
// the parents alone a subtest's check holds (ci/go-test-names.sh AloneHeld), so
// that the subtest does what it does when it passes.

import (
	"fmt"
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
func (n *neutraliser) at(node ast.Node) string { return n.place(node.Pos()) }

// lineOf is the line that the runtime gives for a call.
func (n *neutraliser) lineOf(call *ast.CallExpr) string {
	at := n.fset.Position(call.Lparen)
	return fmt.Sprintf("%s:%d", at.Filename, at.Line)
}

// theRunning stands for the test that runs there, where the source has no name for
// the one that a call fails.
var theRunning = ast.NewIdent("nil")

// callOf is the call that a statement is, or gives on.
func callOf(s ast.Stmt) *ast.CallExpr {
	var e ast.Expr
	switch s := s.(type) {
	case *ast.ExprStmt:
		e = s.X
	case *ast.ReturnStmt:
		if len(s.Results) == 1 {
			e = s.Results[0]
		}
	case *ast.AssignStmt:
		if len(s.Rhs) == 1 {
			e = s.Rhs[0]
		}
	}
	call, _ := e.(*ast.CallExpr)
	return call
}

// failing is what the statement fails without a condition: the receiver of
// t.Error and its like, what a function that always fails a test is given, or what
// fails where a goto leads to.
func (n *neutraliser) failing(s ast.Stmt) ast.Expr {
	if jump, ok := s.(*ast.BranchStmt); ok && jump.Tok == token.GOTO {
		t := n.failsAt(n.info.Uses[jump.Label])
		if t == nil || t == theRunning || n.visible(t, jump.Pos()) {
			return t
		}
		return theRunning
	}
	call := callOf(s)
	if call == nil {
		return nil
	}
	t := n.failed(s, call)
	if t == nil || t == theRunning || n.visible(t, call.Pos()) {
		return t
	}
	return theRunning
}

func (n *neutraliser) failed(s ast.Stmt, call *ast.CallExpr) ast.Expr {
	sel, method := call.Fun.(*ast.SelectorExpr)
	if method && n.info.Types[sel.X].IsType() {
		method = false
	}
	if method && n.testing(sel.X) && failMethod(sel.Sel.Name) {
		return sel.X
	}
	t, always := n.alwaysFails[n.called(call)]
	switch {
	case !always && !n.learned[n.at(s)]:
		return nil
	case method && n.testing(sel.X):
		return sel.X
	}
	if i := slices.IndexFunc(call.Args, n.testing); i >= 0 {
		return call.Args[i]
	}
	if always {
		return t
	}
	return theRunning
}

// visible: the name at the root of the expression means the same at that place.
func (n *neutraliser) visible(e ast.Expr, at token.Pos) bool {
	v := n.root(e)
	if v == nil || v.Pkg() != n.pkg {
		return false
	}
	in := n.pkg.Scope().Innermost(at)
	if in == nil {
		return false
	}
	_, found := in.LookupParent(v.Name(), at)
	return found == v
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

// failsAt is what the statements from the label on fail whenever they are come to,
// nil for none.
func (n *neutraliser) failsAt(label types.Object) ast.Expr {
	if n.jumping[label] {
		return nil // round and round
	}
	n.jumping[label] = true
	defer delete(n.jumping, label)
	return n.fails(n.labels[label])
}

// noteLabels parts each statement from a label that only a goto names, so that it
// is one of its list like any other. The changed source does so too (neutral.go).
func (n *neutraliser) noteLabels(file *ast.File) {
	named := map[types.Object]bool{} // by a break or a continue, which need theirs
	ast.Inspect(file, func(node ast.Node) bool {
		if jump, ok := node.(*ast.BranchStmt); ok && jump.Label != nil && jump.Tok != token.GOTO {
			named[n.info.Uses[jump.Label]] = true
		}
		return true
	})
	part := func(list []ast.Stmt) []ast.Stmt {
		var out []ast.Stmt
		for len(list) > 0 {
			labeled, ok := list[0].(*ast.LabeledStmt)
			out, list = append(out, list[0]), list[1:]
			if ok && !named[n.info.Defs[labeled.Label]] {
				list = append([]ast.Stmt{labeled.Stmt}, list...)
				labeled.Stmt = &ast.EmptyStmt{Semicolon: labeled.Colon + 1, Implicit: true}
			}
		}
		for i, s := range out {
			if labeled, ok := s.(*ast.LabeledStmt); ok {
				n.labels[n.info.Defs[labeled.Label]] = out[i:]
			}
		}
		return out
	}
	ast.Inspect(file, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.BlockStmt:
			node.List = part(node.List)
		case *ast.CaseClause:
			node.Body = part(node.Body)
		case *ast.CommClause:
			node.Body = part(node.Body)
		}
		return true
	})
}

// goesBack: the statement may jump to a label before it. only: it leaves the way
// through the ones after it by nothing else.
func (n *neutraliser) goesBack(s ast.Stmt) (some, only bool) {
	only = true
	ast.Inspect(s, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.FuncLit:
			return false
		case *ast.ReturnStmt:
			only = false
		case *ast.BranchStmt:
			to := n.info.Uses[node.Label]
			back := node.Tok == token.GOTO && to != nil && to.Pos() < s.Pos()
			some, only = some || back, only && back
		}
		return true
	})
	return some, some && only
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
		if _, again := n.goesBack(s); again || !mayLeave(s) {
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
	if name == "" || body == nil || n.several[name] {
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
	lines := n.decided
	if len(stack) > 1 && isFunction(stack[len(stack)-2]) && n.fails(list) != nil && n.guard(list[:at]) == nil {
		lines = n.always
	}
	for _, s := range list[at:] {
		if call := callOf(s); call != nil && n.failing(s) != nil {
			lines.add(n.lineOf(call))
		}
	}
	if guard := n.guard(list[:at]); guard != nil {
		n.guards[n.at(guard)] = true
		n.addCheck(guard, []ast.Expr{guard.Cond}, t, true, stack)
		return
	}
	if n.fails(list) == nil {
		n.stray(list[at], t)
		return
	}
	block, owner := stack[len(stack)-1], stack[len(stack)-2]
	switch block := block.(type) {
	case *ast.CaseClause:
		if s, ok := stack[len(stack)-3].(*ast.SwitchStmt); ok && s.Tag == nil {
			if block.List != nil {
				n.addCheck(block, block.List, t, false, stack)
				return
			}
			// A `default:` that fails beside one case that does not: it holds.
			if other := otherCase(s, block); other != nil && len(other.List) == 1 && n.fails(other.Body) == nil {
				n.addCheck(other, other.List, t, true, append(slices.Clone(stack[:len(stack)-1]), other))
				return
			}
		}
	case *ast.BlockStmt:
		switch owner := owner.(type) {
		case *ast.FuncDecl, *ast.FuncLit:
			return
		case *ast.IfStmt:
			if way := n.failsBy(owner); way != wayUnknown {
				n.addCheck(owner, []ast.Expr{owner.Cond}, t, way == wayFalse, stack)
				return
			}
		}
	}
	n.stray(list[at], t)
}

// otherCase is the other clause of a switch of two, nil when it has more.
func otherCase(s *ast.SwitchStmt, clause *ast.CaseClause) *ast.CaseClause {
	if len(s.Body.List) != 2 {
		return nil
	}
	for _, other := range s.Body.List {
		if other != clause {
			return other.(*ast.CaseClause)
		}
	}
	return nil
}

// stray notes a failing statement that no condition here decides on.
func (n *neutraliser) stray(s ast.Stmt, t ast.Expr) { n.strays[n.at(s)] = n.text(t) }

func (n *neutraliser) addCheck(by ast.Node, conds []ast.Expr, t ast.Expr, want bool, stack []ast.Node) {
	at := n.at(by)
	if n.checks[at] != nil {
		return
	}
	// What the check fails has to be there already where it is decided.
	if t != theRunning && !n.visible(t, conds[0].Pos()) {
		t = theRunning
	}
	home := n.home(stack)
	c := &assertion{id: len(n.checks) + 1, t: n.text(t), want: want}
	for _, cond := range conds {
		n.settle(cond, want)
		c.doubts.add(n.lookedAt(cond, home, cond.Pos())...)
	}
	c.doubts.add(n.otherWays(by, home, stack)...)
	c.doubts.add(n.alike(c.doubts, home, by, stack)...)
	if slices.ContainsFunc(n.paramsAround(stack), func(p string) bool { return slices.Contains(c.doubts, p) }) {
		c.id = -c.id
	}
	n.checks[at] = c
}

// settle notes what each side of a check comes to when it holds.
func (n *neutraliser) settle(e ast.Expr, is bool) {
	switch x := e.(type) {
	case *ast.ParenExpr:
		n.settle(x.X, is)
		return
	case *ast.UnaryExpr:
		if x.Op == token.NOT {
			n.settle(x.X, !is)
			return
		}
	case *ast.BinaryExpr:
		if logical(x.Op) {
			if (x.Op == token.LAND) == is {
				n.settle(x.X, is)
				n.settle(x.Y, is)
			}
			return
		}
	}
	key, turned := n.sideKey(e)
	n.settled[key] = is != turned
}

// sideKey is alike for a side of a condition and for its opposite, for which it is
// turned.
func (n *neutraliser) sideKey(e ast.Expr) (key string, turned bool) {
	of := func(e ast.Expr) string { return n.text(e) + " " + strings.Join(n.mentioned(e), " ") }
	x, ok := e.(*ast.BinaryExpr)
	if !ok || !compares(x.Op) {
		return of(e), false
	}
	a, b, op := of(x.X), of(x.Y), x.Op
	switch op {
	case token.NEQ:
		op, turned = token.EQL, true
	case token.GEQ:
		op, turned = token.LSS, true
	case token.LEQ:
		op, turned = token.GTR, true
	}
	if op == token.GTR || op == token.EQL && b < a {
		a, b, op = b, a, mirrored(op)
	}
	return a + " " + op.String() + " " + b, turned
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

// paramsAround are the keys of what the function around was given.
func (n *neutraliser) paramsAround(stack []ast.Node) []string {
	for _, node := range slices.Backward(stack) {
		switch fn := node.(type) {
		case *ast.FuncDecl:
			return n.namesOf(fn.Type.Params)
		case *ast.FuncLit:
			return n.namesOf(fn.Type.Params)
		}
	}
	return nil
}

// writing is a write in a function: what it writes to, what that is made of or
// hangs on, and the branchings it is in.
type writing struct {
	to, from   keys
	at         token.Pos
	branchings []ast.Stmt
	joint      bool // by one function that the statement hands on (`g.Go(func…)`)
}

// leaving is a condition on which a function is left early, for what comes after.
type leaving struct {
	end, until token.Pos
	from       keys
}

// alike are the variables that came to what they are as those in doubt did, before
// the check: made of them, or written or not where they were (`ready = err == nil`,
// or `if broken { problem = "no" } else { ready = true }`).
func (n *neutraliser) alike(doubts keys, f *function, by ast.Node, stack []ast.Node) keys {
	// A literal in the function may be called after all of it, as a deferred one is.
	before := by.Pos()
	for _, node := range stack {
		if isFunction(node) && node != f.node && node.Pos() > f.node.Pos() {
			before = f.node.End()
		}
	}
	all := slices.Clone(doubts)
	for grown := 0; grown != len(all); {
		grown = len(all)
		for _, w := range n.writings(f) {
			if w.at >= before {
				continue
			}
			if all.has(w.from) {
				all.add(w.to...)
			}
			if !all.has(w.to) {
				continue
			}
			if w.joint {
				all.add(w.to...)
			}
			for _, b := range w.branchings {
				leaves := mayLeave(b)
				for _, other := range n.writings(f) {
					if other.at < before && (slices.Contains(other.branchings, b) || leaves && other.at > b.End()) {
						all.add(other.to...)
					}
				}
			}
		}
	}
	return all
}

// has: one of the others is among the keys.
func (k keys) has(others keys) bool {
	return slices.ContainsFunc(others, func(key string) bool { return slices.Contains(k, key) })
}

func (n *neutraliser) writings(f *function) []writing {
	if f.writings != nil {
		return f.writings
	}
	f.writings = []writing{}
	ast.PreorderStack(f.node, nil, func(node ast.Node, stack []ast.Node) bool {
		if s, ok := node.(ast.Stmt); ok && (len(stack) == 0 || inList(append(slices.Clone(stack), node)) || isInit(stack, s)) {
			n.writingsIn(f, s, stack)
		}
		return true
	})
	return f.writings
}

// isInit: the statement is before the condition of the one around it.
func isInit(stack []ast.Node, s ast.Stmt) bool {
	switch around := stack[len(stack)-1].(type) {
	case *ast.IfStmt:
		return around.Init == s
	case *ast.SwitchStmt:
		return around.Init == s
	}
	return false
}

func (n *neutraliser) writingsIn(f *function, s ast.Stmt, stack []ast.Node) {
	var all []writing
	handsOn := false
	switch s := s.(type) {
	case *ast.IfStmt, *ast.SwitchStmt:
		if mayLeave(s) {
			until := f.node.End()
			for _, fn := range slices.Backward(stack) {
				if isFunction(fn) {
					until = fn.End()
					break
				}
			}
			f.leavings = append(f.leavings, leaving{s.End(), until, n.askedBy(s)})
		}
		return
	case *ast.AssignStmt:
		if len(s.Lhs) != len(s.Rhs) {
			all = append(all, writing{from: n.mentioned(s.Rhs[0])})
			for _, to := range s.Lhs {
				all[0].to.add(n.writtenKeys(to)...)
			}
			break
		}
		for i, to := range s.Lhs {
			all = append(all, writing{to: n.writtenKeys(to), from: n.mentioned(s.Rhs[i])})
		}
	case *ast.DeclStmt:
		w := writing{from: n.mentioned(s)}
		for _, spec := range s.Decl.(*ast.GenDecl).Specs {
			if spec, ok := spec.(*ast.ValueSpec); ok && len(spec.Values) > 0 {
				for _, name := range spec.Names {
					w.to.add(n.writtenKeys(name)...)
				}
			}
		}
		all = append(all, w)
	case *ast.ExprStmt:
		call, ok := s.X.(*ast.CallExpr)
		handsOn = ok && slices.ContainsFunc(call.Args, func(e ast.Expr) bool { _, literal := e.(*ast.FuncLit); return literal })
	case *ast.IncDecStmt, *ast.SendStmt:
	default:
		return
	}
	// What the calls in it write to is made of all that it names.
	calls := writing{from: n.mentioned(s), joint: handsOn}
	n.writesIn(s, func(e ast.Expr) { calls.to.add(n.writtenKeys(e)...) })
	for _, w := range all {
		calls.to = slices.DeleteFunc(calls.to, func(key string) bool { return slices.Contains(w.to, key) })
	}
	around := n.branchingsOf(stack)
	for _, l := range f.leavings {
		if l.end <= s.Pos() && s.Pos() < l.until {
			around.from.add(l.from...)
		}
	}
	for _, w := range append(all, calls) {
		if len(w.to) > 0 {
			w.at, w.branchings = s.Pos(), around.branchings
			w.from.add(around.from...)
			f.writings = append(f.writings, w)
		}
	}
}

// branchingsOf are the branchings that the stack is in, and what they ask for.
func (n *neutraliser) branchingsOf(stack []ast.Node) writing {
	var w writing
	for i, node := range stack {
		switch node.(type) {
		case *ast.IfStmt, *ast.SwitchStmt:
			if i+1 == len(stack) {
				continue // the statement is before what it asks
			}
		case *ast.SelectStmt:
		default:
			continue
		}
		w.from.add(n.askedBy(node)...)
		w.branchings = append(w.branchings, node.(ast.Stmt))
	}
	return w
}

// askedBy are the variables that a branching asks for.
func (n *neutraliser) askedBy(branching ast.Node) keys {
	var on keys
	switch b := branching.(type) {
	case *ast.IfStmt:
		on.add(n.mentioned(b.Cond)...)
	case *ast.SwitchStmt:
		if b.Tag != nil {
			on.add(n.mentioned(b.Tag)...)
		}
		for _, clause := range b.Body.List {
			for _, c := range clause.(*ast.CaseClause).List {
				on.add(n.mentioned(c)...)
			}
		}
	}
	return on
}

// mentioned are the variables that the code names, but for those of a literal in it.
func (n *neutraliser) mentioned(node ast.Node) keys {
	var on keys
	ast.Inspect(node, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.FuncLit:
			return false
		case *ast.SelectorExpr:
			on.add(n.writtenKeys(node)...)
		case *ast.Ident:
			if v, ok := n.info.ObjectOf(node).(*types.Var); ok && !v.IsField() && !n.testing(node) {
				on.add(n.key(v))
			}
		}
		return true
	})
	return on
}

// function is a function of the test files, or a literal in one.
type function struct {
	node    ast.Node
	assigns []*ast.AssignStmt // in it, its literals' too
	writes  map[string]bool   // the variables that it writes to
	runs    bool              // it runs subtests

	writings []writing
	leavings []leaving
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
	if e == theRunning {
		return theRunning.Name
	}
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
