package alone

// walk.go: what the variables of the test files can hold at each check. The tests
// are gone through way by way, as they run when they pass: a way that comes to a
// failing statement ends there. Along a way a variable holds what it was given
// last, so what is written after a check, or was written over before it, is not
// among the values that the check can see (determined.go). The ways are kept apart
// until they are many, so that a check of one variable tells of the others that
// were given their values with it (`n, ok = 0, true`). A goto leads its way to the
// label, and back to it as often as a loop goes round.
//
// What a function that is not of the test files gives is unknown, and so is what a
// function changes that may run at any time (a goroutine, a handler): there a
// variable holds any value that it is given anywhere.

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"maps"
	"slices"
	"strings"

	"golang.org/x/tools/go/packages"
)

const (
	maxWays   = 32        // kept apart
	maxValues = 16        // of one variable
	maxRounds = 20        // of a loop, before what it writes is unknown
	maxDepth  = 12        // of calls
	maxSteps  = 20000     // of one test, before nothing is said of what it runs
	maxNested = 3         // structs in a struct
	maxCount  = 1<<31 - 1 // no loop of a test goes round more often, and no list is longer
)

// walker goes through the test files of the packages.
type walker struct {
	n        *neutraliser
	vars     map[string]*types.Var // by key
	passages map[string]*passage   // by the place of the check
	left     map[string]*state     // what holds after a statement
	given    map[string]contents   // what each variable is ever given
	writes   map[string]keys       // of functions, outside them
	done     map[string][]result   // calls of declared functions
	doings   map[string]doing      // of statements
	unsure   map[string]bool       // places of which nothing can be said
	escaped  map[string]bool       // functions that may run at any time
	shares   map[string]bool       // pointers to a struct that something else may have
	followed map[string]bool       // places where an address is taken for such a pointer alone
	pending  []pendingWalk
	queued   map[string]bool
	active   map[string]bool // functions that are being gone through
	steps    int
	frame    *frame
	test     *frame            // of the test that runs
	points   map[string]string // what the parameters and variables that are pointers point to
	label    string            // of the statement in hand
	wild     keys              // what a function writes that may run at any time
}

// passage is what the variables hold where a check is come to, and what is left of
// that when it holds.
type passage struct{ came, held *state }

type pendingWalk struct {
	fn ast.Node
	in *packages.Package
}

// frame is a function that is being gone through.
type frame struct {
	node    ast.Node
	results []result
	jumps   []jump
	last    []pendingWalk // what it runs when it is done, the last one first
}

type jump struct {
	op    token.Token // break, continue or goto
	label string
	at    *state
	from  token.Pos
}

// result is what an expression comes to on one way.
type result struct {
	at     *state
	values []contents
}

func one(at *state, h contents) []result { return []result{{at, []contents{h}}} }

// spent ends the walk of a test that takes too many steps.
type spent struct{}

// walk goes through the top-level tests of the parents, and then through what may
// run at any time.
func (n *neutraliser) walk(loaded []*packages.Package, parents []string) {
	w := &walker{
		n: n, vars: map[string]*types.Var{}, passages: map[string]*passage{}, left: map[string]*state{}, doings: map[string]doing{}, given: map[string]contents{}, writes: map[string]keys{}, done: map[string][]result{}, unsure: map[string]bool{},
		escaped: map[string]bool{}, points: map[string]string{}, shares: map[string]bool{}, followed: map[string]bool{}, queued: map[string]bool{}, active: map[string]bool{},
	}
	n.walked = w
	tests, others := w.sorted(w.functions(loaded), parents)
	for _, other := range others {
		w.wild.add(w.writesOutside(other)...)
	}
	for _, test := range tests {
		w.start(test)
	}
	for _, other := range others {
		w.anytime(other)
	}
	w.startPending()
}

// sorted are the tests of the parents, and what may run at any time.
func (w *walker) sorted(all []pendingWalk, parents []string) (tests, others []pendingWalk) {
	for _, one := range all {
		fn := one.fn.(*ast.FuncDecl)
		if fn.Recv == nil && slices.ContainsFunc(parents, func(name string) bool { return name == fn.Name.Name || Under(name, fn.Name.Name) }) {
			tests = append(tests, one)
		} else if fn.Recv != nil || w.escaped[w.n.at(fn)] {
			others = append(others, one)
		}
	}
	return tests, others
}

// startPending goes through what may run at any time, and what that adds.
func (w *walker) startPending() {
	for len(w.pending) > 0 {
		next := w.pending[0]
		w.pending = w.pending[1:]
		w.start(next)
	}
}

// functions are those of the test files, whose files are noted first.
func (w *walker) functions(loaded []*packages.Package) []pendingWalk {
	var all []pendingWalk
	seen := map[string]bool{}
	for _, p := range loaded {
		w.n.in(p)
		for _, file := range p.Syntax {
			if !w.n.tests[w.n.fset.Position(file.FileStart).Filename] || seen[w.n.at(file)] {
				continue
			}
			seen[w.n.at(file)] = true
			w.noteEscapes(file)
			w.followPointers(file)
			for _, decl := range file.Decls {
				if fn, ok := decl.(*ast.FuncDecl); ok && fn.Body != nil {
					all = append(all, pendingWalk{fn, p})
				}
			}
		}
	}
	return all
}

// noteEscapes notes the functions that are more than called: given to something
// that may call them at any time.
func (w *walker) noteEscapes(file *ast.File) {
	ast.PreorderStack(file, nil, func(node ast.Node, stack []ast.Node) bool {
		if id, ok := node.(*ast.Ident); ok && len(stack) > 0 {
			d, known := w.n.declarations[w.functionNamed(id)]
			if known && !w.onlyCalled(id, stack) {
				w.escaped[w.n.at(d.node)] = true
			}
		}
		return true
	})
	w.notePointers(file)
	ast.Inspect(file, func(node ast.Node) bool {
		if a, ok := node.(*ast.AssignStmt); ok && len(a.Lhs) == len(a.Rhs) {
			for i, from := range a.Rhs {
				w.noteKept(a.Lhs[i], from)
			}
		}
		return true
	})
}

// functionNamed is what the function that is used by this name goes by, "" for none.
func (w *walker) functionNamed(id *ast.Ident) string {
	switch f := w.n.info.Uses[id].(type) {
	case *types.Func:
		return f.FullName()
	case *types.Var:
		return w.n.key(f)
	}
	return ""
}

// onlyCalled: the function is called where it is named, or a new one is put there.
func (w *walker) onlyCalled(id *ast.Ident, stack []ast.Node) bool {
	var at ast.Node = id
	around := stack[len(stack)-1]
	if sel, ok := around.(*ast.SelectorExpr); ok && sel.Sel == id && len(stack) > 1 {
		at, around = sel, stack[len(stack)-2]
	}
	switch around := around.(type) {
	case *ast.CallExpr:
		return around.Fun == at || w.n.subtest(around) == at
	case *ast.AssignStmt:
		return slices.Contains(around.Lhs, ast.Expr(id))
	}
	return false
}

