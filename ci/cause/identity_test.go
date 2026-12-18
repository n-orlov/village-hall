package cause

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// suiteCauseOf runs ci/cause.sh on a Suite unit's records and returns its
// line. It makes the records twice, the second time with the legs swapped, so
// a scenario red on one leg alone is red on SQLite once, where Godog's own
// JUnit names it too; the cause must be the same both ways.
func suiteCauseOf(t *testing.T, scenarios []scenario, godogTitle map[string]string) string {
	t.Helper()
	out := suiteCauseOnce(t, scenarios, godogTitle)
	swapped := make([]scenario, len(scenarios))
	for i, s := range scenarios {
		swapped[i] = scenario{title: s.title, sqlite: s.postgr, postgr: s.sqlite}
	}
	if other := suiteCauseOnce(t, swapped, godogTitle); other != out {
		return fmt.Sprintf("%q with the legs as given, %q with them swapped", out, other)
	}
	return out
}

// suiteCauseOnce runs ci/cause.sh on one set of a Suite unit's records.
func suiteCauseOnce(t *testing.T, scenarios []scenario, godogTitle map[string]string) string {
	t.Helper()
	dir, gate := suiteRecordsAs(t, scenarios, godogTitle)
	if gate != 1 {
		t.Fatalf("ci/flakygate.sh: exit %d, want 1 on a leg divergence", gate)
	}
	rc, out, errb := runScript(t, dir)
	if rc != 0 || errb != "" {
		t.Fatalf("ci/cause.sh: exit %d, stderr %q", rc, errb)
	}
	if t.Failed() {
		return out
	}
	summary, _ := os.ReadFile(filepath.Join(dir, "unit-failure-suite.txt"))
	divergence, _ := os.ReadFile(filepath.Join(dir, "leg-divergence.txt"))
	t.Logf("leg-divergence.txt:\n%s\nunit-failure-suite.txt:\n%s", divergence, summary)
	return out
}

// TestCauseReadsListTextLiterally: a literal backslash in a scenario title is
// the character it is. The records reach ci/cause.sh as text, so \n, \t, \\,
// \x41, \101, \" and a trailing backslash must not be read as escapes; a title
// that spells one such escape out is not the title with the character itself.
func TestCauseReadsListTextLiterally(t *testing.T) {
	cases := map[string]struct {
		scenarios []scenario
		want      string
	}{
		// The finding's case: the only divergence is a title with backslashes.
		"the sole divergence holds backslashes": {[]scenario{{`the path C:\new\table is kept`, false, true}}, "flaky"},
		// Further cases of the same rule.
		"a doubled backslash":       {[]scenario{{`share \\host\dir opens`, true, false}}, "flaky"},
		"a hex and an octal escape": {[]scenario{{`the byte \x41 and \101 stay spelled out`, false, true}}, "flaky"},
		"a quote escape":            {[]scenario{{`the string \"quoted\" is shown raw`, false, true}}, "flaky"},
		"a trailing backslash":      {[]scenario{{`the line ends with a slash \`, false, true}}, "flaky"},
		"a carriage return escape":  {[]scenario{{`a \r\n pair is shown raw`, false, true}}, "flaky"},
		// A title with the escape spelled out is not the one with the character.
		"escape text is not its character": {[]scenario{{`a\tb is spelled out`, false, true}, {"a\tb is spelled out", true, true}}, "test, flaky"},
		"a backslash neighbor red on both": {[]scenario{{`the path C:\new\table is kept`, false, true}, {`the path C:\new\table is kept2`, true, true}}, "test, flaky"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if got := suiteCauseOf(t, c.scenarios, nil); got != "cause: "+c.want+"\n" {
				t.Fatalf("ci/cause.sh printed %q, want cause: %s", got, c.want)
			}
		})
	}
}

// TestCauseKeepsScenarioIdentity: a list names a scenario by its exact title,
// as Godog spells it and as the Go testing package rewrites it for gotestsum
// (a space is an underscore, a repeated title is numbered #01, #02). Titles
// that differ only by punctuation, case or a longer tail stay distinct, and an
// outline row is the row it is whichever record numbers it.
func TestCauseKeepsScenarioIdentity(t *testing.T) {
	const row = "an outline row books the slot"
	cases := map[string]struct {
		scenarios []scenario
		godog     map[string]string
		want      string
	}{
		// The finding's case: a punctuation neighbor red on both legs.
		"punctuation neighbor red on both legs": {[]scenario{{"the actor's lease ends", false, true}, {"the actor-s lease ends", true, true}}, nil, "test, flaky"},
		// Further cases of the same rule.
		"a dash is not a space":               {[]scenario{{"a b lease ends", false, true}, {"a-b lease ends", true, true}}, nil, "test, flaky"},
		"a dot is not a space":                {[]scenario{{"a b lease ends", false, true}, {"a.b lease ends", true, true}}, nil, "test, flaky"},
		"case is part of the title":           {[]scenario{{"The lease ends", false, true}, {"the lease ends", true, true}}, nil, "test, flaky"},
		"a longer title is another scenario":  {[]scenario{{"the lease ends", false, true}, {"the lease ends early", true, true}}, nil, "test, flaky"},
		"a shorter title is another scenario": {[]scenario{{"the lease ends early", false, true}, {"the lease ends", true, true}}, nil, "test, flaky"},
		"a word-break neighbor":               {[]scenario{{"done (once) is refused", false, true}, {"done once is refused", true, true}}, nil, "test, flaky"},
		"a colon neighbor":                    {[]scenario{{"stop: it ends", false, true}, {"stop it ends", true, true}}, nil, "test, flaky"},
		"a title with a double colon":         {[]scenario{{"pkg :: stop ends", false, true}}, nil, "flaky"},
		"non-ASCII space is a space":          {[]scenario{{"the note\u00a0keeps its space", false, true}}, nil, "flaky"},
		"non-ASCII letters stay distinct":     {[]scenario{{"the café note", false, true}, {"the cafè note", true, true}}, nil, "test, flaky"},
		// Outline rows: Godog numbers them #1, #2, #3; gotestsum leaves the
		// first unnumbered and calls the next ones #01, #02.
		"the first outline row":                {[]scenario{{row, false, true}}, map[string]string{row: row + " #1"}, "flaky"},
		"the third outline row":                {[]scenario{{row, false, false}, {row + "#01", false, false}, {row + "#02", false, true}}, map[string]string{row: row + " #1", row + "#01": row + " #2", row + "#02": row + " #3"}, "flaky"},
		"another outline row red on both legs": {[]scenario{{row, false, false}, {row + "#01", true, true}, {row + "#02", false, true}}, map[string]string{row: row + " #1", row + "#01": row + " #2", row + "#02": row + " #3"}, "test, flaky"},
		"an outline row is not its title":      {[]scenario{{row, false, true}, {row + "#01", true, true}}, map[string]string{row: row + " #1", row + "#01": row + " #2"}, "test, flaky"},
		"a title that ends in a number":        {[]scenario{{"issue #12 is fixed", false, true}, {"issue #13 is fixed", true, true}}, nil, "test, flaky"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if got := suiteCauseOf(t, c.scenarios, c.godog); got != "cause: "+c.want+"\n" {
				t.Fatalf("ci/cause.sh printed %q, want cause: %s", got, c.want)
			}
		})
	}
}
