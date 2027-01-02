# Phase 11: authorization core

## What the operator gets

1. Every person and every key has a **role** and a **scope**, and can do only what both allow (R1, R2, R4).
2. A key can be given to an outside team: it sees and changes only the initiatives picked for it, under its own handles,
   with the normal `vh` protocol (R3, R5 to R9).
3. A second person can sign in as an operator or a viewer of a part of the hall (R2, R5, R10).
4. What lies outside a subject's scope looks as if it did not exist; a shared host or service in use there says "busy"
   and nothing more (R5, R7).
5. One command cuts a person off, one revokes a key, both at once, and the history stays (R2, R3).
6. The agents that work today keep working with the keys they have (R1, R4).

This is the whole of Phase 11. `SPEC.md` is the product spec; where this PRD and `SPEC.md` disagree, **this PRD wins**
and the task that changes the behaviour corrects the spec in the same commit.

### Decisions already made by the operator (do not re-litigate)

- **Subjects** are people and keys; each key is owned by one person. A **grant** is a role plus a scope. A person holds
  one or more grants, a key exactly one.
- **Roles are a fixed set**: `admin` (everything; full scope only), `operator` (all work in scope: answer asks, close,
  end and acknowledge anyone's leases, create initiatives), `agent` (the `vh` protocol in scope, no operator action),
  `viewer` (reads in scope). No custom roles.
- **Scope** is `all`, a list of initiatives, or a set of tags. A tag scope covers every initiative that carries at least
  one of its tags, now or later. Task tags never grant anything.
- **A key's scope** is *follow-me* (its owner's) or *narrowed* (initiatives or tags). What a key may do is always the
  overlap of the key's grant and its owner's grants at the time of the request.
- **`delegate`** lets a key relay an answer, close, and force-done **for its owner only**, where the owner is operator.
- **Handles**: a person's handle is used only by that person's sessions. A key may have a handle prefix, and any other
  `Board-Actor` is refused.
- **Deny by default**, one access decision per `operationId`, with a test that fails when an operation has none.
- Out of scope answers exactly as unknown. Other agents' handles inside a scope are shown as they are.
- Migration: existing operators become `admin` with scope `all`; existing keys become `agent`, `delegate`, follow-me.

### Decisions made in this PRD

- **The role is judged per initiative.** A person's role in an initiative is the highest role of the grants that cover
  it. A key's role there is the lower of its own role and its owner's role there, and none when either does not cover
  it. Order: `viewer` < `agent` < `operator` < `admin`. A subject has **full access** when its scope is `all` (for a
  key: follow-me or not narrowed, with an owner whose scope is `all`); every other subject is **limited**. Where an
  operation has no initiative, a full-access subject is judged by its role under scope `all`, a limited one by its
  highest role, and only for the operations R4 opens to it.
- **A person is a handle in this phase**: the handle a session acts as (`VH_OIDC_OPERATORS`, else `VH_OPERATOR_HANDLE`).
  Grants attach to that actor row, whose `kind` stays `operator` and means "a person", never a permission. Users keyed
  by issuer and subject come in Phase 2.
- **Unaddressed broadcasts and notices do not reach limited subjects**, except a notice on a task they can read. The
  poster must address one to them. This fails closed, and a full-access subject sees everything as today.
- **New keys default to the least**: `agent`, follow-me, not `delegate`, no prefix. A narrowed key must have a prefix.
- **What a delegate does without naming anyone is recorded for its owner.** Agents close, relay and force-done today
  without naming whom for; they keep working.
- **What does change for today's agents**, all of it "operator action" by the decided roles: with a role `agent` key,
  creating, closing (without being a delegate) and reopening an initiative, ending, renewing or acknowledging another
  actor's lease, withdrawing another actor's ask, and managing keys answer 403. The operator gives a key the role
  `operator` or `admin` where that is wanted. Also refused to every key: writing under a person's handle, writing under a
  handle that an agent of another owner used last, and closing `--for` a handle that is not its owner's.

## Context the run needs

Facts below were read at `996ad40`. Where the code has moved since, the code wins and the requirement still holds.

- `internal/server/server.go` builds the chain `logged → withProblemNext → authenticated → wakeFeedAfterWrites →
  idempotent → foldIfMatch → mux`. The strict handlers are made in `internal/server/api.go` (`strictOperations`), whose
  middleware sees the `operationId`. `idempotent` runs **before** it and replays a stored answer without running the
  operation. The UI files are served outside the operations.