// noteKept: a function in a field or a variable of the package may be called from
// anywhere.
func (w *walker) noteKept(to, from ast.Expr) {
	if _, literal := from.(*ast.FuncLit); !literal {
		return
	}
	if v := w.n.plain(to); v == nil || v.Parent() == v.Pkg().Scope() {
		w.escaped[w.n.at(from)] = true
	}
}

// notePointers notes the variables that point to a struct which nothing else does:
// such a one is made for them, and they are never named but for a field of it.
func (w *walker) notePointers(file *ast.File) {
	ast.PreorderStack(file, nil, func(node ast.Node, stack []ast.Node) bool {
		id, ok := node.(*ast.Ident)
		if !ok {
			return true
		}
		if v, ok := w.n.info.ObjectOf(id).(*types.Var); ok && isPointer(v.Type()) && fieldsOf(v.Type()) != nil {
			key := w.n.key(v)
			w.shares[key] = w.shares[key] || !w.pointsAlone(id, stack)
		}
		return true
	})
}

// pointsAlone: a struct is made for the variable where it is named, or the variable
// is named for a field.
func (w *walker) pointsAlone(id *ast.Ident, stack []ast.Node) bool {
	switch around := stack[len(stack)-1].(type) {
	case *ast.SelectorExpr:
		fn, in := w.functionOf(around)
		if call, ok := stack[max(len(stack)-2, 0)].(*ast.CallExpr); ok && call.Fun == around && fn != nil {
			return w.keepsFields(around, fn, in)
		}
		return w.selectsOwn(around, types.FieldVal)
	case *ast.AssignStmt:
		from := w.definedAs(id, around)
		return from != nil && makesStruct(from)
	}
	return false
}

// definedAs is what the assignment defines the variable as, nil when it does not by
// one value.
func (w *walker) definedAs(id *ast.Ident, a *ast.AssignStmt) ast.Expr {
	i := slices.Index(a.Lhs, ast.Expr(id))
	if i < 0 || w.n.info.Defs[id] == nil || len(a.Lhs) != len(a.Rhs) {
		return nil
	}
	return a.Rhs[i]
}

// followPointers notes what the variables point to that are given an address once
// (`at := &n`, `at := new(int)`), and are never named but for what is there: `*at`.
func (w *walker) followPointers(file *ast.File) {
	found := pointersTo{to: map[string]string{}, taken: map[string]string{}, other: map[string]bool{}}
	ast.PreorderStack(file, nil, func(node ast.Node, stack []ast.Node) bool {
		if id, ok := node.(*ast.Ident); ok {
			if v := w.n.plain(id); v != nil && isPointer(v.Type()) && fieldsOf(v.Type()) == nil {
				w.notePointer(found, v, id, stack[len(stack)-1])
			}
		}
		return true
	})
	for key, path := range found.to {
		if !found.other[key] {
			w.points[key] = path
			w.followed[found.taken[key]] = true
		}
	}
}

// pointersTo are what the variables point to, where the address of that is taken,
// and which are named for something else.
type pointersTo struct {
	to, taken map[string]string
	other     map[string]bool
}

// notePointer notes the variable where it is named.
func (w *walker) notePointer(found pointersTo, v *types.Var, id *ast.Ident, around ast.Node) {
	key := w.n.key(v)
	switch around := around.(type) {
	case *ast.StarExpr:
		return
	case *ast.AssignStmt:
		if from := w.definedAs(id, around); from != nil {
			w.vars[key] = v
			if path, at := w.pointed(key, from); path != "" {
				found.to[key], found.taken[key] = path, at
				return
			}
		}
	}
	found.other[key] = true
}

// pointed is what the variable points to that is defined as from, "" when it is not
// known, and where the address is taken.
func (w *walker) pointed(key string, from ast.Expr) (path, at string) {
	switch from := ast.Unparen(from).(type) {
	case *ast.UnaryExpr:
		if path := w.pathOf(from.X); from.Op == token.AND && !strings.Contains(path, "elements") {
			return path, w.n.at(from)
		}
	case *ast.CallExpr:
		if w.n.info.Types[from.Fun].IsBuiltin() {
			return "target of " + key, ""
		}
	}
	return "", ""
}

func isPointer(t types.Type) bool {
	_, ok := t.Underlying().(*types.Pointer)
	return ok
}

// makesStruct: the expression is `&T{…}`.
func makesStruct(e ast.Expr) bool {
	address, ok := ast.Unparen(e).(*ast.UnaryExpr)
	if !ok || address.Op != token.AND {
		return false
	}
	_, ok = address.X.(*ast.CompositeLit)
	return ok
}

// anytime has the function gone through once more, with its variables from outside
// holding anything that they are ever given.
func (w *walker) anytime(fn pendingWalk) {
	if at := w.n.at(fn.fn); !w.queued[at] {
		w.queued[at] = true
		w.pending = append(w.pending, fn)
	}
}

func (w *walker) start(fn pendingWalk) {
	n := w.n
	info, pkg := n.info, n.pkg
	n.in(fn.in)
	w.steps, w.active, w.frame, w.test, w.label = 0, map[string]bool{}, nil, nil, ""
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(spent); !ok {
				panic(r)
			}
			n.in(fn.in)
			w.giveUp(fn.fn, map[string]bool{})
		}
		n.info, n.pkg = info, pkg
	}()
	from := (&state{}).clone()
	for _, key := range w.wild {
		from.loose[key] = true
	}
	w.run(fn.fn, nil, from)
}

// giveUp says nothing of the checks in the function and in what it calls.
func (w *walker) giveUp(fn ast.Node, seen map[string]bool) {
	ast.Inspect(fn, func(node ast.Node) bool {
		if s, ok := node.(ast.Stmt); ok {
			w.unsure[w.n.at(s)] = true
		}
		return true
	})
	w.functionsIn(fn, seen, func(called pendingWalk) {
		w.n.in(called.in)
		w.giveUp(called.fn, seen)
	})
}

// passageAt is what is known of the check there, nil for nothing.
func (w *walker) passageAt(node ast.Node) *passage {
	if w == nil || w.unsure[w.n.at(node)] {
		return nil
	}
	return w.passages[w.n.at(node)]
}

func (w *walker) note(node ast.Node, came *state, held []*state) {
	at := w.n.at(node)
	p := w.passages[at]
	if p == nil {
		p = &passage{}
		w.passages[at] = p
	}
	p.came = w.join(p.came, came)
	for _, s := range held {
		p.held = w.join(p.held, s)
	}
}

// noteDone is the same for a statement that is done: the checks of the functions
// that it calls hold.
func (w *walker) noteDone(s ast.Stmt, came *state, left []*state) {
	does := w.does(s)
	if does.calls {
		w.note(s, came, left)
	}
	if does.tests {
		for _, after := range left {
			w.left[w.n.at(s)] = w.join(w.left[w.n.at(s)], after.settled())
		}
	}
}

