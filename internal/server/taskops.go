package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"time"

	"github.com/n-orlov/village-hall/internal/asks"
	"github.com/n-orlov/village-hall/internal/attention"
	"github.com/n-orlov/village-hall/internal/auth"
	"github.com/n-orlov/village-hall/internal/domain"
	"github.com/n-orlov/village-hall/internal/leases"
	"github.com/n-orlov/village-hall/internal/tasks"
)

func (p problemResponse) VisitCreateTaskResponse(w http.ResponseWriter) error { return p.write(w) }
func (p problemResponse) VisitGetTaskResponse(w http.ResponseWriter) error    { return p.write(w) }
func (p problemResponse) VisitPatchTaskResponse(w http.ResponseWriter) error  { return p.write(w) }
func (p problemResponse) VisitDoneTaskResponse(w http.ResponseWriter) error   { return p.write(w) }
func (p problemResponse) VisitReopenTaskResponse(w http.ResponseWriter) error { return p.write(w) }
func (p problemResponse) VisitCloseTaskResponse(w http.ResponseWriter) error  { return p.write(w) }
func (p problemResponse) VisitMoveTaskResponse(w http.ResponseWriter) error   { return p.write(w) }
func (p problemResponse) VisitAddTaskDepResponse(w http.ResponseWriter) error { return p.write(w) }
func (p problemResponse) VisitRemoveTaskDepResponse(w http.ResponseWriter) error {
	return p.write(w)
}
func (p problemResponse) VisitAddTaskTagResponse(w http.ResponseWriter) error { return p.write(w) }
func (p problemResponse) VisitRemoveTaskTagResponse(w http.ResponseWriter) error {
	return p.write(w)
}
func (p problemResponse) VisitRecordTaskCheckResponse(w http.ResponseWriter) error {
	return p.write(w)
}
func (p problemResponse) VisitRecordTaskMilestoneResponse(w http.ResponseWriter) error {
	return p.write(w)
}

// taskOps is the /api/v1/tasks operations (SPEC 6.4). Any authenticated
// principal may use them: v1 has no ACL.
type taskOps struct {
	tasks  *tasks.Store
	leases *leases.Store
	// asks lists the open asks a task document carries; nil lists none.
	asks *asks.Store
	// reasons derives why a task needs a person; nil means none does.
	reasons *attention.Store
}

// ready answers 503 when the operations have no store behind them.
func (o taskOps) ready() (problemResponse, bool) {
	return failure(http.StatusServiceUnavailable, "tasks are not available"), o.tasks == nil || o.leases == nil
}

const nextTaskBody = "Send a JSON body; POST /api/v1/tasks needs an initiative and a title."

// taskFailure is the problem a failed task operation is answered with, or false
// when the failure is the server's. missing is the 404 detail for ErrNotFound.
func taskFailure(err error, missing string) (problemResponse, bool) {
	if p, ok := taskConflict(err); ok {
		return p, true
	}
	var bad tasks.InvalidError
	var noDep tasks.NoDepError
	switch {
	case errors.As(err, &noDep):
		return failure(http.StatusNotFound, noDep.Error()).
			withNext("Read the task with GET /api/v1/tasks/" + noDep.Ref + " and look at its deps for the tasks it is blocked by."), true
	case errors.As(err, &bad):
		return failure(http.StatusBadRequest, bad.Msg).withNext(bad.Next), true
	case errors.Is(err, tasks.ErrNoInitiative):
		return failure(http.StatusNotFound, "there is no initiative "+afterColon(err)).
			withNext("Send the slug of an initiative from GET /api/v1/initiatives, or create one with POST /api/v1/initiatives."), true
	case errors.Is(err, tasks.ErrNotFound):
		return failure(http.StatusNotFound, missing+afterColon(err)).
			withNext("Read a task with GET /api/v1/tasks/<ref>, using a ref like <initiative>-<number> or a ULID."), true
	}
	return problemResponse{}, false
}

// taskConflict is the 409 problem a refused transition is answered with, or
// false when err is not one of the task store's refusals.
func taskConflict(err error) (problemResponse, bool) {
	var held tasks.LeaseHeldError
	switch {
	case errors.As(err, &held):
		return failure(http.StatusConflict, held.Error()).withNext(held.Next()), true
	case errors.Is(err, tasks.ErrInitiativeClosed):
		return failure(http.StatusConflict, "the initiative "+afterColon(err)+" is closed").
			withNext("Use a task of an open initiative."), true
	case errors.Is(err, tasks.ErrConflict):
		return failure(http.StatusConflict, err.Error()).withNext(conflictNext), true
	case errors.Is(err, tasks.ErrClosed):
		return failure(http.StatusConflict, "task "+afterColon(err)+" is closed").
			withNext("Reopen it with POST /api/v1/tasks/" + afterColon(err) + "/reopen, then edit it."), true
	}
	return problemResponse{}, false
}

