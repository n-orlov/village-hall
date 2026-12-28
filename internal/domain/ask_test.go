package domain

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestAskRefs(t *testing.T) {
	if FormatAskRef(7) != "A7" {
		t.Error("FormatAskRef")
	}
	for in, want := range map[string]int64{"A1": 1, "a12": 12} {
		if n, ok := ParseAskRef(in); !ok || n != want {
			t.Errorf("ParseAskRef(%q) = %d, %v", in, n, ok)
		}
	}
	for _, in := range []string{"", "A", "A0", "A-1", "A+1", "L1", "1", "Ax", "A1a"} {
		if _, ok := ParseAskRef(in); ok {
			t.Errorf("ParseAskRef(%q) accepted", in)
		}
	}
}

func TestAskValidators(t *testing.T) {
	long := strings.Repeat("x", 201)
	for name, c := range map[string]struct {
		err  error
		fail bool
	}{
		"question ok":        {ValidateQuestion(strings.Repeat("x", 200)), false},
		"question empty":     {ValidateQuestion(" "), true},
		"question long":      {ValidateQuestion(long), true},
		"question two line":  {ValidateQuestion("a\nb"), true},
		"question cr":        {ValidateQuestion("a\rb"), true},
		"mode stop":          {ValidateAskMode("stop"), false},
		"mode poll":          {ValidateAskMode("poll"), false},
		"mode other":         {ValidateAskMode("Stop"), true},
		"lease action none":  {ValidateLeaseAction("none"), false},
		"lease action keep":  {ValidateLeaseAction("keep"), false},
		"lease action stop":  {ValidateLeaseAction("stop"), false},
		"lease action other": {ValidateLeaseAction("Stop"), true},
		"lease action empty": {ValidateLeaseAction(""), true},
		"channel ui":         {ValidateChannel("ui"), false},
		"channel api":        {ValidateChannel("api"), false},
		"channel relay":      {ValidateChannel("relay"), false},
		"channel other":      {ValidateChannel("sms"), true},
	} {
		if (c.err != nil) != c.fail {
			t.Errorf("%s: err = %v", name, c.err)
		}
	}
}

func TestNormalizeChoices(t *testing.T) {
	many := func(n int) []Choice {
		out := make([]Choice, n)
		for i := range out {
			out[i] = Choice{Label: strings.Repeat("o", i+1)}
		}
		return out
	}
	one := func(label, description string) []Choice { return []Choice{{Label: label, Description: description}} }
	two := []Choice{{Label: "a", Recommended: true}, {Label: "b", Recommended: true}}
	for name, c := range map[string]struct {
		in    []Choice
		multi bool
		fails string
	}{
		"none":                    {nil, false, ""},
		"ten":                     {many(10), false, ""},
		"eleven":                  {many(11), false, "at most 10"},
		"label 80":                {one(strings.Repeat("é", 80), ""), false, ""},
		"label 80 padded":         {one("  "+strings.Repeat("x", 80)+"\n", ""), false, ""},
		"label 81":                {one(strings.Repeat("x", 81), ""), false, "1 to 80"},
		"label empty":             {one("", ""), false, "1 to 80"},
		"label blank":             {one(" \t ", ""), false, "1 to 80"},
		"label two lines":         {one("a\nb", ""), false, "one line"},
		"label cr":                {one("a\rb", ""), false, "one line"},
		"description 2000":        {one("a", strings.Repeat("é", 2000)), false, ""},
		"description 2001":        {one("a", strings.Repeat("x", 2001)), false, "at most 2000"},
		"same label":              {[]Choice{{Label: "a"}, {Label: "a"}}, false, "two options"},
		"same label once trimmed": {[]Choice{{Label: "a"}, {Label: " a "}}, true, "two options"},
		"case differs":            {[]Choice{{Label: "a"}, {Label: "A"}}, false, ""},
		"one recommended":         {two[:1], false, ""},
		"two recommended":         {two, false, "recommended"},
		"two recommended, multi":  {two, true, ""},
		"multi without options":   {[]Choice{}, true, "multi"},
	} {
		got, err := NormalizeChoices(c.in, c.multi)
		switch {
		case c.fails == "" && (err != nil || got == nil || len(got) != len(c.in)):
			t.Errorf("%s: %v, %v", name, got, err)
		case c.fails != "" && (err == nil || !strings.Contains(err.Error(), c.fails) || got != nil):
			t.Errorf("%s: %v, %v, want an error naming %q", name, got, err, c.fails)
		}
	}
	in := []Choice{{Label: "  pg \t", Description: "  kept as sent \n", Recommended: true}}
	got, err := NormalizeChoices(in, false)
	if want := []Choice{{Label: "pg", Description: "  kept as sent \n", Recommended: true}}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("trimmed = %+v, %v", got, err)
	}
	if in[0].Label != "  pg \t" {
		t.Errorf("the caller's choices changed: %q", in[0].Label)
	}
}

