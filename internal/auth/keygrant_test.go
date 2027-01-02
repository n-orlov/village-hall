package auth

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/n-orlov/village-hall/internal/domain"
)

// grantHall is a store with the people pat (`operator` on the initiative alpha,
// `viewer` on the tag blue) and sam (`admin`), the initiatives alpha (tagged
// red), beta (tagged blue) and gamma, and the configured person newcomer.
func grantHall(t *testing.T) Keys {
	t.Helper()
	k := newKeys(t, t0)
	k.People = []string{"newcomer"}
	for _, q := range []string{
		`INSERT INTO actors (id, handle, kind, first_seen_at, last_seen_at) VALUES ('PAT', 'pat', 'operator', 1, 1), ('SAM', 'sam', 'operator', 1, 1)`,
		`INSERT INTO initiatives (id, slug, title, created_by, created_at) VALUES ('A', 'alpha', 'a', 'SAM', 1), ('B', 'beta', 'b', 'SAM', 1), ('C', 'gamma', 'c', 'SAM', 1)`,
		`INSERT INTO initiative_tags (initiative_id, tag) VALUES ('A', 'red'), ('B', 'blue')`,
		`INSERT INTO grants (id, actor_id, role, scope, created_at, created_by) VALUES ('G1', 'PAT', 'operator', 'initiatives', 1, 't'), ('G2', 'PAT', 'viewer', 'tags', 1, 't'), ('G3', 'SAM', 'admin', 'all', 1, 't')`,
		`INSERT INTO grant_members (grant_id, member) VALUES ('G1', 'A'), ('G2', 'blue')`,
	} {
		if _, err := k.Store.Writer().Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	return k
}

func asked(role string) *string { return &role }

func TestAKeyAsksForItsGrantWithinItsOwners(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name, owner string
		ask         KeyAsk
		want        Key
	}{
		{"nothing", "pat", KeyAsk{}, Key{Role: "agent", Scope: "follow"}},
		{"a role and delegate", "pat", KeyAsk{Role: asked("operator"), Delegate: true}, Key{Role: "operator", Scope: "follow", Delegate: true}},
		{"a listed and a tagged initiative", "pat", KeyAsk{Initiatives: []string{"Beta", "alpha", "beta"}, Prefix: "x-"},
			Key{Role: "agent", Scope: "initiatives", Initiatives: []string{"alpha", "beta"}, Prefix: "x-"}},
		{"a tag of the owner's", "pat", KeyAsk{Tags: []string{" Blue "}, Prefix: "x-"}, Key{Role: "agent", Scope: "tags", Tags: []string{"blue"}, Prefix: "x-"}},
		{"any tag for an owner of everything", "sam", KeyAsk{Tags: []string{"green"}, Prefix: strings.Repeat("x", domain.MaxHandleLen)},
			Key{Role: "agent", Scope: "tags", Tags: []string{"green"}, Prefix: strings.Repeat("x", domain.MaxHandleLen)}},
		{"admin", "sam", KeyAsk{Role: asked("admin")}, Key{Role: "admin", Scope: "follow"}},
	} {
		k := grantHall(t)
		_, made, err := k.CreateOwned(ctx, "k", "admin-cli", c.owner, 0, c.ask)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		listed, err := k.Get(ctx, "k")
		if err != nil {
			t.Fatal(err)
		}
		for what, got := range map[string]Key{"made": made, "listed": listed} {
			got = Key{Role: got.Role, Scope: got.Scope, Initiatives: got.Initiatives, Tags: got.Tags, Delegate: got.Delegate, Prefix: got.Prefix}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("%s, %s: grant = %+v, want %+v", c.name, what, got, c.want)
			}
		}
	}
}

