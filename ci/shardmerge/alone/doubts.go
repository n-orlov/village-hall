package alone

// doubts.go: in the run of the parents alone the test files keep account of the
// values that nobody knows, once a check of a subtest did not hold: what the check
// looked at, what came with that from the same call, and what is made of them.
// Each variable has a number, and after a statement that writes to it stands
// whether it is in doubt now (ci/go-test-names.sh AloneGiven).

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
	pkg       *types.Package
	sources   map[string][]byte
	functions map[ast.Node]*function

	names       map[string]string   // the name of a function, by where it starts
	params      map[string][]string // of each function of the test files, by its name
	receivers   map[string]string   // of each method
	passes      map[string]string   // functions that return all that another does
	several     map[string]bool     // variables that hold one function or another
	alwaysFails map[string]ast.Expr // functions, with what they fail
	learned     map[string]bool     // statements seen to fail a test (learned.go)
	near        map[string]bool     // the lines of the calls that led to it
	blind       []token.Position    // those of them that hold no call: a deferred one's

	checks  map[string]*assertion // by the statement that decides
	guards  map[string]bool       // statements that leave before a failing one
	settled map[string]bool       // what a side of a check comes to when it holds
	strays  map[string]string     // failing statements that no check decides on
	again   map[string]keys       // what a check looks at of the calls in a function
	numbers map[string]int
	whole   keys // what is in doubt when a subtest did not go to its end
	places  []place
	outs    map[string]keys     // what a function writes for others to see, by where it starts
	callees map[string][]string // the functions that it calls, by name
	bodies  map[string]string   // where the function of a name starts
	shared  map[string]keys     // what else a write into what a variable holds is one to
	decided keys                // lines with a call that fails a test on some condition
	always  keys                // lines with one that its function makes whenever it runs

	labels  map[types.Object][]ast.Stmt // the statements from each label on
	jumping map[types.Object]bool       // the labels that failsAt is asked of

	moved   bool
	inserts []insert
	valued  map[ast.Expr]bool // conditions that are done

	given        map[string]*values      // what each variable is given (determined.go)
	copies       map[string][]*types.Var // the variables that are copies of one
	tests        map[string]bool         // the test files, whose variables can be settled
	declarations map[string]declaration  // of the functions, by name
	parameters   map[string]bool         // of the functions of the test files
	passed       map[string]bool         // the parameters that a call gives a variable
	walked       *walker                 // what the variables hold at the checks (walk.go)
	here         *passage                // at the check in hand
	placed       map[token.Pos]string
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
		outs: map[string]keys{}, callees: map[string][]string{}, bodies: map[string]string{}, shared: map[string]keys{},
		settled: map[string]bool{}, several: map[string]bool{}, learned: map[string]bool{}, near: map[string]bool{},
		given: map[string]*values{}, copies: map[string][]*types.Var{}, tests: map[string]bool{}, declarations: map[string]declaration{},
		labels: map[types.Object][]ast.Stmt{}, jumping: map[types.Object]bool{},
		parameters: map[string]bool{}, passed: map[string]bool{}, placed: map[token.Pos]string{},
	}
}

func (n *neutraliser) key(v types.Object) string { return n.place(v.Pos()) }

// place is the file, the line and the column.
func (n *neutraliser) place(at token.Pos) string {
	if n.placed[at] == "" {
		n.placed[at] = n.fset.Position(at).String()
	}
	return n.placed[at]
}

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
		return addressed(x)
	}
	return nil
}

// addressed is what a `&` or a `<-` is of, nil for another operator.
func addressed(x *ast.UnaryExpr) ast.Expr {
	if x.Op == token.AND || x.Op == token.ARROW {
		return x.X
	}
	return nil
}

// ---- the functions of the test files

