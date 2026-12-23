// doubts.go: in the run of the parents alone the test files keep account of the
// values that nobody knows, once a check of a subtest did not hold: what the check
// looked at, what came with that from the same call, and what is made of them.
// Each variable has a number, and after a statement that writes to it stands
// whether it is in doubt now (ci/go-test-names.sh AloneGiven).
package main

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"os"
	"slices"
	"strings"

	"golang.org/x/tools/go/packages"
)

// neutraliser changes the test files for the run. A variable goes by where it is
// declared, which is alike in every build of its package.
type neutraliser struct {
	fset      *token.FileSet
	info      *types.Info // of the package in hand
	sources   map[string][]byte
	functions map[ast.Node]*function

	names       map[string]string   // the name of a function, by where it starts
	params      map[string][]string // of each function of the test files, by its name
	receivers   map[string]string   // of each method
	passes      map[string]string   // functions that return all that another does
	alwaysFails map[string]ast.Expr // functions, with what they fail

	checks  map[string]*assertion // by the statement that decides
	guards  map[string]bool       // statements that leave before a failing one
	strays  map[string]string     // failing statements that no check decides on
	again   map[string]keys       // what a check looks at of the calls in a function
	numbers map[string]int
	whole   keys // what is in doubt when a subtest did not go to its end

	moved   bool
	inserts []insert
	valued  map[ast.Expr]bool // conditions that are done
}

// keys name variables, fields and results of functions.
type keys []string

func (to *keys) add(more ...string) {
	for _, key := range more {
		if !slices.Contains(*to, key) {
			*to = append(*to, key)
		}
	}
}

func newNeutraliser(fset *token.FileSet) *neutraliser {
	return &neutraliser{
		fset: fset, sources: map[string][]byte{}, functions: map[ast.Node]*function{},
		names: map[string]string{}, params: map[string][]string{}, receivers: map[string]string{}, passes: map[string]string{},
		alwaysFails: map[string]ast.Expr{}, checks: map[string]*assertion{}, guards: map[string]bool{}, strays: map[string]string{},
		again: map[string]keys{}, numbers: map[string]int{},
	}
}

func (n *neutraliser) key(v types.Object) string { return n.fset.Position(v.Pos()).String() }

// root is the variable at the root of an expression (x, x.f, x[i], *x, &x).
func (n *neutraliser) root(e ast.Expr) *types.Var { return n.variable(e, true) }

// target is the variable or the field that a write to the expression changes.
func (n *neutraliser) target(e ast.Expr) *types.Var { return n.variable(e, false) }

func (n *neutraliser) variable(e ast.Expr, root bool) *types.Var {
	for {
		switch x := e.(type) {
		case *ast.Ident:
			v, _ := n.info.ObjectOf(x).(*types.Var)
			return v
		case *ast.SelectorExpr:
			if s := n.info.Selections[x]; s == nil || !root && s.Kind() == types.FieldVal {
				e = x.Sel
			} else {
				e = x.X
			}
		default:
			if e = within(e); e == nil {
				return nil
			}
		}
	}
}

// within is what the expression is an element of, points to or is the address of,
// nil when it is none of these.
func within(e ast.Expr) ast.Expr {
	switch x := e.(type) {
	case *ast.IndexExpr:
		return x.X
	case *ast.SliceExpr:
		return x.X
	case *ast.StarExpr:
		return x.X
	case *ast.ParenExpr:
		return x.X
	case *ast.UnaryExpr:
		if x.Op == token.AND || x.Op == token.ARROW {
			return x.X
		}
	}
	return nil
}

// ---- the functions of the test files

// find goes through the files of the packages for the functions and the checks.
func (n *neutraliser) find(loaded []*packages.Package) error {
	for _, p := range loaded {
		for _, file := range p.Syntax {
			name := n.fset.Position(file.FileStart).Filename
			if n.sources[name] != nil {
				continue
			}
			src, err := os.ReadFile(name) //nolint:gosec // G304: a file of the checkout
			if err != nil {
				return err
			}
			n.sources[name] = src
		}
	}
	each := func(do func(ast.Node, []ast.Node)) {
		for _, p := range loaded {
			n.info = p.TypesInfo
			for _, file := range p.Syntax {
				if !ofTest(n.fset.Position(file.FileStart).Filename, file) {
					continue
				}
				ast.PreorderStack(file, nil, func(node ast.Node, stack []ast.Node) bool {
					do(node, append(slices.Clone(stack), node))
					return true
				})
			}
		}
	}
	each(n.declared)
	for n.moved = true; n.moved; {
		n.moved = false
		each(n.alwaysFailingIn)
	}
	each(func(node ast.Node, stack []ast.Node) { n.findChecks(listOf(node), stack) })
	for _, p := range loaded {
		n.info = p.TypesInfo
		n.subtests(p.Syntax)
	}
	return nil
}

