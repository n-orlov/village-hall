// specstate_test.go holds the current-state passages of SPEC.md to the product they describe (R14): the identity
// model (several operators may coexist) and the web shell's route table, its navigation order, its default route and
// its badges, each shown or hidden on its own. README.md's introduction is held to the same identity and view. A
// statement about an earlier phase may keep its old words only when it says it is an earlier phase.
package repocheck

import (
	"regexp"
	"slices"
	"strings"
	"testing"
)

var routeEntry = regexp.MustCompile(`(?s)\{\s*id: '([a-z]+)',\s*hash: '[^']*',(.*?)\n  \}`)
var routeLabel = regexp.MustCompile(`\blabel: '([^']+)'`)
var routeParent = regexp.MustCompile(`\bparent: '`)

// routeTable returns the ids of every entry of web/src/lib/routes.ts in table order and the labels of those that
// have a navigation entry (no `parent`).
func routeTable(t *testing.T) (ids, navLabels []string) {
	t.Helper()
	src := readRepoFile(t, "web/src/lib/routes.ts")
	for _, m := range routeEntry.FindAllStringSubmatch(src, -1) {
		ids = append(ids, m[1])
		if !routeParent.MatchString(m[2]) {
			navLabels = append(navLabels, routeLabel.FindStringSubmatch(m[2])[1])
		}
	}
	if len(ids) < 8 || len(navLabels) < 8 {
		t.Fatalf("routes.ts parsed to ids %q and labels %q", ids, navLabels)
	}
	return ids, navLabels
}

func TestSpecNavigationOrderAndRouteIdsAreTheRouteTable(t *testing.T) {
	spec := readRepoFile(t, "SPEC.md")
	ids, labels := routeTable(t)
	quoted := make([]string, len(ids))
	for i, id := range ids {
		quoted[i] = "`" + id + "`"
	}
	for _, want := range []string{
		"The navigation order is " + strings.Join(labels, ", "),
		"the table's ids are, in order, " + strings.Join(quoted, ", "),
		"its first entry, " + labels[0] + ", the default view",
	} {
		if !strings.Contains(spec, want) {
			t.Errorf("SPEC.md does not say %q", want)
		}
	}
}

func TestSpecNowIsDescribedAsTheDefaultRoute(t *testing.T) {
	spec := readRepoFile(t, "SPEC.md")
	for _, stale := range []string{
		"first entry, Attention",
		"The navigation order is Attention",
		`"Attention 3 items need attention"`,
		"lands on Attention",
	} {
		if strings.Contains(spec, stale) {
			t.Errorf("SPEC.md still says %q", stale)
		}
	}
	if want := "`#/` and `#/attention` land on `#/now`"; !strings.Contains(spec, want) {
		t.Errorf("SPEC.md does not say %q", want)
	}
}

// Nav.svelte draws the red and the green badge under conditions of their own, so the Now entry shows both, either one
// or neither. SPEC.md must say so and must never claim the entry always carries both.
var ownBadgeCondition = regexp.MustCompile(`\{#if entry\.(badge|liveBadge) !== ''\}`)
var alwaysBothBadges = regexp.MustCompile(`(?i)(two badges\*{0,2},? never one|(?:^|[^n] )carries \*{0,2}two (?:small count )?badges|always (?:carries|shows) (?:two|both) badges)`)

func TestSpecNowBadgesAreEachShownOrHiddenOnTheirOwn(t *testing.T) {
	if got := ownBadgeCondition.FindAllStringSubmatch(readRepoFile(t, "web/src/Nav.svelte"), -1); len(got) != 2 {
		t.Fatalf("Nav.svelte no longer draws each badge under its own condition (%q); revisit SPEC.md's badge passages", got)
	}
	spec := readRepoFile(t, "SPEC.md")
	for n, line := range strings.Split(spec, "\n") {
		if m := alwaysBothBadges.FindString(line); m != "" {
			t.Errorf("SPEC.md:%d says the Now entry always carries both badges (%q), but each is hidden at zero on its own", n+1, m)
		}
	}
	for _, want := range []string{
		"can carry **two badges, each shown or hidden on its own**",
		"each shown or hidden on its own (both, either one, or neither is on screen)",
		`"Now 3 items need attention 2 open tasks have a live lease"`,
		`with only the red one it is "Now 2 items need attention"`,
		`with only the green one "Now 3 open tasks have a live lease"`,
		`with none it is "Now"`,
	} {
		if !strings.Contains(spec, want) {
			t.Errorf("SPEC.md does not say %q", want)
		}
	}
}

var historical = regexp.MustCompile(`(?i)phase|replaced|was the|named attention|attention in`)

