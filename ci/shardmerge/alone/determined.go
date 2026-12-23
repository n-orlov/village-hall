package alone

// determined.go: the values that a check of a subtest settles. What a check that
// did not hold looked at is in doubt (doubts.go), but not where holding leaves a
// variable one value only: `n != 0` fails a test, so n is 0, and so it is for
// `n < 0` when n can be nothing but -1 and 0 there (walk.go). Such a variable is
// given that value where the check is, or after the call of a helper with the
// check, so that what is made of it later is what a passing subtest leaves. What
// came with it (`n, err = load()`) stays in doubt, unless the ways on which the
// check holds leave that one value too, and what only the parent itself writes is
// as it set it.

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"iter"
	"maps"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/tools/go/packages"
)

// values are what a variable of the test files is ever given.
type values struct {
	declared      bool             // by a `var` or a `:=`, so that all it is given is seen
	open          bool             // it may be given what is not known here
	constants     []constant.Value // the constants it is given
	copies        []*types.Var     // the variables it is given
	written       []token.Pos      // where it is written to, but for its declaration
	times         int              // how often it is given anything
	inner         bool             // a subtest or a helper writes to it
	declaredInner bool             // or declares it
	function      string           // the name of the declared function that it is given last
}

// once: it is given something where it is declared, and never again.
func (g *values) once() bool { return g.declared && g.times == 1 && len(g.written) == 0 }

func (n *neutraliser) valuesOf(v *types.Var) *values { return n.valuesOfKey(n.key(v)) }

func (n *neutraliser) valuesOfKey(key string) *values {
	if n.given[key] == nil {
		n.given[key] = &values{}
	}
	return n.given[key]
}

// plain is the variable that the expression is the name of, nil for any other.
func (n *neutraliser) plain(e ast.Expr) *types.Var {
	id, ok := ast.Unparen(e).(*ast.Ident)
	if !ok || id.Name == "_" {
		return nil
	}
	v, _ := n.info.ObjectOf(id).(*types.Var)
	return v
}

// noteGiven notes what a statement gives to variables.
func (n *neutraliser) noteGiven(node ast.Node, stack []ast.Node) {
	inner := slices.ContainsFunc(stack, mayBeSubtests)
	switch node := node.(type) {
	case *ast.AssignStmt:
		n.noteAssigned(node, inner)
	case *ast.ValueSpec:
		n.noteDeclared(node, inner)
	case *ast.IncDecStmt:
		n.open(node.X, inner)
	case *ast.RangeStmt:
		n.open(node.Key, inner)
		n.open(node.Value, inner)
	case ast.Expr:
		n.open(n.givenAway(node), inner)
	}
}

// mayBeSubtests: the node is a function that a subtest may run. The body of a test
// function is the parent's own setup.
func mayBeSubtests(node ast.Node) bool {
	switch fn := node.(type) {
	case *ast.FuncLit:
		return true
	case *ast.FuncDecl:
		return !strings.HasPrefix(fn.Name.Name, "Test")
	}
	return false
}

// open notes that a variable is given what nobody knows.
func (n *neutraliser) open(e ast.Expr, inner bool) {
	if e == nil {
		return
	}
	if v := n.root(e); v != nil {
		g := n.valuesOf(v)
		g.open, g.inner, g.written = true, g.inner || inner, append(g.written, e.Pos())
	}
	if field := n.target(e); field != nil && field.IsField() {
		n.valuesOf(field).inner = n.valuesOf(field).inner || inner
	}
}

func (n *neutraliser) noteAssigned(node *ast.AssignStmt, inner bool) {
	_, from := copiesIn(node)
	if from == nil {
		from = make([]ast.Expr, len(node.Lhs)) // it is not known what each is given
	}
	for i, to := range node.Lhs {
		v := n.plain(to)
		if v == nil {
			n.open(to, inner)
			continue
		}
		g := n.valuesOf(v)
		if id, ok := to.(*ast.Ident); ok && n.info.Defs[id] != nil {
			g.declared, g.declaredInner = true, inner
		} else {
			g.written, g.inner = append(g.written, to.Pos()), g.inner || inner
		}
		n.give(v, from[i])
	}
}

func (n *neutraliser) noteDeclared(node *ast.ValueSpec, inner bool) {
	for i, name := range node.Names {
		v := n.plain(name)
		if v == nil {
			continue
		}
		g := n.valuesOf(v)
		g.declared, g.declaredInner = true, inner
		switch {
		case len(node.Values) == len(node.Names):
			n.give(v, node.Values[i])
		case len(node.Values) > 0:
			n.give(v, nil)
		default:
			g.times++
			if zero := zeroOf(v.Type()); zero != nil {
				g.constants = append(g.constants, zero)
			} else {
				g.open = true
			}
		}
	}
}

// give notes one value that a variable is given, nil for one that is not seen.
func (n *neutraliser) give(v *types.Var, from ast.Expr) {
	to := n.valuesOf(v)
	to.times++
	switch {
	case from == nil:
		to.open = true
	case n.info.Types[from].Value != nil:
		to.constants = append(to.constants, n.info.Types[from].Value)
	case n.plain(from) != nil:
		to.copies = append(to.copies, n.plain(from))
	default:
		to.open = true
	}
	switch f := ast.Unparen(from).(type) {
	case *ast.Ident, *ast.SelectorExpr:
		to.function = n.called(&ast.CallExpr{Fun: f})
	}
}

func zeroOf(t types.Type) constant.Value {
	basic, ok := t.Underlying().(*types.Basic)
	switch {
	case !ok:
		return nil
	case basic.Info()&types.IsBoolean != 0:
		return constant.MakeBool(false)
	case basic.Info()&types.IsString != 0:
		return constant.MakeString("")
	case basic.Info()&types.IsNumeric != 0:
		return constant.MakeInt64(0)
	}
	return nil
}

// closedSet is all that the variable is ever given, false when that is not known.
func (n *neutraliser) closedSet(v *types.Var, seen map[*types.Var]bool) ([]constant.Value, bool) {
	if !n.allGivenHere(v) {
		return nil, false
	}
	seen[v] = true
	g := n.given[n.key(v)]
	out := slices.Clone(g.constants)
	for _, from := range g.copies {
		if seen[from] {
			continue
		}
		more, closed := n.closedSet(from, seen)
		if !closed {
			return nil, false
		}
		out = append(out, more...)
	}
	return out, true
}

// allGivenHere: every value that the variable is given is a constant or another
// variable, in sight.
func (n *neutraliser) allGivenHere(v *types.Var) bool {
	g := n.given[n.key(v)]
	fromOutside := v.Exported() && v.Parent() == v.Pkg().Scope()
	return g != nil && g.declared && !g.open && !fromOutside
}

// term is a side of a comparison: an expression, a parameter of the function that
// asks it, counted from 1, or else the constant k, which is nil for the value nil.
type term struct {
	e     ast.Expr
	param int
	deref bool // what the parameter points to
	k     constant.Value
}

