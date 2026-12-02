package tasks

import (
	"sort"
	"strings"
	"testing"
	"time"
)

// TestInputsOfChangesWithEveryInputOfTheTaskDocumentAndOnlyThen: the stored state of a task's readiness inputs
// (InputsOf, which the server reads before and after a task document to know it was built on one state) differs
// after each change of a row the document is built from: a dependency added, a blocker closed, a dependent added,
// an ask opened, poll-marked, put in another mode and then answered, a blocker's title, a tag on its dependent, on
// itself and on its initiative, a lease on its dependent, a lease of its own started, its intent changed, renewed,
// expired and acknowledged, a resource of its lease added and changed, its holder's way back, the holder of its
// dependent's lease and that holder's kind, its description and its own status, and equal reads agree. It does not
// change for a row that is none of the task's: another task's ask, poll mark, dependency, tag or lease, the
// last_seen_at every write of an actor moves, or an actor no row of the document names.
func TestInputsOfChangesWithEveryInputOfTheTaskDocumentAndOnlyThen(t *testing.T) {
	e := newReadyEnv(t)
	other := mk(t, e.s, "aa", "other")
	third := mk(t, e.s, "aa", "third")
	read := func() string {
		t.Helper()
		got, err := e.s.InputsOf(ctx, e.subject.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	last := read()
	if again := read(); again != last {
		t.Fatalf("two reads with no write between differ: %q, %q", last, again)
	}
	changes := []struct {
		name  string
		write func()
	}{
		{"a dependency added", func() {
			if _, err := e.s.AddDep(ctx, who, "key:c", e.subject.Ref, other.Ref); err != nil {
				t.Fatal(err)
			}
		}},
		{"its blocker closed", func() {
			if _, err := e.s.Close(ctx, who, "key:c", other.Ref, "dropped"); err != nil {
				t.Fatal(err)
			}
		}},
		{"a dependent added", func() {
			if _, err := e.s.AddDep(ctx, who, "key:c", third.Ref, e.subject.Ref); err != nil {
				t.Fatal(err)
			}
		}},
		{"an ask opened", func() { e.ask(false, "open") }},
		{"the ask's poll mark set", func() { e.exec(`UPDATE asks SET poll_seen_at = ? WHERE task_id = ?`, at(time.Minute), e.subject.ID) }},
		{"the ask's mode changed", func() { e.exec(`UPDATE asks SET mode = 'poll' WHERE task_id = ?`, e.subject.ID) }},
		{"its blocker's title changed", func() { e.exec(`UPDATE tasks SET title = 'renamed' WHERE id = ?`, other.ID) }},
		{"a tag on its dependent", func() {
			if _, err := e.s.AddTag(ctx, who, "key:c", third.Ref, "infra"); err != nil {
				t.Fatal(err)
			}
		}},
		{"a tag on itself", func() {
			if _, err := e.s.AddTag(ctx, who, "key:c", e.subject.Ref, "infra"); err != nil {
				t.Fatal(err)
			}
		}},
		{"a tag on its initiative", func() {
			e.exec(`INSERT INTO initiative_tags (initiative_id, tag) VALUES (?, 'home')`, e.subject.InitiativeID)
		}},
		{"a lease taken on its dependent", func() {
			e.exec(`INSERT INTO leases (id, task_id, actor_id, intent, ttl_seconds, started_at, renewed_at, expires_at, state)
				VALUES ('lease-third', ?, ?, 'work', 3600, ?, ?, ?, 'live')`, third.ID, e.actor, at(0), at(0), at(time.Hour))
		}},
		{"a lease of its own", func() { e.lease("live", 0, time.Hour, false) }},
		{"its lease's intent changed", func() { e.exec(`UPDATE leases SET intent = 'other work' WHERE task_id = ?`, e.subject.ID) }},
		{"its lease renewed", func() {
			e.exec(`UPDATE leases SET renewed_at = ?, expires_at = ? WHERE task_id = ?`, at(time.Minute), at(2*time.Hour), e.subject.ID)
		}},
		{"a resource added to its lease", func() {
			e.exec(`INSERT INTO lease_resources (lease_id, resource) SELECT id, 'repo:a' FROM leases WHERE task_id = ?`, e.subject.ID)
		}},
		{"its lease's resource changed", func() {
			e.exec(`UPDATE lease_resources SET resource = 'repo:b' WHERE lease_id IN (SELECT id FROM leases WHERE task_id = ?)`, e.subject.ID)
		}},
		{"its lease holder's way back changed", func() { e.exec(`UPDATE actors SET way_back = 'mail me' WHERE id = ?`, e.actor) }},
		{"an ended lease on its dependent held by another actor", func() {
			e.exec(`INSERT INTO actors (id, handle, kind, first_seen_at, last_seen_at) VALUES ('actor-third', 'third@h', 'agent', 1, 1)`)
			e.exec(`INSERT INTO leases (id, task_id, actor_id, intent, ttl_seconds, started_at, renewed_at, expires_at, state, ended_at)
				VALUES ('lease-third-ended', ?, 'actor-third', 'work', 60, ?, ?, ?, 'ended', ?)`, third.ID, at(0), at(0), at(time.Minute), at(time.Second))
		}},
		{"its dependent's lease holder made an operator", func() { e.exec(`UPDATE actors SET kind = 'operator' WHERE id = 'actor-third'`) }},
		{"its lease expired", func() { e.exec(`UPDATE leases SET state = 'expired' WHERE task_id = ?`, e.subject.ID) }},
		{"its lease acknowledged", func() { e.exec(`UPDATE leases SET acked_at = ? WHERE task_id = ?`, at(3*time.Hour), e.subject.ID) }},
		{"its description changed", func() { e.exec(`UPDATE tasks SET description = 'more' WHERE id = ?`, e.subject.ID) }},
		{"the ask answered", func() { e.exec(`UPDATE asks SET state = 'answered' WHERE task_id = ?`, e.subject.ID) }},
		{"the ask's blocking flag set", func() { e.exec(`UPDATE asks SET blocking = ? WHERE task_id = ?`, 1, e.subject.ID) }},
		{"its dependent done", func() {
			if _, err := e.s.Done(ctx, who, "key:c", third.Ref, DoneOptions{}); err != nil {
				t.Fatal(err)
			}
		}},
		{"its own status done", func() {
			if _, err := e.s.Done(ctx, who, "key:c", e.subject.Ref, DoneOptions{}); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, c := range changes {
		c.write()
		if got := read(); got == last {
			t.Errorf("%s: the inputs read the same as before: %q", c.name, got)
		} else {
			last = got
		}
	}

	e.exec(`INSERT INTO asks (id, task_id, actor_id, question, blocking, state, created_at) VALUES ('ask-other', ?, ?, 'q', 0, 'open', ?)`,
		other.ID, e.actor, at(0))
	if _, err := e.s.AddDep(ctx, who, "key:c", third.Ref, other.Ref); err != nil {
		t.Fatal(err)
	}
	unrelated := mk(t, e.s, "aa", "unrelated")
	if _, err := e.s.AddTag(ctx, who, "key:c", unrelated.Ref, "infra"); err != nil {
		t.Fatal(err)
	}
	e.exec(`UPDATE asks SET poll_seen_at = ? WHERE task_id = ?`, at(time.Minute), other.ID)
	e.exec(`INSERT INTO leases (id, task_id, actor_id, intent, ttl_seconds, started_at, renewed_at, expires_at, state)
		VALUES ('lease-unrelated', ?, ?, 'work', 3600, ?, ?, ?, 'live')`, unrelated.ID, e.actor, at(0), at(0), at(time.Hour))
	e.exec(`UPDATE actors SET last_seen_at = ?`, at(time.Hour))
	e.exec(`INSERT INTO actors (id, handle, kind, first_seen_at, last_seen_at) VALUES ('actor-stranger', 'stranger@h', 'agent', 1, 1)`)
	e.exec(`UPDATE actors SET way_back = 'elsewhere', kind = 'operator' WHERE id = 'actor-stranger'`)
	if got := read(); got != last {
		t.Errorf("the ask, dependency, tag, poll mark and lease of other tasks, every actor's last_seen_at and an actor no row "+
			"of the document names changed the inputs: %q, was %q", got, last)
	}
}

// TestInputsOfReadsEveryColumnOfTheTaskAskAndLeaseRows: the columns InputsOf reads of the task, its asks and its
// leases are every column those tables have, and of the actors they name every column but last_seen_at, so a column the schema gains is read too (or this fails), and no
// column a task document is built from can be left out of the comparison by name.
func TestInputsOfReadsEveryColumnOfTheTaskAskAndLeaseRows(t *testing.T) {
	s := newStore(t)
	// of an actor every column but last_seen_at, which every write of it moves and no document shows
	actor := append([]string{"last_seen_at"}, actorInputColumns...)
	for table, cols := range map[string][]string{"tasks": taskInputColumns, "asks": askInputColumns, "leases": leaseInputColumns, "actors": actor} {
		rows, err := s.Store.Reader().QueryContext(ctx, `SELECT * FROM `+table+` LIMIT 0`)
		if err != nil {
			t.Fatal(err)
		}
		have, err := rows.Columns()
		_ = rows.Close()
		if err != nil {
			t.Fatal(err)
		}
		sort.Strings(have)
		want := append([]string{}, cols...)
		sort.Strings(want)
		if strings.Join(have, ",") != strings.Join(want, ",") {
			t.Errorf("%s: InputsOf reads %v, the table has %v", table, want, have)
		}
	}
}

// TestInputsOfReadsTheTablesWhoseWritesAreCounted: the tables InputsOf reads are exactly those whose every write
// migrations 00020_input_writes and 00021_actor_input_writes count on Postgres (of actors, every write that changes a
// column InputsOf reads) (internal/store
// TestMigration00020CountsEveryWriteToATaskDocumentsInputsByAnyOtherTransaction holds the triggers to the same list),
// so a table the document comes to be built from cannot be written mid-read, changed and changed back, unseen.
func TestInputsOfReadsTheTablesWhoseWritesAreCounted(t *testing.T) {
	seen := map[string]bool{}
	fields := strings.Fields(inputsSQL)
	for i, f := range fields[:len(fields)-1] {
		if f == "FROM" || f == "JOIN" {
			seen[strings.TrimRight(fields[i+1], "),")] = true
		}
	}
	// the CTEs read by name are no tables
	for _, cte := range []string{"subject", "linked", "shown", "named"} {
		delete(seen, cte)
	}
	var got []string
	for name := range seen {
		got = append(got, name)
	}
	sort.Strings(got)
	want := []string{"actors", "asks", "initiative_tags", "lease_resources", "leases", "task_deps", "task_tags", "tasks"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("InputsOf reads %v, want the tables whose writes 00020_input_writes and 00021_actor_input_writes count, %v", got, want)
	}
}

// TestInputsOfFramesEveryFieldAndRowSoNoTwoStatesReadTheSame: two stored states that differ only in where one
// field or row ends read as different inputs, whatever delimiter the old joined text used ('|', ';', ' ', a leading
// 'v' or 'n'), and a NULL differs from the empty string. The finding's case is text moved between an ask's
// question and details; of the same rule are the same move across another pair of columns, a NULL answer made
// empty, an ask's text that spells a following row, two tags against one tag that spells both, and a tag that
// spells a lease holder's row.
func TestInputsOfFramesEveryFieldAndRowSoNoTwoStatesReadTheSame(t *testing.T) {
	e := newReadyEnv(t)
	e.exec(`INSERT INTO asks (id, task_id, actor_id, question, details, blocking, state, created_at)
		VALUES ('ask-f', ?, ?, 'x', '', 0, 'open', ?)`, e.subject.ID, e.actor, at(0))
	read := func() string {
		t.Helper()
		got, err := e.s.InputsOf(ctx, e.subject.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	// each state is written over the last, and read back: no two of the states may read the same.
	states := []struct{ name, sql string }{
		{"question and details, the split after x", `UPDATE asks SET question = 'x|vy', details = 'z' WHERE id = 'ask-f'`},
		{"question and details, the split after y", `UPDATE asks SET question = 'x', details = 'y|vz' WHERE id = 'ask-f'`},
		{"all in the question", `UPDATE asks SET question = 'x|vy|vz', details = '' WHERE id = 'ask-f'`},
		{"all in the details", `UPDATE asks SET question = '', details = 'x|vy|vz' WHERE id = 'ask-f'`},
		{"an answer NULL", `UPDATE asks SET question = 'q', details = 'd', answer = NULL WHERE id = 'ask-f'`},
		{"an answer the empty string", `UPDATE asks SET answer = '' WHERE id = 'ask-f'`},
		{"an answer the text n", `UPDATE asks SET answer = 'n' WHERE id = 'ask-f'`},
		{"details spelling a following row", `UPDATE asks SET answer = NULL, details = 'a;lease l 0:' WHERE id = 'ask-f'`},
		{"details plain", `UPDATE asks SET details = 'a' WHERE id = 'ask-f'`},
		{"one tag spelling two", `INSERT INTO task_tags (task_id, tag) VALUES ('` + e.subject.ID + `', 'a;tag ` + e.subject.ID + ` 1:b')`},
		{"two tags", `DELETE FROM task_tags; INSERT INTO task_tags (task_id, tag) VALUES ('` + e.subject.ID + `', 'a'), ('` + e.subject.ID + `', 'b')`},
	}
	seen := map[string]string{read(): "the start"}
	for _, c := range states {
		for _, q := range strings.Split(c.sql, "; ") {
			e.exec(q)
		}
		got := read()
		if was, dup := seen[got]; dup {
			t.Errorf("%s reads the same inputs as %s: %q", c.name, was, got)
		}
		seen[got] = c.name
	}
}
