package alone

import (
	"go/constant"
	"go/token"
	"go/types"
	"math"
	"testing"
)

// What the walk makes of whole numbers and strings is what Go makes of them, and
// nothing where Go gives an error or the number would not fit on every machine.
func TestComputedIsWhatGoComputes(t *testing.T) {
	number := constant.MakeInt64
	text := constant.MakeString
	for name, c := range map[string]struct {
		x    constant.Value
		op   token.Token
		y    constant.Value
		of   types.BasicKind
		want constant.Value
	}{
		"a sum":                {number(2), token.ADD, number(3), types.Int, number(2 + 3)},
		"a mask":               {number(6), token.AND_NOT, number(2), types.Int, number(6 &^ 2)},
		"a shift":              {number(3), token.SHL, number(4), types.Int, number(3 << 4)},
		"a shift too far":      {number(3), token.SHL, number(64), types.Int, nil},
		"a shift back":         {number(-9), token.SHR, number(1), types.Int, number(-9 >> 1)},
		"a quotient":           {number(-7), token.QUO, number(2), types.Int, number(-7 / 2)},
		"a remainder":          {number(-7), token.REM, number(2), types.Int, number(-7 % 2)},
		"by nothing":           {number(7), token.QUO, number(0), types.Int, nil},
		"the rest by nothing":  {number(7), token.REM, number(0), types.Int, nil},
		"too great an int":     {number(math.MaxInt32), token.ADD, number(1), types.Int, nil},
		"the greatest int8":    {number(126), token.ADD, number(1), types.Int8, number(127)},
		"past int8":            {number(127), token.ADD, number(1), types.Int8, nil},
		"the least int16":      {number(-32767), token.SUB, number(1), types.Int16, number(-32768)},
		"past int16":           {number(-32768), token.SUB, number(1), types.Int16, nil},
		"the greatest uint8":   {number(254), token.ADD, number(1), types.Uint8, number(255)},
		"below an unsigned 0":  {number(0), token.SUB, number(1), types.Uint16, nil},
		"texts":                {text("a"), token.ADD, text("b"), types.String, text("ab")},
		"nil":                  {nothing, token.ADD, text("b"), types.String, nil},
		"fractions":            {constant.MakeFloat64(1.5), token.ADD, constant.MakeFloat64(1), types.Float64, nil},
		"another kind than it": {text("a"), token.ADD, number(1), types.Int, nil},
	} {
		got := computed(c.x, c.op, c.y, types.Typ[c.of])
		if (got == nil) != (c.want == nil) || got != nil && !constant.Compare(got, token.EQL, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}

// Of more ways than are kept apart one is left, with what any of them holds.
func TestTooManyWaysAreJoined(t *testing.T) {
	w := &walker{}
	var ways []result
	for i := range maxWays + 1 {
		at := &state{vals: map[string]contents{"n": only(constant.MakeInt64(int64(i % 2))), "own": only(constant.MakeInt64(int64(i)))}, loose: map[string]bool{}}
		ways = append(ways, result{at, []contents{only(constant.MakeBool(i > 0))}})
	}
	if got := w.tidyResults(append(ways[:2:2], ways[0])); len(got) != 2 {
		t.Errorf("%d ways are left of 2 and one again", len(got))
	}
	got := w.tidyResults(ways)
	if len(got) != 1 {
		t.Fatalf("%d ways are left, want 1", len(got))
	}
	for name, c := range map[string]struct {
		held contents
		want int
	}{
		"a variable of two values":   {got[0].at.vals["n"], 2},
		"what is returned":           {got[0].values[0], 2},
		"a variable of a value each": {got[0].at.vals["own"], 0}, // more than are told apart
	} {
		if len(c.held.set) != c.want {
			t.Errorf("%s: %v, want %d values", name, c.held.set, c.want)
		}
	}
}