// leftAt is what the variables hold after the statement, nil when that is not
// known.
func (w *walker) leftAt(s ast.Stmt) *state {
	if w.unsure[w.n.at(s)] {
		return nil
	}
	return w.left[w.n.at(s)]
}

// doing is what a statement does itself, but for the literals in it.
type doing struct {
	calls bool // functions of the test files
	tests bool // it runs subtests
}

func (w *walker) does(s ast.Stmt) doing {
	at := w.n.at(s)
	does, known := w.doings[at]
	if known {
		return does
	}
	var looked ast.Node = s
	if s, ok := s.(*ast.IfStmt); ok {
		looked = s.Cond
	}
	ast.Inspect(looked, func(node ast.Node) bool {
		if call, ok := node.(*ast.CallExpr); ok {
			fn, _ := w.functionOf(call.Fun)
			does.calls = does.calls || fn != nil
			does.tests = does.tests || w.n.subtest(call) != nil
		}
		_, literal := node.(*ast.FuncLit)
		return !literal
	})
	w.doings[at] = does
	return does
}

// writesIn are the variables that the code writes to, or the functions that it
// names.
func (w *walker) writesIn(node ast.Node) keys {
	on := map[string]*types.Var{}
	w.gather(node, on, map[string]bool{})
	return slices.Sorted(maps.Keys(on))
}

// gather notes the variables that are written to, with the one that each is a field
// of.
func (w *walker) gather(node ast.Node, on map[string]*types.Var, seen map[string]bool) {
	write := func(e ast.Expr) { w.noteWritten(e, on) }
	w.n.writesIn(node, write)
	ast.Inspect(node, func(node ast.Node) bool {
		if s, ok := node.(*ast.RangeStmt); ok && s.Tok == token.ASSIGN {
			for _, e := range without([]ast.Expr{s.Key, s.Value}, func(e ast.Expr) bool { return e == nil }) {
				write(e)
			}
		}
		return true
	})
	w.functionsIn(node, seen, func(fn pendingWalk) {
		w.n.in(fn.in)
		w.gather(fn.fn, on, seen)
	})
}

func (w *walker) noteWritten(e ast.Expr, on map[string]*types.Var) {
	path, root := w.pathOf(e), w.n.root(e)
	switch {
	case path != "":
		root = w.vars[rootOf(path)]
	case root != nil:
		path = w.n.key(root)
		w.vars[path] = root
	}
	if root != nil {
		on[path] = root
	}
}

// functionsIn does it with each declared function that the code names, and each
// literal that has a name, once.
func (w *walker) functionsIn(node ast.Node, seen map[string]bool, do func(pendingWalk)) {
	info, pkg := w.n.info, w.n.pkg
	ast.Inspect(node, func(node ast.Node) bool {
		id, ok := node.(*ast.Ident)
		if !ok {
			return true
		}
		name := w.n.called(&ast.CallExpr{Fun: id})
		if d, ok := w.n.declarations[name]; ok && !seen[w.n.at(d.node)] {
			seen[w.n.at(d.node)] = true
			do(pendingWalk{d.node, d.in})
			w.n.info, w.n.pkg = info, pkg
		}
		return true
	})
}

// ---- functions

// run goes through a function, on one way for each way through it that comes to
// its end. given are its arguments, nil when they are unknown.
func (w *walker) run(fn ast.Node, given []contents, from *state) []result {
	at := w.n.at(fn)
	w.active[at] = true
	outer, test, label := w.frame, w.test, w.label
	f := &frame{node: fn}
	w.frame, w.label = f, ""
	if w.test == nil {
		w.test = f
	}
	defer func() {
		w.frame, w.test, w.label = outer, test, label
		delete(w.active, at)
	}()
	of, body := signatureOf(fn)
	in := from.clone()
	w.giveParameters(in, of.Params, given)
	if of.Results != nil {
		for _, field := range of.Results.List {
			for _, name := range field.Names {
				w.giveZero(in, name)
			}
		}
	}
	for _, end := range w.list(body.List, []*state{in}) {
		f.results = append(f.results, result{at: end})
	}
	if recovers(body) {
		// It may be left from anywhere.
		f.results = append(f.results, result{at: w.disturbed(from, pendingWalk{fn, w.packageOf()})})
	}
	out := w.atLast(f)
	for i := range out {
		out[i].at = w.without(out[i].at, fn)
	}
	return out
}

// giveParameters gives the parameters the arguments, those that are known.
func (w *walker) giveParameters(in *state, params *ast.FieldList, given []contents) {
	i := 0
	for _, field := range params.List {
		_, variadic := field.Type.(*ast.Ellipsis)
		for _, name := range field.Names {
			h := w.unknown(w.n.info.TypeOf(field.Type))
			if i < len(given) && !variadic {
				h = given[i]
			}
			w.give(in, name, h)
			i++
		}
		if len(field.Names) == 0 {
			i++
		}
	}
}

// atLast are the ways past what the function put off until it is done. Not every
// way may have put it off.
func (w *walker) atLast(f *frame) []result {
	out := f.results
	of, _ := signatureOf(f.node)
	for _, put := range slices.Backward(f.last) {
		writes := w.writesOutside(put)
		if slices.ContainsFunc(w.n.namesOf(of.Results), func(key string) bool { return slices.Contains(writes, key) }) {
			for i := range out {
				out[i].values = nil
			}
		}
		for _, r := range slices.Clone(out) {
			for _, end := range w.call(put.fn, put.in, nil, r.at) {
				out = append(out, result{end.at, r.values})
			}
		}
		out = w.tidyResults(out)
	}
	return out
}

// recovers: a panic in the function may be no end of the test.
func recovers(body *ast.BlockStmt) bool {
	found := false
	ast.Inspect(body, func(node ast.Node) bool {
		if call, ok := node.(*ast.CallExpr); ok {
			name, _ := call.Fun.(*ast.Ident)
			found = found || name != nil && name.Name == "recover"
		}
		return !found
	})
	return found
}

func signatureOf(fn ast.Node) (*ast.FuncType, *ast.BlockStmt) {
	if decl, ok := fn.(*ast.FuncDecl); ok {
		return decl.Type, decl.Body
	}
	lit := fn.(*ast.FuncLit)
	return lit.Type, lit.Body
}

// call goes through a function of the test files that is called there, but for one
// that calls itself.
func (w *walker) call(fn ast.Node, in *packages.Package, given []contents, from *state) []result {
	at := w.n.at(fn)
	if w.active[at] || len(w.active) > maxDepth {
		w.anytime(pendingWalk{fn, in})
		return []result{{at: w.disturbed(from, pendingWalk{fn, in})}}
	}
	info, pkg := w.n.info, w.n.pkg
	w.n.in(in)
	defer func() { w.n.info, w.n.pkg = info, pkg }()
	if w.test == nil || w.seesOutside(fn) {
		return w.tidyResults(w.run(fn, given, from))
	}
	// A declared function sees nothing of its caller's but what it is given, and
	// does the same with the same.
	out := w.callOnce(at, fn, given, w.shared(from))
	back := make([]result, len(out))
	for i, r := range out {
		back[i] = result{w.withShared(from, r.at), slices.Clone(r.values)}
	}
	return back
}

