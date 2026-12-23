package main

import (
	"fmt"
	"go/constant"
	"go/token"
	"go/types"
	"slices"
	"strings"

	"golang.org/x/tools/go/ssa"
)

// flow holds two runs of a test's code beside each other: the one that was, in
// which subtests failed, and the one that would have been had they passed. What
// differs between the two starts at the results that told the test of a failure
// (t.Run, t.Failed) and at the branches on which a subtest failed, and spreads
// from there through values, variables and branches. A failing call that only the
// first run reaches was made because a subtest failed.
//
// Everything is per place in the code, not per time it ran: of a t.Run in a loop
// a call on the branch for a passed subtest is of a pass, though another failed.
type flow struct {
	fns   []*ssa.Function
	made  map[*ssa.Function]ssa.Instruction // where a function literal is created
	args  map[ssa.Value]ssa.Value           // what a parameter was given, on the stacks
	links []link                            // the failing call's own way into helpers

	told    map[ssa.Value]constant.Value  // a result that told of a failure: the passing one
	helpers map[ssa.Value][]*ssa.Function // calls in which the test was told of one
	forced  map[*ssa.BasicBlock]int       // the way a branch goes when the subtest passes
	ended   map[*ssa.BasicBlock]int       // the instruction that ended a failed subtest

	shapes map[*ssa.Function]*shape
	does   map[*ssa.Function]*effects
	writes map[ssa.Value][]change // by the variable's root
	open   map[ssa.Value]bool     // variables whose address goes elsewhere

	passing map[ssa.Value]constant.Value // the values in the run that would have been
	taken   map[edge]bool                // and the ways it goes
	differs map[ssa.Value]bool           // the values that differ between the two runs
	fates   map[*ssa.BasicBlock]fate
	moved   bool // the last round found something new
}

// fate is which of the two runs reaches a block that the other does not.
type fate int

const (
	both    fate = iota // reached by both, or by neither
	missed              // only by the run in which the subtests passed
	unknown             // by one of them
	because             // only by the run in which one failed
)

// edge is a way out of a block.
type edge struct {
	from *ssa.BasicBlock
	way  int
}

// link is a call of a helper on the failing call's stack.
type link struct {
	made ssa.CallInstruction
	fn   *ssa.Function
}

// cell is a variable, or a part of one: what holds it and the way in from there.
type cell struct {
	root ssa.Value
	path string
}

// change is an instruction that may write to a cell, from these values.
type change struct {
	cell cell
	by   ssa.Instruction
	from []ssa.Value
}

func newFlow() *flow {
	return &flow{
		made: map[*ssa.Function]ssa.Instruction{}, args: map[ssa.Value]ssa.Value{},
		told: map[ssa.Value]constant.Value{}, helpers: map[ssa.Value][]*ssa.Function{},
		forced: map[*ssa.BasicBlock]int{}, ended: map[*ssa.BasicBlock]int{},
		shapes: map[*ssa.Function]*shape{}, does: map[*ssa.Function]*effects{}, writes: map[ssa.Value][]change{}, open: map[ssa.Value]bool{},
		passing: map[ssa.Value]constant.Value{}, taken: map[edge]bool{},
		differs: map[ssa.Value]bool{}, fates: map[*ssa.BasicBlock]fate{},
	}
}

// include takes a function in, with the one it is a literal of and all of that
// one's literals.
func (f *flow) include(fn *ssa.Function) {
	for fn.Parent() != nil {
		fn = fn.Parent()
	}
	if f.shapes[fn] == nil {
		f.addTree(fn)
	}
}

func (f *flow) addTree(fn *ssa.Function) {
	f.fns = append(f.fns, fn)
	f.shapes[fn] = shapeOf(fn)
	for instr := range instructions(fn) {
		for _, v := range operands(instr) {
			if literal, ok := v.(*ssa.Function); ok && literal.Parent() == fn {
				f.made[literal] = instr
			}
		}
	}
	for _, literal := range fn.AnonFuncs {
		f.addTree(literal)
	}
}