func (n *neutraliser) term(e ast.Expr) term {
	t := n.info.Types[e]
	switch {
	case t.IsNil():
		return term{}
	case t.Value != nil:
		return term{k: t.Value}
	}
	return term{e: ast.Unparen(e)}
}

// demand is what a check asks to hold: x op y.
type demand struct {
	x, y term
	op   token.Token
}

// asks are the comparisons that hold when the condition comes to is.
func (n *neutraliser) asks(e ast.Expr, is bool) []demand {
	switch x := e.(type) {
	case *ast.ParenExpr:
		return n.asks(x.X, is)
	case *ast.UnaryExpr:
		if x.Op == token.NOT {
			return n.asks(x.X, !is)
		}
	case *ast.BinaryExpr:
		if logical(x.Op) {
			return n.asksOfSides(x, is)
		}
		return n.asksCompared(x, is)
	}
	if !n.plainBool(e) || n.info.Types[e].Value != nil {
		return nil
	}
	return []demand{{x: n.term(e), y: term{k: constant.MakeBool(is)}, op: token.EQL}}
}

func (n *neutraliser) asksOfSides(x *ast.BinaryExpr, is bool) []demand {
	switch {
	case (x.Op == token.LAND) == is:
		return append(n.asks(x.X, is), n.asks(x.Y, is)...)
	// One side has to: that one, when the other cannot.
	case n.certain(x.X, !is):
		return n.asks(x.Y, is)
	case n.certain(x.Y, !is):
		return n.asks(x.X, is)
	}
	return nil
}

func (n *neutraliser) asksCompared(x *ast.BinaryExpr, is bool) []demand {
	op := x.Op
	if !is {
		op = negated(op)
	}
	if d, empty := n.emptied(x.X, op, x.Y); empty {
		return []demand{d}
	}
	if d, empty := n.emptied(x.Y, mirrored(op), x.X); empty {
		return []demand{d}
	}
	return []demand{{x: n.term(x.X), y: n.term(x.Y), op: op}}
}

// emptied: `len(of) op k` leaves nothing in a slice, a map or a string.
func (n *neutraliser) emptied(length ast.Expr, op token.Token, limit ast.Expr) (demand, bool) {
	of := n.lengthOfWhat(length)
	if k := n.info.Types[limit].Value; of == nil || k == nil || !leavesNone(op, k) {
		return demand{}, false
	}
	d := demand{x: n.term(of), op: token.EQL}
	switch t := n.info.TypeOf(of).Underlying().(type) {
	case *types.Slice, *types.Map:
		return d, true
	case *types.Basic:
		d.y = term{k: constant.MakeString("")}
		return d, t.Info()&types.IsString != 0
	}
	return demand{}, false
}

// lengthOfWhat is the x of len(x), nil for another expression.
func (n *neutraliser) lengthOfWhat(e ast.Expr) ast.Expr {
	call, ok := ast.Unparen(e).(*ast.CallExpr)
	if !ok || len(call.Args) != 1 {
		return nil
	}
	name, ok := ast.Unparen(call.Fun).(*ast.Ident)
	if !ok || n.info.ObjectOf(name) != types.Universe.Lookup("len") {
		return nil
	}
	return call.Args[0]
}

// leavesNone: a length op k is 0.
func leavesNone(op token.Token, k constant.Value) bool {
	switch op {
	case token.EQL, token.LEQ:
		return constant.Compare(k, token.EQL, constant.MakeInt64(0))
	case token.LSS:
		return constant.Compare(k, token.EQL, constant.MakeInt64(1))
	}
	return false
}

// certain: the condition comes to is whatever the subtests did, being made of
// constants and of variables that never hold but one value.
func (n *neutraliser) certain(e ast.Expr, is bool) bool {
	if k := n.info.Types[e].Value; k != nil {
		return isTruth(k, is)
	}
	switch x := e.(type) {
	case *ast.ParenExpr:
		return n.certain(x.X, is)
	case *ast.UnaryExpr:
		return x.Op == token.NOT && n.certain(x.X, !is)
	case *ast.BinaryExpr:
		return n.certainOfTwo(x, is)
	}
	id, ok := e.(*ast.Ident)
	return ok && n.certainName(id, is)
}

func (n *neutraliser) certainName(id *ast.Ident, is bool) bool {
	k, ok := n.constantOf(n.term(id))
	return ok && isTruth(k, is)
}

// isTruth: the constant is the truth value is.
func isTruth(k constant.Value, is bool) bool {
	return k != nil && k.Kind() == constant.Bool && constant.BoolVal(k) == is
}

func (n *neutraliser) certainOfTwo(x *ast.BinaryExpr, is bool) bool {
	if logical(x.Op) {
		return n.certainOfSides(x, is)
	}
	return compares(x.Op) && n.certainCompared(x, is)
}

func (n *neutraliser) certainOfSides(x *ast.BinaryExpr, is bool) bool {
	if (x.Op == token.LAND) == is {
		return n.certain(x.X, is) && n.certain(x.Y, is)
	}
	return n.certain(x.X, is) || n.certain(x.Y, is)
}

func (n *neutraliser) certainCompared(x *ast.BinaryExpr, is bool) bool {
	a, okA := n.constantOf(n.term(x.X))
	b, okB := n.constantOf(n.term(x.Y))
	return okA && okB && a != nil && b != nil && constant.Compare(a, x.Op, b) == is
}

func negated(op token.Token) token.Token {
	switch op {
	case token.EQL:
		return token.NEQ
	case token.NEQ:
		return token.EQL
	case token.LSS:
		return token.GEQ
	case token.GEQ:
		return token.LSS
	case token.GTR:
		return token.LEQ
	}
	return token.GTR
}

// assignable: the expression is a variable of the test files or a field of one,
// which a statement can give a value.
func (n *neutraliser) assignable(e ast.Expr) bool {
	switch x := ast.Unparen(e).(type) {
	case *ast.Ident:
		return !n.testing(x) && n.ofTests(n.plain(x))
	case *ast.StarExpr:
		return n.walked != nil && n.walked.pathOf(x) != "" && n.assignable(x.X)
	case *ast.SelectorExpr:
		return n.isField(x) && n.assignable(x.X)
	}
	return false
}

// isField: it selects a field.
func (n *neutraliser) isField(x *ast.SelectorExpr) bool {
	s := n.info.Selections[x]
	return s != nil && s.Kind() == types.FieldVal
}

// ofTests: the variable is one of the test files.
func (n *neutraliser) ofTests(v *types.Var) bool {
	return v != nil && n.tests[n.fset.Position(v.Pos()).Filename]
}

// settleable: a subtest, or a helper, may have been the one to give the variable
// or the field its value.
func (n *neutraliser) settleable(e ast.Expr) bool {
	v := n.target(e)
	if v == nil {
		return false
	}
	if g := n.valuesOf(v); g.inner || g.declaredInner || n.ownParameter(v) {
		return true
	}
	root := n.root(e)
	return root != nil && v.IsField() && n.valuesOf(root).declaredInner
}

