package auth

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/n-orlov/village-hall/internal/access"
	"github.com/n-orlov/village-hall/internal/domain"
	"github.com/n-orlov/village-hall/internal/store"
)

// ScopeFollow is the scope of a key that is not narrowed: its owner's. A
// narrowed key has ScopeInitiatives or ScopeTags.
const ScopeFollow = access.ScopeFollow

// The kinds of a refused key grant. A refused creation writes nothing. An
// initiative that does not exist, or lies outside the owner's scope, is
// ErrGrantInitiative, so the two look the same.
var (
	// ErrKeyGrantInvalid is a grant that cannot be, whoever owns the key.
	ErrKeyGrantInvalid = errors.New("invalid key grant")
	// ErrKeyGrantForbidden is a grant that holds more than the key's owner has.
	ErrKeyGrantForbidden = errors.New("key grant above the owner's")
	// ErrKeyPrefixTaken is a handle prefix that is someone else's.
	ErrKeyPrefixTaken = errors.New("handle prefix taken")
)

// KeyAsk is what a new key is asked to carry. The zero value asks for the
// defaults: the lower of `agent` and the owner's highest role, following the
// owner, not a delegate, with no handle prefix. A nil Role, Initiatives or Tags
// was left out; an empty list that was given is refused.
type KeyAsk struct {
	Role        *string
	Initiatives []string
	Tags        []string
	Delegate    bool
	Prefix      string
}

// scope is the kind of the scope a asks for.
func (a KeyAsk) scope() string {
	switch {
	case a.Initiatives != nil:
		return ScopeInitiatives
	case a.Tags != nil:
		return ScopeTags
	}
	return ScopeFollow
}

// check refuses what no owner can be given and returns a with its tags
// normalised.
func (a KeyAsk) check() (KeyAsk, error) {
	if err := a.checkRole(); err != nil {
		return a, err
	}
	if err := a.checkScope(); err != nil {
		return a, err
	}
	if err := a.checkPrefix(); err != nil {
		return a, err
	}
	if a.Tags == nil {
		return a, nil
	}
	tags, err := grantTags(a.Tags)
	if err != nil {
		return a, refuse(ErrKeyGrantInvalid, "%v", err)
	}
	a.Tags = tags
	return a, nil
}

func (a KeyAsk) checkRole() error {
	if a.Role != nil && access.ParseRole(*a.Role) == access.None {
		return refuse(ErrKeyGrantInvalid, "role %q is not viewer, agent, operator or admin", *a.Role)
	}
	return nil
}

func (a KeyAsk) checkScope() error {
	switch {
	case a.Initiatives != nil && a.Tags != nil:
		return refuse(ErrKeyGrantInvalid, "a key is narrowed by initiatives or by tags, not both")
	case a.scope() == ScopeFollow:
		return nil
	case len(a.Initiatives)+len(a.Tags) == 0:
		return refuse(ErrKeyGrantInvalid, "an empty list of %s narrows to nothing: leave it out for a key that follows its owner", a.scope())
	case a.Role != nil && *a.Role == RoleAdmin:
		return refuse(ErrKeyGrantInvalid, "an admin key is not narrowed")
	case a.Prefix == "":
		return refuse(ErrKeyGrantInvalid, "a narrowed key needs a handle prefix")
	}
	return nil
}

func (a KeyAsk) checkPrefix() error {
	if a.Prefix == "" {
		return nil
	}
	if err := domain.ValidateHandle(a.Prefix); err != nil {
		return refuse(ErrKeyGrantInvalid, "no handle starts with the prefix: %v", err)
	}
	return nil
}

// grantKey gives row the grant ask names, as far as the person with the actor id
// owner may give it (empty: the key has no owner), and returns the members of
// its scope: initiative ids or tags. tx is the transaction that writes the key.
func (k Keys) grantKey(ctx context.Context, tx *sql.Tx, owner string, ask KeyAsk, row *Key) ([]string, error) {
	ask, err := ask.check()
	if err != nil {
		return nil, err
	}
	row.Scope, row.Delegate, row.Prefix, row.Tags = ask.scope(), ask.Delegate, ask.Prefix, ask.Tags
	if owner == "" {
		return nil, ownerlessGrant(ask, row)
	}
	grants, err := Grants{Store: k.Store}.load(ctx, tx, "a.id = ?", owner)
	if err != nil {
		return nil, fmt.Errorf("grants of the key's owner: %w", err)
	}
	if row.Role, err = keyRole(grants, ask); err != nil {
		return nil, err
	}
	if err := tagsWithin(grants, ask.Tags); err != nil {
		return nil, err
	}
	members, err := k.initiativesWithin(ctx, tx, grants, ask.Initiatives, row)
	if err != nil {
		return nil, err
	}
	return append(members, ask.Tags...), k.freePrefix(ctx, tx, owner, ask.Prefix)
}

// ownerlessGrant is the grant of a key that has no owner: the default one, with
// or without delegate.
func ownerlessGrant(ask KeyAsk, row *Key) error {
	if row.Scope != ScopeFollow || ask.Prefix != "" || (ask.Role != nil && *ask.Role != RoleAgent) {
		return refuse(ErrKeyGrantForbidden, "a key without an owner takes only the default grant, or delegate")
	}
	row.Role = RoleAgent
	return nil
}