// seesOutside: the function is a literal, or is given what points to a variable.
func (w *walker) seesOutside(fn ast.Node) bool {
	decl, ok := fn.(*ast.FuncDecl)
	if !ok {
		return true
	}
	params := w.n.paramsAround([]ast.Node{fn})
	if decl.Recv != nil {
		params = append(params, w.n.namesOf(decl.Recv)...)
	}
	return slices.ContainsFunc(params, func(p string) bool { return w.points[p] != "" })
}

// callOnce is run, or what it gave for the same before.
func (w *walker) callOnce(at string, fn ast.Node, given []contents, shared *state) []result {
	id := at + "\n" + shared.id()
	for _, h := range given {
		id += "|" + h.id()
	}
	if given == nil {
		id += "?"
	}
	if out, known := w.done[id]; known {
		return out
	}
	results, last := len(w.test.results), len(w.test.last)
	out := w.tidyResults(w.run(fn, given, shared))
	if len(w.test.results) == results && len(w.test.last) == last {
		w.done[id] = out
	}
	return out
}

// ofPackage: what goes by the key is seen by every function.
func (w *walker) ofPackage(key string) bool {
	v := w.vars[rootOf(key)]
	return v == nil || v.Parent() == v.Pkg().Scope()
}

// shared is what of the state every function sees.
func (w *walker) shared(from *state) *state {
	out := from.clone()
	maps.DeleteFunc(out.vals, func(key string, _ contents) bool { return !w.ofPackage(key) })
	maps.DeleteFunc(out.loose, func(key string, _ bool) bool { return !w.ofPackage(key) })
	return out
}

// withShared is the state with what a function left of what it shares.
func (w *walker) withShared(from, left *state) *state {
	out := from.clone()
	maps.DeleteFunc(out.vals, func(key string, _ contents) bool { return w.ofPackage(key) })
	left = w.shared(left)
	maps.Copy(out.vals, left.vals)
	maps.Copy(out.loose, left.loose)
	return out
}

// disturbed is the state with what the function writes outside it unknown.
func (w *walker) disturbed(from *state, fn pendingWalk) *state {
	out := from.clone()
	for _, key := range w.writesOutside(fn) {
		out.forget(key)
		w.put(out, key, contents{})
	}
	return out
}

// writesOutside are the variables from outside the function that it writes to.
func (w *walker) writesOutside(fn pendingWalk) keys {
	at := w.n.at(fn.fn)
	if on, known := w.writes[at]; known {
		return on
	}
	info, pkg := w.n.info, w.n.pkg
	w.n.in(fn.in)
	defer func() { w.n.info, w.n.pkg = info, pkg }()
	all := map[string]*types.Var{}
	w.gather(fn.fn, all, map[string]bool{at: true})
	maps.DeleteFunc(all, func(_ string, of *types.Var) bool { return fn.fn.Pos() <= of.Pos() && of.Pos() < fn.fn.End() })
	w.writes[at] = slices.Sorted(maps.Keys(all))
	return w.writes[at]
}

// escape has a function run at any time from here on: what it writes holds any
// value that it is ever given.
func (w *walker) escape(fn ast.Node, in *packages.Package, from *state) *state {
	w.anytime(pendingWalk{fn, in})
	out := from.clone()
	for _, key := range w.writesOutside(pendingWalk{fn, in}) {
		out.loosen(key)
	}
	return out
}

// packageOf is the package in hand.
func (w *walker) packageOf() *packages.Package {
	return &packages.Package{Types: w.n.pkg, TypesInfo: w.n.info}
}

// ---- statements

// list goes through the statements, and once more from each label that a goto
// after it jumps to, until nothing new comes of it.
func (w *walker) list(list []ast.Stmt, ways []*state) []*state {
	ways = w.listFrom(list, 0, ways, nil)
	back := &jumpedBack{seen: map[string]bool{}}
	for ; ; back.rounds++ {
		at := slices.IndexFunc(list, func(s ast.Stmt) bool {
			return slices.ContainsFunc(w.frame.jumps, func(j jump) bool { return j.op == token.GOTO && j.label == labelOf(s) })
		})
		if at < 0 {
			return w.tidy(ways)
		}
		ways = append(ways, w.listFrom(list, at, nil, back)...)
	}
}

// jumpedBack is what came by a goto to a statement before it.
type jumpedBack struct {
	seen   map[string]bool // the ways that came to a label
	rounds int
}

// listFrom goes through the list from there on, with the ways that jump to a label
// on the way.
func (w *walker) listFrom(list []ast.Stmt, from int, ways []*state, back *jumpedBack) []*state {
	for i := from; i < len(list); i++ {
		if more := w.jumpedTo(list, i, back); len(more) > 0 {
			ways = w.tidy(append(slices.Clone(ways), more...))
		}
		if len(ways) > 0 {
			ways = w.each(list[i], ways)
		}
	}
	return ways
}

// jumpedTo are the ways that a goto brings to the statement of the list, without
// the variables of the block that they left. Once jumps went back, those that came
// before are left out, and after many rounds, as in a loop, what is written from
// the label on is unknown.
func (w *walker) jumpedTo(list []ast.Stmt, at int, back *jumpedBack) []*state {
	label := labelOf(list[at])
	if label == "" {
		return nil
	}
	var out []*state
	for _, j := range w.jumpsOf(token.GOTO, label) {
		way := w.leavingBlock(j, list, at)
		if back == nil {
			out = append(out, way)
			continue
		}
		if back.rounds > maxRounds {
			way = w.disturbedBy(way, list[at:]...)
		}
		if id := label + "\n" + way.id(); !back.seen[id] {
			back.seen[id] = true
			out = append(out, way)
		}
	}
	return out
}

// leavingBlock is the way of a jump to the statement of the list, without the
// variables that are not there any more.
func (w *walker) leavingBlock(j jump, list []ast.Stmt, at int) *state {
	if j.from > list[at].Pos() {
		return w.withoutThose(j.at, list[at].Pos(), list[len(list)-1].End()) // they are declared again
	}
	if i := slices.IndexFunc(list, func(s ast.Stmt) bool { return s.Pos() <= j.from && j.from < s.End() }); i >= 0 {
		return w.without(j.at, list[i])
	}
	return j.at
}

// labelOf is the label of the statement, "" for none.
func labelOf(s ast.Stmt) string {
	if s, ok := s.(*ast.LabeledStmt); ok {
		return s.Label.Name
	}
	return ""
}

// block is a list with variables of its own.
func (w *walker) block(node ast.Node, list []ast.Stmt, ways []*state) []*state {
	return w.leaving(w.list(list, ways), node)
}

func (w *walker) each(s ast.Stmt, ways []*state) []*state {
	if s == nil {
		return ways
	}
	label := w.label
	var out []*state
	for _, at := range ways {
		w.label = label
		out = append(out, w.statement(s, at.settled())...)
	}
	w.label = ""
	return w.tidy(out)
}

