package server

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/n-orlov/village-hall/internal/store"
)

// readyBoard is a board with no sweeper (nothing writes between the requests):
// initiative aa with tasks aa-1 to aa-5. Each lease is started first and only
// then backdated, because starting a lease expires the due ones.
type readyBoard struct {
	*keyServer
	t *testing.T
}

func newReadyBoard(t *testing.T, dbs databases) readyBoard {
	t.Helper()
	s := newKeyServerOn(t, dbs.New(t), keyServerBuild)
	s.create("aa", "")
	for i := 1; i <= 5; i++ {
		s.task(fmt.Sprintf(`{"initiative":"aa","title":"task %d"}`, i))
	}
	return readyBoard{s, t}
}

func (b readyBoard) start(task string) {
	b.t.Helper()
	if rec := b.send(http.MethodPost, "/api/v1/leases", fmt.Sprintf(`{"task":%q,"intent":"work"}`, task), "codex@host"); rec.Code != http.StatusCreated {
		b.t.Fatalf("lease on %s = %d %s", task, rec.Code, rec.Body)
	}
}

// runOut backdates the deadline of lease n by a minute, leaving its state live.
func (b readyBoard) runOut(n int) {
	b.t.Helper()
	if _, err := b.st.Writer().ExecContext(context.Background(), b.st.Dialect().Rebind(`UPDATE leases SET expires_at = ? WHERE n = ?`),
		store.EncodeTime(time.Now().Add(-time.Minute)), n); err != nil {
		b.t.Fatal(err)
	}
}

// listed is the refs the list keeps for a ready value, in the list's order.
func (b readyBoard) listed(ready bool) map[string]bool {
	b.t.Helper()
	rec := b.send(http.MethodGet, fmt.Sprintf("/api/v1/tasks?ready=%v&limit=100", ready), "", "claude@host")
	if rec.Code != http.StatusOK {
		b.t.Fatalf("list ready=%v = %d %s", ready, rec.Code, rec.Body)
	}
	out := map[string]bool{}
	items, _ := decode(b.t, rec)["items"].([]any)
	for _, it := range items {
		out[it.(map[string]any)["ref"].(string)] = true
	}
	return out
}

// strandedOf reports whether a task document carries the stranded reason and the stranded_lease object, and fails
// unless the two agree.
func strandedOf(t *testing.T, doc map[string]any) bool {
	t.Helper()
	_, object := doc["stranded_lease"]
	reason := false
	reasons, _ := doc["attention"].([]any)
	for _, r := range reasons {
		reason = reason || r.(map[string]any)["reason"] == "stranded"
	}
	if object != reason {
		t.Errorf("%v: stranded_lease present = %v but the stranded reason present = %v", doc["ref"], object, reason)
	}
	return object
}

