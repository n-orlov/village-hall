package notes

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/n-orlov/village-hall/internal/store"
)

// Concern selects the notes that concern an actor (SPEC 6.5): a note on one of
// Tasks (refs or ULIDs) or TaskIDs (ULIDs the caller already holds, which cost
// no lookup), on one of Resources, one mentioning Handle, or a broadcast, among
// those after the note After (a ULID; empty for all) and created at or after
// NotBefore (the zero time for no lower bound).
type Concern struct {
	Handle    string
	Tasks     []string
	TaskIDs   []string
	Resources []string
	After     string
	NotBefore time.Time
}

// Concerning returns the first limit notes that concern c, oldest first and
// without bodies, and how many more there are after them. A task that names
// nothing is ErrNotFound.
func (s Store) Concerning(ctx context.Context, c Concern, limit int) ([]Note, int, error) {
	parts, err := s.concernParts(ctx, c)
	if err != nil {
		return nil, 0, err
	}
	items, err := s.rows(ctx, parts.filter(), limit, false)
	if err != nil {
		return nil, 0, err
	}
	total, err := s.countConcerning(ctx, parts)
	if err != nil {
		return nil, 0, err
	}
	return items, total - len(items), nil
}

// countConcerning counts the notes the parts select. The OR of the four reasons
// is a table scan for the database (a note's mentions cannot be searched through
// an index), and a check-in made it on every call, so each reason is counted
// through its own index instead, as the branches of one compound select that
// never overlap: the broadcasts, and for each other reason the notes that are no
// broadcast and no note of the reasons before it. The branches run through
// covering indexes, so none reads the table (migration 00011).
func (s Store) countConcerning(ctx context.Context, p concernParts) (int, error) {
	others := p.reasons[1:]
	branches := make([]string, 0, len(p.reasons))
	var args []any
	for i, r := range others {
		where, branchArgs := r.sql, append([]any{}, r.args...)
		if !r.notBroadcast {
			where = `NOT (` + broadcastSQL + `) AND (` + r.sql + `)`
		}
		for _, earlier := range others[:i] {
			where += ` AND NOT COALESCE((` + earlier.sql + `), FALSE)`
			branchArgs = append(branchArgs, earlier.args...)
		}
		branches = append(branches, `SELECT k.id FROM notes k WHERE `+where+p.after.and())
		args = append(args, branchArgs...)
		args = append(args, p.after.args...)
	}
	branches = append(branches, `SELECT k.id FROM notes k WHERE `+broadcastSQL+p.after.and())
	args = append(args, p.after.args...)
	query := `SELECT COUNT(*) FROM (` + strings.Join(branches, ` UNION ALL `) + `) n`
	var total int
	if err := s.Store.ReaderFor(ctx).QueryRowContext(ctx, s.Store.Dialect().Rebind(query), args...).Scan(&total); err != nil {
		return 0, fmt.Errorf("count notes: %w", err)
	}
	return total, nil
}

// firstRows returns the first limit notes the filter selects, oldest first and
// without bodies, and how many more it selects after them.
func (s Store) firstRows(ctx context.Context, f *filter, limit int) ([]Note, int, error) {
	items, err := s.rows(ctx, f, limit, false)
	if err != nil {
		return nil, 0, err
	}
	query := `SELECT COUNT(*) FROM notes k`
	if len(f.conds) > 0 {
		query += ` WHERE ` + strings.Join(f.conds, ` AND `)
	}
	var total int
	if err := s.Store.ReaderFor(ctx).QueryRowContext(ctx, s.Store.Dialect().Rebind(query), f.args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count notes: %w", err)
	}
	return items, total - len(items), nil
}

// reason is one way a note concerns an actor: a condition and its arguments.
// notBroadcast says the condition already keeps broadcasts out.
type reason struct {
	sql          string
	args         []any
	notBroadcast bool
}

// concernParts is a Concern as SQL: the reasons, the broadcast first and then
// the others in the order their counts are made (tasks, resources, mention),
// whose OR is a note's concerning the actor, and the after cursor's conditions,
// which the whole is AND-ed with.
type concernParts struct {
	reasons []reason
	after   filter
}

// filter is the one WHERE the parts make: the reasons OR-ed, AND-ed with after.
func (p concernParts) filter() *filter {
	conds := make([]string, len(p.reasons))
	var args []any
	for i, r := range p.reasons {
		conds[i] = r.sql
		args = append(args, r.args...)
	}
	f := &filter{}
	f.add(`(`+strings.Join(conds, ` OR `)+`)`, args...)
	f.conds = append(f.conds, p.after.conds...)
	f.args = append(f.args, p.after.args...)
	return f
}

// and is the filter's conditions to append to a WHERE that already has one:
// empty when the filter has none.
func (f filter) and() string {
	if len(f.conds) == 0 {
		return ``
	}
	return ` AND ` + strings.Join(f.conds, ` AND `)
}