func listOf(node ast.Node) []ast.Stmt {
	switch node := node.(type) {
	case *ast.BlockStmt:
		return node.List
	case *ast.CaseClause:
		return node.Body
	case *ast.CommClause:
		return node.Body
	}
	return nil
}

// named gives a function its name, a literal that of the variable it is put in.
func (n *neutraliser) named(node ast.Node, do func(name string, fn ast.Node, of *ast.FuncType, body *ast.BlockStmt)) {
	switch node := node.(type) {
	case *ast.FuncDecl:
		if f, ok := n.info.ObjectOf(node.Name).(*types.Func); ok && node.Body != nil {
			do(f.FullName(), node, node.Type, node.Body)
		}
	case *ast.AssignStmt:
		for i, from := range node.Rhs {
			if lit, ok := from.(*ast.FuncLit); ok && len(node.Lhs) == len(node.Rhs) {
				if v := n.target(node.Lhs[i]); v != nil {
					do(n.key(v), lit, lit.Type, lit.Body)
				}
			}
		}
	}
}

func (n *neutraliser) declared(node ast.Node, _ []ast.Node) {
	n.named(node, func(name string, fn ast.Node, of *ast.FuncType, _ *ast.BlockStmt) {
		n.names[n.at(fn)] = name
		n.params[name] = n.namesOf(of.Params)
		if decl, ok := fn.(*ast.FuncDecl); ok && decl.Recv != nil {
			n.receivers[name] = n.namesOf(decl.Recv)[0]
		}
	})
}

// namesOf are the keys of a function's parameters, "" for one without a name.
func (n *neutraliser) namesOf(list *ast.FieldList) []string {
	out := []string{}
	if list == nil {
		return out
	}
	for _, field := range list.List {
		if len(field.Names) == 0 {
			out = append(out, "")
		}
		for _, name := range field.Names {
			out = append(out, n.key(n.info.ObjectOf(name)))
		}
	}
	return out
}

func (n *neutraliser) alwaysFailingIn(node ast.Node, _ []ast.Node) {
	n.named(node, func(name string, _ ast.Node, _ *ast.FuncType, body *ast.BlockStmt) { n.alwaysFailing(name, body) })
}

// called is the name of the function that the call names, "" for none.
func (n *neutraliser) called(call *ast.CallExpr) string {
	name, ok := call.Fun.(*ast.Ident)
	if sel, qualified := call.Fun.(*ast.SelectorExpr); qualified {
		name, ok = sel.Sel, true
	}
	if !ok {
		return ""
	}
	switch f := n.info.ObjectOf(name).(type) {
	case *types.Func:
		return f.FullName()
	case *types.Var:
		return n.key(f)
	}
	return ""
}

// readsOfMethods: a call by an interface may be of any method of its name.
func (n *neutraliser) readsOfMethods(r *reads, call *ast.CallExpr) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || n.info.Selections[sel] == nil || !types.IsInterface(n.info.Selections[sel].Recv()) {
		return
	}
	for name := range n.receivers {
		if strings.HasSuffix(name, ")."+sel.Sel.Name) {
			for i := range n.resultsOf(call) {
				r.results.add(resultKey(name, i))
			}
		}
	}
}

// siteKey is what a call with one result gave there.
func (n *neutraliser) siteKey(call *ast.CallExpr) string {
	return "given before " + n.fset.Position(call.End()).String()
}

// resultKey is what a function of the test files gives back i-th.
func resultKey(name string, i int) string { return fmt.Sprintf("%s returns %d", name, i) }

