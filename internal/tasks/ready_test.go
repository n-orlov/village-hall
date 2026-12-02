package tasks

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/n-orlov/village-hall/internal/store"
)

// readyEnv is a store of one leg (the readiness cases run on SQLite and Postgres) with one task, aa-1, the subject of a readiness case, and writers for the rows that decide it.
type readyEnv struct {
	t       *testing.T
	s       Store
	subject Task
	actor   string
	rows    int
}

func newReadyEnv(t *testing.T, leg string) *readyEnv {
	t.Helper()
	s := newStoreOn(t, leg)
	initiative(t, s, "aa")
	e := &readyEnv{t: t, s: s, subject: mk(t, s, "aa", "subject")}
	if err := s.Store.Reader().QueryRowContext(ctx, `SELECT id FROM actors LIMIT 1`).Scan(&e.actor); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *readyEnv) exec(query string, args ...any) {
	e.t.Helper()
	if _, err := e.s.Store.Writer().ExecContext(ctx, e.s.Store.Dialect().Rebind(query), args...); err != nil {
		e.t.Fatal(err)
	}
}

// at is the stored form of the instant d after t0, the first tick of the store's clock.
func at(d time.Duration) int64 { return store.EncodeTime(t0.Add(d)) }

// lease writes a lease of the subject. ids sort in the order the rows are written, so a later row is a larger id.
func (e *readyEnv) lease(state string, started, expires time.Duration, acked bool) {
	e.t.Helper()
	e.rows++
	var ackedAt, endedAt any
	if acked {
		ackedAt = at(expires)
	}
	if state == "ended" {
		endedAt = at(expires)
	}
	e.exec(`INSERT INTO leases (id, task_id, actor_id, intent, ttl_seconds, started_at, renewed_at, expires_at, state, ended_at, acked_at)
		VALUES (?, ?, ?, 'work', 3600, ?, ?, ?, ?, ?, ?)`,
		fmt.Sprintf("lease-%02d", e.rows), e.subject.ID, e.actor, at(started), at(started), at(expires), state, endedAt, ackedAt)
}

func (e *readyEnv) ask(blocking bool, state string) {
	e.t.Helper()
	e.rows++
	e.exec(`INSERT INTO asks (id, task_id, actor_id, question, blocking, state, created_at) VALUES (?, ?, ?, 'which?', ?, ?, ?)`,
		fmt.Sprintf("ask-%02d", e.rows), e.subject.ID, e.actor, blocking, state, at(0))
}

// blocker adds a task the subject waits for, moved to the status given.
func (e *readyEnv) blocker(status string) {
	e.t.Helper()
	b := mk(e.t, e.s, "aa", "blocker "+status)
	if _, err := e.s.AddDep(ctx, who, "key:c", e.subject.Ref, b.Ref); err != nil {
		e.t.Fatal(err)
	}
	var err error
	switch status {
	case "done":
		_, err = e.s.Done(ctx, who, "key:c", b.Ref, DoneOptions{})
	case "closed":
		_, err = e.s.Close(ctx, who, "key:c", b.Ref, "dropped")
	}
	if err != nil {
		e.t.Fatal(err)
	}
}

// verdict reports whether the subject is in the ready list, and checks that the count, the not-ready list and the
// not-ready count agree with the list.
func (e *readyEnv) verdict() bool {
	e.t.Helper()
	in := func(q Query) bool {
		page, err := e.s.List(ctx, q)
		if err != nil {
			e.t.Fatal(err)
		}
		n, err := e.s.Count(ctx, q)
		if err != nil {
			e.t.Fatal(err)
		}
		if n != len(page.Items) {
			e.t.Errorf("count %d != list length %d (%s)", n, len(page.Items), refs(page))
		}
		return strings.Contains(","+refs(page)+",", ","+e.subject.Ref+",")
	}
	ready := in(Query{Status: StatusAll, Ready: yes()})
	notReady := in(Query{Status: StatusAll, Ready: no()})
	if ready == notReady {
		e.t.Errorf("subject is in both or neither of the ready and not-ready lists (ready=%v, not ready=%v)", ready, notReady)
	}
	return ready
}