// concernParts is the reasons of a Concern with the after cursor's conditions.
func (s Store) concernParts(ctx context.Context, c Concern) (concernParts, error) {
	p := concernParts{reasons: []reason{{sql: broadcastSQL}}}
	ids, err := s.taskIDs(ctx, c.Tasks)
	if err != nil {
		return concernParts{}, err
	}
	if ids = append(ids, c.TaskIDs...); len(ids) > 0 {
		marks := strings.TrimSuffix(strings.Repeat("?, ", len(ids)), ", ")
		args := make([]any, len(ids))
		for i, id := range ids {
			args[i] = id
		}
		// A note with a task is no broadcast, so this reason needs no test for it.
		p.reasons = append(p.reasons, reason{sql: `k.task_id IN (` + marks + `)`, args: args, notBroadcast: true})
	}
	others := &filter{}
	others.resources(c.Resources)
	if err := others.mention(c.Handle); err != nil {
		return concernParts{}, err
	}
	p.reasons = append(p.reasons, splitReasons(others)...)
	if err := s.cursorAndWindow(ctx, &p.after, c); err != nil {
		return concernParts{}, err
	}
	return p, nil
}

// cursorAndWindow adds to f the conditions of the after cursor and of the
// creation-time lower bound of c.
func (s Store) cursorAndWindow(ctx context.Context, f *filter, c Concern) error {
	if err := after(f, c.After); err != nil {
		return err
	}
	return s.notBefore(ctx, f, c.NotBefore)
}

// splitReasons gives each condition of f the arguments it holds, in order.
func splitReasons(f *filter) []reason {
	out := make([]reason, len(f.conds))
	used := 0
	for i, cond := range f.conds {
		n := strings.Count(cond, "?")
		out[i] = reason{sql: cond, args: f.args[used : used+n]}
		used += n
	}
	return out
}

func (s Store) taskIDs(ctx context.Context, refs []string) ([]string, error) {
	ids := make([]string, len(refs))
	for i, ref := range refs {
		t, err := s.findTask(ctx, s.Store.ReaderFor(ctx), ref)
		if err != nil {
			return nil, err
		}
		ids[i] = t.ID
	}
	return ids, nil
}

// WindowSQL reads the id of the first note created at or after a bound and how
// many notes were, and FromFirstSQL how many notes have an id at or after a given
// one. They are the two reads notBefore makes, with `?` parameters. Migration
// 00018 (notes(created_at, id)) makes the first a range of the notes of the
// window, and the second is a range of the primary key from the window's first
// id up: neither reads the notes below the window.
const (
	WindowSQL    = `SELECT MIN(id), COUNT(*) FROM notes WHERE created_at >= ?`
	FromFirstSQL = `SELECT COUNT(*) FROM notes WHERE id >= ?`
)

// notBefore adds the condition that a note was created at or after t: none for
// the zero time. The covering indexes of a concern count (migration 00011) hold
// the id and not created_at, so a condition on created_at makes the count read
// the notes table. The condition is therefore on the id, from the first note
// created at or after t, when that is exact: when every note with an id at or
// after that one was created at or after t (as many notes are as the window
// holds), the two sets are the same. A note created before t with an id above
// the window's first, as notes written out of id order are, would pass the id
// and not the window, so the condition is then the creation time itself. A
// window that holds no note is the id above the newest note's (afterEveryNote).
func (s Store) notBefore(ctx context.Context, f *filter, t time.Time) error {
	if t.IsZero() {
		return nil
	}
	bound := store.EncodeBound(t)
	var first sql.NullString
	var window int
	err := s.Store.ReaderFor(ctx).QueryRowContext(ctx, s.Store.Dialect().Rebind(WindowSQL), bound).Scan(&first, &window)
	if err != nil {
		return fmt.Errorf("find the first note of the window: %w", err)
	}
	if !first.Valid {
		return s.afterEveryNote(ctx, f)
	}
	var fromFirst int
	err = s.Store.ReaderFor(ctx).QueryRowContext(ctx, s.Store.Dialect().Rebind(FromFirstSQL), first.String).Scan(&fromFirst)
	if err != nil {
		return fmt.Errorf("count the notes from the first of the window: %w", err)
	}
	if fromFirst != window {
		f.add(`k.created_at >= ?`, bound)
		return nil
	}
	f.add(`k.id >= ?`, first.String)
	return nil
}

// afterEveryNote adds the condition of a window that holds no note: the id above
// the newest note's, which no existing note passes and a note created later
// (with a higher id) does. It is on the id, as the window's other condition is,
// so the concern counts stay on the covering indexes and never filter on
// created_at. A board with no note needs no condition: every later note is one.
func (s Store) afterEveryNote(ctx context.Context, f *filter) error {
	newest, err := s.Newest(ctx)
	if err != nil {
		return err
	}
	if newest != "" {
		f.add(`k.id > ?`, newest)
	}
	return nil
}

// After returns the first limit notes after the note cursor (a ULID; empty for
// all of them) that were created at or after notBefore (the zero time for no
// lower bound), oldest first and without bodies, and how many more there are
// after them. It is what a catch-up reads.
func (s Store) After(ctx context.Context, cursor string, from time.Time, limit int) ([]Note, int, error) {
	f := &filter{}
	if cursor != "" {
		if err := after(f, cursor); err != nil {
			return nil, 0, err
		}
	}
	if err := s.notBefore(ctx, f, from); err != nil {
		return nil, 0, err
	}
	return s.firstRows(ctx, f, limit)
}

// Newest returns the id of the newest note, or "" when there is none. A
// catch-up reads it before the notes that concern the caller, to know how far
// the notes it read cover.
func (s Store) Newest(ctx context.Context) (string, error) {
	var id sql.NullString
	if err := s.Store.ReaderFor(ctx).QueryRowContext(ctx, `SELECT MAX(id) FROM notes`).Scan(&id); err != nil {
		return "", fmt.Errorf("read newest note: %w", err)
	}
	return id.String, nil
}