- `internal/server/auth.go` builds `auth.Identity` in `serveKeyed` and `serveBrowser`; the latter hard-codes
  `Operator: true`. `internal/auth/verify.go` already joins the key with its owner. `internal/auth/keys.go` creates,
  lists and revokes keys; `internal/cli/adminkeys.go` is `vh admin keys`, which opens the database directly.
- `internal/audit/audit.go`: any session write promotes an agent row to `operator`; an operator row is never demoted;
  `UpsertActorAndBehalf` creates a row for any handle named. `actors.origin` is the owner of the key that last wrote.
- `internal/store/unit.go` carries the transaction or snapshot through the context: the precedent for carrying the
  access of a request to the stores. `internal/attention` already has a scope condition (`Query{Initiatives, Tags}`).
- Reads that must be scoped live in `tasks`, `leases`, `timeline`, `attention`, `notes`, `notify`, `initiatives`,
  `events`, `asks`, `cursors`, `checkin`, `audit`, `roster`, `feed` and `actors` under `internal/`.
- `internal/feed` tails all events once for all streams; `internal/server/streamops.go` filters per stream, and
  `streamattention.go` shares one count among streams with no filter.
- Leases always have a task. Asks and notes may have a task, an initiative or neither; a note with neither is a
  broadcast. Tasks of different initiatives may depend on each other.
- Migrations live in `internal/store/migrations/{common,postgres,sqlite}`; the last is `00020`. Upgrade scenarios such
  as those in `features/key_origin.feature` are the precedent for testing one.
- `api/openapi.yaml` has 66 operations; generated files come from `ci/openapi-gen.sh`, checked by `ci/openapi-drift.sh`.

## Issues in scope

Phase 1 of the access model only. The run files nothing and closes nothing outside this repository.

## Requirements

Names of packages, tables, files and JSON fields that this PRD introduces are suggestions, except the CLI flags, the
HTTP fields, and the event types, which are the contract. Every behaviour below holds on SQLite and on Postgres, and
every `.feature` scenario runs on both.

### R1: the data and the migration

- Migration `00021` adds: grants of people (person, role, scope kind, and the initiatives or tags of the scope, when,
  by whom); on `api_keys` the role, the scope kind (`follow`, `initiatives`, `tags`) with its members, `delegate` and the
  handle prefix; the address of a note and of a notice lease (R8); and on `idempotency_keys` what R4 needs.
- Existing data: every `operator` actor row gets `admin` with scope `all`; every key becomes `agent`, `delegate`,
  follow-me, no prefix; every note and notice is unaddressed. Nothing else is rewritten, and no old event changes. The
  Down restores the former schema.
- **First start.** The first `vh serve` on a database with this schema, new or upgraded, gives `admin` with scope `all` to
  each person that `VH_OPERATOR_HANDLE` and `VH_OIDC_OPERATORS` name and that has no grant yet, creating their rows, and
  records that it has done so. Later starts give no grant: a person configured later has none until an admin gives one.
- **Keys without an owner** have no access. Every start, after the step above, gives each of them the earliest admin as
  owner. "Earliest" is by when the grant was made, then by its id. Without `--owner`, `vh admin keys create`
  takes the person `VH_OPERATOR_HANDLE` names (else `operator`), as today, while they are an admin, and otherwise the
  earliest admin. While
  there is no admin yet it makes the key without an owner as today, and then only with the default grant or with
  `--delegate`.

Tests: a feature that upgrades a database of schema 20 holding two operators, agents, keys, notes, a notice and
events, up and down; features for the first start of a new database, the first start after the upgrade with a configured person who has no row
yet, a second start with a newly configured person, and a key without an owner on a new and on an upgraded database that
already has an admin.

### R2: grants of people

- `vh admin grants add <handle> --role <role> (--all | --initiative <slug>... | --tag <tag>...)`, `vh admin grants list
  [<handle>] [--json]`, `vh admin grants remove <grant id>` and `vh admin grants revoke <handle>` (all grants of the
  person at once). They open the database directly, like `vh admin keys`, and there is no HTTP operation for them.
