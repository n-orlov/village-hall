package features

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing/fstest"

	"github.com/cucumber/godog"
	"github.com/pressly/goose/v3"

	"github.com/n-orlov/village-hall/internal/store"
)

// accessBase is the last migration without access data.
const accessBase = 20

// accessSeed are the rows of a schema 20 database, in foreign-key order. A bool
// is bound as the dialect stores it.
var accessSeed = []struct {
	table, key string
	cols       []string
	rows       [][]any
}{
	{table: "actors", key: "id", cols: []string{"id", "handle", "kind", "first_seen_at", "last_seen_at"}, rows: [][]any{
		{"OP1", "operator", "operator", 1000, 2000},
		{"OP2", "second@laptop", "operator", 1100, 2100},
		{"AG1", "builder@host", "agent", 1200, 2200},
		{"AG2", "reviewer@host", "agent", 1300, 2300},
	}},
	{table: "initiatives", key: "id", cols: []string{"id", "slug", "title", "created_by", "created_at"}, rows: [][]any{
		{"INIT1", "orchard", "Orchard", "OP1", 3000},
	}},
	{table: "tasks", key: "id", cols: []string{"id", "initiative_id", "seq", "title", "kind", "status", "created_by", "created_at", "updated_at"}, rows: [][]any{
		{"TASK1", "INIT1", 1, "Prune", "work", "open", "OP1", 3100, 3100},
	}},
	{table: "leases", key: "id", cols: []string{"id", "task_id", "actor_id", "intent", "ttl_seconds", "started_at", "renewed_at", "expires_at", "state", "notice"}, rows: [][]any{
		{"LEASE1", "TASK1", "AG1", "pruning", 3600, 4000, 4000, 4100, "ended", false},
		{"LEASE2", "TASK1", "AG2", "host reboot", 3600, 4200, 4200, 4300, "ended", true},
	}},
	{table: "api_keys", key: "id", cols: []string{"id", "name", "key_hash", "display_prefix", "created_at", "created_by", "revoked_at", "owner"}, rows: [][]any{
		{"KEY1", "laptop", "hash1", "abcdefgh", 5000, "admin-cli", nil, "OP1"},
		{"KEY2", "retired", "hash2", "ijklmnop", 5100, "admin-cli", 5200, "OP2"},
	}},
	{table: "notes", key: "id", cols: []string{"id", "actor_id", "summary", "task_id", "initiative_id", "mentions", "created_at"}, rows: [][]any{
		{"NOTE1", "AG1", "to everyone", nil, nil, `[]`, 6000},
		{"NOTE2", "AG2", "on the task", "TASK1", "INIT1", `["operator"]`, 6100},
	}},
	{table: "events", key: "id", cols: []string{"id", "at", "actor_id", "principal", "initiative_id", "task_id", "type", "ref_id", "summary", "data", "origin"}, rows: [][]any{
		{"EV1", 3000, "OP1", "oidc:operator@example.com", "INIT1", nil, "initiative_created", "INIT1", "initiative orchard created", `{"slug":"orchard"}`, "OP1"},
		{"EV2", 4200, "AG2", "key:laptop", "INIT1", "TASK1", "lease_started", "LEASE2", "notice on orchard-1", `{"notice":true}`, "OP1"},
		{"EV3", 6000, "AG1", "key:laptop", nil, nil, "note_posted", "NOTE1", "note N1 (broadcast)", `{"broadcast":true}`, "OP1"},
	}},
	{table: "idempotency_keys", key: "principal, key_hash", cols: []string{"principal", "key_hash", "fingerprint", "state", "status", "content_type", "body", "created_at"}, rows: [][]any{
		{"key:laptop", "khash", "print", "done", 201, "application/json", "sealed", 7000},
	}},
}

// accessUpgrade is what the seed step read at schema version 20: every column of
// each seeded table with its rows, and the schema itself.
type accessUpgrade struct {
	cols   map[string][]string
	rows   map[string][][]string
	schema []string
}

// withStore runs f on the scenario's database.
func (h *harness) withStore(f func(*store.Store) error) error {
	s, err := store.Open(h.dbURL)
	if err != nil {
		return err
	}
	defer s.Close()
	return f(s)
}

// stringsOf is the one text column of every row of query.
func stringsOf(ctx context.Context, s *store.Store, query string) ([]string, error) {
	rows, err := s.Reader().QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", query, err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var v sql.NullString
		if err := rows.Scan(&v); err != nil {
			return nil, fmt.Errorf("%s: %w", query, err)
		}
		out = append(out, v.String)
	}
	return out, rows.Err()
}