// givenAgain is what a function gives in the function f, when a check of f looked
// at it: it is the same the next time.
func (n *neutraliser) givenAgain(name string, f *function) string {
	return name + " in " + n.at(f.node)
}

// ---- what a value is made of

// reads are the variables and the results that a value is made of. A condition in
// it is neither: it gets its own guess (neutral.go).
type reads struct{ variables, results keys }

func (r reads) all() keys { return slices.Concat(r.variables, r.results) }

func (n *neutraliser) readsOf(e ast.Node, stack []ast.Node) reads {
	var r reads
	if e == nil {
		return r
	}
	ast.Inspect(e, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.FuncLit:
			return false
		case *ast.BinaryExpr:
			return !isCondition(node) || !n.plainBool(node)
		case *ast.CallExpr:
			return n.readsOfCall(&r, node, stack)
		case *ast.SelectorExpr:
			if s := n.info.Selections[node]; s != nil && s.Kind() == types.FieldVal {
				r.variables.add(n.fieldReads(n.structOf(node.X), s.Obj())...)
				if x, ok := node.X.(*ast.Ident); ok {
					r.variables.add(n.key(n.info.ObjectOf(x)))
					return false
				}
			}
		case *ast.Ident:
			r.variables.add(n.identReads(node)...)
		}
		return true
	})
	return r
}

// readsOfCall: a function of the test files says itself what is in doubt of what it
// returns. That of any other is made of all that the call gives it.
func (n *neutraliser) readsOfCall(r *reads, call *ast.CallExpr, stack []ast.Node) bool {
	if sel, ok := call.Fun.(*ast.SelectorExpr); ok && n.testing(sel.X) && n.params[n.called(call)] == nil {
		return false // t.Run and t.Failed say what is so
	}
	name := n.called(call)
	if f := n.home(stack); f != nil && name != "" {
		r.results.add(n.givenAgain(name, f))
	}
	if n.params[name] == nil {
		n.readsOfMethods(r, call)
		return true
	}
	if n.resultsOf(call) == 1 {
		r.results.add(n.siteKey(call))
		return false
	}
	for range 10 {
		for i := range n.resultsOf(call) {
			r.results.add(resultKey(name, i))
		}
		if name = n.passes[name]; name == "" {
			break
		}
	}
	return false
}

func (n *neutraliser) resultsOf(call *ast.CallExpr) int {
	switch t := n.info.TypeOf(call).(type) {
	case nil:
		return 0
	case *types.Tuple:
		return t.Len()
	}
	return 1
}

// structOf is the variable when it holds a struct itself, nil when the struct is
// behind a pointer, or in something: then it may be any of its type.
func (n *neutraliser) structOf(e ast.Expr) types.Object {
	if x, ok := e.(*ast.Ident); ok {
		if v, ok := n.info.ObjectOf(x).(*types.Var); ok {
			if _, ok := v.Type().Underlying().(*types.Struct); ok {
				return v
			}
		}
	}
	return nil
}

func (n *neutraliser) fieldKey(of string, field types.Object) string {
	return n.key(field) + " of " + of
}

// A field of a struct variable is written to by its name or through a pointer. A
// pointer reads what was written either way.
func (n *neutraliser) fieldReads(of, field types.Object) keys {
	if of == nil {
		return keys{n.fieldKey("all", field)}
	}
	return keys{n.fieldKey(n.key(of), field), n.fieldKey("any", field)}
}

func (n *neutraliser) identReads(id *ast.Ident) keys {
	v, ok := n.info.ObjectOf(id).(*types.Var)
	if !ok || n.testing(id) {
		return nil
	}
	on := keys{n.key(v)}
	for _, f := range fieldsOf(v.Type()) {
		on.add(n.fieldReads(n.structOf(id), f)...)
	}
	return on
}

func fieldsOf(t types.Type) []*types.Var {
	if p, ok := t.Underlying().(*types.Pointer); ok {
		t = p.Elem()
	}
	s, ok := t.Underlying().(*types.Struct)
	if !ok {
		return nil
	}
	return slices.Collect(s.Fields())
}

// ---- what a statement writes to

