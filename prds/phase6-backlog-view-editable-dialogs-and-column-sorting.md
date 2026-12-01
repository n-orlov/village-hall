# Phase 6: the Backlog view, dialogs that edit in place, and column-click sorting

## What the operator gets

1. **A ranked, ready-to-pick backlog on the server** (SPEC §4.3, §6.4). Every task has a manual rank within its
   initiative. A new task goes to the bottom. A task can be moved to the top, to the bottom, or before or after
   another task of the same initiative. The server answers which tasks are **ready** (open, `work` kind, no live
   lease, no open ask, no stranded lease, every dependency done) and lists them in rank order. `vh task move`
   and `vh task ls --ready` do the same from the CLI.
   Closing a task also acknowledges its expired leases (R3b), so nothing stale lingers in Now.
2. **A Backlog tab** (SPEC §11), second in the navigation (Now, Backlog, Timeline, then the rest, see R4):
   the ready tasks grouped by initiative in rank order, as tiles; a quick-add box (title, initiative picker
   defaulting to `inbox`, Enter files it at the bottom); a tile opens the same task dialog the timeline opens;
   a tile can be copied as a `vh start` command for picking it up.
3. **Reordering like a Jira board**: drag a tile within its initiative, or use the tile's to-top and
   to-bottom buttons; up and down work from the keyboard and on a phone.
4. **Dialogs that edit in place**: the task dialog (opened from the timeline and the Backlog) and the full task
   page's edit dialog share one editor with **Apply**, **Save and close** and **Cancel**, a warning before
   discarding edits, and a clear message when someone else changed the task meanwhile. **Open full page** stays.
   The initiative edit dialog gets the same three buttons and the same warning.
5. **Every table sorts by clicking its column headers**: a click cycles ascending, descending, default order.
   The "sort by" dropdowns go from every view that has columns (they stay only on the phone's card layout, where
   there are no headers, and on the two views without columns).

This is the whole of Phase 6. `SPEC.md` is the product spec; where this PRD and `SPEC.md` disagree, **this PRD
wins** and the spec is corrected in the same commit (R12). Where this PRD reverses a spec sentence (R11 reverses
"the sort is chosen in the shared sort control, the headers are plain" for Tasks, Initiatives, the initiative
page, Archive and Actors), the sentence is rewritten, not left beside the new rule.

### Decisions already made by the operator (do not re-litigate)

- Rank is **per initiative**. Ref and seq are per initiative, and the Backlog groups by initiative.
- A task whose newest lease expired and was not acknowledged (the §5.3 `stranded` reason) is **not ready**: someone
  is still on it. Acknowledging the lease makes it ready again.
- **No dragging across initiatives.** A task's initiative is immutable (§6.4), and its ref carries the slug, so
  re-filing is a different feature. The dialogs show the initiative read-only.
- Edit conflicts are **detected**: `PATCH /tasks/{ref}` takes an optional `If-Match` (R8).
- The Backlog is ordered by manual rank only and has **no column sort**.
- The tab order is Now, Backlog, Timeline, then the rest in today's order; the phone tab bar is Now, Backlog, Initiatives,
  Notes and More, so **Tasks moves under More** on the phone (it stays in the rail and sidebar).

## Context the run needs

- Phases 0 to 5 are done and green at the commit that adds this PRD. Read `SPEC.md` (§3 to §8, §11, §13 to §17),
  `api/openapi.yaml`, `internal/tasks`, `internal/server` (`taskops.go`, `tasklist.go`), `internal/cli`
  (`tasks.go` and its siblings), `internal/store` and its migrations, `web/src` (`Tasks.svelte`,
  `Timeline.svelte`, `TaskPreview.svelte`, `TaskPage.svelte`, `TaskEditForm.svelte`, `TaskBody.svelte`,
  `Dialog.svelte`, `NewTaskDialog.svelte`, `SortControl.svelte`, `SortSelect.svelte`, `SortHeader.svelte`,
  `lib/routes.ts`, `lib/tableSort.ts`, `lib/tasks.ts`, `lib/taskEdit.ts`, `lib/viewState.ts`), `features/`,
  `e2e/` and `docs/ci.md` before planning.
- The pattern to follow end to end is the one of the earlier phases: OpenAPI first, generated strict server
  and TS types (`ci/openapi-gen.sh`, the drift check), `internal/<area>` service, store queries on SQLite and
  Postgres, the event row in the same transaction, CLI on `internal/cli/client.go`, Godog features on both
  databases, Vitest for `web/src/lib/`, Playwright for views, live refresh through `web/src/lib/live.ts`.
  **Components stay thin; logic lives in `web/src/lib/*.ts` with unit tests** (the TypeScript mutation gate
  covers `web/src/lib` only, and the CRAP ceiling is 8 for Go and TS).