func TestSpecAttentionViewAndSingleOperatorAreOnlyEverHistorical(t *testing.T) {
	for _, file := range []string{"SPEC.md", "README.md"} {
		for n, line := range strings.Split(readRepoFile(t, file), "\n") {
			for _, old := range []string{"Attention view", "Attention page", "attention view", "one operator", "One operator"} {
				if strings.Contains(line, old) && !historical.MatchString(line) {
					t.Errorf("%s:%d uses %q in the present tense: %.160s", file, n+1, old, line)
				}
			}
		}
	}
}

// The catch-up documents (SPEC §6.5 and the OpenAPI operation the clients are generated from) tell the same story about
// both modes: what each selects, the unset-cursor window, where the cursor moves, and that continuing an unfiltered
// capped page needs `all` again.
func TestSpecAndOpenAPIDocumentBothCatchupModesAlike(t *testing.T) {
	docs := map[string]string{"SPEC.md": readRepoFile(t, "SPEC.md"), "api/openapi.yaml": readRepoFile(t, "api", "openapi.yaml")}
	for name, doc := range docs {
		flat := strings.Join(strings.Fields(doc), " ")
		for _, want := range []string{
			"never past it",
			"last 24 hours",
			"moves no cursor and creates none",
			"is not exhausted",
			`all": true`,
			"notes of any kind",
			"no empty follow-up is promised before `notes_more` has reached 0",
			"records the event and leaves the cursor where it was",
			"beyond the existing cursor",
			"a note to acknowledge",
			"however many notes lie after the cursor",
			"straight after a default call that returned nothing",
			"no note when there are none",
			"ids need not follow creation time",
			"an answer alone",
		} {
			if !strings.Contains(flat, want) {
				t.Errorf("%s does not say %q", name, want)
			}
		}
		for _, stale := range []string{"the next call (with `all` or without) returns", "a second call straight after returns nothing.",
			"call straight after an uncapped catch-up (`notes_more` 0) returns nothing",
			"second call straight after an uncapped one (`notes_more` 0) returns nothing",
			"returns no note in either mode only when",
			"the next call returns nothing (when",
			"The notes that concern the caller since its cursor, now acknowledged",
			"returns no note only when",
			"a second default call straight after an uncapped default catch-up",
			"still moves the cursor past the non-concerning notes after it",
			"or was an all call, or was a default call",
			"an answer alone moves it past the non-concerning notes too",
			"The cursor moves whenever the call writes at all",
			"The move is made whenever the call writes at all",
			"When the call returned a note or an answer, the cursor now sits on the last note returned",
			"when the call returns a note or an answer the cursor moves",
			"when the call returned a note or an answer, the cursor now sits on the newest note"} {
			if strings.Contains(flat, stale) {
				t.Errorf("%s still says %q", name, stale)
			}
		}
		for _, clause := range answerOnlyNewestNoteClausesWithoutCondition(flat) {
			t.Errorf("%s moves the cursor to the newest note on an answer without the beyond-the-cursor condition: %.200s", name, clause)
		}
		for _, sentence := range answerOnlyMoveSentencesWithoutTheEvent(flat) {
			t.Errorf("%s conditions an answer-only cursor move without saying the event is recorded whether or not it moves: %.200s", name, sentence)
		}
	}
}

// answerOnlyNewestNoteClausesWithoutCondition returns each clause (split at '.', ';' and ':') that ties an answer to the
// newest note without saying the move needs a note beyond the cursor: a default call whose only news is an answer moves the
// cursor only when a note lies beyond it (or, unset, a note to acknowledge exists), so no clause may promise it unconditionally.
func answerOnlyNewestNoteClausesWithoutCondition(flat string) []string {
	var bad []string
	for _, clause := range regexp.MustCompile(`[.;:]\s`).Split(flat, -1) {
		if strings.Contains(clause, "answer") && strings.Contains(clause, "newest note") && !strings.Contains(clause, "beyond") {
			bad = append(bad, clause)
		}
	}
	return bad
}

func TestAnAnswerOnlyNewestNoteClauseIsFlaggedOnlyWithoutTheBeyondCondition(t *testing.T) {
	for _, tc := range []struct {
		flat string
		bad  int
	}{
		{"when the call returns a note or an answer the cursor moves, while it is 0, to the newest note; a call moves none.", 1},
		{"an answer alone moves it to the newest note only when a note lies beyond the cursor.", 0},
		{"a note moves the cursor to the newest note; an answer alone records its event.", 0},
		{"An answer arrives. The newest note stays.", 0},
	} {
		if got := len(answerOnlyNewestNoteClausesWithoutCondition(tc.flat)); got != tc.bad {
			t.Errorf("%q: %d flagged clauses, want %d", tc.flat, got, tc.bad)
		}
	}
}

