package server

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/n-orlov/village-hall/internal/store/storetest"
)

// leaseFieldsSetup gives aa-1 an older live lease holding repo:old, held by live@h, and a newer lease that expired
// unacknowledged (so aa-1 is stranded), held by stranded@h whose way back is old-path. The stranded holder's way back
// is read from its actor row by the attention, and the live lease's resources from lease_resources by the live
// leases, so neither is a column of a task, ask or lease row.
var leaseFieldsSetup = []string{
	`INSERT INTO actors (id, handle, kind, way_back, first_seen_at, last_seen_at)
		VALUES ('actor-stranded', 'stranded@h', 'agent', 'old-path', 1, 1), ('actor-live', 'live@h', 'agent', NULL, 1, 1)`,
	`INSERT INTO leases (id, task_id, actor_id, intent, ttl_seconds, started_at, renewed_at, expires_at, state) VALUES
		('lease-live', (SELECT id FROM tasks WHERE seq = 1), 'actor-live', 'build', 3600, 1000, 1000, 4102444800000, 'live'),
		('lease-stranded', (SELECT id FROM tasks WHERE seq = 1), 'actor-stranded', 'deploy', 60, 2000, 2000, 62000, 'expired')`,
	`INSERT INTO lease_resources (lease_id, resource) VALUES ('lease-live', 'repo:old')`,
}

// leaseFieldsTeardown removes what leaseFieldsSetup added.
var leaseFieldsTeardown = []string{
	`DELETE FROM lease_resources WHERE lease_id IN ('lease-live', 'lease-stranded')`,
	`DELETE FROM leases WHERE id IN ('lease-live', 'lease-stranded')`,
	`DELETE FROM actors WHERE id IN ('actor-stranded', 'actor-live')`,
}