- The Phase 0b UI rules apply to every new view and dialog: one `Dialog` component (a bottom sheet on the phone),
  no horizontal scroll, 44 px hit areas and 16 px inputs on the phone, axe clean in both themes, same origin only,
  the route table drives router and navs, tables from 768 px and cards below.
- Today: lists come back in id order only; there is no rank, no `ready`, no move; `PATCH /tasks/{ref}` has no
  version check; only the timeline previews a task (`TaskPreview.svelte`, read-only, mounted by
  `Timeline.svelte` with the `task=` fragment parameter and a pushed history entry); the edit form lives in a
  separate dialog on the task page (`TaskPage.svelte`); `SortHeader` is used only by API keys.

Symbols, files and section numbers refer to `SPEC.md` and the code at the commit that adds this PRD. Drift is
expected and is not a finding: if a reference has drifted, find the current site and carry on.

## Issues in scope

Five Village Hall tracking items name this work: board-41 (rank and ready), board-42 (Backlog tab), board-43
(reordering), board-44 (editable dialogs) and board-47 (column-click sorting). **This PRD is the whole
statement and wins wherever an item's text differs**; the run does not need to read them.

**Not in scope:** launching ralphd or an agent from the page; re-filing a task to another initiative; dragging
across initiatives; editing leases, asks or notes (they have no edit API and stay forms or read-only);
`If-Match` on initiative edits, on tags, on dependencies and on transitions; a
global (cross-initiative) rank; bulk operations; swimlanes or boards beyond the one Backlog list; retention.

## Requirements

Each requirement is a behaviour plus the tests that fail without it. "Both databases" means the Godog feature
runs on the SQLite and the Postgres leg. "Phone", "desktop" and "wide" are the Playwright viewports 390×844,
1440×900 and 2560×1080. Every write appends its event (§4.6) in the same transaction as the change; a refused
request changes nothing (no row, event or actor).

### Phase A: the server and the CLI

#### R1 A rank on every task, and the move operation

- **Column.** Migration `00019_task_backlog_rank`: `tasks.backlog_rank BIGINT NOT NULL`, additive and
  forward-only, the same DDL on both dialects if they take it (follow `00014`), with a Down. Existing rows get
  `seq * 1024`. A new task takes `seq * 1024` in its creating transaction, so it lands at the bottom of its
  initiative with no extra read. Index `(initiative_id, backlog_rank)`. The task document and list item gain
  `backlog_rank` (integer).
- **`POST /api/v1/tasks/{ref}/move`**, body with exactly one of `top: true`, `bottom: true`, `before: <ref>`,
  `after: <ref>`. The rank is computed over **all tasks of the initiative**, in one transaction:
  - `top` = the smallest rank of the other tasks minus 1024; `bottom` = the largest plus 1024; a task alone in
    its initiative keeps its rank and the move is a no-op;
  - `before X` / `after X` = the midpoint between X and its neighbour on that side (integer division); when the
    gap is less than 2, **the whole initiative is renumbered** to `1024, 2048, …` in current order in the same
    transaction, then the move is applied; the event then carries `renumbered: true`;
  - a move that leaves the order unchanged (already first for `top`, already last for `bottom`, already just
    before or after X) answers 200 and writes no row, no event, no actor.
  - Answers **200** with the task document. `task_moved` event, `data` `{ref, position, anchor?, renumbered?}`
    with `position` one of `top`, `bottom`, `before`, `after`.
- **Refusals, each its own case:** not exactly one of the four fields is **400**; an anchor in another
  initiative is **400** (`next` says re-filing is not supported); an anchor equal to the task is **400**; an
  unknown task or anchor is **404**; a task that is not `open` (done or closed) is **409**; a task of a closed
  initiative is **409**. A refusal changes nothing.
- **Tests:** Godog on both databases, one scenario per case above: top, bottom, before, after, the
  renumbering gap (set the ranks adjacent by direct setup so the gap is 1), the three no-ops, each refusal,
  a new task landing last, and the migration backfilling `seq * 1024` (a database written before the migration,
  upgraded). Go unit tests of the rank arithmetic, with the tests killing the mutants of the arithmetic (the Go
  mutation gate covers `internal/tasks`).

#### R2 Ready, sort by rank, and the counts

- **Ready** (`tasks.Store`, one SQL condition shared by list and count): the task is `open`, kind `work`, has no
  lease in state `live` unexpired, has no open ask (blocking or not), is not stranded (§5.3: its newest lease
  expired and was not acknowledged and no later lease started), and **every task it is blocked by is `done` or
  `closed`** (this is the operator's meaning of "dependencies done"; it is deliberately not the §4.3 `blocked`
  flag, which stays true while a blocker is only done). `watch` tasks are never ready.
- **`ready=true|false`** on `GET /tasks` and `GET /tasks/count`, combining with every other filter; a value
  other than `true` or `false` is **400** with a `next`. The task document and list item gain a derived
  `ready` boolean.