// answerOnlyMoveSentencesWithoutTheEvent returns each sentence that states when a call whose only news is an answer moves
// the cursor (it names the answer-only call and the beyond-the-cursor condition) without saying, in that same sentence,
// that the call records its event whether or not it moves the cursor: an "otherwise the event is recorded" alone leaves the
// event of the call that does move the cursor unstated.
func answerOnlyMoveSentencesWithoutTheEvent(flat string) []string {
	var bad []string
	for _, sentence := range regexp.MustCompile(`\.\s`).Split(flat, -1) {
		answerOnly := strings.Contains(sentence, "answer alone") || strings.Contains(sentence, "only news is an answer") ||
			strings.Contains(sentence, "an answer and no note")
		if answerOnly && strings.Contains(sentence, "beyond") && !strings.Contains(sentence, "whether or not") {
			bad = append(bad, sentence)
		}
	}
	return bad
}

func TestAnAnswerOnlyMoveSentenceIsFlaggedOnlyWithoutTheEventEitherWay(t *testing.T) {
	for _, tc := range []struct {
		flat string
		bad  int
	}{
		{"an answer alone moves it only when a note lay beyond the cursor, and otherwise the event is recorded.", 1},
		{"a default call with an answer and no note does the same unless a note lies beyond the cursor.", 1},
		{"a call whose only news is an answer records its event whether or not it moves the cursor, and moves it only when a note lies beyond it.", 0},
		{"an `all` call that returned an answer alone records its event and never moves the cursor.", 0},
		{"An answer alone arrives. A note lies beyond the cursor.", 0},
	} {
		if got := len(answerOnlyMoveSentencesWithoutTheEvent(tc.flat)); got != tc.bad {
			t.Errorf("%q: %d flagged sentences, want %d", tc.flat, got, tc.bad)
		}
	}
}

var treeEntry = regexp.MustCompile(`(?m)^\t"([a-z][a-z ]*)":\s`)
var rosterSpan = regexp.MustCompile("`([^`]+)`")

// shippedRoster expands the backquoted entries of SPEC §8.3's "Shipped:" sentence into commands: `a b|c`
// is `a b` and `a c` (the words of the first alternative but its last are the prefix of the others).
func shippedRoster(t *testing.T, spec string) []string {
	t.Helper()
	start := strings.Index(spec, "\nShipped: `")
	if start < 0 {
		t.Fatal("SPEC §8.3 has no \"Shipped:\" sentence")
	}
	sentence := spec[start:]
	sentence, _, found := strings.Cut(sentence, "; of the lines below")
	if !found {
		t.Fatal("SPEC §8.3's \"Shipped:\" sentence does not end with what is not served yet")
	}
	var out []string
	for _, m := range rosterSpan.FindAllStringSubmatch(sentence, -1) {
		alts := strings.Split(m[1], "|")
		words := strings.Fields(alts[0])
		prefix := strings.Join(words[:len(words)-1], " ")
		out = append(out, alts[0])
		for _, a := range alts[1:] {
			out = append(out, strings.TrimSpace(prefix+" "+a))
		}
	}
	return out
}

// TestSpecShippedRosterIsTheCommandTree holds SPEC §8.3's roster of shipped commands to the client's command tree
// (internal/cli/tree.go): every command the binary has is named there, both note aliases among them, and the
// roster names none the binary lacks, so it never calls a shipped command a future one.
func TestSpecShippedRosterIsTheCommandTree(t *testing.T) {
	spec := readRepoFile(t, "SPEC.md")
	roster := shippedRoster(t, spec)
	var tree []string
	for _, m := range treeEntry.FindAllStringSubmatch(readRepoFile(t, "internal/cli/tree.go"), -1) {
		tree = append(tree, m[1])
	}
	if len(tree) < 40 {
		t.Fatalf("tree.go parsed to %q", tree)
	}
	for _, c := range tree {
		if !slices.Contains(roster, c) {
			t.Errorf("SPEC §8.3's roster does not name the shipped command %q", c)
		}
	}
	for _, c := range roster {
		if !slices.Contains(tree, c) {
			t.Errorf("SPEC §8.3's roster names %q, which the command tree does not have", c)
		}
	}
	for _, want := range []string{"note ls", "note list"} {
		if !slices.Contains(roster, want) {
			t.Errorf("the roster does not name %q", want)
		}
	}
	if strings.Contains(spec, "arrive with their phases") {
		t.Error("SPEC §8.3 still says shipped commands arrive with later phases")
	}
}
