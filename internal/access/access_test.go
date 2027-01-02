package access_test

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/n-orlov/village-hall/internal/access"
)

// The three initiatives of the table: A is tagged red, B blue and green, and C
// has no tag.
var hall = []access.Initiative{{ID: "A", Tags: []string{"red"}}, {ID: "B", Tags: []string{"blue", "green"}}, {ID: "C"}}

func onAll(r access.Role) access.Grant { return access.Grant{Role: r, Scope: access.ScopeAll} }

func onList(r access.Role, ids ...string) access.Grant {
	return access.Grant{Role: r, Scope: access.ScopeInitiatives, Members: ids}
}

func onTags(r access.Role, tags ...string) access.Grant {
	return access.Grant{Role: r, Scope: access.ScopeTags, Members: tags}
}

var owners = map[string][]access.Grant{
	"admin":                      {onAll(access.Admin)},
	"all":                        {onAll(access.Operator)},
	"initiatives":                {onList(access.Operator, "A", "B")},
	"tags":                       {onTags(access.Operator, "blue")},
	"two grants, limited":        {onList(access.Viewer, "A", "B"), onTags(access.Operator, "red")},
	"two grants, all and a list": {onAll(access.Viewer), onList(access.Operator, "A")},
}

// rolesOf writes the role of a under scope all and in A, B and C, one letter
// each: none (-), viewer, agent, operator, admin (m).
func rolesOf(a access.Access) string {
	letters := map[access.Role]string{access.None: "-", access.Viewer: "v", access.Agent: "a", access.Operator: "o", access.Admin: "m"}
	out := letters[a.AllRole()]
	for _, id := range []string{"A", "B", "C"} {
		out += letters[a.Role(id)]
	}
	return out
}

func TestTheAccessOfAPersonIsTheHighestRoleOfTheGrantsThatCover(t *testing.T) {
	for owner, want := range map[string]string{
		"admin":                      "mmmm",
		"all":                        "oooo",
		"initiatives":                "-oo-",
		"tags":                       "--o-",
		"two grants, limited":        "-ov-",
		"two grants, all and a list": "vovv",
	} {
		a := access.Compute("pat", owners[owner], nil, hall)
		if got := rolesOf(a); got != want {
			t.Errorf("owner %s: roles = %s, want %s", owner, got, want)
		}
		if full := want[0] != '-'; a.Full() != full {
			t.Errorf("owner %s: full = %v, want %v", owner, a.Full(), full)
		}
		if a.Delegate() || a.Prefix() != "" || a.Person() != "pat" {
			t.Errorf("owner %s: delegate %v, prefix %q, person %q of a person", owner, a.Delegate(), a.Prefix(), a.Person())
		}
	}
}

// Each cell is the roles of a key of that scope with role viewer, agent,
// operator and admin, in that order.
func TestTheAccessOfAKeyIsTheOverlapWithItsOwner(t *testing.T) {
	scopes := map[string]access.Key{
		"follow":      {Scope: access.ScopeFollow},
		"initiatives": {Scope: access.ScopeInitiatives, Members: []string{"A", "C"}},
		"tags":        {Scope: access.ScopeTags, Members: []string{"blue"}},
	}
	for _, c := range []struct {
		owner, scope, want string
		full               bool
	}{
		{"admin", "follow", "vvvv aaaa oooo mmmm", true},
		{"admin", "initiatives", "-v-v -a-a -o-o -m-m", false},
		{"admin", "tags", "--v- --a- --o- --m-", false},
		{"all", "follow", "vvvv aaaa oooo oooo", true},
		{"all", "initiatives", "-v-v -a-a -o-o -o-o", false},
		{"all", "tags", "--v- --a- --o- --o-", false},
		{"initiatives", "follow", "-vv- -aa- -oo- -oo-", false},
		{"initiatives", "initiatives", "-v-- -a-- -o-- -o--", false},
		{"initiatives", "tags", "--v- --a- --o- --o-", false},
		{"tags", "follow", "--v- --a- --o- --o-", false},
		{"tags", "initiatives", "---- ---- ---- ----", false},
		{"tags", "tags", "--v- --a- --o- --o-", false},
		{"two grants, limited", "follow", "-vv- -av- -ov- -ov-", false},
		{"two grants, limited", "initiatives", "-v-- -a-- -o-- -o--", false},
		{"two grants, limited", "tags", "--v- --v- --v- --v-", false},
		{"two grants, all and a list", "follow", "vvvv vavv vovv vovv", true},
		{"two grants, all and a list", "initiatives", "-v-v -a-v -o-v -o-v", false},
		{"two grants, all and a list", "tags", "--v- --v- --v- --v-", false},
	} {
		for i, role := range []access.Role{access.Viewer, access.Agent, access.Operator, access.Admin} {
			key := scopes[c.scope]
			key.Role, key.Delegate, key.Prefix = role, true, "team-"
			a := access.Compute("pat", owners[c.owner], &key, hall)
			if got, want := rolesOf(a), strings.Fields(c.want)[i]; got != want {
				t.Errorf("owner %s, key %s %s: roles = %s, want %s", c.owner, c.scope, role, got, want)
			}
			if a.Full() != c.full {
				t.Errorf("owner %s, key %s %s: full = %v, want %v", c.owner, c.scope, role, a.Full(), c.full)
			}
			if !a.Delegate() || a.Prefix() != "team-" || a.Person() != "pat" {
				t.Errorf("owner %s, key %s %s: delegate %v, prefix %q, person %q", c.owner, c.scope, role, a.Delegate(), a.Prefix(), a.Person())
			}
		}
	}
}