// constantOf is the value of a side that is a constant, or a variable that can
// hold but one at the check in hand.
func (n *neutraliser) constantOf(t term) (constant.Value, bool) {
	if t.e == nil {
		return t.k, true
	}
	if n.here != nil {
		return n.constantHere(t.e)
	}
	v := n.plain(t.e)
	if v == nil {
		return nil, false
	}
	set, closed := n.closedSet(v, map[*types.Var]bool{})
	if !closed || len(set) == 0 || slices.ContainsFunc(set, func(k constant.Value) bool { return !constant.Compare(k, token.EQL, set[0]) }) {
		return nil, false
	}
	return set[0], true
}

// constantHere is the one value that the variable can hold at the check in hand.
func (n *neutraliser) constantHere(e ast.Expr) (constant.Value, bool) {
	path := n.walked.pathOf(e)
	if path == "" || n.here.came == nil {
		return nil, false
	}
	set := n.walked.holds(n.here.came, path, n.info.TypeOf(e)).set
	switch {
	case len(set) != 1:
		return nil, false
	case set[0] == nothing:
		return nil, true
	}
	return set[0], true
}

// bound is what a variable has to be: it op k.
type bound struct {
	op token.Token
	k  constant.Value
}

// settlement is the one value that a variable can have.
type settlement struct {
	of    ast.Expr
	name  string // as the source writes it, as is the value
	value string
}

// identity tells one variable or field from another of the same name.
func (n *neutraliser) identity(e ast.Expr) string {
	return types.ExprString(e) + " " + strings.Join(n.writtenKeys(e), " ")
}

// bounded are the variables that comparisons bound, in the order they come.
type bounded struct {
	order  []string
	of     map[string]ast.Expr
	bounds map[string][]bound
}

// settlements are the variables that the comparisons leave one value each. Two
// that bound the same variable do so together.
func (n *neutraliser) settlements(asked []demand) []settlement {
	targets := bounded{of: map[string]ast.Expr{}, bounds: map[string][]bound{}}
	for _, c := range asked {
		// The side that is not a constant is the one to settle: `want != got`.
		x, y, op := c.x, c.y, c.op
		if _, constantly := n.constantOf(x); constantly {
			x, y, op = y, x, mirrored(op)
		}
		if !n.addBound(&targets, x, op, y) {
			n.addBound(&targets, y, mirrored(op), x)
		}
	}
	var out []settlement
	for _, id := range targets.order {
		of := targets.of[id]
		if value, ok := n.determined(of, targets.bounds[id]); ok {
			out = append(out, settlement{of, n.text(of), value})
		}
	}
	return out
}

// addBound adds that of op other, when the one can be settled and the other is a
// constant.
func (n *neutraliser) addBound(targets *bounded, of term, op token.Token, other term) bool {
	if of.e == nil || !n.assignable(of.e) || !n.settleable(of.e) {
		return false
	}
	k, constantly := n.constantOf(other)
	if !constantly {
		return false
	}
	id := n.identity(of.e)
	if targets.of[id] == nil {
		targets.of[id] = of.e
		targets.order = append(targets.order, id)
	}
	targets.bounds[id] = append(targets.bounds[id], bound{op, k})
	return true
}

// narrowed are the variables that have one value where the check in hand holds
// though they are given more, whether it asks for them or not: `n, ok = 0, true` is
// the only way to ok, so n is 0 as well. They are named at the place.
func (n *neutraliser) narrowed(at token.Pos, but []settlement) []settlement {
	if n.here == nil || n.here.held == nil {
		return nil
	}
	settled := func(key string) bool {
		return slices.ContainsFunc(but, func(s settlement) bool { v := n.plain(s.of); return v != nil && key == n.key(v) })
	}
	var out []settlement
	for _, key := range without(slices.Sorted(maps.Keys(n.here.held.vals)), settled) {
		if s, ok := n.narrowedTo(key, at); ok {
			out = append(out, s)
		}
	}
	return out
}

// narrowedTo is narrowed for the variable of the key.
func (n *neutraliser) narrowedTo(key string, at token.Pos) (settlement, bool) {
	name := n.nameAt(key, at)
	if name == nil || !n.oneOfMore(key) || !n.settleable(name) {
		return settlement{}, false
	}
	value, ok := n.determined(name, nil)
	return settlement{name, name.Name, value}, ok
}

// nameAt is the variable of the key as it is named at the place, nil when it has no
// name there.
func (n *neutraliser) nameAt(key string, at token.Pos) *ast.Ident {
	v, in := n.walked.vars[key], n.pkg.Scope().Innermost(at)
	if v == nil || in == nil {
		return nil
	}
	_, found := in.LookupParent(v.Name(), at)
	is, ok := found.(*types.Var)
	if !ok || n.key(is) != key {
		return nil
	}
	name := &ast.Ident{NamePos: at, Name: v.Name()}
	n.info.Uses[name] = is
	return name
}

// oneOfMore: where the check in hand holds, the variable of a test file has one
// value of several.
func (n *neutraliser) oneOfMore(key string) bool {
	v := n.walked.vars[key]
	if len(n.here.held.vals[key].set) != 1 || !n.ofTests(v) {
		return false
	}
	ever, closed := n.closedSet(v, map[*types.Var]bool{})
	return !closed || len(ever) != 1
}

// determined is the one value that the bounds leave the variable.
func (n *neutraliser) determined(of ast.Expr, bounds []bound) (string, bool) {
	if n.heldNil(of) {
		return "nil", true
	}
	if slices.ContainsFunc(bounds, func(b bound) bool { return b.k == nil }) {
		return "nil", onlyNil(bounds) && canBeNil(n.info.TypeOf(of))
	}
	basic, ok := n.info.TypeOf(of).Underlying().(*types.Basic)
	if !ok || n.here != nil && n.here.held == nil { // the check cannot hold
		return "", false
	}
	if found := n.leftOf(of, bounds, basic); found != nil {
		return literal(found, basic)
	}
	return "", false
}

// leftOf is the one constant that the bounds leave the variable, nil when it is not
// one.
func (n *neutraliser) leftOf(of ast.Expr, bounds []bound, basic *types.Basic) constant.Value {
	candidates, closed, more := n.canHold(of)
	bounds = append(slices.Clone(bounds), more...)
	if !closed {
		candidates = candidatesOf(bounds, basic)
	}
	return onlyOne(candidates, bounds)
}

// onlyNil: the bounds leave nil and nothing else.
func onlyNil(bounds []bound) bool {
	return !slices.ContainsFunc(bounds, func(b bound) bool { return b.k != nil || b.op != token.EQL })
}

