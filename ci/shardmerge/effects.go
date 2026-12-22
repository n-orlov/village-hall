package main

import (
	"go/token"
	"go/types"
	"slices"

	"golang.org/x/tools/go/ssa"
)

// effects are the variables of others that a function reads and writes.
type effects struct{ reads, writes []cell }

// effectsOf reads the function's code. One that calls itself adds nothing by it.
func (f *flow) effectsOf(fn *ssa.Function) *effects {
	if e := f.does[fn]; e != nil {
		return e
	}
	e := &effects{}
	f.does[fn] = e
	for instr := range instructions(fn) {
		reads, writes := f.touches(instr)
		e.reads = addOutside(e.reads, reads, fn)
		e.writes = addOutside(e.writes, writes, fn)
	}
	return e
}

func addOutside(to, cells []cell, fn *ssa.Function) []cell {
	for _, c := range cells {
		local := false
		if root, ok := c.root.(ssa.Instruction); ok {
			local = root.Parent() == fn
		}
		if !local && !slices.Contains(to, c) {
			to = append(to, c)
		}
	}
	return to
}

// touches are the cells that an instruction reads and writes.
func (f *flow) touches(instr ssa.Instruction) (reads, writes []cell) {
	if made, ok := instr.(ssa.CallInstruction); ok {
		return f.touchesByCall(made)
	}
	if v := readBy(instr); v != nil {
		return []cell{f.cellOf(v)}, nil
	}
	if v := writtenBy(instr); v != nil {
		return nil, []cell{f.cellOf(v)}
	}
	return nil, nil
}

func readBy(instr ssa.Instruction) ssa.Value {
	switch instr := instr.(type) {
	case *ssa.UnOp:
		if instr.Op == token.MUL || instr.Op == token.ARROW {
			return instr.X
		}
	case *ssa.Lookup:
		return instr.X
	case *ssa.Range:
		return instr.X
	}
	return nil
}

func writtenBy(instr ssa.Instruction) ssa.Value {
	switch instr := instr.(type) {
	case *ssa.Store:
		return instr.Addr
	case *ssa.MapUpdate:
		return instr.Map
	case *ssa.Send:
		return instr.Chan
	}
	return nil
}

func (f *flow) touchesByCall(made ssa.CallInstruction) (reads, writes []cell) {
	if ofTesting(made) {
		return nil, nil
	}
	if b, ok := made.Common().Value.(*ssa.Builtin); ok {
		return f.touchesByBuiltin(b.Name(), made.Common().Args)
	}
	fn := f.calleeOf(made.Common())
	if fn == nil || len(fn.Blocks) == 0 {
		return f.touchesUnseen(made.Common())
	}
	e := f.effectsOf(fn)
	return f.asCalled(e.reads, made, fn), f.asCalled(e.writes, made, fn)
}

func (f *flow) touchesByBuiltin(name string, args []ssa.Value) (reads, writes []cell) {
	switch name {
	case "copy", "delete", "clear":
		return nil, []cell{f.cellOf(args[0])}
	case "len":
		if _, ok := args[0].Type().Underlying().(*types.Map); ok {
			return []cell{f.cellOf(args[0])}, nil
		}
	}
	return nil, nil
}

// touchesUnseen: code that is not here reads all it is given a way to, and
// writes to what it is given the address of or is a method of. A function value
// writes to what it was made with.
func (f *flow) touchesUnseen(called *ssa.CallCommon) (reads, writes []cell) {
	args := called.Args
	method := called.Signature().Recv() != nil
	if called.IsInvoke() {
		args, method = append([]ssa.Value{called.Value}, args...), true
	} else if called.StaticCallee() == nil {
		writes = append(writes, f.cellOf(called.Value))
	}
	for i, arg := range args {
		if refers(arg.Type()) {
			reads = append(reads, f.cellOf(arg))
			if method && i == 0 || addressed(arg) {
				writes = append(writes, f.cellOf(arg))
			}
		}
	}
	return reads, writes
}

func refers(t types.Type) bool {
	switch t.Underlying().(type) {
	case *types.Pointer, *types.Interface, *types.Map, *types.Slice, *types.Chan:
		return true
	}
	return false
}

// asCalled are the cells as the caller knows them: a parameter's is that of what
// was given for it.
func (f *flow) asCalled(cells []cell, made ssa.CallInstruction, fn *ssa.Function) []cell {
	out := make([]cell, len(cells))
	for i, c := range cells {
		out[i] = c
		if p, ok := c.root.(*ssa.Parameter); ok && p.Parent() == fn {
			arg := f.cellOf(arguments(made)[slices.Index(fn.Params, p)])
			out[i] = cell{arg.root, arg.path + c.path}
		}
	}
	return out
}

// calleeOf is the function a call goes to when the code says so: by its name, or
// by a variable that only ever held one literal.
func (f *flow) calleeOf(called *ssa.CallCommon) *ssa.Function {
	if fn := called.StaticCallee(); fn != nil || called.IsInvoke() {
		return fn
	}
	c, load := f.contentOf(called.Value)
	if variable, ok := c.root.(*ssa.Alloc); ok && load != nil && c.path == "" {
		if held := heldBy(variable); len(held) == 1 {
			return literalOf(held[0])
		}
	}
	return nil
}

func heldBy(variable *ssa.Alloc) []ssa.Value {
	var held []ssa.Value
	for _, user := range *variable.Referrers() {
		if store, ok := user.(*ssa.Store); ok && store.Addr == variable {
			held = append(held, store.Val)
		}
	}
	return held
}

func literalOf(v ssa.Value) *ssa.Function {
	if closure, ok := v.(*ssa.MakeClosure); ok {
		v = closure.Fn
	}
	fn, _ := v.(*ssa.Function)
	return fn
}