const conflictNext = "Read the task with GET /api/v1/tasks/<ref> to see its status, then send the transition that fits it."

// afterColon is the subject a wrapped store error carries after its sentinel's
// text, such as the ref in "task not found: aa-9".
func afterColon(err error) string {
	_, subject, _ := strings.Cut(err.Error(), ": ")
	return subject
}

func apiLease(l leases.Lease) Lease {
	out := Lease{
		Id: l.ID, Ref: l.Ref, Task: l.Task, Actor: l.Actor, Intent: l.Intent, TtlSeconds: l.TTLSeconds,
		StartedAt: l.StartedAt, RenewedAt: l.RenewedAt, ExpiresAt: l.ExpiresAt, State: LeaseState(l.State),
		Resources: l.Resources, EndedAt: l.EndedAt, EndedBy: optionalText(l.EndedBy), Outcome: optionalText(l.Outcome),
		AckedAt: l.AckedAt, AckedBy: optionalText(l.AckedBy), Notice: l.Notice,
	}
	if out.Resources == nil {
		out.Resources = []string{}
	}
	return out
}

func apiLinks(list []tasks.Link) []TaskLink {
	out := make([]TaskLink, len(list))
	for i, l := range list {
		out[i] = TaskLink{Ref: l.Ref, Title: l.Title, Status: TaskLinkStatus(l.Status), Tags: nonNil(l.Tags), TagMarks: apiTagMarks(l.TagMarks)}
	}
	return out
}

// apiTagMarks is the marks of a task's tags, an empty list for none.
func apiTagMarks(marks []tasks.TagMark) []TagMark {
	out := make([]TagMark, len(marks))
	for i, m := range marks {
		out[i] = TagMark{Tag: m.Tag, Source: TagMarkSource(m.Source)}
	}
	return out
}

func apiExternalRefs(refs []domain.ExternalRef) []ExternalRef {
	out := make([]ExternalRef, len(refs))
	for i, r := range refs {
		out[i] = ExternalRef{Label: r.Label, Url: r.URL}
	}
	return out
}

func resolution(s string) *TaskDetailResolution {
	if s == "" {
		return nil
	}
	r := TaskDetailResolution(s)
	return &r
}

// apiTaskDetail is the document for t with its links and live leases. A task is
// active while it has a live lease.
func apiTaskDetail(t tasks.Task, links tasks.Links, live []leases.Lease, open []Ask) TaskDetail {
	out := TaskDetail{
		Id: t.ID, Ref: t.Ref, Initiative: t.Initiative, Seq: t.Seq, BacklogRank: t.BacklogRank, Title: t.Title, Description: t.Description,
		Kind: TaskDetailKind(t.Kind), Status: TaskDetailStatus(t.Status), Resolution: resolution(t.Resolution),
		PlannedStart: t.PlannedStart, PlannedEnd: t.PlannedEnd, CadenceSeconds: t.CadenceSeconds, NextCheckAt: t.NextCheckAt,
		ExternalRefs: apiExternalRefs(t.ExternalRefs), Tags: nonNil(t.Tags), TagMarks: apiTagMarks(t.TagMarks),
		CreatedBy: t.CreatedBy, CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt,
		DoneAt: t.DoneAt, DoneBy: optionalText(t.DoneBy), ClosedAt: t.ClosedAt, ClosedBy: optionalText(t.ClosedBy),
		Active: len(live) > 0, Blocked: t.Blocked, Ready: t.Ready, Overdue: t.Overdue,
		Deps: apiLinks(links.Deps), Blocking: apiLinks(links.Blocking), LiveLeases: make([]Lease, len(live)), OpenAsks: open,
	}
	for i, l := range live {
		out.LiveLeases[i] = apiLease(l)
	}
	return out
}

// openAsks lists the open asks of t, oldest first, never nil.
func (o taskOps) openAsks(ctx context.Context, t tasks.Task) ([]Ask, error) {
	out := []Ask{}
	if o.asks == nil {
		return out, nil
	}
	page, err := o.asks.List(ctx, asks.Query{State: asks.StateOpen, Task: t.ID, Limit: 1000})
	if err != nil {
		return nil, err
	}
	for _, k := range page.Items {
		out = append(out, askOps{asks: o.asks}.apiAsk(k))
	}
	return out, nil
}