// heldNil: the variable is nil where the check in hand holds.
func (n *neutraliser) heldNil(of ast.Expr) bool {
	path := n.walked.pathOf(of)
	if n.here == nil || n.here.held == nil || path == "" {
		return false
	}
	set := n.walked.holds(n.here.held, path, nil).set
	return len(set) == 1 && set[0] == nothing
}

func canBeNil(t types.Type) bool {
	if _, parameter := t.(*types.TypeParam); parameter {
		return false
	}
	switch t.Underlying().(type) {
	case *types.Pointer, *types.Interface, *types.Slice, *types.Map, *types.Chan, *types.Signature:
		return true
	}
	return false
}

// canHold are the values that the variable may have, closed when it can have no
// other, and otherwise what else bounds it.
func (n *neutraliser) canHold(of ast.Expr) (set []constant.Value, closed bool, more []bound) {
	if n.here == nil {
		if v := n.plain(of); v != nil {
			set, closed = n.closedSet(v, map[*types.Var]bool{})
		}
		return set, closed, nil
	}
	path := n.walked.pathOf(of)
	if path == "" {
		return nil, false, nil
	}
	left := n.walked.holds(n.here.held, path, n.info.TypeOf(of))
	more = slices.DeleteFunc(slices.Clone(left.bounds), func(b bound) bool { return b.k == nothing })
	return left.set, left.set != nil, more
}

// candidatesOf are the values that the bounds and the type name.
func candidatesOf(bounds []bound, of *types.Basic) []constant.Value {
	if of.Info()&types.IsBoolean != 0 {
		return []constant.Value{constant.MakeBool(false), constant.MakeBool(true)}
	}
	var out []constant.Value
	for _, b := range bounds {
		if b.op == token.EQL {
			out = append(out, b.k)
		}
	}
	if len(out) == 0 && of.Info()&types.IsInteger != 0 {
		return between(bounds, of.Info()&types.IsUnsigned != 0)
	}
	return out
}

// onlyOne is the one candidate that the bounds allow, nil when there is none or
// another.
func onlyOne(candidates []constant.Value, bounds []bound) constant.Value {
	var found constant.Value
	for _, k := range candidates {
		if slices.ContainsFunc(bounds, func(b bound) bool { return !constant.Compare(k, b.op, b.k) }) {
			continue
		}
		if found != nil && !constant.Compare(found, token.EQL, k) {
			return nil
		}
		found = k
	}
	return found
}

// between are the whole numbers from the lower bounds to the upper ones, when
// they are few.
func between(bounds []bound, unsigned bool) []constant.Value {
	if slices.ContainsFunc(bounds, func(b bound) bool { return constant.ToInt(b.k).Kind() != constant.Int }) {
		return nil
	}
	low, high := limits(bounds)
	if unsigned {
		low = further(low, token.GTR, constant.MakeInt64(0))
	}
	if low == nil || high == nil {
		return nil
	}
	var out []constant.Value
	for k := low; constant.Compare(k, token.LEQ, high); k = constant.BinaryOp(k, token.ADD, constant.MakeInt64(1)) {
		if len(out) > len(bounds) {
			return nil // more than the other bounds can leave out
		}
		out = append(out, k)
	}
	return out
}

// literal is the constant as a value of the type, in Go.
func literal(k constant.Value, of *types.Basic) (string, bool) {
	if of.Info()&types.IsFloat != 0 {
		f, _ := constant.Float64Val(k)
		return strconv.FormatFloat(f, 'g', -1, 64), true
	}
	if of.Info()&types.IsInteger != 0 {
		k = constant.ToInt(k)
	}
	if !kindFits(k, of) || of.Info()&(types.IsInteger|types.IsString|types.IsBoolean) == 0 {
		return "", false
	}
	return k.ExactString(), true
}

// alongside are the other checks of the same list that hold on the same way as
// this one, while none of the variable's is written to in between: `if n < 0` and
// `if n > 0` leave n 0.
func (n *neutraliser) alongside(by ast.Stmt, list []ast.Stmt, asked []demand) []demand {
	at := slices.Index(list, by)
	if at < 0 || n.guards[n.at(by)] {
		return nil
	}
	var mine []*types.Var
	for _, e := range sidesOf(asked) {
		if v := n.plain(e); v != nil {
			mine = append(mine, v)
		}
	}
	out := n.checksFrom(at, slices.Backward(list[:at]), list, mine)
	return append(out, n.checksFrom(at, slices.All(list[at+1:]), list, mine)...)
}

// sidesOf are the expressions that the comparisons compare.
func sidesOf(asked []demand) []ast.Expr {
	var out []ast.Expr
	for _, c := range asked {
		for _, t := range []term{c.x, c.y} {
			if t.e != nil {
				out = append(out, t.e)
			}
		}
	}
	return out
}

// checksFrom is what the checks among these statements ask, one after the other
// away from the statement at that place of the list, up to one that may leave or
// after a write to one of the variables.
func (n *neutraliser) checksFrom(at int, others iter.Seq2[int, ast.Stmt], list []ast.Stmt, mine []*types.Var) []demand {
	var out []demand
	for _, stmt := range others {
		check := n.checkOf(stmt)
		if check == nil {
			if mayLeave(stmt) {
				return out
			}
			continue
		}
		from, to := list[at].End(), stmt.Pos()
		if to < from {
			from, to = stmt.End(), list[at].Pos()
		}
		if n.writtenBetween(mine, from, to) {
			return out
		}
		out = append(out, n.asksThere(stmt.(*ast.IfStmt), check.want, mine)...)
	}
	return out
}

// checkOf is the check that the statement is, nil when it is none.
func (n *neutraliser) checkOf(s ast.Stmt) *assertion {
	if _, ok := s.(*ast.IfStmt); !ok || n.guards[n.at(s)] {
		return nil
	}
	return n.checks[n.at(s)]
}

func (n *neutraliser) writtenBetween(vars []*types.Var, from, to token.Pos) bool {
	return slices.ContainsFunc(vars, func(v *types.Var) bool {
		g := n.given[n.key(v)]
		return g != nil && slices.ContainsFunc(g.written, func(p token.Pos) bool { return from < p && p < to })
	})
}

// asksThere is what another check asks, with what is constant there and is none of
// these variables as the value that it has there.
func (n *neutraliser) asksThere(other *ast.IfStmt, want bool, mine []*types.Var) []demand {
	here := n.here
	n.here = n.walked.passageAt(other)
	defer func() { n.here = here }()
	out := n.asks(other.Cond, want)
	for i := range out {
		for _, t := range []*term{&out[i].x, &out[i].y} {
			if t.e == nil || slices.Contains(mine, n.plain(t.e)) {
				continue
			}
			if k, ok := n.constantOf(*t); ok {
				*t = term{k: k}
			}
		}
	}
	return out
}