// tell: the last call of the stack told the test that a subtest, or the test
// itself, had failed.
func (f *flow) tell(stack [][]ssa.CallInstruction, failed bool) {
	for _, l := range f.follow(stack) {
		if v := l.made.Value(); v != nil {
			f.helpers[v] = append(f.helpers[v], l.fn)
		}
	}
	for _, made := range last(stack) {
		if v := made.Value(); v != nil {
			f.told[v] = constant.MakeBool(!failed)
		}
	}
}

// enter: the stack is the failing call's own.
func (f *flow) enter(stack [][]ssa.CallInstruction) { f.links = f.follow(stack) }

// failing: a subtest failed by the last call of the stack. A function that the
// failing call in question went through from somewhere else stays out: what
// happened in it then was another time.
func (f *flow) failing(stack, own [][]ssa.CallInstruction, method string) {
	f.follow(stack)
	for i, made := range stack {
		if !sameWay(stack, own, i) {
			return
		}
		for _, m := range made {
			if i == len(stack)-1 {
				f.force(m.Block())
			}
			if method == "FailNow" || method == "Fatal" || method == "Fatalf" {
				f.end(m)
			}
		}
	}
}

// end: the subtest ended in this call.
func (f *flow) end(made ssa.CallInstruction) {
	b := made.Block()
	at := slices.Index(b.Instrs, made.(ssa.Instruction))
	if old, ok := f.ended[b]; !ok || at < old {
		f.ended[b] = at
	}
}

// sameWay: the own stack does not go through the function at this level of the
// other, or came to it by the same calls.
func sameWay(stack, own [][]ssa.CallInstruction, level int) bool {
	fn := parentOf(stack[level])
	at := slices.IndexFunc(own, func(made []ssa.CallInstruction) bool { return fn != nil && parentOf(made) == fn })
	return at < 0 || at == level && slices.EqualFunc(stack[:level], own[:level], slices.Equal[[]ssa.CallInstruction])
}

func parentOf(made []ssa.CallInstruction) *ssa.Function {
	if len(made) == 0 {
		return nil
	}
	return made[0].Parent()
}

// force sends the branches that decided on a block the other way.
func (f *flow) force(b *ssa.BasicBlock) {
	for _, e := range f.shapes[b.Parent()].controls[b] {
		f.forced[e.from] = 1 - e.way
	}
}

// follow takes in the functions of a stack and gives the calls between them,
// each helper's parameters bound to what it was called with.
func (f *flow) follow(stack [][]ssa.CallInstruction) []link {
	var links []link
	for i, calls := range stack {
		for _, made := range calls {
			f.include(made.Parent())
			if i+1 == len(stack) {
				continue
			}
			if fn := parentOf(stack[i+1]); callsIt(made, fn) {
				links = append(links, link{made, fn})
				f.bind(made, fn)
			}
		}
	}
	return links
}

// callsIt: the call can be one of the function.
func callsIt(made ssa.CallInstruction, fn *ssa.Function) bool {
	if fn == nil {
		return false
	}
	callee := made.Common().StaticCallee()
	return callee == nil && len(arguments(made)) == len(parameters(made, fn)) || callee != nil && callee.Pos() == fn.Pos()
}

func arguments(made ssa.CallInstruction) []ssa.Value { return made.Common().Args }

// parameters are those the arguments go to: an interface method's receiver is
// not among the arguments.
func parameters(made ssa.CallInstruction, fn *ssa.Function) []*ssa.Parameter {
	if made.Common().IsInvoke() && len(fn.Params) > 0 {
		return fn.Params[1:]
	}
	return fn.Params
}

// bind notes what the parameters are; one that is given two different things is
// left alone.
func (f *flow) bind(made ssa.CallInstruction, fn *ssa.Function) {
	for i, p := range parameters(made, fn) {
		arg := arguments(made)[i]
		if old, ok := f.args[p]; ok && f.cellOf(old) != f.cellOf(arg) {
			arg = p
		}
		f.args[p] = arg
	}
}

// solve goes through the run that would have been, then through what differs.
// Both only ever add, so both end.
func (f *flow) solve() {
	for _, fn := range f.fns {
		for instr := range instructions(fn) {
			f.addWrites(instr)
		}
	}
	f.untilSettled(func() { f.each(f.runPassing) })
	f.untilSettled(func() {
		// Whole, so that what is compared below was decided by the same branches.
		f.untilSettled(func() { f.each(f.decideFates) })
		f.moved = false
		f.enterHelpers()
		f.each(f.spread)
	})
}

