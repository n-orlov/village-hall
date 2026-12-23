package alone

// neutral.go: what the run of the parents alone changes in their test files.
//
// In that run no subtest fails: a check of one comes to what it comes to when it
// holds, and the subtest goes on (held.go). So a parent sees what a passing
// subtest leaves behind, but for a value that hangs on a check that did not hold
// (doubts.go): nobody knows what it would have been. A condition on such a value
// comes to a guess, made here.

import (
	"cmp"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/constant"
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

// writeOverlay writes to out the overlay base with the test files of the
// packages as the run alone of these parents has them.
func writeOverlay(repo, base, out string, paths, parents []string, failures [][]string) error {
	overlay, err := readOverlay(base)
	if err != nil {
		return err
	}
	fset := token.NewFileSet()
	loaded, err := loadWithHelpers(repo, fset, paths)
	if err != nil {
		return err
	}
	n := newNeutraliser(fset)
	if err := n.find(loaded, parents, failures); err != nil {
		return err
	}
	return n.writeWith(overlay, out, loaded)
}

// writeWith writes the changed files beside out, and the overlay with them to it.
func (n *neutraliser) writeWith(overlay overlayFile, out string, loaded []*packages.Package) error {
	dir, err := filepath.Abs(filepath.Dir(out))
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	if err := n.writeChanged(root, dir, loaded, overlay); err != nil {
		return err
	}
	data, err := json.Marshal(overlay)
	if err != nil {
		return err
	}
	return root.WriteFile(filepath.Base(out), data, 0o600)
}

func readOverlay(base string) (overlay overlayFile, err error) {
	data, err := os.ReadFile(base) //nolint:gosec // G304: the overlay named on the command line
	if err == nil {
		err = json.Unmarshal(data, &overlay)
	}
	if err != nil {
		return overlay, fmt.Errorf("%s: %w", base, err)
	}
	return overlay, nil
}

// writeChanged writes the changed test files into the directory, and what each
// stands for into the overlay.
func (n *neutraliser) writeChanged(root *os.Root, dir string, loaded []*packages.Package, overlay overlayFile) error {
	seen := map[string]bool{}
	for _, p := range loaded {
		n.in(p)
		for _, file := range p.Syntax {
			name := n.fset.Position(file.FileStart).Filename
			if !ofTest(name, file) || seen[name] {
				continue
			}
			seen[name] = true
			to := fmt.Sprintf("alone%d_test.go", len(seen))
			if err := root.WriteFile(to, n.rewrite(file, n.sources[name]), 0o600); err != nil {
				return err
			}
			overlay.Replace[name] = filepath.Join(dir, to)
		}
	}
	return nil
}

// loadWithHelpers is the packages and those of the checkout that they are built
// from, a package built with its tests before the one without.
func loadWithHelpers(repo string, fset *token.FileSet, paths []string) ([]*packages.Package, error) {
	var all []string
	for _, p := range paths {
		with, err := withModule(repo, []string{p})
		if err != nil {
			return nil, err
		}
		all = append(all, with...)
	}
	slices.Sort(all)
	loaded, err := load(&packages.Config{Mode: packages.LoadSyntax, Dir: repo, Fset: fset, Tests: true}, slices.Compact(all))
	if err != nil {
		return nil, err
	}
	// The test binaries' own main packages are no file of the checkout.
	loaded = slices.DeleteFunc(loaded, func(p *packages.Package) bool { return strings.HasSuffix(p.ID, ".test") })
	slices.SortStableFunc(loaded, func(a, b *packages.Package) int { return cmp.Compare(len(b.Syntax), len(a.Syntax)) })
	return loaded, nil
}

func load(config *packages.Config, paths []string) ([]*packages.Package, error) {
	loaded, err := packages.Load(config, paths...)
	if err != nil {
		return nil, fmt.Errorf("the source of %s: %w", paths[0], err)
	}
	return loaded, nil
}

// withModule adds the packages of the checkout that the first one is built from:
// what a helper of theirs does is read, not guessed.
func withModule(repo string, paths []string) ([]string, error) {
	loaded, err := load(&packages.Config{
		Mode: packages.NeedName | packages.NeedImports | packages.NeedDeps | packages.NeedModule, Dir: repo, Tests: true,
	}, paths[:1])
	if err != nil {
		return nil, err
	}
	paths = slices.Clone(paths)
	for p := range packages.Postorder(loaded) {
		if p.Module != nil && p.Module.Main && !ofTests(p) && !slices.Contains(paths, p.ID) {
			paths = append(paths, p.ID)
		}
	}
	return paths, nil
}

// ofTests: the package is one that `go test` makes: a variant built with test
// files, an external test's or a test binary's.
func ofTests(p *packages.Package) bool {
	return p.ID != p.PkgPath || strings.HasSuffix(p.PkgPath, ".test")
}

// ofTest: the file is a test's, or a helper of tests. Nothing else is changed.
func ofTest(name string, file *ast.File) bool {
	return strings.HasSuffix(name, "_test.go") || slices.ContainsFunc(file.Imports, func(i *ast.ImportSpec) bool { return i.Path.Value == `"testing"` })
}

// insert is text to put into a file. None of it ends a line. At one place stand
// first what closes nodes, the later ones first, then statements, then what opens
// nodes.
type insert struct {
	at, class, order int
	text             string
}

const (
	closing = iota
	statement
	opening
)

// runtimeOf is the name the changed files have for the overlay's package testing.
const runtimeOf = "aloneTesting"

func (n *neutraliser) insert(at token.Pos, text string) { n.insertAs(at, statement, 1, text) }

func (n *neutraliser) insertAs(at token.Pos, class, direction int, text string) {
	n.inserts = append(n.inserts, insert{n.fset.Position(at).Offset, class, direction * len(n.inserts), text})
}

// around puts text on both sides of a node.
func (n *neutraliser) around(node ast.Node, before, after string) {
	n.insertAs(node.Pos(), opening, 1, before)
	n.insertAs(node.End(), closing, -1, after)
}

// rewrite is the file with its checks held, its doubts kept account of and its
// conditions guessed at. Each line stays where it was.
func (n *neutraliser) rewrite(file *ast.File, src []byte) []byte {
	n.inserts, n.valued = nil, map[ast.Expr]bool{}
	ast.PreorderStack(file, nil, func(node ast.Node, stack []ast.Node) bool {
		stack = append(slices.Clone(stack), node)
		switch node := node.(type) {
		case ast.Stmt:
			n.changeStatement(node, stack)
		case *ast.GenDecl:
			return node.Tok == token.VAR
		case *ast.FuncDecl:
			if node.Body != nil {
				n.changeFunction(node, node.Type, node.Body)
			}
		case ast.Expr:
			n.changeExpression(node, stack)
		}
		return true
	})
	n.insert(file.Name.End(), "; import "+runtimeOf+` "testing"`)
	slices.SortFunc(n.inserts, func(a, b insert) int {
		return cmp.Or(cmp.Compare(a.at, b.at), cmp.Compare(a.class, b.class), cmp.Compare(a.order, b.order))
	})
	var out []byte
	done := 0
	for _, i := range n.inserts {
		out = append(append(out, src[done:i.at]...), i.text...)
		done = i.at
	}
	out = append(out, src[done:]...)
	return n.told(out, n.fset.Position(file.FileStart).Filename)
}

func (n *neutraliser) changeExpression(e ast.Expr, stack []ast.Node) {
	switch e := e.(type) {
	case *ast.CallExpr:
		n.tellGiven(e, stack)
		n.settleArguments(e, stack)
	case *ast.FuncLit:
		n.changeFunction(e, e.Type, e.Body)
	}
	if !n.valued[e] && isCondition(e) {
		n.value(e, wayUnknown, stack)
	}
}

// told is the file with what the runtime has to know of it at its end.
func (n *neutraliser) told(out []byte, file string) []byte {
	lines := func(of keys) string {
		var here []string
		for _, line := range of {
			if number, ok := strings.CutPrefix(line, file+":"); ok {
				here = append(here, number)
			}
		}
		return strings.Join(here, ", ")
	}
	out = fmt.Appendf(out, "\nvar _ = %s.AloneFile(%q, []int{%s}, []int{%s})\n", runtimeOf, file, lines(n.decided), lines(n.always))
	for _, p := range append(slices.Clone(n.places), place{file: file, doubts: n.whole}) {
		if p.file == file && len(p.doubts)+len(p.all) > 0 {
			out = fmt.Appendf(out, "var _ = %s.AloneWhole(%q, %d, %d, []int{%s}, []int{%s})\n", runtimeOf, file, p.from, p.to, n.numbersOf(p.doubts), n.numbersOf(p.all))
		}
	}
	return out
}

// changeFunction: what a check put in doubt in an earlier call of the function is
// not in doubt in this one.
func (n *neutraliser) changeFunction(fn ast.Node, of *ast.FuncType, body *ast.BlockStmt) {
	fresh := slices.Clone(n.again[n.at(fn)])
	if n.names[n.at(fn)] == "" {
		fresh.add(n.namesOf(of.Params)...)
	}
	for _, key := range fresh {
		if key != "" {
			n.say(body.Lbrace+1, []string{n.setTo(key, nil)})
		}
	}
}

// inList: the end of the stack is a statement of a list, with room beside it.
func inList(stack []ast.Node) bool {
	stmt, ok := stack[len(stack)-1].(ast.Stmt)
	return ok && len(stack) > 1 && slices.Contains(listOf(stack[len(stack)-2]), stmt)
}

func (n *neutraliser) say(at token.Pos, said []string) {
	for _, s := range said {
		n.insert(at, s+"; ")
	}
}

func (n *neutraliser) changeStatement(stmt ast.Stmt, stack []ast.Node) {
	n.beforeFailing(stmt, stack)
	switch stmt := stmt.(type) {
	case *ast.IfStmt:
		n.held(n.checks[n.at(stmt)], stmt.Cond, n.failsBy(stmt), n.effects(stmt.Init, stack), stack)
		n.leftBy(stmt, stack)
	case *ast.LabeledStmt:
		n.partLabel(stmt)
	case *ast.ReturnStmt:
		n.changeReturn(stmt, stack)
	case *ast.ForStmt, *ast.SwitchStmt, *ast.RangeStmt, *ast.CommClause:
		n.changeBranching(stmt, stack)
	case *ast.ExprStmt:
		n.unlessGivenDoubted(stmt, stack)
		n.after(stmt, stack)
	case *ast.AssignStmt, *ast.DeclStmt, *ast.IncDecStmt, *ast.SendStmt:
		n.after(stmt, stack)
	}
}

// partLabel parts the statement from its label where noteLabels did.
func (n *neutraliser) partLabel(stmt *ast.LabeledStmt) {
	if empty, ok := stmt.Stmt.(*ast.EmptyStmt); ok && empty.Implicit {
		n.insertAs(stmt.Colon+1, closing, 1, ";")
	}
}

// changeBranching changes a loop, a switch or a case of a select.
func (n *neutraliser) changeBranching(stmt ast.Stmt, stack []ast.Node) {
	switch stmt := stmt.(type) {
	case *ast.ForStmt:
		// A guess could keep the loop going for good.
		n.skip(stmt.Cond)
	case *ast.SwitchStmt:
		n.changeSwitch(stmt, stack)
	case *ast.RangeStmt:
		n.changeRange(stmt, stack)
	case *ast.CommClause:
		n.say(stmt.Colon+1, n.effects(stmt.Comm, stack))
	}
}

// unlessGivenDoubted: a foreign function that is given the test may fail it for what
// it is given besides, so it is left out when that is in doubt.
func (n *neutraliser) unlessGivenDoubted(stmt *ast.ExprStmt, stack []ast.Node) {
	call, ok := stmt.X.(*ast.CallExpr)
	if !ok || !n.isForeign(call) {
		return
	}
	if i := slices.IndexFunc(call.Args, n.testing); i >= 0 {
		n.unlessDoubted(stmt, call.Args[i], n.readsOf(call, stack).all(), stack)
	}
}

func (n *neutraliser) after(stmt ast.Stmt, stack []ast.Node) {
	if inList(stack) {
		for _, s := range n.effects(stmt, stack) {
			n.insert(stmt.End(), "; "+s)
		}
		n.leftBy(stmt, stack)
	}
}

// beforeFailing: a failing statement that no check decides on, and one whose
// message is made of what may not be there.
func (n *neutraliser) beforeFailing(stmt ast.Stmt, stack []ast.Node) {
	fails := n.failing(stmt)
	if fails == nil || !inList(stack) {
		return
	}
	if t, ok := n.strays[n.at(stmt)]; ok {
		n.insert(stmt.Pos(), runtimeOf+".AloneStray("+t+"); ")
	}
	var on keys
	if call := callOf(stmt); call != nil {
		for _, arg := range call.Args {
			on.add(n.readsOf(arg, stack).variables...)
		}
	}
	if len(on) > 0 {
		n.insert(stmt.Pos(), "if "+n.doubted(on)+" { "+runtimeOf+".AloneFails("+n.text(fails)+") }; ")
	}
}

func (n *neutraliser) changeSwitch(s *ast.SwitchStmt, stack []ast.Node) {
	first := n.effects(s.Init, stack)
	if s.Tag != nil {
		if len(first) > 0 && n.info.Types[s.Tag].Value == nil {
			n.around(s.Tag, runtimeOf+".AloneArgument(", ", "+strings.Join(first, ", ")+")")
		}
		n.settleTag(s, stack)
		return
	}
	for _, clause := range s.Body.List {
		clause := clause.(*ast.CaseClause)
		way := wayUnknown
		if n.fails(clause.Body) != nil {
			way = wayTrue
		}
		for _, c := range clause.List {
			n.held(n.checks[n.at(clause)], c, way, first, append(slices.Clone(stack), s.Body, clause))
			first = nil
		}
	}
}

func (n *neutraliser) changeRange(s *ast.RangeStmt, stack []ast.Node) {
	on := n.readsOf(s.X, stack).all()
	if t := n.fails(s.Body.List); t != nil {
		n.unlessDoubted(s, t, on, stack)
	}
	for _, to := range []ast.Expr{s.Key, s.Value} {
		if to != nil {
			n.say(s.Body.Lbrace+1, n.write(to, s.X, nil, stack))
		}
	}
}

// changeReturn says what is in doubt of what a function returns.
func (n *neutraliser) changeReturn(s *ast.ReturnStmt, stack []ast.Node) {
	fn := innermostFunction(stack)
	name := n.names[n.at(fn)]
	if len(s.Results) == 0 {
		n.sayNamedResults(s, fn, name)
	}
	for i, result := range s.Results {
		if _, all := n.info.Types[result].Type.(*types.Tuple); all {
			return
		}
		if name != "" {
			n.sayReturned(s, result, n.setTo(resultKey(name, i), n.readsOf(result, stack).all()))
		}
		if n.plainBool(result) {
			n.value(result, wayUnknown, stack)
		}
	}
}

// sayNamedResults is changeReturn for a return without values.
func (n *neutraliser) sayNamedResults(s *ast.ReturnStmt, fn ast.Node, name string) {
	of, _ := signatureOf(fn)
	for i, key := range n.namesOf(of.Results) {
		if name != "" {
			n.say(s.Pos(), []string{n.setTo(resultKey(name, i), keys{key})})
		}
	}
}

// sayReturned says it when the result was worked out.
func (n *neutraliser) sayReturned(s *ast.ReturnStmt, result ast.Expr, said string) {
	if t := n.info.Types[result]; t.Value != nil || t.IsNil() {
		n.say(s.Pos(), []string{said})
		return
	}
	n.around(result, runtimeOf+".AloneArgument(", ", "+said+")")
}

// tellGiven has a call of a function of the test files say which parameters it
// puts in doubt, and which it does not.
func (n *neutraliser) tellGiven(call *ast.CallExpr, stack []ast.Node) {
	name := n.called(call)
	params := n.params[name]
	if params == nil && !n.unnamed(call) {
		return
	}
	if n.resultUsed(call, stack) {
		n.tellResult(call, stack)
	}
	if params != nil {
		n.tellParameters(call, params, stack)
	} else if home := n.home(stack); home != nil && len(n.failedOn(call, home)) > 0 {
		n.around(call.Fun, runtimeOf+".AloneArgument(", fmt.Sprintf(", %s.AloneCalls(%d))", runtimeOf, n.number("call "+n.at(call.Fun))))
	}
}

// tellParameters says it of the parameters and the receiver.
func (n *neutraliser) tellParameters(call *ast.CallExpr, params []string, stack []ast.Node) {
	name := n.called(call)
	var told []string
	if sel, ok := call.Fun.(*ast.SelectorExpr); ok && n.receivers[name] != "" {
		told = n.tell(n.receivers[name], []ast.Expr{sel.X}, stack)
	}
	for i, p := range params {
		if i >= len(call.Args) || p == "" {
			break
		}
		args := call.Args[i : i+1]
		if i == len(params)-1 {
			args = call.Args[i:]
		}
		told = append(told, n.tell(p, args, stack)...)
	}
	n.tellWith(call, told, stack)
}

// resultUsed: the call gives one result, to something that is around it.
func (n *neutraliser) resultUsed(call *ast.CallExpr, stack []ast.Node) bool {
	if len(stack) < 2 || n.resultsOf(call) != 1 {
		return false
	}
	switch stack[len(stack)-2].(type) {
	case *ast.GoStmt, *ast.DeferStmt, *ast.ExprStmt:
		return false
	}
	return true
}

// tellResult: what a check in the call looked at is in doubt, so what it is told of
// is too.
func (n *neutraliser) tellResult(call *ast.CallExpr, stack []ast.Node) {
	said := n.effectsOfCall(call, stack)
	if name := n.called(call); n.params[name] != nil {
		said = append(said, n.setTo(n.siteKey(call), keys{resultKey(name, 0)}))
	}
	if len(said) > 0 {
		n.around(call, runtimeOf+".AloneArgument(", ", "+strings.Join(said, ", ")+")")
	}
}

// tell is what a parameter is given: one value, or several for the last one.
func (n *neutraliser) tell(p string, args []ast.Expr, stack []ast.Node) []string {
	if n.testing(args[0]) {
		return nil
	}
	if len(args) == 1 && n.isCopied(args[0]) {
		return n.copyOf(p, args[0], nil)
	}
	var on keys
	for _, arg := range args {
		on.add(n.readsOf(arg, stack).all()...)
	}
	return []string{n.setTo(p, on)}
}

// tellWith says it with an argument that is worked out for the call, or else before
// the statement.
func (n *neutraliser) tellWith(call *ast.CallExpr, told []string, stack []ast.Node) {
	if len(told) == 0 {
		return
	}
	for _, arg := range slices.Backward(call.Args) {
		t := n.info.Types[arg]
		if _, several := t.Type.(*types.Tuple); t.Value == nil && !t.IsNil() && !several {
			n.around(arg, runtimeOf+".AloneArgument(", ", "+strings.Join(told, ", ")+")")
			return
		}
	}
	for i := len(stack); i > 1; i-- {
		if inList(stack[:i]) {
			n.say(stack[i-1].Pos(), told)
			return
		}
	}
}

// unlessDoubted leaves out a statement of a list by which the judged test t would
// fail for a value that nobody knows.
func (n *neutraliser) unlessDoubted(stmt ast.Stmt, t ast.Expr, on keys, stack []ast.Node) {
	if len(on) > 0 && inList(stack) {
		n.around(stmt, fmt.Sprintf("if !%s.AloneSpared(%s, %s) { ", runtimeOf, n.text(t), n.doubted(on)), " }")
	}
}

// held writes a condition: first what a statement before it says, then what the
// check c says of it, around what is guessed of its sides.
func (n *neutraliser) held(c *assertion, cond ast.Expr, way way, first []string, stack []ast.Node) {
	if n.plainBool(cond) {
		if len(first) > 0 {
			n.around(cond, runtimeOf+".AloneAfter("+strings.Join(first, ", ")+")(", ")")
		}
		if c != nil {
			// What holding settles is taken out of doubt after the check.
			settled := n.settledBy(c, cond, stack)
			for _, s := range settled {
				n.around(cond, s.before, s.after)
			}
			open := fmt.Sprintf("%s.AloneHeld(%s, %d, %v, ", runtimeOf, c.t, c.id, c.want)
			n.around(cond, open, strings.TrimSuffix(", "+n.numbersOf(c.doubts), ", ")+")")
		}
	}
	if by, ok := stack[len(stack)-1].(*ast.IfStmt); ok && c == nil {
		if back, _ := n.goesBack(by); back {
			n.skip(cond) // as for a loop
			return
		}
	}
	n.value(cond, way, stack)
}

func (n *neutraliser) skip(e ast.Expr) {
	if e != nil {
		ast.Inspect(e, func(node ast.Node) bool {
			if e, ok := node.(ast.Expr); ok {
				n.valued[e] = true
			}
			return true
		})
	}
}

// way is what of a condition fails the test at once.
type way int

const (
	wayUnknown way = iota // neither, or more than the condition decides
	wayTrue
	wayFalse
)

// failsBy: which way of the statement fails.
func (n *neutraliser) failsBy(s *ast.IfStmt) way {
	body := n.fails(s.Body.List) != nil
	other, _ := s.Else.(*ast.BlockStmt)
	switch {
	case body && (other == nil || n.fails(other.List) == nil):
		return wayTrue
	case !body && other != nil && n.fails(other.List) != nil, n.guards[n.at(s)]:
		return wayFalse
	}
	return wayUnknown
}

func compares(op token.Token) bool {
	switch op {
	case token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
		return true
	}
	return false
}

func logical(op token.Token) bool { return op == token.LAND || op == token.LOR }

// isCondition: the expression is a condition wherever it stands.
func isCondition(e ast.Expr) bool {
	switch e := e.(type) {
	case *ast.BinaryExpr:
		return compares(e.Op) || logical(e.Op)
	case *ast.UnaryExpr:
		return e.Op == token.NOT
	}
	return false
}

func (n *neutraliser) plainBool(e ast.Expr) bool {
	t, ok := n.info.TypeOf(e).(*types.Basic)
	return ok && t.Info()&types.IsBoolean != 0
}

// value writes a guess beside each side of a condition that hangs on a value in
// doubt. A side that would fail the test by itself does not: it is a check of
// what a subtest did, which passed. Any other side is what a subtest that did its
// work leaves (guess), so that the parent's own side beside it decides.
func (n *neutraliser) value(e ast.Expr, fails way, stack []ast.Node) {
	alone := "false"
	if fails != wayUnknown {
		alone = "true"
	}
	n.side(e, fails == wayFalse, alone, stack)
}

// side: turned says that the test fails by the opposite of e. alone is whether
// nothing else has to hold for it: true, false, or, where another side does, that
// this one is in doubt as well.
func (n *neutraliser) side(e ast.Expr, turned bool, alone string, stack []ast.Node) {
	n.valued[e] = true
	switch x := e.(type) {
	case *ast.ParenExpr:
		n.side(x.X, turned, alone, stack)
		return
	case *ast.UnaryExpr:
		if x.Op == token.NOT {
			n.side(x.X, !turned, alone, stack)
			return
		}
	case *ast.BinaryExpr:
		if logical(x.Op) {
			n.bothSides(x, turned, alone, stack)
			return
		}
	}
	if n.plainBool(e) {
		n.guessSide(e, n.guessOf(e, turned, alone), n.readsOfSide(e, stack))
	}
}

// bothSides is side for each of the two.
func (n *neutraliser) bothSides(x *ast.BinaryExpr, turned bool, alone string, stack []ast.Node) {
	if both := (x.Op == token.LAND) != turned; both && alone == "true" {
		alone = n.allDoubted(x, stack)
	}
	n.side(x.X, turned, alone, stack)
	n.side(x.Y, turned, alone, stack)
}

// guessOf is what the side comes to when it is in doubt, in Go.
func (n *neutraliser) guessOf(e ast.Expr, turned bool, alone string) string {
	guess := fmt.Sprint(n.guess(e))
	key, opposite := n.sideKey(e)
	settled, asked := n.settled[key]
	switch safe := fmt.Sprint(turned); {
	case asked:
		return fmt.Sprint(settled != opposite)
	case guess == safe || alone == "true":
		return safe
	case alone == "false":
		return guess
	case turned:
		return alone
	}
	return "!(" + alone + ")"
}

// guessSide has the side come to the guess when something that it reads is in doubt.
func (n *neutraliser) guessSide(e ast.Expr, guess string, on reads) {
	// What a call returns is known after it only, and what it does is not left out.
	if len(on.results) > 0 || len(on.variables) > 0 && n.works(e) {
		n.around(e, runtimeOf+".AloneSide(", ", "+guess+", "+n.doubted(on.all())+")")
		return
	}
	if len(on.variables) > 0 {
		doubted := n.doubted(on.variables)
		n.around(e, "("+doubted+" && ("+guess+") || !"+doubted+" && (", "))")
	}
}

// works: the expression runs code of the test files.
func (n *neutraliser) works(e ast.Expr) bool {
	found := false
	ast.Inspect(e, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.FuncLit:
			found = true
		case *ast.CallExpr:
			found = found || n.isCall(node) && !n.isForeign(node)
		}
		return !found
	})
	return found
}