func (w *walker) statement(s ast.Stmt, at *state) []*state {
	if w.steps++; w.steps > maxSteps {
		panic(spent{})
	}
	if w.n.failing(s) != nil {
		return nil
	}
	label := w.label
	w.label = ""
	switch s := s.(type) {
	case *ast.LabeledStmt:
		w.label = s.Label.Name
		out := w.each(s.Stmt, []*state{at})
		return w.leaving(append(out, w.taken(token.BREAK, s.Label.Name)...), s)
	case *ast.ReturnStmt:
		w.returns(s, at)
		return nil
	case *ast.BranchStmt:
		return w.jump(s, at)
	case *ast.ForStmt, *ast.RangeStmt:
		return w.loop(s, label, at)
	}
	return w.simple(s, at)
}

// jump is a goto, a break or a continue.
func (w *walker) jump(s *ast.BranchStmt, at *state) []*state {
	if s.Tok == token.FALLTHROUGH {
		return []*state{at}
	}
	name := ""
	if s.Label != nil {
		name = s.Label.Name
	}
	w.frame.jumps = append(w.frame.jumps, jump{s.Tok, name, at, s.Pos()})
	return nil
}

// simple is statement for one without statements in it, and for a branching.
func (w *walker) simple(s ast.Stmt, at *state) []*state {
	switch s := s.(type) {
	case *ast.ExprStmt, *ast.AssignStmt, *ast.DeclStmt:
		return w.noted(s, at)
	case *ast.IncDecStmt:
		return w.count(s, at)
	case *ast.SendStmt:
		return statesOf(w.evalAll([]ast.Expr{s.Chan, s.Value}, at))
	case *ast.GoStmt:
		return w.later(s.Call, at, true)
	case *ast.DeferStmt:
		return w.later(s.Call, at, false)
	}
	return w.branching(s, at)
}

// branching is statement for one that takes one of several ways.
func (w *walker) branching(s ast.Stmt, at *state) []*state {
	switch s := s.(type) {
	case *ast.BlockStmt:
		return w.block(s, s.List, []*state{at})
	case *ast.IfStmt:
		return w.branch(s, at)
	case *ast.SwitchStmt:
		return w.choose(s, at)
	case *ast.TypeSwitchStmt:
		return w.chooseType(s, at)
	case *ast.SelectStmt:
		var out []*state
		for _, clause := range s.Body.List {
			clause := clause.(*ast.CommClause)
			out = append(out, w.block(clause, clause.Body, w.each(clause.Comm, []*state{at}))...)
		}
		return append(out, w.taken(token.BREAK, "")...)
	}
	return []*state{at}
}

// noted is statement for one whose ways are kept (noteDone).
func (w *walker) noted(s ast.Stmt, at *state) []*state {
	var out []*state
	switch s := s.(type) {
	case *ast.AssignStmt:
		out = w.assign(s, at)
	case *ast.DeclStmt:
		out = w.declare(s, at)
	case *ast.ExprStmt:
		call, ok := s.X.(*ast.CallExpr)
		if !ok {
			return statesOf(w.eval(s.X, at))
		}
		if ends, returns := w.ends(call); ends {
			if returns {
				for _, r := range w.eval(call, at) {
					w.test.results = append(w.test.results, result{at: r.at})
				}
			}
			return nil
		}
		out = statesOf(w.eval(call, at))
	}
	w.noteDone(s, at, out)
	return out
}

// count is `n++` or `n--`.
func (w *walker) count(s *ast.IncDecStmt, at *state) []*state {
	op := token.ADD
	if s.Tok == token.DEC {
		op = token.SUB
	}
	var out []*state
	for _, r := range w.eval(s.X, at) {
		next := r.at.clone()
		w.give(next, s.X, w.compute(r.values[0], op, only(constant.MakeInt64(1)), w.n.info.TypeOf(s.X)))
		out = append(out, next)
	}
	return out
}

// taken are the ways that a break or a continue brings here.
func (w *walker) taken(op token.Token, label string) []*state {
	var out []*state
	for _, j := range w.jumpsOf(op, label) {
		out = append(out, j.at)
	}
	return out
}

func (w *walker) jumpsOf(op token.Token, label string) []jump {
	var out []jump
	w.frame.jumps = slices.DeleteFunc(w.frame.jumps, func(j jump) bool {
		if j.op != op || j.label != label {
			return false
		}
		out = append(out, j)
		return true
	})
	return out
}

// leaving are the ways past the end of the node, without the variables in it.
func (w *walker) leaving(ways []*state, node ast.Node) []*state {
	for i := range ways {
		ways[i] = w.without(ways[i], node)
	}
	return w.tidy(ways)
}

func statesOf(results []result) []*state {
	var out []*state
	for _, r := range results {
		out = append(out, r.at)
	}
	return out
}

// ends: nothing after the call runs. returns: the test ends well there.
func (w *walker) ends(call *ast.CallExpr) (ends, returns bool) {
	switch w.n.called(call) {
	case "os.Exit", "log.Fatal", "log.Fatalf", "log.Fatalln", "log.Panic", "log.Panicf", "log.Panicln":
		return true, false
	case "runtime.Goexit":
		return true, true
	}
	switch fun := call.Fun.(type) {
	case *ast.Ident:
		return w.n.info.ObjectOf(fun) == types.Universe.Lookup("panic"), false
	case *ast.SelectorExpr:
		skips := w.n.testing(fun.X) && slices.Contains([]string{"Skip", "Skipf", "SkipNow"}, fun.Sel.Name)
		return skips, skips
	}
	return false, false
}

func (w *walker) assign(s *ast.AssignStmt, at *state) []*state {
	var out []*state
	if s.Tok != token.ASSIGN && s.Tok != token.DEFINE {
		for _, r := range w.evalAll([]ast.Expr{s.Lhs[0], s.Rhs[0]}, at) {
			next := r.at.clone()
			w.give(next, s.Lhs[0], w.compute(r.values[0], plainOp(s.Tok), r.values[1], w.n.info.TypeOf(s.Lhs[0])))
			out = append(out, next)
		}
		return out
	}
	var results []result
	if len(s.Rhs) == 1 && len(s.Lhs) > 1 {
		results = w.eval(s.Rhs[0], at)
	} else {
		results = w.evalAll(s.Rhs, at)
	}
	for _, r := range results {
		out = append(out, w.giveAll(r, s.Lhs, s.Rhs))
	}
	return out
}

// giveAll gives the names what the values from there came to.
func (w *walker) giveAll(r result, names, from []ast.Expr) *state {
	next := r.at.clone()
	for _, to := range names {
		// What stands beside a name in it runs too: `list[f()] = 1`.
		if w.pathOf(to) == "" {
			for _, inner := range w.eval(to, next) {
				next = inner.at.clone()
				break
			}
		}
	}
	for i, to := range names {
		h := w.unknown(w.n.info.TypeOf(to))
		if len(r.values) == len(names) {
			h = r.values[i]
		}
		if len(from) == len(names) {
			h = w.inInterface(h, to, from[i])
		}
		w.give(next, to, h)
	}
	return next
}

