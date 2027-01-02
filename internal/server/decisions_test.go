package server

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/n-orlov/village-hall/api"
	"github.com/n-orlov/village-hall/internal/access"
	"github.com/n-orlov/village-hall/internal/auth"
)

// documented is the operation of api/openapi.yaml under one operationId.
type documented struct {
	route     string
	forbidden bool
}

// documentedOperations reads every operation of the served document.
func documentedOperations(t *testing.T) map[string]documented {
	t.Helper()
	doc, err := api.JSON()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]documented{}
	for path, item := range doc["paths"].(map[string]any) {
		for method, v := range item.(map[string]any) {
			op, ok := v.(map[string]any)
			if !ok {
				continue
			}
			id, ok := op["operationId"].(string)
			if !ok {
				continue
			}
			_, forbidden := op["responses"].(map[string]any)["403"]
			out[id] = documented{route: strings.ToUpper(method) + " " + path, forbidden: forbidden}
		}
	}
	return out
}

// The table has an entry for each operation of the document, under its method
// and path, and no entry for anything else.
func TestTheDecisionsAreThoseOfTheOperationsOfTheDocument(t *testing.T) {
	t.Parallel()
	ops := documentedOperations(t)
	if got, want := slices.Sorted(maps.Keys(decisions)), slices.Sorted(maps.Keys(ops)); !slices.Equal(got, want) {
		t.Errorf("the table has %v, the document %v", got, want)
	}
	for id, d := range decisions {
		if op, ok := ops[id]; ok && d.route != op.route {
			t.Errorf("%s: the table says %q, the document %q", id, d.route, op.route)
		}
		if d.who == 0 || d.target == 0 {
			t.Errorf("%s: the entry does not say who may call it or how its target is found: %+v", id, d)
		}
		if (d.who == byRole) != (d.role > access.None) && d.who != keyManagers {
			t.Errorf("%s: a role is needed by the entries judged by role alone: %+v", id, d)
		}
	}
}

// The document declares 403 for exactly the operations that can answer it: one
// the table refuses by role, one a session writes with (a missing CSRF token or
// Origin, SPEC 3.2), and the sign-in callback, which refuses an account.
func TestTheDocumentDeclares403WhereTheTableCanAnswerIt(t *testing.T) {
	t.Parallel()
	ops := documentedOperations(t)
	for id, d := range decisions {
		method, _, _ := strings.Cut(d.route, " ")
		want := d.refuses() || !safeMethod(method) || id == "getAuthOidcCallback"
		if got := ops[id].forbidden; got != want {
			t.Errorf("%s: the document declares 403: %v, want %v", id, got, want)
		}
	}
}

// A route that is registered and has no entry is refused, and nothing of it
// runs; one with an entry, the web UI and a path with no route are not.
func TestAnOperationWithoutADecisionIsRefused(t *testing.T) {
	t.Parallel()
	ran := 0
	run := func(http.ResponseWriter, *http.Request) { ran++ }
	mux := http.NewServeMux()
	for _, route := range []string{"GET /api/v1/listed", "GET /api/v1/unlisted", "POST /api/v1/unlisted", uiRoute} {
		mux.HandleFunc(route, run)
	}
	h := decided(mux, mux, map[string]decision{"listed": read("GET /api/v1/listed", readableSet)})
	for _, c := range []struct {
		method, path string
		want, runs   int
	}{
		{http.MethodGet, "/api/v1/listed", 200, 1},
		{http.MethodGet, "/api/v1/unlisted", 403, 0},
		{http.MethodHead, "/api/v1/unlisted", 403, 0},
		{http.MethodPost, "/api/v1/unlisted", 403, 0},
		{http.MethodGet, "/app.js", 200, 1},
		{http.MethodDelete, "/api/v1/listed", 405, 0},
	} {
		ran = 0
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(c.method, c.path, nil))
		if rec.Code != c.want || ran != c.runs {
			t.Errorf("%s %s: %d after %d runs, want %d after %d", c.method, c.path, rec.Code, ran, c.want, c.runs)
		}
		if rec.Code == http.StatusForbidden && c.method != http.MethodHead {
			decodeProblem(t, c.path, rec)
		}
	}
}

