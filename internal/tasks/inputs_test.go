package tasks

import "testing"

// TestInputsOfChangesWithEveryInputOfTheTaskDocumentAndOnlyThen: the stored state of a task's readiness inputs
// (InputsOf, which the server reads before and after a task document to know it was built on one state) differs
// after each change of an input the document judges ready, blocked and attention by: a dependency added, a
// blocker closed, a dependent added, an ask opened and then answered, the task's own status, and equal reads
// agree. It does not change for a row that is none of the task's: another task's ask or dependency.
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
	if got := read(); got != last {
		t.Errorf("the ask and the dependency of other tasks changed the inputs: %q, was %q", got, last)
	}
}