// instant is the one instant a request judges its task documents at: the
// tasks store's clock, read once.
func (o taskOps) instant() time.Time {
	if o.tasks.Now != nil {
		return o.tasks.Now().UTC()
	}
	return time.Now().UTC()
}

// at is o with the clock of every store it reads stopped at now. The row's ready
// and overdue, the live leases behind active, and the stranded reason of the
// attention are then all judged against the lease state at that one instant
// (SPEC 5.3, 6.4), however long the reads take: a lease whose deadline passes
// while a document is being read is live in all of them or expired in all of
// them, never live in one and expired in another.
func (o taskOps) at(now time.Time) taskOps {
	clock := func() time.Time { return now }
	t, l := *o.tasks, *o.leases
	t.Now, l.Now = clock, clock
	o.tasks, o.leases = &t, &l
	if o.asks != nil {
		a := *o.asks
		a.Now = clock
		o.asks = &a
	}
	if o.reasons != nil {
		r := *o.reasons
		r.Now = clock
		o.reasons = &r
	}
	return o
}

// consistently runs read on one state of the database: outside a unit of work in
// one read snapshot (store.Snapshot), so a write another writer commits (the
// sweeper expiring a lease) between two of its statements is in all of them or
// in none; inside a unit, in the unit's own transaction. With at, it is how every
// part of a task document (the row's ready, the live leases behind active, the
// attention and its stranded lease) is judged against one lease state (SPEC 5.3).
func consistently[R any](ctx context.Context, o taskOps, read func(context.Context) (R, error)) (R, error) {
	var out R
	err := o.tasks.Store.Snapshot(ctx, func(ctx context.Context) error {
		var err error
		out, err = read(ctx)
		return err
	})
	return out, err
}

// detail is the document of t as it stands now: the row read again, with what
// the document carries beyond it, all at one instant (at) on one state of the
// database (consistently). A write answers with it, so the ready of the row it
// wrote, judged at the write's own instant, is never paired with the leases and
// attention of a later one.
func (o taskOps) detail(ctx context.Context, t tasks.Task) (TaskDetail, error) {
	return o.pinned(ctx, t, taskOps.document, true)
}

// quietDetail is detail for an answer that must not write: the live leases are
// those whose time has not run out, read without marking the due ones expired
// (the sweeper or the next read that expires leases does that), so answering
// leaves every task, lease, event and actor row as it was.
func (o taskOps) quietDetail(ctx context.Context, t tasks.Task) (TaskDetail, error) {
	return o.pinned(ctx, t, taskOps.quietDocument, false)
}

// pinned reads the row of t again and builds its document with doc, every read
// at the one instant of at, on one state of the database (consistently,
// settled). When expire is set (doc expires the leases that ran out) a unit of
// work expires them first, so its settled reads do not see its own expiry.
func (o taskOps) pinned(ctx context.Context, t tasks.Task, doc func(taskOps, context.Context, tasks.Task) (TaskDetail, error), expire bool) (TaskDetail, error) {
	p := o.at(o.instant())
	return consistently(ctx, p, func(ctx context.Context) (TaskDetail, error) {
		if expire && p.tasks.Store.InUnit(ctx) {
			if _, err := p.leases.ExpireDue(ctx); err != nil {
				return TaskDetail{}, err
			}
		}
		return p.settled(ctx, t.ID, func(ctx context.Context) (TaskDetail, error) {
			cur, err := p.tasks.Get(ctx, t.ID)
			if err != nil {
				return TaskDetail{}, err
			}
			return doc(p, ctx, cur)
		})
	})
}

// settleReads bounds how many times settled reads a document.
const settleReads = 4

// errTaskUnsettled is what settled answers when the leases of the task, or any other
// input of its readiness (its status, its dependencies and dependents, its asks),
// changed during every one of its settleReads reads: no read of the document is a
// read of one state, so none is answered. The request fails as a whole (503, see
// responseFailed), a unit of work rolls back with it and releases its key, and the
// same request sent again reads the document anew.
var errTaskUnsettled = errors.New("the task or its readiness inputs kept changing while its document was read")