// TestATaskDocumentIsNeverReadyAndStrandedOnItsFirstReadOnEveryLeg: the lease deadline of aa-1 passed and nothing
// marked it expired yet, and the GET is the first request of the case. That GET is judged against the effective
// lease state (a live lease past its deadline is expired), so the task is stranded and not ready, and the list and the count of ready tasks agree with
// the document, on both database legs. The cases beyond the first are of the same rule: a stranded task that was
// already marked, a live lease still in time, a lease that ended, a task with no lease, and the answer of an
// operation that must not write.
func TestATaskDocumentIsNeverReadyAndStrandedOnItsFirstReadOnEveryLeg(t *testing.T) {
	forEachLeg(t, func(t *testing.T, _ string, dbs databases) {
		cases := []struct {
			name                 string
			arrange              func(b readyBoard)
			stranded, ready, act bool // aa-1's document
		}{
			{"deadline passed, expiry not written", func(b readyBoard) { b.start("aa-1"); b.runOut(1) }, true, false, false},
			{"deadline passed, expiry already written", func(b readyBoard) {
				b.start("aa-1")
				b.runOut(1)
				b.start("aa-2") // expires the due lease of aa-1
			}, true, false, false},
			{"deadline not reached", func(b readyBoard) { b.start("aa-1") }, false, false, true},
			{"lease ended in time", func(b readyBoard) {
				b.start("aa-1")
				if rec := b.send(http.MethodPost, "/api/v1/leases/L1/end", "", "codex@host"); rec.Code != http.StatusOK {
					t.Fatalf("end = %d %s", rec.Code, rec.Body)
				}
			}, false, true, false},
			{"stranded lease acknowledged", func(b readyBoard) {
				b.start("aa-1")
				b.runOut(1)
				b.start("aa-2") // expires the due lease of aa-1
				if rec := b.send(http.MethodPost, "/api/v1/leases/L1/ack", "", "claude@host"); rec.Code != http.StatusOK {
					t.Fatalf("ack = %d %s", rec.Code, rec.Body)
				}
			}, false, true, false},
			{"no lease at all", func(readyBoard) {}, false, true, false},
		}
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				t.Parallel() // each case has a board of its own
				b := newReadyBoard(t, dbs)
				c.arrange(b)
				// the second task is due too in the case that started it: it is judged with the same rule
				secondDue := c.name == "deadline passed, expiry already written"
				if secondDue {
					b.runOut(2)
				}
				rec := b.send(http.MethodGet, "/api/v1/tasks/aa-1", "", "claude@host")
				if rec.Code != http.StatusOK {
					t.Fatalf("GET aa-1 = %d %s", rec.Code, rec.Body)
				}
				doc := decode(t, rec)
				if got := doc["ready"]; got != c.ready {
					t.Errorf("document ready = %v, want %v", got, c.ready)
				}
				if got := strandedOf(t, doc); got != c.stranded {
					t.Errorf("document stranded = %v, want %v", got, c.stranded)
				}
				if got := doc["active"]; got != c.act {
					t.Errorf("document active = %v, want %v", got, c.act)
				}
				// a stranded task is never ready, whichever read came first
				if doc["ready"] == true && strandedOf(t, doc) {
					t.Errorf("a stranded task is ready: %s", rec.Body)
				}
				// the next read says the same: the expiry the first read wrote changes nothing
				again := decode(t, b.send(http.MethodGet, "/api/v1/tasks/aa-1", "", "claude@host"))
				if again["ready"] != doc["ready"] || strandedOf(t, again) != c.stranded {
					t.Errorf("second read ready=%v stranded=%v, first read ready=%v stranded=%v", again["ready"], strandedOf(t, again), doc["ready"], c.stranded)
				}
				// the list and the count say the same as the document
				wantListed := c.ready
				if got := b.listed(true)["aa-1"]; got != wantListed {
					t.Errorf("list ready=true keeps aa-1 = %v, want %v", got, wantListed)
				}
				if got := b.listed(false)["aa-1"]; got == wantListed {
					t.Errorf("list ready=false keeps aa-1 = %v, want %v", got, !wantListed)
				}
				if n, m := b.counted("?ready=true"), len(b.listed(true)); n != m {
					t.Errorf("count ready=true = %d, the list has %d", n, m)
				}
				// a task the lease never touched stays ready
				if got := decode(t, b.send(http.MethodGet, "/api/v1/tasks/aa-5", "", "claude@host"))["ready"]; got != true {
					t.Errorf("aa-5 ready = %v, want true", got)
				}
			})
		}
	})
}

// TestTheAnswerOfAWriteReadsTheSameEffectiveLeaseStateOnEveryLeg: the move answer reads without expiring leases, and
// the lease of aa-1 ran out without being marked. The document is stranded and not ready, as the plain read says
// afterwards, and so is the task a patch answers for.
func TestTheAnswerOfAWriteReadsTheSameEffectiveLeaseStateOnEveryLeg(t *testing.T) {
	forEachLeg(t, func(t *testing.T, _ string, dbs databases) {
		for _, c := range []struct{ name, method, path, body string }{
			{"move", http.MethodPost, "/api/v1/tasks/aa-1/move", `{"bottom":true}`},
			{"move in place", http.MethodPost, "/api/v1/tasks/aa-1/move", `{"top":true}`},
			{"patch", http.MethodPatch, "/api/v1/tasks/aa-1", `{"title":"renamed"}`},
		} {
			t.Run(c.name, func(t *testing.T) {
				t.Parallel() // each case has a board of its own
				b := newReadyBoard(t, dbs)
				b.start("aa-1")
				b.runOut(1)
				doc := decode(t, b.send(c.method, c.path, c.body, "mover@laptop"))
				if doc["ready"] != false || !strandedOf(t, doc) {
					t.Errorf("%s answer ready=%v stranded=%v, want not ready and stranded", c.name, doc["ready"], strandedOf(t, doc))
				}
				after := decode(t, b.send(http.MethodGet, "/api/v1/tasks/aa-1", "", "claude@host"))
				if after["ready"] != doc["ready"] || strandedOf(t, after) != strandedOf(t, doc) {
					t.Errorf("the next read says ready=%v stranded=%v, the answer said ready=%v stranded=%v", after["ready"], strandedOf(t, after), doc["ready"], strandedOf(t, doc))
				}
			})
		}
	})
}