func (f *flow) untilSettled(round func()) {
	for f.moved = true; f.moved; {
		f.moved = false
		round()
	}
}

func (f *flow) each(do func(*ssa.Function)) {
	for _, fn := range f.fns {
		do(fn)
	}
}

// becauseOfFailure: the run in which the subtests passed does not make the call.
func (f *flow) becauseOfFailure(made ssa.CallInstruction) bool {
	fate := f.fateAt(made)
	return fate == unknown || fate == because
}

// ---- the run that would have been

// ownWay: the run comes to the call, and to the place where each function
// literal around it is made, by branches on settled conditions alone.
func (f *flow) ownWay(made ssa.CallInstruction) bool {
	for at := made.(ssa.Instruction); at != nil; at = f.made[at.Parent()] {
		if !f.settledBlock(at.Block(), map[*ssa.BasicBlock]bool{}) {
			return false
		}
	}
	return true
}

// settledBlock: no branch decides on the block, or the run takes one that does,
// from a block of the same kind, on a settled condition. The other condition of a
// `||` is passed by as well: its other way leads to where the way here does, and
// the run of the parents alone gave it the value of a check that passed
// (neutral.go). chain holds the blocks that the way goes on to.
func (f *flow) settledBlock(b *ssa.BasicBlock, chain map[*ssa.BasicBlock]bool) bool {
	if !f.passingRuns(b) || chain[b] {
		return false
	}
	chain[b] = true
	defer delete(chain, b)
	controls := f.shapes[b.Parent()].controls[b]
	return len(controls) == 0 || slices.ContainsFunc(controls, func(e edge) bool {
		if branch, ok := last(e.from.Instrs).(*ssa.If); ok {
			if !f.passingGoes(e) || !chain[e.from.Succs[1-e.way]] && !f.settled(branch.Cond, branch, map[ssa.Value]bool{}) {
				return false
			}
		}
		return f.settledBlock(e.from, chain)
	})
}

// settled: what the value is in the run that would have been is known from the
// source, or is what it was when the subtests failed: the run that was can be
// taken at its word for it.
func (f *flow) settled(v ssa.Value, at ssa.Instruction, seen map[ssa.Value]bool) bool {
	if c := f.constantOf(v); !f.differsAt(v, at) || c != nil && c.Kind() == constant.Bool || seen[v] {
		return true
	}
	seen[v] = true
	switch v := v.(type) {
	case *ssa.Phi:
		// What it is by the ways that the run comes.
		for i, e := range edgesInto(v.Block()) {
			if f.taken[e] && !f.settled(v.Edges[i], last(e.from.Instrs), seen) {
				return false
			}
		}
		return true
	case *ssa.UnOp:
		return v.Op == token.NOT && f.settled(v.X, v, seen)
	case *ssa.BinOp:
		return f.settled(v.X, v, seen) && f.settled(v.Y, v, seen)
	case *ssa.Parameter:
		given, ok := f.args[v].(ssa.Instruction)
		return ok && f.settled(f.args[v], given, seen)
	}
	return false
}

func (f *flow) runPassing(fn *ssa.Function) {
	for _, b := range fn.Blocks {
		if !f.passingRuns(b) {
			continue
		}
		for _, instr := range b.Instrs {
			if v, ok := instr.(ssa.Value); ok {
				f.meet(v, f.passingValue(v))
			}
		}
		for way := range b.Succs {
			if e := (edge{b, way}); f.passingGoes(e) && !f.taken[e] {
				f.taken[e], f.moved = true, true
			}
		}
	}
}

func (f *flow) passingRuns(b *ssa.BasicBlock) bool {
	return b.Index == 0 || slices.ContainsFunc(edgesInto(b), func(e edge) bool { return f.taken[e] })
}