- **`sort=id|rank`** on `GET /tasks` (default `id`; any other value is **400**). `rank` orders by initiative
  (creation order), then `backlog_rank`, then id. Paging works under `sort=rank`: `after` continues from the
  named task's position in that order, with no task skipped or repeated across pages (tested with a page size
  of 1 over tasks whose ranks are not in creation order).
- **Tests:** Godog on both databases: one scenario per readiness case (a live lease, an expired unacknowledged
  lease, an acknowledged expired lease making it ready again, an open blocking ask, an open non-blocking ask,
  a done blocker, a closed blocker, an open blocker, a watch task, a done task), `ready=false` returning the
  complement among open work tasks, `/count` equal to the length of the list for the same query, `sort=rank`
  across two initiatives after moves, paging under `sort=rank`, and each 400. `internal/server/readexpiry_test.go`
  style statement-count test: a ready list costs the same number of reader statements as the plain list plus
  at most one.

#### R3 CLI: `vh task move` and `vh task ls --ready`

- `vh task move <ref> --top | --bottom | --before <ref> | --after <ref>` (exactly one flag, else a usage
  error, exit 2); prints one `ok` line naming the new position; `--json` prints the document. Server refusals
  surface with their `next`.
- `vh task ls --ready` sends `ready=true&sort=rank`; `--ready` combines with the existing filters, and `ls`
  prints the rank order. Without `--ready` the order is unchanged.
- `TaskUsage`, `internal/cli/protocol.txt` (the agent protocol text, keeping its line and column budget) and
  SPEC §8 name both; `help_agent.feature` asserts them.
- **Tests:** Godog CLI scenarios (`cli_tasks.feature` style) for each flag, the usage errors, `--json`, the
  refusals, and `ls --ready` ordering after a move; Go unit tests of the argument parsing.

#### R3b Closing a task acknowledges its expired leases

Today a closed task can still leave its expired, unacknowledged leases in the Now "Expired leases" band until
someone acknowledges each one by hand, though nobody needs to look at them any more. From now on **closing**
acknowledges them. Exactly these cases, each in the same transaction as the close:

- `POST /tasks/{ref}/close` from `open` and from `done`: every lease of the task that has expired and is not
  acknowledged gets `acked_at` and `acked_by` (the closing actor) and one `lease_acked` event, whose `data`
  is `{ref, task, on_close: true}`; the `task_closed` event is unchanged.
- An initiative close with `force=true`, which closes its open tasks as `dropped`, does the same for each task it
  closes.
- A lease already acknowledged keeps its `acked_at` and `acked_by` and gets no event; a task with no such lease
  writes no `lease_acked` event; live leases are unaffected (a close ends them as before, SPEC §4.3).
- **Done does not acknowledge**: `POST /tasks/{ref}/done` leaves expired leases as they are, and a refused close
  (a 409) acknowledges nothing.
- The Now band, the attention counts and the task's `stranded` reason clear on the next read, as they do for a
  manual ack. `POST /leases/{id}/ack` and `vh lease ack` are unchanged.
- SPEC §4.3 (the transition table), §4.4 and §5.3 (acknowledging) say so in the same commit.
- **Tests:** Godog on both databases, one scenario per case above (close from open, close from done, forced
  initiative close, an already acknowledged lease untouched, no expired lease and no event, done leaving them,
  a refused close leaving them, the counts clearing); Go unit tests that kill the mutants of the selection
  (expired and unacknowledged only, this task only, the acting actor recorded).

### Phase B: the Backlog tab

#### R4 The route, the tab order and the shared task dialog host

- **Route.** `lib/routes.ts` gains `backlog` (`#/backlog`, label Backlog, `phone: true`) placed second in
  `ROUTES`, so the tab order is Now, Backlog, Timeline, Initiatives, Tasks, Actors, Archive, Notes, Settings.
  Tasks loses `phone: true` (it moves under More on the phone); the rail and sidebar list it as today. The
  phone tab bar is then Now, Backlog, Initiatives, Notes, More.
- **One dialog host.** The logic of `Timeline.svelte`'s task preview (the `task=<ref>` fragment parameter, the
  pushed history entry that Back closes, the flag that tells a deep-linked preview from a pushed one) moves
  into a `lib/` module that the Timeline and the Backlog both use. The Timeline's behaviour does not change
  (its existing specs stay green unchanged). `TaskPreview.svelte` becomes the shared task dialog (R9 makes it
  editable).
- **Tests:** Vitest for the route table (order, `phone` flags, `phoneSplit`) and for the host module (open pushes
  an entry, close goes Back when pushed, a deep link is dropped in place, a second open while one is open is
  ignored); Playwright `shell`, `nav-badges`, `touch` and `a11y` rewritten where they pin the old tab order or
  the old phone tab bar, keeping every behaviour they assert that still holds; the Timeline specs unchanged.