// requireStrings is an error unless query answers exactly want.
func requireStrings(ctx context.Context, s *store.Store, query string, want ...string) error {
	got, err := stringsOf(ctx, s, query)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(got, want) {
		return fmt.Errorf("%s = %q, want %q", query, got, want)
	}
	return nil
}

// schemaQueries list the tables, columns, constraints and indexes of a database.
var schemaQueries = map[string][]string{
	"sqlite": {
		`SELECT type || ' ' || name || ' ' || COALESCE(sql, '') FROM sqlite_master ORDER BY type, name`,
	},
	"postgres": {
		`SELECT table_name || '.' || column_name || ' ' || data_type || ' ' || is_nullable || ' ' || COALESCE(column_default, '') || ' ' || is_identity
			FROM information_schema.columns WHERE table_schema = current_schema() ORDER BY 1`,
		`SELECT conrelid::regclass::text || ' ' || pg_get_constraintdef(oid) FROM pg_constraint WHERE connamespace = current_schema()::regnamespace ORDER BY 1`,
		`SELECT indexdef FROM pg_indexes WHERE schemaname = current_schema() ORDER BY 1`,
	},
}

func readSchema(ctx context.Context, s *store.Store) ([]string, error) {
	var out []string
	for _, q := range schemaQueries[s.Dialect().Name()] {
		lines, err := stringsOf(ctx, s, q)
		if err != nil {
			return nil, err
		}
		out = append(out, lines...)
	}
	return out, nil
}

// columnsOf names every column of table as it is now.
func columnsOf(ctx context.Context, s *store.Store, table string) ([]string, error) {
	rows, err := s.Reader().QueryContext(ctx, "SELECT * FROM "+table+" WHERE 1 = 0")
	if err != nil {
		return nil, fmt.Errorf("columns of %s: %w", table, err)
	}
	defer rows.Close()
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	return cols, rows.Err()
}

// downTo runs the Down of every applied migration above version. Only tests run
// a Down, so the store offers none: goose reads the files it embeds.
func downTo(ctx context.Context, s *store.Store, version int64) error {
	files := fstest.MapFS{}
	for _, dir := range []string{"common", s.Dialect().Name()} {
		root := os.DirFS(filepath.Join("..", "internal", "store", "migrations", dir))
		names, err := fs.Glob(root, "*.sql")
		if err != nil {
			return err
		}
		for _, name := range names {
			body, err := fs.ReadFile(root, name)
			if err != nil {
				return err
			}
			files[name] = &fstest.MapFile{Data: body}
		}
	}
	p, err := goose.NewProvider(s.Dialect().GooseDialect(), s.Writer(), files)
	if err != nil {
		return err
	}
	_, err = p.DownTo(ctx, version)
	return err
}

// seedAccessBase migrates the scenario's empty database to schema version 20,
// writes accessSeed and remembers the schema and every row.
func (h *harness) seedAccessBase(ctx context.Context, up *accessUpgrade) error {
	if err := h.emptyDatabase(); err != nil {
		return err
	}
	return h.withStore(func(s *store.Store) error {
		if err := s.MigrateTo(ctx, accessBase); err != nil {
			return err
		}
		d := s.Dialect()
		up.cols, up.rows = map[string][]string{}, map[string][][]string{}
		for _, t := range accessSeed {
			for _, row := range t.rows {
				vals := append([]any{}, row...)
				for i, v := range vals {
					if b, ok := v.(bool); ok {
						vals[i] = d.EncodeBool(b)
					}
				}
				if _, err := s.Writer().ExecContext(ctx, d.Rebind(d.Insert(t.table, t.cols)), vals...); err != nil {
					return fmt.Errorf("seed %s: %w", t.table, err)
				}
			}
			cols, err := columnsOf(ctx, s, t.table)
			if err != nil {
				return err
			}
			rows, err := h.readColumns(ctx, s, t.table, t.key, cols)
			if err != nil {
				return err
			}
			if len(rows) != len(t.rows) {
				return fmt.Errorf("%s holds %d rows after the seed, want %d", t.table, len(rows), len(t.rows))
			}
			up.cols[t.table], up.rows[t.table] = cols, rows
		}
		var err error
		up.schema, err = readSchema(ctx, s)
		return err
	})
}