// passingGoes: the run may leave the block this way.
func (f *flow) passingGoes(e edge) bool {
	if way, ok := f.forced[e.from]; ok {
		return e.way == way
	}
	branch, ok := last(e.from.Instrs).(*ssa.If)
	if !ok {
		return true
	}
	cond := f.constantOf(branch.Cond)
	return cond != nil && (cond.Kind() != constant.Bool || constant.BoolVal(cond) == (e.way == 0))
}

var (
	noConstant = constant.MakeUnknown()
	// nilConstant is a nil of any type, which go/constant has no value for.
	nilConstant = constant.MakeString("\x00nil")
)

// meet: the value has been this too; two different ones are no constant. A nil
// says nothing yet.
func (f *flow) meet(v ssa.Value, c constant.Value) {
	if c = meet(f.passing[v], c); c != f.passing[v] {
		f.passing[v], f.moved = c, true
	}
}

func meet(a, b constant.Value) constant.Value {
	switch {
	case a == nil:
		return b
	case b == nil:
		return a
	case a.Kind() == b.Kind() && constant.Compare(a, token.EQL, b):
		return a
	}
	return noConstant
}

// constantOf is a value in the run: nil when nothing is known of it yet.
func (f *flow) constantOf(v ssa.Value) constant.Value {
	if c, ok := v.(*ssa.Const); ok {
		if c.Value == nil {
			return zeroOf(c.Type())
		}
		return c.Value
	}
	if _, ok := v.(ssa.Instruction); ok {
		return f.passing[v]
	}
	return noConstant
}

func zeroOf(t types.Type) constant.Value {
	basic, ok := t.Underlying().(*types.Basic)
	switch {
	case !ok:
		return zeroOfOther(t)
	case basic.Info()&types.IsBoolean != 0:
		return constant.MakeBool(false)
	case basic.Info()&types.IsInteger != 0:
		return constant.MakeInt64(0)
	case basic.Info()&types.IsString != 0:
		return constant.MakeString("")
	case basic.Kind() == types.UntypedNil:
		return nilConstant
	}
	return noConstant
}

func zeroOfOther(t types.Type) constant.Value {
	switch t.Underlying().(type) {
	case *types.Struct, *types.Array, *types.Tuple:
		return noConstant
	}
	return nilConstant
}

func (f *flow) passingValue(v ssa.Value) constant.Value {
	switch v := v.(type) {
	case *ssa.Call:
		return f.passingCall(v)
	case *ssa.Phi:
		var c constant.Value
		for i, e := range edgesInto(v.Block()) {
			if f.taken[e] {
				c = meet(c, f.constantOf(v.Edges[i]))
			}
		}
		return c
	case *ssa.BinOp:
		return binary(f.constantOf(v.X), v.Op, f.constantOf(v.Y))
	case *ssa.UnOp:
		return f.passingUnary(v)
	case *ssa.Extract:
		return f.passingResult(f.helpers[v.Tuple], v.Index, v.Tuple.Type().(*types.Tuple).Len())
	}
	return noConstant
}

func (f *flow) passingCall(v *ssa.Call) constant.Value {
	if c, ok := f.told[v]; ok {
		return c
	}
	if b, ok := v.Call.Value.(*ssa.Builtin); ok && b.Name() == "len" {
		return lengthOf(f.constantOf(v.Call.Args[0]))
	}
	return f.passingResult(f.helpers[v], 0, 1)
}

func lengthOf(c constant.Value) constant.Value {
	switch c {
	case nil:
		return nil
	case nilConstant:
		return constant.MakeInt64(0)
	}
	return noConstant
}

// passingResult is the result, of so many, of a helper in which the test was told
// of a failure.
func (f *flow) passingResult(helpers []*ssa.Function, i, of int) constant.Value {
	if len(helpers) == 0 {
		return noConstant
	}
	var c constant.Value
	for _, fn := range helpers {
		for _, r := range returnsOf(fn) {
			if len(r.Results) != of {
				return noConstant
			}
			c = meet(c, f.constantOf(r.Results[i]))
		}
	}
	return c
}

func (f *flow) passingUnary(v *ssa.UnOp) constant.Value {
	switch v.Op {
	case token.MUL:
		return f.passingVariable(f.cellOf(v.X), v.Type())
	case token.NOT:
		if c := f.constantOf(v.X); c == nil || c.Kind() != constant.Bool {
			return c
		}
		return constant.MakeBool(!constant.BoolVal(f.constantOf(v.X)))
	}
	return noConstant
}