// written gives the variable or field that a write to the expression sets whole, ""
// for none, and what it changes a part of.
func (n *neutraliser) written(e ast.Expr) (whole string, part keys) {
	switch x := e.(type) {
	case *ast.Ident:
		if v, ok := n.info.ObjectOf(x).(*types.Var); ok && !n.testing(x) {
			return n.key(v), nil
		}
		return "", nil
	case *ast.SelectorExpr:
		s := n.info.Selections[x]
		if s == nil {
			return n.written(x.Sel)
		}
		if s.Kind() != types.FieldVal {
			return "", nil
		}
		if of := n.structOf(x.X); of != nil {
			return n.fieldKey(n.key(of), s.Obj()), keys{n.fieldKey("all", s.Obj())}
		}
		return "", keys{n.fieldKey("any", s.Obj()), n.fieldKey("all", s.Obj())}
	}
	if of := within(e); of != nil {
		whole, part = n.written(of)
		if whole != "" {
			part = append(part, whole)
		}
	}
	return "", part
}

// everything written gives, in one list.
func (n *neutraliser) writtenKeys(e ast.Expr) keys {
	whole, part := n.written(e)
	if whole != "" {
		part = append(part, whole)
	}
	return part
}

// number is what the variable goes by in the changed files.
func (n *neutraliser) number(key string) int {
	if n.numbers[key] == 0 {
		n.numbers[key] = len(n.numbers) + 1
	}
	return n.numbers[key]
}

func (n *neutraliser) numbersOf(on keys) string {
	var all []int
	for _, key := range on {
		all = append(all, n.number(key))
	}
	slices.Sort(all)
	var b strings.Builder
	for i, number := range all {
		if i > 0 {
			b.WriteString(", ")
		}
		fmt.Fprint(&b, number)
	}
	return b.String()
}

// doubted is the question whether one of them is in doubt.
func (n *neutraliser) doubted(on keys) string {
	if len(on) == 0 {
		return "false"
	}
	return runtimeOf + ".AloneDoubted(" + n.numbersOf(on) + ")"
}

func (n *neutraliser) setTo(key string, on keys) string {
	return fmt.Sprintf("%s.AloneGiven(%d, %s)", runtimeOf, n.number(key), n.doubted(on))
}

// addTo puts more variables in doubt when one is.
func (n *neutraliser) addTo(more, on keys) []string {
	if len(more) == 0 || len(on) == 0 {
		return nil
	}
	return []string{fmt.Sprintf("%s.AloneAlso(%s, %s)", runtimeOf, n.doubted(on), n.numbersOf(more))}
}

// write is what a write to the expression comes to, of a value that is from and
// hangs on control too.
func (n *neutraliser) write(to ast.Expr, from ast.Node, control keys, stack []ast.Node) []string {
	whole, part := n.written(to)
	on := slices.Clone(control)
	on.add(n.readsOf(from, stack).all()...)
	said := n.addTo(part, on)
	if whole == "" {
		return said
	}
	if v := n.structOf(to); v != nil {
		if source, ok := from.(ast.Expr); ok && n.structOf(source) != nil {
			return append(said, n.copyOf(whole, source, control)...)
		}
		for _, f := range fieldsOf(v.Type()) {
			said = append(said, n.setTo(n.fieldKey(whole, f), nil))
		}
	}
	return append(said, n.setTo(whole, on))
}

// copyOf has a variable take over the doubts of another, field by field when it is
// a struct. What is behind a pointer is the same for both.
func (n *neutraliser) copyOf(to string, from ast.Expr, control keys) []string {
	of := n.structOf(from)
	on := slices.Clone(control)
	on.add(n.key(n.root(from)))
	said := []string{n.setTo(to, on)}
	if of != nil {
		for _, f := range fieldsOf(of.Type()) {
			said = append(said, n.setTo(n.fieldKey(to, f), n.fieldReads(of, f)))
		}
	}
	return said
}

// isCopied: the value is a variable that is a struct, or points to one.
func (n *neutraliser) isCopied(e ast.Expr) bool {
	if address, ok := e.(*ast.UnaryExpr); ok && address.Op == token.AND {
		e = address.X
	}
	id, ok := e.(*ast.Ident)
	if !ok {
		return false
	}
	v, ok := n.info.ObjectOf(id).(*types.Var)
	return ok && fieldsOf(v.Type()) != nil
}