func (w *walker) declare(s *ast.DeclStmt, at *state) []*state {
	decl, ok := s.Decl.(*ast.GenDecl)
	if !ok || decl.Tok != token.VAR {
		return []*state{at}
	}
	ways := []*state{at}
	for _, spec := range decl.Specs {
		var out []*state
		for _, at := range ways {
			out = append(out, w.declareVars(spec.(*ast.ValueSpec), at)...)
		}
		ways = w.tidy(out)
	}
	return ways
}

func (w *walker) declareVars(spec *ast.ValueSpec, at *state) []*state {
	if len(spec.Values) == 0 {
		next := at.clone()
		for _, name := range spec.Names {
			w.giveZero(next, name)
		}
		return []*state{next}
	}
	var results []result
	if len(spec.Values) == 1 {
		results = w.eval(spec.Values[0], at)
	} else {
		results = w.evalAll(spec.Values, at)
	}
	var names []ast.Expr
	for _, name := range spec.Names {
		names = append(names, name)
	}
	var out []*state
	for _, r := range results {
		out = append(out, w.giveAll(r, names, spec.Values))
	}
	return out
}

// later is a call that is put off, or made beside what follows.
func (w *walker) later(call *ast.CallExpr, at *state, beside bool) []*state {
	ways := statesOf(w.evalAll(call.Args, at))
	fn, in := w.functionOf(call.Fun)
	if fn == nil {
		return w.laterUnknown(call, ways)
	}
	if sel, ok := call.Fun.(*ast.SelectorExpr); ok && w.n.info.Selections[sel] != nil {
		for i := range ways {
			ways[i] = w.addressed(ways[i], sel.X)
		}
	}
	if !beside {
		w.frame.last = append(w.frame.last, pendingWalk{fn, in})
		return ways
	}
	for i := range ways {
		ways[i] = w.escape(fn, in, ways[i])
	}
	return ways
}

// laterUnknown is later for a function that is not of the test files.
func (w *walker) laterUnknown(call *ast.CallExpr, ways []*state) []*state {
	if _, method := call.Fun.(*ast.SelectorExpr); !method {
		return ways
	}
	var out []*state
	for _, way := range ways {
		out = append(out, statesOf(w.eval(call.Fun, way))...)
	}
	return out
}

// functionOf is the function of the test files that the expression is or names.
func (w *walker) functionOf(e ast.Expr) (ast.Node, *packages.Package) {
	e = ast.Unparen(e)
	if lit, ok := e.(*ast.FuncLit); ok {
		return lit, w.packageOf()
	}
	name := w.n.called(&ast.CallExpr{Fun: e})
	if d, ok := w.n.declarations[name]; ok && !w.n.several[name] {
		return d.node, d.in
	}
	if g := w.n.given[name]; g != nil && g.once() && !w.n.several[g.function] {
		d := w.n.declarations[g.function]
		return d.node, d.in
	}
	return nil, nil
}

func (w *walker) returns(s *ast.ReturnStmt, at *state) {
	switch {
	case len(s.Results) == 0:
		of, _ := signatureOf(w.frame.node)
		r := result{at: at}
		if of.Results != nil {
			for _, field := range of.Results.List {
				for _, name := range field.Names {
					r.values = append(r.values, w.holds(at, w.pathOf(name), w.n.info.TypeOf(name)))
				}
			}
		}
		w.frame.results = append(w.frame.results, r)
	case len(s.Results) == 1:
		w.frame.results = append(w.frame.results, w.eval(s.Results[0], at)...)
	default:
		w.frame.results = append(w.frame.results, w.evalAll(s.Results, at)...)
	}
}

func (w *walker) branch(s *ast.IfStmt, at *state) []*state {
	var out []*state
	c := w.n.checks[w.n.at(s)]
	for _, in := range w.each(s.Init, []*state{at}) {
		yes, no := w.split(s.Cond, in)
		if c != nil {
			held := no
			if c.want {
				held = yes
			}
			w.note(s, in, held)
		}
		out = append(out, w.block(s.Body, s.Body.List, w.tidy(yes))...)
		if s.Else != nil {
			no = w.each(s.Else, w.tidy(no))
		}
		out = append(out, no...)
	}
	out = w.leaving(out, s)
	if w.does(s).tests {
		w.noteDone(s, at, out)
	}
	return out
}

func (w *walker) choose(s *ast.SwitchStmt, at *state) []*state {
	var out []*state
	path := "tag of " + w.n.at(s) // for a tag that is no variable
	for _, in := range w.each(s.Init, []*state{at}) {
		if s.Tag == nil {
			out = append(out, w.clauses(s, in, in, "")...)
			continue
		}
		for _, r := range w.eval(s.Tag, in) {
			tag, tagged := w.pathOf(s.Tag), r.at
			if tag == "" {
				tag, tagged = path, tagged.clone()
				tagged.set(path, r.values[0])
			}
			out = append(out, w.clauses(s, in, tagged, tag)...)
		}
	}
	out = append(out, w.taken(token.BREAK, "")...)
	for i := range out {
		out[i] = out[i].clone()
		out[i].forget(path)
	}
	return w.leaving(out, s)
}

// chooseType goes through a switch on a type.
func (w *walker) chooseType(s *ast.TypeSwitchStmt, at *state) []*state {
	var asked ast.Expr
	switch a := s.Assign.(type) {
	case *ast.ExprStmt:
		asked = a.X
	case *ast.AssignStmt:
		asked = a.Rhs[0]
	}
	asked = ast.Unparen(asked).(*ast.TypeAssertExpr).X
	var out []*state
	for _, in := range w.each(s.Init, []*state{at}) {
		for _, r := range w.eval(asked, in) {
			out = append(out, w.typeCases(s, asked, r)...)
		}
	}
	return w.leaving(append(out, w.taken(token.BREAK, "")...), s)
}

// typeCases are the ways through the cases for what the switch asks of.
func (w *walker) typeCases(s *ast.TypeSwitchStmt, asked ast.Expr, r result) []*state {
	var out []*state
	enter := func(clause *ast.CaseClause, h contents) {
		out = append(out, w.block(clause, clause.Body, []*state{w.named(clause, r.at, h)})...)
	}
	for _, clause := range s.Body.List {
		clause := clause.(*ast.CaseClause)
		for _, c := range clause.List {
			h, may, sure := w.isCaseType(r, asked, c)
			if !may {
				continue
			}
			if len(clause.List) > 1 {
				h = r.values[0]
			}
			enter(clause, h)
			if sure {
				return out // none is left for the cases after it
			}
		}
	}
	at := slices.IndexFunc(s.Body.List, func(clause ast.Stmt) bool { return clause.(*ast.CaseClause).List == nil })
	if at < 0 {
		return append(out, r.at)
	}
	enter(s.Body.List[at].(*ast.CaseClause), r.values[0])
	return out
}