// find goes through the files of the packages for the functions and the checks.
// parents are the tests that will run, and failures the calls that led to failures of an earlier run (learned.go).
func (n *neutraliser) find(loaded []*packages.Package, parents []string, failures [][]string) error {
	if err := n.readSources(loaded); err != nil {
		return err
	}
	var loading *packages.Package // the one in hand
	each := func(do func(ast.Node, []ast.Node)) {
		n.eachNode(loaded, &loading, do)
	}
	each(func(node ast.Node, _ []ast.Node) {
		if file, ok := node.(*ast.File); ok {
			n.tests[n.fset.Position(file.FileStart).Filename] = true
			n.noteLabels(file)
		}
	})
	each(func(node ast.Node, stack []ast.Node) {
		n.declared(node, stack)
		n.named(node, func(name string, fn ast.Node, _ *ast.FuncType, _ *ast.BlockStmt) {
			n.declarations[name] = declaration{fn, loading}
		})
	})
	each(n.noteGiven)
	each(n.noteCopies)
	each(n.noteGivenOnly)
	settle := func() {
		for n.moved = true; n.moved; {
			n.moved = false
			each(n.alwaysFailingIn)
		}
	}
	settle()
	n.learn(failures, loaded, each, settle)
	each(func(node ast.Node, stack []ast.Node) { n.findChecks(listOf(node), stack) })
	n.walk(loaded, parents)
	for _, p := range loaded {
		n.in(p)
		n.subtests(p.Syntax)
	}
	return nil
}

// readSources reads the files of the packages.
func (n *neutraliser) readSources(loaded []*packages.Package) error {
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
	return nil
}

// eachNode does it for each node of the test files, given with what is around it.
// loading is the package in hand.
func (n *neutraliser) eachNode(loaded []*packages.Package, loading **packages.Package, do func(ast.Node, []ast.Node)) {
	for _, p := range loaded {
		n.in(p)
		for _, file := range p.Syntax {
			if !ofTest(n.fset.Position(file.FileStart).Filename, file) {
				continue
			}
			*loading = p
			ast.PreorderStack(file, nil, func(node ast.Node, stack []ast.Node) bool {
				do(node, append(slices.Clone(stack), node))
				return true
			})
		}
	}
}

func (n *neutraliser) in(p *packages.Package) { n.info, n.pkg = p.TypesInfo, p.Types }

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
		if len(node.Lhs) != len(node.Rhs) {
			return
		}
		for i, from := range node.Rhs {
			if lit, ok := from.(*ast.FuncLit); ok {
				n.namedLiteral(node.Lhs[i], lit, do)
			}
		}
	}
}

func (n *neutraliser) namedLiteral(to ast.Expr, lit *ast.FuncLit, do func(name string, fn ast.Node, of *ast.FuncType, body *ast.BlockStmt)) {
	if v := n.target(to); v != nil {
		do(n.key(v), lit, lit.Type, lit.Body)
	}
}

func (n *neutraliser) declared(node ast.Node, _ []ast.Node) {
	if isFunction(node) {
		n.noteOuts(node)
	}
	if a, ok := node.(*ast.AssignStmt); ok {
		n.givenOther(a)
		n.noteShared(a)
	}
	n.named(node, n.noteFunction)
}

// noteFunction notes a function under its name, with its parameters.
func (n *neutraliser) noteFunction(name string, fn ast.Node, of *ast.FuncType, _ *ast.BlockStmt) {
	if n.params[name] != nil && n.names[n.at(fn)] == "" {
		n.several[name] = true
	}
	n.names[n.at(fn)], n.bodies[name] = name, n.at(fn)
	n.params[name] = n.namesOf(of.Params)
	for _, p := range n.params[name] {
		n.parameters[p] = true
	}
	if decl, ok := fn.(*ast.FuncDecl); ok && decl.Recv != nil {
		n.receivers[name] = n.namesOf(decl.Recv)[0]
	}
}

// noteShared notes a variable that shares what it holds with another (`at := &n`).
func (n *neutraliser) noteShared(a *ast.AssignStmt) {
	if len(a.Lhs) != len(a.Rhs) {
		return
	}
	for i, to := range a.Lhs {
		if v := n.target(to); v != nil && n.refers(a.Rhs[i]) && n.root(a.Rhs[i]) != nil {
			on := n.shared[n.key(v)]
			on.add(n.writtenKeys(a.Rhs[i])...)
			n.shared[n.key(v)] = on
		}
	}
}

// givenOther notes a function's variable that is given another than a literal.
func (n *neutraliser) givenOther(a *ast.AssignStmt) {
	for i, to := range a.Lhs {
		if len(a.Lhs) == len(a.Rhs) {
			if _, ok := a.Rhs[i].(*ast.FuncLit); ok {
				continue
			}
		}
		if v := n.target(to); v != nil {
			if _, ok := v.Type().Underlying().(*types.Signature); ok {
				n.several[n.key(v)] = true
			}
		}
	}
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
			return n.readsOfField(&r, node)
		case *ast.Ident:
			r.variables.add(n.identReads(node)...)
		}
		return true
	})
	return r
}