- `add` creates the person's row when there is none and makes an existing agent row a person's. Refused with one line and
  nothing written: an unknown role, `admin` without `--all`, no or more than one kind of scope, an unknown initiative, a
  bad tag or handle, and removing or revoking the last `admin` grant.
- `grant_added` and `grant_removed` join the closed set of event types (§4.6), with no initiative, one event per grant, in
  the transaction of the change. Their actor is a system actor and their principal `admin-cli`, never the person the grant
  is about; the grants of the first start use the bootstrap's actor and principal; `data` holds the
  handle, role and scope.
- A grant counts from the next request. A person whose last grant is removed can still sign in and sees an empty hall.
- This rule goes before R3 and the matrix of R4: a signed-in person with no grant gets empty lists, zero counts and the
  usual shape of every other read, 404 for every reference, and 403 for every write except those about themselves only (`postAuthLogout`, `putCursor`, `putProtocolSeen`, `catchup`) and
  revoking a key they own. A valid key whose owner has no grant, or whose overlap with its owner is empty, gets the same
  answers, without the last exception. A revoked or expired key gets 401 as today.

Tests: a feature with one scenario per command and per refusal; a feature in which a person's grant is removed between
two requests of one session, and the same for a key of that person.

### R3: grants of keys

- `POST /api/v1/keys` and `vh admin keys create` take, all optional: `role` / `--role`; `initiatives` /
  `--initiative` (repeatable) or `tags` / `--tag` (repeatable), which narrow the key; `delegate` / `--delegate`;
  `handle_prefix` / `--prefix`. Left out they mean the defaults decided above, where the role is the
  lower of `agent` and the owner's highest role. `GET /api/v1/keys`, `vh admin keys list`
  and the `key_created` event show them.
- Refused, writing nothing: a role above the owner's highest; `admin` with a narrowed scope or an owner who is no admin;
  an initiative or tag outside the owner's scope (for an owner limited by initiatives, a tag scope; for one limited by
  tags, a tag that is not among them); `delegate` for an owner who is operator nowhere; a narrowed key without a prefix;
  a prefix that is no valid start of a handle, that a person's handle starts with, or that overlaps (either one starts
  with the other) the non-empty prefix of an active key of **another** owner.
- People manage keys from their sessions: an admin lists and revokes every key; any other person creates, lists and
  revokes only the keys they own. Of the keys, only one whose effective role is `admin` manages keys, with the rights of
  its owner. `GET /api/v1/keys` with any other key answers that key alone, so that the `vh whoami` of every installed
  version keeps working; a key it creates has the same owner as today.
- Revoking a key (401) or removing its owner's grants (R2) takes effect at its next request, and ends its open streams and waiting
  long-polls (R9).

Tests: a feature with a scenario per option and per refusal through the API, and the CLI's create and list; a Go table
test of the overlap `owner ∩ key` over: owner all, initiatives, tags and two grants of different roles × key follow,
initiatives and tags × each role, including an owner demoted after the key was made.

### R4: one access decision per operation

- One table in the code maps **each `operationId`** to its decision: who may call it, which role it needs in the
  target's initiative, and how the target is found. An operation without an entry is refused with 403. `GET /healthz`
  and the sign-in operations are entries marked public.
- The decision uses this matrix. "Own" means the caller's handle raised, holds or wrote it.

| Who | Operations |
|---|---|
| everyone, without credentials | as today: `getHealthz`, `getAuthLogin`, `getAuthOidcCallback`, `getAuthSession`, `postAuthLogout`; the last two keep their session-only credentials and their answers to a signed-out or key-only request |
| any signed-in person or valid key | `getReadyz`, the OpenAPI and docs operations, `getMeta`, `putCursor`, `putProtocolSeen`, `catchup`, and every read, scoped by R5 |
| `agent` and above, in the target's initiative | create, patch, done, reopen and move a task; dependencies, tags, checks and milestones; start a lease; renew and end **own** leases, acknowledge **own** expired ones; raise an ask, withdraw **own**; post a note; `start`, `finish`, `ping`; patch an initiative (title, description, and tags by R6) |
| `operator` and above, in the target's initiative | renew, end or acknowledge anyone's lease; withdraw anyone's ask; answer; close a task; done with `force` when that ends another actor's lease; close and reopen an initiative; create one (R6) |
| `delegate` key whose owner is `operator` there and whose own role is at least `agent` | answer, close a task or an initiative, and done with `force`, for its owner |
| key management | R3 |