// binary works on what flags and counts are tested with.
func binary(x constant.Value, op token.Token, y constant.Value) constant.Value {
	switch {
	case x == nil || y == nil:
		return nil
	case x.Kind() != y.Kind() || x.Kind() == constant.Unknown:
		return noConstant
	case op == token.EQL || op == token.NEQ:
		return constant.MakeBool(constant.Compare(x, op, y))
	case x.Kind() == constant.Int:
		return onCounts(x, op, y)
	}
	return noConstant
}

func onCounts(x constant.Value, op token.Token, y constant.Value) constant.Value {
	switch op {
	case token.LSS, token.LEQ, token.GTR, token.GEQ:
		return constant.MakeBool(constant.Compare(x, op, y))
	case token.ADD, token.SUB:
		return constant.BinaryOp(x, op, y)
	}
	return noConstant
}

// passingVariable is what a whole local variable holds in the run: every value
// the run stores in it.
func (f *flow) passingVariable(c cell, t types.Type) constant.Value {
	variable, ok := c.root.(*ssa.Alloc)
	if !ok || c.path != "" || f.open[variable] {
		return noConstant
	}
	value := f.declaredAs(variable, t)
	for _, w := range f.writes[variable] {
		if w.cell != c || len(w.from) != 1 {
			return noConstant
		}
		if f.passingRuns(w.by.Block()) {
			value = meet(value, f.constantOf(w.from[0]))
		}
	}
	return value
}

// declaredAs is the zero value of a variable that is declared without one.
func (f *flow) declaredAs(variable *ssa.Alloc, t types.Type) constant.Value {
	if slices.ContainsFunc(f.writes[variable], func(w change) bool { return w.by.Block() == variable.Block() }) {
		return nil
	}
	return zeroOf(t)
}

// ---- what differs between the two

func (f *flow) enterHelpers() {
	for _, l := range f.links {
		for i, p := range parameters(l.made, l.fn) {
			f.differ(p, f.differsAt(arguments(l.made)[i], l.made))
		}
	}
}

func (f *flow) spread(fn *ssa.Function) {
	for instr := range instructions(fn) {
		if v, ok := instr.(ssa.Value); ok {
			f.differ(v, f.valueDiffers(v, instr))
		}
	}
}

func (f *flow) decideFates(fn *ssa.Function) {
	for _, b := range fn.Blocks {
		if fate := f.fateOf(b); fate != f.fates[b] {
			f.fates[b], f.moved = fate, true
		}
	}
}

func (f *flow) differ(v ssa.Value, differs bool) {
	if differs && !f.differs[v] {
		f.differs[v], f.moved = true, true
	}
}

// fateOf is what the branches that decide on a block make of it.
func (f *flow) fateOf(b *ssa.BasicBlock) fate {
	fate := max(f.fates[b], f.entryFate(b.Parent()))
	for _, e := range f.shapes[b.Parent()].controls[b] {
		fate = max(fate, f.edgeFate(e))
	}
	for end := range f.ended {
		if end.Parent() == b.Parent() && f.shapes[b.Parent()].reaches[end.Index][b.Index] {
			fate = max(fate, missed)
		}
	}
	return fate
}

// entryFate: a function literal runs only where it was created and, when it is
// only ever called or handed on in a call, where that is.
func (f *flow) entryFate(fn *ssa.Function) fate {
	at := f.made[fn]
	if at == nil {
		return both
	}
	fate := f.fateAt(at)
	if literal, ok := at.(*ssa.MakeClosure); ok && len(*literal.Referrers()) > 0 {
		least := because
		for _, user := range *literal.Referrers() {
			least = min(least, f.fateAt(user))
		}
		fate = max(fate, least)
	}
	return fate
}

func (f *flow) fateAt(instr ssa.Instruction) fate {
	b := instr.Block()
	if end, ok := f.ended[b]; ok && slices.Index(b.Instrs, instr) > end {
		return max(f.fates[b], missed)
	}
	return f.fates[b]
}