// keyRole is the role of a key of an owner with grants, and refuses a role or a
// delegate above theirs.
func keyRole(grants []Grant, ask KeyAsk) (string, error) {
	highest := access.None
	for _, g := range grants {
		highest = max(highest, access.ParseRole(g.Role))
	}
	if highest == access.None {
		return "", refuse(ErrKeyGrantForbidden, "the key's owner has no grant")
	}
	role := min(access.Agent, highest)
	if ask.Role != nil {
		role = access.ParseRole(*ask.Role)
	}
	switch {
	case role > highest:
		return "", refuse(ErrKeyGrantForbidden, "role %s is above the highest role of the key's owner, %s", role, highest)
	case ask.Delegate && highest < access.Operator:
		return "", refuse(ErrKeyGrantForbidden, "delegate is for a key whose owner is operator somewhere")
	}
	return role.String(), nil
}

// tagsWithin refuses a tag outside the scope of an owner with grants: one with a
// grant of scope `all` may name any tag, any other only the tags of their grants.
func tagsWithin(grants []Grant, tags []string) error {
	if slices.ContainsFunc(grants, func(g Grant) bool { return g.Scope == ScopeAll }) {
		return nil
	}
	for _, tag := range tags {
		if !slices.ContainsFunc(grants, func(g Grant) bool { return slices.Contains(g.Tags, tag) }) {
			return refuse(ErrKeyGrantForbidden, "tag %q is not in the scope of the key's owner", tag)
		}
	}
	return nil
}

// initiativesWithin names in row the initiatives asked for, each once and in
// slug order, and returns their ids. One that the owner's grants do not cover is
// refused as one that does not exist: each is looked up and judged before the
// next, so the refusal tells nothing about the others.
func (k Keys) initiativesWithin(ctx context.Context, tx *sql.Tx, grants []Grant, named []string, row *Key) ([]string, error) {
	// The slugs stand for the ids in these grants: a grant read by load names
	// its initiatives by slug.
	owner := make([]access.Grant, len(grants))
	for i, g := range grants {
		owner[i] = access.Grant{Role: access.ParseRole(g.Role), Scope: g.Scope, Members: slices.Concat(g.Initiatives, g.Tags)}
	}
	var ids []string
	for _, slug := range normalSlugs(named) {
		found, _, err := Grants{Store: k.Store}.initiativeIDs(ctx, tx, []string{slug})
		if err != nil {
			return nil, err
		}
		tags, err := k.initiativeTags(ctx, tx, found[0])
		if err != nil {
			return nil, err
		}
		if access.Compute("", owner, nil, []access.Initiative{{ID: slug, Tags: tags}}).Role(slug) == access.None {
			return nil, refuse(ErrGrantInitiative, "initiative %q not found", slug)
		}
		ids, row.Initiatives = append(ids, found[0]), append(row.Initiatives, slug)
	}
	return ids, nil
}

func (k Keys) initiativeTags(ctx context.Context, tx *sql.Tx, id string) ([]string, error) {
	var tags []string
	err := Grants{Store: k.Store}.each(ctx, tx, `SELECT tag FROM initiative_tags WHERE initiative_id = ?`, []any{id},
		func(rows *sql.Rows) error {
			var tag string
			err := rows.Scan(&tag)
			tags = append(tags, tag)
			return err
		})
	return tags, err
}

// lockPrefixes makes the creations of keys with a prefix take turns until tx
// ends, so two at once cannot each miss the other's prefix. It holds the rows
// every removal of a grant holds, and is taken before any actor row, as there.
func (k Keys) lockPrefixes(ctx context.Context, tx *sql.Tx, ask KeyAsk) error {
	if ask.Prefix == "" {
		return nil
	}
	_, err := Grants{Store: k.Store}.admins(ctx, tx)
	return err
}

// freePrefix refuses a prefix that a person's handle starts with, or that
// overlaps the prefix of an active key of another owner. Letter case does not
// count.
func (k Keys) freePrefix(ctx context.Context, tx *sql.Tx, owner, prefix string) error {
	if prefix == "" {
		return nil
	}
	prefix = strings.ToLower(prefix)
	people, err := k.people(ctx, tx)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(people, func(handle string) bool { return strings.HasPrefix(strings.ToLower(handle), prefix) }) {
		return refuse(ErrKeyPrefixTaken, "a person's handle starts with the prefix")
	}
	taken, err := k.prefixesOfOthers(ctx, tx, owner)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(taken, func(other string) bool {
		other = strings.ToLower(other)
		return strings.HasPrefix(other, prefix) || strings.HasPrefix(prefix, other)
	}) {
		return refuse(ErrKeyPrefixTaken, "the prefix overlaps the prefix of another owner's key")
	}
	return nil
}

// people are the handles that are a person's: the `operator` rows and the
// configured ones, who may have no row yet.
func (k Keys) people(ctx context.Context, tx *sql.Tx) ([]string, error) {
	handles := slices.Clone(k.People)
	err := Grants{Store: k.Store}.each(ctx, tx, `SELECT handle FROM actors WHERE kind = 'operator'`, nil,
		func(rows *sql.Rows) error {
			var handle string
			err := rows.Scan(&handle)
			handles = append(handles, handle)
			return err
		})
	return handles, err
}

// prefixesOfOthers are the handle prefixes of the active keys that the person
// with the actor id owner does not own.
func (k Keys) prefixesOfOthers(ctx context.Context, tx *sql.Tx, owner string) ([]string, error) {
	var prefixes []string
	err := Grants{Store: k.Store}.each(ctx, tx, `SELECT handle_prefix FROM api_keys WHERE handle_prefix <> '' AND COALESCE(owner, '') <> ?
		AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at > ?)`, []any{owner, store.EncodeTime(k.now())},
		func(rows *sql.Rows) error {
			var prefix string
			err := rows.Scan(&prefix)
			prefixes = append(prefixes, prefix)
			return err
		})
	return prefixes, err
}