- **Order of refusals.** 401 as today; then a refused handle or `on_behalf_of` 403; then a caller whose role is too low
  everywhere for the operation 403; then a target it cannot read, answered exactly as unknown; then a target it can read
  but not change, 403. An operation on several things at once (`ping`, `finish` without a task) works on the caller's live
  leases in initiatives where it is at least `agent` now, as if the others did not exist, with today's rules for none, one
  or several. Every 403 is a problem document with a `next`, is declared in `api/openapi.yaml` for each
  operation that can answer it, changes no data and records no
  actor (a refused sign-in still uses up its pending login, as today). A 403 of this phase is never stored for replay and
  frees its `Idempotency-Key`; other refusals are replayed as today. `vh` prints it as its one error line and exits 1.
- **Without an initiative.** A global ask and a broadcast note exist only for full-access callers, whose role under `all`
  decides: `agent` raises or posts one and withdraws its own ask; `operator`, or a delegate for its owner, answers it or
  withdraws anyone's.
- **Handles.** On every operation, `Board-Actor` of a key is refused when it is the handle of a person (an `operator` row,
  or a handle in `VH_OPERATOR_HANDLE` or `VH_OIDC_OPERATORS`; compared without regard to letter case), when it does not
  start with the key's prefix, or when its actor row has an `origin` that is another person than the key's owner. A
  session acts only as its own person.
- **On behalf.** A delegate's answer, close or force-done may name only its owner, in the body field or the
  `Board-On-Behalf-Of` header; naming nobody is recorded as its owner. Such an answer has the channel `relay`, also when
  none is given. Anyone else who names a handle other than their own there is refused. Other operations ignore the
  header as today, and no handle named there creates an actor row. `vh task close --for` takes any
  valid handle, where today it takes only `operator`. The embedded agent protocol (`internal/cli/protocol.txt`) tells
  agents to close on instruction without `--for`, and its version goes up.
- **Replay.** For a request with an `Idempotency-Key` the order is: 401; a refused handle or `on_behalf_of`, 403; a role too
  low everywhere for the operation, 403; the same key with a different request, 422 as today; then the stored answer. The
  stored answer remembers the access it was made with, and is replayed only to a caller who has lost none of it since:
  each initiative readable then is readable now with at least the same role, and `delegate` is not lost. Otherwise the
  answer is 409 with a `next`, and nothing runs. An answer stored before the migration is replayed only to a full-access
  caller.

Tests: a Go test that compares the table with the operations of `api/openapi.yaml` in both directions; a unit test that
an operation without an entry is refused; a Go test over HTTP with **one row for each operation** that runs it as
viewer, agent, delegate agent, operator and admin (the sign-in operations instead by credential: none, key, session) with a target
in scope and, where it takes one and the subject can be limited (so not for an admin), out of scope, checks
the status of each cell, and fails when an operation has no row. R4 lands every row; a cell that waits for R5 to R9 is listed by name with that
requirement, which enables it, and none is left after R9; features for handles (a person's handle, a different
letter case, a wrong prefix, another owner's agent), for on-behalf (owner, nobody, somebody else, non-delegate key,
delegate whose owner is only a viewer there, and an
owner whose handle is not `operator`), and for replay (same access 200 or 201 as
stored; the owner demoted to viewer, 403; one of two initiatives lost, 409; access widened, as stored).

### R5: scoped reads

- Each read returns only what belongs to an initiative the caller can read. An item with no initiative (a global ask,
  an unaddressed broadcast, key and grant events, catch-up events) is readable only with full access, with the
  exceptions of R8. This covers initiatives; tasks, their details, counts and tag sources; leases; asks; notes; events,
  a task's events and the timeline; notifications, by the initiative of their event; Now, attention and its counts;
  catch-up; actors; search and every filter; and the live stream (R9).
- **Exactly as unknown**: a reference, slug or id outside the scope, in a path, a query or a body, answers with the
  status and body an unknown one gets, apart from the reference the caller sent. This includes `E<n>` and ids as a start
  point (`since`, `after`, cursors).