#### R5 The Backlog view

- **Content.** `#/backlog` fetches `GET /tasks?ready=true&sort=rank&status=open` (paged until done) and groups
  the tasks by initiative in the order the server returns them. Each group has the initiative's slug as a link
  to its page and its count. A group with no ready task is not drawn. An empty backlog shows an empty state
  that names the quick-add box.
- **Toggles**, exactly two: **Show not ready** (fetches `status=open&kind=work&sort=rank` instead and marks
  each tile that is not `ready` with a chip naming why: `active`, `asking`, `stranded` or `blocked`, taken
  from the task's own `active`, `attention` and `blocked` fields, first match in that order) and **Show watch**
  (drops the `kind=work` limit; watch tiles carry a `watch` chip and offer no reorder controls). Both default
  off.
- **Filter.** The shared `ChipFilter` by tag (and initiative), in the fragment query next to the toggles
  (`tag=`, `initiative=`, `notready=1`, `watch=1`), saved in `localStorage` under `vh.view.v1.backlog` with the
  restore rules of the other views (a query in the fragment wins and is saved; a bare route restores before the
  first fetch; storage that throws never breaks the view; **Clear filters** clears the saved query).
- **Tile.** Title (a button that opens the task dialog through the R4 host), ref, own tags as chips, age
  (`format.ts` relative time since creation), a one-line hint (the first non-empty line of the description,
  Markdown stripped, at most 120 characters, none when the description is empty), and **Copy vh start**, which
  copies `vh start <ref> "<title>"` (the title quoted with `"` and `\` escaped) through `lib/clipboard.ts` and
  toasts the result, or a manual-copy hint when the clipboard refuses.
- **Live.** The view refreshes in place from the stream (no skeleton, scroll and an open dialog stay) when a task
  event touches the tasks it shows; it never polls on a timer.
- **Layout.** Tiles are cards at every width, one column on the phone and a grid from 768 px; wide caps follow
  the other single-list views.
- **Tests:** Vitest for the grouping, the not-ready reason chip precedence, the hint extraction (empty,
  Markdown, long, multi-line), the copy-command quoting, the fragment encode and parse and the restore rules
  (fake storage: query wins, bare restores, malformed, foreign version and throwing storage fall back, clear
  removes the key). Playwright `backlog.spec.ts` at phone and desktop: ready tasks appear grouped in rank
  order; a task with a live lease, one with an open ask, one blocked by an open task and a watch task are
  absent, and each appears with the right chip under its toggle; clicking a tile opens the dialog on a new
  history entry and Back closes it; Copy vh start puts the exact command on the clipboard; filters persist
  across a nav round trip with one `GET /tasks`; a task changed by the API appears or leaves live.

#### R6 Quick-add

- A box above the groups: a title input and an initiative select (open initiatives only, `inbox` selected
  initially, the choice kept for the page visit and reset on reload). Enter in the title field, or the Add
  button, files the task with `POST /tasks` (work kind) and clears the title, keeps the initiative, keeps focus
  in the title field, and the new tile appears at the bottom of its group (the view refreshes through the
  stream; when the stream is down, from the create response).
- An empty or whitespace title files nothing and shows the field's error; a server refusal shows its message
  in a live region and keeps the title. A second Enter while the first request is in flight is ignored. The
  input is 16 px and the button 44 px on the phone.
- **Tests:** Vitest for the form model (trim, empty, in-flight guard, the request body); Playwright: type and
  Enter on desktop files in `inbox` at the bottom; another initiative chosen files there; empty Enter files
  nothing; a refused create (an initiative closed behind the page) shows the error and keeps the text; phone
  viewport touch and 44 px target.

### Phase C: reordering

#### R7 Drag, to-top, to-bottom, up and down

- **Controls on each tile of a work task:** a drag handle, **To top**, **To bottom**, **Move up**, **Move
  down** (the last two for keyboard and the phone; on the handle, ArrowUp and ArrowDown move by one, Home and
  End to top and bottom). To top is disabled on the first tile of a group, To bottom on the last, up and down
  likewise. Every control is a real button or a focusable handle with an accessible name, a 44 px target on
  the phone.
- **Drag** is pointer-event based (mouse, touch and pen; HTML5 drag-and-drop is not used because it does not
  work on touch): the handle has `touch-action: none` so the rest of the tile still scrolls the page; a drag
  starts after a 4 px movement; a placeholder shows the drop position; the page scrolls when the pointer is
  near an edge. Dropping within the same group sends **one** `POST …/move` (`before` the task that follows the
  drop position, or `bottom` when dropped last, so a drop at the top is `top`). Dropping outside the task's own
  group, pressing Escape, or releasing without movement sends nothing and restores the order.
- **Optimistic.** The new order shows at once. On a refusal or a network failure the previous order is restored
  and the error toasts. While a drag is in progress, live refreshes are held and applied when it ends.
- **The order logic is a `lib/` module** (compute the move request from an index change; apply and roll back
  an optimistic reorder; the keyboard and button targets) with no DOM.
- **Tests:** Vitest for each movement case by name: first to last, last to first, adjacent swap, drop in place
  (no request), drop on itself, a group of one (controls disabled, no request), to-top on the first (disabled),
  rollback restoring the exact prior order, the request body for each case. Playwright `backlog-order.spec.ts`
  at desktop and phone: mouse drag reorders and the order survives a reload (server truth); a refused move
  (the task done behind the page) rolls back and toasts; Escape cancels; to-top and to-bottom buttons; keyboard
  ArrowUp, ArrowDown, Home and End on the handle; a touch drag on the phone project (`hasTouch`) reorders and
  the page still scrolls when touching outside the handle; the order a second page sees after another page's
  move arrives live.

### Phase D: dialogs that edit in place

#### R8 Edit conflicts on `PATCH /tasks/{ref}`

- `GET /tasks/{ref}` and every answer that carries a task document send an `ETag` header, the quoted
  `updated_at` string exactly as the document carries it. `PATCH /tasks/{ref}` takes an optional `If-Match`:
  absent means unconditional (every existing caller, the CLI included, is unchanged); equal to the stored
  `updated_at` proceeds; **anything else (a stale value, or one that is not a task's `updated_at`) is 409** whose `detail` says
  `task <ref> changed since you read it` and whose `next` says to read it again. A 409 changes nothing.
  `If-Match: *` proceeds. A patch that changes nothing under a matching `If-Match` is the existing 200 no-op.
- **Tests:** Godog on both databases: matching, stale, `*`, absent, a no-op patch with matching and with stale
  `If-Match`, and a stale one after a tag change and after a move (both move `updated_at`); openapi documents the
  header and the 409; the UI api client sends it.

#### R9 The task dialog edits in place

- **One editor.** `TaskEditForm.svelte` (title, description, planned start and end, links, and for a watch task
  its cadence and next check) becomes the shared editor, used by the shared task dialog (R4) beside the body
  and by the task page's Edit dialog, which keeps working there. The task's **own tags** are editable in it as
  chips (add by typing, remove with a button; the tag grammar of §4.2 is checked before sending).
  The initiative and kind are shown read-only. A closed task, or a task of a closed initiative, is read-only
  in the dialog with the reason shown.
- **Buttons.** **Apply** saves and stays open, with the form re-based on the answer; **Save and close** saves
  and closes; **Cancel** closes. Apply and Save are disabled while the form is clean or a save is in flight.
  The task dialog shows **Open full page** (kept) and, for an open task, **Done**, **Reopen** (done or closed)
  and **Close** (with the resolution choice) using the existing transitions and refusal messages; lease, ask,
  note, check and dependency actions stay on the full page and are reached through Open full page.
- **How a save runs.** One `PATCH` with only the changed fields and `If-Match` set to the `updated_at` the form
  was based on, then one `PUT` or `DELETE` per tag change, in order; each response re-bases the form. A failure
  stops the sequence, shows the failing step's message, keeps the unsaved fields in the form and keeps the
  steps that succeeded.
- **Dirty guard.** Cancel, Escape, the backdrop, Back and the close button on a dirty form ask "Discard
  changes?" inside the dialog (Keep editing, Discard); on a clean form they close at once. Save and close
  closes only after every step succeeded.
- **Conflicts.** A 409 from `If-Match` shows "This task changed since you opened it" with a **Reload** button
  that reads the task again and replaces the form (the edits are lost, and the message says so). A stream event
  for the open task while the form is clean refreshes the body and the form silently; while the form is dirty
  it shows the same banner and changes nothing else.
- **The form model is a `lib/` module**: dirty detection per field, the patch of changed fields, the tag
  add and remove plan, the step sequence and what each outcome leaves in the form.
- **Tests:** Vitest for each case by name: clean form, each field dirtied and restored (clean again), patch of
  changed fields only, tag add, tag remove, add then remove of the same tag (no request), the grammar refusal,
  a three-step save with the second step failing (what remains dirty), `If-Match` carried and re-based after
  each response, 409 handling, read-only states. Playwright `task-dialog-edit.spec.ts` at desktop and phone,
  opened from the timeline and from the Backlog: edit the title and Apply (dialog stays open, the tile and the
  page behind update live); Save and close; Cancel clean; Cancel dirty asks and Keep editing returns;
  Escape and Back dirty ask; change the task through the API behind the dialog and see the conflict banner and
  Reload; a tag add and remove; Done, Reopen and Close from the dialog; Open full page navigates; a closed
  task is read-only; the full page's Edit dialog has the same three buttons. `a11y` and `overflow` cover the
  dialog in both states at phone, desktop and both themes.

#### R10 The initiative edit dialog

- The initiative edit dialog (`InitiativeEditForm`, opened from the initiative page) gets **Apply**, **Save and
  close** and **Cancel** and the same dirty guard as R9. No `If-Match` (last writer wins, as today).
- **The read-only dialogs are documented** in SPEC §11 as a finite list: the Answer, Withdraw, Record check,
  Acknowledge, End lease, Post note, Close, Reopen, New task, New initiative, New key and Revoke forms are
  single-purpose forms with nothing to edit in place, and leases, asks and notes have no edit API.
- **Tests:** Vitest for the initiative form's dirty detection and button states (reusing the R9 module where
  it applies); Playwright on the initiative page: Apply stays open, Save and close closes, Cancel dirty asks.

### Phase E: column-click sorting

#### R11 Every table sorts by its column headers

- **The rule.** Every view whose data is a table sorts through `SortHeader` from 768 px up: a click, Enter or
  Space cycles ascending, descending, the view's default order; the `th` carries `aria-sort` and a direction
  mark (never colour alone); the header button keeps a 44 px target on the phone-sized touch layouts that show
  it. Below 768 px, where the tables are cards with no header row, `SortSelect` offers the same column and
  direction choices (so every sortable column, including those a narrow layout hides, has a path). The
  views are Tasks, Initiatives, the initiative page's Tasks, Archive, Actors and API keys (already so).
- **Removed.** `SortControl` is removed from those views. It remains only on **Now** and **Timeline**, which have
  no columns (cards and a chart): a plain select is acceptable only where there are no columns. The Backlog
  has no sort (R5).
- **Unchanged.** The column types and comparators (§11 "Sorting and saved view state"), the `sort=<column>&dir=`
  fragment query, the saved view state keys, the client-side sort and the default order. Existing links and
  saved queries keep working.
- **The rule is written down** where the web UI rules live (SPEC §11, since `docs/` holds only `ci.md`): a new
  table uses `SortHeader` and `SortSelect`; a dropdown-only sort is for views without columns. The SPEC
  paragraphs that say the headers are plain (Tasks, Initiatives, the initiative page, Archive, Actors) are
  rewritten.
- **Tests:** the tests that pin the plain headers (the per-view `*-view.spec.ts` and `*-chips.spec.ts`
  files and the Vitest view modules that assert no `aria-sort`) are rewritten in the same commits and keep
  every ordering behaviour they assert; Playwright per view family (Tasks, Initiatives, the initiative page,
  Archive, Actors) at desktop: click cycles the three states and sets `aria-sort`, the rows reorder, the
  fragment carries `sort` and `dir`, the saved view restores it, Enter and Space work; at phone: no header row,
  the Sort select reorders. A Vitest case that no view with columns still renders `SortControl`.

### Phase F: the spec, the quality bars and the sweep

#### R12 The spec matches the code

SPEC.md is updated **inside each task that changes behaviour**, never in a docs-only task: §4.3 (the column and
the migration), §6.4 (move, ready, sort, the `ETag` and `If-Match`, the document fields), §6.2 and §4.6 (the
`task_moved` event), §8 and the protocol text (the CLI), §11 (Backlog, the dialogs, the sorting rule, the tab
order and the phone tab bar), §15 (the new specs and features by file name), §16 (a Phase 6 row, present tense,
one line). `ci/repocheck` and every existing spec-consistency test stay green. No tracked report, record or
narrative is added.

#### R13 UI quality bars extend to the new surfaces

`a11y.spec.ts` (axe, both themes), `overflow.spec.ts` (no horizontal scroll), `density` and `viewports` cover the
Backlog (with the not-ready toggle on, with a drag in progress, empty, and with the dialog open) at phone,
desktop and wide, and the sorted tables with header buttons. 44 px targets on the phone for every new control.

#### R14 Green at the swept head

All lanes green at the final pushed sha: the push build and the one extended build (Stability and Mutation
stages run, empty flaky files). The mutation and coverage gates hold unchanged for every new Go package file
and every new `web/src/lib` module.

## Materiality rubric

Reject only on substance:

- a requirement's behaviour is absent or wrong in the live code;
- a test the requirement names is missing, red, or asserts the opposite of the requirement;
- the spec contradicts the live code;
- a secret is exposed.

Everything else verifies, with the gap recorded as a residual note: wording, form, provenance, process, and
**any number or claim in prose outside the spec** (commit messages, notes, issue comments, run artifacts).
Prose outside the spec is never a blocking ground.

Working clauses:

- file the rule, not the example: a finding names the general rule a bullet stands for, not just the one
  instance it noticed;
- read the direction of the evidence: a log line or event that could support either side of a finding is not
  evidence for either side;
- a review after a cure pass confirms the cure landed and does not re-audit the product from scratch;
- judge a hat or router by its contract, not its taste;
- a stale sweep is never process.

## Standing rules

- **Test recipes, verbatim:**
  - one Go package: `ci/run.sh go test -count=1 ./internal/<pkg>/`;
  - one scenario file, one database: `BOARD_GODOG_PATHS=<file>.feature BOARD_DB_LEG=sqlite|postgres ci/run.sh go
    test -count=1 ./features/ -run TestFeatures`;
  - frontend unit: `ci/run.sh sh -c 'cd web && npm run test'`;
  - one Playwright spec: `ci/run.sh sh -c 'cd e2e && npx playwright test <spec>'`;
  - lint: `ci/run.sh ci/lint.sh`;
  - the gates: `ci/run.sh ci/quality.sh`;
  - the whole suite: `ci/run.sh ci/suite.sh`, never run in parallel with another heavy command.
  - A Playwright spec needs the built UI embedded in the binary; if a recipe in `docs/ci.md` builds it first,
    use that. Always run from a shell with no `BOARD_*` variable set, except those a recipe sets.
- **Only the final sweep runs a whole tier.** Every other task runs the narrowest recipe that covers what it
  touched, plus `ci/run.sh ci/lint.sh` before every push. **Mutation testing (Gremlins, Stryker) and any
  container-heavy tier run only in CI**, never on the run's host, and no criterion here forces a local run.
- **Plan shape.** Pre-split at plan time, backend before the UI that needs it, in the order A, B, C, D, E, F:
  R1 into the migration and column with the document fields, the rank arithmetic, the move service and
  endpoint, the event; R2 into the readiness condition, `ready` on list and count, `sort=rank` with paging,
  the document `ready` field; R3 into `move` and `ls --ready` and the protocol text; R3b one task (the close transaction, then the initiative close); R4 into the route table
  and phone bar, then the dialog host module; R5 into the grouping and chip `lib/` module, the view, the
  toggles with their chips, the tile; R6 one task; R7 into the order `lib/` module, the buttons and keyboard,
  the pointer drag, the optimistic and rollback layer, the Playwright specs; R8 one task; R9 into the form
  model `lib/` module, the shared editor with tags, the dialog buttons and dirty guard, the conflict banner
  and live handling, the transitions in the dialog; R10 one task; R11 into the shared header and select
  wiring helper, then one task per view; R13 one task per spec file; R12 inside each task. The last three
  tasks are the sweep.
- **Screenshots for the operator.** Whenever a task changes how a view looks, take Playwright screenshots of it at
  phone and desktop in both themes into `/run/ralphd/artifacts/screenshots/` (never committed) and look at them
  before calling the task done. Send a few to the operator with the telegram-notify skill at each milestone:
  server done (R1 to R3), Backlog view with quick-add (R4 to R6), reordering (R7), dialogs (R9, R10), sorting
  (R11), sweep green.
- **Commits are made per task and pushed to `main`.** The title is `<area>: <imperative summary> (task NNN,
  R##)`, and the author is the git identity in `/config/creds/gitconfig`. A commit carries no tool or model
  attribution and no session links.
- **CI is Jenkins, not GitHub Actions.** There are no workflows.
  - **The job.** A push to `main` builds the multibranch job `board/ci`, branch `main`, at
    `https://jenkins.wisent-owl.ts.net/job/board/job/ci/`, through a webhook, with a periodic scan as a backstop.
  - **Credentials.** `/config/creds/jenkins.env` (`JENKINS_URL`, `JENKINS_USER`, `JENKINS_TOKEN`; load it with
    `set -a; . /config/creds/jenkins.env; set +a`). Use them only as curl basic auth
    (`-u "$JENKINS_USER:$JENKINS_TOKEN"`), and never print the file, the token or an auth header.
  - **Queries.** Pass `curl -g`. In the endpoints below, `…` means `$JENKINS_URL/job/board/job/ci`. A build lists
    two `lastBuiltRevision` SHA1s: the homelab shared library's and the repo's. A build is of a sha when either
    of them equals it.
- **After every push**, at the start of the next iteration and before picking a task, find the `board/ci/main`
  build of that sha and poll it to its result:
  - `GET …/job/main/api/json?tree=builds[number,result,building,actions[lastBuiltRevision[SHA1]]]{0,10}` finds
    the build;
  - `GET …/job/main/<n>/api/json` polls it;
  - `GET …/job/main/<n>/consoleText` reads its log.

  A build that is not `SUCCESS` is the next task, fixed at its root. If no build for the sha appears within 10
  minutes, trigger one with `POST …/job/main/build`. A build that never reached the Suite stage (an agent
  provisioning failure, or an API 5xx) is not judged; trigger another. **Jenkins nodes are shared: never wait
  for an idle node before dispatching.**
- **Waits.** A wait longer than about 85 % of the iteration cap is spanned with `deferred`, never by sleeping
  past the cap.
- **Judges use the CI evidence (review, verdict gate).** The gate results at a sha are its Jenkins builds: the
  push build and the sweep's extended build. A judge reads their status, consoles and archived `ci-results/`, and
  may run targeted single-package checks. A judge never re-runs `ci/run.sh`, `ci/suite.sh`, `ci/quality.sh`,
  `ci/mutation.sh`, Gremlins or Stryker in full. A verdict is `verified` or `rejected` from the evidence at
  hand. If a build the judge needs is still running, the judge says so as a finding rather than waiting.
- **The sweep's shape.** The last three tasks run in this order, all at the same `origin/main` head, and each is
  marked `sweep: true`:
  1. Under `ci/run.sh`:
     - the whole `go test -p=1 -count=1 ./...` tier;
     - `go build ./...`, `go vet ./...` and `gofmt -l` on the tracked `.go` files;
     - in `web/`, `npm run test` and `npm run build`.
  2. `ci/run.sh ci/suite.sh ci-results && ci/run.sh ci/quality.sh ci-results`.
  3. Confirm that the push build at that head is `SUCCESS`, that it ran the Mutation stage, and that its
     archived `ci-results/flaky-go.txt`, `ci-results/flaky-features.txt` and `ci-results/flaky-playwright.txt`
     are empty or absent (`GET …/job/main/<n>/artifact/ci-results/<file>`). Then:
     - trigger **one** extended build with `POST …/job/main/buildWithParameters?EXTENDED=true`;
     - poll it to its result;
     - require `SUCCESS`, with the Stability and Mutation stages run and empty flaky files.

  Sweep tasks commit nothing. **Nothing is committed after the sweep:** no CI-run report, record, close-out,
  notes file or doc touch-up. `origin/main`'s head when the run ends is the swept sha. If `origin/main` moved
  past the swept sha, the sweep is stale and re-runs. A stale sweep is never process. A review cure is the only
  thing that may land after the sweep, and it re-runs the whole sweep on the cured sha. Issue closure is a
  comment, not a tracked file.
- **Escape hatch.** A requirement the run proves contradictory or impossible is petitioned with the evidence,
  not silently dropped. Review adjudicates the petition. A threshold that real code cannot meet is a petition,
  never an edit to `ci/quality.json`. An axe rule that real markup cannot meet (for example inside a bundled
  third-party DOM) is a petition naming the rule and the evidence, not a disabled rule.
- **Engine defects to avoid by hand:**
  - every requirement here names its finite cases, and so must the tasks;
  - do not signal COMPLETE while tasks are pending;
  - when an approach ends in review, read the findings before replanning;
  - after any cure pass, check `tasks.json` for a task that depends on itself, and repair it by steer.

## Non-negotiables

- **No weakened test, and no gate loosened or skipped.** No `enabled: false`, no warn-only mode, no exemption or
  baseline file, no `// nolint` or `eslint-disable` without a stated reason on the line, no axe rule disabled,
  and no `skip` in a feature, spec or test. A test pinning behaviour this wave changes (the tab order and the
  phone tab bar, the plain table headers and the shared sort control on Tasks, Initiatives, the initiative page,
  Archive and Actors, the task preview being read-only, the list order claims, the task document's shape, the
  protocol text) is rewritten in the same commit, names the covering node it was rewritten to, and keeps every
  behaviour it asserted that still holds.
- **No raised timeout, budget, worker count or per-test bound.**
- **Playwright never retries**, and no visual-snapshot (pixel-diff) assertions. Time-dependent tests use an
  injected clock or the configurable intervals, never sleeps longer than a few seconds. Live-refresh tests wait
  on the DOM (at most a 5 s timeout), never on a fixed sleep.
- **Nothing in the UI polls on a timer.** Live data comes from the stream.
- **No new required contract field**: `If-Match` and every new request field and parameter is optional, and
  existing clients and the CLI work unchanged.
- **No secret** in a commit, a log line, an event, a golden file, a screenshot or a test fixture.
- **No homelab specifics in the repository** (hostnames, tailnet names, personal paths, the operator's notifier
  URL), except for the Jenkins job URL in `docs/ci.md` and the badge URLs in the README. The repository is meant
  to go public.
- **No external network request** from the UI or from tests beyond the containers and `httptest` receivers the
  suite starts. No drag-and-drop library from a CDN; if one is bundled it is pinned and bundled, but the
  pointer-event implementation of R7 is the expectation.
- **Migrations are additive and forward-only.**

## Budget

- 500 iterations, 5 approaches, a 72 h wall clock and a 120-minute iteration cap.
- Peer plan review and the peer verdict gate are on.
- Vigilant and router task selection are on; reflect is off.
- Docker access is on (sibling toolchain, testcontainers). Host networking is on (Jenkins is tailnet-only).
