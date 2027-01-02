package cli

import (
	"context"

	"github.com/n-orlov/village-hall/internal/access"
)

// rigSubjects answers every subject of a rig whose verifier needs no key row
// with the access of an operator key with delegate and scope `all`.
type rigSubjects struct{}

func (rigSubjects) access() (access.Access, error) {
	return access.Compute("rig-owner", []access.Grant{{Role: access.Admin, Scope: access.ScopeAll}},
		&access.Key{Role: access.Operator, Scope: access.ScopeFollow, Delegate: true}, nil), nil
}

func (r rigSubjects) Key(context.Context, string) (access.Access, error) { return r.access() }

func (r rigSubjects) Person(context.Context, string) (access.Access, error) { return r.access() }
