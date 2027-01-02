package server

import (
	"net/http"
	"strings"

	"github.com/n-orlov/village-hall/internal/access"
)

// callers says who may call an operation.
type callers int

const (
	// everyone calls with or without a credential.
	everyone callers = iota + 1
	// sessions is the session cookie alone: a key does not count, and an
	// operation that finds none answers as it does to a signed-out request.
	sessions
	// subjects is any signed-in person or valid key, whatever its role; what it
	// reads is confined to its scope.
	subjects
	// byRole is a person or key whose role is high enough.
	byRole
	// keyManagers is the key operations (SPEC 3.3): a person by their role, a key
	// only when its role under scope `all` is admin.
	keyManagers
)

// targetKind says how the thing an operation acts on is found.
type targetKind int

const (
	// noTarget is an operation about the server or the caller itself.
	noTarget targetKind = iota + 1
	// readableSet is a read of whatever the caller can read.
	readableSet
	// pathInitiative, pathTask, pathTaskPair, pathLease, pathAsk, pathNote,
	// pathKey and pathActor are named in the path.
	pathInitiative
	pathTask
	pathTaskPair
	pathLease
	pathAsk
	pathNote
	pathKey
	pathActor
	// bodyPlace is the initiative or task the request body names.
	bodyPlace
	// ownLeases is the task the body names, or else the caller's live leases.
	ownLeases
	// madeInitiative is the initiative the request makes.
	madeInitiative
)

// decision is who may call one operation and with which role.
type decision struct {
	// route is the operation's method and path, as its ServeMux pattern.
	route string
	who   callers
	// role is the least role the operation needs, in the target's initiative.
	role access.Role
	// relay lets a delegate key do it for its owner, who is operator there.
	relay bool
	// onGrants judges the role a grant gives in any scope (access.Granted), not
	// only in the initiatives there are.
	onGrants bool
	target   targetKind
}

func public(route string) decision {
	return decision{route: route, who: everyone, target: noTarget}
}

func bySession(route string) decision {
	return decision{route: route, who: sessions, target: noTarget}
}

func own(route string) decision {
	return decision{route: route, who: subjects, target: noTarget}
}

func read(route string, target targetKind) decision {
	return decision{route: route, who: subjects, target: target}
}

func agent(route string, target targetKind) decision {
	return decision{route: route, who: byRole, role: access.Agent, target: target}
}

func operator(route string, target targetKind) decision {
	return decision{route: route, who: byRole, role: access.Operator, target: target}
}

// relayable is an operator action that a delegate may do for its owner.
func relayable(route string, target targetKind) decision {
	d := operator(route, target)
	d.relay = true
	return d
}

