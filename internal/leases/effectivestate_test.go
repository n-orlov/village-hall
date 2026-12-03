package leases_test

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/n-orlov/village-hall/internal/audit"
	"github.com/n-orlov/village-hall/internal/leases"
)

// pagedRefs pages a query with limit 1 at the instant now, without expiring anything, and returns the refs in order.
func pagedRefs(t *testing.T, e env, state string, now time.Time) []string {
	t.Helper()
	out := []string{}
	after := ""
	for page := 0; page < 10; page++ {
		p, err := e.S.ListAt(ctx, leases.Query{State: state, Limit: 1, After: after}, now)
		if err != nil {
			t.Fatalf("state=%s page %d: %v", state, page, err)
		}
		out = append(out, refsOf(p)...)
		if p.NextAfter == "" {
			return out
		}
		after = p.NextAfter
	}
	t.Fatalf("state=%s: more than ten pages of three leases: %v", state, out)
	return nil
}

func storedStates(t *testing.T, e env) map[string]string {
	t.Helper()
	rows, err := e.S.Store.Reader().QueryContext(ctx, `SELECT n, state FROM leases`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]string{}
	for rows.Next() {
		var n int
		var state string
		if err := rows.Scan(&n, &state); err != nil {
			t.Fatal(err)
		}
		out[fmt.Sprintf("L%d", n)] = state
	}
	return out
}

func expiredEvents(t *testing.T, e env) int {
	t.Helper()
	var n int
	if err := e.S.Store.Reader().QueryRowContext(ctx, e.S.Store.Dialect().Rebind(`SELECT count(*) FROM events WHERE type = ?`), leases.EventExpired).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// L1 and L3 are stored live and ran out a minute before the request instant, L2 is live. Nothing has recorded the
// expiry (ListAt and CurrentAt expire nothing), as when another transaction holds it uncommitted.
func TestALeaseStoredLivePastItsExpiryReadsExpiredAtTheRequestInstant(t *testing.T) {
	eachLeg(t, func(t *testing.T, leg string) {
		e := newEnvOn(t, leg)
		l1 := e.start(t, me, "aa-1", secs(60)).Lease
		e.start(t, bob, "aa-2", secs(3600))
		third := audit.Actor{Handle: "gemini@host"}
		e.start(t, third, "aa-1", secs(60))
		now := l1.ExpiresAt.Add(2 * time.Minute)

		for ref, want := range map[string]string{"L1": "expired", "L2": "live", "L3": "expired"} {
			l, err := e.S.CurrentAt(ctx, ref, now)
			if err != nil || l.State != want {
				t.Errorf("detail of %s = %q, %v; want %q", ref, l.State, err, want)
			}
		}
		// The deadline itself is not past: a lease is expired only once expires_at is before the instant.
		if l, err := e.S.CurrentAt(ctx, "L1", l1.ExpiresAt); err != nil || l.State != "live" {
			t.Errorf("detail of L1 at its deadline = %q, %v; want live", l.State, err)
		}
		if p, err := e.S.ListAt(ctx, leases.Query{State: leases.StateLive}, l1.ExpiresAt); err != nil || !reflect.DeepEqual(refsOf(p), []string{"L1", "L2", "L3"}) {
			t.Errorf("live at L1's deadline = %v, %v; want all three", refsOf(p), err)
		}
		if p, err := e.S.ListAt(ctx, leases.Query{State: leases.StateLive}, l1.ExpiresAt.Add(time.Second)); err != nil || !reflect.DeepEqual(refsOf(p), []string{"L2", "L3"}) {
			t.Errorf("live a second after L1's deadline = %v, %v; want L2 and L3", refsOf(p), err)
		}

		for _, tc := range []struct {
			state string
			want  []string
		}{
			{"", []string{"L2"}},
			{leases.StateLive, []string{"L2"}},
			{leases.StateExpired, []string{"L1", "L3"}},
			{leases.StateEnded, []string{}},
			{leases.StateAll, []string{"L1", "L2", "L3"}},
		} {
			p, err := e.S.ListAt(ctx, leases.Query{State: tc.state}, now)
			if err != nil || !reflect.DeepEqual(refsOf(p), tc.want) {
				t.Errorf("state=%q = %v, %v; want %v", tc.state, refsOf(p), err, tc.want)
			}
		}
		p, err := e.S.ListAt(ctx, leases.Query{State: leases.StateAll}, now)
		if err != nil {
			t.Fatal(err)
		}
		var states []string
		for _, l := range p.Items {
			states = append(states, l.State)
		}
		if want := []string{"expired", "live", "expired"}; !reflect.DeepEqual(states, want) {
			t.Errorf("states in state=all = %v, want %v", states, want)
		}

		// Paging with limit 1 neither skips nor repeats a lease.
		if got := pagedRefs(t, e, leases.StateLive, now); !reflect.DeepEqual(got, []string{"L2"}) {
			t.Errorf("paged live = %v, want [L2]", got)
		}
		if got := pagedRefs(t, e, leases.StateExpired, now); !reflect.DeepEqual(got, []string{"L1", "L3"}) {
			t.Errorf("paged expired = %v, want [L1 L3]", got)
		}

		if got := storedStates(t, e); got["L1"] != "live" || got["L3"] != "live" || expiredEvents(t, e) != 0 {
			t.Fatalf("a read at an instant recorded an expiry: stored %v, %d lease_expired events", got, expiredEvents(t, e))
		}
		// The ordinary read at that instant records each expiry once and answers the same.
		e.Clock.now = now
		p, err = e.S.List(ctx, leases.Query{State: leases.StateExpired})
		if err != nil || !reflect.DeepEqual(refsOf(p), []string{"L1", "L3"}) || expiredEvents(t, e) != 2 {
			t.Errorf("List expired = %v, %v with %d events; want L1 L3 and 2 events", refsOf(p), err, expiredEvents(t, e))
		}
		if p, err = e.S.List(ctx, leases.Query{State: leases.StateExpired}); err != nil || len(p.Items) != 2 || expiredEvents(t, e) != 2 {
			t.Errorf("second List expired = %v, %v with %d events; want the same two and no new event", refsOf(p), err, expiredEvents(t, e))
		}
	})
}