// edgeFate is which run goes that way. A run that left a loop by one way out
// does not leave it by another.
func (f *flow) edgeFate(e edge) fate {
	fate := max(f.fates[e.from], f.split(e))
	for _, l := range f.shapes[e.from.Parent()].loops {
		for _, other := range l.ways {
			if l.leaves(e) && other != e {
				fate = max(fate, otherwise(f.wayOut(other, l, nil)))
			}
		}
	}
	return fate
}

// wayOut is what the branches of a loop make of a way out of it.
func (f *flow) wayOut(e edge, l loop, seen []*ssa.BasicBlock) fate {
	fate := f.split(e)
	if slices.Contains(seen, e.from) {
		return fate
	}
	for _, c := range f.shapes[e.from.Parent()].controls[e.from] {
		if l.blocks[c.from] {
			fate = max(fate, f.wayOut(c, l, append(seen, e.from)))
		}
	}
	return fate
}

// otherwise is the fate of a way that is taken when the other is not.
func otherwise(other fate) fate {
	switch other {
	case missed:
		return because
	case because:
		return missed
	}
	return other
}

// split is what the branch at the end of a block makes of a way out of it.
func (f *flow) split(e edge) fate {
	way, forced := f.forced[e.from]
	if !forced {
		branch, ok := last(e.from.Instrs).(*ssa.If)
		if !ok || !f.differsAt(branch.Cond, branch) {
			return both
		}
		cond := f.constantOf(branch.Cond)
		if cond == nil || cond.Kind() != constant.Bool {
			return unknown
		}
		if way = 0; !constant.BoolVal(cond) {
			way = 1
		}
	}
	if e.way == way {
		return missed
	}
	return because
}

// differsAt: the value differs where it is used. One that a loop computes also
// does after the loop, when the two runs leave the loop at different times.
func (f *flow) differsAt(v ssa.Value, at ssa.Instruction) bool {
	if f.differs[v] {
		return true
	}
	def, ok := v.(ssa.Instruction)
	return ok && def.Parent() == at.Parent() && f.leftApart(def.Block(), at.Block())
}

func (f *flow) leftApart(def, use *ssa.BasicBlock) bool {
	return slices.ContainsFunc(f.shapes[def.Parent()].loops, func(l loop) bool {
		return l.blocks[def] && !l.blocks[use] &&
			slices.ContainsFunc(l.ways, func(e edge) bool { return f.wayOut(e, l, nil) != both })
	})
}

func (f *flow) valueDiffers(v ssa.Value, at ssa.Instruction) bool {
	switch v := v.(type) {
	case *ssa.Alloc, *ssa.MakeClosure:
		return false
	case *ssa.Phi:
		return f.arrivesApart(v)
	case *ssa.Call:
		return f.callDiffers(v, -1)
	case *ssa.Extract:
		if made, ok := v.Tuple.(*ssa.Call); ok {
			return f.callDiffers(made, v.Index)
		}
	case *ssa.Field:
		if c, load := f.contentOf(v); load != nil {
			return f.cellDiffers(c, load)
		}
	}
	return f.workDiffers(at)
}

// callDiffers: the result of the call does, any of them for -1.
func (f *flow) callDiffers(made *ssa.Call, i int) bool {
	if _, told := f.told[made]; told {
		return true
	}
	return f.helperDiffers(made, i) || !ofTesting(made) && f.workDiffers(made)
}

// workDiffers: a value the instruction works on differs, or what it reads.
func (f *flow) workDiffers(at ssa.Instruction) bool {
	reads, _ := f.touches(at)
	return slices.ContainsFunc(operands(at), func(v ssa.Value) bool { return f.differsAt(v, at) }) ||
		slices.ContainsFunc(reads, func(c cell) bool { return f.cellDiffers(c, at) })
}

// helperDiffers: the result of a helper in which the test was told of a failure
// does.
func (f *flow) helperDiffers(v ssa.Value, i int) bool {
	return slices.ContainsFunc(f.helpers[v], func(fn *ssa.Function) bool {
		var ways []arrival
		for _, r := range returnsOf(fn) {
			results := r.Results
			if i >= 0 {
				results = results[i : i+1]
			}
			if slices.ContainsFunc(results, func(v ssa.Value) bool { return f.differsAt(v, r) }) {
				return true
			}
			ways = append(ways, arrival{f.fates[r.Block()], results})
		}
		return apart(ways, f.entryFate(fn))
	})
}

