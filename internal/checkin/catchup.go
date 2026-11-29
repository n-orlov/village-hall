package checkin

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/n-orlov/village-hall/internal/asks"
	"github.com/n-orlov/village-hall/internal/audit"
	"github.com/n-orlov/village-hall/internal/cursors"
	"github.com/n-orlov/village-hall/internal/notes"
)

const (
	// EventCatchup is the event a catch-up that returned something appends. Its
	// data records where the answers of that catch-up ended (answers_through, an
	// event number), which is where the next one starts.
	EventCatchup = "catchup"
	// CatchupNotesLimit is the most notes one catch-up acknowledges.
	CatchupNotesLimit = 100
)

// CatchupResult is what a catch-up answers: the notes that concern the actor
// after its notes cursor that it acknowledged (summaries, oldest first, at most
// CatchupNotesLimit), how many more there are, and the answers to the actor's
// asks since its previous catch-up, oldest first. Neither list is nil.
type CatchupResult struct {
	Notes     []notes.Note
	NotesMore int
	Answers   []asks.Ask
	// Ack is the note the catch-up moves the notes cursor to, "" when it
	// moves none.
	Ack string
}

// ackTarget is the note the notes cursor moves to after a read that returned
// r.Notes, from cursor, when newest was the newest note before it began: the
// last note returned while more that concern the actor remain after it, else
// the newest note that existed (or the last returned, if a later one was
// posted meanwhile), which passes the notes that do not concern the actor and
// none that does. In all mode every note is returned whether or not it
// concerns the actor, so nothing is passed unread and the target is only ever
// the last note returned, "" when none was. It is "" when that is where the
// cursor already is.
func ackTarget(r CatchupResult, cursor, newest string, all bool) string {
	if all {
		if n := len(r.Notes); n > 0 && r.Notes[n-1].ID > cursor {
			return r.Notes[n-1].ID
		}
		return ""
	}
	target := newest
	if n := len(r.Notes); n > 0 {
		last := r.Notes[n-1].ID
		if r.NotesMore > 0 || last > newest {
			target = last
		}
	}
	if target <= cursor {
		return ""
	}
	return target
}

// Catchup reads what the actor missed (SPEC 8.4): the notes that concern it
// (the rule of Check, SPEC 6.5) after its notes cursor (those of the last
// NotesWindow when it has none), which it acknowledges by moving the cursor to
// the last one returned, or, when no note that concerns it is left after those,
// to the newest note that existed when the read began (so the notes that did not
// concern it are passed, and never one that does), and the answers to its asks given since its previous catch-up (in the last
// AnswerWindow when it never caught up). The cursor move and the catchup event
// are one transaction, so a failure leaves the cursor where it was. A catch-up
// that returns nothing writes nothing. The request needs Cursors, Notes, Leases
// and Asks.
//
// With all, the notes are every note after the cursor (those of the last
// NotesWindow when there is none) whether or not it concerns the actor, oldest
// first and at most CatchupNotesLimit; the cursor moves to the last one
// returned and NotesMore counts the notes after it; when none is returned (an
// answer alone) the catchup event is recorded and the cursor is neither moved
// nor created. The answers are the same with and without all.
func (s Store) Catchup(ctx context.Context, actor audit.Actor, principal string, all bool) (CatchupResult, error) {
	out, through, err := s.unread(ctx, actor.Handle, all)
	if err != nil {
		return CatchupResult{}, err
	}
	if len(out.Notes) == 0 && len(out.Answers) == 0 {
		return out, nil
	}
	return out, s.record(ctx, actor, principal, out, through)
}

