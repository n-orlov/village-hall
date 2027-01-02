package auth

import (
	"context"
	"slices"
	"testing"
)

func newGrants(t *testing.T) Grants {
	t.Helper()
	k := newKeys(t, t0)
	return Grants{Store: k.Store, Now: k.Now}
}

func execSQL(t *testing.T, s Grants, query string) {
	t.Helper()
	if _, err := s.Store.Writer().Exec(query); err != nil {
		t.Fatal(err)
	}
}

// lines is the one text column of every row of query.
func textRows(t *testing.T, s Grants, query string) []string {
	t.Helper()
	rows, err := s.Store.Reader().Query(query)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			t.Fatal(err)
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

const (
	allGrants = `SELECT a.handle || ' ' || a.kind || ' ' || g.role || ' ' || g.scope || ' ' || g.created_by FROM grants g JOIN actors a ON a.id = g.actor_id ORDER BY g.created_at, g.id`
	allEvents = `SELECT a.handle || ' ' || e.principal || ' ' || e.type || ' ' || e.data || ' ' || e.summary FROM events e JOIN actors a ON a.id = e.actor_id ORDER BY e.n`
	owners    = `SELECT k.name || ' ' || COALESCE(a.handle, '-') FROM api_keys k LEFT JOIN actors a ON a.id = k.owner ORDER BY k.name`
)

func expect(t *testing.T, s Grants, query string, want ...string) {
	t.Helper()
	if got := textRows(t, s, query); !slices.Equal(got, want) {
		t.Errorf("%s =\n%q\nwant\n%q", query, got, want)
	}
}

func firstStart(t *testing.T, s Grants, want bool, people ...string) {
	t.Helper()
	made, err := s.FirstStart(context.Background(), people[0], "system:bootstrap", people)
	if err != nil || made != want {
		t.Fatalf("FirstStart(%v) = %v, %v, want %v", people, made, err, want)
	}
}

func TestFirstStartGrantsAdminOnceToThoseWithoutAGrant(t *testing.T) {
	s := newGrants(t)
	execSQL(t, s, `INSERT INTO actors (id, handle, kind, first_seen_at, last_seen_at) VALUES ('A', 'was-agent', 'agent', 1, 1)`)
	execSQL(t, s, `INSERT INTO actors (id, handle, kind, first_seen_at, last_seen_at) VALUES ('V', 'viewer-op', 'operator', 1, 1)`)
	execSQL(t, s, `INSERT INTO grants (id, actor_id, role, scope, created_at, created_by) VALUES ('G', 'V', 'viewer', 'all', 1, 'test')`)
	firstStart(t, s, true, "zed", "zed", " was-agent ", "viewer-op")
	expect(t, s, allGrants,
		"viewer-op operator viewer all test",
		"zed operator admin all system:bootstrap",
		"was-agent operator admin all system:bootstrap")
	expect(t, s, allEvents,
		`zed system:bootstrap grant_added {"handle":"zed","role":"admin","scope":"all"} grant admin all to zed`,
		`zed system:bootstrap grant_added {"handle":"was-agent","role":"admin","scope":"all"} grant admin all to was-agent`)
	expect(t, s, `SELECT count(*) || '' FROM events e JOIN grants g ON g.id = e.ref_id`, "2")
	firstStart(t, s, false, "zed", "later")
	expect(t, s, `SELECT handle FROM actors WHERE handle = 'later'`)
	expect(t, s, `SELECT count(*) || '' FROM grants`, "3")
}

func TestFirstStartWithNobodyToGrantStillRecordsItself(t *testing.T) {
	s := newGrants(t)
	execSQL(t, s, `INSERT INTO actors (id, handle, kind, first_seen_at, last_seen_at) VALUES ('O', 'operator', 'operator', 1, 1)`)
	execSQL(t, s, `INSERT INTO grants (id, actor_id, role, scope, created_at, created_by) VALUES ('G', 'O', 'admin', 'all', 1, 'test')`)
	firstStart(t, s, true, "operator")
	expect(t, s, allEvents)
	firstStart(t, s, false, "operator", "later")
}

func TestOwnKeysGivesOwnerlessKeysTheEarliestAdmin(t *testing.T) {
	s := newGrants(t)
	ctx := context.Background()
	for _, h := range []string{"b", "a", "c"} {
		execSQL(t, s, `INSERT INTO actors (id, handle, kind, first_seen_at, last_seen_at) VALUES ('ID-`+h+`', '`+h+`', 'operator', 1, 1)`)
	}
	execSQL(t, s, `INSERT INTO api_keys (id, name, key_hash, display_prefix, created_at, created_by, owner) VALUES ('K1', 'loose', 'h1', 'p', 1, 'admin-cli', NULL), ('K2', 'owned', 'h2', 'p', 1, 'admin-cli', 'ID-c')`)
	if n, err := s.OwnKeys(ctx); err != nil || n != 0 {
		t.Fatalf("with no admin OwnKeys = %d, %v", n, err)
	}
	expect(t, s, owners, "loose -", "owned c")
	// b and a were granted at one time, so the smaller id decides; c is later.
	execSQL(t, s, `INSERT INTO grants (id, actor_id, role, scope, created_at, created_by) VALUES ('G2', 'ID-b', 'admin', 'all', 5, 't'), ('G1', 'ID-a', 'admin', 'all', 5, 't'), ('G0', 'ID-c', 'admin', 'all', 9, 't')`)
	if n, err := s.OwnKeys(ctx); err != nil || n != 1 {
		t.Fatalf("OwnKeys = %d, %v, want 1", n, err)
	}
	expect(t, s, owners, "loose a", "owned c")
}

func TestAClosedStoreFailsEveryCall(t *testing.T) {
	s := newGrants(t)
	ctx := context.Background()
	if err := s.Store.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.FirstStart(ctx, "operator", "system:bootstrap", []string{"operator"}); err == nil {
		t.Error("FirstStart on a closed store succeeded")
	}
	if _, err := s.OwnKeys(ctx); err == nil {
		t.Error("OwnKeys on a closed store succeeded")
	}
}

func ownerFor(t *testing.T, s Grants, preferred string) (string, error) {
	t.Helper()
	tx, err := s.Store.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	_, handle, err := defaultOwner(context.Background(), tx.Tx, s.Store.Dialect(), preferred)
	return handle, err
}

func TestTheDefaultOwnerIsThePreferredAdminElseTheEarliest(t *testing.T) {
	s := newGrants(t)
	if got, err := ownerFor(t, s, "operator"); err != nil || got != "" {
		t.Fatalf("with no admin = %q, %v", got, err)
	}
	firstStart(t, s, true, "first", "second")
	for _, c := range [][2]string{{"second", "second"}, {" second ", "second"}, {"ghost", "first"}} {
		preferred, want := c[0], c[1]
		if got, err := ownerFor(t, s, preferred); err != nil || got != want {
			t.Errorf("default %q = %q, %v, want %q", preferred, got, err, want)
		}
	}
	execSQL(t, s, `ALTER TABLE grants RENAME TO gone`)
	if _, err := ownerFor(t, s, "first"); err == nil {
		t.Error("defaultOwner without the grants table succeeded")
	}
}

// A first start that fails part way keeps neither its record nor a grant, so the
// next start makes them.
func TestAFailedFirstStartLeavesNothingBehind(t *testing.T) {
	for _, broken := range []string{"first_start", "grants", "actors", "events"} {
		t.Run(broken, func(t *testing.T) {
			s := newGrants(t)
			execSQL(t, s, `ALTER TABLE `+broken+` RENAME TO gone`)
			if _, err := s.FirstStart(context.Background(), "operator", "system:bootstrap", []string{"operator"}); err == nil {
				t.Fatalf("FirstStart without %s succeeded", broken)
			}
			execSQL(t, s, `ALTER TABLE gone RENAME TO `+broken)
			expect(t, s, `SELECT count(*) || '' FROM first_start`, "0")
			expect(t, s, `SELECT count(*) || '' FROM grants`, "0")
			firstStart(t, s, true, "operator")
			expect(t, s, `SELECT count(*) || '' FROM grants`, "1")
		})
	}
}