// seededUnchanged requires every seeded table to read, in the columns it had at
// schema version 20, as it did then.
func (h *harness) seededUnchanged(ctx context.Context, up *accessUpgrade) error {
	if up.rows == nil {
		return errors.New("no schema 20 database was seeded")
	}
	return h.withStore(func(s *store.Store) error {
		var problems []string
		for _, t := range accessSeed {
			after, err := h.readColumns(ctx, s, t.table, t.key, up.cols[t.table])
			if err != nil {
				return err
			}
			if !reflect.DeepEqual(after, up.rows[t.table]) {
				problems = append(problems, fmt.Sprintf("%s = %v, was %v", t.table, after, up.rows[t.table]))
			}
		}
		if len(problems) > 0 {
			return errors.New(strings.Join(problems, "; "))
		}
		return nil
	})
}

// operatorsHold requires one grant of role and scope, naming no member, for each
// seeded operator, and no other grant.
func (h *harness) operatorsHold(ctx context.Context, role, scope string) error {
	return h.withStore(func(s *store.Store) error {
		held := " " + role + " " + scope
		if err := requireStrings(ctx, s,
			`SELECT a.handle || ' ' || g.role || ' ' || g.scope FROM grants g JOIN actors a ON a.id = g.actor_id ORDER BY a.handle`,
			"operator"+held, "second@laptop"+held); err != nil {
			return err
		}
		if err := requireStrings(ctx, s, `SELECT id FROM grants WHERE created_at <= 0 OR created_by = ''`); err != nil {
			return err
		}
		return requireStrings(ctx, s, `SELECT grant_id FROM grant_members`)
	})
}

// keysAre requires both seeded keys to have the role, `delegate`, the scope
// follow-me and no handle prefix.
func (h *harness) keysAre(ctx context.Context, role string) error {
	return h.withStore(func(s *store.Store) error {
		is := " " + role + " follow delegate prefix="
		if err := requireStrings(ctx, s,
			`SELECT name || ' ' || role || ' ' || scope || CASE WHEN delegate THEN ' delegate' ELSE ' plain' END || ' prefix=' || handle_prefix FROM api_keys ORDER BY name`,
			"laptop"+is, "retired"+is); err != nil {
			return err
		}
		return requireStrings(ctx, s, `SELECT key_id FROM api_key_members`)
	})
}

// unaddressed requires the seeded notes and leases to carry no address.
func (h *harness) unaddressed(ctx context.Context) error {
	return h.withStore(func(s *store.Store) error {
		for query, want := range map[string][]string{
			`SELECT id FROM notes WHERE audience IS NULL ORDER BY id`:  {"NOTE1", "NOTE2"},
			`SELECT id FROM leases WHERE audience IS NULL ORDER BY id`: {"LEASE1", "LEASE2"},
			`SELECT note_id FROM note_audience`:                        nil,
			`SELECT lease_id FROM lease_audience`:                      nil,
		} {
			if err := requireStrings(ctx, s, query, want...); err != nil {
				return err
			}
		}
		return nil
	})
}

func registerAccessUpgradeSteps(sc *godog.ScenarioContext, h *harness) {
	up := &accessUpgrade{}
	sc.Step(`^a database at schema version 20 holding two operators, two agents, two keys, two notes, a notice and events$`,
		func(ctx context.Context) error { return h.seedAccessBase(ctx, up) })
	sc.Step(`^the two seeded operators hold "([^"]*)" with scope "([^"]*)", and nobody else holds a grant$`, h.operatorsHold)
	sc.Step(`^the two seeded keys are "([^"]*)", delegate, follow-me and have no handle prefix$`, h.keysAre)
	sc.Step(`^the two seeded notes and the seeded notice are unaddressed$`, h.unaddressed)
	sc.Step(`^the seeded stored answer remembers no access$`, func(ctx context.Context) error {
		return h.withStore(func(s *store.Store) error {
			return requireStrings(ctx, s, `SELECT key_hash FROM idempotency_keys WHERE access IS NULL`, "khash")
		})
	})
	sc.Step(`^the events and every other seeded row read back unchanged$`,
		func(ctx context.Context) error { return h.seededUnchanged(ctx, up) })
	sc.Step(`^the database is taken down to schema version 20$`, func(ctx context.Context) error {
		return h.withStore(func(s *store.Store) error { return downTo(ctx, s, accessBase) })
	})
	sc.Step(`^the database has the schema of version 20 again$`, func(ctx context.Context) error {
		return h.withStore(func(s *store.Store) error {
			if v, err := s.SchemaVersion(ctx); err != nil || v != accessBase {
				return fmt.Errorf("schema version = %d (error: %w), want %d", v, err, accessBase)
			}
			got, err := readSchema(ctx, s)
			if err != nil {
				return err
			}
			if !reflect.DeepEqual(got, up.schema) {
				return fmt.Errorf("schema after the Down:\n%s\nat version 20:\n%s", strings.Join(got, "\n"), strings.Join(up.schema, "\n"))
			}
			return nil
		})
	})
}