// settled is read inside a unit of work, read again until no other transaction
// wrote a table its document is built from while it was read and the inputs of
// the task whose id is id are in the same state after it as before it
// (settledOnce, inputsOf): every row its document is built from (tasks.Store.InputsOf: every column of its
// own row, its leases and asks, and the tasks linked to it, the tags and
// holders behind its tag marks, its leases' resources, and the actors all those
// rows name, whose way backs and kinds the document shows). A unit is not a snapshot: on Postgres each of its
// statements sees the latest commit, so an input another writer changes between
// two statements of read (the sweeper expiring a lease, a person answering an
// ask or closing a blocker) would leave the document judging that input in two
// states; read again, it judges the state that writer left. A unit takes no lock
// for this, so it never waits on the sweeper while the sweeper waits on it. A
// read during which they were written or changed is discarded, whatever it
// found: only a read during which no other writer touched them is answered,
// and when none of settleReads reads is, settled fails with errTaskUnsettled and answers no document.
// Where every read sees one state anyway (readsOneState) read runs once.
func (o taskOps) settled(ctx context.Context, id string, read func(context.Context) (TaskDetail, error)) (TaskDetail, error) {
	if o.readsOneState(ctx) {
		return read(ctx)
	}
	for range settleReads {
		doc, ok, err := o.settledOnce(ctx, id, read)
		if err != nil || ok {
			return doc, err
		}
	}
	return TaskDetail{}, errTaskUnsettled
}

// settledOnce is one read of settled, and reports whether it is of one state: the
// count of writes to its inputs (store.ForeignInputWrites) and the stored state of
// every row it is built from (inputsOf) are the same after it as before it. The two
// counts enclose every other read: before the document the count is read first and
// the inputs second (countThenInputs), after it the inputs first and the count last
// (inputsThenCount). So a write another transaction makes while any of the
// document's reads or either read of the inputs runs is counted between the two
// counts, and one made before the first count changes the inputs between their
// two reads if it commits between them. Equal inputs alone do not suffice: a change
// another transaction makes and a third undoes during the read (a dependency
// added, then removed; an ask reopened, then answered again) leaves the inputs as
// they were, and only the count sees it, which it does only because the undo,
// wherever it lands, lands before the closing count. The count alone does not
// either: a transaction that wrote before the first count may commit during the
// read, and only the inputs see that.
func (o taskOps) settledOnce(ctx context.Context, id string, read func(context.Context) (TaskDetail, error)) (TaskDetail, bool, error) {
	before, err := o.countThenInputs(ctx, id)
	if err != nil {
		return TaskDetail{}, false, err
	}
	doc, err := read(ctx)
	if err != nil {
		return TaskDetail{}, false, err
	}
	after, err := o.inputsThenCount(ctx, id)
	return doc, err == nil && after == before, err
}

// inputMark is one reading of a document's inputs: how many statements other
// transactions have written to the tables the document is built from
// (store.ForeignInputWrites), and the stored state of every row it is built from
// (inputsOf), each read in a statement of its own.
type inputMark struct {
	writes int64
	inputs string
}

// countThenInputs is the inputMark read before a read of the document: the count
// first, so every commit the read could see apart either wrote after it or changed
// the inputs before their next read.
func (o taskOps) countThenInputs(ctx context.Context, id string) (inputMark, error) {
	writes, err := o.tasks.Store.ForeignInputWrites(ctx)
	if err != nil {
		return inputMark{}, err
	}
	inputs, err := o.inputsOf(ctx, id)
	return inputMark{writes, inputs}, err
}

// inputsThenCount is the inputMark read after a read of the document: the count
// last, so a write that lands at any point up to the closing read of the inputs,
// an undo that restores them included, is counted.
func (o taskOps) inputsThenCount(ctx context.Context, id string) (inputMark, error) {
	inputs, err := o.inputsOf(ctx, id)
	if err != nil {
		return inputMark{}, err
	}
	writes, err := o.tasks.Store.ForeignInputWrites(ctx)
	return inputMark{writes, inputs}, err
}

// readsOneState reports whether the reads made under ctx see one state of the
// database whatever another writer commits meanwhile: outside a unit of work,
// where they share one snapshot (consistently), and in a unit on SQLite
// (store.UnitReadsOneState), which holds the one write lock from its start.
func (o taskOps) readsOneState(ctx context.Context) bool {
	return !o.tasks.Store.InUnit(ctx) || o.tasks.Store.UnitReadsOneState()
}

// inputsOf is the stored state of every row a document of the task whose id is
// id is built from, its leases included, as one comparable string, read in one
// statement (tasks.Store.InputsOf).
func (o taskOps) inputsOf(ctx context.Context, id string) (string, error) {
	return o.tasks.InputsOf(ctx, id)
}

// document reads what the document of the row t carries beyond it, expiring the
// leases that ran out.
func (o taskOps) document(ctx context.Context, t tasks.Task) (TaskDetail, error) {
	return o.detailWith(ctx, t, o.derived, o.leases.LiveOf)
}

// quietDocument is document without the expiry, so it writes nothing.
func (o taskOps) quietDocument(ctx context.Context, t tasks.Task) (TaskDetail, error) {
	return o.detailWith(ctx, t, o.derivedAsStored, func(ctx context.Context, id string) ([]leases.Lease, error) {
		byTask, err := o.leases.LiveFor(ctx, []string{id})
		return append([]leases.Lease{}, byTask[id]...), err
	})
}

