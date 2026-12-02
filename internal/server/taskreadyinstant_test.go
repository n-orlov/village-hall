package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/n-orlov/village-hall/internal/asks"
	"github.com/n-orlov/village-hall/internal/attention"
	"github.com/n-orlov/village-hall/internal/auth"
	"github.com/n-orlov/village-hall/internal/initiatives"
	"github.com/n-orlov/village-hall/internal/leases"
	"github.com/n-orlov/village-hall/internal/tasks"
)

// crossingClock reads before until it is armed. Armed with k, it reads before for its next k reads and after for
// every read past them, so a lease whose deadline lies between the two crosses it at the k+1th read of the clock,
// in the middle of whatever request is being answered.
type crossingClock struct {
	mu            sync.Mutex
	before, after time.Time
	left          int // reads of before left once armed; negative while not armed
}

func (c *crossingClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case c.left < 0:
		return c.before
	case c.left > 0:
		c.left--
		return c.before
	}
	return c.after
}

func (c *crossingClock) arm(k int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.left = k
}

// next disarms the clock and moves before on a second, so a lease started next is newer than every lease before it.
func (c *crossingClock) next() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.left = -1
	c.before = c.before.Add(time.Second)
}

// crossingBoard is a board with no sweeper whose every store reads one crossingClock: initiative aa with the one
// task aa-1, holding one live lease started at before, whose deadline lies before after.
type crossingBoard struct {
	t     *testing.T
	k     int // the position being read, which makes each patch a change
	h     http.Handler
	token string
	clock *crossingClock
}

func newCrossingBoard(t *testing.T, dbs databases) crossingBoard {
	t.Helper()
	st := openStore(t, dbs.New(t))
	if err := st.Migrate(context.Background()); err != nil {
		t.Fatal(err)
	}
	before := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	c := &crossingClock{before: before, after: before.Add(30 * 24 * time.Hour), left: -1}
	keys := &auth.Keys{Store: st}
	token, _, err := keys.Create(context.Background(), "caller", "admin-cli", 0)
	if err != nil {
		t.Fatal(err)
	}
	ls := &leases.Store{Store: st, Now: c.Now}
	h := NewHandler(ok, (&auth.Verifier{Store: st}).Verify, nil, keys, WithInitiatives(&initiatives.Store{Store: st, Now: c.Now}),
		WithTasks(&tasks.Store{Store: st, Now: c.Now}, ls), WithLeases(ls), WithAsks(&asks.Store{Store: st, Now: c.Now}),
		WithAttention(&attention.Store{Store: st, Now: c.Now}))
	b := crossingBoard{t: t, h: h, token: token, clock: c}
	b.must(http.MethodPost, "/api/v1/initiatives", `{"slug":"aa","title":"aa"}`, http.StatusCreated)
	b.must(http.MethodPost, "/api/v1/tasks", `{"initiative":"aa","title":"task 1"}`, http.StatusCreated)
	b.lease()
	return b
}

// lease starts a new live lease on aa-1 at before, newer than every lease before it (each of which has run out).
func (b crossingBoard) lease() {
	b.t.Helper()
	lease := b.must(http.MethodPost, "/api/v1/leases", `{"task":"aa-1","intent":"work"}`, http.StatusCreated)
	if !strings.Contains(lease, `"expires_at"`) {
		b.t.Fatalf("lease = %s", lease)
	}
}

func (b crossingBoard) send(method, path, body string) *httptest.ResponseRecorder {
	b.t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+b.token)
	r.Header.Set(ActorHeader, "codex@host")
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	b.h.ServeHTTP(rec, r)
	return rec
}

func (b crossingBoard) must(method, path, body string, want int) string {
	b.t.Helper()
	rec := b.send(method, path, body)
	if rec.Code != want {
		b.t.Fatalf("%s %s = %d %s", method, path, rec.Code, rec.Body)
	}
	return rec.Body.String()
}

// sameLeaseState fails unless the document of aa-1 judges its one lease in one state: live (active, not stranded)
// or run out (stranded, not active), never both and never neither, and in either state the task is not ready.
// It answers whether the lease was judged run out.
func sameLeaseState(t *testing.T, what string, doc map[string]any) bool {
	t.Helper()
	stranded := strandedOf(t, doc)
	active, _ := doc["active"].(bool)
	ready, _ := doc["ready"].(bool)
	live, _ := doc["live_leases"].([]any)
	if active == stranded {
		t.Errorf("%s: active = %v and stranded = %v: the document judged its one lease in two states (or none): %v",
			what, active, stranded, doc)
	}
	if active != (len(live) > 0) {
		t.Errorf("%s: active = %v with %d live leases", what, active, len(live))
	}
	if ready {
		t.Errorf("%s: ready = true for a task whose lease is live or stranded: %v", what, doc)
	}
	return stranded
}