// effects are what is to be said after a statement, of the variables it writes to.
func (n *neutraliser) effects(s ast.Stmt, stack []ast.Node) []string {
	if s == nil {
		return nil
	}
	var said []string
	ast.Inspect(s, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.FuncLit:
			return false
		case *ast.CallExpr:
			said = append(said, n.effectsOfCall(node, stack)...)
		}
		return true
	})
	control := n.control(stack)
	switch s := s.(type) {
	case *ast.AssignStmt:
		for i, to := range s.Lhs {
			on := slices.Clone(control)
			if s.Tok != token.ASSIGN && s.Tok != token.DEFINE {
				on.add(n.readsOf(to, stack).all()...)
			}
			said = append(said, n.write(to, valueOf(s.Rhs, i, len(s.Lhs)), on, stack)...)
		}
	case *ast.DeclStmt:
		if decl, ok := s.Decl.(*ast.GenDecl); ok && decl.Tok == token.VAR {
			for _, spec := range decl.Specs {
				spec := spec.(*ast.ValueSpec)
				for i, name := range spec.Names {
					said = append(said, n.write(name, valueOf(spec.Values, i, len(spec.Names)), nil, stack)...)
				}
			}
		}
	case *ast.IncDecStmt:
		said = append(said, n.addTo(n.writtenKeys(s.X), control)...)
	case *ast.SendStmt:
		control.add(n.readsOf(s.Value, stack).all()...)
		said = append(said, n.addTo(n.writtenKeys(s.Chan), control)...)
	}
	return said
}

// valueOf is the i-th of so many values, or the call that gives them all.
func valueOf(values []ast.Expr, i, of int) ast.Node {
	switch len(values) {
	case 0:
		return nil
	case of:
		return values[i]
	}
	return values[0]
}

// effectsOfCall: a function of the test files may have looked at what it was given
// in a check that did not hold, or have put something in doubt there. Any other
// makes what it can write to of all that it is given.
func (n *neutraliser) effectsOfCall(call *ast.CallExpr, stack []ast.Node) []string {
	params, home := n.params[n.called(call)], n.home(stack)
	var said []string
	if params != nil {
		for i, arg := range call.Args {
			if p := paramOf(params, i); p != "" && home != nil && !n.testing(arg) {
				said = append(said, n.addTo(n.lookedAt(arg, home, call.Pos()), keys{p})...)
			}
		}
		return said
	}
	if !n.isCall(call) {
		return nil
	}
	on := n.control(stack)
	var to keys
	if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
		on.add(n.readsOf(sel.X, stack).all()...)
		if n.byPointer(sel) && !n.testing(sel.X) {
			to.add(n.writtenKeys(sel.X)...)
		}
	}
	for _, arg := range call.Args {
		on.add(n.readsOf(arg, stack).all()...)
		if n.refers(arg) {
			to.add(n.writtenKeys(arg)...)
		}
	}
	return n.addTo(to, on)
}

func paramOf(params []string, i int) string {
	if len(params) == 0 {
		return ""
	}
	return params[min(i, len(params)-1)]
}

// control are what decides whether, or how often, a statement runs, but for the
// conditions that get a guess of their own.
func (n *neutraliser) control(stack []ast.Node) keys {
	var on keys
	for i, node := range slices.Backward(stack) {
		var by ast.Expr
		switch node := node.(type) {
		case *ast.FuncDecl, *ast.FuncLit:
			return on
		case *ast.ForStmt:
			by = node.Cond
			if x, ok := by.(*ast.BinaryExpr); ok {
				on.add(n.readsOf(x.Y, stack[:i+1]).all()...)
				by = x.X
			}
		case *ast.RangeStmt:
			by = node.X
		case *ast.SwitchStmt:
			by = node.Tag
		}
		if by != nil {
			on.add(n.readsOf(by, stack[:i+1]).all()...)
		}
	}
	return on
}

// isCall: not a conversion, nor a function of the language.
func (n *neutraliser) isCall(call *ast.CallExpr) bool {
	f := n.info.Types[call.Fun]
	return !f.IsBuiltin() && !f.IsType()
}

// isForeign: the call is of a function that is known, and not of the test files.
func (n *neutraliser) isForeign(call *ast.CallExpr) bool {
	name := call.Fun
	if sel, ok := name.(*ast.SelectorExpr); ok {
		name = sel.Sel
	}
	id, ok := name.(*ast.Ident)
	if !ok {
		return false
	}
	_, ok = n.info.ObjectOf(id).(*types.Func)
	return ok && n.params[n.called(call)] == nil && n.subtest(call) == nil
}