// isCaseType is isOf for a case, which may be nil.
func (w *walker) isCaseType(r result, asked, c ast.Expr) (h contents, may, sure bool) {
	if !w.n.info.Types[c].IsNil() {
		return w.isOf(r, asked, w.n.info.TypeOf(c))
	}
	set := r.values[0].set
	may = len(set) == 0 || slices.Contains(set, nothing)
	return r.values[0], may, may && len(set) == 1
}

// named gives the variable of a switch on a type what it holds in the clause.
func (w *walker) named(clause *ast.CaseClause, at *state, h contents) *state {
	v := w.n.info.Implicits[clause]
	if v == nil {
		return at
	}
	key, out := w.n.key(v), at.clone()
	w.vars[key] = v.(*types.Var)
	out.forget(key)
	w.put(out, key, contents{set: h.set, bounds: h.bounds})
	return out
}

// clauses goes through the cases of a switch. path is the tag's, "" for a switch
// without one.
func (w *walker) clauses(s *ast.SwitchStmt, came, at *state, path string) []*state {
	left := []*state{at}
	entered := make([][]*state, len(s.Body.List))
	other := -1
	for i, clause := range s.Body.List {
		if clause := clause.(*ast.CaseClause); clause.List == nil {
			other = i
		} else {
			entered[i], left = w.enter(s, clause, left, path)
		}
	}
	if other >= 0 {
		entered[other], left = left, nil
	}
	if path != "" {
		held := slices.Clone(left)
		for i, clause := range s.Body.List {
			if w.n.fails(clause.(*ast.CaseClause).Body) == nil {
				held = append(held, entered[i]...)
			}
		}
		w.note(s, came, held)
	}
	return append(left, w.throughCases(s, entered)...)
}

// enter are the ways that take the case, and those that do not.
func (w *walker) enter(s *ast.SwitchStmt, clause *ast.CaseClause, reached []*state, path string) (entered, left []*state) {
	left = reached
	for _, c := range clause.List {
		var no []*state
		for _, in := range left {
			yes, not := w.isCase(s, c, in, path)
			entered = append(entered, yes...)
			no = append(no, not...)
		}
		left = w.tidy(no)
	}
	if check := w.n.checks[w.n.at(clause)]; check != nil {
		held := left
		if check.want {
			held = entered
		}
		for _, in := range reached {
			w.note(clause, in, nil)
		}
		w.noteHeld(clause, held)
	}
	return entered, left
}

// throughCases are the ways through the bodies of the cases.
func (w *walker) throughCases(s *ast.SwitchStmt, entered [][]*state) []*state {
	var out []*state
	for i, clause := range s.Body.List {
		clause := clause.(*ast.CaseClause)
		end := w.block(clause, clause.Body, w.tidy(entered[i]))
		if slices.ContainsFunc(clause.Body, isFallthrough) {
			entered[i+1] = append(entered[i+1], end...)
			continue
		}
		out = append(out, end...)
	}
	return out
}

func (w *walker) noteHeld(node ast.Node, held []*state) {
	if p := w.passages[w.n.at(node)]; p != nil {
		for _, s := range held {
			p.held = w.join(p.held, s)
		}
	}
}

func (w *walker) isCase(s *ast.SwitchStmt, c ast.Expr, in *state, path string) (yes, no []*state) {
	if path == "" {
		return w.split(c, in)
	}
	for _, r := range w.eval(c, in) {
		tag := side{path, w.holds(r.at, path, w.n.info.TypeOf(s.Tag)), w.n.info.TypeOf(s.Tag)}
		value := side{w.pathOf(c), r.values[0], w.n.info.TypeOf(c)}
		yes = append(yes, w.relate(r.at, tag, token.EQL, value)...)
		no = append(no, w.relate(r.at, tag, token.NEQ, value)...)
	}
	return yes, no
}

// loop goes round until nothing new comes of it, and gives up what it writes after
// many rounds.
func (w *walker) loop(s ast.Stmt, label string, at *state) []*state {
	head, rounds := w.firstRound(s, at)
	var out []*state
	if rounds >= 0 {
		out = w.loopCounted(s, label, head, rounds)
	} else {
		out = w.loopOn(s, label, head)
	}
	if r, ok := s.(*ast.RangeStmt); ok {
		for i := range out {
			out[i] = out[i].clone()
			out[i].forget("range of " + w.n.at(r))
		}
	}
	return w.leaving(out, s)
}

// firstRound are the ways to the first round of a loop, and how many rounds there are,
// -1 when that is not known.
func (w *walker) firstRound(s ast.Stmt, at *state) (head []*state, rounds int) {
	if f, ok := s.(*ast.ForStmt); ok {
		return w.each(f.Init, []*state{at}), -1
	}
	r := s.(*ast.RangeStmt)
	rounds = -1
	for i, over := range w.look(r.X, at) {
		way := over.at
		if len(over.values[0].parts) > 0 {
			way = way.clone()
		}
		for part, h := range over.values[0].parts {
			way.set(part+" of "+w.ranged(r), h)
		}
		head = append(head, way)
		if k := w.roundsOf(r, over, way); i == 0 {
			rounds = k
		} else if k != rounds {
			rounds = -1
		}
	}
	return head, rounds
}

// loopCounted goes round so many times.
func (w *walker) loopCounted(s ast.Stmt, label string, head []*state, rounds int) []*state {
	var out []*state
	for round := 0; len(head) > 0 && round <= maxRounds; round++ {
		if round == rounds {
			return append(out, head...)
		}
		end, next := w.round(s, label, head, round)
		out, head = append(out, end...), w.tidy(next)
	}
	if len(head) == 0 {
		return out
	}
	return append(out, w.loopAnyhow(s, label, head)...)
}

// loopOn goes round until nothing new comes of it.
func (w *walker) loopOn(s ast.Stmt, label string, head []*state) []*state {
	var out []*state
	seen := map[string]bool{}
	for round := 0; len(head) > 0; round++ {
		if round > maxRounds {
			return append(out, w.loopAnyhow(s, label, head)...)
		}
		end, next := w.round(s, label, head, -1)
		out, head = append(out, end...), nil
		for _, way := range w.tidy(next) {
			if id := way.id(); !seen[id] {
				seen[id] = true
				head = append(head, way)
			}
		}
	}
	return out
}

// loopAnyhow is a loop of which only what it writes is known.
func (w *walker) loopAnyhow(s ast.Stmt, label string, head []*state) []*state {
	var out []*state
	for i := range head {
		head[i] = w.disturbedBy(head[i], s)
	}
	// Twice: what the body lets run at any time is so from its start then.
	for range 2 {
		end, next := w.round(s, label, w.tidy(head), -1)
		out = append(out, end...)
		for _, way := range next {
			head = append(head, w.disturbedBy(way, s))
		}
	}
	return out
}

// ranged is what the list that a range goes over goes by.
func (w *walker) ranged(s *ast.RangeStmt) string {
	if path := w.pathOf(s.X); path != "" {
		return path
	}
	return "range of " + w.n.at(s)
}