// readsOfField is what `x.f` reads; false when that is all that is in it.
func (n *neutraliser) readsOfField(r *reads, sel *ast.SelectorExpr) bool {
	s := n.info.Selections[sel]
	if s == nil || s.Kind() != types.FieldVal {
		return true
	}
	r.variables.add(n.fieldReads(n.structOf(sel.X), s.Obj())...)
	x, ok := sel.X.(*ast.Ident)
	if ok {
		r.variables.add(n.key(n.info.ObjectOf(x)))
	}
	return !ok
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
	n.passedResults(r, name, n.resultsOf(call))
	return false
}

// passedResults are the results of a function, and of those whose results it passes
// on.
func (n *neutraliser) passedResults(r *reads, name string, count int) {
	for range 10 {
		if name == "" {
			return
		}
		for i := range count {
			r.results.add(resultKey(name, i))
		}
		name = n.passes[name]
	}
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
		return n.writtenField(x)
	}
	of := within(e)
	if of == nil {
		return "", nil
	}
	if whole, part = n.written(of); whole != "" {
		part = append(part, whole)
	}
	if v := n.root(e); v != nil {
		part = append(slices.Clone(part), n.shared[n.key(v)]...)
	}
	return "", part
}

// writtenField is written for `x.f`.
func (n *neutraliser) writtenField(x *ast.SelectorExpr) (whole string, part keys) {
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
		if call, ok := node.(*ast.CallExpr); ok {
			said = append(said, n.effectsOfCall(call, stack)...)
		}
		_, literal := node.(*ast.FuncLit)
		return !literal
	})
	control := n.control(stack)
	switch s := s.(type) {
	case *ast.AssignStmt:
		said = append(said, n.effectsOfAssignment(s, control, stack)...)
	case *ast.DeclStmt:
		said = append(said, n.effectsOfDeclaration(s, stack)...)
	case *ast.IncDecStmt:
		said = append(said, n.addTo(n.writtenKeys(s.X), control)...)
	case *ast.SendStmt:
		control.add(n.readsOf(s.Value, stack).all()...)
		said = append(said, n.addTo(n.writtenKeys(s.Chan), control)...)
	}
	return said
}

func (n *neutraliser) effectsOfAssignment(s *ast.AssignStmt, control keys, stack []ast.Node) []string {
	var said []string
	for i, to := range s.Lhs {
		on := slices.Clone(control)
		if s.Tok != token.ASSIGN && s.Tok != token.DEFINE {
			on.add(n.readsOf(to, stack).all()...)
		}
		said = append(said, n.write(to, valueOf(s.Rhs, i, len(s.Lhs)), on, stack)...)
	}
	return said
}

func (n *neutraliser) effectsOfDeclaration(s *ast.DeclStmt, stack []ast.Node) []string {
	var said []string
	for _, spec := range s.Decl.(*ast.GenDecl).Specs {
		spec, ok := spec.(*ast.ValueSpec)
		if !ok || s.Decl.(*ast.GenDecl).Tok != token.VAR {
			continue
		}
		for i, name := range spec.Names {
			said = append(said, n.write(name, valueOf(spec.Values, i, len(spec.Names)), nil, stack)...)
		}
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
	home := n.home(stack)
	if params := n.params[n.called(call)]; params != nil {
		return n.effectsOfKnown(call, params, home)
	}
	if !n.isCall(call) {
		return nil
	}
	said := n.failedAt(call, home)
	on := n.control(stack)
	var to keys
	given := slices.Clone(call.Args)
	if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
		given = append([]ast.Expr{sel.X}, given...)
		to = n.writtenThrough(sel)
	}
	for _, e := range given {
		on.add(n.readsOf(e, stack).all()...)
	}
	for _, arg := range call.Args {
		if n.refers(arg) {
			to.add(n.writtenKeys(arg)...)
		}
	}
	return append(said, n.addTo(to, on)...)
}

// failedAt is failedOn for a function that the source does not name.
func (n *neutraliser) failedAt(call *ast.CallExpr, home *function) []string {
	if home == nil || !n.unnamed(call) {
		return nil
	}
	return slices.Clone(n.failedOn(call, home))
}

// writtenThrough is what a method that is called may write to: what it has a
// pointer to.
func (n *neutraliser) writtenThrough(sel *ast.SelectorExpr) keys {
	var to keys
	if n.byPointer(sel) && !n.testing(sel.X) {
		to.add(n.writtenKeys(sel.X)...)
	}
	return to
}