// TestATaskDocumentJudgesALeaseThatRunsOutDuringTheRequestInOneStateOnEveryLeg: the only lease of aa-1 crosses its
// deadline in the middle of the request, after k reads of the clock, for every k from the first read to past the
// last one. Whatever k is, the task document judges ready, active, live_leases and the stranded reason against one
// effective lease state (SPEC 5.3, 6.4), on both database legs: the detail of the first GET (the finding's case),
// the list item of the first GET of the list (the finding's case), and, of the same rule, the answer of a write
// (PATCH), the answer of a move that must not write, and the ready filter of the list beside its own item. Each read
// keeps one board, and each position after the first starts a new lease, newer than the one the last left stranded.
func TestATaskDocumentJudgesALeaseThatRunsOutDuringTheRequestInOneStateOnEveryLeg(t *testing.T) {
	forEachLeg(t, func(t *testing.T, _ string, dbs databases) {
		reads := []struct {
			name string
			read func(b crossingBoard) map[string]any
		}{
			{"first GET of the task", func(b crossingBoard) map[string]any {
				return decodeBody(b.t, b.must(http.MethodGet, "/api/v1/tasks/aa-1", "", http.StatusOK))
			}},
			{"first GET of the list", func(b crossingBoard) map[string]any {
				return onlyItem(b.t, b.must(http.MethodGet, "/api/v1/tasks?limit=100", "", http.StatusOK))
			}},
			{"answer of a patch", func(b crossingBoard) map[string]any {
				return decodeBody(b.t, b.must(http.MethodPatch, "/api/v1/tasks/aa-1", fmt.Sprintf(`{"title":"renamed %d"}`, b.k), http.StatusOK))
			}},
			{"answer of a move that writes nothing", func(b crossingBoard) map[string]any {
				return decodeBody(b.t, b.must(http.MethodPost, "/api/v1/tasks/aa-1/move", `{"top":true}`, http.StatusOK))
			}},
			{"list filtered on ready=false", func(b crossingBoard) map[string]any {
				return onlyItem(b.t, b.must(http.MethodGet, "/api/v1/tasks?ready=false&limit=100", "", http.StatusOK))
			}},
		}
		for _, r := range reads {
			t.Run(r.name, func(t *testing.T) {
				t.Parallel()
				board := newCrossingBoard(t, dbs)
				for k := 0; k <= 8; k++ {
					t.Run(fmt.Sprintf("deadline crossed after %d reads of the clock", k), func(t *testing.T) {
						b := board
						b.t, b.k = t, k
						if k > 0 {
							// the last position left aa-1 stranded: a new lease, a second later, is its newest
							b.clock.next()
							b.lease()
						}
						b.clock.arm(k)
						doc := r.read(b)
						ranOut := sameLeaseState(t, r.name, doc)
						// the next read is past the deadline whatever k was: the lease is stranded from then on
						b.clock.arm(0)
						again := decodeBody(t, b.must(http.MethodGet, "/api/v1/tasks/aa-1", "", http.StatusOK))
						if !sameLeaseState(t, "the next GET", again) {
							t.Errorf("the next GET, wholly past the deadline, did not judge the lease stranded: %v (first read ran out = %v)", again, ranOut)
						}
						if got := b.must(http.MethodGet, "/api/v1/tasks?ready=true&limit=100", "", http.StatusOK); strings.Contains(got, `"aa-1"`) {
							t.Errorf("the ready list keeps the stranded aa-1: %s", got)
						}
					})
				}
			})
		}
	})
}

// onlyItem is the one item of a list answer, which must be aa-1's.
func onlyItem(t *testing.T, body string) map[string]any {
	t.Helper()
	items, _ := decodeBody(t, body)["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("list = %s, want aa-1 alone", body)
	}
	item := items[0].(map[string]any)
	if item["ref"] != "aa-1" {
		t.Fatalf("list = %s, want aa-1 alone", body)
	}
	return item
}