func TestARefusedKeyGrantWritesNothing(t *testing.T) {
	ctx := context.Background()
	k := grantHall(t)
	for _, c := range []struct {
		name, owner string
		ask         KeyAsk
		kind        error
		says        string
	}{
		{"an unknown role", "sam", KeyAsk{Role: asked("")}, ErrKeyGrantInvalid, "is not viewer"},
		{"both scopes", "sam", KeyAsk{Initiatives: []string{"alpha"}, Tags: []string{"red"}, Prefix: "x"}, ErrKeyGrantInvalid, "not both"},
		{"no initiative", "sam", KeyAsk{Initiatives: []string{}, Prefix: "x"}, ErrKeyGrantInvalid, "list of initiatives"},
		{"no tag", "sam", KeyAsk{Tags: []string{}, Prefix: "x"}, ErrKeyGrantInvalid, "list of tags"},
		{"a narrowed admin", "sam", KeyAsk{Role: asked("admin"), Tags: []string{"red"}, Prefix: "x"}, ErrKeyGrantInvalid, "not narrowed"},
		{"no prefix", "sam", KeyAsk{Tags: []string{"red"}}, ErrKeyGrantInvalid, "needs a handle prefix"},
		{"a long prefix", "sam", KeyAsk{Prefix: strings.Repeat("x", domain.MaxHandleLen+1)}, ErrKeyGrantInvalid, "no handle starts"},
		{"a bad tag", "sam", KeyAsk{Tags: []string{"a b"}, Prefix: "x"}, ErrKeyGrantInvalid, `tag "a b"`},
		{"a role above", "pat", KeyAsk{Role: asked("admin")}, ErrKeyGrantForbidden, "role admin is above"},
		{"a tag outside", "pat", KeyAsk{Tags: []string{"red"}, Prefix: "x"}, ErrKeyGrantForbidden, `tag "red"`},
		{"an initiative outside", "pat", KeyAsk{Initiatives: []string{"gamma"}, Prefix: "x"}, ErrGrantInitiative, `initiative "gamma" not found`},
		// The first refused slug is the one told, whether it exists or not.
		{"outside before unknown", "pat", KeyAsk{Initiatives: []string{"nowhere", "gamma"}, Prefix: "x"}, ErrGrantInitiative, `initiative "gamma" not found`},
		{"a person's start", "sam", KeyAsk{Prefix: "PA"}, ErrKeyPrefixTaken, "a person's handle"},
		{"a configured person's", "sam", KeyAsk{Prefix: "new"}, ErrKeyPrefixTaken, "a person's handle"},
	} {
		_, _, err := k.CreateOwned(ctx, "k", "admin-cli", c.owner, 0, c.ask)
		if !errors.Is(err, c.kind) || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v, want %v saying %q", c.name, err, c.kind, c.says)
		}
	}
	if keys, err := k.List(ctx); err != nil || len(keys) != 0 {
		t.Errorf("refused creations left %v (%v)", keys, err)
	}
}

func TestOnlyAnActiveKeyOfAnotherOwnerHoldsItsPrefix(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name  string
		end   func(Keys) error
		later time.Duration
		free  bool
	}{
		{"active", func(Keys) error { return nil }, 0, false},
		{"not yet expired", func(Keys) error { return nil }, 59 * time.Minute, false},
		{"expired", func(Keys) error { return nil }, time.Hour, true},
		{"revoked", func(k Keys) error { _, err := k.Revoke(ctx, "theirs"); return err }, 0, true},
	} {
		k := grantHall(t)
		if _, _, err := k.CreateOwned(ctx, "theirs", "admin-cli", "sam", time.Hour, KeyAsk{Prefix: "team-"}); err != nil {
			t.Fatal(err)
		}
		if err := c.end(k); err != nil {
			t.Fatal(err)
		}
		k.Now = func() time.Time { return t0.Add(c.later) }
		_, _, err := k.CreateOwned(ctx, "ours", "admin-cli", "pat", 0, KeyAsk{Prefix: "team-one-"})
		if c.free != (err == nil) || (err != nil && !errors.Is(err, ErrKeyPrefixTaken)) {
			t.Errorf("%s: %v, want free %v", c.name, err, c.free)
		}
		// The owner's own keys may overlap.
		if _, _, err := k.CreateOwned(ctx, "more", "admin-cli", "sam", 0, KeyAsk{Prefix: "team-two-"}); err != nil {
			t.Errorf("%s: the owner's own overlap: %v", c.name, err)
		}
	}
}

func TestAKeyWithoutAnOwnerTakesTheDefaultGrantOrDelegate(t *testing.T) {
	ctx := context.Background()
	k := newKeys(t, t0)
	for name, ask := range map[string]KeyAsk{"plain": {}, "named": {Role: asked("agent")}, "relay": {Delegate: true}} {
		_, key, err := k.CreateDefaultOwned(ctx, name, "admin-cli", "operator", 0, ask)
		if err != nil || key.Owner != "" || key.Role != "agent" || key.Delegate != ask.Delegate {
			t.Errorf("%s = %+v, %v", name, key, err)
		}
	}
	for name, ask := range map[string]KeyAsk{
		"viewer": {Role: asked("viewer")}, "prefixed": {Prefix: "x"}, "narrowed": {Tags: []string{"red"}, Prefix: "x"},
	} {
		if _, _, err := k.CreateDefaultOwned(ctx, name, "admin-cli", "operator", 0, ask); !errors.Is(err, ErrKeyGrantForbidden) {
			t.Errorf("%s = %v, want ErrKeyGrantForbidden", name, err)
		}
	}
}