// effectsOfKnown is effectsOfCall for a function of the test files.
func (n *neutraliser) effectsOfKnown(call *ast.CallExpr, params []string, home *function) []string {
	var said []string
	for i, arg := range call.Args {
		if p := paramOf(params, i); p != "" && home != nil && !n.testing(arg) {
			said = append(said, n.addTo(n.lookedAt(arg, home, call.Pos()), keys{p})...)
		}
	}
	return said
}

// unnamed: the source does not say which function the call is of.
func (n *neutraliser) unnamed(call *ast.CallExpr) bool {
	if !n.isCall(call) || n.params[n.called(call)] != nil {
		return false
	}
	if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
		if n.testing(sel.X) {
			return false
		}
		if s := n.info.Selections[sel]; s != nil && types.IsInterface(s.Recv()) {
			return true
		}
	}
	return !n.isForeign(call)
}

// failedOn puts what such a call was given in doubt when a check of it did not hold.
func (n *neutraliser) failedOn(call *ast.CallExpr, home *function) []string {
	var on keys
	for _, arg := range call.Args {
		if !n.testing(arg) {
			on.add(n.lookedAt(arg, home, call.Pos())...)
		}
	}
	if len(on) == 0 {
		return nil
	}
	return []string{fmt.Sprintf("%s.AloneAlso(%s.AloneFailed(%d), %s)", runtimeOf, runtimeOf, n.number("call "+n.at(call.Fun)), n.numbersOf(on))}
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
		if isFunction(node) {
			return on
		}
		for _, by := range decidesOn(node) {
			on.add(n.readsOf(by, stack[:i+1]).all()...)
		}
	}
	return on
}

// decidesOn is what a loop or a switch hangs on: of a comparison both sides.
func decidesOn(node ast.Node) []ast.Expr {
	var by ast.Expr
	switch node := node.(type) {
	case *ast.ForStmt:
		if x, ok := node.Cond.(*ast.BinaryExpr); ok {
			return []ast.Expr{x.Y, x.X}
		}
		by = node.Cond
	case *ast.RangeStmt:
		by = node.X
	case *ast.SwitchStmt:
		by = node.Tag
	}
	if by == nil {
		return nil
	}
	return []ast.Expr{by}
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
			on.add(n.lookedAtCall(node, f)...)
		case *ast.SelectorExpr:
			if v := n.target(node); v != nil && v.IsField() && f.writes[n.key(v)] {
				on.add(n.writtenKeys(node)...)
			}
		case *ast.Ident:
			on.add(n.lookedAtName(node, f, before)...)
		}
		return true
	})
	return on
}

func (n *neutraliser) lookedAtCall(call *ast.CallExpr, f *function) keys {
	on := n.fills(call, f)
	if name := n.called(call); name != "" && n.isCall(call) {
		again := n.again[n.at(f.node)]
		again.add(n.givenAgain(name, f))
		n.again[n.at(f.node)] = again
		on.add(n.givenAgain(name, f))
	}
	return on
}

func (n *neutraliser) lookedAtName(id *ast.Ident, f *function, before token.Pos) keys {
	v, ok := n.info.ObjectOf(id).(*types.Var)
	if !ok || v.IsField() || n.testing(id) || !n.holds(f, v) {
		return nil
	}
	on := keys{n.key(v)}
	if a := n.lastWrite(f, v, before); a != nil {
		on.add(n.cameWith(a, v, f)...)
	}
	return on
}

// cameWith is all that an assignment left, and what the calls in it were given to
// fill. A value that no call made is what it was made of.
func (n *neutraliser) cameWith(a *ast.AssignStmt, v *types.Var, f *function) keys {
	var on keys
	left, right := a.Lhs, a.Rhs
	if i := slices.IndexFunc(left, func(e ast.Expr) bool { return n.target(e) == v }); len(left) == len(right) {
		left, right = left[i:i+1], right[i:i+1]
	}
	for _, to := range left {
		on.add(n.writtenKeys(to)...)
	}
	for _, from := range right {
		calls := false
		ast.Inspect(from, func(node ast.Node) bool {
			if call, ok := node.(*ast.CallExpr); ok && n.isCall(call) {
				calls = true
				on.add(n.filledBy(call, f)...)
			}
			return true
		})
		if !calls {
			on.add(n.lookedAt(from, f, a.Pos())...)
		}
	}
	return on
}

