package store_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/n-orlov/village-hall/internal/asks"
	"github.com/n-orlov/village-hall/internal/domain"
	"github.com/n-orlov/village-hall/internal/store"
)

// TestMigration00020StructuredAsks: version 19 holds asks whose options are
// plain strings. Migrating to 20 makes each a choice with that exact label (the
// first of exactly equal labels, in order), no multi, no picks and, for an
// answered ask, its answer as its note. Rolling back to 19 puts the labels back
// as a string list and drops the rest. It runs on every database leg.
func TestMigration00020StructuredAsks(t *testing.T) {
	ctx := context.Background()
	seeded := []struct {
		id, state, answer string
		before, labels    []string
	}{
		{"A1", "open", "", []string{"yes", "no"}, []string{"yes", "no"}},
		{"A2", "open", "", []string{"b", "  padded  ", "line one\nline two", "b", "padded", "B", "  padded  "},
			[]string{"b", "  padded  ", "line one\nline two", "padded", "B"}},
		{"A3", "open", "", []string{"nul\x00here", `<a> & "q" \ }`, `{"label":"x"}`, "é😀, or not.", "nul\x00here"},
			[]string{"nul\x00here", `<a> & "q" \ }`, `{"label":"x"}`, "é😀, or not."}},
		{"A4", "answered", "  yes, then no. ", []string{"yes", "no"}, []string{"yes", "no"}},
		{"A5", "open", "", []string{}, []string{}},
		{"A6", "withdrawn", "", []string{"yes"}, []string{"yes"}},
	}
	marshal := func(t *testing.T, v any) string {
		t.Helper()
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	eachLeg(t, func(t *testing.T, leg string) {
		url := "sqlite://" + filepath.Join(t.TempDir(), "board.db")
		if leg == "postgres" {
			url = testPostgres.Load().create(t, "")
		}
		s, err := store.Open(url)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		w, d := s.Writer(), s.Dialect()
		exec := func(q string, args ...any) {
			t.Helper()
			if _, err := w.ExecContext(ctx, d.Rebind(q), args...); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
		}
		// column reads one column of an ask; NULL reads as not valid.
		column := func(name, id string) sql.NullString {
			t.Helper()
			var v sql.NullString
			if err := s.Reader().QueryRow(d.Rebind(`SELECT `+name+` FROM asks WHERE id = ?`), id).Scan(&v); err != nil {
				t.Fatalf("read %s of %s: %v", name, id, err)
			}
			return v
		}

		if err := s.MigrateTo(ctx, 19); err != nil {
			t.Fatal(err)
		}
		exec(`INSERT INTO actors (id, handle, kind, first_seen_at, last_seen_at) VALUES (?, ?, 'agent', 1, 1)`, "A", "a@h")
		for _, k := range seeded {
			answer := sql.NullString{String: k.answer, Valid: k.state == "answered"}
			exec(`INSERT INTO asks (id, actor_id, question, options, state, answer, created_at) VALUES (?, 'A', 'q', ?, ?, ?, 1)`,
				k.id, marshal(t, k.before), k.state, answer)
		}

		if err := s.MigrateTo(ctx, 20); err != nil {
			t.Fatal(err)
		}
		for _, k := range seeded {
			want := domain.LabelChoices(k.labels)
			if got := column("options", k.id).String; got != marshal(t, want) {
				t.Errorf("%s: options = %s, want %s", k.id, got, marshal(t, want))
			}
			if got := column("picks", k.id).String; got != "[]" {
				t.Errorf("%s: picks = %q, want []", k.id, got)
			}
			if got := column("answer", k.id); got.String != k.answer || got.Valid != (k.state == "answered") {
				t.Errorf("%s: answer = %v, want it unchanged", k.id, got)
			}
			read, err := (asks.Store{Store: s}).Get(ctx, "A"+column("n", k.id).String)
			if err != nil {
				t.Fatalf("%s: %v", k.id, err)
			}
			note := ""
			if k.state == "answered" {
				note = k.answer
			}
			if !reflect.DeepEqual(read.Choices, want) || !reflect.DeepEqual(read.Options, k.labels) || read.Multi ||
				len(read.Picks) != 0 || read.Note != note || read.Answer != k.answer {
				t.Errorf("%s: read back %+v", k.id, read)
			}
			if got := column("note", k.id); got.Valid != (k.state == "answered") || got.String != note {
				t.Errorf("%s: note = %v, want %q", k.id, got, note)
			}
		}

		// What only version 20 can hold is dropped by the roll back.
		rich := []domain.Choice{{Label: `say "}" \`, Description: "nul \x00 and\n**bold**", Recommended: true}, {Label: "other", Description: `"label":"x"`}}
		exec(`INSERT INTO asks (id, actor_id, question, options, multi, picks, note, state, answer, created_at)
			VALUES ('A7', 'A', 'q', ?, ?, ?, 'why', 'answered', 'Picked: other. why', 1)`,
			marshal(t, rich), d.EncodeBool(true), `["other"]`)

		if err := s.DownTo(ctx, 19); err != nil {
			t.Fatalf("rolling back to 19: %v", err)
		}
		for _, k := range seeded {
			if got := column("options", k.id).String; got != marshal(t, k.labels) {
				t.Errorf("%s: options after the roll back = %s, want %s", k.id, got, marshal(t, k.labels))
			}
		}
		if got := column("options", "A7").String; got != marshal(t, []string{rich[0].Label, "other"}) {
			t.Errorf("A7: options after the roll back = %s", got)
		}
		if got := column("answer", "A7").String; got != "Picked: other. why" {
			t.Errorf("A7: answer after the roll back = %q", got)
		}
		for _, gone := range []string{"multi", "picks", "note"} {
			if rows, err := s.Reader().Query(`SELECT ` + gone + ` FROM asks LIMIT 1`); err == nil {
				_ = rows.Close()
				t.Errorf("asks.%s still exists after the roll back", gone)
			}
		}

		if err := s.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
		if v, err := s.SchemaVersion(ctx); err != nil || v != 21 {
			t.Fatalf("latest version = %d, %v; want 21", v, err)
		}
	})
}

// TestMigration00020DeduplicatesExactLabelValues: two labels are exactly equal
// when their decoded strings are, however their JSON is spelled. The first
// stays, spelled as it was, and the roll back returns the retained labels in
// order. It runs on every database leg.
func TestMigration00020DeduplicatesExactLabelValues(t *testing.T) {
	ctx := context.Background()
	// Each ask stores its options as written here. keep lists the positions of
	// the labels that are the first of their value.
	seeded := []struct {
		id, options string
		keep        []int
	}{
		{"A1", `["x"," x ","\u0078","line\nend","line\u000aend","X"]`, []int{0, 1, 3, 5}},
		// Every other escape: solidus, quote, the HTML characters Go escapes, a
		// surrogate pair, hex digits of either case, padding and a tab.
		{"A2", `["\/","/","\"q\"","\u0022q\u0022","\u003ca\u003e","<a>","\ud83d\ude00","😀","\u00E9","é","\u00e9",
			"\u0020p","\u0020p\u0020"," p ","\t","\u0009","\u000A","\n"]`, []int{0, 2, 4, 6, 8, 11, 12, 14, 16}},
		// NUL, and the backslashes and control characters that look like it.
		{"A3", `["a\u0000b","\u0061\u0000\u0062","a\u0000c","a\u0000","a","a\\u0000b","a\u005cu0000b",
			"a\u005c\u0000b","a\\\u0000b","a\u0001\u0002b","a\u0001b","a\u0001\u0001b","\\","\u005c","\\\\","\u005c\u005C"]`,
			[]int{0, 2, 3, 4, 5, 7, 9, 10, 11, 12, 14}},
		{"A4", `["b","\u0061","a","\u0062"]`, []int{0, 1}},
	}
	decode := func(t *testing.T, doc string) (labels []string, tokens []json.RawMessage) {
		t.Helper()
		for _, into := range []any{&labels, &tokens} {
			if err := json.Unmarshal([]byte(doc), into); err != nil {
				t.Fatalf("%s: %v", doc, err)
			}
		}
		return labels, tokens
	}
	eachLeg(t, func(t *testing.T, leg string) {
		url := "sqlite://" + filepath.Join(t.TempDir(), "board.db")
		if leg == "postgres" {
			url = testPostgres.Load().create(t, "")
		}
		s, err := store.Open(url)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		w, d := s.Writer(), s.Dialect()
		options := func(id string) string {
			t.Helper()
			var v string
			if err := s.Reader().QueryRow(d.Rebind(`SELECT options FROM asks WHERE id = ?`), id).Scan(&v); err != nil {
				t.Fatalf("read options of %s: %v", id, err)
			}
			return v
		}

		if err := s.MigrateTo(ctx, 19); err != nil {
			t.Fatal(err)
		}
		if _, err := w.ExecContext(ctx, `INSERT INTO actors (id, handle, kind, first_seen_at, last_seen_at) VALUES ('A', 'a@h', 'agent', 1, 1)`); err != nil {
			t.Fatal(err)
		}
		for _, k := range seeded {
			if _, err := w.ExecContext(ctx, d.Rebind(`INSERT INTO asks (id, actor_id, question, options, state, created_at) VALUES (?, 'A', 'q', ?, 'open', 1)`), k.id, k.options); err != nil {
				t.Fatal(err)
			}
		}

		if err := s.MigrateTo(ctx, 20); err != nil {
			t.Fatal(err)
		}
		for _, k := range seeded {
			labels, tokens := decode(t, k.options)
			want := make([]string, len(k.keep))
			stored := make([]string, len(k.keep))
			for i, at := range k.keep {
				want[i] = labels[at]
				stored[i] = `{"label":` + string(tokens[at]) + `,"description":"","recommended":false}`
			}
			got := options(k.id)
			if wantDoc := "[" + strings.Join(stored, ",") + "]"; got != wantDoc {
				t.Errorf("%s: options = %s, want %s", k.id, got, wantDoc)
			}
			var choices []domain.Choice
			if err := json.Unmarshal([]byte(got), &choices); err != nil {
				t.Fatalf("%s: %v", k.id, err)
			}
			if wantChoices := domain.LabelChoices(want); !reflect.DeepEqual(choices, wantChoices) {
				t.Errorf("%s: choices = %+v, want %+v", k.id, choices, wantChoices)
			}
		}

		if err := s.DownTo(ctx, 19); err != nil {
			t.Fatalf("rolling back to 19: %v", err)
		}
		for _, k := range seeded {
			labels, _ := decode(t, k.options)
			want := make([]string, len(k.keep))
			for i, at := range k.keep {
				want[i] = labels[at]
			}
			if got, _ := decode(t, options(k.id)); !reflect.DeepEqual(got, want) {
				t.Errorf("%s: labels after the roll back = %q, want %q", k.id, got, want)
			}
		}
	})
}