// decisions is the one access decision of each operation of api/openapi.yaml,
// by operationId. A route with no entry here is refused (decided).
var decisions = map[string]decision{
	"getHealthz":          public("GET /healthz"),
	"getAuthLogin":        public("GET /auth/login"),
	"getAuthOidcCallback": public("GET /auth/oidc/callback"),
	"getAuthSession":      bySession("GET /auth/session"),
	"postAuthLogout":      bySession("POST /auth/logout"),

	"getReadyz":       own("GET /readyz"),
	"getOpenapiYAML":  own("GET /api/openapi.yaml"),
	"getOpenapiJSON":  own("GET /api/openapi.json"),
	"getDocs":         own("GET /api/docs"),
	"getDocsAsset":    own("GET /api/docs/assets/{name}"),
	"getMeta":         own("GET /api/v1/meta"),
	"putCursor":       own("PUT /api/v1/cursors/{stream}"),
	"putProtocolSeen": own("PUT /api/v1/actors/me/protocol-seen"),
	"catchup":         own("POST /api/v1/catchup"),

	"listKeys": read("GET /api/v1/keys", readableSet),
	"createKey": {route: "POST /api/v1/keys", who: keyManagers, role: access.Viewer, onGrants: true,
		target: noTarget},
	"revokeKey": {route: "POST /api/v1/keys/{name}/revoke", who: keyManagers, target: pathKey},

	"listInitiatives": read("GET /api/v1/initiatives", readableSet),
	"createInitiative": {route: "POST /api/v1/initiatives", who: byRole, role: access.Operator, onGrants: true,
		target: madeInitiative},
	"getInitiative":    read("GET /api/v1/initiatives/{slug}", pathInitiative),
	"patchInitiative":  agent("PATCH /api/v1/initiatives/{slug}", pathInitiative),
	"closeInitiative":  relayable("POST /api/v1/initiatives/{slug}/close", pathInitiative),
	"reopenInitiative": operator("POST /api/v1/initiatives/{slug}/reopen", pathInitiative),

	"listTasks":           read("GET /api/v1/tasks", readableSet),
	"createTask":          agent("POST /api/v1/tasks", bodyPlace),
	"countTasks":          read("GET /api/v1/tasks/count", readableSet),
	"getTagSources":       read("GET /api/v1/tasks/tag-sources", readableSet),
	"getTask":             read("GET /api/v1/tasks/{ref}", pathTask),
	"patchTask":           agent("PATCH /api/v1/tasks/{ref}", pathTask),
	"doneTask":            agent("POST /api/v1/tasks/{ref}/done", pathTask),
	"reopenTask":          agent("POST /api/v1/tasks/{ref}/reopen", pathTask),
	"closeTask":           relayable("POST /api/v1/tasks/{ref}/close", pathTask),
	"moveTask":            agent("POST /api/v1/tasks/{ref}/move", pathTask),
	"addTaskDep":          agent("POST /api/v1/tasks/{ref}/deps/{blockedByRef}", pathTaskPair),
	"removeTaskDep":       agent("DELETE /api/v1/tasks/{ref}/deps/{blockedByRef}", pathTaskPair),
	"addTaskTag":          agent("PUT /api/v1/tasks/{ref}/tags/{tag}", pathTask),
	"removeTaskTag":       agent("DELETE /api/v1/tasks/{ref}/tags/{tag}", pathTask),
	"recordTaskCheck":     agent("POST /api/v1/tasks/{ref}/checks", pathTask),
	"recordTaskMilestone": agent("POST /api/v1/tasks/{ref}/milestones", pathTask),
	"listTaskEvents":      read("GET /api/v1/tasks/{ref}/events", pathTask),

	"listEvents":        read("GET /api/v1/events", readableSet),
	"listNotifications": read("GET /api/v1/notifications", readableSet),
	"getTimeline":       read("GET /api/v1/timeline", readableSet),
	"getStream":         read("GET /api/v1/stream", readableSet),

	"startLease": agent("POST /api/v1/leases", bodyPlace),
	"listLeases": read("GET /api/v1/leases", readableSet),
	"getLease":   read("GET /api/v1/leases/{ref}", pathLease),
	"renewLease": agent("POST /api/v1/leases/{ref}/renew", pathLease),
	"endLease":   agent("POST /api/v1/leases/{ref}/end", pathLease),
	"ackLease":   agent("POST /api/v1/leases/{ref}/ack", pathLease),

	"raiseAsk":    agent("POST /api/v1/asks", bodyPlace),
	"listAsks":    read("GET /api/v1/asks", readableSet),
	"getAsk":      read("GET /api/v1/asks/{ref}", pathAsk),
	"answerAsk":   relayable("POST /api/v1/asks/{ref}/answer", pathAsk),
	"withdrawAsk": agent("POST /api/v1/asks/{ref}/withdraw", pathAsk),

	"postNote":  agent("POST /api/v1/notes", bodyPlace),
	"listNotes": read("GET /api/v1/notes", readableSet),
	"getNote":   read("GET /api/v1/notes/{ref}", pathNote),

	"getNow":          read("GET /api/v1/now", readableSet),
	"getAttention":    read("GET /api/v1/attention", readableSet),
	"getAttentionNow": read("GET /api/v1/attention/now", readableSet),
	"listActors":      read("GET /api/v1/actors", readableSet),
	"getActor":        read("GET /api/v1/actors/{handle}", pathActor),

	"start":  agent("POST /api/v1/start", bodyPlace),
	"finish": agent("POST /api/v1/finish", ownLeases),
	"ping":   agent("POST /api/v1/ping", ownLeases),
}

// uiRoute is the pattern of the web UI, which is not an operation.
const uiRoute = "GET /"

// decided wraps next, which must sit inside withAccess and outside idempotent,
// so that a refusal comes before anything runs and no answer is stored for it.
// It refuses with 403 a request for a route of mux that table has no entry for,
// and one whose caller's role is too low everywhere for the operation, before
// the target is looked at. The web UI and a request mux has no route for pass.
func decided(next http.Handler, mux *http.ServeMux, table map[string]decision) http.Handler {
	byRoute := make(map[string]decision, len(table))
	for _, d := range table {
		byRoute[d.route] = d
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, route := mux.Handler(r)
		if route == "" || route == uiRoute {
			next.ServeHTTP(w, r)
			return
		}
		d, found := byRoute[route]
		if !found {
			writeProblemNext(w, http.StatusForbidden, "no access decision covers this operation, so it is refused",
				"Use an operation that GET /api/openapi.yaml lists; the server's maintainer adds the missing decision.")
			return
		}
		if !d.admits(r) {
			detail, ask := d.refusal()
			writeProblemNext(w, http.StatusForbidden, detail, ask)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// refuses reports whether the decision can refuse a caller by its role.
func (d decision) refuses() bool { return d.who == byRole || d.who == keyManagers }

// admits reports whether the caller of r may call the operation somewhere. A
// request that carries no access has no role.
func (d decision) admits(r *http.Request) bool {
	if !d.refuses() {
		return true
	}
	a, _ := access.From(r.Context())
	if d.who == keyManagers {
		if who, _ := identityFrom(r.Context()); strings.HasPrefix(who.Principal, "key:") {
			return a.AllRole() == access.Admin
		}
	}
	if d.onGrants {
		return a.Granted() >= d.role
	}
	return a.Highest() >= d.role || (d.relay && a.MayRelay())
}

// refusal is the detail and the next action of a caller the decision refuses.
func (d decision) refusal() (detail, next string) {
	switch {
	case d.who == keyManagers:
		return "only a key with the role admin manages keys, and only a person with a grant creates one",
			"Do it from a signed-in session with a grant, or with a key whose role is admin."
	case d.relay:
		return "your role is too low for this: it needs the role operator, or a delegate key of an operator",
			"Ask an operator to do it, or use a key made with --delegate whose owner is operator."
	}
	return "your role is too low for this: it needs the role " + d.role.String() + " or higher",
		"Use a key or an account with that role; an admin gives it with 'vh admin grants add'."
}