func TestAnOwnerDemotedAfterTheKeyWasMadeLowersTheKey(t *testing.T) {
	key := &access.Key{Role: access.Operator, Scope: access.ScopeFollow}
	for _, c := range []struct {
		grants []access.Grant
		want   string
	}{
		{[]access.Grant{onAll(access.Operator)}, "oooo"},
		{[]access.Grant{onAll(access.Viewer)}, "vvvv"},
		{[]access.Grant{onList(access.Agent, "B")}, "--a-"},
		{nil, "----"},
	} {
		a := access.Compute("pat", c.grants, key, hall)
		if got := rolesOf(a); got != c.want {
			t.Errorf("owner with %v: roles = %s, want %s", c.grants, got, c.want)
		}
	}
}

func TestThePersonRoleIsTheOwnersWhateverTheKeysOwn(t *testing.T) {
	key := &access.Key{Role: access.Agent, Scope: access.ScopeInitiatives, Members: []string{"A"}}
	a := access.Compute("pat", []access.Grant{onAll(access.Viewer), onList(access.Operator, "A", "B")}, key, hall)
	for id, want := range map[string][2]access.Role{
		"A": {access.Agent, access.Operator},
		"B": {access.None, access.Operator},
		"C": {access.None, access.Viewer},
	} {
		if got := [2]access.Role{a.Role(id), a.PersonRole(id)}; got != want {
			t.Errorf("%s: subject and person = %v, want %v", id, got, want)
		}
	}
}

func TestHighestAndReadable(t *testing.T) {
	for _, c := range []struct {
		name     string
		access   access.Access
		highest  access.Role
		readable []string
	}{
		{"nothing", access.Access{}, access.None, []string{}},
		{"a scope that matches nothing", access.Compute("pat", []access.Grant{onTags(access.Operator, "gone")}, nil, hall), access.None, []string{}},
		{"limited", access.Compute("pat", []access.Grant{onList(access.Viewer, "C"), onTags(access.Agent, "red")}, nil, hall), access.Agent, []string{"A", "C"}},
		{"an owner who reads more than its key", access.Compute("pat", []access.Grant{onAll(access.Admin)},
			&access.Key{Role: access.Viewer, Scope: access.ScopeInitiatives, Members: []string{"B"}}, hall), access.Viewer, []string{"B"}},
		{"full, higher in one place", access.Compute("pat", owners["two grants, all and a list"], nil, hall), access.Operator, nil},
		{"full", access.Compute("pat", owners["all"], nil, nil), access.Operator, nil},
	} {
		if got := c.access.Highest(); got != c.highest {
			t.Errorf("%s: highest = %s, want %s", c.name, got, c.highest)
		}
		if got := c.access.Readable(); !reflect.DeepEqual(got, c.readable) {
			t.Errorf("%s: readable = %#v, want %#v", c.name, got, c.readable)
		}
	}
}