// copied are the variables that hold what this one does by being nothing but a
// copy of it, or of what it is a copy of, before the place.
func (n *neutraliser) copied(v *types.Var, at token.Pos) []*types.Var {
	group := []*types.Var{v}
	for i := 0; i < len(group); i++ {
		for _, other := range n.copiesNear(group[i], at) {
			if !slices.Contains(group, other) && n.visibleAt(other, at) && n.ofTests(other) {
				group = append(group, other)
			}
		}
	}
	return group[1:]
}

// copiesNear are what the variable is only ever a copy of, and its copies that are
// nothing else.
func (n *neutraliser) copiesNear(v *types.Var, at token.Pos) []*types.Var {
	var near []*types.Var
	if from := n.soleSource(v, at); from != nil {
		near = append(near, from)
	}
	for _, to := range n.copies[n.key(v)] {
		if n.soleSource(to, at) != nil {
			near = append(near, to)
		}
	}
	return near
}

// soleSource is the variable that to is only ever a copy of, nil when there is
// none or it is written to between that and the place.
func (n *neutraliser) soleSource(to *types.Var, at token.Pos) *types.Var {
	g := n.given[n.key(to)]
	if g == nil || !g.declared || g.open || g.times != 1 || len(g.copies) != 1 {
		return nil
	}
	if n.writtenBetween(g.copies, to.Pos(), at) {
		return nil
	}
	return g.copies[0]
}

// before are the statements that ran on the way to where the stack ends, in
// order, in its function.
func before(stack []ast.Node) []ast.Stmt {
	var out []ast.Stmt
	for i := len(stack) - 1; i > 0 && !isFunction(stack[i]); i-- {
		if at, ok := stack[i].(ast.Stmt); ok && inList(stack[:i+1]) && !isClause(at) {
			list := listOf(stack[i-1])
			out = append(slices.Clone(list[:slices.Index(list, at)]), out...)
		}
	}
	return out
}

// sameAs are the variables that hold what v does at the place after these
// statements: those copied from it or into it by them and written to since by
// nothing else (`count = n` before the check of n), and the copies of it that are
// never anything else.
func (n *neutraliser) sameAs(v *types.Var, ran []ast.Stmt, at token.Pos) []*types.Var {
	same := alikeness{class: map[*types.Var]int{}}
	for _, s := range ran {
		if names, from := copiesIn(s); names != nil {
			n.copyAlike(&same, names, from)
			continue
		}
		writes := n.writesOf(s)
		for _, other := range slices.Collect(maps.Keys(same.class)) {
			if writes[n.key(other)] {
				same.apart(other)
			}
		}
	}
	out := n.copied(v, at)
	for _, other := range same.with(v) {
		if !slices.Contains(out, other) && n.visibleAt(other, at) {
			out = append(out, other)
		}
	}
	slices.SortFunc(out, func(a, b *types.Var) int { return int(a.Pos() - b.Pos()) })
	return out
}

// alikeness numbers the variables, those that hold the same by one number.
type alikeness struct {
	class map[*types.Var]int
	count int
}

// with are the others that hold what v does.
func (a *alikeness) with(v *types.Var) []*types.Var {
	var out []*types.Var
	for other, is := range a.class {
		if other != v && a.class[v] == is {
			out = append(out, other)
		}
	}
	return out
}

func (a *alikeness) of(v *types.Var) int {
	if a.class[v] == 0 {
		a.apart(v)
	}
	return a.class[v]
}

// apart has the variable hold what no other does.
func (a *alikeness) apart(v *types.Var) {
	a.count++
	a.class[v] = a.count
}

// copyAlike is a statement that gives each name one value.
func (n *neutraliser) copyAlike(same *alikeness, names, from []ast.Expr) {
	given := make([]int, len(names))
	for i := range names {
		if source := n.plain(from[i]); source != nil {
			given[i] = same.of(source)
		}
	}
	for i, to := range names {
		v := n.plain(to)
		if v != nil && given[i] != 0 {
			same.class[v] = given[i]
			continue
		}
		if v == nil {
			v = n.root(to)
		}
		if v != nil {
			same.apart(v)
		}
	}
}

// writtenBy is the statement after which v is what it is where the stack ends:
// the last one before it, in its function, that writes to v. place is the stack
// to that statement. sure says that the end of the stack is come to from there
// whenever it runs: the two are of one list, with no leaving between them.
func (n *neutraliser) writtenBy(v *types.Var, stack []ast.Node) (by ast.Stmt, place []ast.Node, sure bool) {
	sure = true
	for at := len(stack) - 1; at > 0 && !isFunction(stack[at]); at-- {
		last, comes := n.writerBefore(v, stack[:at+1])
		sure = sure && comes && !isClause(stack[at])
		if last == nil {
			continue
		}
		if runsLater(last) {
			break
		}
		return last, append(slices.Clone(stack[:at]), last), sure
	}
	return nil, nil, false
}

// writerBefore is lastWriter for the statements of the list before the one at the end
// of the stack. comes is false when none of them writes to v, as the statement around
// may not run its inside, and true when the end is of no list.
func (n *neutraliser) writerBefore(v *types.Var, stack []ast.Node) (last ast.Stmt, comes bool) {
	end := stack[len(stack)-1]
	if !inList(stack) || isClause(end) {
		return nil, true
	}
	list := listOf(stack[len(stack)-2])
	last, comes = n.lastWriter(v, list[:slices.Index(list, end.(ast.Stmt))])
	return last, comes && last != nil
}

// runsLater: what the statement does is not done when the next one runs, or there is
// none.
func runsLater(s ast.Stmt) bool {
	switch s.(type) {
	case *ast.GoStmt, *ast.DeferStmt, *ast.ReturnStmt:
		return true
	}
	return false
}

// lastWriter is the last of the statements that writes to v, and whether what
// follows it goes through to the end.
func (n *neutraliser) lastWriter(v *types.Var, list []ast.Stmt) (last ast.Stmt, comes bool) {
	comes = true
	for _, s := range slices.Backward(list) {
		if n.writesOf(s)[n.key(v)] || declares(s, v.Name()) {
			return s, comes
		}
		comes = comes && (n.checkOf(s) != nil || !mayLeave(s))
	}
	return nil, comes
}

// isClause: the statement is a way of a switch or a select, which the ones beside
// it do not run before.
func isClause(node ast.Node) bool {
	switch node.(type) {
	case *ast.CaseClause, *ast.CommClause:
		return true
	}
	return false
}

// declares: the statement is a `var` of the name.
func declares(s ast.Stmt, name string) bool {
	d, ok := s.(*ast.DeclStmt)
	if !ok {
		return false
	}
	decl, ok := d.Decl.(*ast.GenDecl)
	return ok && decl.Tok == token.VAR && slices.ContainsFunc(decl.Specs, func(spec ast.Spec) bool {
		return slices.ContainsFunc(spec.(*ast.ValueSpec).Names, func(id *ast.Ident) bool { return id.Name == name })
	})
}

