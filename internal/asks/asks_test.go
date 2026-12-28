package asks

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/n-orlov/village-hall/internal/audit"
	"github.com/n-orlov/village-hall/internal/domain"
	"github.com/n-orlov/village-hall/internal/initiatives"
	"github.com/n-orlov/village-hall/internal/store"
	"github.com/n-orlov/village-hall/internal/tasks"
)

var (
	t0  = time.Date(2026, 11, 9, 12, 0, 0, 0, time.UTC)
	ctx = context.Background()
	me  = audit.Actor{Handle: "claude@host"}
	bob = audit.Actor{Handle: "codex@host"}
	op  = audit.Actor{Handle: "nik@host", Operator: true}
)

type clock struct{ now time.Time }

func (c *clock) Now() time.Time { return c.now }

type env struct {
	S     Store
	Tasks tasks.Store
	Clock *clock
}

// newEnv is a migrated SQLite database with open initiatives aa and bb, tasks
// aa-1, aa-2 (closed) and bb-1, a closed initiative cc and a moving clock.
func newEnv(t *testing.T) env {
	t.Helper()
	st, err := store.Open("sqlite://" + filepath.Join(t.TempDir(), "b.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	c := &clock{now: t0}
	ini := initiatives.Store{Store: st, Now: c.Now}
	for _, slug := range []string{"aa", "bb", "cc"} {
		if _, err := ini.Create(ctx, me, "key:x", initiatives.New{Slug: slug, Title: "I"}); err != nil {
			t.Fatal(err)
		}
	}
	e := env{S: Store{Store: st, Now: c.Now}, Tasks: tasks.Store{Store: st, Now: c.Now}, Clock: c}
	for _, in := range []string{"aa", "aa", "bb"} {
		c.now = c.now.Add(time.Second)
		if _, err := e.Tasks.Create(ctx, me, "key:x", tasks.New{Initiative: in, Title: "t"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.Tasks.Close(ctx, me, "key:x", "aa-2", "dropped"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Tasks.CloseInitiative(ctx, me, "key:x", "cc", false); err != nil {
		t.Fatal(err)
	}
	return e
}

// raise raises an ask as me, one second after the last call.
func (e env) raise(t *testing.T, in New) Ask {
	t.Helper()
	e.Clock.now = e.Clock.now.Add(time.Second)
	k, err := e.S.Raise(ctx, me, "key:x", in)
	if err != nil {
		t.Fatalf("raise %+v: %v", in, err)
	}
	return k
}

// counts is the number of asks, events and actors rows.
func (e env) counts(t *testing.T) [3]int {
	t.Helper()
	var out [3]int
	for i, table := range []string{"asks", "events", "actors"} {
		if err := e.S.Store.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table).Scan(&out[i]); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func (e env) lastEvent(t *testing.T) (typ, principal, summary string) {
	t.Helper()
	err := e.S.Store.Reader().QueryRowContext(ctx, `SELECT type, principal, summary FROM events ORDER BY n DESC LIMIT 1`).Scan(&typ, &principal, &summary)
	if err != nil {
		t.Fatal(err)
	}
	return
}

func TestRaiseOnATaskDerivesItsInitiativeAndAppendsOneEvent(t *testing.T) {
	e := newEnv(t)
	before := e.counts(t)
	k := e.raise(t, New{Task: "AA-1", Question: " Which db? ", Details: "## why", Choices: domain.LabelChoices([]string{"sqlite", "pg"}), Mode: "poll", Blocking: true})
	if k.Ref != "A1" || k.Task != "aa-1" || k.Initiative != "aa" || k.Actor != me.Handle || k.Question != "Which db?" ||
		k.State != "open" || k.Mode != "poll" || !k.Blocking || !reflect.DeepEqual(k.Options, []string{"sqlite", "pg"}) ||
		k.Details != "## why" || k.PollSeenAt != nil || k.AnsweredAt != nil || k.Answer != "" {
		t.Fatalf("ask = %+v", k)
	}
	after := e.counts(t)
	if after[0] != before[0]+1 || after[1] != before[1]+1 {
		t.Errorf("counts %v -> %v, want one ask and one event more", before, after)
	}
	typ, principal, summary := e.lastEvent(t)
	if typ != EventRaised || principal != "key:x" || summary != "ask A1 raised on aa-1: Which db?" {
		t.Errorf("event = %s %s %q", typ, principal, summary)
	}
	var task, ini, ref string
	if err := e.S.Store.Reader().QueryRowContext(ctx, `SELECT task_id, initiative_id, ref_id FROM events ORDER BY n DESC LIMIT 1`).Scan(&task, &ini, &ref); err != nil {
		t.Fatal(err)
	}
	if task != k.TaskID || ini != k.InitiativeID || ref != k.ID {
		t.Errorf("event ids = %s %s %s, ask %+v", task, ini, ref, k)
	}
}

func TestRaiseOnAnInitiativeAndGlobalAndDefaults(t *testing.T) {
	e := newEnv(t)
	k := e.raise(t, New{Initiative: "BB", Question: "q"})
	if k.Task != "" || k.Initiative != "bb" || k.Mode != "stop" || k.Blocking || k.Options == nil || len(k.Options) != 0 {
		t.Errorf("initiative ask = %+v", k)
	}
	if _, _, s := e.lastEvent(t); s != "ask A1 raised on bb: q" {
		t.Errorf("summary = %q", s)
	}
	g := e.raise(t, New{Question: "global"})
	if g.Task != "" || g.Initiative != "" || g.TaskID != "" || g.InitiativeID != "" {
		t.Errorf("global ask = %+v", g)
	}
	if _, _, s := e.lastEvent(t); s != "ask A2 raised: global" {
		t.Errorf("summary = %q", s)
	}
	both := e.raise(t, New{Task: "aa-1", Initiative: "aa", Question: "same"})
	if both.Task != "aa-1" || both.Initiative != "aa" {
		t.Errorf("task and its initiative = %+v", both)
	}
}

// An ask keeps its choices and multi as raised, lists their labels as its
// options, and reads what was picked and written: a plain answer is a note with
// no picks.
func TestAnAskStoresAndReadsChoicesMultiPicksAndNote(t *testing.T) {
	e := newEnv(t)
	choices := []domain.Choice{{Label: "pg", Description: "**runs** here", Recommended: true}, {Label: "sqlite"}}
	k := e.raise(t, New{Question: "Which db?", Choices: choices, Multi: true})
	if !reflect.DeepEqual(k.Choices, choices) || !reflect.DeepEqual(k.Options, []string{"pg", "sqlite"}) || !k.Multi ||
		!reflect.DeepEqual(k.Picks, []string{}) || k.Note != "" {
		t.Fatalf("open ask = %+v", k)
	}
	bare := e.raise(t, New{Question: "q"})
	if bare.Multi || !reflect.DeepEqual(bare.Choices, []domain.Choice{}) || !reflect.DeepEqual(bare.Options, []string{}) {
		t.Errorf("ask without options = %+v", bare)
	}
	got, err := e.S.Answer(ctx, op, "key:x", k.Ref, Reply{Answer: "  pg  "})
	if err != nil {
		t.Fatal(err)
	}
	if got.Answer != "pg" || got.Note != "pg" || !reflect.DeepEqual(got.Picks, []string{}) || !reflect.DeepEqual(got.Choices, choices) || !got.Multi {
		t.Errorf("answered ask = %+v", got)
	}
	if _, err := e.S.Store.Writer().ExecContext(ctx, `UPDATE asks SET picks = '["pg","sqlite"]', note = 'both' WHERE n = 1`); err != nil {
		t.Fatal(err)
	}
	if got, err = e.S.Get(ctx, k.Ref); err != nil || !reflect.DeepEqual(got.Picks, []string{"pg", "sqlite"}) || got.Note != "both" {
		t.Errorf("stored picks and note read back as %q %q, %v", got.Picks, got.Note, err)
	}
	for _, column := range []string{"options", "picks"} {
		if _, err := e.S.Store.Writer().ExecContext(ctx, `UPDATE asks SET `+column+` = 'x' WHERE n = 2`); err != nil {
			t.Fatal(err)
		}
		if _, err := e.S.Get(ctx, bare.Ref); err == nil || !strings.Contains(err.Error(), "read "+column) {
			t.Errorf("an unreadable %s column = %v", column, err)
		}
		if _, err := e.S.Store.Writer().ExecContext(ctx, `UPDATE asks SET `+column+` = '[]' WHERE n = 2`); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRaiseRefusalsWriteNothing(t *testing.T) {
	e := newEnv(t)
	long := strings.Repeat("x", 201)
	many := make([]string, 11)
	for i := range many {
		many[i] = "o"
	}
	one := func(label string) []domain.Choice { return []domain.Choice{{Label: label}} }
	for name, c := range map[string]struct {
		in   New
		want error
	}{
		"empty question":     {New{Question: "  "}, ErrInvalid},
		"long question":      {New{Question: long}, ErrInvalid},
		"two lines":          {New{Question: "a\nb"}, ErrInvalid},
		"long details":       {New{Question: "q", Details: strings.Repeat("x", 20001)}, ErrInvalid},
		"eleven options":     {New{Question: "q", Choices: domain.LabelChoices(many)}, ErrInvalid},
		"empty option":       {New{Question: "q", Choices: one("")}, ErrInvalid},
		"long option":        {New{Question: "q", Choices: one(strings.Repeat("x", 81))}, ErrInvalid},
		"two line option":    {New{Question: "q", Choices: one("a\nb")}, ErrInvalid},
		"long description":   {New{Question: "q", Choices: []domain.Choice{{Label: "a", Description: strings.Repeat("x", 2001)}}}, ErrInvalid},
		"same label trimmed": {New{Question: "q", Choices: domain.LabelChoices([]string{"a", " a "})}, ErrInvalid},
		"two recommended":    {New{Question: "q", Choices: []domain.Choice{{Label: "a", Recommended: true}, {Label: "b", Recommended: true}}}, ErrInvalid},
		"multi no options":   {New{Question: "q", Multi: true}, ErrInvalid},
		"bad mode":           {New{Question: "q", Mode: "shout"}, ErrInvalid},
		"bad lease action":   {New{Question: "q", LeaseAction: "pause"}, ErrInvalid},
		"task and other ini": {New{Question: "q", Task: "aa-1", Initiative: "bb"}, ErrInvalid},
		"unknown task":       {New{Question: "q", Task: "aa-9"}, ErrNotFound},
		"unreadable task":    {New{Question: "q", Task: "??"}, ErrNotFound},
		"unknown initiative": {New{Question: "q", Initiative: "zz"}, ErrNotFound},
		"closed task":        {New{Question: "q", Task: "aa-2"}, ErrConflict},
		"closed initiative":  {New{Question: "q", Initiative: "cc"}, ErrConflict},
	} {
		before := e.counts(t)
		_, err := e.S.Raise(ctx, bob, "key:y", c.in)
		if !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v, want %v", name, err, c.want)
		}
		if got := e.counts(t); got != before {
			t.Errorf("%s: counts %v -> %v", name, before, got)
		}
		var inv InvalidError
		var con ConflictError
		if (errors.As(err, &inv) && inv.Next == "") || (errors.As(err, &con) && con.Next == "") {
			t.Errorf("%s: no next step in %v", name, err)
		}
	}
}

func TestRaiseStoresTrimmedLabelsAndSeveralRecommendedWithMulti(t *testing.T) {
	e := newEnv(t)
	k := e.raise(t, New{Question: "q", Multi: true,
		Choices: []domain.Choice{{Label: " pg ", Recommended: true}, {Label: "sqlite\n", Recommended: true}}})
	want := []domain.Choice{{Label: "pg", Recommended: true}, {Label: "sqlite", Recommended: true}}
	if got, err := e.S.Get(ctx, k.Ref); err != nil || !reflect.DeepEqual(got.Choices, want) {
		t.Errorf("choices = %+v, %v", got.Choices, err)
	}
}

// An answer stores its picks in option order and its trimmed note, and answer
// and the event's summary hold the text form.
func TestAnswerStoresPicksNoteAndTextForm(t *testing.T) {
	e := newEnv(t)
	long := strings.Repeat("x", domain.MaxAnswer)
	for name, c := range map[string]struct {
		reply Reply
		picks []string
		note  string
		text  string
	}{
		"plain":          {Reply{Answer: " pg \n"}, []string{}, "pg", "pg"},
		"picks":          {Reply{Picks: []string{"sqlite", "pg", "sqlite"}}, []string{"pg", "sqlite"}, "", "Picked: pg, sqlite."},
		"picks and note": {Reply{Picks: []string{"sqlite", "pg"}, Note: "  later  "}, []string{"pg", "sqlite"}, "later", "Picked: pg, sqlite. later"},
		"blank note":     {Reply{Picks: []string{"pg"}, Note: " \n "}, []string{"pg"}, "", "Picked: pg."},
		"note alone":     {Reply{Note: " neither "}, []string{}, "neither", "neither"},
		"long note":      {Reply{Picks: []string{"pg"}, Note: long}, []string{"pg"}, long, "Picked: pg. " + long},
	} {
		k := e.raise(t, New{Question: "q", Choices: domain.LabelChoices([]string{"pg", "sqlite"}), Multi: true})
		got, err := e.S.Answer(ctx, op, "key:x", k.Ref, c.reply)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		read, err := e.S.Get(ctx, k.Ref)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for _, k := range []Ask{got, read} {
			if !reflect.DeepEqual(k.Picks, c.picks) || k.Note != c.note || k.Answer != c.text {
				t.Errorf("%s: picks %q note %.40q answer %.60q", name, k.Picks, k.Note, k.Answer)
			}
		}
		if typ, _, summary := e.lastEvent(t); typ != EventAnswered || summary != "ask "+k.Ref+" answered: "+c.text {
			t.Errorf("%s: event %s %.60q", name, typ, summary)
		}
	}
}

// A pick that is no option and two picks on a single-choice ask are not allowed,
// which is not an invalid request, and change nothing; a label is matched
// exactly, padding included; an ask that is not open is a conflict first.
func TestAnswerRefusesPicksTheAskDoesNotAllow(t *testing.T) {
	e := newEnv(t)
	open := e.raise(t, New{Question: "q", Choices: domain.LabelChoices([]string{"pg", "sqlite"})})
	bare := e.raise(t, New{Question: "q"})
	padded := e.raise(t, New{Question: "q", Choices: domain.LabelChoices([]string{"x"})})
	// A label with spaces around it, as migration 00020 keeps one.
	if _, err := e.S.Store.Writer().ExecContext(ctx,
		`UPDATE asks SET options = '[{"label":" x ","description":"","recommended":false}]' WHERE n = 3`); err != nil {
		t.Fatal(err)
	}
	done := e.raise(t, New{Question: "q"})
	if _, err := e.S.Answer(ctx, op, "p", done.Ref, Reply{Answer: "yes"}); err != nil {
		t.Fatal(err)
	}
	stranger := audit.Actor{Handle: "new@host"}
	for name, c := range map[string]struct {
		ref   string
		reply Reply
		want  error
		text  string
	}{
		"unknown pick":       {open.Ref, Reply{Picks: []string{"mysql"}}, ErrNotAllowed, "not an option"},
		"unknown beside one": {open.Ref, Reply{Picks: []string{"pg", "mysql"}, Note: "n"}, ErrNotAllowed, "not an option"},
		"two picks":          {open.Ref, Reply{Picks: []string{"pg", "sqlite"}}, ErrNotAllowed, "one pick"},
		"no options":         {bare.Ref, Reply{Picks: []string{"pg"}}, ErrNotAllowed, "not an option"},
		"unpadded":           {padded.Ref, Reply{Picks: []string{"x"}, Channel: "relay", OnBehalfOf: "sam@phone"}, ErrNotAllowed, "not an option"},
		"answered first":     {done.Ref, Reply{Picks: []string{"mysql"}}, ErrConflict, "it is answered"},
	} {
		was, err := e.S.Get(ctx, c.ref)
		if err != nil {
			t.Fatal(err)
		}
		before := e.counts(t)
		_, err = e.S.Answer(ctx, stranger, "key:y", c.ref, c.reply)
		if !errors.Is(err, c.want) || errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), c.text) {
			t.Errorf("%s: err = %v, want %v naming %q", name, err, c.want, c.text)
		}
		var no NotAllowedError
		if errors.As(err, &no) && no.Next == "" {
			t.Errorf("%s: no next step in %v", name, err)
		}
		if got := e.counts(t); got != before {
			t.Errorf("%s: counts %v -> %v: a refusal wrote a row, event or actor", name, before, got)
		}
		if now, err := e.S.Get(ctx, c.ref); err != nil || !reflect.DeepEqual(now, was) {
			t.Errorf("%s: the ask changed: %+v, %v", name, now, err)
		}
	}
	got, err := e.S.Answer(ctx, op, "p", padded.Ref, Reply{Picks: []string{" x "}})
	if err != nil || !reflect.DeepEqual(got.Picks, []string{" x "}) || got.Answer != "Picked:  x ." {
		t.Errorf("the exact stored label: %q %q, %v", got.Picks, got.Answer, err)
	}
}

// A new label may hold a NUL: the ask and its picks keep it, a pick needs it, and
// only the text form, in answer and the event's summary, reads U+FFFD for it.
func TestALabelOfANewAskKeepsItsNUL(t *testing.T) {
	e := newEnv(t)
	k := e.raise(t, New{Question: "q", Choices: domain.LabelChoices([]string{"a\x00b"})})
	if !reflect.DeepEqual(k.Options, []string{"a\x00b"}) {
		t.Errorf("options = %q", k.Options)
	}
	if _, err := e.S.Answer(ctx, op, "p", k.Ref, Reply{Picks: []string{"a\uFFFDb"}}); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("the displayed label as a pick: %v, want ErrNotAllowed", err)
	}
	got, err := e.S.Answer(ctx, op, "p", k.Ref, Reply{Picks: []string{"a\x00b"}})
	if err != nil || !reflect.DeepEqual(got.Picks, []string{"a\x00b"}) || got.Answer != "Picked: a\uFFFDb." {
		t.Errorf("picks %q answer %q, %v", got.Picks, got.Answer, err)
	}
	if _, _, summary := e.lastEvent(t); summary != "ask "+k.Ref+" answered: Picked: a\uFFFDb." {
		t.Errorf("summary %q", summary)
	}
}

func TestGetReadsByRefAndUlidInEitherCase(t *testing.T) {
	e := newEnv(t)
	k := e.raise(t, New{Question: "q"})
	for _, ref := range []string{"A1", "a1", k.ID, strings.ToLower(k.ID)} {
		got, err := e.S.Get(ctx, ref)
		if err != nil || got.ID != k.ID {
			t.Errorf("Get(%q) = %+v, %v", ref, got, err)
		}
	}
	for _, ref := range []string{"A2", "A0", "x", "", "L1", strings.Repeat("0", 26)} {
		if _, err := e.S.Get(ctx, ref); !errors.Is(err, ErrNotFound) {
			t.Errorf("Get(%q) = %v, want ErrNotFound", ref, err)
		}
	}
}

func TestListFiltersAndPaging(t *testing.T) {
	e := newEnv(t)
	a1 := e.raise(t, New{Task: "aa-1", Question: "1"})
	e.Clock.now = e.Clock.now.Add(time.Second)
	b, err := e.S.Raise(ctx, bob, "key:y", New{Initiative: "bb", Question: "2"})
	if err != nil {
		t.Fatal(err)
	}
	a3 := e.raise(t, New{Question: "3"})
	a4 := e.raise(t, New{Task: "bb-1", Question: "4"})
	if _, err := e.S.Answer(ctx, op, "oidc:n", a3.Ref, Reply{Answer: "yes"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.S.Withdraw(ctx, me, "key:x", a4.Ref, ""); err != nil {
		t.Fatal(err)
	}
	refs := func(q Query) string {
		t.Helper()
		p, err := e.S.List(ctx, q)
		if err != nil {
			t.Fatalf("List(%+v): %v", q, err)
		}
		var out []string
		for _, k := range p.Items {
			out = append(out, k.Ref)
		}
		return strings.Join(out, " ")
	}
	for name, c := range map[string]struct {
		q    Query
		want string
	}{
		"default is open":   {Query{}, "A1 A2"},
		"open":              {Query{State: "open"}, "A1 A2"},
		"answered":          {Query{State: "answered"}, "A3"},
		"withdrawn":         {Query{State: "withdrawn"}, "A4"},
		"all":               {Query{State: "all"}, "A1 A2 A3 A4"},
		"actor":             {Query{State: "all", Actor: bob.Handle}, "A2"},
		"task":              {Query{State: "all", Task: "AA-1"}, "A1"},
		"task by id":        {Query{State: "all", Task: a1.TaskID}, "A1"},
		"initiative":        {Query{State: "all", Initiative: "bb"}, "A2 A4"},
		"initiative of ask": {Query{State: "all", Initiative: "aa"}, "A1"},
		"after ref":         {Query{State: "all", After: "a2"}, "A3 A4"},
		"after ulid":        {Query{State: "all", After: strings.ToLower(b.ID)}, "A3 A4"},
		"after unknown id":  {Query{State: "all", After: strings.Repeat("0", 26)}, "A1 A2 A3 A4"},
		"limit":             {Query{State: "all", Limit: 3}, "A1 A2 A3"},
	} {
		if got := refs(c.q); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	p, err := e.S.List(ctx, Query{State: "all", Limit: 3})
	if err != nil || p.NextAfter != a3.ID {
		t.Errorf("first page next = %q, %v; want %s", p.NextAfter, err, a3.ID)
	}
	p, err = e.S.List(ctx, Query{State: "all", Limit: 3, After: p.NextAfter})
	if err != nil || len(p.Items) != 1 || p.NextAfter != "" {
		t.Errorf("last page = %+v, %v", p, err)
	}
	for name, q := range map[string]Query{
		"state":         {State: "done"},
		"limit":         {Limit: 1001},
		"after text":    {After: "zzz"},
		"after missing": {After: "A99"},
	} {
		if _, err := e.S.List(ctx, q); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
	for name, q := range map[string]Query{"task": {Task: "aa-9"}, "initiative": {Initiative: "zz"}} {
		if _, err := e.S.List(ctx, q); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: err = %v, want ErrNotFound", name, err)
		}
	}
}

func TestAnswerRecordsTheChannelAndAppendsOneEvent(t *testing.T) {
	e := newEnv(t)
	for name, c := range map[string]struct {
		actor   audit.Actor
		reply   Reply
		channel string
		behalf  string
	}{
		"session default": {op, Reply{Answer: "yes"}, "ui", ""},
		"key default":     {bob, Reply{Answer: "yes"}, "api", ""},
		"explicit api":    {op, Reply{Answer: "yes", Channel: "api"}, "api", ""},
		"relay":           {bob, Reply{Answer: " go ", Channel: "relay", OnBehalfOf: " nik@phone "}, "relay", "nik@phone"},
	} {
		k := e.raise(t, New{Task: "aa-1", Question: "q"})
		before := e.counts(t)
		got, err := e.S.Answer(ctx, c.actor, "p:"+name, strings.ToLower(k.Ref), c.reply)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got.State != "answered" || got.Answer != strings.TrimSpace(c.reply.Answer) || got.Channel != c.channel ||
			got.AnsweredBy != c.actor.Handle || got.OnBehalfOf != c.behalf || got.AnsweredAt == nil {
			t.Errorf("%s: ask = %+v", name, got)
		}
		after := e.counts(t)
		if after[0] != before[0] || after[1] != before[1]+1 {
			t.Errorf("%s: counts %v -> %v, want one event more", name, before, after)
		}
		typ, principal, summary := e.lastEvent(t)
		if typ != EventAnswered || principal != "p:"+name || summary != "ask "+k.Ref+" answered on aa-1: "+got.Answer {
			t.Errorf("%s: event = %s %s %q", name, typ, principal, summary)
		}
		if c.behalf != "" {
			var n int
			if err := e.S.Store.Reader().QueryRowContext(ctx, `SELECT COUNT(*) FROM events e JOIN actors a ON a.id = e.on_behalf_of WHERE a.handle = ?`, c.behalf).Scan(&n); err != nil || n != 1 {
				t.Errorf("%s: events on behalf of %s = %d, %v", name, c.behalf, n, err)
			}
		}
	}
}

func TestAnswerRefusalsWriteNothing(t *testing.T) {
	e := newEnv(t)
	open := e.raise(t, New{Question: "q"})
	done := e.raise(t, New{Question: "q"})
	gone := e.raise(t, New{Question: "q"})
	if _, err := e.S.Answer(ctx, op, "p", done.Ref, Reply{Answer: "yes"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.S.Withdraw(ctx, me, "p", gone.Ref, "no longer"); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		ref   string
		reply Reply
		want  error
		text  string
	}{
		"answered":        {done.Ref, Reply{Answer: "again"}, ErrConflict, "it is answered"},
		"withdrawn":       {gone.Ref, Reply{Answer: "again"}, ErrConflict, "it is withdrawn"},
		"unknown":         {"A99", Reply{Answer: "x"}, ErrNotFound, "A99"},
		"empty":           {open.Ref, Reply{Answer: " "}, ErrInvalid, "answer"},
		"long":            {open.Ref, Reply{Answer: strings.Repeat("x", 20001)}, ErrInvalid, "answer"},
		"long note":       {open.Ref, Reply{Note: strings.Repeat("x", 20001)}, ErrInvalid, "note"},
		"blank note":      {open.Ref, Reply{Note: " ", Picks: []string{}}, ErrInvalid, "pick"},
		"answer and pick": {open.Ref, Reply{Answer: "x", Picks: []string{"x"}}, ErrInvalid, "either"},
		"answer and note": {open.Ref, Reply{Answer: "x", Note: "x"}, ErrInvalid, "either"},
		"invalid first":   {done.Ref, Reply{}, ErrInvalid, "pick"},
		"bad channel":     {open.Ref, Reply{Answer: "x", Channel: "sms"}, ErrInvalid, "channel"},
		"behalf no relay": {open.Ref, Reply{Answer: "x", Channel: "api", OnBehalfOf: "a@b"}, ErrInvalid, "on_behalf_of"},
		"behalf default":  {open.Ref, Reply{Answer: "x", OnBehalfOf: "a@b"}, ErrInvalid, "on_behalf_of"},
	} {
		before := e.counts(t)
		_, err := e.S.Answer(ctx, bob, "key:y", c.ref, c.reply)
		if !errors.Is(err, c.want) || !strings.Contains(err.Error(), c.text) {
			t.Errorf("%s: err = %v, want %v naming %q", name, err, c.want, c.text)
		}
		if got := e.counts(t); got != before {
			t.Errorf("%s: counts %v -> %v: a refusal wrote a row, event or actor", name, before, got)
		}
	}
	if k, err := e.S.Get(ctx, done.Ref); err != nil || k.Answer != "yes" || k.AnsweredBy != op.Handle {
		t.Errorf("refused answer changed the ask: %+v, %v", k, err)
	}
}

func TestWithdrawRecordsTheReasonAndAppendsOneEvent(t *testing.T) {
	e := newEnv(t)
	k := e.raise(t, New{Task: "aa-1", Question: "q"})
	before := e.counts(t)
	got, err := e.S.Withdraw(ctx, bob, "key:y", k.ID, "  not needed \n now ")
	if err != nil {
		t.Fatal(err)
	}
	if got.State != "withdrawn" || got.WithdrawReason != "not needed \n now" || got.WithdrawnAt == nil || got.AnsweredAt != nil || got.Answer != "" {
		t.Errorf("ask = %+v", got)
	}
	if after := e.counts(t); after[0] != before[0] || after[1] != before[1]+1 {
		t.Errorf("counts %v -> %v", before, after)
	}
	if typ, principal, summary := e.lastEvent(t); typ != EventWithdrawn || principal != "key:y" || summary != "ask A1 withdrawn on aa-1: not needed now" {
		t.Errorf("event = %s %s %q", typ, principal, summary)
	}
	k2 := e.raise(t, New{Question: "q2"})
	if got, err := e.S.Withdraw(ctx, me, "key:x", k2.Ref, ""); err != nil || got.WithdrawReason != "" {
		t.Errorf("withdraw without a reason = %+v, %v", got, err)
	}
	if _, _, summary := e.lastEvent(t); summary != "ask A2 withdrawn" {
		t.Errorf("summary = %q", summary)
	}
}

func TestWithdrawRefusalsWriteNothing(t *testing.T) {
	e := newEnv(t)
	open := e.raise(t, New{Question: "q"})
	done := e.raise(t, New{Question: "q"})
	gone := e.raise(t, New{Question: "q"})
	if _, err := e.S.Answer(ctx, op, "p", done.Ref, Reply{Answer: "yes"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.S.Withdraw(ctx, me, "p", gone.Ref, ""); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		ref, reason string
		want        error
		text        string
	}{
		"answered":    {done.Ref, "", ErrConflict, "it is answered"},
		"withdrawn":   {gone.Ref, "", ErrConflict, "it is withdrawn"},
		"unknown":     {"A99", "", ErrNotFound, "A99"},
		"long reason": {open.Ref, strings.Repeat("x", 201), ErrInvalid, "reason"},
	} {
		before := e.counts(t)
		_, err := e.S.Withdraw(ctx, bob, "key:y", c.ref, c.reason)
		if !errors.Is(err, c.want) || !strings.Contains(err.Error(), c.text) {
			t.Errorf("%s: err = %v, want %v naming %q", name, err, c.want, c.text)
		}
		if got := e.counts(t); got != before {
			t.Errorf("%s: counts %v -> %v: a refusal wrote a row, event or actor", name, before, got)
		}
	}
}

// TestALostRaceNamesTheStateAnotherWriterMovedTheAskTo covers the conditional
// update: an ask read as open that was answered meanwhile is not overwritten.
func TestALostRaceNamesTheStateAnotherWriterMovedTheAskTo(t *testing.T) {
	e := newEnv(t)
	k := e.raise(t, New{Question: "q"})
	if _, err := e.S.Answer(ctx, op, "p", k.Ref, Reply{Answer: "first"}); err != nil {
		t.Fatal(err)
	}
	tx, err := e.S.Store.Writer().BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.ExecContext(ctx, `UPDATE asks SET state = 'answered', answer = 'second' WHERE id = ? AND state = 'open'`, k.ID)
	if err != nil {
		t.Fatal(err)
	}
	err = e.S.wonRace(ctx, tx, res, k, "answer")
	if !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "it is answered") {
		t.Errorf("wonRace = %v", err)
	}
	if got, _ := e.S.find(ctx, tx, k.ID); got.Answer != "first" {
		t.Errorf("answer = %q", got.Answer)
	}
	if err := e.S.wonRace(ctx, tx, res, Ask{ID: "NOPE", Ref: "A9"}, "answer"); !errors.Is(err, ErrNotFound) {
		t.Errorf("wonRace on a vanished ask = %v", err)
	}
}

func TestWaitingNeedsAnOpenPollAskSeenWithinTheLastMinute(t *testing.T) {
	s := Store{Now: func() time.Time { return t0 }}
	seen := func(ago time.Duration) *time.Time { at := t0.Add(-ago); return &at }
	for name, tc := range map[string]struct {
		ask  Ask
		want bool
	}{
		"polled just now": {Ask{State: "open", Mode: "poll", PollSeenAt: seen(0)}, true},
		"polled 60 s ago": {Ask{State: "open", Mode: "poll", PollSeenAt: seen(60 * time.Second)}, true},
		"polled 61 s ago": {Ask{State: "open", Mode: "poll", PollSeenAt: seen(61 * time.Second)}, false},
		"never polled":    {Ask{State: "open", Mode: "poll"}, false},
		"stop mode":       {Ask{State: "open", Mode: "stop", PollSeenAt: seen(0)}, false},
		"answered":        {Ask{State: "answered", Mode: "poll", PollSeenAt: seen(0)}, false},
		"withdrawn":       {Ask{State: "withdrawn", Mode: "poll", PollSeenAt: seen(0)}, false},
	} {
		if got := s.Waiting(tc.ask); got != tc.want {
			t.Errorf("%s: Waiting = %v, want %v", name, got, tc.want)
		}
	}
}

func TestTouchSetsPollSeenAtToTheClockAndAppendsOneEventWhenTheAskerStartsWaiting(t *testing.T) {
	e := newEnv(t)
	k := e.raise(t, New{Question: "q?", Mode: "poll"})
	before := e.counts(t)
	e.Clock.now = e.Clock.now.Add(5 * time.Minute)
	if err := e.S.Touch(ctx, k.ID); err != nil {
		t.Fatal(err)
	}
	got, err := e.S.Get(ctx, k.Ref)
	if err != nil {
		t.Fatal(err)
	}
	if got.PollSeenAt == nil || !got.PollSeenAt.Equal(e.Clock.now) {
		t.Errorf("poll_seen_at = %v, want %v", got.PollSeenAt, e.Clock.now)
	}
	if !e.S.Waiting(got) {
		t.Error("a poll ask just touched is not waiting")
	}
	typ, principal, summary := e.lastEvent(t)
	if typ != EventPolling || principal != "system:poll" || summary != "ask A1 asker waiting" {
		t.Errorf("last event = %q by %q %q, want ask_polling by system:poll %q", typ, principal, summary, "ask A1 asker waiting")
	}
	if after := e.counts(t); after != [3]int{before[0], before[1] + 1, before[2]} {
		t.Errorf("counts after Touch = %v, want one more event than %v and nothing else", after, before)
	}
	e.Clock.now = e.Clock.now.Add(61 * time.Second)
	if e.S.Waiting(got) {
		t.Error("a poll ask touched 61 s ago is still waiting")
	}
	if err := e.S.Touch(ctx, "01ARZ3NDEKTSV4RRFFQ69G5FAV"); err != nil {
		t.Errorf("Touch of an unknown id = %v, want nil", err)
	}
}

func TestTouchWritesAnEventOnlyWhenTheDisplayedWaitingStateChanges(t *testing.T) {
	e := newEnv(t)
	k := e.raise(t, New{Question: "q?", Mode: "poll"})
	events := func() int { return e.counts(t)[1] }
	touch := func(after time.Duration) int {
		t.Helper()
		e.Clock.now = e.Clock.now.Add(after)
		if err := e.S.Touch(ctx, k.ID); err != nil {
			t.Fatal(err)
		}
		return events()
	}
	n := events()
	for step, tc := range []struct {
		after time.Duration
		added int
	}{
		{time.Second, 1},      // first poll: not waiting before, waiting now
		{30 * time.Second, 0}, // a renewal of a poll that still counts as waiting
		{60 * time.Second, 0}, // the 60 s boundary still counts as waiting
		{61 * time.Second, 1}, // the asker had stopped waiting and starts again
		{time.Second, 0},
	} {
		got := touch(tc.after)
		if got != n+tc.added {
			t.Errorf("step %d: events = %d, want %d", step, got, n+tc.added)
		}
		n = got
	}
}

func TestTouchWritesNoEventForAStopAskOrAnAskThatIsNotOpen(t *testing.T) {
	e := newEnv(t)
	stop := e.raise(t, New{Question: "s?"})
	ended := e.raise(t, New{Question: "e?", Mode: "poll"})
	if _, err := e.S.Withdraw(ctx, me, "key:t", ended.Ref, ""); err != nil {
		t.Fatal(err)
	}
	before := e.counts(t)
	for _, id := range []string{stop.ID, ended.ID} {
		if err := e.S.Touch(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	if after := e.counts(t); after != before {
		t.Errorf("counts after touching a stop ask and a withdrawn ask = %v, want %v", after, before)
	}
}

func (e env) notifications(t *testing.T) (kinds []string) {
	t.Helper()
	rs, err := e.S.Store.Reader().QueryContext(ctx, `SELECT n.kind FROM notifications n JOIN events ev ON ev.id = n.event_id ORDER BY ev.n`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rs.Close() }()
	for rs.Next() {
		var k string
		if err := rs.Scan(&k); err != nil {
			t.Fatal(err)
		}
		kinds = append(kinds, k)
	}
	return kinds
}

func TestRaiseEnqueuesAnAskingNotificationForEachScopeAndAnswerEnqueuesNone(t *testing.T) {
	e := newEnv(t)
	e.S.Store.SetNotify(store.NotifyKinds)
	task := e.raise(t, New{Task: "aa-1", Question: "q1"})
	e.raise(t, New{Initiative: "aa", Question: "q2"})
	e.raise(t, New{Question: "q3"})
	want := []string{"asking", "asking", "asking"}
	if got := e.notifications(t); !reflect.DeepEqual(got, want) {
		t.Fatalf("notifications = %q, want %q", got, want)
	}
	if _, err := e.S.Answer(ctx, bob, "key:y", task.Ref, Reply{Answer: "yes", Channel: "api"}); err != nil {
		t.Fatal(err)
	}
	if got := e.notifications(t); !reflect.DeepEqual(got, want) {
		t.Fatalf("an answer changed the notifications to %q", got)
	}
}

func TestRaiseEnqueuesNothingWhenAskingIsOffOrARaiseIsRefused(t *testing.T) {
	e := newEnv(t)
	e.S.Store.SetNotify([]string{store.NotifyDone})
	e.raise(t, New{Question: "q"})
	e.S.Store.SetNotify(store.NotifyKinds)
	if _, err := e.S.Raise(ctx, me, "key:x", New{Task: "aa-99", Question: "q"}); err == nil {
		t.Fatal("an ask on an unknown task was raised")
	}
	if got := e.notifications(t); len(got) != 0 {
		t.Fatalf("notifications = %q", got)
	}
}

func TestNormalizeDefaultsTheLeaseActionToNoneAndKeepsTheOthers(t *testing.T) {
	for in, want := range map[string]string{"": "none", "none": "none", "keep": "keep", "stop": "stop"} {
		got, err := New{Question: "q", LeaseAction: in}.Normalize()
		if err != nil || got.LeaseAction != want {
			t.Errorf("lease action %q normalizes to %q, %v, want %q", in, got.LeaseAction, err, want)
		}
	}
}

func TestRaiseInWritesInTheCallersTransactionAndCommitsNothing(t *testing.T) {
	e := newEnv(t)
	tx, err := e.S.Store.Writer().BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	k, err := e.S.RaiseIn(ctx, tx, bob, "key:y", New{Question: "q", Task: "aa-1"})
	if err != nil || k.Ref != "A1" {
		t.Fatalf("RaiseIn = %+v, %v", k, err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if _, err := e.S.Get(ctx, "A1"); !errors.Is(err, ErrNotFound) {
		t.Errorf("the ask survived the caller's rollback: %v", err)
	}
	tx, err = e.S.Store.Writer().BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := e.S.RaiseIn(ctx, tx, bob, "key:y", New{Question: "q", LeaseAction: "pause"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("RaiseIn with a bad lease action = %v, want invalid", err)
	}
}