- **Counts, totals, `next_after`, "more" numbers and the catch-up acknowledgement** are over what the caller can read.
- **Names of hidden things do not appear inside visible ones.** A dependency on a hidden task is left out of `blocked_by`,
  the timeline and cycle errors; the task stays blocked, and the optional field `blocked_elsewhere: true` says so
  (`vh` prints `blocked elsewhere`). The events of a dependency between a visible and a hidden task are not shown.
- **Actors**: a limited caller sees itself and the actors that hold or held a lease, raised an ask, wrote a note or made
  an event in an initiative it can read, with only their visible leases and asks. `way_back`, `host` and `meta` are
  shown only for itself, for handles under its key's prefix, and, to a person, for agents whose `origin` is that person.
- **Principals**: in what a limited caller reads, another subject's `principal` is only its kind, the part before
  the colon (`key`, `oidc`, `system`) or a stored principal that has no colon as it is, so that no e-mail address or key name leaves the scope.
- A full-access caller's reads carry no extra condition; the query-plan tests and the Perf limits stay as they are.
- Known and accepted: reference numbers have gaps, `last_seen` of a visible actor moves with hidden work, a taken slug
  or key name says it is taken, and free text written inside a scope may name things outside it.

Tests: **the leak test.** One Go test over HTTP fills two initiatives, one in scope and one not, with a distinct marker in
every slug, title, description, tag, intent, resource, handle, way back, question, answer, option, note, outcome and
milestone of the hidden one, adds the hidden global items, then calls every read operation with each of its filters,
every write with a hidden reference, and the stream, as a narrowed key, as a limited operator and as a limited viewer.
No response may hold a marker, except the reference the caller sent, where the answer for an unknown one repeats its
input too. The test lists the operations it has not reached yet by name, each with the requirement that
brings it; the list is empty when R9 is done, and an operation in neither list fails the test. A second test compares the
answer for a hidden reference with that for an unknown one, for each operation that takes a reference. Features per area:
tasks and dependencies, asks, notes and catch-up, events and timeline, attention and counts, actors.

### R6: writes stay in scope

- Every write is bound to an initiative in the caller's scope, apart from the global asks and broadcasts of R4. Where a write may name an initiative or a task and names
  neither (`createTask`, `start` with a new task, `raiseAsk`, `postNote`), a limited caller with exactly one
  initiative where it is at least `agent` gets that one; with several, 400 whose `next` lists them; with none, 403. A
  full-access caller gets today's behaviour for asks and notes, and for the first two a 400 that says to name one. The field
  becomes optional in the two request schemas that require it, and `vh task add "<title>"` and `vh new "<title>" --start
  "<intent>"` send none.
- Links across the boundary are refused as unknown: a dependency, `after`, the task of a note or an ask.
- **Creating an initiative** is the exception to the role rule for operations without an initiative: it needs
  an effective role of at least `operator` in some scope, also when a grant for `all` is lower. It always leaves the creator
  operator of the result, in one transaction. Only grants of role `operator` or `admin` count here:
  - the person, or the key's owner, has one with scope `all`: nothing to add on their side;
  - else they have one or more that list initiatives: the initiative joins the earliest of these;
  - else they have only ones by tags: it must carry one of those tags, or 400 with a `next`;
  - in addition, a key narrowed by initiatives gets it on its own list, and a key narrowed by tags must give it one of the
    key's tags, or 400 with a `next`.
- **Tags that scopes use.** Only an admin may add to or remove from an initiative a tag that is in the scope of any grant
  or active key. One exception, at creation: the creator may give tags of their own operator grants,
  and a key narrowed by tags may give its own tags, whatever its owner's scope is.

Tests: features for the default initiative with one and with several, for each link across the boundary, for creating an
initiative in each of the cases above, and by a person who is viewer of `all` and operator of a list, and changing it
afterwards with the same credentials, and for a scope tag added and removed by
agent, operator and admin.

### R7: conflicts say only "busy"

- Conflicts are those of SPEC §5.2: a notice lease is never part of one, and so never makes a resource `busy`.
- When a resource of the caller's lease, or one it asks about, is held by a live lease it cannot read, the answer names
  the caller's own resource in the optional list `busy` and nothing else: no lease, holder, task, intent, time or number of
  holders. Leases it can read stay in `conflicts` as today. This holds wherever `conflicts`
  is answered today: starting and renewing a lease, `start`, and `now` with and without `resources`. `ping` and catch-up
  answer no conflicts and stay so.