// unread reads what the actor with this handle missed, and the number of the
// newest event it was read up to. It writes nothing.
func (s Store) unread(ctx context.Context, handle string, all bool) (CatchupResult, int64, error) {
	cursor, err := s.Cursors.Get(ctx, handle, cursors.StreamNotes)
	if err != nil {
		return CatchupResult{}, 0, err
	}
	newest, err := s.Notes.Newest(ctx)
	if err != nil {
		return CatchupResult{}, 0, err
	}
	out := CatchupResult{}
	if out.Notes, out.NotesMore, err = s.notesFor(ctx, handle, cursor, all); err != nil {
		return CatchupResult{}, 0, err
	}
	out.Ack = ackTarget(out, cursor, newest, all)
	through, err := s.answeredThrough(ctx)
	if err != nil {
		return CatchupResult{}, 0, err
	}
	out.Answers, err = s.answers(ctx, handle, through)
	return out, through, err
}

// notesFor reads the notes of a catch-up after cursor: those that concern the
// actor with this handle, or every one when all is set.
func (s Store) notesFor(ctx context.Context, handle, cursor string, all bool) ([]notes.Note, int, error) {
	if all {
		return s.Notes.After(ctx, cursor, s.notesStart(cursor), CatchupNotesLimit)
	}
	live, err := s.Leases.Live(ctx)
	if err != nil {
		return nil, 0, err
	}
	return s.Notes.Concerning(ctx, s.concernOf(handle, cursor, live), CatchupNotesLimit)
}

// answeredThrough is the number of the newest event, read before the answers
// so that every answer up to it is delivered now and none is skipped later.
func (s Store) answeredThrough(ctx context.Context) (int64, error) {
	var n int64
	err := s.Cursors.Store.ReaderFor(ctx).QueryRowContext(ctx, `SELECT COALESCE(MAX(n), 0) FROM events`).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("read newest event: %w", err)
	}
	return n, nil
}

// answers lists the answers to the actor's asks that its previous catch-up did
// not deliver, up to the event number through.
func (s Store) answers(ctx context.Context, handle string, through int64) ([]asks.Ask, error) {
	after, found, err := s.previousCatchup(ctx, handle)
	if err != nil {
		return nil, err
	}
	if found {
		return s.Asks.AnsweredBetween(ctx, handle, after, through)
	}
	return s.Asks.AnsweredSince(ctx, handle, s.now().Add(-AnswerWindow), through)
}

// previousCatchup returns the answers_through of the actor's latest catchup
// event, and false when it never caught up.
func (s Store) previousCatchup(ctx context.Context, handle string) (int64, bool, error) {
	d := s.Cursors.Store.Dialect()
	var data string
	err := s.Cursors.Store.ReaderFor(ctx).QueryRowContext(ctx, d.Rebind(
		`SELECT e.data FROM events e JOIN actors a ON a.id = e.actor_id WHERE e.type = ? AND a.handle = ? ORDER BY e.n DESC LIMIT 1`),
		EventCatchup, handle).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("read previous catch-up: %w", err)
	}
	var marker struct {
		Through int64 `json:"answers_through"`
	}
	if err := json.Unmarshal([]byte(data), &marker); err != nil {
		return 0, false, fmt.Errorf("read previous catch-up: %w", err)
	}
	return marker.Through, true, nil
}

// record moves the notes cursor to r.Ack, when it has one, and appends
// its catchup event, in one transaction.
func (s Store) record(ctx context.Context, actor audit.Actor, principal string, r CatchupResult, through int64) error {
	tx, err := s.Cursors.Store.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	if err := s.recordIn(ctx, tx.Tx, actor, principal, r, through); err != nil {
		_ = tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

func (s Store) recordIn(ctx context.Context, tx *sql.Tx, actor audit.Actor, principal string, r CatchupResult, through int64) error {
	if r.Ack != "" {
		if err := s.Cursors.AckIn(ctx, tx, actor, cursors.StreamNotes, r.Ack); err != nil {
			return err
		}
	}
	return audit.Append(ctx, tx, s.Cursors.Store.Dialect(), actor, s.now(), audit.Event{
		Principal: principal, Type: EventCatchup,
		Summary: fmt.Sprintf("catch-up: %d notes, %d answers", len(r.Notes), len(r.Answers)),
		Data:    map[string]any{"notes": len(r.Notes), "answers": len(r.Answers), "answers_through": through},
	})
}