// settleEarly gives the variable its value right after the statement that last
// wrote it, so that all that is made of it before the check is made of that value
// too. companions is what the check puts in doubt: when the value was another,
// what that statement wrote with it is. Where the check is not sure to be come to from there, it is given only in a
// run after one that came to it (reached, the name of the check), which the call
// returned says.
func (n *neutraliser) settleEarly(s settlement, test, reached string, companions keys, stack []ast.Node, maybe bool) (later bool) {
	v := n.plain(s.of)
	if v == nil {
		return false
	}
	by, place, sure := n.writtenBy(v, stack)
	if by == nil {
		return false
	}
	sure = sure && !maybe // another case may be taken first
	numbers := keys{n.key(v)}
	others := n.sameAs(v, append(before(place), by), by.End())
	for _, other := range others {
		numbers.add(n.key(other))
	}
	// What is made of it later says for itself.
	with := n.writesOf(by)
	companions = slices.DeleteFunc(slices.Clone(companions), func(key string) bool { return !with[key] || slices.Contains(numbers, key) })
	for _, to := range append([]*types.Var{v}, others...) {
		call := "AloneEarly(" + test
		if !sure {
			call = fmt.Sprintf("AloneLater(%s, %q", test, reached)
		}
		say := fmt.Sprintf("%s.%s, %s, []int{%s}, %s)", runtimeOf, call,
			assigning(to.Name(), s.value), n.numbersOf(keys{n.key(to)}), n.numbersOf(companions))
		n.insert(by.End(), "; "+strings.Replace(say, ", )", ")", 1))
	}
	return !sure
}

// copiesIn are the names and values of a statement that gives one to each name,
// nil for any other.
func copiesIn(s ast.Node) (names, from []ast.Expr) {
	switch s := s.(type) {
	case *ast.AssignStmt:
		if len(s.Lhs) == len(s.Rhs) && (s.Tok == token.ASSIGN || s.Tok == token.DEFINE) {
			return s.Lhs, s.Rhs
		}
	case *ast.DeclStmt:
		return copiesInDeclaration(s.Decl.(*ast.GenDecl))
	}
	return nil, nil
}

func copiesInDeclaration(decl *ast.GenDecl) (names, from []ast.Expr) {
	if decl.Tok != token.VAR || len(decl.Specs) != 1 {
		return nil, nil
	}
	spec := decl.Specs[0].(*ast.ValueSpec)
	if len(spec.Names) != len(spec.Values) {
		return nil, nil
	}
	for _, name := range spec.Names {
		names = append(names, name)
	}
	return names, spec.Values
}

// noteGivenOnly notes the parameters that no call gives a variable, so that a
// value written to one is not one to say to the caller (settledBy).
func (n *neutraliser) noteGivenOnly(node ast.Node, _ []ast.Node) {
	call, ok := node.(*ast.CallExpr)
	if !ok {
		return
	}
	params := n.params[n.called(call)]
	for i, arg := range call.Args {
		if p := paramOf(params, i); p != "" {
			arg = ast.Unparen(arg)
			if address, ok := arg.(*ast.UnaryExpr); ok && address.Op == token.AND {
				arg = address.X
			}
			if n.assignable(arg) {
				n.passed[p] = true
			}
		}
	}
}

// ownParameter: the variable is a parameter that no call gives a variable.
func (n *neutraliser) ownParameter(v *types.Var) bool {
	return n.parameters[n.key(v)] && !n.passed[n.key(v)]
}

// noteCopies notes the variables that are copies of others.
func (n *neutraliser) noteCopies(node ast.Node, _ []ast.Node) {
	var names []ast.Expr
	var from []ast.Expr
	switch node := node.(type) {
	case *ast.AssignStmt:
		names, from = node.Lhs, node.Rhs
	case *ast.ValueSpec:
		for _, name := range node.Names {
			names = append(names, name)
		}
		from = node.Values
	}
	if len(names) != len(from) {
		return
	}
	for i, to := range names {
		if v, of := n.plain(to), n.plain(from[i]); v != nil && of != nil {
			n.copies[n.key(of)] = append(n.copies[n.key(of)], v)
		}
	}
}

// visibleAt: the variable's name means it at that place.
func (n *neutraliser) visibleAt(v *types.Var, at token.Pos) bool {
	in := n.pkg.Scope().Innermost(at)
	if in == nil {
		return false
	}
	_, found := in.LookupParent(v.Name(), at)
	return found == v
}

// numbersFor are the keys that a settled variable goes by, which are what of the
// doubts of a check it takes away. A field's are its variable's too: a read of
// the field asks for that one.
func (n *neutraliser) numbersFor(of ast.Expr) keys {
	on := n.writtenKeys(of)
	if sel, ok := of.(*ast.SelectorExpr); ok && n.info.Selections[sel] != nil {
		on.add(n.fieldReads(n.structOf(sel.X), n.info.Selections[sel].Obj())...)
		if v := n.root(sel); v != nil {
			on.add(n.key(v))
		}
	}
	return on
}

// assigning is the function that gives the variable or field the value, and says
// whether it was another. It is called only to settle it: a field may be behind a pointer that is nil.
func assigning(name, value string) string {
	return fmt.Sprintf("func() bool { if %s != %s { %s = %s; return true }; return false }", name, value, name, value)
}

// settling is a call around what a check comes to that settles a variable.
type settling struct{ before, after string }

// settledBy are the calls by which a condition of a check settles variables. A
// parameter, and what it points to, is left to the call of its function: in
// doubt, it says so there of what came with the argument (`must(t, err)`).
func (n *neutraliser) settledBy(c *assertion, cond ast.Expr, stack []ast.Node) []settling {
	n.here = n.walked.passageAt(stack[len(stack)-1])
	defer func() { n.here = nil }()
	asked := n.asks(cond, c.want)
	all := slices.Clone(asked)
	if by, ok := stack[len(stack)-1].(*ast.IfStmt); ok {
		all = append(all, n.alongside(by, listOf(stack[len(stack)-2]), asked)...)
	}
	// What the other checks ask of other variables is settled where they are.
	named := map[string]bool{}
	for _, e := range sidesOf(asked) {
		named[n.identity(e)] = true
	}
	settlements := slices.DeleteFunc(n.settlements(all), func(s settlement) bool { return !named[n.identity(s.of)] })
	params := n.paramsAround(stack)
	var out []settling
	for _, s := range append(settlements, n.narrowed(cond.Pos(), settlements)...) {
		if root := n.root(s.of); root == nil || slices.Contains(params, n.key(root)) && !n.ownParameter(root) {
			continue
		}
		out = append(out, n.settlingWith(s, c.t, c.doubts, cond, stack)...)
	}
	return out
}