// filledBy is what the call may have written, and what it was given to fill.
func (n *neutraliser) filledBy(call *ast.CallExpr, f *function) keys {
	on := n.fills(call, f)
	for _, arg := range call.Args {
		if v := n.root(arg); v != nil && n.refers(arg) && n.holds(f, v) {
			on.add(n.writtenKeys(arg)...)
		}
	}
	return on
}

// noteOuts notes what the function writes for others to see, and what it calls.
func (n *neutraliser) noteOuts(fn ast.Node) {
	at := n.at(fn)
	var outs keys
	n.writesIn(fn, func(e ast.Expr) {
		if n.isOutside(e, fn) {
			outs.add(n.writtenKeys(e)...)
		}
	})
	n.outs[at], n.callees[at] = outs, nil
	ast.Inspect(fn, func(node ast.Node) bool {
		if call, ok := node.(*ast.CallExpr); ok {
			if name := n.called(call); name != "" {
				n.callees[at] = append(n.callees[at], name)
			}
		}
		return true
	})
}

// fills is what the call may have written besides what it gives: an error that it
// gives may come with something left undone. Only a function of the test files, or
// one that is given such, and a method of a variable that f has a hand in tell.
func (n *neutraliser) fills(call *ast.CallExpr, f *function) keys {
	seen := map[string]bool{}
	on := n.outsAt(n.bodies[n.called(call)], seen)
	for _, e := range append(slices.Clone(call.Args), call.Fun) {
		on.add(n.outsAt(n.bodyAt(e), seen)...)
	}
	if sel, ok := call.Fun.(*ast.SelectorExpr); ok {
		if v := n.root(sel.X); v != nil && n.holds(f, v) {
			on.add(n.writtenThrough(sel)...)
		}
	}
	return on
}

// bodyAt is where the function is that the expression is, or that the variable
// holds.
func (n *neutraliser) bodyAt(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.FuncLit:
		return n.at(e)
	case *ast.Ident:
		if v, ok := n.info.ObjectOf(e).(*types.Var); ok {
			return n.bodies[n.key(v)]
		}
	}
	return ""
}

// outsAt is what the function there, and those that it calls, write of what is
// outside them.
func (n *neutraliser) outsAt(at string, seen map[string]bool) keys {
	if seen[at] {
		return nil
	}
	seen[at] = true
	on := slices.Clone(n.outs[at])
	for _, name := range n.callees[at] {
		on.add(n.outsAt(n.bodies[name], seen)...)
	}
	return on
}

// ---- a subtest that did not go to its end

// place is a function, and what it leaves in doubt when a test fails in it.
type place struct {
	file     string
	from, to int
	doubts   keys
	all      keys // that it writes for others to see
}

// subtests puts what each function of a package writes from where it can fail in
// doubt for when a test fails in it.
func (n *neutraliser) subtests(files []*ast.File) {
	for _, file := range files {
		if !ofTest(n.fset.Position(file.FileStart).Filename, file) {
			continue
		}
		ast.PreorderStack(file, nil, func(node ast.Node, stack []ast.Node) bool {
			if call, ok := node.(*ast.CallExpr); ok {
				n.givenToMaker(call)
			}
			if !isFunction(node) {
				return true
			}
			on, all := n.captured(node), slices.Clone(n.outs[n.at(node)])
			// A function in it is part of the same test, unless it runs subtests.
			for _, around := range slices.Backward(stack) {
				if isFunction(around) {
					if n.function(around).runs {
						break
					}
					on.add(n.captured(around)...)
					all.add(n.outs[n.at(around)]...)
				}
			}
			from, to := n.fset.Position(node.Pos()), n.fset.Position(node.End())
			n.places = append(n.places, place{from.Filename, from.Line, to.Line, on, all})
			return true
		})
	}
}

// givenToMaker: what a subtest's maker is given the address of.
func (n *neutraliser) givenToMaker(call *ast.CallExpr) {
	sub := n.subtest(call)
	if _, literal := sub.(*ast.FuncLit); literal || sub == nil {
		return
	}
	ast.Inspect(sub, func(node ast.Node) bool {
		if address, ok := node.(*ast.UnaryExpr); ok && address.Op == token.AND {
			n.whole.add(n.writtenKeys(address.X)...)
		}
		return true
	})
}