// arrival is a way to a place that several lead to, and what comes along it.
type arrival struct {
	fate   fate
	values []ssa.Value
}

// apart: the two runs come by different ways and bring different values.
func apart(ways []arrival, home fate) bool {
	var first []ssa.Value
	seen := false
	for _, w := range ways {
		if w.fate == home {
			continue
		}
		if seen && !slices.EqualFunc(first, w.values, sameValue) {
			return true
		}
		first, seen = w.values, true
	}
	return false
}

func sameValue(a, b ssa.Value) bool {
	x, ok := a.(*ssa.Const)
	y, ok2 := b.(*ssa.Const)
	return a == b || ok && ok2 && x.String() == y.String()
}

func (f *flow) arrivesApart(v *ssa.Phi) bool {
	var ways []arrival
	for i, e := range edgesInto(v.Block()) {
		if f.differsAt(v.Edges[i], last(e.from.Instrs)) {
			return true
		}
		ways = append(ways, arrival{f.edgeFate(e), []ssa.Value{v.Edges[i]}})
	}
	return apart(ways, f.fates[v.Block()])
}

// contentOf is the cell that a struct, or a field of it, was read from, and the
// reading instruction.
func (f *flow) contentOf(v ssa.Value) (cell, ssa.Instruction) {
	switch v := v.(type) {
	case *ssa.UnOp:
		if v.Op == token.MUL {
			return f.cellOf(v.X), v
		}
	case *ssa.Field:
		c, load := f.contentOf(v.X)
		return cell{c.root, c.path + fieldStep(v.Field)}, load
	}
	return cell{}, nil
}

// cellDiffers: what the cell holds does, for an instruction that reads it.
func (f *flow) cellDiffers(c cell, at ssa.Instruction) bool { return f.cellDiffersIn(c, at, nil) }

func (f *flow) cellDiffersIn(c cell, at ssa.Instruction, copied []ssa.Instruction) bool {
	return slices.ContainsFunc(f.writes[c.root], func(w change) bool {
		if !prefix(w.cell.path, c.path) && !prefix(c.path, w.cell.path) || !f.arrives(w, c, at) {
			return false
		}
		if fate := f.fateAt(w.by); fate != both && fate != f.fateAt(at) {
			return true
		}
		return f.writesDifferent(w, c, copied)
	})
}

// writesDifferent: the two runs write different values. Of a struct that is
// copied only the part that the cell is matters.
func (f *flow) writesDifferent(w change, c cell, copied []ssa.Instruction) bool {
	if _, ok := w.by.(*ssa.Store); ok && len(c.path) > len(w.cell.path) && !slices.Contains(copied, w.by) {
		if from, load := f.contentOf(w.from[0]); load != nil {
			return f.cellDiffersIn(cell{from.root, from.path + c.path[len(w.cell.path):]}, load, append(copied, w.by))
		}
	}
	return slices.ContainsFunc(w.from, func(v ssa.Value) bool { return f.differsAt(v, w.by) })
}

func prefix(a, b string) bool { return strings.HasPrefix(b, a) }

// arrives: nothing overwrites the cell between the write and the reading place.
func (f *flow) arrives(w change, c cell, at ssa.Instruction) bool {
	if w.by.Parent() == at.Parent() {
		return f.passes(w.by, c, at)
	}
	fn := w.by.Parent()
	for f.made[fn] != nil && f.made[fn].Parent() != at.Parent() {
		fn = f.made[fn].Parent()
	}
	literal, ok := f.made[fn].(*ssa.MakeClosure)
	if !ok {
		return true
	}
	// Written by a literal that this function made: where it is called.
	return slices.ContainsFunc(*literal.Referrers(), func(user ssa.Instruction) bool {
		_, called := user.(ssa.CallInstruction)
		return !called || f.passes(user, c, at)
	})
}