// settlingWith are the calls by which a condition or a tag settles the variable, and
// the ones that are the same, unless a call in it writes to it: then what it was
// before is another matter. The stack ends at the check.
func (n *neutraliser) settlingWith(s settlement, t string, doubts keys, asked ast.Expr, stack []ast.Node) []settling {
	apart := n.writtenIn(asked, s.of)
	call := "AloneSettle(" + t
	reached, from := n.at(stack[len(stack)-1]), stack
	if isClause(stack[len(stack)-1]) {
		from = stack[:len(stack)-2] // the switch
	}
	if !apart && n.settleEarly(s, t, reached, doubts, from, len(from) < len(stack)) {
		call = fmt.Sprintf("AloneReached(%s, %q", t, reached)
	}
	out := []settling{{before: fmt.Sprintf("%s.%s, ", runtimeOf, call),
		after: fmt.Sprintf(", %s, %s)", assigning(s.name, s.value), n.numbersOf(n.numbersFor(s.of)))}}
	if v := n.plain(s.of); v != nil && !apart {
		for _, other := range n.sameAs(v, before(stack), asked.Pos()) {
			out = append(out, settling{before: fmt.Sprintf("%s.AloneSettle(%s, ", runtimeOf, t),
				after: fmt.Sprintf(", %s, %d)", assigning(other.Name(), s.value), n.number(n.key(other)))})
		}
	}
	return out
}

// writtenIn: the code, or a function that it calls, writes to the variable. A call
// that is given its address to read it only does not.
func (n *neutraliser) writtenIn(node ast.Expr, of ast.Expr) bool {
	root := n.root(of)
	if root == nil {
		return false
	}
	mine := func(path string) bool { return rootOf(path) == n.key(root) }
	call, ok := node.(*ast.CallExpr)
	if !ok {
		return slices.ContainsFunc(n.walked.writesIn(node), mine)
	}
	fn, in := n.walked.functionOf(call.Fun)
	if slices.ContainsFunc(n.notOnlyRead(call, fn, in), func(arg ast.Expr) bool { return n.writtenIn(arg, of) }) {
		return true
	}
	if fn == nil {
		return n.writtenIn(call.Fun, of)
	}
	return slices.ContainsFunc(n.walked.writesOutside(pendingWalk{fn, in}), mine)
}

// leftBy gives the variables that a statement writes, by its subtests too, the one
// value that they hold after it on every way on which the tests pass. What the
// source says itself is not said again.
func (n *neutraliser) leftBy(stmt ast.Stmt, stack []ast.Node) {
	if left := n.walked.leftAt(stmt); left != nil && inList(stack) {
		n.here = &passage{came: left, held: left}
		defer func() { n.here = nil }()
		writes := n.walked.writesIn(stmt)
		for _, s := range n.narrowed(stmt.End(), nil) {
			if writes.has(keys{n.key(n.plain(s.of))}) {
				n.insert(stmt.End(), fmt.Sprintf("; %s.AloneLeft(%s, %s)", runtimeOf, assigning(s.name, s.value), n.numbersOf(n.numbersFor(s.of))))
			}
		}
	}
}

// declaration is a function of the test files.
type declaration struct {
	node ast.Node
	in   *packages.Package
}

// notOnlyRead are the arguments of the call but for the addresses that the function
// only reads from.
func (n *neutraliser) notOnlyRead(call *ast.CallExpr, fn ast.Node, in *packages.Package) []ast.Expr {
	into := n.walked.pointers(call, fn, in)
	var out []ast.Expr
	for i, arg := range call.Args {
		if into[i] == "" || len(n.valuesOfKey(into[i]).written) > 0 {
			out = append(out, arg)
		}
	}
	return out
}

// required are the comparisons that a function of the test files asks of what it
// is given, whenever it is called: those of its own checks, and of the functions
// that it always calls, up to where it may leave.
func (n *neutraliser) required(name string, seen map[string]bool) []demand {
	fn, known := n.declarations[name]
	if !known || seen[name] || n.several[name] {
		return nil
	}
	seen[name] = true
	defer delete(seen, name)
	outer, outerPkg := n.info, n.pkg
	n.in(fn.in)
	defer func() { n.info, n.pkg = outer, outerPkg }()
	var out []demand
	for _, s := range bodyOf(fn.node).List {
		asked, ends := n.requiredIn(s, seen)
		out = append(out, givenOnly(asked, func(t term) (term, bool) { return n.asGiven(t, n.params[name], s.Pos()) })...)
		if ends {
			break
		}
	}
	return out
}

// requiredIn is what a statement of a function asks, and whether the function may
// end there.
func (n *neutraliser) requiredIn(s ast.Stmt, seen map[string]bool) (asked []demand, ends bool) {
	switch s := s.(type) {
	case *ast.IfStmt:
		if c := n.checks[n.at(s)]; c != nil && s.Init == nil {
			return n.asks(s.Cond, c.want), n.guards[n.at(s)]
		}
	case *ast.ExprStmt:
		if call, ok := s.X.(*ast.CallExpr); ok {
			asked = n.requiredOf(call, seen)
		}
	}
	return asked, mayLeave(s)
}

// givenOnly are the comparisons whose sides both are there, as they are given.
func givenOnly(asked []demand, given func(term) (term, bool)) []demand {
	var out []demand
	for _, c := range asked {
		x, okX := given(c.x)
		y, okY := given(c.y)
		if okX && okY {
			out = append(out, demand{x: x, y: y, op: c.op})
		}
	}
	return out
}

// asGiven is the side of a comparison as a parameter, false when it is not one, or
// not as it was given.
func (n *neutraliser) asGiven(t term, params []string, before token.Pos) (term, bool) {
	if t.e == nil {
		return t, true
	}
	e, deref := t.e, false
	if star, ok := e.(*ast.StarExpr); ok {
		e, deref = star.X, true
	}
	v := n.plain(e)
	if v == nil {
		return t, false
	}
	i := slices.Index(params, n.key(v))
	// A write through a pointer after the check is one to the caller's.
	if i < 0 || slices.ContainsFunc(n.valuesOf(v).written, func(p token.Pos) bool { return deref || p < before }) {
		return t, false
	}
	return term{param: i + 1, deref: deref}, true
}

// requiredOf is what the function that is called asks of the call's arguments.
func (n *neutraliser) requiredOf(call *ast.CallExpr, seen map[string]bool) []demand {
	if call.Ellipsis.IsValid() {
		return nil
	}
	return givenOnly(n.required(n.called(call), seen), func(t term) (term, bool) {
		switch {
		case t.param == 0:
			return t, true
		case t.param > len(call.Args):
			return t, false
		case !t.deref:
			return n.term(call.Args[t.param-1]), true
		}
		address, ok := ast.Unparen(call.Args[t.param-1]).(*ast.UnaryExpr)
		if !ok || address.Op != token.AND {
			return t, false
		}
		return n.term(address.X), true
	})
}