// roundsOf is how often a range over a number or a list goes round, -1 when that is
// not known or too often.
func (w *walker) roundsOf(s *ast.RangeStmt, over result, at *state) int {
	of := at.vals[lengthOf(w.ranged(s))].set
	if t, ok := w.n.info.TypeOf(s.X).Underlying().(*types.Basic); ok && t.Info()&types.IsInteger != 0 {
		of = over.values[0].set
	}
	if len(of) != 1 {
		return -1
	}
	if k, exact := constant.Int64Val(constant.ToInt(of[0])); exact && k <= maxRounds {
		return int(max(k, 0))
	}
	return -1
}

// round is one round of a loop: the ways out of it, and those to its next. key is
// the number of the round of a range, -1 when how many there are is not known.
func (w *walker) round(s ast.Stmt, label string, head []*state, key int) (out, next []*state) {
	var body *ast.BlockStmt
	in := head
	switch s := s.(type) {
	case *ast.ForStmt:
		body = s.Body
		if s.Cond != nil {
			in, out = w.decided(s.Cond, head)
		}
	case *ast.RangeStmt:
		body = s.Body
		in = w.roundOfRange(s, head, key)
		if key < 0 {
			out = append(out, head...)
		}
	}
	next = w.block(body, body.List, w.tidy(in))
	next = append(next, w.taken(token.CONTINUE, "")...)
	out = append(out, w.taken(token.BREAK, "")...)
	if label != "" {
		next = append(next, w.taken(token.CONTINUE, label)...)
	}
	if f, ok := s.(*ast.ForStmt); ok && f.Post != nil {
		next = w.each(f.Post, w.tidy(next))
	}
	return out, next
}

// decided are the ways on which the condition holds, and those on which it does not.
func (w *walker) decided(cond ast.Expr, ways []*state) (yes, no []*state) {
	for _, at := range ways {
		on, off := w.split(cond, at.settled())
		yes, no = append(yes, on...), append(no, off...)
	}
	return yes, no
}

// roundOfRange are the ways with the key and the value of that round.
func (w *walker) roundOfRange(s *ast.RangeStmt, head []*state, key int) []*state {
	var in []*state
	for _, at := range head {
		at = at.settled().clone()
		if s.Key != nil {
			w.give(at, s.Key, w.keyOf(s, key))
		}
		if s.Value != nil {
			w.give(at, s.Value, w.valueIn(s, at, key))
		}
		in = append(in, at)
	}
	return in
}

// keyOf is what the key of the range can be in that round.
func (w *walker) keyOf(s *ast.RangeStmt, key int) contents {
	if key >= 0 {
		return only(constant.MakeInt64(int64(key)))
	}
	if !counts(w.n.info.TypeOf(s.X)) {
		return w.unknown(w.n.info.TypeOf(s.Key))
	}
	last := constant.MakeInt64(maxCount)
	if k := w.n.info.Types[s.X].Value; k != nil && k.Kind() == constant.Int {
		last = constant.BinaryOp(k, token.SUB, constant.MakeInt64(1))
	}
	return contents{bounds: []bound{{token.GEQ, constant.MakeInt64(0)}, {token.LEQ, last}}}
}

// valueIn is what the value of the range can be in that round.
func (w *walker) valueIn(s *ast.RangeStmt, at *state, key int) contents {
	t := w.n.info.TypeOf(s.Value)
	if key < 0 {
		return w.unknown(t)
	}
	element := fmt.Sprintf("[%d] of %s", key, elementsOf(w.ranged(s)))
	h := w.holds(at, element, t)
	h.parts = at.partsOf(element)
	return h
}

// counts: a range over it goes from 0 up.
func counts(t types.Type) bool {
	switch t := t.Underlying().(type) {
	case *types.Slice, *types.Array:
		return true
	case *types.Basic:
		return t.Info()&(types.IsInteger|types.IsString) != 0
	}
	return false
}

// disturbedBy is the state with what the statements of a loop write unknown.
func (w *walker) disturbedBy(from *state, loop ...ast.Stmt) *state {
	out := from.clone()
	for _, s := range loop {
		for _, key := range w.writesIn(s) {
			out.forget(key)
			w.put(out, key, contents{})
		}
	}
	return out
}

func plainOp(op token.Token) token.Token {
	return op - token.ADD_ASSIGN + token.ADD
}

// without is the state without the variables that are declared in the node.
func (w *walker) without(from *state, node ast.Node) *state {
	return w.withoutThose(from, node.Pos(), node.End())
}

func (w *walker) withoutThose(from *state, start, end token.Pos) *state {
	declared := func(root string) bool {
		v := w.vars[root]
		return v != nil && start <= v.Pos() && v.Pos() < end
	}
	out := from.clone()
	maps.DeleteFunc(out.vals, func(key string, _ contents) bool { return declared(rootOf(key)) })
	maps.DeleteFunc(out.loose, func(key string, _ bool) bool { return declared(key) })
	if len(out.vals) == len(from.vals) && len(out.loose) == len(from.loose) {
		return from
	}
	return out
}

// tidy leaves out ways that are alike, and joins them when they are too many.
func (w *walker) tidy(ways []*state) []*state {
	if len(ways) < 2 {
		return ways
	}
	seen := map[string]bool{}
	var out []*state
	for _, s := range ways {
		if id := s.id(); !seen[id] {
			seen[id] = true
			out = append(out, s)
		}
	}
	if len(out) <= maxWays {
		return out
	}
	var all *state
	for _, s := range out {
		all = w.join(all, s)
	}
	return []*state{all}
}

func (w *walker) tidyResults(results []result) []result {
	seen := map[string]bool{}
	var out []result
	for _, r := range results {
		var id strings.Builder
		id.WriteString(r.at.id())
		for _, h := range r.values {
			id.WriteString("|" + h.id())
		}
		if !seen[id.String()] {
			seen[id.String()] = true
			out = append(out, r)
		}
	}
	if len(out) <= maxWays {
		return out
	}
	return []result{w.joined(out)}
}

// joined is one way that holds what any of these does.
func (w *walker) joined(ways []result) result {
	all := result{at: ways[0].at, values: slices.Clone(ways[0].values)}
	for _, r := range ways[1:] {
		all.at = w.join(all.at, r.at)
		for j := range min(len(all.values), len(r.values)) {
			all.values[j] = either(all.values[j], r.values[j])
		}
	}
	return all
}

// join is the state that holds what either does.
func (w *walker) join(a, b *state) *state {
	switch {
	case a == nil:
		return b
	case b == nil || a == b:
		return a
	}
	out := &state{vals: map[string]contents{}, loose: map[string]bool{}}
	maps.Copy(out.loose, a.loose)
	maps.Copy(out.loose, b.loose)
	for _, from := range []*state{a, b} {
		for key := range from.vals {
			if _, done := out.vals[key]; !done {
				w.put(out, key, either(w.holds(a, key, nil), w.holds(b, key, nil)))
			}
		}
	}
	return out
}
