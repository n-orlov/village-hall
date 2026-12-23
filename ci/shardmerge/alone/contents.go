package alone

// contents.go: what one variable can hold on a way through a test (walk.go), and
// what expressions and conditions come to there.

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

// nothing is the value nil among constants. No other constant is this one.
var nothing = constant.MakeString("nil")

// contents is what a variable can hold: one of a few values, or else a value that
// is not known, of which these bounds hold. parts are what is known of the fields of
// a struct and the elements of a list, on the way from one variable to another.
type contents struct {
	set    []constant.Value
	bounds []bound
	parts  map[string]contents
}

// blank: nothing is known of it itself.
func (h contents) blank() bool { return h.set == nil && len(h.bounds) == 0 }

func only(k constant.Value) contents { return contents{set: []constant.Value{k}} }

func (h contents) id() string {
	var b strings.Builder
	for _, k := range h.set {
		b.WriteString("," + idOf(k))
	}
	for _, bound := range h.bounds {
		b.WriteString(";" + bound.op.String() + idOf(bound.k))
	}
	for _, part := range slices.Sorted(maps.Keys(h.parts)) {
		b.WriteString("{" + part + "=" + h.parts[part].id() + "}")
	}
	return b.String()
}

func idOf(k constant.Value) string {
	if k == nothing {
		return "nil"
	}
	return strconv.Itoa(int(k.Kind())) + " " + k.ExactString()
}

// allows: the bound holds for the value.
func (b bound) allows(k constant.Value) bool {
	same := k == b.k
	if k != nothing && b.k != nothing {
		number := func(k constant.Value) bool { return k.Kind() == constant.Int || k.Kind() == constant.Float }
		if k.Kind() == b.k.Kind() || number(k) && number(b.k) {
			return constant.Compare(k, b.op, b.k)
		}
		same = false
	}
	switch b.op {
	case token.EQL:
		return same
	case token.NEQ:
		return !same
	}
	return true
}

func allow(bounds []bound, k constant.Value) bool {
	return !slices.ContainsFunc(bounds, func(b bound) bool { return !b.allows(k) })
}

// within is the contents when the bound holds too, false when that cannot be.
func (h contents) within(b bound, whole bool) (contents, bool) {
	if b.k.Kind() == constant.Bool && b.op == token.NEQ {
		b = bound{token.EQL, constant.MakeBool(!constant.BoolVal(b.k))}
	}
	if h.set != nil {
		h.set = slices.DeleteFunc(slices.Clone(h.set), func(k constant.Value) bool { return !b.allows(k) })
		return h, len(h.set) > 0
	}
	if b.op == token.EQL {
		return only(b.k), allow(h.bounds, b.k)
	}
	if !slices.ContainsFunc(h.bounds, b.same) {
		h.bounds = append(slices.Clone(h.bounds), b)
	}
	if !whole {
		return h, true
	}
	low, high := limits(h.bounds)
	if low == nil || high == nil {
		return h, true
	}
	if constant.Compare(low, token.GTR, high) {
		return contents{}, false
	}
	var set []constant.Value
	for k := low; constant.Compare(k, token.LEQ, high); k = constant.BinaryOp(k, token.ADD, constant.MakeInt64(1)) {
		if len(set) > maxValues {
			return h, true
		}
		if allow(h.bounds, k) {
			set = append(set, k)
		}
	}
	return contents{set: set}, len(set) > 0
}

func (b bound) same(other bound) bool {
	return b.op == other.op && bound{token.EQL, b.k}.allows(other.k)
}

