package access

import (
	"context"
	"slices"
)

// Role is what a subject may do somewhere. The roles are ordered: each may do
// what every lower one may.
type Role int

// The roles, lowest first. None is no access.
const (
	None Role = iota
	Viewer
	Agent
	Operator
	Admin
)

var roleNames = []string{"none", "viewer", "agent", "operator", "admin"}

// String is the role as a grant stores it, or "none".
func (r Role) String() string { return roleNames[r] }

// ParseRole is the role a grant or a key stores as name; any other text is None.
func ParseRole(name string) Role {
	return Role(max(slices.Index(roleNames, name), 0))
}

// The kinds of a scope: a person's grant has one of the first three, a key
// follows its owner or is narrowed to initiatives or tags.
const (
	ScopeAll         = "all"
	ScopeInitiatives = "initiatives"
	ScopeTags        = "tags"
	ScopeFollow      = "follow"
)

// Grant is one grant of a person. Members are the initiative ids of a scope by
// initiatives, the tags of a scope by tags, and none for `all`.
type Grant struct {
	Role    Role
	Scope   string
	Members []string
}

// Key is what a key carries itself. Members are as a Grant's, and none for
// ScopeFollow.
type Key struct {
	Role     Role
	Scope    string
	Members  []string
	Delegate bool
	Prefix   string
}

// Initiative is what a scope looks at in one initiative.
type Initiative struct {
	ID   string
	Tags []string
}

// covers reports whether a scope of the kind scope with members takes in ini.
func covers(scope string, members []string, ini Initiative) bool {
	switch scope {
	case ScopeAll, ScopeFollow:
		return true
	case ScopeInitiatives:
		return slices.Contains(members, ini.ID)
	case ScopeTags:
		return slices.ContainsFunc(ini.Tags, func(tag string) bool { return slices.Contains(members, tag) })
	}
	return false
}

// roles are the two roles that count in one place: the subject's own, and that
// of the person behind it (the person itself, or a key's owner).
type roles struct{ subject, person Role }

// rolesFor is the roles where the person is person and covered says whether the
// key, if there is one, takes the place in. A key has the lower of its own role
// and its owner's, and none where either does not cover the place.
func rolesFor(person Role, key *Key, covered bool) roles {
	switch {
	case key == nil:
		return roles{person, person}
	case !covered:
		return roles{None, person}
	}
	return roles{min(key.Role, person), person}
}

// Access is what one subject may do, as it was when it was computed. The zero
// Access may do nothing.
type Access struct {
	person   string
	delegate bool
	prefix   string
	// all are the roles under scope `all`: what counts for an item of no
	// initiative, and for every initiative that in does not name.
	all roles
	// in holds the roles of each initiative where the person has one and a
	// grant or the key names it.
	in map[string]roles
	// granted is the highest role a grant gives the subject in any scope,
	// whether or not an initiative is in that scope now.
	granted Role
}

// Compute is the access of the person called person holding grants, or, with
// key, of that key of theirs. initiatives are those a scope by initiatives or
// by tags may take in; a subject whose grants are all of scope `all`, with a
// key that follows them or none, needs none.
func Compute(person string, grants []Grant, key *Key, initiatives []Initiative) Access {
	a := Access{person: person, in: map[string]roles{}}
	if key != nil {
		a.delegate, a.prefix = key.Delegate, key.Prefix
	}
	a.granted = highest(grants, func(Grant) bool { return true })
	if key != nil {
		a.granted = min(a.granted, key.Role)
	}
	a.all = rolesFor(highest(grants, func(g Grant) bool { return g.Scope == ScopeAll }),
		key, key != nil && key.Scope == ScopeFollow)
	for _, ini := range initiatives {
		role := highest(grants, func(g Grant) bool { return covers(g.Scope, g.Members, ini) })
		if role > None {
			a.in[ini.ID] = rolesFor(role, key, key != nil && covers(key.Scope, key.Members, ini))
		}
	}
	return a
}

// highest is the highest role of the grants that pass, or None.
func highest(grants []Grant, pass func(Grant) bool) Role {
	role := None
	for _, g := range grants {
		if pass(g) {
			role = max(role, g.Role)
		}
	}
	return role
}

func (a Access) at(initiativeID string) roles {
	if r, ok := a.in[initiativeID]; ok {
		return r
	}
	return a.all
}

// Role is the subject's role in the initiative of that id.
func (a Access) Role(initiativeID string) Role { return a.at(initiativeID).subject }

// PersonRole is the role in that initiative of the person behind the subject:
// the person itself, or the owner of a key, whatever the key's own grant.
func (a Access) PersonRole(initiativeID string) Role { return a.at(initiativeID).person }

// AllRole is the subject's role under scope `all`, which judges what belongs to
// no initiative; None for a limited subject.
func (a Access) AllRole() Role { return a.all.subject }

// Full reports whether the subject's scope is `all`: nothing is outside it.
// Every other subject is limited.
func (a Access) Full() bool { return a.all.subject > None }

// Highest is the highest role the subject has anywhere.
func (a Access) Highest() Role {
	role := a.all.subject
	for _, r := range a.in {
		role = max(role, r.subject)
	}
	return role
}

// Granted is the highest role a grant gives the subject in any scope, limited
// by a key's own role. Unlike Highest it does not ask whether an initiative is
// in that scope now: it judges what may make one.
func (a Access) Granted() Role { return a.granted }

// MayRelay reports whether there is a place where the subject may relay what
// its owner does as operator: a delegate key, of role agent or above there, of
// an owner who is operator or above there.
func (a Access) MayRelay() bool {
	relays := func(r roles) bool { return r.subject >= Agent && r.person >= Operator }
	if !a.delegate {
		return false
	}
	for _, r := range a.in {
		if relays(r) {
			return true
		}
	}
	return relays(a.all)
}

// Readable are the ids, sorted, of the initiatives a limited subject has a role
// in. It is nil for a subject with full access, which reads every one.
func (a Access) Readable() []string {
	if a.Full() {
		return nil
	}
	ids := []string{}
	for id, r := range a.in {
		if r.subject > None {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

// Person is the handle of the person behind the subject: the person itself, or
// the owner of a key. Empty when there is none.
func (a Access) Person() string { return a.person }

// Delegate reports whether the subject is a key that may act for its owner.
func (a Access) Delegate() bool { return a.delegate }

// Prefix is what the handles of a key start with; empty for no prefix and for a
// person.
func (a Access) Prefix() string { return a.prefix }

type contextKey struct{}

// With returns ctx carrying a, the access of the request it belongs to.
func With(ctx context.Context, a Access) context.Context {
	return context.WithValue(ctx, contextKey{}, a)
}

// From is the access ctx carries. The context of work that belongs to no
// request (the sweeper, the command line on the database) carries none.
func From(ctx context.Context) (Access, bool) {
	a, ok := ctx.Value(contextKey{}).(Access)
	return a, ok
}

// Limit is what the reads made under ctx are confined to: the initiatives of
// ids, when limited is true. With full access, or with no access carried,
// limited is false and a read adds no condition.
func Limit(ctx context.Context) (ids []string, limited bool) {
	a, ok := From(ctx)
	if !ok || a.Full() {
		return nil, false
	}
	return a.Readable(), true
}