// settleTag has a switch on a variable take no case that fails a subtest, where
// only one value takes none: `default:` beside `case 0:`, or `case -1:` for a
// variable that is given -1 and 0. What the switch looked at is in doubt then, but
// for the variable.
func (n *neutraliser) settleTag(s *ast.SwitchStmt, stack []ast.Node) {
	fails, asked := n.asksOfTag(s)
	if fails == nil {
		return
	}
	n.here = n.walked.passageAt(s)
	defer func() { n.here = nil }()
	home := n.home(stack)
	doubts := n.lookedAt(s.Tag, home, s.Tag.Pos())
	doubts.add(n.alike(doubts, home, s, stack)...)
	t := n.textAt(fails, s.Tag.Pos())
	settlements, params := n.settlements(asked), n.paramsAround(stack)
	n.settleBesideTag(s, n.narrowed(s.Tag.Pos(), settlements), params, t, doubts, stack)
	for _, settled := range settlements {
		root := n.root(settled.of)
		if ast.Unparen(s.Tag) != settled.of || root == nil || slices.Contains(params, n.key(root)) {
			continue
		}
		reached := n.at(s)
		n.settleEarly(settled, t, reached, doubts, stack, false)
		n.around(s.Tag, fmt.Sprintf("%s.AloneTag(%s, %q, ", runtimeOf, t, reached),
			strings.TrimSuffix(fmt.Sprintf(", %s, %s, []int{%s}, %s", assigning(settled.name, settled.value), settled.value,
				n.numbersOf(n.numbersFor(settled.of)), n.numbersOf(doubts)), ", ")+")")
	}
}

// textAt is the test that fails as it is named at the place, nil in Go where it has
// no name.
func (n *neutraliser) textAt(fails ast.Expr, at token.Pos) string {
	if fails == theRunning || !n.visible(fails, at) {
		return "nil"
	}
	return n.text(fails)
}

// settleBesideTag settles the variables that have one value on the ways past the
// switch, beside the one that it is on.
func (n *neutraliser) settleBesideTag(s *ast.SwitchStmt, others []settlement, params []string, t string, doubts keys, stack []ast.Node) {
	for _, other := range others {
		v := n.plain(other.of)
		if slices.Contains(params, n.key(v)) && !n.ownParameter(v) || n.plain(s.Tag) == v {
			continue
		}
		for _, call := range n.settlingWith(other, t, doubts, s.Tag, stack) {
			n.around(s.Tag, call.before, call.after)
		}
	}
}

// asksOfTag is what a clause of the switch fails, nil when none does, and the
// comparisons of the tag that hold when none of those clauses is taken.
func (n *neutraliser) asksOfTag(s *ast.SwitchStmt) (fails ast.Expr, asked []demand) {
	var passing, failing []ast.Expr
	byDefault := false
	for _, clause := range s.Body.List {
		clause := clause.(*ast.CaseClause)
		if slices.ContainsFunc(clause.Body, isFallthrough) {
			return nil, nil
		}
		t := n.fails(clause.Body)
		if t == nil {
			passing = append(passing, clause.List...)
			continue
		}
		fails, byDefault = t, byDefault || clause.List == nil
		failing = append(failing, clause.List...)
	}
	if !byDefault {
		return fails, n.tagged(s.Tag, token.NEQ, failing)
	}
	if len(passing) != 1 {
		return fails, nil
	}
	return fails, n.tagged(s.Tag, token.EQL, passing)
}

// tagged are the comparisons of the tag with each of the values.
func (n *neutraliser) tagged(tag ast.Expr, op token.Token, values []ast.Expr) []demand {
	asked := make([]demand, len(values))
	for i, value := range values {
		asked[i] = demand{x: n.term(tag), y: n.term(value), op: op}
	}
	return asked
}

func isFallthrough(s ast.Stmt) bool {
	b, ok := s.(*ast.BranchStmt)
	return ok && b.Tok == token.FALLTHROUGH
}

// settleArguments gives variables that a call passes to a helper the values that
// its checks leave them, once the statement of the call is done: the checks have
// put in doubt what they looked at, and what came with it.
func (n *neutraliser) settleArguments(call *ast.CallExpr, stack []ast.Node) {
	at := statementAround(stack)
	if at < 0 {
		return
	}
	if fn, _ := n.walked.functionOf(call.Fun); fn != nil {
		n.here = n.walked.passageAt(stack[at])
		defer func() { n.here = nil }()
	}
	settlements := n.settlements(n.requiredOf(call, map[string]bool{}))
	settlements = append(settlements, n.narrowed(call.Pos(), settlements)...)
	t := "nil"
	if i := slices.IndexFunc(call.Args, n.testing); i >= 0 {
		t = n.text(call.Args[i])
	}
	writes := n.writesOf(stack[at])
	for _, s := range settlements {
		root := n.root(s.of)
		// What the statement itself sets is as it leaves it.
		if root == nil || writes[n.key(root)] && n.assigns(stack[at], root) {
			continue
		}
		n.settleArgument(call, s, t, stack[:at+1])
	}
}

// statementAround is the place in the stack of the statement of a list that its
// end is part of, -1 when a function literal is between, or the statement is
// another than an expression, an assignment or a declaration.
func statementAround(stack []ast.Node) int {
	at := len(stack) - 1
	for at > 0 && !inList(stack[:at+1]) {
		if _, literal := stack[at].(*ast.FuncLit); literal {
			return -1
		}
		at--
	}
	switch stack[at].(type) {
	case *ast.ExprStmt, *ast.AssignStmt, *ast.DeclStmt:
		return at
	}
	return -1
}

// assigns: the statement is an assignment to the variable.
func (n *neutraliser) assigns(stmt ast.Node, v *types.Var) bool {
	a, ok := stmt.(*ast.AssignStmt)
	return ok && slices.ContainsFunc(a.Lhs, func(e ast.Expr) bool { return n.root(e) == v })
}

// settleArgument settles one variable after the statement at the end of the stack.
func (n *neutraliser) settleArgument(call *ast.CallExpr, s settlement, t string, stack []ast.Node) {
	stmt := stack[len(stack)-1]
	companions := n.lookedAt(s.of, n.home(stack), call.Pos())
	companions.add(n.alike(companions, n.home(stack), stmt, stack)...)
	reached := n.at(call)
	after, apart := "AloneSettle("+t+", true", n.writtenIn(call, s.of)
	if !apart && n.settleEarly(s, t, reached, companions, stack, false) {
		after = fmt.Sprintf("AloneReached(%s, %q, true", t, reached)
	}
	doubted := n.doubted(n.writtenKeys(s.of))
	settle := func(name string, numbers keys) {
		n.insert(stmt.End(), fmt.Sprintf("; if %s { %s.%s, %s, %s) }",
			doubted, runtimeOf, after, assigning(name, s.value), n.numbersOf(numbers)))
	}
	if v := n.plain(s.of); v != nil && !apart {
		for _, other := range n.sameAs(v, before(stack), call.Pos()) {
			settle(other.Name(), keys{n.key(other)})
		}
	}
	settle(s.name, n.numbersFor(s.of))
}