// allDoubted asks whether each side of the condition hangs on a value in doubt.
func (n *neutraliser) allDoubted(e ast.Expr, stack []ast.Node) string {
	switch x := e.(type) {
	case *ast.ParenExpr:
		return n.allDoubted(x.X, stack)
	case *ast.UnaryExpr:
		if x.Op == token.NOT {
			return n.allDoubted(x.X, stack)
		}
	case *ast.BinaryExpr:
		if logical(x.Op) {
			return bothOf(n.allDoubted(x.X, stack), n.allDoubted(x.Y, stack))
		}
	}
	return n.doubted(n.readsOfSide(e, stack).variables)
}

// bothOf is a && b, in Go.
func bothOf(a, b string) string {
	if a == "false" || b == "false" {
		return "false"
	}
	return a + " && " + b
}

// readsOfSide: a comparison is made of what it compares.
func (n *neutraliser) readsOfSide(e ast.Expr, stack []ast.Node) reads {
	x, ok := e.(*ast.BinaryExpr)
	if !ok {
		return n.readsOf(e, stack)
	}
	a, b := n.readsOf(x.X, stack), n.readsOf(x.Y, stack)
	a.variables.add(b.variables...)
	a.results.add(b.results...)
	return a
}

// guess is what a side comes to for a value that a passing subtest left: it is
// not the zero of its type, no error, and what it is compared with.
func (n *neutraliser) guess(e ast.Expr) bool {
	x, ok := e.(*ast.BinaryExpr)
	if !ok {
		return true
	}
	value, other, op := x.X, x.Y, x.Op
	if n.info.Types[value].Value != nil || n.isZero(value) {
		value, other, op = other, value, mirrored(op)
	}
	return n.guessCompared(value, op, other)
}