- `vh` prints `BUSY <resource>: in use outside your scope` and exits 7 where a conflict does today.
- In attention, a conflict between a lease in scope and a hidden one is listed and counted with the visible holders
  only and `busy: true`. Its `since` is left out (the field becomes optional), unless the visible holders are in conflict
  among themselves, and then it is computed from them alone. A conflict between two hidden leases is neither listed nor counted.
- The full-access side sees the limited team's lease as any other.

Tests: a feature with both sides of one shared resource for each of the answers above, and for a resource with one
visible and one hidden holder; the UI shows a `busy` conflict without an empty holder (Vitest).

### R8: addressed broadcasts and notices

- A broadcast note and a notice lease take an optional address: everyone, a list of initiatives, or a set of tags. API
  field `audience: {all: true} | {initiatives: [...]} | {tags: [...]}`; CLI `--to all`, `--to initiative:<slug>` and
  `--to tag:<tag>`, the last two repeatable within one kind. Renewing a notice, by any operation, keeps its address; a start
  that renews one and gives an address replaces it, under the rules for a new one. An address on a note that has a task or an initiative, or on an ordinary lease,
  is 400.
- A limited caller sees one addressed to everyone, to an initiative it can read, or to a tag such an initiative
  carries. A full-access caller sees all of them.
- Full access with at least `agent` may address anyone. A limited caller posts no broadcast (R6 binds its note to an
  initiative), and may address a notice on its own task only to initiatives where it is at least `agent`, or to tags of
  its own tag scope. Outside that the address is refused as unknown.
- An addressed note is readable like any other note, concerns everyone it reaches in catch-up and Now, and its
  `note_posted` event is visible to them. An addressed notice on a task the caller cannot read appears where notices
  appear today (Now, and what feeds the UI banner) in the optional list `addressed_notices` with its reference, holder,
  intent, resources and expiry, and no task; its lease and its events stay unknown. An
  open stream of a caller it reaches gets a signal without content when such a notice starts, is renewed, changes its
  address, ends or expires, and the UI banner refreshes on it.

Tests: a feature with one scenario per kind of address × a caller it reaches, one it does not reach and a full-access
one, for notes and for notices; one per refusal; one that
renews with and without an address; the banner shows an addressed notice without a task (Vitest), and an open page shows
one that starts and drops it when it ends (Playwright).

### R9: live streams, long-polls and check-in

- The stream sends a caller only the events it can read and the attention counts over its scope. The shared count stays
  for full-access streams only. Resuming from an event the caller cannot read behaves as from an unknown one, and the
  limit on replayed events counts visible ones.
- **A change of access reaches an open stream before the next event that is written to it, and at the latest at its next
  keep-alive.** A revoked or expired key and a person without grants have their stream ended. A waiting ask long-poll
  checks again before it answers, and answers as unknown when the ask is no longer readable.
- `GET /api/v1/meta` gets an optional object `access` with the caller's `role` (the highest it
  has in any initiative, `none` when it has no access), whether the scope is `all`, the slugs it
  can read when it is not, `delegate` and the handle prefix. `vh whoami` prints it in short on its line, and `vh help
  agent` explains in a few lines what a 403, `BUSY` and a limited scope mean.

Tests: Go tests with two open streams, one limited, for events, counts, resume and replay limit; a grant removed and a
key revoked while a stream and a long-poll are open; a feature for `whoami` with a narrowed and a follow-me key.

### R10: the whole story, in the CLI and in the browser

- A feature drives the built `vh` as an outside team with a narrowed, prefixed, non-delegate key: whoami, now, add a
  task, start, ping, a milestone, a note, block with an ask, the admin answers it, catch-up shows the answer, start
  again, finish as done. Then, with the same key: read the other initiative, answer its own ask, close its task, write as
  the operator, write as an agent outside its prefix. Each is refused as above. The admin sees the team's ask and work.
- The web UI works for a limited person: each view shows the scoped data, and a refused action shows the 403's text
  through the error display the UI has. No view breaks on the optional fields of R5, R7 and R8. New controls, badges and
  scope fields in the UI are out of scope.
- The full-access operator's UI does not change.

Tests: that feature; one Playwright spec that signs in as a limited operator and as a viewer through the mock provider,
opens each view, checks that the hidden initiative is nowhere, and makes one refused write; the existing specs stay
green for the admin.

