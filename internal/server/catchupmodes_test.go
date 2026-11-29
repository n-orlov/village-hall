package server

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/n-orlov/village-hall/internal/store"
)

// modeBoard is a board with one initiative and one task, aa-1, that nobody
// leases, so a note on it concerns claude@host only when it mentions it.
func modeBoard(t *testing.T) *keyServer {
	t.Helper()
	s := newKeyServer(t)
	s.send(http.MethodPost, "/api/v1/initiatives", `{"slug":"aa","title":"t"}`, "nik@phone")
	s.send(http.MethodPost, "/api/v1/tasks", `{"initiative":"aa","title":"t"}`, "nik@phone")
	return s
}

// post writes a note as nik@phone and returns its ref.
func (s *keyServer) post(t *testing.T, body string) string {
	t.Helper()
	rec := s.send(http.MethodPost, "/api/v1/notes", body, "nik@phone")
	if rec.Code != http.StatusCreated {
		t.Fatalf("note %s: %d %s", body, rec.Code, rec.Body)
	}
	return decode(t, rec)["ref"].(string)
}

// age rewrites the creation time of the note ref to d before now, as a note
// whose id is newer than the time it was created has one.
func (s *keyServer) age(t *testing.T, ref string, d time.Duration) {
	t.Helper()
	n, err := strconv.ParseInt(ref[1:], 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	q := s.st.Dialect().Rebind(`UPDATE notes SET created_at = ? WHERE n = ?`)
	if _, err := s.st.Writer().ExecContext(context.Background(), q, store.EncodeTime(time.Now().Add(-d)), n); err != nil {
		t.Fatal(err)
	}
}

// notesCursor is the ref of the note the notes cursor of claude@host sits on, "" when
// it has none.
func (s *keyServer) notesCursor(t *testing.T) string {
	t.Helper()
	var n sql.NullInt64
	err := s.st.Writer().QueryRowContext(context.Background(), s.st.Dialect().Rebind(
		`SELECT o.n FROM cursors c JOIN actors a ON a.id = c.actor_id JOIN notes o ON o.id = c.position WHERE a.handle = ? AND c.stream = 'notes'`),
		"claude@host").Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	return "N" + strconv.FormatInt(n.Int64, 10)
}

// catchupEvents counts the catchup events of claude@host.
func (s *keyServer) catchupEvents(t *testing.T) int {
	t.Helper()
	var n int
	if err := s.st.Writer().QueryRowContext(context.Background(), s.st.Dialect().Rebind(
		`SELECT COUNT(*) FROM events e JOIN actors a ON a.id = e.actor_id WHERE e.type = 'catchup' AND a.handle = ?`), "claude@host").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (s *keyServer) catchup(t *testing.T, body string) (notes []string, more float64, answers int) {
	t.Helper()
	doc := decode(t, s.send(http.MethodPost, "/api/v1/catchup", body, "claude@host"))
	return noteSummaries(t, doc), doc["notes_more"].(float64), len(doc["answers"].([]any))
}

// An all call straight after a default call that returned nothing returns the
// notes still after the cursor that its read reaches, and none when there are
// none: with no cursor that is the notes of the last 24 hours, so notes that are
// all older leave both calls empty, and neither call writes.
func TestAnAllCallAfterAnEmptyDefaultOneReturnsOnlyWhatItsReadReaches(t *testing.T) {
	t.Parallel()
	t.Run("no cursor, every note older than the window", func(t *testing.T) {
		t.Parallel()
		s := modeBoard(t)
		s.age(t, s.post(t, `{"summary":"old other","task":"aa-1"}`), 48*time.Hour)
		s.age(t, s.post(t, `{"summary":"old broadcast"}`), 25*time.Hour)
		for _, body := range []string{`{}`, `{"all":true}`, `{"all":true}`} {
			if ns, more, _ := s.catchup(t, body); len(ns) != 0 || more != 0 {
				t.Errorf("%s = %v (%v more), want no note: every note is older than 24 hours", body, ns, more)
			}
		}
		if c, n := s.notesCursor(t), s.catchupEvents(t); c != "" || n != 0 {
			t.Errorf("cursor %q and %d catchup events, want neither: no call returned anything", c, n)
		}
	})
	t.Run("no cursor, old and recent notes", func(t *testing.T) {
		t.Parallel()
		s := modeBoard(t)
		s.age(t, s.post(t, `{"summary":"old other","task":"aa-1"}`), 48*time.Hour)
		s.post(t, `{"summary":"recent other","task":"aa-1"}`)
		if ns, _, _ := s.catchup(t, `{}`); len(ns) != 0 {
			t.Fatalf("default = %v, want no note", ns)
		}
		if ns, more, _ := s.catchup(t, `{"all":true}`); !sameSummaries(ns, "recent other") || more != 0 {
			t.Errorf("all after the empty default = %v (%v more), want only the note of the window", ns, more)
		}
	})
	t.Run("cursor on the newest note", func(t *testing.T) {
		t.Parallel()
		s := modeBoard(t)
		s.post(t, `{"summary":"broadcast"}`)
		s.catchup(t, `{}`)
		before := s.notesCursor(t)
		for _, body := range []string{`{}`, `{"all":true}`} {
			if ns, more, _ := s.catchup(t, body); len(ns) != 0 || more != 0 {
				t.Errorf("%s = %v (%v more), want no note after the cursor", body, ns, more)
			}
		}
		if c := s.notesCursor(t); c != before || before == "" {
			t.Errorf("cursor %q, want it left on %q", c, before)
		}
	})
}

// An all call that returns an answer and no note appends its catchup event and
// moves no cursor and creates none, so the notes after the cursor are still
// there for the next call; a default call with the same answer moves it.
func TestAnAnswerAloneMovesTheCursorInTheDefaultModeOnly(t *testing.T) {
	t.Parallel()
	answered := func(t *testing.T, s *keyServer) {
		t.Helper()
		s.send(http.MethodPost, "/api/v1/asks", `{"question":"which?","mode":"poll"}`, "claude@host")
		if rec := s.send(http.MethodPost, "/api/v1/asks/A1/answer", `{"answer":"this one"}`, "nik@phone"); rec.Code != http.StatusOK {
			t.Fatalf("answer: %d %s", rec.Code, rec.Body)
		}
	}
	t.Run("all, no cursor, only an old note", func(t *testing.T) {
		t.Parallel()
		s := modeBoard(t)
		old := s.post(t, `{"summary":"old other","task":"aa-1"}`)
		s.age(t, old, 30*time.Hour)
		answered(t, s)
		if ns, more, as := s.catchup(t, `{"all":true}`); len(ns) != 0 || more != 0 || as != 1 {
			t.Fatalf("all = %v (%v more), %d answers, want the answer alone", ns, more, as)
		}
		if c, n := s.notesCursor(t), s.catchupEvents(t); c != "" || n != 1 {
			t.Errorf("cursor %q and %d catchup events, want no cursor and one event", c, n)
		}
	})
	t.Run("all, cursor set", func(t *testing.T) {
		t.Parallel()
		s := modeBoard(t)
		s.post(t, `{"summary":"broadcast"}`)
		s.catchup(t, `{}`)
		before := s.notesCursor(t)
		answered(t, s)
		if ns, _, as := s.catchup(t, `{"all":true}`); len(ns) != 0 || as != 1 {
			t.Fatalf("all = %v, %d answers, want the answer alone", ns, as)
		}
		if c, n := s.notesCursor(t), s.catchupEvents(t); c != before || before == "" || n != 2 {
			t.Errorf("cursor %q and %d catchup events after an answer-alone all call, want it left on %q and 2 events", c, n, before)
		}
		s.post(t, `{"summary":"later other","task":"aa-1"}`)
		s.age(t, s.post(t, `{"summary":"aged other","task":"aa-1"}`), 72*time.Hour)
		if ns, _, _ := s.catchup(t, `{"all":true}`); !sameSummaries(ns, "later other", "aged other") {
			t.Errorf("next all = %v, want both notes after the unmoved cursor (a cursor has no age bound)", ns)
		}
	})
	t.Run("all then all, no cursor, a note posted between", func(t *testing.T) {
		t.Parallel()
		s := modeBoard(t)
		answered(t, s)
		if ns, _, as := s.catchup(t, `{"all":true}`); len(ns) != 0 || as != 1 {
			t.Fatalf("all before any note = %v, %d answers, want the answer alone", ns, as)
		}
		s.post(t, `{"summary":"recent other","task":"aa-1"}`)
		if ns, _, _ := s.catchup(t, `{"all":true}`); !sameSummaries(ns, "recent other") {
			t.Errorf("all after an answer-alone all call = %v, want the recent note: no cursor was created", ns)
		}
	})
	t.Run("default, no cursor", func(t *testing.T) {
		t.Parallel()
		s := modeBoard(t)
		other := s.post(t, `{"summary":"other","task":"aa-1"}`)
		answered(t, s)
		if ns, _, as := s.catchup(t, `{}`); len(ns) != 0 || as != 1 {
			t.Fatalf("default = %v, %d answers, want the answer alone", ns, as)
		}
		if c := s.notesCursor(t); c != other {
			t.Errorf("cursor %q after an answer-alone default call, want the newest note %s", c, other)
		}
	})
}

// Ids need not follow creation time. An all call that creates the cursor puts it
// on the last note of the window, so a note older than the window whose id sorts
// after it is after the cursor, and the next call, now reading after a cursor
// with no age bound, returns it when its mode selects it. A default call moves
// the cursor to the newest note and passes such a note.
func TestACursorAnAllCallCreatesLeavesAnOlderNoteWithANewerIDAfterIt(t *testing.T) {
	t.Parallel()
	for _, next := range []string{`{"all":true}`, `{}`} {
		s := modeBoard(t)
		recent := s.post(t, `{"summary":"recent"}`)
		s.age(t, s.post(t, `{"summary":"old broadcast"}`), 48*time.Hour)
		if ns, more, _ := s.catchup(t, `{"all":true}`); !sameSummaries(ns, "recent") || more != 0 {
			t.Fatalf("all = %v (%v more), want only the note of the window", ns, more)
		}
		if c := s.notesCursor(t); c != recent {
			t.Fatalf("cursor %q, want the last note returned %s", c, recent)
		}
		if ns, _, _ := s.catchup(t, next); !sameSummaries(ns, "old broadcast") {
			t.Errorf("%s after it = %v, want the old note with the newer id", next, ns)
		}
	}
	s := modeBoard(t)
	s.post(t, `{"summary":"recent"}`)
	old := s.post(t, `{"summary":"old broadcast"}`)
	s.age(t, old, 48*time.Hour)
	if ns, more, _ := s.catchup(t, `{}`); !sameSummaries(ns, "recent") || more != 0 {
		t.Fatalf("default = %v (%v more), want only the note of the window", ns, more)
	}
	if c := s.notesCursor(t); c != old {
		t.Errorf("default cursor %q, want the newest note %s", c, old)
	}
	if ns, _, _ := s.catchup(t, `{"all":true}`); len(ns) != 0 {
		t.Errorf("all after the default call = %v, want none", ns)
	}
}