func (n *neutraliser) guessCompared(value ast.Expr, op token.Token, other ast.Expr) bool {
	zero := n.isZero(other)
	switch op {
	case token.EQL:
		return !zero || n.isError(value)
	case token.NEQ:
		return zero && !n.isError(value)
	case token.LSS:
		return !zero && !isOne(n.info.Types[other].Value)
	}
	return op != token.LEQ || !zero
}

func isOne(k constant.Value) bool {
	return k != nil && constant.Compare(k, token.EQL, constant.MakeInt64(1))
}

func mirrored(op token.Token) token.Token {
	switch op {
	case token.LSS:
		return token.GTR
	case token.GTR:
		return token.LSS
	case token.LEQ:
		return token.GEQ
	case token.GEQ:
		return token.LEQ
	}
	return op
}

func (n *neutraliser) isZero(e ast.Expr) bool {
	t := n.info.Types[e]
	if t.IsNil() {
		return true
	}
	if t.Value == nil {
		return false
	}
	switch t.Value.Kind() {
	case constant.Bool:
		return !constant.BoolVal(t.Value)
	case constant.String:
		return constant.StringVal(t.Value) == ""
	case constant.Int, constant.Float:
		return constant.Sign(t.Value) == 0
	}
	return false
}

func (n *neutraliser) isError(e ast.Expr) bool {
	t := n.info.TypeOf(e)
	return t != nil && types.Identical(t, types.Universe.Lookup("error").Type())
}