// passes: a way leads from one instruction to the other with no store to the
// cell on it.
func (f *flow) passes(from ssa.Instruction, c cell, to ssa.Instruction) bool {
	seen := map[*ssa.BasicBlock]bool{}
	next := [][]ssa.Instruction{from.Block().Instrs[slices.Index(from.Block().Instrs, from)+1:]}
	for len(next) > 0 {
		way := next[0]
		next = next[1:]
		at := slices.IndexFunc(way, func(i ssa.Instruction) bool { return i == to || f.overwrites(i, c) })
		if at >= 0 {
			if way[at] == to {
				return true
			}
			continue
		}
		for _, b := range last(way).Block().Succs {
			if !seen[b] {
				seen[b] = true
				next = append(next, b.Instrs)
			}
		}
	}
	return false
}

func (f *flow) overwrites(instr ssa.Instruction, c cell) bool {
	store, ok := instr.(*ssa.Store)
	return ok && c.path == "" && f.cellOf(store.Addr) == c
}

// ---- variables

// cellOf follows an address, or a value that shares what it holds, to the
// variable it is of.
func (f *flow) cellOf(v ssa.Value) cell {
	path := ""
	for range 1000 { // a recursive helper is given its own parameter
		to, step := f.inside(v)
		if to == nil || to == v {
			break
		}
		v, path = to, step+path
	}
	return cell{v, path}
}

func (f *flow) inside(v ssa.Value) (of ssa.Value, step string) {
	switch v := v.(type) {
	case *ssa.FieldAddr:
		return v.X, fieldStep(v.Field)
	case *ssa.IndexAddr:
		return v.X, "[]"
	case *ssa.UnOp:
		if v.Op == token.MUL {
			return v.X, "*"
		}
	}
	return f.same(v), ""
}

func fieldStep(field int) string { return fmt.Sprintf(".%d,", field) }

// same is another value for the same address, if there is one.
func (f *flow) same(v ssa.Value) ssa.Value {
	switch v := v.(type) {
	case *ssa.Slice:
		return v.X
	case *ssa.ChangeType:
		return v.X
	case *ssa.MakeInterface:
		return v.X
	case *ssa.Extract:
		return v.Tuple // a context and what cancels it
	case *ssa.Parameter:
		return f.args[v]
	case *ssa.FreeVar:
		return f.captured(v)
	}
	return nil
}

func (f *flow) captured(v *ssa.FreeVar) ssa.Value {
	literal, ok := f.made[v.Parent()].(*ssa.MakeClosure)
	if !ok {
		return nil
	}
	return literal.Bindings[slices.Index(v.Parent().FreeVars, v)]
}

func (f *flow) addWrites(instr ssa.Instruction) {
	_, writes := f.touches(instr)
	for _, c := range writes {
		f.writes[c.root] = append(f.writes[c.root], change{c, instr, written(instr)})
	}
	for _, v := range operands(instr) {
		if addressed(v) && !keepsAddress(instr, v) {
			f.open[f.cellOf(v).root] = true
		}
	}
}

// written are the values that what the instruction writes comes from.
func written(instr ssa.Instruction) []ssa.Value {
	switch instr := instr.(type) {
	case *ssa.Store:
		return []ssa.Value{instr.Val}
	case ssa.CallInstruction:
		return instr.Common().Args
	}
	return operands(instr)
}

// addressed: the value is the address of something with a name (&x, x.field),
// not a pointer that came from elsewhere.
func addressed(v ssa.Value) bool {
	switch v := v.(type) {
	case *ssa.MakeInterface:
		return addressed(v.X)
	case *ssa.Alloc, *ssa.FreeVar, *ssa.Global, *ssa.FieldAddr, *ssa.IndexAddr:
		return true
	}
	return false
}

// keepsAddress: the instruction reads or writes there, or hands the address to
// one of this function's own literals.
func keepsAddress(instr ssa.Instruction, v ssa.Value) bool {
	switch instr := instr.(type) {
	case *ssa.Store:
		return instr.Val != v
	case *ssa.UnOp, *ssa.MakeClosure, *ssa.FieldAddr, *ssa.IndexAddr, *ssa.DebugRef:
		return true
	}
	return false
}