func TestLimitConfinesOnlyALimitedSubject(t *testing.T) {
	ctx := context.Background()
	if a, ok := access.From(ctx); ok {
		t.Errorf("From a bare context = %v", a)
	}
	for _, c := range []struct {
		name    string
		ctx     context.Context
		ids     []string
		limited bool
	}{
		{"no access carried", ctx, nil, false},
		{"full access", access.With(ctx, access.Compute("pat", owners["all"], nil, nil)), nil, false},
		{"limited", access.With(ctx, access.Compute("pat", owners["initiatives"], nil, hall)), []string{"A", "B"}, true},
		{"no access at all", access.With(ctx, access.Access{}), []string{}, true},
	} {
		ids, limited := access.Limit(c.ctx)
		if limited != c.limited || !reflect.DeepEqual(ids, c.ids) {
			t.Errorf("%s: Limit = %#v, %v; want %#v, %v", c.name, ids, limited, c.ids, c.limited)
		}
	}
}

func TestRoleNames(t *testing.T) {
	for _, name := range []string{"none", "viewer", "agent", "operator", "admin"} {
		if got := access.ParseRole(name).String(); got != name {
			t.Errorf("ParseRole(%q) = %q", name, got)
		}
	}
	if got := access.ParseRole("root"); got != access.None {
		t.Errorf(`ParseRole("root") = %s, want none`, got)
	}
}

// Granted is the highest role a grant gives in any scope, whether or not an
// initiative is in it, under a key's own role.
func TestGrantedAsksTheGrantsNotTheInitiatives(t *testing.T) {
	t.Parallel()
	grants := []access.Grant{{Role: access.Viewer, Scope: access.ScopeAll}, {Role: access.Operator, Scope: access.ScopeTags, Members: []string{"unused"}}}
	person := access.Compute("alice-op", grants, nil, nil)
	if person.Granted() != access.Operator || person.Highest() != access.Viewer {
		t.Errorf("person: granted %v, highest %v", person.Granted(), person.Highest())
	}
	key := access.Compute("alice-op", grants, &access.Key{Role: access.Agent, Scope: access.ScopeFollow}, nil)
	if key.Granted() != access.Agent {
		t.Errorf("key: granted %v, want agent", key.Granted())
	}
	if got := (access.Access{}).Granted(); got != access.None {
		t.Errorf("no access: granted %v", got)
	}
}

// A delegate may relay where it is at least agent and its owner at least
// operator: under `all`, or in one initiative.
func TestMayRelayNeedsADelegateAndAnOperatorOwnerSomewhere(t *testing.T) {
	t.Parallel()
	inOne := []access.Grant{{Role: access.Operator, Scope: access.ScopeInitiatives, Members: []string{"I1"}}}
	ini := []access.Initiative{{ID: "I1"}}
	all := func(r access.Role) []access.Grant { return []access.Grant{{Role: r, Scope: access.ScopeAll}} }
	for name, c := range map[string]struct {
		grants []access.Grant
		key    *access.Key
		want   bool
	}{
		"delegate of an operator":       {all(access.Operator), &access.Key{Role: access.Agent, Scope: access.ScopeFollow, Delegate: true}, true},
		"operator in one initiative":    {inOne, &access.Key{Role: access.Agent, Scope: access.ScopeFollow, Delegate: true}, true},
		"no delegate":                   {all(access.Operator), &access.Key{Role: access.Agent, Scope: access.ScopeFollow}, false},
		"no delegate, one initiative":   {inOne, &access.Key{Role: access.Agent, Scope: access.ScopeFollow}, false},
		"owner is an agent":             {all(access.Agent), &access.Key{Role: access.Agent, Scope: access.ScopeFollow, Delegate: true}, false},
		"key is a viewer":               {all(access.Operator), &access.Key{Role: access.Viewer, Scope: access.ScopeFollow, Delegate: true}, false},
		"key covers none of the grants": {inOne, &access.Key{Role: access.Agent, Scope: access.ScopeInitiatives, Members: []string{"I2"}, Delegate: true}, false},
		"a person":                      {all(access.Admin), nil, false},
	} {
		if got := access.Compute("alice-op", c.grants, c.key, ini).MayRelay(); got != c.want {
			t.Errorf("%s: MayRelay %v, want %v", name, got, c.want)
		}
	}
}