// detailWith is detail reading the reasons with derive and the live leases of
// the task with liveOf.
func (o taskOps) detailWith(ctx context.Context, t tasks.Task, derive func(context.Context, ...string) (attention.Derivation, error),
	liveOf func(context.Context, string) ([]leases.Lease, error)) (TaskDetail, error) {
	reasons, err := derive(ctx, t.Initiative)
	if err != nil {
		return TaskDetail{}, err
	}
	links, err := o.tasks.Links(ctx, t)
	if err != nil {
		return TaskDetail{}, err
	}
	live, err := liveOf(ctx, t.ID)
	if err != nil {
		return TaskDetail{}, err
	}
	open, err := o.openAsks(ctx, t)
	if err != nil {
		return TaskDetail{}, err
	}
	doc := apiTaskDetail(t, links, live, open)
	doc.Attention, doc.StrandedLease = apiTaskAttention(reasons.Of(t.Ref))
	return doc, nil
}

// newTask is the store's request for a create body.
func newTask(b *TaskCreate) tasks.New {
	in := tasks.New{
		Initiative: b.Initiative, Title: b.Title, PlannedStart: b.PlannedStart, PlannedEnd: b.PlannedEnd,
		CadenceSeconds: b.CadenceSeconds, NextCheckAt: b.NextCheckAt,
	}
	if b.Description != nil {
		in.Description = *b.Description
	}
	if b.Kind != nil {
		in.Kind = string(*b.Kind)
	}
	if b.BlockedBy != nil {
		in.BlockedBy = *b.BlockedBy
	}
	if b.ExternalRefs != nil {
		in.ExternalRefs = domainRefs(*b.ExternalRefs)
	}
	in.Tags = orEmpty(b.Tags)
	return in
}

// nonNil is list, or an empty list for nil, so a JSON array is never null.
func nonNil(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}

func domainRefs(refs []ExternalRef) []domain.ExternalRef {
	out := make([]domain.ExternalRef, len(refs))
	for i, r := range refs {
		out[i] = domain.ExternalRef{Label: r.Label, URL: r.Url}
	}
	return out
}

// writer is the caller of a write, or the problem to answer with: the
// operations are off, or the request carries no principal.
func (o taskOps) writer(ctx context.Context) (auth.Identity, *problemResponse) {
	if r, off := o.ready(); off {
		return auth.Identity{}, &r
	}
	who, r, ok := caller(ctx)
	if !ok {
		return auth.Identity{}, &r
	}
	return who, nil
}

// CreateTask creates a task, its events and the dependencies it starts with.
func (o taskOps) CreateTask(ctx context.Context, req CreateTaskRequestObject) (CreateTaskResponseObject, error) {
	who, bad := o.writer(ctx)
	if bad != nil {
		return *bad, nil
	}
	if req.Body == nil {
		return failure(http.StatusBadRequest, "the request needs a JSON body with an initiative and a title").withNext(nextTaskBody), nil
	}
	created, err := o.tasks.Create(ctx, who.AuditActor(), who.Principal, newTask(req.Body))
	if err != nil {
		return taskResult[CreateTaskResponseObject](err, "blocked_by names no task: ")
	}
	doc, err := o.detail(ctx, created)
	if err != nil {
		return nil, err
	}
	return CreateTask201JSONResponse(doc), nil
}

// taskResult answers a failed task operation: the problem it maps to, or the
// error itself when it is the server's.
func taskResult[R any](err error, missing string) (R, error) {
	var zero R
	if p, ok := taskFailure(err, missing); ok {
		// problemResponse implements every Visit method of the task operations
		if r, is := any(p).(R); is {
			return r, nil
		}
	}
	return zero, err
}

// GetTask reads one task by ref or ULID.
func (o taskOps) GetTask(ctx context.Context, req GetTaskRequestObject) (GetTaskResponseObject, error) {
	if r, off := o.ready(); off {
		return r, nil
	}
	p := o.at(o.instant())
	return consistently(ctx, p, func(ctx context.Context) (GetTaskResponseObject, error) {
		got, err := p.tasks.Get(ctx, req.Ref)
		if err != nil {
			return taskResult[GetTaskResponseObject](err, "there is no task ")
		}
		doc, err := p.document(ctx, got)
		if err != nil {
			return nil, err
		}
		return GetTask200JSONResponse(doc), nil
	})
}