func TestAnswerNote(t *testing.T) {
	long := strings.Repeat("é", MaxAnswer)
	pick := []string{"a"}
	for name, c := range map[string]struct {
		answer string
		picks  []string
		note   string
		want   string
		fails  string
	}{
		"plain":                  {" yes \n", nil, "", "yes", ""},
		"plain at the limit":     {" " + long + " ", nil, "", long, ""},
		"plain too long":         {long + "x", nil, "", "", "at most 20000"},
		"plain blank":            {"  ", nil, "", "", "a pick or a note"},
		"note":                   {"", nil, " why ", "why", ""},
		"note at the limit":      {"", pick, "\n" + long + "\n", long, ""},
		"note too long":          {"", pick, long + "x", "", "at most 20000"},
		"picks only":             {"", pick, "", "", ""},
		"picks and a blank note": {"", pick, " \t\n", "", ""},
		"nothing":                {"", nil, "", "", "a pick or a note"},
		"empty picks, no note":   {"", []string{}, "  ", "", "a pick or a note"},
		"answer with picks":      {"yes", pick, "", "", "either"},
		"answer with a note":     {"yes", nil, "why", "", "either"},
	} {
		got, err := AnswerNote(c.answer, c.picks, c.note)
		switch {
		case c.fails == "" && (err != nil || got != c.want):
			t.Errorf("%s: %q, %v", name, got, err)
		case c.fails != "" && (err == nil || !strings.Contains(err.Error(), c.fails)):
			t.Errorf("%s: err = %v, want one naming %q", name, err, c.fails)
		}
	}
}

func TestPickedLabels(t *testing.T) {
	choices := LabelChoices([]string{"pg", "sqlite", " padded "})
	for name, c := range map[string]struct {
		multi bool
		picks []string
		want  []string
		fails string
	}{
		"none":                 {false, nil, []string{}, ""},
		"one":                  {false, []string{"sqlite"}, []string{"sqlite"}, ""},
		"one repeated":         {false, []string{"pg", "pg"}, []string{"pg"}, ""},
		"option order":         {true, []string{" padded ", "pg", " padded "}, []string{"pg", " padded "}, ""},
		"exact padded":         {false, []string{" padded "}, []string{" padded "}, ""},
		"unpadded":             {false, []string{"padded"}, nil, "not an option"},
		"padded pick":          {false, []string{" pg"}, nil, "not an option"},
		"other case":           {false, []string{"PG"}, nil, "not an option"},
		"empty":                {true, []string{""}, nil, "not an option"},
		"one unknown of two":   {true, []string{"pg", "mysql"}, nil, `"mysql" is not an option`},
		"two on single choice": {false, []string{"sqlite", "pg"}, nil, "takes one pick"},
	} {
		got, err := PickedLabels(choices, c.multi, c.picks)
		switch {
		case c.fails == "" && (err != nil || !reflect.DeepEqual(got, c.want)):
			t.Errorf("%s: %q, %v", name, got, err)
		case c.fails != "" && (err == nil || !strings.Contains(err.Error(), c.fails)):
			t.Errorf("%s: err = %v, want one naming %q", name, err, c.fails)
		}
	}
	if _, err := PickedLabels(choices, false, []string{strings.Repeat("x", 100000)}); err == nil || len(err.Error()) > 200 {
		t.Errorf("a long unknown pick is echoed cut: %d bytes", len(fmt.Sprint(err)))
	}
}

func TestAnswerText(t *testing.T) {
	long := strings.Repeat("x", MaxAnswer)
	for name, c := range map[string]struct {
		picks []string
		note  string
		want  string
	}{
		"picks only":         {[]string{"A", "B"}, "", "Picked: A, B."},
		"one pick":           {[]string{"A"}, "", "Picked: A."},
		"picks and a note":   {[]string{"A", "B"}, "but later", "Picked: A, B. but later"},
		"note alone":         {[]string{}, "just, this.", "just, this."},
		"longer than a note": {[]string{"A"}, long, "Picked: A. " + long},
		"NUL in a label":     {[]string{"a\x00b"}, "", "Picked: a\uFFFDb."},
	} {
		if got := AnswerText(c.picks, c.note); got != c.want {
			t.Errorf("%s: %.100q", name, got)
		}
	}
}