// TestAKeyedTaskDocumentIsOfOneStateWhenItsLeaseHoldersAndResourcesChange: on PostgreSQL, transactions that have
// already changed inputs of aa-1's document held outside its task, ask and lease rows (so their writes are counted
// before the keyed milestone reads the count for the first time) commit while the document is read, after its
// attention read and before its read of the live leases' resources. The inputs must read as changed: the first read
// is discarded (four reads of the inputs), and the answer and its byte-identical replay show the committed state, as
// a GET after the commits does, never one holder's way back or lease resource from before them beside another's from
// after. The finding's case is the stranded holder's way back and a resource-only renewal of the older live lease,
// committed in that order; of the same rule are the resource renewal alone and the way back alone, and each of them
// made and undone during the document, which only the count of the writes to lease_resources and actors sees.
func TestAKeyedTaskDocumentIsOfOneStateWhenItsLeaseHoldersAndResourcesChange(t *testing.T) {
	forEachLeg(t, func(t *testing.T, leg string, dbs databases) {
		if leg != "postgres" {
			return
		}
		b := newSweepBoard(t, dbs) // one board for all the cases: a database per case would cost the package its test-time budget
		for _, q := range leaseFieldsSetup {
			if err := b.sql(q)(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
		write := func(key string) string {
			return b.must(t, http.MethodPost, "/api/v1/tasks/aa-1/milestones", `{"summary":"step"}`, http.StatusOK, key)
		}
		b.rec.Reset()
		write("dry")
		all := b.rec.All()
		from, _ := documentWindow(all)
		resourcesRead := func(s storetest.Statement) bool {
			return s.Kind == storetest.Query && !inputsStatement(s) && strings.Contains(s.SQL, "FROM lease_resources WHERE lease_id IN")
		}
		attentionRead := func(s storetest.Statement) bool {
			return s.Kind == storetest.Query && strings.Contains(s.SQL, "a.handle, a.way_back, l.notice")
		}
		sawAttention, ordered := false, false
		for _, s := range all[from:] {
			sawAttention = sawAttention || attentionRead(s)
			if resourcesRead(s) {
				ordered = sawAttention
				break
			}
		}
		if !ordered {
			t.Fatal("the document does not read the stranded holder's way back before the live leases' resources")
		}
		wayBack := `UPDATE actors SET way_back = 'new-path' WHERE id = 'actor-stranded'`
		renewal := `UPDATE lease_resources SET resource = 'repo:new' WHERE lease_id = 'lease-live'`
		cases := []struct {
			name    string
			changes []string
			undo    []string
			shows   []string
		}{
			{"the stranded holder's way back, then a resource-only renewal of the older live lease (the finding)",
				[]string{wayBack, renewal},
				[]string{`UPDATE actors SET way_back = 'old-path' WHERE id = 'actor-stranded'`,
					`UPDATE lease_resources SET resource = 'repo:old' WHERE lease_id = 'lease-live'`},
				[]string{`"way_back":"new-path"`, `"resources":["repo:new"]`}},
			{"a resource-only renewal of the live lease alone", // of the same rule
				[]string{renewal}, []string{`UPDATE lease_resources SET resource = 'repo:old' WHERE lease_id = 'lease-live'`},
				[]string{`"way_back":"old-path"`, `"resources":["repo:new"]`}},
			{"the stranded holder's way back alone", // of the same rule
				[]string{wayBack}, []string{`UPDATE actors SET way_back = 'old-path' WHERE id = 'actor-stranded'`},
				[]string{`"way_back":"new-path"`, `"resources":["repo:old"]`}},
		}
		for i, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				var commits []func() error
				for _, q := range c.changes {
					commit := b.stagedChange(t, q)
					commits = append(commits, func() error { return commit(t.Context()) })
				}
				t.Cleanup(func() {
					for _, q := range c.undo {
						_ = b.sql(q)(context.Background())
					}
				})
				key := fmt.Sprintf("lease-fields-%d", i)
				var body string
				b.rec.Reset()
				ran := b.commitBeforeStatement(func(context.Context) error {
					for _, commit := range commits {
						if err := commit(); err != nil {
							return err
						}
					}
					return nil
				}, from, resourcesRead, func() { body = write(key) })
				if !ran {
					t.Fatal("the changes never committed during the document")
				}
				reads := 0
				for _, st := range b.rec.All() {
					if inputsStatement(st) {
						reads++
					}
				}
				if reads != 4 {
					t.Errorf("the inputs were read %d times, want 4: the first read of the document (two reads of the inputs "+
						"around it) found them changed and is discarded, and the second is the answer", reads)
				}
				got := decodeBody(t, body)
				fresh := decodeBody(t, b.must(t, http.MethodGet, "/api/v1/tasks/aa-1", "", http.StatusOK, ""))
				for _, field := range []string{"stranded_lease", "live_leases", "attention", "ready"} {
					if g, f := mustJSON(t, got[field]), mustJSON(t, fresh[field]); g != f {
						t.Errorf("the answer's %s is %s, but the database after the commits says %s", field, g, f)
					}
				}
				for _, want := range c.shows {
					if !strings.Contains(body, want) {
						t.Errorf("the answer does not show the committed %s: %s", want, body)
					}
				}
				if again := write(key); again != body {
					t.Errorf("the replay answered %s, want %s", again, body)
				}
			})
		}
		// of the same rule, a change made and undone during the document: committed just after its task-row read and
		// undone, by another transaction, just before the closing read of the inputs or of the count, so the inputs
		// read the same around it and only the count of the writes to lease_resources and actors can see it
		undoCases := []struct{ name, change, undo string }{
			{"a resource-only renewal made and undone", renewal, `UPDATE lease_resources SET resource = 'repo:old' WHERE lease_id = 'lease-live'`},
			{"the stranded holder's way back changed and changed back", wayBack, `UPDATE actors SET way_back = 'old-path' WHERE id = 'actor-stranded'`},
		}
		for i, c := range undoCases {
			t.Run(c.name, func(t *testing.T) {
				before := decodeBody(t, b.must(t, http.MethodGet, "/api/v1/tasks/aa-1", "", http.StatusOK, ""))
				for _, at := range []undoAt{undoBeforeClosingInputs, undoBeforeClosingCount} {
					key := fmt.Sprintf("lease-undo-%d-%d", i, at)
					var body string
					ran, reads := b.commitThenUndo(t, b.stagedChange(t, c.change), b.sql(c.undo), at, func() { body = write(key) })
					if !ran {
						t.Fatalf("undo %d: the change was not committed and undone during the document", at)
					}
					if reads != 4 {
						t.Errorf("undo %d: the inputs were read %d times, want 4: the first read of the document saw the change "+
							"made and undone and is discarded, and the second is the answer", at, reads)
					}
					got := decodeBody(t, body)
					fresh := decodeBody(t, b.must(t, http.MethodGet, "/api/v1/tasks/aa-1", "", http.StatusOK, ""))
					for _, field := range []string{"stranded_lease", "live_leases", "attention"} {
						g, f, was := mustJSON(t, got[field]), mustJSON(t, fresh[field]), mustJSON(t, before[field])
						if g != f || f != was {
							t.Errorf("undo %d: the answer's %s is %s, but the database after the undo says %s (and %s before the change)",
								at, field, g, f, was)
						}
					}
					if again := write(key); again != body {
						t.Errorf("undo %d: the replay answered %s, want %s", at, again, body)
					}
				}
			})
		}
		for _, q := range leaseFieldsTeardown {
			if err := b.sql(q)(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
	})
}