// limits are the least and the greatest whole number that the bounds allow.
func limits(bounds []bound) (low, high constant.Value) {
	one := constant.MakeInt64(1)
	for _, b := range bounds {
		if b.k == nothing || constant.ToInt(b.k).Kind() != constant.Int {
			continue
		}
		k := constant.ToInt(b.k)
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
	return low, high
}

// either is what a variable can hold that holds what one of the two does.
func either(a, b contents) contents {
	out := eitherValue(a, b)
	for part, h := range a.parts {
		if other, ok := b.parts[part]; ok {
			if out.parts == nil {
				out.parts = map[string]contents{}
			}
			out.parts[part] = either(h, other)
		}
	}
	return out
}

func eitherValue(a, b contents) contents {
	if a.set == nil && b.set != nil {
		a, b = b, a
	}
	var out contents
	switch {
	case b.set != nil:
		out.set = slices.Clone(a.set)
		for _, k := range b.set {
			if !slices.ContainsFunc(out.set, bound{token.EQL, k}.allows) {
				out.set = append(out.set, k)
			}
		}
		if len(out.set) > maxValues {
			return contents{}
		}
	case a.set != nil:
		for _, bound := range b.bounds {
			if !slices.ContainsFunc(a.set, func(k constant.Value) bool { return !bound.allows(k) }) {
				out.bounds = append(out.bounds, bound)
			}
		}
	default:
		for _, bound := range a.bounds {
			if slices.ContainsFunc(b.bounds, bound.same) {
				out.bounds = append(out.bounds, bound)
			}
		}
	}
	return out
}

// state is what the variables hold on a way. A field of a variable that is a
// struct goes by its fieldKey. A variable that is not in it holds any value that it
// is ever given, and so does a loose one, which something beside may write to, from
// one statement to the next.
type state struct {
	vals  map[string]contents
	loose map[string]bool
	said  string // its id, once it was asked for and nothing changes it any more
}

func (s *state) clone() *state {
	out := &state{vals: map[string]contents{}, loose: map[string]bool{}}
	maps.Copy(out.vals, s.vals)
	maps.Copy(out.loose, s.loose)
	return out
}

func (s *state) id() string {
	if s.said != "" {
		return s.said
	}
	var b strings.Builder
	b.WriteString("state\n")
	for _, key := range slices.Sorted(maps.Keys(s.vals)) {
		b.WriteString(key + "=" + s.vals[key].id() + "\n")
	}
	for _, key := range slices.Sorted(maps.Keys(s.loose)) {
		b.WriteString(key + "\n")
	}
	s.said = b.String()
	return s.said
}

// set, forget and loosen change a state that nothing else has yet.
func (s *state) set(key string, h contents) { s.vals[key] = h }

// forget leaves out the variable and its fields.
func (s *state) forget(key string) {
	for part := range s.vals {
		if part == key || strings.HasSuffix(part, " of "+key) {
			delete(s.vals, part)
		}
	}
}

func (s *state) loosen(key string) {
	s.forget(key)
	s.loose[key] = true
}

// settled is the state at the start of a statement.
func (s *state) settled() *state {
	if len(s.loose) == 0 {
		return s
	}
	out := s
	for key := range s.vals {
		if s.isLoose(key) {
			if out == s {
				out = s.clone()
			}
			delete(out.vals, key)
		}
	}
	return out
}

// isLoose: the variable, or what it is a part of, is loose.
func (s *state) isLoose(path string) bool {
	for key := range s.loose {
		if path == key || strings.HasSuffix(path, " of "+key) {
			return true
		}
	}
	return false
}

// pathOf is what the variable goes by, or the field of one that is a struct, or
// the setting that os.Getenv gives; "" for any other expression.
func (w *walker) pathOf(e ast.Expr) string {
	switch x := ast.Unparen(e).(type) {
	case *ast.Ident:
		if v := w.n.plain(x); v != nil && !w.n.testing(x) && w.ofTests(v) {
			key := w.n.key(v)
			w.vars[key] = v
			return key
		}
	case *ast.SelectorExpr:
		s, whole := w.n.info.Selections[x], w.pathOf(x.X)
		if s == nil || s.Kind() != types.FieldVal || whole == "" {
			return ""
		}
		if of := w.points[whole]; of != "" {
			return w.fieldPath(of, s)
		}
		if v := w.n.plain(x.X); !isPointer(w.n.info.TypeOf(x.X)) || v != nil && !w.shares[whole] {
			return w.fieldPath(whole, s)
		}
	case *ast.IndexExpr:
		k, whole := w.n.info.Types[x.Index].Value, w.pathOf(x.X)
		if k != nil && whole != "" && holdsElements(w.n.info.TypeOf(x.X)) {
			return "[" + k.ExactString() + "] of " + elementsOf(whole)
		}
	case *ast.StarExpr:
		return w.points[w.pathOf(x.X)]
	case *ast.CallExpr:
		if w.n.called(x) == "os.Getenv" {
			return w.setting(x)
		}
	}
	return ""
}

// fieldPath is what the field goes by that is selected, by way of the structs that
// it is embedded in; "" for one behind a pointer.
func (w *walker) fieldPath(of string, s *types.Selection) string {
	in := s.Recv()
	for i, at := range s.Index() {
		if i > 0 && isPointer(in) {
			return ""
		}
		field := fieldsOf(in)[at]
		of, in = w.n.fieldKey(of, field), field.Type()
	}
	return of
}

// rootOf is what the variable goes by that the path is of a field of.
func rootOf(path string) string {
	if at := strings.LastIndex(path, " of "); at >= 0 {
		return path[at+len(" of "):]
	}
	return path
}

// ofTests: the variable is in the test files. What another one holds, any function
// may change.
func (w *walker) ofTests(v types.Object) bool { return w.n.tests[w.n.fset.Position(v.Pos()).Filename] }

// elementsOf is what the elements of a list or a map go by together.
func elementsOf(path string) string { return "elements of " + path }

func holdsElements(t types.Type) bool {
	switch t.Underlying().(type) {
	case *types.Slice, *types.Map, *types.Array:
		return true
	}
	return false
}

func (w *walker) setting(call *ast.CallExpr) string {
	if len(call.Args) == 0 {
		return ""
	}
	name := w.n.info.Types[call.Args[0]].Value
	if name == nil {
		return ""
	}
	return "setting " + name.ExactString()
}

// holds is what the variable of the path holds on the way.
func (w *walker) holds(at *state, path string, of types.Type) contents {
	if h, ok := at.vals[path]; ok {
		return h
	}
	if v := w.vars[path]; v != nil {
		return w.ever(path, v)
	}
	return w.unknown(of)
}

// ever is any value that the variable is given anywhere.
func (w *walker) ever(key string, v *types.Var) contents {
	h, known := w.given[key]
	if !known {
		h = w.unknown(v.Type())
		if set, closed := w.n.closedSet(v, map[*types.Var]bool{}); closed && len(set) > 0 && len(set) <= maxValues {
			h = contents{set: set}
		}
		w.given[key] = h
	}
	return h
}

// put has the path hold that, which is not worth a word when it says no more than
// what is so without it.
func (w *walker) put(at *state, path string, h contents) {
	if h.blank() {
		delete(at.vals, path)
		if h := w.holds(at, path, nil); h.blank() {
			return
		}
	}
	at.set(path, h)
}

// unknown is any value of the type.
func (w *walker) unknown(of types.Type) contents {
	if of != nil {
		if basic, ok := of.Underlying().(*types.Basic); ok && basic.Info()&types.IsUnsigned != 0 {
			return contents{bounds: []bound{{token.GEQ, constant.MakeInt64(0)}}}
		}
	}
	return contents{}
}

func notNil() contents { return contents{bounds: []bound{{token.NEQ, nothing}}} }

// give has the variable hold that. What is written through a pointer, or into a
// part of a part, is not kept account of.
func (w *walker) give(at *state, to ast.Expr, h contents) {
	if path := w.pathOf(to); path != "" {
		at.forget(path)
		w.put(at, path, contents{set: h.set, bounds: h.bounds})
		if !w.shares[path] {
			for part, h := range h.parts {
				w.put(at, part+" of "+path, h)
			}
		}
	} else if x, ok := ast.Unparen(to).(*ast.IndexExpr); ok && w.pathOf(x.X) != "" {
		at.forget(elementsOf(w.pathOf(x.X))) // any of them
	}
}

// lengthOf is the number of the elements that were given together.
func lengthOf(path string) string { return "length of " + elementsOf(path) }

// partsOf is what is known of the parts of a struct. A list in it is the same one
// in every copy, so its elements are no part of one alone.
func (s *state) partsOf(path string) map[string]contents {
	var out map[string]contents
	for key, h := range s.vals {
		if part, ok := strings.CutSuffix(key, " of "+path); ok && !strings.Contains(part, "elements") {
			if out == nil {
				out = map[string]contents{}
			}
			out[part] = h
		}
	}
	return out
}

// literal is a struct, a list or a map that the source writes out.
func (w *walker) literal(lit *ast.CompositeLit, at *state) []result {
	t := w.n.info.TypeOf(lit)
	if isPointer(t) {
		t = t.Underlying().(*types.Pointer).Elem() // in a list of pointers
	}
	fields, list := fieldsOf(t), holdsElements(t)
	_, byKey := t.Underlying().(*types.Map)
	var from []ast.Expr
	var names []string // of what is from, "" for what is not told apart
	add := func(e ast.Expr, name string) { from, names = append(from, e), append(names, name) }
	counted := list && !byKey
	for i, e := range lit.Elts {
		pair, paired := e.(*ast.KeyValueExpr)
		switch {
		case paired && fields != nil:
			add(pair.Value, w.n.key(w.n.info.ObjectOf(pair.Key.(*ast.Ident))))
		case paired:
			counted = false
			name := ""
			if k := w.n.info.Types[pair.Key].Value; k != nil {
				name = "[" + k.ExactString() + "] of elements"
			}
			add(pair.Key, "")
			add(pair.Value, name)
		case fields != nil && i < len(fields):
			add(e, w.n.key(fields[i]))
		default:
			add(e, fmt.Sprintf("[%d] of elements", i))
		}
	}
	out := w.evalAll(from, at)
	for i, r := range out {
		h := notNil()
		h.parts = map[string]contents{}
		if fields != nil {
			h.parts = w.zeroParts(t, maxNested)
		}
		for j, name := range names {
			if name == "" {
				continue
			}
			value := r.values[j]
			maps.DeleteFunc(h.parts, func(part string, _ contents) bool { return part == name || strings.HasSuffix(part, " of "+name) })
			if !value.blank() {
				h.parts[name] = contents{set: value.set, bounds: value.bounds}
			}
			if !isPointer(w.n.info.TypeOf(from[j])) {
				for part, known := range value.parts {
					h.parts[part+" of "+name] = known
				}
			}
		}
		if counted {
			h.parts["length of elements"] = only(constant.MakeInt64(int64(len(lit.Elts))))
		}
		out[i].values = []contents{h}
	}
	return out
}

func (w *walker) giveZero(at *state, name *ast.Ident) {
	path := w.pathOf(name)
	if path == "" {
		return
	}
	of := w.n.info.TypeOf(name)
	at.forget(path)
	w.put(at, path, zeroContents(of))
	for part, h := range w.zeroParts(of, maxNested) {
		w.put(at, part+" of "+path, h)
	}
}

// zeroParts are the parts of a struct or an array that nothing was written to, and
// so many structs down.
func (w *walker) zeroParts(of types.Type, down int) map[string]contents {
	out := map[string]contents{}
	if down == 0 {
		return out
	}
	add := func(name string, of types.Type) {
		if zero := zeroContents(of); !zero.blank() {
			out[name] = zero
		}
		for part, h := range w.zeroParts(of, down-1) {
			out[part+" of "+name] = h
		}
	}
	switch t := of.Underlying().(type) {
	case *types.Struct:
		for field := range t.Fields() {
			add(w.n.key(field), field.Type())
		}
	case *types.Array:
		if t.Len() <= maxValues {
			out["length of elements"] = only(constant.MakeInt64(t.Len()))
			for i := range t.Len() {
				add(fmt.Sprintf("[%d] of elements", i), t.Elem())
			}
		}
	}
	return out
}

func zeroContents(of types.Type) contents {
	if _, parameter := of.(*types.TypeParam); parameter {
		return contents{}
	}
	switch of.Underlying().(type) {
	case *types.Pointer, *types.Interface, *types.Slice, *types.Map, *types.Chan, *types.Signature:
		return only(nothing)
	}
	if zero := zeroOf(of); zero != nil {
		return only(zero)
	}
	return contents{}
}

// ---- expressions

// evalAll goes through the expressions in order, for one value of each.
func (w *walker) evalAll(list []ast.Expr, at *state) []result {
	ways := []result{{at: at}}
	for _, e := range list {
		var next []result
		for _, way := range ways {
			for _, r := range w.eval(e, way.at) {
				h := contents{}
				if len(r.values) > 0 {
					h = r.values[0]
				}
				next = append(next, result{r.at, append(slices.Clone(way.values), h)})
			}
		}
		ways = next
		if len(ways) > maxWays {
			ways = w.tidyResults(ways)
		}
	}
	return ways
}

// eval is what the expression comes to, on each way through it.
func (w *walker) eval(e ast.Expr, at *state) []result {
	t := w.n.info.Types[e]
	switch {
	case t.Value != nil:
		return one(at, only(t.Value))
	case t.IsNil():
		return one(at, only(nothing))
	case t.IsType():
		return one(at, contents{})
	}
	other := func(list ...ast.Expr) []result {
		out := w.evalAll(list, at)
		for i := range out {
			out[i].values = []contents{w.unknown(t.Type)}
		}
		return out
	}
	switch x := e.(type) {
	case *ast.ParenExpr:
		return w.eval(x.X, at)
	case *ast.Ident:
		if _, ok := w.n.info.ObjectOf(x).(*types.Func); ok {
			return one(at, notNil())
		}
		return w.apart(w.handedOn(at, x), w.pathOf(x), t.Type)
	case *ast.SelectorExpr:
		if path := w.pathOf(x); path != "" {
			return w.apart(w.handedOn(at, x), path, t.Type)
		}
		if w.n.info.Selections[x] == nil {
			return one(at, w.unknown(t.Type))
		}
		out := other(x.X)
		if w.n.byPointer(x) && !w.n.testing(x.X) {
			for i := range out {
				out[i].at = w.addressed(out[i].at, x.X)
			}
		}
		return out
	case *ast.FuncLit:
		if name := w.n.names[w.n.at(x)]; name != "" && !w.n.several[name] && !w.escaped[w.n.at(x)] {
			return one(at, notNil()) // it runs where it is called
		}
		return one(w.escape(x, w.packageOf(), at), notNil())
	case *ast.CallExpr:
		return w.evalCall(x, at)
	case *ast.BinaryExpr:
		if isCondition(x) {
			return w.either(x, at)
		}
		out := w.evalAll([]ast.Expr{x.X, x.Y}, at)
		for i, r := range out {
			out[i].values = []contents{w.compute(r.values[0], x.Op, r.values[1], t.Type)}
		}
		return out
	case *ast.UnaryExpr:
		switch x.Op {
		case token.NOT:
			return w.either(x, at)
		case token.SUB:
			out := w.eval(x.X, at)
			for i, r := range out {
				out[i].values = []contents{w.compute(only(constant.MakeInt64(0)), token.SUB, r.values[0], t.Type)}
			}
			return out
		case token.AND:
			if lit, ok := ast.Unparen(x.X).(*ast.CompositeLit); ok {
				return w.literal(lit, at)
			}
			out := other(x.X)
			for i := range out {
				out[i].values = []contents{notNil()}
				if w.followed[w.n.at(x)] {
					continue
				}
				out[i].at = w.addressed(out[i].at, x.X)
			}
			return out
		}
		return other(x.X)
	case *ast.CompositeLit:
		return w.literal(x, at)
	case *ast.IndexExpr:
		if path := w.pathOf(x); path != "" {
			return w.apart(at, path, t.Type)
		}
		if w.pathOf(x.X) != "" {
			return other(x.Index)
		}
		return other(x.X, x.Index)
	case *ast.SliceExpr:
		parts := []ast.Expr{x.X}
		for _, e := range []ast.Expr{x.Low, x.High, x.Max} {
			if e != nil {
				parts = append(parts, e)
			}
		}
		return other(parts...)
	case *ast.StarExpr:
		if path := w.pathOf(x); path != "" {
			return w.apart(at, path, t.Type)
		}
		return other(x.X)
	case *ast.TypeAssertExpr:
		return w.assertion(x, t.Type, at)
	}
	return one(at, w.unknown(t.Type))
}

// typeOf is what the path goes by of the type that is known to be in an interface.
func typeOf(path string) string { return "type of " + path }

// assertion is x.(T): what is in x, and with `v, ok` a way on which it is another
// type.
func (w *walker) assertion(x *ast.TypeAssertExpr, gives types.Type, at *state) []result {
	of := w.n.info.TypeOf(x.Type)
	_, asked := gives.(*types.Tuple)
	var out []result
	for _, r := range w.eval(x.X, at) {
		h, may, sure := w.isOf(r, x.X, of)
		switch {
		case !asked && may:
			out = append(out, one(r.at, h)...)
		case !asked:
			out = append(out, one(r.at, w.unknown(of))...)
		case may:
			out = append(out, result{r.at, []contents{h, only(constant.MakeBool(true))}})
		}
		if asked && !sure {
			out = append(out, result{r.at, []contents{zeroContents(of), only(constant.MakeBool(false))}})
		}
	}
	return out
}

// isOf is what the interface e, which holds that, has in it when it is of the type:
// whether it may be, and whether it is sure to.
func (w *walker) isOf(r result, e ast.Expr, of types.Type) (h contents, may, sure bool) {
	h = contents{set: r.values[0].set, bounds: r.values[0].bounds}
	if len(h.set) == 1 && h.set[0] == nothing {
		return h, false, false
	}
	if _, parameter := of.(*types.TypeParam); parameter || types.IsInterface(of) {
		return h, true, false
	}
	if known := r.at.vals[typeOf(w.pathOf(e))].set; len(known) == 1 {
		if sure = constant.StringVal(known[0]) == of.String(); !sure {
			return h, false, false
		}
	}
	basic, ok := of.Underlying().(*types.Basic)
	if !ok || h.set == nil {
		return w.unknown(of), true, sure
	}
	h.set = slices.DeleteFunc(slices.Clone(h.set), func(k constant.Value) bool {
		switch {
		case k == nothing:
			return true
		case basic.Info()&types.IsInteger != 0:
			return k.Kind() != constant.Int
		case basic.Info()&types.IsString != 0:
			return k.Kind() != constant.String
		case basic.Info()&types.IsBoolean != 0:
			return k.Kind() != constant.Bool
		}
		return false
	})
	return h, len(h.set) > 0, sure
}

// inInterface notes the type of what is given to a variable that is an interface.
func (w *walker) inInterface(h contents, to, from ast.Expr) contents {
	of, into := w.n.info.TypeOf(from), w.n.info.TypeOf(to)
	if of == nil || into == nil || !types.IsInterface(into) || types.IsInterface(of) || w.n.info.Types[from].IsNil() {
		return h
	}
	h.parts = maps.Clone(h.parts)
	if h.parts == nil {
		h.parts = map[string]contents{}
	}
	h.parts["type"] = only(constant.MakeString(of.String()))
	return h
}

// addressed is the state once something has the address of the variable that the
// expression is, or is a part of.
func (w *walker) addressed(at *state, e ast.Expr) *state {
	key := rootOf(w.pathOf(e))
	if root := w.n.root(e); key == "" && root != nil {
		key = w.n.key(root)
	}
	if key == "" {
		return at
	}
	out := at.clone()
	out.loosen(key)
	return out
}

// look is eval for what is only looked into.
func (w *walker) look(e ast.Expr, at *state) []result {
	if path := w.pathOf(e); path != "" {
		return w.apart(at, path, w.n.info.TypeOf(e))
	}
	return w.eval(e, at)
}

// handedOn: from where a list or a map is named itself, something else may write to
// its elements.
func (w *walker) handedOn(at *state, e ast.Expr) *state {
	path := w.pathOf(e)
	if t := w.n.info.TypeOf(e); t == nil || path == "" || !holdsElements(t) || at.loose[elementsOf(path)] {
		return at
	}
	out := at.clone()
	out.loosen(elementsOf(path))
	return out
}

// apart has a way of its own for each of a few values, so that what is made of the
// variable goes with it.
func (w *walker) apart(at *state, path string, of types.Type) []result {
	if path == "" {
		return one(at, w.unknown(of))
	}
	h := w.holds(at, path, of)
	if of != nil && fieldsOf(of) != nil && !w.shares[path] {
		h.parts = at.partsOf(path)
	}
	if len(h.set) < 2 || at.isLoose(path) {
		return one(at, h)
	}
	var out []result
	for _, k := range h.set {
		next := at.clone()
		next.set(path, only(k))
		out = append(out, result{next, []contents{only(k)}})
	}
	return out
}

// either is a condition as a value.
func (w *walker) either(e ast.Expr, at *state) []result {
	yes, no := w.split(e, at)
	var out []result
	for _, s := range yes {
		out = append(out, one(s, only(constant.MakeBool(true)))...)
	}
	for _, s := range no {
		out = append(out, one(s, only(constant.MakeBool(false)))...)
	}
	return out
}

// split are the ways on which the condition holds, and those on which it does not.
func (w *walker) split(e ast.Expr, at *state) (yes, no []*state) {
	switch x := e.(type) {
	case *ast.ParenExpr:
		return w.split(x.X, at)
	case *ast.UnaryExpr:
		if x.Op == token.NOT {
			no, yes = w.split(x.X, at)
			return yes, no
		}
	case *ast.BinaryExpr:
		switch {
		case w.n.info.Types[e].Value != nil:
		case logical(x.Op):
			on, off := w.split(x.X, at)
			if x.Op == token.LOR {
				on, off = off, on
			}
			for _, s := range on {
				y, n := w.split(x.Y, s)
				yes, no = append(yes, y...), append(no, n...)
			}
			if x.Op == token.LOR {
				return w.tidy(append(yes, off...)), w.tidy(no)
			}
			return w.tidy(yes), w.tidy(append(no, off...))
		case compares(x.Op):
			for _, r := range w.sides(x, at) {
				a := side{w.pathOf(x.X), r.values[0], w.n.info.TypeOf(x.X)}
				b := side{w.pathOf(x.Y), r.values[1], w.n.info.TypeOf(x.Y)}
				yes = append(yes, w.relate(r.at, a, x.Op, b)...)
				no = append(no, w.relate(r.at, a, negated(x.Op), b)...)
			}
			return w.tidy(yes), w.tidy(no)
		}
	}
	for _, r := range w.eval(e, at) {
		a := side{w.pathOf(e), contents{}, w.n.info.TypeOf(e)}
		if len(r.values) > 0 {
			a.h = r.values[0]
		}
		yes = append(yes, w.relate(r.at, a, token.EQL, side{h: only(constant.MakeBool(true))})...)
		no = append(no, w.relate(r.at, a, token.EQL, side{h: only(constant.MakeBool(false))})...)
	}
	return yes, no
}

// sides are what the two sides of a comparison come to.
func (w *walker) sides(x *ast.BinaryExpr, at *state) []result {
	if w.n.info.Types[x.Y].IsNil() {
		out := w.look(x.X, at)
		for i := range out {
			out[i].values = []contents{out[i].values[0], only(nothing)}
		}
		return out
	}
	return w.evalAll([]ast.Expr{x.X, x.Y}, at)
}

// side is one of the two that a condition compares.
type side struct {
	path string
	h    contents
	of   types.Type
}

func (s side) whole() bool {
	if s.of == nil {
		return false
	}
	basic, ok := s.of.Underlying().(*types.Basic)
	return ok && basic.Info()&types.IsInteger != 0
}

// relate is the way on which a op b, none when that cannot be.
func (w *walker) relate(at *state, a side, op token.Token, b side) []*state {
	narrow := func(a side, op token.Token, b contents) (contents, bool) {
		switch {
		case len(b.set) == 1:
			return a.h.within(bound{op, b.set[0]}, a.whole())
		case a.h.set != nil && b.set != nil:
			set := slices.DeleteFunc(slices.Clone(a.h.set), func(k constant.Value) bool {
				return !slices.ContainsFunc(b.set, func(other constant.Value) bool { return bound{op, other}.allows(k) })
			})
			return contents{set: set}, len(set) > 0
		case b.set != nil && op == token.EQL:
			set := slices.DeleteFunc(slices.Clone(b.set), func(k constant.Value) bool { return !allow(a.h.bounds, k) })
			return contents{set: set}, len(set) > 0
		}
		return a.h, true
	}
	x, okX := narrow(a, op, b.h)
	y, okY := narrow(b, mirrored(op), a.h)
	if !okX || !okY {
		return nil
	}
	out := at
	for _, s := range []side{{path: a.path, h: x}, {path: b.path, h: y}} {
		if s.path != "" && w.holds(at, s.path, s.of).id() != s.h.id() {
			if out == at {
				out = at.clone()
			}
			w.put(out, s.path, s.h)
		}
	}
	return []*state{out}
}

// compute is a op b for whole numbers and strings.
func (w *walker) compute(a contents, op token.Token, b contents, of types.Type) contents {
	basic, ok := of.Underlying().(*types.Basic)
	if !ok || a.set == nil || b.set == nil {
		if ok && (basic.Kind() == types.Int || basic.Kind() == types.Int64) {
			return ranging(a, op, b)
		}
		return w.unknown(of)
	}
	whole, text := basic.Info()&types.IsInteger != 0, basic.Info()&types.IsString != 0
	var out contents
	for _, x := range a.set {
		for _, y := range b.set {
			var k constant.Value
			switch {
			case x == nothing || y == nothing:
				return w.unknown(of)
			case text && op == token.ADD && x.Kind() == constant.String && y.Kind() == constant.String:
				k = constant.BinaryOp(x, op, y)
			case whole && x.Kind() == constant.Int && y.Kind() == constant.Int:
				k = wholeOp(x, op, y)
			}
			if k == nil || whole && !fits(k, basic) {
				return w.unknown(of)
			}
			out = either(out.orOnly(k), only(k))
		}
	}
	if out.set == nil {
		return w.unknown(of)
	}
	return out
}

// ranging is a sum, a difference or a product of whole numbers that are not all
// known, but between which numbers they are, far from where it would not fit.
func ranging(a contents, op token.Token, b contents) contents {
	lowA, highA := a.limits()
	lowB, highB := b.limits()
	if op != token.ADD && op != token.SUB && op != token.MUL || lowA == nil || highA == nil || lowB == nil || highB == nil {
		return contents{}
	}
	var ends contents
	for _, x := range []constant.Value{lowA, highA} {
		for _, y := range []constant.Value{lowB, highB} {
			ends.set = append(ends.set, constant.BinaryOp(x, op, y))
		}
	}
	low, high := ends.limits()
	far := constant.MakeInt64(1 << 60)
	if constant.Compare(high, token.GTR, far) || constant.Compare(constant.UnaryOp(token.SUB, low, 0), token.GTR, far) {
		return contents{}
	}
	return contents{bounds: []bound{{token.GEQ, low}, {token.LEQ, high}}}
}

// limits are the least and the greatest whole number that it can be, nil for what
// is not known.
func (h contents) limits() (low, high constant.Value) {
	if h.set == nil {
		return limits(h.bounds)
	}
	for _, k := range h.set {
		if k == nothing || k.Kind() != constant.Int {
			return nil, nil
		}
		if low == nil || constant.Compare(k, token.LSS, low) {
			low = k
		}
		if high == nil || constant.Compare(k, token.GTR, high) {
			high = k
		}
	}
	return low, high
}

// orOnly is the contents, or one of the value alone when it has none yet.
func (h contents) orOnly(k constant.Value) contents {
	if h.set == nil {
		return only(k)
	}
	return h
}

func wholeOp(x constant.Value, op token.Token, y constant.Value) constant.Value {
	switch op {
	case token.ADD, token.SUB, token.MUL, token.AND, token.OR, token.XOR, token.AND_NOT:
		return constant.BinaryOp(x, op, y)
	case token.SHL, token.SHR:
		if by, exact := constant.Uint64Val(y); exact && by < 64 {
			return constant.Shift(x, op, uint(by))
		}
	case token.QUO, token.REM:
		if constant.Sign(y) == 0 {
			return nil
		}
		if op == token.QUO {
			op = token.QUO_ASSIGN // of whole numbers, for package constant
		}
		return constant.BinaryOp(x, op, y)
	}
	return nil
}

// fits: the number is one of the type, on every machine.
func fits(k constant.Value, of *types.Basic) bool {
	bits := 32
	switch of.Kind() {
	case types.Int8, types.Uint8:
		bits = 8
	case types.Int16, types.Uint16:
		bits = 16
	}
	if of.Info()&types.IsUnsigned != 0 {
		n, exact := constant.Uint64Val(k)
		return exact && n < 1<<bits
	}
	n, exact := constant.Int64Val(k)
	return exact && -1<<(bits-1) <= n && n < 1<<(bits-1)
}

// ---- calls

func (w *walker) evalCall(call *ast.CallExpr, at *state) []result {
	n := w.n
	t := n.info.TypeOf(call)
	if w.steps++; w.steps > maxSteps {
		panic(spent{})
	}
	if fun := n.info.Types[call.Fun]; fun.IsType() && len(call.Args) == 1 {
		return w.convert(call.Args[0], t, at)
	} else if fun.IsBuiltin() {
		return w.builtin(call, at)
	}
	if sub := n.subtest(call); sub != nil {
		return w.subtest(call, sub, at)
	}
	switch n.called(call) {
	case "os.Getenv":
		if path := w.setting(call); path != "" {
			return w.apart(at, path, t)
		}
	case "os.Setenv", "os.Unsetenv", "os.Clearenv", "(*testing.common).Setenv", "(*testing.T).Setenv", "(testing.TB).Setenv":
		return w.setSetting(call, at)
	case "testing/synctest.Test":
		if fn, in := w.functionOf(call.Args[1]); fn != nil {
			return w.throughAll(w.call(fn, in, nil, at), pendingWalk{fn, in}, at, contents{})
		}
	}
	if w.cleanup(call) {
		if fn, in := w.functionOf(call.Args[0]); fn != nil {
			v, own := w.n.root(call.Fun.(*ast.SelectorExpr).X), false
			for _, f := range []*frame{w.frame, w.test} {
				own = own || v != nil && f.node.Pos() <= v.Pos() && v.Pos() < f.node.End()
			}
			if !own {
				return []result{{at: w.escape(fn, in, at)}} // when a test around is done
			}
			w.test.last = append(w.test.last, pendingWalk{fn, in})
			return []result{{at: at}}
		}
	}
	var out []result
	fn, in := w.functionOf(call.Fun)
	into := w.pointers(call, fn, in)
	list := slices.Clone(call.Args)
	for i := range into {
		list[i] = ast.Unparen(list[i]).(*ast.UnaryExpr).X
	}
	args := w.evalAll(list, at)
	on := w.receiver(call, fn, in)
	if sel, ok := call.Fun.(*ast.SelectorExpr); on != "" {
		if into == nil {
			into = map[int]string{}
		}
		into[-1] = n.receivers[n.called(call)]
	} else if ok && n.info.Selections[sel] != nil && !n.testing(sel.X) || fn == nil && !ok {
		// What the function is called on, or is itself, runs first.
		var with []result
		for _, r := range args {
			for _, on := range w.eval(call.Fun, r.at) {
				with = append(with, result{on.at, r.values})
			}
		}
		args = with
	}
	for _, r := range args {
		if fn == nil {
			if method := w.methodOf(call, r.at); method.node != nil {
				out = append(out, w.call(method.node, method.in, nil, r.at)...)
			} else {
				out = append(out, result{r.at, w.givenBy(call, t)})
			}
			continue
		}
		given := r.values
		if of, ok := n.info.TypeOf(call.Fun).Underlying().(*types.Signature); !ok || call.Ellipsis.IsValid() || !of.Variadic() && of.Params().Len() != len(given) {
			given = nil
		}
		for i, p := range into {
			if i < 0 {
				w.points[p] = on
				continue
			}
			given[i] = notNil()
			w.points[p] = w.pathOf(list[i])
		}
		out = append(out, w.call(fn, in, given, r.at)...)
		for _, p := range into {
			delete(w.points, p)
		}
	}
	for i := range out {
		if len(out[i].values) == 0 {
			out[i].values = w.givenBy(call, t)
		}
	}
	if len(out) > maxWays {
		return w.tidyResults(out)
	}
	return out
}

// methodOf is the method of the test files that a call by an interface is of, where
// it is known what is in it.
func (w *walker) methodOf(call *ast.CallExpr, at *state) declaration {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || w.n.info.Selections[sel] == nil {
		return declaration{}
	}
	known := at.vals[typeOf(w.pathOf(sel.X))].set
	if len(known) != 1 {
		return declaration{}
	}
	of := constant.StringVal(known[0])
	for _, name := range []string{of, strings.TrimPrefix(of, "*")} {
		if method, ok := w.n.declarations["("+name+")."+sel.Sel.Name]; ok {
			return method
		}
	}
	return declaration{}
}

// pointers are the parameters, by their place, that are given the address of a
// variable (`none(t, &n)`), where the function does nothing but read and write what
// they point to.
func (w *walker) pointers(call *ast.CallExpr, fn ast.Node, in *packages.Package) map[int]string {
	if fn == nil || w.active[w.n.at(fn)] || len(w.active) > maxDepth {
		return nil
	}
	params := w.n.params[w.n.called(call)]
	of, ok := w.n.info.TypeOf(call.Fun).Underlying().(*types.Signature)
	if !ok || of.Variadic() || len(params) != len(call.Args) {
		return nil
	}
	var into map[int]string
	for i, arg := range call.Args {
		address, ok := ast.Unparen(arg).(*ast.UnaryExpr)
		if !ok || address.Op != token.AND || w.pathOf(address.X) == "" || !w.onlyPointed(fn, in, params[i]) {
			continue
		}
		if into == nil {
			into = map[int]string{}
		}
		into[i] = params[i]
	}
	return into
}

// receiver is what the variable goes by that a method is called on, when the method
// does nothing with it but read and write its fields, "" for any other.
func (w *walker) receiver(call *ast.CallExpr, fn ast.Node, in *packages.Package) string {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || fn == nil || w.active[w.n.at(fn)] || len(w.active) > maxDepth || !w.keepsFields(sel, fn, in) {
		return ""
	}
	path := w.pathOf(sel.X)
	if isPointer(w.n.info.TypeOf(sel.X)) && w.shares[path] {
		return w.points[path]
	}
	return path
}

func (w *walker) keepsFields(sel *ast.SelectorExpr, fn ast.Node, in *packages.Package) bool {
	s := w.n.info.Selections[sel]
	decl, ok := fn.(*ast.FuncDecl)
	if s == nil || s.Kind() != types.MethodVal || len(s.Index()) != 1 || !ok || decl.Recv == nil {
		return false
	}
	recv := w.n.receivers[w.n.called(&ast.CallExpr{Fun: sel})]
	// A value is a copy, which the method may not write to then.
	if !w.n.byPointer(sel) && len(w.n.valuesOfKey(recv).written) > 0 {
		return false
	}
	return recv != "" && w.only(fn, in, recv, func(around ast.Node) bool {
		sel, ok := around.(*ast.SelectorExpr)
		if !ok {
			return false
		}
		s := w.n.info.Selections[sel]
		return s != nil && s.Kind() == types.FieldVal && len(s.Index()) == 1
	})
}

// onlyPointed: the function has its parameter in no other place than `*p`.
func (w *walker) onlyPointed(fn ast.Node, in *packages.Package, param string) bool {
	return w.only(fn, in, param, func(around ast.Node) bool { _, pointed := around.(*ast.StarExpr); return pointed })
}

// only: whatever is around the parameter in the function is so, and in no literal.
func (w *walker) only(fn ast.Node, in *packages.Package, param string, is func(ast.Node) bool) bool {
	info, pkg := w.n.info, w.n.pkg
	w.n.in(in)
	defer func() { w.n.info, w.n.pkg = info, pkg }()
	_, body := signatureOf(fn)
	only := true
	ast.PreorderStack(body, nil, func(node ast.Node, stack []ast.Node) bool {
		if id, ok := node.(*ast.Ident); ok {
			if v := w.n.plain(id); v != nil && w.n.key(v) == param {
				only = only && is(stack[len(stack)-1]) && !slices.ContainsFunc(stack, isFunction)
			}
		}
		return only
	})
	return only
}

func (w *walker) cleanup(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == "Cleanup" && len(call.Args) == 1 && w.n.testing(sel.X)
}

// givenBy is what a function gives that is not gone through.
func (w *walker) givenBy(call *ast.CallExpr, t types.Type) []contents {
	switch t := t.(type) {
	case nil:
		return nil
	case *types.Tuple:
		var out []contents
		for v := range t.Variables() {
			out = append(out, w.unknown(v.Type()))
		}
		return out
	}
	switch w.n.called(call) {
	case "errors.New", "fmt.Errorf":
		return []contents{notNil()}
	}
	return []contents{w.unknown(t)}
}

// subtest is a t.Run: the subtest passes.
func (w *walker) subtest(call *ast.CallExpr, sub ast.Expr, at *state) []result {
	passed := only(constant.MakeBool(true))
	var out []result
	for _, r := range w.eval(call.Args[0], at) {
		fn, in := w.functionOf(sub)
		switch {
		case fn == nil:
			for _, made := range w.eval(sub, r.at) {
				out = append(out, one(made.at, passed)...)
			}
		case w.parallel(fn):
			// It runs once the function around is done.
			w.anytime(pendingWalk{fn, in})
			out = append(out, one(w.escape(fn, in, r.at), passed)...)
		default:
			test := w.test
			w.test = nil
			ways := w.call(fn, in, nil, r.at)
			w.test = test
			out = append(out, w.throughAll(ways, pendingWalk{fn, in}, r.at, passed)...)
		}
	}
	return out
}

// throughAll are the ways past a function that something else calls once. Where it
// cannot pass, nobody knows what it would have written.
func (w *walker) throughAll(ways []result, fn pendingWalk, from *state, gives contents) []result {
	if len(ways) == 0 {
		return one(w.disturbed(from, fn), gives)
	}
	for i := range ways {
		ways[i].values = []contents{gives}
	}
	return w.tidyResults(ways)
}

// parallel: the test calls t.Parallel.
func (w *walker) parallel(fn ast.Node) bool {
	found := false
	ast.Inspect(fn, func(node ast.Node) bool {
		if lit, ok := node.(*ast.FuncLit); ok && ast.Node(lit) != fn {
			return false
		}
		if call, ok := node.(*ast.CallExpr); ok {
			sel, method := call.Fun.(*ast.SelectorExpr)
			found = found || method && sel.Sel.Name == "Parallel" && w.n.testing(sel.X)
		}
		return !found
	})
	return found
}

// setSetting is a call that changes the settings which os.Getenv gives.
func (w *walker) setSetting(call *ast.CallExpr, at *state) []result {
	out := w.evalAll(call.Args, at)
	path := w.setting(call)
	for i, r := range out {
		next := r.at.clone()
		switch {
		case path == "":
			maps.DeleteFunc(next.vals, func(key string, _ contents) bool { return strings.HasPrefix(key, "setting ") })
		case len(r.values) == 2:
			next.set(path, r.values[1])
		default:
			next.set(path, only(constant.MakeString("")))
		}
		out[i] = result{next, []contents{w.unknown(nil)}}
	}
	return out
}

func (w *walker) convert(from ast.Expr, to types.Type, at *state) []result {
	out := w.eval(from, at)
	basic, ok := to.Underlying().(*types.Basic)
	source, okFrom := w.n.info.TypeOf(from).Underlying().(*types.Basic)
	for i, r := range out {
		h := w.unknown(to)
		if ok && okFrom && r.values[0].set != nil {
			whole := basic.Info()&source.Info()&types.IsInteger != 0
			fit := !slices.ContainsFunc(r.values[0].set, func(k constant.Value) bool {
				return k == nothing || whole && !fits(k, basic)
			})
			if fit && (whole || basic.Info()&source.Info()&(types.IsString|types.IsBoolean) != 0) {
				h = r.values[0]
			}
		}
		out[i].values = []contents{h}
	}
	return out
}

// extreme is the greater of the two, or the less.
func extreme(greater bool, a, b contents) contents {
	op, limit := token.LSS, token.LEQ
	if greater {
		op, limit = token.GTR, token.GEQ
	}
	if a.set == nil {
		a, b = b, a
	}
	var out contents
	switch {
	case a.set == nil:
	case b.set == nil && len(a.set) == 1:
		out.bounds = []bound{{limit, a.set[0]}}
	case b.set != nil:
		for _, x := range a.set {
			for _, y := range b.set {
				if constant.Compare(y, op, x) {
					out = either(out.orOnly(y), only(y))
				} else {
					out = either(out.orOnly(x), only(x))
				}
			}
		}
	}
	return out
}

func (w *walker) builtin(call *ast.CallExpr, at *state) []result {
	name, _ := ast.Unparen(call.Fun).(*ast.Ident)
	t := w.n.info.TypeOf(call)
	var out []result
	if name != nil && (name.Name == "len" || name.Name == "cap") {
		out = w.look(call.Args[0], at)
	} else {
		out = w.evalAll(call.Args, at)
	}
	for i, r := range out {
		h := w.unknown(t)
		switch {
		case name == nil:
		case name.Name == "len" || name.Name == "cap":
			h = contents{bounds: []bound{{token.GEQ, constant.MakeInt64(0)}, {token.LEQ, constant.MakeInt64(maxCount)}}}
			if known, ok := r.at.vals[lengthOf(w.pathOf(call.Args[0]))]; ok {
				h = known
			} else if set := r.values[0].set; len(set) == 1 && set[0] == nothing {
				h = only(constant.MakeInt64(0))
			} else if len(set) == 1 && set[0].Kind() == constant.String {
				h = only(constant.MakeInt64(int64(len(constant.StringVal(set[0])))))
			}
		case name.Name == "new":
			h = notNil()
			if zero := zeroContents(w.n.info.TypeOf(call.Args[0])); w.n.info.Types[call.Args[0]].IsType() && !zero.blank() {
				h.parts = map[string]contents{"target": zero}
			}
		case name.Name == "make":
			h = notNil()
		case name.Name == "min" || name.Name == "max":
			h = r.values[0]
			for _, other := range r.values[1:] {
				h = extreme(name.Name == "max", h, other)
			}
			if h.blank() {
				h = w.unknown(t)
			}
		}
		out[i].values = []contents{h}
	}
	return out
}
