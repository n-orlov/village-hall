package main

import (
	"slices"

	"golang.org/x/tools/go/ssa"
)

// shape is the order of a function's blocks.
type shape struct {
	// The branches that decide whether a block runs; not one that decides whether
	// it runs again.
	controls map[*ssa.BasicBlock][]edge
	reaches  [][]bool
	loops    []loop
}

// loop is the blocks a loop goes round, and the ways out of it.
type loop struct {
	head   *ssa.BasicBlock
	blocks map[*ssa.BasicBlock]bool
	ways   []edge
}

func (l loop) leaves(e edge) bool { return l.blocks[e.from] && !l.blocks[e.from.Succs[e.way]] }

func shapeOf(fn *ssa.Function) *shape {
	s := &shape{controls: map[*ssa.BasicBlock][]edge{}, reaches: reachable(fn.Blocks), loops: loopsOf(fn.Blocks)}
	after := inevitable(fn.Blocks)
	for _, from := range fn.Blocks {
		if len(from.Succs) < 2 {
			continue
		}
		for way, to := range from.Succs {
			for _, b := range fn.Blocks {
				if after[to.Index][b.Index] && !after[from.Index][b.Index] && !b.Dominates(from) {
					s.controls[b] = append(s.controls[b], edge{from, way})
				}
			}
		}
	}
	return s
}

func loopsOf(blocks []*ssa.BasicBlock) []loop {
	var loops []loop
	for _, head := range blocks {
		l := loop{head: head, blocks: map[*ssa.BasicBlock]bool{head: true}}
		for _, from := range head.Preds {
			if head.Dominates(from) {
				l.add(from)
			}
		}
		if len(l.blocks) > 1 || slices.Contains(head.Succs, head) {
			l.findWays()
			loops = append(loops, l)
		}
	}
	return loops
}

// add takes in a block and those that lead to it from the head.
func (l *loop) add(b *ssa.BasicBlock) {
	if l.blocks[b] {
		return
	}
	l.blocks[b] = true
	for _, from := range b.Preds {
		l.add(from)
	}
}

func (l *loop) findWays() {
	for b := range l.blocks {
		for way := range b.Succs {
			if e := (edge{b, way}); l.leaves(e) {
				l.ways = append(l.ways, e)
			}
		}
	}
}

func table(n int, value bool) [][]bool {
	t := make([][]bool, n)
	for i := range t {
		t[i] = slices.Repeat([]bool{value}, n)
	}
	return t
}

// reachable[a][b]: a way of at least one step leads from a to b.
func reachable(blocks []*ssa.BasicBlock) [][]bool {
	t := table(len(blocks), false)
	for from := range blocks {
		next := slices.Clone(blocks[from].Succs)
		for len(next) > 0 {
			b := next[0]
			next = next[1:]
			if !t[from][b.Index] {
				t[from][b.Index] = true
				next = append(next, b.Succs...)
			}
		}
	}
	return t
}

// inevitable[a][b]: every way from a to the end of the function goes through b,
// a itself included.
func inevitable(blocks []*ssa.BasicBlock) [][]bool {
	t := table(len(blocks), true)
	for moved := true; moved; {
		moved = false
		for _, a := range slices.Backward(blocks) {
			for b, was := range t[a.Index] {
				is := b == a.Index || len(a.Succs) > 0 &&
					!slices.ContainsFunc(a.Succs, func(to *ssa.BasicBlock) bool { return !t[to.Index][b] })
				if is != was {
					t[a.Index][b], moved = is, true
				}
			}
		}
	}
	return t
}

func last[T any](s []T) T {
	var none T
	if len(s) == 0 {
		return none
	}
	return s[len(s)-1]
}

func instructions(fn *ssa.Function) func(func(ssa.Instruction) bool) {
	return func(yield func(ssa.Instruction) bool) {
		for _, b := range fn.Blocks {
			for _, instr := range b.Instrs {
				if !yield(instr) {
					return
				}
			}
		}
	}
}

func operands(instr ssa.Instruction) []ssa.Value {
	var out []ssa.Value
	for _, v := range instr.Operands(nil) {
		if *v != nil {
			out = append(out, *v)
		}
	}
	return out
}

// edgesInto are the ways into a block, in the order of its Preds and its phis'
// edges.
func edgesInto(b *ssa.BasicBlock) []edge {
	var out []edge
	seen := map[*ssa.BasicBlock]int{}
	for _, from := range b.Preds {
		// A branch may lead to one block both ways.
		way := seen[from]
		for from.Succs[way] != b {
			way++
		}
		seen[from] = way + 1
		out = append(out, edge{from, way})
	}
	return out
}

func returnsOf(fn *ssa.Function) []*ssa.Return {
	var out []*ssa.Return
	for _, b := range fn.Blocks {
		if r, ok := last(b.Instrs).(*ssa.Return); ok {
			out = append(out, r)
		}
	}
	return out
}

// ofTesting: the call is one of package testing's. What it returns and does is
// what the stacks say, whatever it is given.
func ofTesting(made ssa.CallInstruction) bool {
	common := made.Common()
	if common.IsInvoke() {
		return common.Method.Pkg() != nil && common.Method.Pkg().Path() == "testing"
	}
	fn := common.StaticCallee()
	return fn != nil && fn.Object() != nil && fn.Object().Pkg() != nil && fn.Object().Pkg().Path() == "testing"
}