func patchField[T any](m Maybe[T]) tasks.Field[T] {
	return tasks.Field[T]{Set: m.Set, Null: m.Null, Value: m.Value}
}

// taskPatch is the store's request for a patch body.
func taskPatch(b *TaskPatch) tasks.Patch {
	p := tasks.Patch{
		Title: patchField(b.Title), Description: patchField(b.Description),
		PlannedStart: patchField(b.PlannedStart), PlannedEnd: patchField(b.PlannedEnd),
		CadenceSeconds: patchField(b.CadenceSeconds), NextCheckAt: patchField(b.NextCheckAt),
		ExternalRefs: tasks.Field[[]domain.ExternalRef]{Set: b.ExternalRefs.Set, Null: b.ExternalRefs.Null},
	}
	p.ExternalRefs.Value = domainRefs(b.ExternalRefs.Value)
	return p
}

// patchRefusal is the 400 for a patch body that cannot be applied, or nil: no
// body, or a field that is immutable.
func patchRefusal(b *TaskPatch) *problemResponse {
	if b == nil {
		r := failure(http.StatusBadRequest, "the request needs a JSON body with the fields to change").
			withNext("Send the fields to change, such as {\"title\": \"...\"}.")
		return &r
	}
	if b.Kind.Set || b.Initiative.Set {
		r := failure(http.StatusBadRequest, "kind and initiative cannot be changed").
			withNext("Leave kind and initiative out. To move work, create a task in the other initiative and close this one.")
		return &r
	}
	return nil
}

// PatchTask edits a task.
func (o taskOps) PatchTask(ctx context.Context, req PatchTaskRequestObject) (PatchTaskResponseObject, error) {
	who, bad := o.writer(ctx)
	if bad != nil {
		return *bad, nil
	}
	if refusal := patchRefusal(req.Body); refusal != nil {
		return *refusal, nil
	}
	got, err := o.tasks.Patch(ctx, who.AuditActor(), who.Principal, req.Ref, taskPatch(req.Body))
	if err != nil {
		return taskResult[PatchTaskResponseObject](err, "there is no task ")
	}
	doc, err := o.detail(ctx, got)
	if err != nil {
		return nil, err
	}
	return PatchTask200JSONResponse(doc), nil
}

// transitioned answers a transition's result: the task document, or the problem.
func transitioned[R any](ctx context.Context, o taskOps, got tasks.Task, err error, ok func(TaskDetail) R) (R, error) {
	return answered(ctx, o.detail, got, err, ok)
}

// answered is transitioned reading the task document with read.
func answered[R any](ctx context.Context, read func(context.Context, tasks.Task) (TaskDetail, error), got tasks.Task, err error, ok func(TaskDetail) R) (R, error) {
	if err != nil {
		return taskResult[R](err, "there is no task ")
	}
	doc, err := read(ctx, got)
	if err != nil {
		var zero R
		return zero, err
	}
	return ok(doc), nil
}

// DoneTask marks an open task done, ending the leases on it as the request says.
func (o taskOps) DoneTask(ctx context.Context, req DoneTaskRequestObject) (DoneTaskResponseObject, error) {
	who, bad := o.writer(ctx)
	if bad != nil {
		return *bad, nil
	}
	var opt tasks.DoneOptions
	if req.Body != nil {
		opt.Outcome = ptrOr(req.Body.Outcome, "")
		opt.Force = ptrOr(req.Body.Force, false)
	}
	got, err := o.tasks.Done(ctx, who.AuditActor(), who.Principal, req.Ref, opt)
	return transitioned(ctx, o, got, err, func(d TaskDetail) DoneTaskResponseObject { return DoneTask200JSONResponse(d) })
}

// ReopenTask moves a done or closed task back to open.
func (o taskOps) ReopenTask(ctx context.Context, req ReopenTaskRequestObject) (ReopenTaskResponseObject, error) {
	who, bad := o.writer(ctx)
	if bad != nil {
		return *bad, nil
	}
	got, err := o.tasks.Reopen(ctx, who.AuditActor(), who.Principal, req.Ref)
	return transitioned(ctx, o, got, err, func(d TaskDetail) ReopenTaskResponseObject { return ReopenTask200JSONResponse(d) })
}

// CloseTask closes an open or done task with the resolution in the body. The
// Board-On-Behalf-Of header, when sent, is recorded on the task_closed event.
func (o taskOps) CloseTask(ctx context.Context, req CloseTaskRequestObject) (CloseTaskResponseObject, error) {
	who, bad := o.writer(ctx)
	if bad != nil {
		return *bad, nil
	}
	resolution := ""
	if req.Body != nil {
		resolution = req.Body.Resolution
	}
	got, err := o.tasks.Close(ctx, who.AuditActor(), who.Principal, req.Ref, resolution)
	return transitioned(ctx, o, got, err, func(d TaskDetail) CloseTaskResponseObject { return CloseTask200JSONResponse(d) })
}