func TestReadyCases(t *testing.T) {
	hour := time.Hour
	for _, c := range []struct {
		name  string
		setup func(e *readyEnv)
		ready bool
	}{
		{"a task nothing holds up is ready", func(*readyEnv) {}, true},
		{"a live lease is not ready", func(e *readyEnv) { e.lease("live", -hour, 24*hour, false) }, false},
		{"an expired unacknowledged lease is not ready", func(e *readyEnv) { e.lease("expired", -2*hour, -hour, false) }, false},
		{"an expired acknowledged lease is ready again", func(e *readyEnv) { e.lease("expired", -2*hour, -hour, true) }, true},
		{"an open blocking ask is not ready", func(e *readyEnv) { e.ask(true, "open") }, false},
		{"an open non-blocking ask is not ready", func(e *readyEnv) { e.ask(false, "open") }, false},
		{"an answered ask is ready", func(e *readyEnv) { e.ask(true, "answered") }, true},
		{"a withdrawn ask is ready", func(e *readyEnv) { e.ask(false, "withdrawn") }, true},
		{"a done blocker is ready", func(e *readyEnv) { e.blocker("done") }, true},
		{"a closed blocker is ready", func(e *readyEnv) { e.blocker("closed") }, true},
		{"an open blocker is not ready", func(e *readyEnv) { e.blocker("open") }, false},
		{"an ended lease is ready", func(e *readyEnv) { e.lease("ended", -2*hour, -hour, false) }, true},
		// A live lease past its deadline is expired in effect, written or not (rewritten from "a live lease that has
		// run out is not held by it", which asserted ready: it no longer holds the task, and it strands it).
		{"a live lease that has run out is stranded in effect, so not ready", func(e *readyEnv) { e.lease("live", -2*hour, -hour, false) }, false},
		{"a live lease that has run out and was acknowledged is ready", func(e *readyEnv) { e.lease("live", -2*hour, -hour, true) }, true},
		{"a live lease that has run out, then a later ended lease, is ready", func(e *readyEnv) {
			e.lease("live", -3*hour, -2*hour, false)
			e.lease("ended", -hour, -30*time.Minute, false)
		}, true},
		{"a live lease that has run out, then a later live lease in time, is held", func(e *readyEnv) {
			e.lease("live", -3*hour, -2*hour, false)
			e.lease("live", -hour, 24*hour, false)
		}, false},
		{"a live lease that has run out, then a later one that ran out too, is not ready", func(e *readyEnv) {
			e.lease("live", -3*hour, -2*hour, false)
			e.lease("live", -2*hour, -hour, false)
		}, false},
		{"an older live lease that has run out behind a newer acknowledged expired one is ready", func(e *readyEnv) {
			e.lease("live", -3*hour, -2*hour, false)
			e.lease("expired", -2*hour, -hour, true)
		}, true},
		// The newest lease decides, by started_at and then by id, as attention.Store.Reasons does.
		{"an expired lease followed by a later live lease is not ready", func(e *readyEnv) {
			e.lease("expired", -3*hour, -2*hour, true)
			e.lease("live", -hour, 24*hour, false)
		}, false},
		{"an expired unacknowledged lease followed by a later ended lease is ready", func(e *readyEnv) {
			e.lease("expired", -3*hour, -2*hour, false)
			e.lease("ended", -hour, -30*time.Minute, false)
		}, true},
		{"an older ended lease behind a newer expired unacknowledged one is not ready", func(e *readyEnv) {
			e.lease("ended", -3*hour, -2*hour, false)
			e.lease("expired", -hour, -30*time.Minute, false)
		}, false},
		{"an expired unacknowledged lease tied on started_at with a larger-id ended lease is ready", func(e *readyEnv) {
			e.lease("expired", -2*hour, -hour, false)
			e.lease("ended", -2*hour, -hour, false)
		}, true},
		{"an expired unacknowledged lease tied on started_at with a smaller-id ended lease is not ready", func(e *readyEnv) {
			e.lease("ended", -2*hour, -hour, false)
			e.lease("expired", -2*hour, -hour, false)
		}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			eachLeg(t, func(t *testing.T, leg string) {
				e := newReadyEnv(t, leg)
				c.setup(e)
				if got := e.verdict(); got != c.ready {
					t.Errorf("ready = %v, want %v", got, c.ready)
				}
			})
		})
	}
}

func TestReadyKeepsOnlyOpenWorkTasks(t *testing.T) {
	for _, c := range []struct {
		name  string
		setup func(t *testing.T, e *readyEnv)
	}{
		{"a watch task is not ready", func(t *testing.T, e *readyEnv) {
			cadence := int64(60)
			w, err := e.s.Create(ctx, who, "key:c", New{Initiative: "aa", Title: "watch", Kind: "watch", CadenceSeconds: &cadence})
			if err != nil {
				t.Fatal(err)
			}
			e.subject = w
		}},
		{"a done task is not ready", func(t *testing.T, e *readyEnv) {
			if _, err := e.s.Done(ctx, who, "key:c", e.subject.Ref, DoneOptions{}); err != nil {
				t.Fatal(err)
			}
		}},
		{"a closed task is not ready", func(t *testing.T, e *readyEnv) {
			if _, err := e.s.Close(ctx, who, "key:c", e.subject.Ref, "dropped"); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			eachLeg(t, func(t *testing.T, leg string) {
				e := newReadyEnv(t, leg)
				c.setup(t, e)
				if e.verdict() {
					t.Error("ready, want not ready")
				}
			})
		})
	}
}

// The list and the count read the one condition, so a query that also narrows by initiative or text agrees too.
func TestReadyCountAgreesWithTheListAcrossTheTasksOfAnInitiative(t *testing.T) {
	eachLeg(t, readyCountAgreesWithTheList)
}

func readyCountAgreesWithTheList(t *testing.T, leg string) {
	e := newReadyEnv(t, leg)
	e.lease("live", -time.Hour, 24*time.Hour, false)
	free := mk(t, e.s, "aa", "free")
	q := Query{Ready: yes(), Initiatives: []string{"aa"}}
	page, err := e.s.List(ctx, q)
	if err != nil || refs(page) != free.Ref {
		t.Fatalf("ready = %q, %v, want %q", refs(page), err, free.Ref)
	}
	if n, err := e.s.Count(ctx, q); err != nil || n != 1 {
		t.Errorf("count = %d, %v, want 1", n, err)
	}
	if n, err := e.s.Count(ctx, Query{Ready: no()}); err != nil || n != 1 {
		t.Errorf("not ready count = %d, %v, want 1", n, err)
	}
}
