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
	// The body of a test function is the parent's own setup; any other function
	// may be a subtest's.
	inner := slices.ContainsFunc(stack, func(around ast.Node) bool {
		switch fn := around.(type) {
		case *ast.FuncLit:
			return true
		case *ast.FuncDecl:
			return !strings.HasPrefix(fn.Name.Name, "Test")
		}
		return false
	})
	open := func(e ast.Expr) {
		if e != nil {
			if v := n.root(e); v != nil {
				g := n.valuesOf(v)
				g.open, g.inner, g.written = true, g.inner || inner, append(g.written, e.Pos())
			}
			if field := n.target(e); field != nil && field.IsField() {
				n.valuesOf(field).inner = n.valuesOf(field).inner || inner
			}
		}
	}
	switch node := node.(type) {
	case *ast.AssignStmt:
		for i, to := range node.Lhs {
			v := n.plain(to)
			if v == nil {
				open(to)
				continue
			}
			var from ast.Expr
			if len(node.Lhs) == len(node.Rhs) && (node.Tok == token.ASSIGN || node.Tok == token.DEFINE) {
				from = node.Rhs[i]
			}
			if id, ok := to.(*ast.Ident); ok && n.info.Defs[id] != nil {
				n.valuesOf(v).declared, n.valuesOf(v).declaredInner = true, inner
			} else {
				n.valuesOf(v).written = append(n.valuesOf(v).written, to.Pos())
				n.valuesOf(v).inner = n.valuesOf(v).inner || inner
			}
			n.give(v, from)
		}
	case *ast.ValueSpec:
		for i, name := range node.Names {
			v := n.plain(name)
			if v == nil {
				continue
			}
			n.valuesOf(v).declared, n.valuesOf(v).declaredInner = true, inner
			switch {
			case len(node.Values) == len(node.Names):
				n.give(v, node.Values[i])
			case len(node.Values) > 0:
				n.give(v, nil)
			default:
				n.valuesOf(v).times++
				if zero := zeroOf(v.Type()); zero != nil {
					n.valuesOf(v).constants = append(n.valuesOf(v).constants, zero)
				} else {
					n.valuesOf(v).open = true
				}
			}
		}
	case *ast.IncDecStmt:
		open(node.X)
	case *ast.RangeStmt:
		open(node.Key)
		open(node.Value)
	case *ast.UnaryExpr:
		if node.Op == token.AND {
			open(node.X)
		}
	case *ast.CallExpr:
		if sel, ok := node.Fun.(*ast.SelectorExpr); ok && n.byPointer(sel) {
			open(sel.X)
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
	g := n.given[n.key(v)]
	if g == nil || !g.declared || g.open || v.Exported() && v.Parent() == v.Pkg().Scope() {
		return nil, false
	}
	seen[v] = true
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
		if compares(x.Op) {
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
	}
	if !n.plainBool(e) || n.info.Types[e].Value != nil {
		return nil
	}
	return []demand{{x: n.term(e), y: term{k: constant.MakeBool(is)}, op: token.EQL}}
}

// emptied: `len(of) op k` leaves nothing in a slice, a map or a string.
func (n *neutraliser) emptied(length ast.Expr, op token.Token, limit ast.Expr) (demand, bool) {
	call, ok := ast.Unparen(length).(*ast.CallExpr)
	k := n.info.Types[limit].Value
	if !ok || k == nil || len(call.Args) != 1 {
		return demand{}, false
	}
	name, ok := ast.Unparen(call.Fun).(*ast.Ident)
	if !ok || n.info.ObjectOf(name) != types.Universe.Lookup("len") {
		return demand{}, false
	}
	nothing := int64(0)
	if op == token.LSS {
		nothing = 1
	}
	if op != token.EQL && op != token.LEQ && op != token.LSS || !constant.Compare(k, token.EQL, constant.MakeInt64(nothing)) {
		return demand{}, false
	}
	d := demand{x: n.term(call.Args[0]), op: token.EQL}
	switch t := n.info.TypeOf(call.Args[0]).Underlying().(type) {
	case *types.Slice, *types.Map:
		return d, true
	case *types.Basic:
		d.y = term{k: constant.MakeString("")}
		return d, t.Info()&types.IsString != 0
	}
	return demand{}, false
}

// certain: the condition comes to is whatever the subtests did, being made of
// constants and of variables that never hold but one value.
func (n *neutraliser) certain(e ast.Expr, is bool) bool {
	if k := n.info.Types[e].Value; k != nil {
		return k.Kind() == constant.Bool && constant.BoolVal(k) == is
	}
	switch x := e.(type) {
	case *ast.ParenExpr:
		return n.certain(x.X, is)
	case *ast.UnaryExpr:
		return x.Op == token.NOT && n.certain(x.X, !is)
	case *ast.BinaryExpr:
		if logical(x.Op) {
			if (x.Op == token.LAND) == is {
				return n.certain(x.X, is) && n.certain(x.Y, is)
			}
			return n.certain(x.X, is) || n.certain(x.Y, is)
		}
		a, okA := n.constantOf(n.term(x.X))
		b, okB := n.constantOf(n.term(x.Y))
		return compares(x.Op) && okA && okB && a != nil && b != nil && constant.Compare(a, x.Op, b) == is
	case *ast.Ident:
		k, ok := n.constantOf(n.term(x))
		return ok && k != nil && k.Kind() == constant.Bool && constant.BoolVal(k) == is
	}
	return false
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
	switch x := e.(type) {
	case *ast.Ident:
		v := n.plain(x)
		return v != nil && !n.testing(x) && n.tests[n.fset.Position(v.Pos()).Filename]
	case *ast.ParenExpr:
		return n.assignable(x.X)
	case *ast.StarExpr:
		return n.walked != nil && n.walked.pathOf(x) != "" && n.assignable(x.X)
	case *ast.SelectorExpr:
		s := n.info.Selections[x]
		return s != nil && s.Kind() == types.FieldVal && n.assignable(x.X)
	}
	return false
}

// settleable: a subtest, or a helper, may have been the one to give the variable
// or the field its value.
func (n *neutraliser) settleable(e ast.Expr) bool {
	v := n.target(e)
	if v == nil {
		return false
	}
	of := func(v *types.Var) bool {
		g := n.given[n.key(v)]
		return g != nil && (g.inner || g.declaredInner) || n.ownParameter(v)
	}
	if of(v) {
		return true
	}
	root := n.root(e)
	return v.IsField() && root != nil && n.given[n.key(root)] != nil && n.given[n.key(root)].declaredInner
}

// constantOf is the value of a side that is a constant, or a variable that can
// hold but one at the check in hand.
func (n *neutraliser) constantOf(t term) (constant.Value, bool) {
	if t.e == nil {
		return t.k, true
	}
	if n.here != nil {
		path := n.walked.pathOf(t.e)
		if path == "" || n.here.came == nil {
			return nil, false
		}
		set := n.walked.holds(n.here.came, path, n.info.TypeOf(t.e)).set
		switch {
		case len(set) != 1:
			return nil, false
		case set[0] == nothing:
			return nil, true
		}
		return set[0], true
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

// settlements are the variables that the comparisons leave one value each. Two
// that bound the same variable do so together.
func (n *neutraliser) settlements(asked []demand) []settlement {
	type target struct {
		of     ast.Expr
		bounds []bound
	}
	var order []string
	targets := map[string]*target{}
	add := func(of term, op token.Token, other term) bool {
		if of.e == nil || !n.assignable(of.e) || !n.settleable(of.e) {
			return false
		}
		k, constantly := n.constantOf(other)
		if !constantly {
			return false
		}
		id := n.identity(of.e)
		if targets[id] == nil {
			targets[id] = &target{of: of.e}
			order = append(order, id)
		}
		targets[id].bounds = append(targets[id].bounds, bound{op, k})
		return true
	}
	for _, c := range asked {
		// The side that is not a constant is the one to settle: `want != got`.
		x, y, op := c.x, c.y, c.op
		if _, constantly := n.constantOf(x); constantly {
			x, y, op = y, x, mirrored(op)
		}
		if !add(x, op, y) {
			add(y, mirrored(op), x)
		}
	}
	var out []settlement
	for _, id := range order {
		t := targets[id]
		if value, ok := n.determined(t.of, t.bounds); ok {
			out = append(out, settlement{t.of, n.text(t.of), value})
		}
	}
	return out
}

// narrowed are the variables that have one value where the check in hand holds
// though they are given more, whether it asks for them or not: `n, ok = 0, true` is
// the only way to ok, so n is 0 as well. They are named at the place.
func (n *neutraliser) narrowed(at token.Pos, but []settlement) []settlement {
	if n.here == nil || n.here.held == nil {
		return nil
	}
	in := n.pkg.Scope().Innermost(at)
	if in == nil {
		return nil
	}
	var out []settlement
	for _, key := range slices.Sorted(maps.Keys(n.here.held.vals)) {
		v := n.walked.vars[key]
		if v == nil || len(n.here.held.vals[key].set) != 1 || !n.tests[n.fset.Position(v.Pos()).Filename] {
			continue
		}
		if ever, closed := n.closedSet(v, map[*types.Var]bool{}); closed && len(ever) == 1 {
			continue
		}
		_, found := in.LookupParent(v.Name(), at)
		is, ok := found.(*types.Var)
		if !ok || n.key(is) != key {
			continue
		}
		name := &ast.Ident{NamePos: at, Name: v.Name()}
		n.info.Uses[name] = is
		asked := slices.ContainsFunc(but, func(s settlement) bool { w := n.plain(s.of); return w != nil && n.key(w) == key })
		if value, ok := n.determined(name, nil); ok && !asked && n.settleable(name) {
			out = append(out, settlement{name, v.Name(), value})
		}
	}
	return out
}

// determined is the one value that the bounds leave the variable.
func (n *neutraliser) determined(of ast.Expr, bounds []bound) (string, bool) {
	kind := n.info.TypeOf(of).Underlying()
	if path := n.walked.pathOf(of); n.here != nil && n.here.held != nil && path != "" {
		if set := n.walked.holds(n.here.held, path, nil).set; len(set) == 1 && set[0] == nothing {
			return "nil", true
		}
	}
	if slices.ContainsFunc(bounds, func(b bound) bool { return b.k == nil }) {
		switch kind.(type) {
		case *types.Pointer, *types.Interface, *types.Slice, *types.Map, *types.Chan, *types.Signature:
			if _, parameter := n.info.TypeOf(of).(*types.TypeParam); !parameter &&
				!slices.ContainsFunc(bounds, func(b bound) bool { return b.k != nil || b.op != token.EQL }) {
				return "nil", true
			}
		}
		return "", false
	}
	basic, ok := kind.(*types.Basic)
	if !ok {
		return "", false
	}
	holds := func(k constant.Value) bool {
		return !slices.ContainsFunc(bounds, func(b bound) bool { return !constant.Compare(k, b.op, b.k) })
	}
	var candidates []constant.Value
	var set []constant.Value
	closed := false
	if n.here != nil {
		if n.here.held == nil {
			return "", false // the check cannot hold
		}
		if path := n.walked.pathOf(of); path != "" {
			left := n.walked.holds(n.here.held, path, n.info.TypeOf(of))
			set, closed = left.set, left.set != nil
			for _, b := range left.bounds {
				if b.k != nothing {
					bounds = append(slices.Clone(bounds), b)
				}
			}
		}
	} else if v := n.plain(of); v != nil {
		set, closed = n.closedSet(v, map[*types.Var]bool{})
	}
	switch {
	case closed:
		candidates = set
	case basic.Info()&types.IsBoolean != 0:
		candidates = []constant.Value{constant.MakeBool(false), constant.MakeBool(true)}
	default:
		for _, b := range bounds {
			if b.op == token.EQL {
				candidates = append(candidates, b.k)
			}
		}
		if len(candidates) == 0 && basic.Info()&types.IsInteger != 0 {
			candidates = between(bounds, basic.Info()&types.IsUnsigned != 0)
		}
	}
	var found constant.Value
	for _, k := range candidates {
		if !holds(k) {
			continue
		}
		if found != nil && !constant.Compare(found, token.EQL, k) {
			return "", false
		}
		found = k
	}
	if found == nil {
		return "", false
	}
	return literal(found, basic)
}

// between are the whole numbers from the lower bounds to the upper ones, when
// they are few.
func between(bounds []bound, unsigned bool) []constant.Value {
	one := constant.MakeInt64(1)
	var low, high constant.Value
	if unsigned {
		low = constant.MakeInt64(0)
	}
	for _, b := range bounds {
		k := constant.ToInt(b.k)
		if k.Kind() != constant.Int {
			return nil
		}
		switch b.op {
		case token.GTR:
			k = constant.BinaryOp(k, token.ADD, one)
		case token.LSS:
			k = constant.BinaryOp(k, token.SUB, one)
		}
		if (b.op == token.GTR || b.op == token.GEQ) && (low == nil || constant.Compare(k, token.GTR, low)) {
			low = k
		}
		if (b.op == token.LSS || b.op == token.LEQ) && (high == nil || constant.Compare(k, token.LSS, high)) {
			high = k
		}
	}
	if low == nil || high == nil {
		return nil
	}
	var out []constant.Value
	for k := low; constant.Compare(k, token.LEQ, high); k = constant.BinaryOp(k, token.ADD, one) {
		if len(out) > len(bounds) {
			return nil // more than the other bounds can leave out
		}
		out = append(out, k)
	}
	return out
}

// literal is the constant as a value of the type, in Go.
func literal(k constant.Value, of *types.Basic) (string, bool) {
	switch {
	case of.Info()&types.IsBoolean != 0 && k.Kind() == constant.Bool:
		return strconv.FormatBool(constant.BoolVal(k)), true
	case of.Info()&types.IsString != 0 && k.Kind() == constant.String:
		return strconv.Quote(constant.StringVal(k)), true
	case of.Info()&types.IsInteger != 0:
		if whole := constant.ToInt(k); whole.Kind() == constant.Int {
			return whole.ExactString(), true
		}
	case of.Info()&types.IsFloat != 0:
		f, _ := constant.Float64Val(k)
		return strconv.FormatFloat(f, 'g', -1, 64), true
	}
	return "", false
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
	for _, c := range asked {
		for _, t := range []term{c.x, c.y} {
			if t.e != nil && n.plain(t.e) != nil {
				mine = append(mine, n.plain(t.e))
			}
		}
	}
	written := func(from, to token.Pos) bool {
		return slices.ContainsFunc(mine, func(v *types.Var) bool {
			g := n.given[n.key(v)]
			return g != nil && slices.ContainsFunc(g.written, func(p token.Pos) bool { return from < p && p < to })
		})
	}
	var out []demand
	for _, step := range []int{-1, 1} {
		for i := at + step; i >= 0 && i < len(list); i += step {
			other, _ := list[i].(*ast.IfStmt)
			var check *assertion
			if other != nil {
				check = n.checks[n.at(other)]
			}
			if check == nil || n.guards[n.at(other)] {
				if mayLeave(list[i]) {
					break
				}
				continue
			}
			from, to := list[at].End(), other.Pos()
			if step < 0 {
				from, to = other.End(), list[at].Pos()
			}
			if written(from, to) {
				break
			}
			out = append(out, n.asksThere(other, check.want, mine)...)
		}
	}
	return out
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
	// sole: the variable that to is only ever a copy of.
	sole := func(to *types.Var) *types.Var {
		g := n.given[n.key(to)]
		if g == nil || !g.declared || g.open || g.times != 1 || len(g.copies) != 1 {
			return nil
		}
		from := g.copies[0]
		if f := n.given[n.key(from)]; f != nil && slices.ContainsFunc(f.written, func(p token.Pos) bool { return to.Pos() < p && p < at }) {
			return nil // what it was copied from is written to since
		}
		return from
	}
	group := []*types.Var{v}
	for i := 0; i < len(group); i++ {
		near := []*types.Var{}
		if from := sole(group[i]); from != nil {
			near = append(near, from)
		}
		for _, to := range n.copies[n.key(group[i])] {
			if sole(to) != nil {
				near = append(near, to)
			}
		}
		for _, other := range near {
			if !slices.Contains(group, other) && n.visibleAt(other, at) && n.tests[n.fset.Position(other.Pos()).Filename] {
				group = append(group, other)
			}
		}
	}
	return group[1:]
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
	class, classes := map[*types.Var]int{}, 0
	of := func(v *types.Var) int {
		if class[v] == 0 {
			classes++
			class[v] = classes
		}
		return class[v]
	}
	alone := func(v *types.Var) {
		classes++
		class[v] = classes
	}
	for _, s := range ran {
		names, from := copiesIn(s)
		if names == nil {
			for _, other := range slices.Collect(maps.Keys(class)) {
				if n.writesOf(s)[n.key(other)] {
					alone(other)
				}
			}
			continue
		}
		given := make([]int, len(names))
		for i := range names {
			if source := n.plain(from[i]); source != nil {
				given[i] = of(source)
			}
		}
		for i, to := range names {
			switch a := n.plain(to); {
			case a == nil:
				if root := n.root(to); root != nil {
					alone(root)
				}
			case given[i] != 0:
				class[a] = given[i]
			default:
				alone(a)
			}
		}
	}
	out := n.copied(v, at)
	for other, is := range class {
		if other != v && class[v] == is && !slices.Contains(out, other) && n.visibleAt(other, at) {
			out = append(out, other)
		}
	}
	slices.SortFunc(out, func(a, b *types.Var) int { return int(a.Pos() - b.Pos()) })
	return out
}

// writtenBy is the statement after which v is what it is where the stack ends:
// the last one before it, in its function, that writes to v. place is the stack
// to that statement. sure says that the end of the stack is come to from there
// whenever it runs: the two are of one list, with no leaving between them.
func (n *neutraliser) writtenBy(v *types.Var, stack []ast.Node) (by ast.Stmt, place []ast.Node, sure bool) {
	sure = true
	for at := len(stack) - 1; at > 0 && !isFunction(stack[at]); at-- {
		if !inList(stack[:at+1]) || isClause(stack[at]) {
			sure = sure && !isClause(stack[at])
			continue
		}
		list := listOf(stack[at-1])
		for i := slices.Index(list, stack[at].(ast.Stmt)) - 1; i >= 0; i-- {
			if n.writesOf(list[i])[n.key(v)] || declares(list[i], v.Name()) {
				switch list[i].(type) {
				case *ast.GoStmt, *ast.DeferStmt, *ast.ReturnStmt:
					return nil, nil, false
				}
				return list[i], append(slices.Clone(stack[:at]), list[i]), sure
			}
			other, ok := list[i].(*ast.IfStmt)
			sure = sure && (ok && n.checks[n.at(other)] != nil && !n.guards[n.at(other)] || !mayLeave(list[i]))
		}
		sure = false // an outer list: the statement around may not run its inside
	}
	return nil, nil, false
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
		if decl, ok := s.Decl.(*ast.GenDecl); ok && decl.Tok == token.VAR && len(decl.Specs) == 1 {
			spec := decl.Specs[0].(*ast.ValueSpec)
			if len(spec.Names) == len(spec.Values) {
				for _, name := range spec.Names {
					names = append(names, name)
				}
				return names, spec.Values
			}
		}
	}
	return nil, nil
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
	if at := len(stack) - 1; at > 0 {
		if by, ok := stack[at].(*ast.IfStmt); ok {
			all = append(all, n.alongside(by, listOf(stack[at-1]), asked)...)
		}
	}
	// What the other checks ask of other variables is settled where they are.
	named := map[string]bool{}
	for _, a := range asked {
		for _, t := range []term{a.x, a.y} {
			if t.e != nil {
				named[n.identity(t.e)] = true
			}
		}
	}
	params := n.paramsAround(stack)
	var settlements []settlement
	for _, s := range n.settlements(all) {
		if named[n.identity(s.of)] {
			settlements = append(settlements, s)
		}
	}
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
	if call, ok := node.(*ast.CallExpr); ok && root != nil {
		fn, in := n.walked.functionOf(call.Fun)
		into := n.walked.pointers(call, fn, in)
		for i, arg := range call.Args {
			read := into[i] != "" && len(n.valuesOfKey(into[i]).written) == 0
			if !read && n.writtenIn(arg, of) {
				return true
			}
		}
		return fn == nil && n.writtenIn(call.Fun, of) ||
			fn != nil && slices.ContainsFunc(n.walked.writesOutside(pendingWalk{fn, in}), func(path string) bool { return rootOf(path) == n.key(root) })
	}
	return root != nil && slices.ContainsFunc(n.walked.writesIn(node), func(path string) bool { return rootOf(path) == n.key(root) })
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
	var body *ast.BlockStmt
	switch node := fn.node.(type) {
	case *ast.FuncDecl:
		body = node.Body
	case *ast.FuncLit:
		body = node.Body
	}
	outer, outerPkg := n.info, n.pkg
	n.in(fn.in)
	defer func() { n.info, n.pkg = outer, outerPkg }()
	params := n.params[name]
	var out []demand
	keep := func(asked []demand, before token.Pos) {
		for _, c := range asked {
			// Only what was given, as it was given.
			given := func(t term) (term, bool) {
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
				g := n.given[n.key(v)]
				// A write through a pointer after the check is one to the caller's.
				if i < 0 || g != nil && slices.ContainsFunc(g.written, func(p token.Pos) bool { return deref || p < before }) {
					return t, false
				}
				return term{param: i + 1, deref: deref}, true
			}
			x, okX := given(c.x)
			y, okY := given(c.y)
			if okX && okY {
				out = append(out, demand{x: x, y: y, op: c.op})
			}
		}
	}
	for _, s := range body.List {
		switch s := s.(type) {
		case *ast.IfStmt:
			if c := n.checks[n.at(s)]; c != nil && s.Init == nil {
				keep(n.asks(s.Cond, c.want), s.Pos())
				if n.guards[n.at(s)] {
					return out
				}
				continue
			}
		case *ast.ExprStmt:
			if call, ok := s.X.(*ast.CallExpr); ok {
				keep(n.requiredOf(call, seen), s.Pos())
			}
		}
		if mayLeave(s) {
			break
		}
	}
	return out
}

// requiredOf is what the function that is called asks of the call's arguments.
func (n *neutraliser) requiredOf(call *ast.CallExpr, seen map[string]bool) []demand {
	name := n.called(call)
	if call.Ellipsis.IsValid() {
		return nil
	}
	var out []demand
	for _, c := range n.required(name, seen) {
		given := func(t term) (term, bool) {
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
		}
		x, okX := given(c.x)
		y, okY := given(c.y)
		if okX && okY {
			out = append(out, demand{x: x, y: y, op: c.op})
		}
	}
	return out
}

// settleTag has a switch on a variable take no case that fails a subtest, where
// only one value takes none: `default:` beside `case 0:`, or `case -1:` for a
// variable that is given -1 and 0. What the switch looked at is in doubt then, but
// for the variable.
func (n *neutraliser) settleTag(s *ast.SwitchStmt, stack []ast.Node) {
	var fails ast.Expr // what a failing clause fails
	var passing, failing []ast.Expr
	byDefault := false
	for _, clause := range s.Body.List {
		clause := clause.(*ast.CaseClause)
		if slices.ContainsFunc(clause.Body, isFallthrough) {
			return
		}
		t := n.fails(clause.Body)
		switch {
		case t == nil:
			passing = append(passing, clause.List...)
			continue
		case clause.List == nil:
			byDefault = true
		default:
			failing = append(failing, clause.List...)
		}
		fails = t
	}
	if fails == nil {
		return
	}
	var asked []demand
	switch {
	case byDefault && len(passing) == 1:
		asked = []demand{{x: n.term(s.Tag), y: n.term(passing[0]), op: token.EQL}}
	case !byDefault:
		for _, value := range failing {
			asked = append(asked, demand{x: n.term(s.Tag), y: n.term(value), op: token.NEQ})
		}
	}
	n.here = n.walked.passageAt(s)
	defer func() { n.here = nil }()
	home := n.home(stack)
	doubts := n.lookedAt(s.Tag, home, s.Tag.Pos())
	doubts.add(n.alike(doubts, home, s, stack)...)
	t := "nil"
	if fails != theRunning && n.visible(fails, s.Tag.Pos()) {
		t = n.text(fails)
	}
	settlements, params := n.settlements(asked), n.paramsAround(stack)
	for _, other := range n.narrowed(s.Tag.Pos(), settlements) {
		if v := n.plain(other.of); slices.Contains(params, n.key(v)) && !n.ownParameter(v) || n.plain(s.Tag) == v {
			continue
		}
		for _, call := range n.settlingWith(other, t, doubts, s.Tag, stack) {
			n.around(s.Tag, call.before, call.after)
		}
	}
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

func isFallthrough(s ast.Stmt) bool {
	b, ok := s.(*ast.BranchStmt)
	return ok && b.Tok == token.FALLTHROUGH
}

// settleArguments gives variables that a call passes to a helper the values that
// its checks leave them, once the statement of the call is done: the checks have
// put in doubt what they looked at, and what came with it.
func (n *neutraliser) settleArguments(call *ast.CallExpr, stack []ast.Node) {
	at := len(stack) - 1
	for at > 0 && !inList(stack[:at+1]) {
		if _, literal := stack[at].(*ast.FuncLit); literal {
			return
		}
		at--
	}
	switch stack[at].(type) {
	case *ast.ExprStmt, *ast.AssignStmt, *ast.DeclStmt:
	default:
		return
	}
	if fn, _ := n.walked.functionOf(call.Fun); fn != nil {
		n.here = n.walked.passageAt(stack[at])
		defer func() { n.here = nil }()
	}
	settlements := n.settlements(n.requiredOf(call, map[string]bool{}))
	settlements = append(settlements, n.narrowed(call.Pos(), settlements)...)
	if len(settlements) == 0 {
		return
	}
	t := "nil"
	if i := slices.IndexFunc(call.Args, n.testing); i >= 0 {
		t = n.text(call.Args[i])
	}
	end := stack[at].End()
	writes := n.writesOf(stack[at])
	for _, s := range settlements {
		root := n.root(s.of)
		if root == nil {
			continue
		}
		// What the statement itself sets is as it leaves it.
		if a, ok := stack[at].(*ast.AssignStmt); ok && writes[n.key(root)] &&
			slices.ContainsFunc(a.Lhs, func(e ast.Expr) bool { return n.root(e) == root }) {
			continue
		}
		companions := n.lookedAt(s.of, n.home(stack), call.Pos())
		companions.add(n.alike(companions, n.home(stack), stack[at], stack[:at+1])...)
		reached := n.at(call)
		after, apart := "AloneSettle("+t+", true", n.writtenIn(call, s.of)
		if !apart && n.settleEarly(s, t, reached, companions, stack[:at+1], false) {
			after = fmt.Sprintf("AloneReached(%s, %q, true", t, reached)
		}
		doubted := n.doubted(n.writtenKeys(s.of))
		settle := func(name string, numbers keys) {
			n.insert(end, fmt.Sprintf("; if %s { %s.%s, %s, %s) }",
				doubted, runtimeOf, after, assigning(name, s.value), n.numbersOf(numbers)))
		}
		if v := n.plain(s.of); v != nil && !apart {
			for _, other := range n.sameAs(v, before(stack[:at+1]), call.Pos()) {
				settle(other.Name(), keys{n.key(other)})
			}
		}
		settle(s.name, n.numbersFor(s.of))
	}
}