### R11: the spec

Each task above corrects the sections it changes in its own commit. At the end `SPEC.md` has one section that holds the
model, the table of R4 and the accepted limits of R5, and nothing that contradicts it: the §1 non-goal on roles, §3 B10,
§3.1 to §3.4, §4 (tables and event types), §5.2, §5.3, §6, §7, §8, §9, and §17, including each "any authenticated
principal may use it" and "not enforced by the server".

## Out of scope

- Users keyed by issuer and subject, claim rules for other providers, an admin page, `vh admin users`, and HTTP
  operations for grants.
- Now and notification routes per person: the one `VH_NOTIFY_URL` receives what it receives today.
- Rate limits per key; scope filters, badges and key options in the UI; changing a key's grant after it was made.
- Redaction of handles or of free text inside a scope. Network access to the hall.
- Moving any existing key to a narrower grant, and releasing or deploying.

## Materiality rubric

Reject only on substance:

- a requirement's behaviour is absent or wrong in the live code;
- a test the requirement names is missing, red, or asserts the opposite of the requirement;
- the spec contradicts the live code;
- a secret is exposed.

Everything else verifies, with the gap recorded as a residual note: wording, form, provenance, process, and **any number
or claim in prose outside the spec** (commit messages, notes, issue comments, run artifacts). Prose
outside the spec is never a blocking ground.

Working clauses:

- file the rule, not the example: a finding names the general rule a bullet stands for, not just the one instance it
  noticed;
- read the direction of the evidence: a log line or event that could support either side of a finding is not evidence
  for either side;
- a review after a cure pass confirms the cure landed and does not re-audit the product from scratch;
- judge a hat or router by its contract, not its taste;
- a stale sweep is never process.

## Standing rules

- **Run and repo.** Commit per task and push to `origin main`. Commit title: `<area>: <imperative summary> (task NNN,
  R#)`, using the git identity in `/config/creds/gitconfig`. Never rebase, amend, squash or force-push main. If a push
  is refused because main moved, `git pull --no-rebase`, re-run the task's own tests, and push.
- **No AI attribution** in any commit, comment or file: no `Co-Authored-By`, no session link, no model or tool name.
- **Test recipes, verbatim**, from a shell with no `BOARD_*` or `VH_*` variable set except those a recipe sets, with the
  parallelism each tool defaults to. Run `npm ci` in `web/` or `e2e/` under `ci/run.sh` when `node_modules` is missing
  or its lock file changed:
  - one Go package: `ci/run.sh go test -count=1 ./<path>/`; for `./ci/repocheck/` always with `-run <test names>`, since
    the whole package starts containers and shards; never `./features/`, which has its own recipe
  - one feature file: `BOARD_GODOG_PATHS=<file>.feature BOARD_DB_LEG=sqlite ci/run.sh go test -count=1 ./features/ -run
    TestFeatures` (and `BOARD_DB_LEG=postgres`)
  - one Vitest file: `ci/run.sh sh -c 'cd web && npx vitest run src/<path>.test.ts'`
  - one Playwright spec: `ci/run.sh sh -c 'cd web && npm run build' && ci/run.sh sh -c 'cd e2e && npx playwright test
    --no-deps <file>.spec.ts'`
  - one shard of a failed build: `ci/shard.sh <id>`, never the `vitest` or the `ci/repocheck` one
  - lint: `ci/run.sh ci/lint.sh`, before every push
- **A task that adds a feature or spec file** regenerates `ci/shards.json` in the same commit with `ci/shard-plan.sh
  <number of a green main build>` (`docs/ci.md`).
- **Only the sweep runs a whole tier.** Whole-tier evidence comes from Jenkins. No mutation run on this host.
- **One CI container at a time on this host.** Remove only the run's own leftovers, by exact name. Never prune, and
  never remove or recreate a Docker volume.
- **Credentials.** `set -a; . /config/creds/jenkins.env; set +a`, then `curl -g -u "$JENKINS_USER:$JENKINS_TOKEN"`.
  Never print a token, credential file or auth header.
