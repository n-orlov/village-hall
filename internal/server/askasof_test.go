package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/n-orlov/village-hall/internal/asks"
	"github.com/n-orlov/village-hall/internal/audit"
)

// A wait whose until has passed by the time the server handles it answers at
// once with the ask as it stood at until: an answer or withdrawal committed
// after until (its transaction stamped before until, as when it held the writer
// across it) leaves the ask open, with none of the end's fields, though it is
// committed when the server reads it; one committed before until is the
// answer. Both databases.
func TestAWaitWhoseUntilHasPassedAnswersWithTheAskAsItStoodAtUntil(t *testing.T) {
	t.Parallel()
	forEachLeg(t, func(t *testing.T, _ string, dbs databases) {
		st := openStore(t, dbs.New(t))
		if err := st.Migrate(context.Background()); err != nil {
			t.Fatal(err)
		}
		r, _ := askRig(t, st, newToken(t, st), newTestClock(), time.Hour)
		for _, c := range []struct {
			withdraw, afterUntil bool
			want                 string
		}{
			{false, true, "open"}, {true, true, "open"},
			{false, false, "answered"}, {true, false, "withdrawn"},
		} {
			ref := raisePickAsk(t, r)
			until := time.Now()
			ender := &asks.Store{Store: st, Now: func() time.Time { return until.Add(-time.Second) }}
			if !c.afterUntil {
				until = time.Now().Add(-time.Hour) // replaced once the end commits
			}
			var err error
			if c.withdraw {
				_, err = ender.Withdraw(context.Background(), audit.Actor{Handle: "claude@host"}, "key:x", ref, "moved on")
			} else {
				_, err = ender.Answer(context.Background(), audit.Actor{Handle: "nik@host", Operator: true}, "key:x", ref, asks.Reply{Picks: []string{"pg"}, Note: "late"})
			}
			if err != nil {
				t.Fatal(err)
			}
			if !c.afterUntil {
				until = time.Now()
			}
			started := time.Now()
			resp := r.do(http.MethodGet, "/api/v1/asks/"+ref+"?wait="+untilQuery("5", until), "", r.token)
			b, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			var doc map[string]any
			_ = json.Unmarshal(b, &doc)
			_, answered := doc["answered_at"]
			_, withdrawn := doc["withdrawn_at"]
			_, answer := doc["answer"]
			_, picks := doc["picks"]
			_, note := doc["note"]
			if resp.StatusCode != http.StatusOK || doc["state"] != c.want || time.Since(started) > 2*time.Second {
				t.Errorf("%+v: got %d %v after %s, want 200 %q at once", c, resp.StatusCode, doc["state"], time.Since(started), c.want)
			}
			if c.want == "open" && (answered || withdrawn || answer || picks || note) {
				t.Errorf("%+v: the open ask carries its later end: %s", c, b)
			}
			if c.want == "answered" && (doc["answer"] != "Picked: pg. late" || doc["note"] != "late" || !reflect.DeepEqual(doc["picks"], []any{"pg"})) {
				t.Errorf("%+v: the ask answered in time lacks its answer, picks or note: %s", c, b)
			}
		}
	})
}

// raisePickAsk raises a poll ask with options and returns its ref.
func raisePickAsk(t *testing.T, r *rig) string {
	t.Helper()
	resp := r.do(http.MethodPost, "/api/v1/asks", `{"question":"Which one?","mode":"poll","options":["pg","sqlite"]}`, r.token)
	defer func() { _ = resp.Body.Close() }()
	var doc struct{ Ref string }
	if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("raise = %d, %v", resp.StatusCode, err)
	}
	return doc.Ref
}