// captured is what the function writes of the variables from outside it, where a
// failure in it can leave the write undone or bring it about: after the first
// place where it may fail, or in a branching that holds one. What it wrote before
// is the same whether it failed or not.
func (n *neutraliser) captured(fn ast.Node) keys {
	var on keys
	failure := n.failures(fn)
	if n.blindIn(fn) {
		failure.first = fn.Pos()
	}
	written := func(e ast.Expr, at token.Pos) {
		if n.isOutside(e, fn) && failure.reaches(at) {
			on.add(n.writtenKeys(e)...)
		}
	}
	n.writesIn(fn, func(e ast.Expr) { written(e, e.Pos()) })
	// An assignment writes after what it is given is worked out, and any function may
	// write to a map, a slice or a pointer that it is given.
	ast.Inspect(fn, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.AssignStmt:
			for _, to := range without(node.Lhs, n.testing) {
				written(to, node.End())
			}
		case *ast.CallExpr:
			for _, arg := range without(node.Args, func(e ast.Expr) bool { return !n.refers(e) }) {
				written(arg, arg.Pos())
			}
		}
		return true
	})
	return on
}

func without[E any](list []E, those func(E) bool) []E {
	return slices.DeleteFunc(slices.Clone(list), those)
}

// blindIn: a failure was noted in the function at a line that names no call.
func (n *neutraliser) blindIn(fn ast.Node) bool {
	from, to := n.fset.Position(fn.Pos()), n.fset.Position(fn.End())
	return slices.ContainsFunc(n.blind, func(at token.Position) bool {
		return at.Filename == from.Filename && from.Line <= at.Line && at.Line <= to.Line
	})
}

// isOutside: a write to the expression is seen outside the function.
func (n *neutraliser) isOutside(e ast.Expr, fn ast.Node) bool {
	v := n.root(e)
	if v == nil {
		return false
	}
	if _, whole := e.(*ast.Ident); !whole {
		switch v.Type().Underlying().(type) {
		case *types.Pointer, *types.Map, *types.Slice:
			return true
		}
	}
	return v.Pos() < fn.Pos() || v.Pos() > fn.End()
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
		// What leaves the way before a failing statement did not, or it had not come.
		list := listOf(node)
		before := slices.Clone(list[:max(n.firstFailing(list), 0)])
		for _, s := range slices.DeleteFunc(before, func(s ast.Stmt) bool { return !mayLeave(s) }) {
			f.branchings = append(f.branchings, s)
		}
		switch node := node.(type) {
		case *ast.CallExpr, *ast.BranchStmt:
			if n.mayFail(node) {
				f.note(node.Pos())
			}
		case *ast.IfStmt, *ast.SwitchStmt, *ast.TypeSwitchStmt, *ast.SelectStmt:
			if n.holdsFailure(node) {
				f.branchings = append(f.branchings, node)
			}
		}
		return true
	})
	return f
}

// note keeps the first place where it may fail.
func (f *failures) note(at token.Pos) {
	if !f.first.IsValid() || at < f.first {
		f.first = at
	}
}

// holdsFailure: something in the node may fail.
func (n *neutraliser) holdsFailure(node ast.Node) bool {
	found := false
	ast.Inspect(node, func(inner ast.Node) bool {
		found = found || n.mayFail(inner)
		return !found
	})
	return found
}

// mayFail: the node is a call that fails a test, or is handed what it can fail one
// with, or led to a failure, or it is a goto to where one fails.
func (n *neutraliser) mayFail(node ast.Node) bool {
	if jump, ok := node.(*ast.BranchStmt); ok {
		return n.failing(jump) != nil
	}
	call, ok := node.(*ast.CallExpr)
	if !ok {
		return false
	}
	if _, always := n.alwaysFails[n.called(call)]; always || n.near[n.lineOf(call)] {
		return true
	}
	return n.endsTest(call) || slices.ContainsFunc(call.Args, n.testing)
}

// endsTest: the call is of panic, or of a method of the test that fails or skips
// it.
func (n *neutraliser) endsTest(call *ast.CallExpr) bool {
	switch fun := call.Fun.(type) {
	case *ast.Ident:
		return fun.Name == "panic" && !n.isCall(call)
	case *ast.SelectorExpr:
		name := fun.Sel.Name
		return n.testing(fun.X) && (failMethod(name) || strings.HasPrefix(name, "Skip") && name != "Skipped")
	}
	return false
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