const nextMoveBody = "Send exactly one of {\"top\": true}, {\"bottom\": true}, {\"before\": \"<ref>\"} or {\"after\": \"<ref>\"}."

// UnmarshalJSON reads a move body so that a position field counts as supplied
// whenever its key is present, whatever its value: plain decoding turns
// {"before": null} into a nil pointer, the same as an absent key, and refuses
// {"before": 4} with a type error before anything can count the fields, so each
// position key is read here and a value no move accepts (anything but true for
// top and bottom, anything but a string for before and after) is kept as the
// unusable one (false, or the empty ref). moveOf then refuses it alone or beside
// another field with the four listed (SPEC §6.4). Keys match the fields as
// encoding/json does, whatever their case, the last of a repeated key winning;
// other keys are ignored, and a body that is not an object is a decoding error.
func (m *TaskMove) UnmarshalJSON(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	open, err := dec.Token()
	if err != nil || open == nil {
		return err
	}
	if open != json.Delim('{') {
		return &json.UnmarshalTypeError{Value: "non-object", Type: reflect.TypeOf(*m)}
	}
	for dec.More() {
		key, err := dec.Token()
		var value json.RawMessage
		if err == nil {
			err = dec.Decode(&value)
		}
		if err != nil {
			return err
		}
		m.read(key.(string), value)
	}
	_, err = dec.Token()
	return err
}

// read records the position field key names as supplied, with value as sent
// when a move can use its type and as the unusable value when it cannot.
func (m *TaskMove) read(key string, value json.RawMessage) {
	switch {
	case strings.EqualFold(key, "top"):
		m.Top = flagOf(value)
	case strings.EqualFold(key, "bottom"):
		m.Bottom = flagOf(value)
	case strings.EqualFold(key, "before"):
		m.Before = refOf(value)
	case strings.EqualFold(key, "after"):
		m.After = refOf(value)
	}
}

// flagOf reads a top or bottom value: true only for JSON true, false for
// anything else, null, numbers, strings, arrays and objects included.
func flagOf(value json.RawMessage) *bool {
	flag := string(value) == "true"
	return &flag
}

// refOf reads a before or after value: the string as sent, and the empty ref
// for anything that is not a string.
func refOf(value json.RawMessage) *string {
	var ref string
	_ = json.Unmarshal(value, &ref) // a value that is not a string leaves ref empty
	return &ref
}

// moveOf reads the position a move body names. The second answer is the 400
// when the body supplies none, or more than one, of top, bottom, before and
// after: a field counts when it is present, whatever its value, null included,
// and the single field a body supplies must be usable: top or bottom true,
// before or after a ref.
func moveOf(b *TaskMove) (tasks.Move, *problemResponse) {
	var supplied []tasks.Move
	if b != nil {
		if b.Top != nil {
			supplied = append(supplied, tasks.Move{Position: tasks.PositionTop})
		}
		if b.Bottom != nil {
			supplied = append(supplied, tasks.Move{Position: tasks.PositionBottom})
		}
		if b.Before != nil {
			supplied = append(supplied, tasks.Move{Position: tasks.PositionBefore, Anchor: *b.Before})
		}
		if b.After != nil {
			supplied = append(supplied, tasks.Move{Position: tasks.PositionAfter, Anchor: *b.After})
		}
	}
	if len(supplied) != 1 || !usable(b, supplied[0]) {
		r := failure(http.StatusBadRequest, "a move needs exactly one of top, bottom, before and after").withNext(nextMoveBody)
		return tasks.Move{}, &r
	}
	return supplied[0], nil
}

// usable reports whether the one position a body supplied is acceptable as
// sent: top and bottom must be true, before and after must carry a ref.
func usable(b *TaskMove, m tasks.Move) bool {
	switch m.Position {
	case tasks.PositionTop:
		return ptrOr(b.Top, false)
	case tasks.PositionBottom:
		return ptrOr(b.Bottom, false)
	}
	return m.Anchor != ""
}

// MoveTask moves an open task within its initiative's backlog.
func (o taskOps) MoveTask(ctx context.Context, req MoveTaskRequestObject) (MoveTaskResponseObject, error) {
	who, bad := o.writer(ctx)
	if bad != nil {
		return *bad, nil
	}
	m, refusal := moveOf(req.Body)
	if refusal != nil {
		return *refusal, nil
	}
	got, err := o.tasks.Move(ctx, who.AuditActor(), who.Principal, req.Ref, m)
	return answered(ctx, o.quietDetail, got, err, func(d TaskDetail) MoveTaskResponseObject { return MoveTask200JSONResponse(d) })
}