// subjectsOf is the access of a person with grants, and with key of a key of
// theirs.
func subjectsOf(key *access.Key, grants ...access.Grant) access.Access {
	return access.Compute("alice-op", grants, key, []access.Initiative{{ID: "I1", Tags: []string{"ops"}}})
}

func grant(role access.Role, scope string, members ...string) access.Grant {
	return access.Grant{Role: role, Scope: scope, Members: members}
}

func keyOf(role access.Role, delegate bool) *access.Key {
	return &access.Key{Role: role, Scope: access.ScopeFollow, Delegate: delegate}
}

// Each kind of operation admits by the highest role the caller has anywhere: one
// initiative is enough, a delegate may relay, and what may make an initiative is
// judged on the grants, whether or not an initiative is in them now.
func TestADecisionJudgesTheRoleTheCallerHasAnywhere(t *testing.T) {
	t.Parallel()
	const viewer, agentRole, operatorRole, admin = access.Viewer, access.Agent, access.Operator, access.Admin
	all := func(r access.Role) access.Grant { return grant(r, access.ScopeAll) }
	one := func(r access.Role) access.Grant { return grant(r, access.ScopeInitiatives, "I1") }
	unused := func(r access.Role) access.Grant { return grant(r, access.ScopeTags, "none-has-it") }
	for name, c := range map[string]struct {
		a   access.Access
		key bool
		// admitted is the operations of the probe that let the caller in.
		admitted string
	}{
		"no access":                 {a: access.Access{}, admitted: "getTask revokeKey"},
		"a key without an owner":    {a: access.Access{}, key: true, admitted: "getTask"},
		"viewer":                    {a: subjectsOf(nil, all(viewer)), admitted: "getTask revokeKey createKey"},
		"agent in one initiative":   {a: subjectsOf(nil, all(viewer), one(agentRole)), admitted: "getTask revokeKey createKey createTask"},
		"operator by an unused tag": {a: subjectsOf(nil, unused(operatorRole)), admitted: "getTask revokeKey createKey createInitiative"},
		"operator":                  {a: subjectsOf(nil, one(operatorRole)), admitted: "getTask revokeKey createKey createTask answerAsk reopenInitiative createInitiative"},
		"agent key of an admin":     {a: subjectsOf(keyOf(agentRole, false), all(admin)), key: true, admitted: "getTask createTask"},
		"delegate of an operator":   {a: subjectsOf(keyOf(agentRole, true), one(operatorRole)), key: true, admitted: "getTask createTask answerAsk"},
		"delegate of everything":    {a: subjectsOf(keyOf(agentRole, true), all(admin)), key: true, admitted: "getTask createTask answerAsk"},
		"delegate of an agent":      {a: subjectsOf(keyOf(agentRole, true), all(agentRole)), key: true, admitted: "getTask createTask"},
		"viewer delegate":           {a: subjectsOf(keyOf(viewer, true), all(admin)), key: true, admitted: "getTask"},
		"admin key":                 {a: subjectsOf(keyOf(admin, false), all(admin)), key: true, admitted: "getTask revokeKey createKey createTask answerAsk reopenInitiative createInitiative"},
		"admin key of an operator":  {a: subjectsOf(keyOf(admin, false), all(operatorRole)), key: true, admitted: "getTask createTask answerAsk reopenInitiative createInitiative"},
	} {
		var got []string
		for _, id := range strings.Fields("getTask revokeKey createKey createTask answerAsk reopenInitiative createInitiative") {
			principal := "oidc:alice@example.com"
			if c.key {
				principal = "key:k"
			}
			if decisions[id].admits(requestAs(principal, c.a)) {
				got = append(got, id)
			}
		}
		if strings.Join(got, " ") != c.admitted {
			t.Errorf("%s: admitted to %q, want %q", name, strings.Join(got, " "), c.admitted)
		}
	}
}

// requestAs is a request of the subject principal carrying a.
func requestAs(principal string, a access.Access) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/", nil)
	ctx := withIdentity(r.Context(), auth.Identity{Principal: principal, Actor: "alice-op"})
	return r.WithContext(access.With(ctx, a))
}