// ---- what a check that did not hold puts in doubt

// lookedAt is what the expression of a check looks at, where the function it is in
// has a hand in it, and what came with it.
func (n *neutraliser) lookedAt(e ast.Expr, f *function, before token.Pos) keys {
	var on keys
	ast.Inspect(e, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.FuncLit:
			return false
		case *ast.CallExpr:
			if name := n.called(node); name != "" && n.isCall(node) {
				again := n.again[n.at(f.node)]
				again.add(n.givenAgain(name, f))
				n.again[n.at(f.node)] = again
				on.add(n.givenAgain(name, f))
			}
		case *ast.SelectorExpr:
			if v := n.target(node); v != nil && v.IsField() && f.writes[n.key(v)] {
				on.add(n.writtenKeys(node)...)
			}
		case *ast.Ident:
			v, ok := n.info.ObjectOf(node).(*types.Var)
			if !ok || v.IsField() || n.testing(node) || !n.holds(f, v) {
				return true
			}
			on.add(n.key(v))
			if a := n.lastWrite(f, v, before); a != nil {
				on.add(n.cameWith(a, f)...)
			}
		}
		return true
	})
	return on
}

// cameWith is all that an assignment left, and what the calls in it were given to
// fill. A value that no call made is what it was made of.
func (n *neutraliser) cameWith(a *ast.AssignStmt, f *function) keys {
	var on keys
	for _, to := range a.Lhs {
		on.add(n.writtenKeys(to)...)
	}
	for _, from := range a.Rhs {
		calls := false
		ast.Inspect(from, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok || !n.isCall(call) {
				return true
			}
			calls = true
			for _, arg := range call.Args {
				if v := n.root(arg); v != nil && n.refers(arg) && n.holds(f, v) {
					on.add(n.writtenKeys(arg)...)
				}
			}
			return true
		})
		if !calls {
			on.add(n.lookedAt(from, f, a.Pos())...)
		}
	}
	return on
}

// ---- a subtest that did not go to its end

// subtests puts what the function literals and subtests of a package write from
// where they can fail in doubt for when a subtest does not go to its end.
func (n *neutraliser) subtests(files []*ast.File) {
	declared := map[types.Object]*ast.FuncDecl{}
	var run []ast.Expr
	for _, file := range files {
		ast.Inspect(file, func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.FuncLit:
				n.captured(node)
			case *ast.CallExpr:
				if sub := n.subtest(node); sub != nil {
					run = append(run, sub)
				}
			case *ast.FuncDecl:
				declared[n.info.ObjectOf(node.Name)] = node
			}
			return true
		})
	}
	// A declared function run as a subtest, and what a subtest's maker is given
	// the address of.
	for _, sub := range run {
		if id, ok := sub.(*ast.Ident); ok && declared[n.info.ObjectOf(id)] != nil {
			n.captured(declared[n.info.ObjectOf(id)])
		}
		ast.Inspect(sub, func(node ast.Node) bool {
			if address, ok := node.(*ast.UnaryExpr); ok && address.Op == token.AND {
				n.whole.add(n.writtenKeys(address.X)...)
			}
			return true
		})
	}
}

// captured notes what the function writes of the variables from outside it,
// where a failure of its own can leave the write undone or bring it about: after
// the first place where it may fail, or in a branching that holds one. What it
// wrote before is the same whether it failed or not.
func (n *neutraliser) captured(lit ast.Node) {
	failure := n.failures(lit)
	outside := func(e ast.Expr) {
		if v := n.root(e); v != nil && (v.Pos() < lit.Pos() || v.Pos() > lit.End()) && failure.reaches(e.Pos()) {
			n.whole.add(n.writtenKeys(e)...)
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
		case *ast.SendStmt:
			outside(node.Chan)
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
		if failMethod(sel.Sel.Name) || strings.HasPrefix(sel.Sel.Name, "Skip") && sel.Sel.Name != "Skipped" {
			return true
		}
	}
	return slices.ContainsFunc(call.Args, n.testing)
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