// AddTaskDep makes a task blocked by another, or leaves it as it is when it
// already is. A cycle is 409 and its detail names the path.
func (o taskOps) AddTaskDep(ctx context.Context, req AddTaskDepRequestObject) (AddTaskDepResponseObject, error) {
	who, bad := o.writer(ctx)
	if bad != nil {
		return *bad, nil
	}
	got, err := o.tasks.AddDep(ctx, who.AuditActor(), who.Principal, req.Ref, req.BlockedByRef)
	return transitioned(ctx, o, got, err, func(d TaskDetail) AddTaskDepResponseObject { return AddTaskDep200JSONResponse(d) })
}

// RemoveTaskDep removes the dependency of a task on another.
func (o taskOps) RemoveTaskDep(ctx context.Context, req RemoveTaskDepRequestObject) (RemoveTaskDepResponseObject, error) {
	who, bad := o.writer(ctx)
	if bad != nil {
		return *bad, nil
	}
	got, err := o.tasks.RemoveDep(ctx, who.AuditActor(), who.Principal, req.Ref, req.BlockedByRef)
	return transitioned(ctx, o, got, err, func(d TaskDetail) RemoveTaskDepResponseObject { return RemoveTaskDep200JSONResponse(d) })
}

// AddTaskTag gives a task one tag, or leaves it as it is when it has it.
func (o taskOps) AddTaskTag(ctx context.Context, req AddTaskTagRequestObject) (AddTaskTagResponseObject, error) {
	who, bad := o.writer(ctx)
	if bad != nil {
		return *bad, nil
	}
	got, err := o.tasks.AddTag(ctx, who.AuditActor(), who.Principal, req.Ref, req.Tag)
	return transitioned(ctx, o, got, err, func(d TaskDetail) AddTaskTagResponseObject { return AddTaskTag200JSONResponse(d) })
}

// RemoveTaskTag takes one tag off a task, or leaves it as it is when it lacks it.
func (o taskOps) RemoveTaskTag(ctx context.Context, req RemoveTaskTagRequestObject) (RemoveTaskTagResponseObject, error) {
	who, bad := o.writer(ctx)
	if bad != nil {
		return *bad, nil
	}
	got, err := o.tasks.RemoveTag(ctx, who.AuditActor(), who.Principal, req.Ref, req.Tag)
	return transitioned(ctx, o, got, err, func(d TaskDetail) RemoveTaskTagResponseObject { return RemoveTaskTag200JSONResponse(d) })
}

// RecordTaskCheck records a check on a watch task and moves its next_check_at.
func (o taskOps) RecordTaskCheck(ctx context.Context, req RecordTaskCheckRequestObject) (RecordTaskCheckResponseObject, error) {
	who, bad := o.writer(ctx)
	if bad != nil {
		return *bad, nil
	}
	if req.Body == nil {
		return failure(http.StatusBadRequest, "the request needs a JSON body with a summary").withNext(nextSummaryBody), nil
	}
	got, err := o.tasks.Check(ctx, who.AuditActor(), who.Principal, req.Ref, req.Body.Summary, req.Body.NextCheckAt)
	return transitioned(ctx, o, got, err, func(d TaskDetail) RecordTaskCheckResponseObject { return RecordTaskCheck200JSONResponse(d) })
}

// RecordTaskMilestone records a milestone on a task.
func (o taskOps) RecordTaskMilestone(ctx context.Context, req RecordTaskMilestoneRequestObject) (RecordTaskMilestoneResponseObject, error) {
	who, bad := o.writer(ctx)
	if bad != nil {
		return *bad, nil
	}
	if req.Body == nil {
		return failure(http.StatusBadRequest, "the request needs a JSON body with a summary").withNext(nextSummaryBody), nil
	}
	var data map[string]any
	if req.Body.Data != nil {
		data = *req.Body.Data
	}
	got, err := o.tasks.Milestone(ctx, who.AuditActor(), who.Principal, req.Ref, req.Body.Summary, data)
	return transitioned(ctx, o, got, err, func(d TaskDetail) RecordTaskMilestoneResponseObject {
		return RecordTaskMilestone200JSONResponse(d)
	})
}

const nextSummaryBody = "Send a JSON body such as {\"summary\": \"...\"}, with a summary of 1 to 200 characters."

// ptrOr is the value p points to, or def for a field the request left out.
func ptrOr[T any](p *T, def T) T {
	if p == nil {
		return def
	}
	return *p
}