- **CI dispatch.** Job `$JENKINS_URL/job/village-hall/job/ci/job/main`, built on push by webhook. The nodes are shared:
  **never wait for an idle node before dispatching.** After a push, find the build of the sha through
  `lastBuiltRevision`; if none appears in 10 minutes, `POST …/build`. A `FAILURE` is the next task, fixed at its root. A
  superseded `ABORTED` build is not judged. **A green build is a success, whatever it retried.** Never stop a build by
  hand, and never change a node, label or controller setting.
- **An hour is too long to reproduce one failure.** Reproduce with the one test or shard. If it has not reproduced in 30
  minutes, fix from the evidence in the build's artifacts or petition.
- **Waits** longer than about 85 % of the iteration cap are spanned with `deferred`, never by sleeping.
- **Judges use the CI evidence** and targeted single-package or single-spec checks. They never re-run a whole tier.
- **Main stays usable.** Between tasks, main may be half-way to the model, but each commit keeps the existing keys and
  sessions working, so that a build of it is green. Until R4 lands, nothing promises protection.
- **Tests that are not about access** use an admin session, or a key made with `role: operator` and `delegate`
  (`role: admin` where the test manages keys through a key). Moving the
  shared helpers to such a key, and from writing as a person's handle to an agent's, is a change of the fixture and not a
  weakened test; what each test asserts stays.
- **Plan shape**, in this order, each task carrying its own spec edits and naming its finite cases: R1; the access of a
  subject computed and carried to the stores (R2 and R3, split into the grants of people, the grants of keys, and the
  overlap); R4, split into the table with its coverage test and the role checks, handles and on-behalf, and replay; R5,
  split by area (tasks with initiatives, counts, tag sources and dependencies; leases, attention and Now; asks, notes,
  catch-up and cursors; events, timeline and notifications; actors and principals), each
  growing the leak test and the unknown-reference test by its operations; R6; R7; R8; R9, split into the stream and the rest, which completes both tests; R10, split into the CLI
  story and the browser; R11 as a read of the changed spec sections against the live code, with its corrections, which the
  sweep depends on; then the sweep.
- **The sweep.** One task, `sweep: true`, last, committing nothing, at the final `origin/main` head:
  1. `go build ./...`, `go vet ./...`, `gofmt -l` on the tracked `.go` files, and in `web/` `npm run test` and `npm run
     build`, under `ci/run.sh`.
  2. The push build of the head, or the build dispatched for the same sha when no push build appeared, ends `SUCCESS`.
  3. Then `POST …/buildWithParameters?EXTENDED=true` ends `SUCCESS`. On main this includes the mutation gate.

  A failed build is cured at its root and re-swept. Nothing is committed after the sweep; `origin/main`'s head when the
  run ends is the swept sha. If main moved, the sweep is stale and re-runs. When no usable
  build of the sha has ended 6 hours after it was dispatched, petition with the builds seen.
- **Escape hatch.** A requirement proved contradictory or impossible is petitioned with the evidence, not dropped.
- **Engine habits.** No COMPLETE while a task is pending. Read the findings before replanning. After a cure pass, check
  `tasks.json` for a task that depends on itself.

## Non-negotiables

- **No weakened test and no gate loosened or skipped.** A test that pins behaviour this phase changes (who may do
  or read what) is rewritten in the same commit and keeps every behaviour that still holds.
- **No raised timeout, budget, threshold, size cap, worker count or retry count.**
- **No pixel-diff snapshots**, no new fixed sleep in a test, and nothing in the UI polls on a timer.
- **The API and the CLI change only by addition** for a full-access caller: new optional fields, options, commands and
  refusals that this PRD names. No shipped migration file changes.
- **Nothing outside a caller's scope is told to it**, in an answer, an error, a count, a stream or a header, apart from
  what R5 accepts by name and what R5, R7 and R8 tell on purpose. When in doubt, refuse. A hole of this kind that a review finds blocks, whether or not a named test covers it.
- **No new runtime dependency**, in Go or in `web/`.
- **No external network request** from the UI or from tests.
- **No secret** in a commit, log, artifact or fixture.
- **No homelab specifics in the repository**: no new host name, tailnet name or registry address, and no name or detail of
  a real team, client or person. Examples use invented names.

## Budget

- 300 iterations, 4 approaches, a 72 h wall clock and a 120-minute iteration cap.
- Peer plan review and the peer verdict gate are on. Vigilant and router task selection are on; reflect is off.
- Docker access and host networking are on.
