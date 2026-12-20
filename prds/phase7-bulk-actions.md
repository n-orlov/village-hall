# Phase 7: bulk actions on Now, Tasks and the Backlog, and a CLI that closes several tasks at once

## What the operator gets

1. **Multi-select everywhere the operator clears work in batches.** Rows and tiles get an always-visible checkbox,
   a select-all checkbox with a mixed state, shift-click ranges, and a bulk bar that appears once something is
   ticked. One set of shared pieces in `web/src/lib` does this for every list (R3).
2. **Now's "Done, not closed" band closes in bulk**: **Close selected (N)** and **Close all (N)** for the rows
   shown under the current filters, one resolution for the batch, and a confirm that lists what will close (R4, R5).
3. **Now's "Expired leases" band acknowledges in bulk**: **Acknowledge selected (N)** and **Acknowledge all (N)**
   (R6).
4. **The Tasks list acts on a selection**: Close (one resolution), Mark done, Reopen, Add tag and Remove tag (R7).
5. **The Backlog acts on a selection of tiles**: To top and To bottom as a block that keeps the tiles' order, and
   Close (R8).
6. **`vh task close` takes several refs** with one line per ref and an exit code a script can trust (R1).
7. **`vh note ls` lists notes** instead of posting a broadcast note that says "ls" (R2).

Every bulk action is **best effort**: each item is sent on its own, the rest go on when one fails, one toast sums
up the batch, and the rows that failed or were skipped stay ticked with their reason.

This is the whole of Phase 7. `SPEC.md` is the product spec; where this PRD and `SPEC.md` disagree, **this PRD
wins** and the spec is corrected in the same commit (R9).

### Decisions already made by the operator (do not re-litigate)

- **No new endpoint and no API change.** The UI and the CLI send the existing per-item requests
  (`POST /tasks/{ref}/close`, `/done`, `/reopen`, `PUT`/`DELETE /tasks/{ref}/tags/{tag}`, `POST /tasks/{ref}/move`,
  `POST /leases/{ref}/ack`), **one at a time**, in the order the rows are shown (the one exception is the Backlog's
  To top, R8). The UI sends them through one shared batch runner (R3), each exactly as the single-item forms send it
  today, and never retries one. The CLI sends each ref exactly as its single-ref command does today, with its one
  transport retry and fresh `Idempotency-Key` per ref (SPEC §5).
- **"All" means the rows shown.** Close all, Acknowledge all and select-all cover exactly the rows drawn under the
  view's current filters (initiative, tag, search, toggles), never hidden ones. The count on the button is that
  number. The Tasks view already loads every match of its query (paged to the end), so there is no "select all
  N matching" link. **While the rows shown do not answer the current filters** (a read for them is still out, or it
  failed and the previous rows are still drawn; on Tasks, for the section or the table), every bulk action button,
  Close all, Acknowledge all and the select-all checkbox are disabled, and the ticked keys stay as they are until the
  read lands.
- **Only the checkbox selects.** A row's or tile's title link opens what it opens today.
- **One resolution per batch**, chosen in the confirm, default `completed`.
- **A done task never holds a live lease** (SPEC §4.3, "Done and active are exclusive"), so Now's Done, not closed
  band has no lease to flag.
- **A bulk close of a row with live leases is allowed and flagged.** On the Tasks list and the Backlog, the confirm
  lists, under every row whose `live_leases` (each `TaskListItem` already carries them) is not empty, one line per lease,
  whoever holds it: `ends lease L<n> of <holder>: <intent>`. The server ends those leases on close.
- **Bulk Mark done never forces.** A ticked open row with one or more live leases (any holder) is skipped with the
  reason `held by <holder> (L<n>)` (every lease, comma separated); the operator marks such a task done from its own
  dialog.
- **Confirms are computed when they open.** Their row lists, lease lines and skips come from the rows as drawn at that
  moment and are not reconfirmed. A lease that starts after the confirm opened is the server's business: a close ends
  it as usual, and a Mark done the server refuses because of it is that row's failure.
- **Tasks list action set:** every action button is shown while anything is ticked, labelled with the number of
  ticked rows it applies to (`Mark done (3)`); a button that applies to none is disabled. Rows it does not apply to
  are listed in the confirm as skipped, with the reason, and counted as `skipped` in the toast. Applies-to, exactly:
  - Close: `open` and `done`;
  - Mark done: `open` with no live lease;
  - Reopen: `done` and `closed`;
  - Add tag: rows that are not `closed` (the button's count), then, once the tag is typed, those of them that do not
    carry it as an own tag and have fewer own tags than the limit `lib/taskTags.ts` enforces (a full row is skipped
    with the reason that check gives);
  - Remove tag: rows that are not `closed` and carry at least one own tag (the button's count), then, once the tag is
    chosen, those of them that carry it as an own tag.

  A refusal the client cannot foresee (a reopen in a closed initiative, a task that changed meanwhile) is the
  server's answer, reported as that row's failure.
- **The Backlog has no move to another initiative** (a task's initiative is immutable, SPEC §6.4) and **no drag of a
  whole selection** (a later item). Dragging a single tile works as today and ignores the selection.
- **Notes stay immutable.** There is no `vh note rm`.

## Context the run needs

- Phases 0 to 6 are done and green at `b1fe00d`, the parent of the commit that adds this PRD. Read `SPEC.md` §4.3,
  §4.4, §5.3, §6.4, §6.5, §6.8, §8 (`vh task close`, `vh note`, `vh notes`, the exit codes, the protocol text and its
  version rule) and §11 (Now, Tasks, Backlog, the dialog rules), `api/openapi.yaml`, `internal/cli`
  (`tasktransitions.go`, `notes.go`, `taskparse.go`, `tree.go`, `protocol.txt`, `helpagent.go`), `web/src`
  (`Now.svelte`, `NowDock.svelte`, `NowPanel.svelte`, `NeedsAttention.svelte`, `Tasks.svelte`, `Backlog.svelte`,
  `TaskCloseForm.svelte`, `Dialog.svelte`, `Toast.svelte`, `lib/attention.ts`, `lib/attentionActions.ts`,
  `lib/attentionView.ts`, `lib/nowBands.ts`, `lib/needsAttention.ts`, `lib/tasksView.ts`, `lib/taskTags.ts`,
  `lib/backlog*.ts`, `lib/live.ts`), `features/`, `e2e/` (`backlog-order.spec.ts` shows how a test holds a refresh
  behind a route gate) and `docs/ci.md` before planning.
- The pattern to follow is the earlier phases': Godog on both databases for CLI behaviour, Vitest for `web/src/lib`,
  Playwright for views, live refresh through `web/src/lib/live.ts`. **Components stay thin; logic lives in
  `web/src/lib/*.ts` with unit tests** (the TypeScript mutation gate covers `web/src/lib` only; the CRAP ceiling is
  8 for Go and TS).
- The Phase 0b UI rules apply to every new control and dialog: the one `Dialog` component (a bottom sheet on the
  phone), no horizontal scroll, 44 px hit areas and 16 px inputs on the phone, axe clean in both themes, tables from
  768 px and cards below.
- Today: every band action, close, ack and transition acts on one item through its own form; there is no selection
  anywhere; `vh task close` takes exactly one ref; `vh note <word>` posts any word but `show` as a summary; the Tasks
  view draws a Needs attention section (at most 200 tasks, `lib/needsAttention.ts`) above its sorted table and leaves
  those tasks out of the table; Playwright retries a failed test once (`retries: 1`, an operator ruling) and records
  a test that passed on its retry as a `<flakyFailure>` or `<flakyError>` in its JUnit.

Symbols, files and section numbers refer to `SPEC.md` and the code at `b1fe00d`. Drift is expected and is not a
finding: if a reference has drifted, find the current site and carry on.

## Issues in scope

Six Village Hall items name this work: board-65 (Now bulk close and the shared pieces), board-66 (`vh task close`
with several refs), board-67 (Now bulk acknowledge), board-68 (Tasks list bulk actions), board-69 (Backlog bulk move
and close) and board-63 (`vh note ls`). Read them for context. **This PRD is the whole statement and wins wherever an
item's text differs** (board-65's live-lease warning on Now cannot arise, board-66's bulk endpoint and board-69's
cross-initiative move are dropped, board-63's `vh note rm` and short-summary refusal are dropped).

**Not in scope:** a server bulk endpoint or any API change; moving tasks between initiatives; dragging a selection as
a block; bulk actions on the Timeline, Initiatives, Archive, Actors, Notes, the initiative page or the other Now bands
(open asks, overdue watches, conflicts); bulk edit of titles, descriptions or dependencies; undo; deleting or
retracting notes; keyboard shortcuts beyond what a checkbox and a button already do.

## Requirements

Each requirement is a behaviour plus the tests that fail without it. "Both databases" means the Godog feature runs on
the SQLite and the Postgres leg. "Phone", "desktop" and "wide" are the Playwright viewports of `e2e/viewports.ts`
(390×844, 1440×900 and 2560×1080).

### Phase A: the CLI

#### R1 `vh task close` closes several refs in one call

- `vh task close <ref> [<ref>…] [--resolution R] [--for operator] [--json]`. Refs equal ignoring letter case are one
  ref (the first position is kept); a short ref and a ULID of the same task are two refs, and the second answers as
  already closed. No ref or an unknown flag is a usage error, exit 2, as today.
- **One ref after that dedupe behaves exactly as today**, a malformed one included (it is sent and answers as it does
  today): the same output, the same error line and `next`, the same exit code, with or without `--json`.
- **With two or more refs**, every ref is checked against the ref grammar (§8.2) before any request is sent: a
  malformed one is a usage error naming it, exit 2, and closes nothing. Then each ref is closed by its own request, in
  the order given; the flags apply to every ref.
- **Several refs**: on stdout one line per closed ref, `ok <ref> closed (<resolution>)`; on stderr one line per failed
  ref, `error <ref>: <detail> → <next>` (the `→ <next>` part only when the answer has one); each stream keeps ref
  order. Then, only when one or more failed, a last stderr line `error: <k> of <n> not closed: <refs>`. Exit 0 when
  every ref closed. When some failed: the exit code each failure would give alone today, if they all share one (6
  when every failure is a state conflict, 4 when every failure is an unknown ref), else 1.
- A usage error (exit 2) prints nothing on stdout and the usage diagnostic, naming the malformed ref, on stderr, with
  or without `--json`.
- `--json` with several refs that pass the check prints one JSON array on stdout of
  `{ref, ok, status, task?, error?, next?}` in order and nothing on stderr: `task` is the task document when closed, `status` the HTTP status, or `0` when no answer came (a
  transport error); the exit code is the same as without `--json`.
- The close usage line, `internal/cli/protocol.txt` (keeping its line and column budget) and SPEC §8 name the
  several-ref form; `help_agent.feature` asserts it. The protocol version stays 7: the change is additive and no
  agent has to behave differently.
- **Tests:** Godog CLI scenarios on both databases: three open refs all closed (exit 0, three `ok` lines); a mix of
  closed, already closed and unknown refs (the lines on their streams in order, the summary line, exit 1); every
  failure already closed (exit 6); every failure unknown (exit 4); a malformed ref among good ones (exit 2, nothing
  closed), with and without `--json` (empty stdout, the ref named on stderr); `board-1 BOARD-1` (one ref: today's single-ref output); `--resolution dropped` applied to each;
  `--for operator` recorded on each close; the `--json` array shape with an empty stderr; one ref unchanged in text,
  `--json` and exit code for success, already closed, unknown and malformed (`vh task close nonsense` exits 4 as
  today). Go unit tests of the exit-code rule, the duplicate rule and the
  transport-error entry.

#### R2 `vh note ls` lists notes, and subcommand words are never posted

- A first argument of exactly `ls` or `list` (lower case) makes `vh note` run `vh notes` with the remaining
  arguments: the same flags, output and exit codes. They are aliases, registered in the command tree (`tree.go`)
  beside `show`; `vh notes` is unchanged. (`vh note "ls"` is the same command line, so it lists too.)
- On the posting path, `vh note "<summary>"` refuses with the note usage line and exit 2, posting nothing, when the
  trimmed summary is one word equal, ignoring case, to `ls`, `list`, `rm`, `delete`, `edit`, `help` or `show`
  (`LS`, `Rm`, ` help `). `vh note show <N…>` is unchanged. A longer summary that starts with such a word
  (`ls output attached`) posts as today, and so does every other summary.
- `NoteUsage`, `protocol.txt` and SPEC §8 say so; `help_agent.feature` asserts the alias. The protocol version
  stays 7.
- **Tests:** Godog CLI scenarios: `vh note ls` and `vh note list --task <ref>` print what `vh notes` and
  `vh notes --task <ref>` print; `LS`, `Rm`, `delete`, `edit`, `help` and a padded ` help ` exit 2 with no note
  created (count the notes before and after); `ls output attached` posts. Go unit tests of the summary check.

### Phase B: the shared selection pieces

#### R3 Selection store, bulk bar and batch runner

All three are `web/src/lib` modules (no DOM in the logic) plus one thin Svelte component for the bar, written so
every list in R4 to R8 uses the same code.

- **Selection store** (`lib/selection.ts`), keyed by the row's stable key (task ref or lease ref) over an ordered
  list of visible keys:
  - `toggle(key)`; `toggle(key, {shift: true})` after an anchor ticks or unticks every key between the anchor and
    `key` inclusive in visible order, to the state `key` takes; the anchor is the last key toggled without shift;
    with no anchor a shift toggle is a plain toggle;
  - `selectAll()` ticks every visible key; `clear()`; the select-all state is `none`, `some` or `all` over the
    visible keys, and the header checkbox shows it as unchecked, mixed (`indeterminate`, `aria-checked="mixed"`) or
    checked; clicking it when `none` or `some` ticks all, when `all` clears;
  - `setVisible(keys)` on every refresh **prunes** ticked keys that are no longer visible (closed elsewhere,
    filtered out) and keeps the rest; a new key arrives unticked; the anchor is dropped when its key goes;
  - per-key reason text, set by the batch runner and cleared when the key is unticked or later succeeds.
- **Batch runner** (`lib/batch.ts`): runs one async step per item sequentially in the order given, never stops on a
  failure, and returns per-item outcomes `ok`, `failed(message)` or `skipped(reason)`. Its summary is exactly one
  line: `<Verb> <ok>`, then when present `, <k> failed: <ref> <message>` for the first failure and `, and <m> more`
  beyond it, then when present `, <s> skipped`. For example `Closed 11, 1 failed: board-12 already closed`. A second
  run while one is in flight is refused. After a run, ok items are unticked; failed and skipped items that are still
  visible are ticked with their reason (an item that a **Close all** or **Acknowledge all** sent while unticked is
  ticked when it fails). **Visibility wins:** an item no longer visible when its outcome lands (closed or acknowledged
  elsewhere meanwhile) is never ticked again; its failure still counts in the toast. Cancelling a confirm changes
  neither the items nor the selection.
- **Bulk bar** (`BulkBar.svelte`): appears when one or more keys are ticked; shows `N selected`, the view's action
  buttons and **Clear selection**; is sticky at the bottom of its band or view, with a 44 px target per button on the
  phone; and announces the selected count through a polite live region. While a batch runs, its buttons are disabled
  and it shows progress (`Closing 3 of 11`); while a batch runs in one Now band, the other band's bulk actions are
  disabled too. A collapsed band keeps its selection and hides its bar.
- **Tests:** Vitest for each case by name: toggle; shift range forward and backward; unticking a range; shift with no
  anchor; select-all from none, some and all; the three states; pruning on refresh (a ticked key leaving, the anchor
  leaving, a new key arriving unticked); the runner's order; continue after a failure; skipped outcomes; the summary
  text for all ok, one failure, three failures, skipped only and mixed; the in-flight refusal; ok items unticked;
  failed and skipped items ticked with their text; a failed item of an "all" run ticked; a failed item that left the
  visible keys before its outcome landed not ticked but counted; a cancelled confirm leaving the selection as it was.

### Phase C: Now

#### R4 Now "Done, not closed" closes in bulk

- Every row of the Done, not closed band has a checkbox (a real `input type=checkbox` with the accessible name
  `Select <ref> <title>`), always visible; the band header has the select-all checkbox. Shift-click ranges work.
- The bulk bar offers **Close selected (N)**. The band's header (the accordion header on narrow screens and the dock
  header on wide ones, `Now.svelte` and `NowDock.svelte`) also offers **Close all (N)** whenever the band shows one or
  more rows, N being the rows shown under the current Now filters.
- Both open one confirm `Dialog`: a resolution select (`completed` by default, then `dropped`, `superseded`,
  `duplicate`) and the list of refs and titles to close. **Close N** runs the batch over the refs the confirm listed
  (a refresh after the confirm opened does not change the list); **Cancel** changes nothing.
- The batch sends `POST /tasks/{ref}/close` with the resolution per row through R3's runner, then shows the summary
  toast. Rows that closed leave the band through the live refresh; rows that failed stay ticked with their error
  under the row.
- **Tests:** Vitest for the band's confirm model (the rows, the frozen ref list, the request per row). Playwright
  `now-bulk-close.spec.ts` at desktop and phone, with three done tasks on two initiatives: ticking two closes both as
  `completed` (read back through the API); **Close all** under an initiative filter closes only the filtered rows and
  leaves the other initiative's done task in place; a refusal injected with `page.route` on one task's close request
  (a 409 in the server's problem shape) shows `1 failed` in the toast, and that row stays ticked with its error;
  shift-click ticks a range; the select-all checkbox goes mixed, then all; a task closed through the API while ticked
  leaves the band and the selection (the selected count drops); a ticked task closed through the API while its close
  request is held by a route gate leaves the band, is counted as failed in the toast and is not ticked again; Cancel
  leaves the selection as it was; while an
  initiative filter change's read is held by a route gate, Close all and the bulk bar are disabled.

#### R5 Narrow screens and the title link

- On the phone the checkbox has a 44 px hit area and does not shrink the title below its existing width rules. The
  bulk bar is sticky at the bottom of the band, above the phone tab bar, and never covers the last row (the band gets
  bottom padding equal to the bar's height while it shows).
- The row's title link opens what it opens today; ticking never opens it.
- **Tests:** Playwright in `now-bulk-close.spec.ts` at phone: tapping the checkbox ticks without opening; tapping the
  title link opens; the bar is visible at the bottom and the last row's controls can still be tapped (element at
  point). `e2e/touch.spec.ts` gains the new checkboxes and bulk bar buttons in its 44 px target list.

#### R6 Now "Expired leases" acknowledges in bulk

- The Expired leases band gets the same checkboxes, select-all and shift ranges as R4, keyed by lease ref. The bulk
  bar offers **Acknowledge selected (N)** and the band header **Acknowledge all (N)** for the rows shown.
- A light confirm: `Acknowledge N expired leases?` with **Acknowledge** and **Cancel**. The batch sends
  `POST /leases/{ref}/ack` per row, with the summary toast `Acknowledged N` (and failures as in R3). Rows leave through
  the live refresh, and the band count and nav badges update.
- **Tests:** Playwright `now-bulk-ack.spec.ts` at desktop and phone, with three expired leases on two initiatives:
  acknowledge two selected (they leave, the count drops by two); Acknowledge all under an initiative filter
  acknowledges only that initiative's; a lease acknowledged through the API after the confirm opens, with the
  refresh held behind a route gate until the toast shows, counts as ok (a second acknowledgement answers 200 and
  changes nothing); a refusal injected with `page.route` on one lease's ack stays ticked with its error.

### Phase D: Tasks and the Backlog

#### R7 The Tasks list acts on a selection

- A checkbox on each card of the Needs attention section, a checkbox column first in the table (from 768 px) and a
  checkbox on each card below 768 px. One select-all checkbox sits above the section, or above the table when there
  is no section; the table header row's checkbox drives the same selection. The visible order the selection uses is
  the section's order, then the table's current sorted order, so a shift range can cross from the section into the
  table, and select-all covers both. The column-header sorting (`SortHeader`, Phase 6) keeps working; the checkbox
  column is not sortable.
- The bulk bar offers **Close (n)**, **Mark done (n)**, **Reopen (n)**, **Add tag (n)** and **Remove tag (n)**, with
  the applies-to rules and skipped reporting of the decisions above. Close's confirm takes one resolution and shows
  the lease lines of the decisions above. Mark done's confirm lists the rows it skips for live leases. Reopen asks a
  light confirm. Add tag and Remove tag ask for one tag, normalised and checked by `lib/taskTags.ts`'s rules before
  anything is sent; the confirm then shows the exact rows it will change and those it skips. The Remove tag field
  offers the own tags of the ticked rows.
- On the phone the fixed **New task** button is hidden while anything is ticked, and the bulk bar sits where it was,
  above the tab bar; the bar's buttons wrap onto a second line rather than scroll; the list gets bottom padding equal
  to the bar's height so the last card stays reachable.
- **Tests:** Vitest for the applies-to function per action and status (open, done, closed; with and without a live
  lease), the skipped reasons, the tag plan per case by name (a closed row, a row with the tag as an own tag, a row
  with it only inherited from its initiative, a row without it, a row at the tag limit), the Remove tag count, the
  lease lines, and the combined visible order (a section and a table; the section at its 200-task cap with more
  tasks needing attention; a section with an empty table; a table with no section).
  Playwright `tasks-bulk.spec.ts` at desktop and phone: a bulk close as `dropped` of an open row with another actor's
  live lease (its lease line shows, and the lease is ended) and a done row; Mark done over three open rows where one
  holds a live lease skips that one; Reopen of a done and a closed row; Add tag to three rows where one has it
  already (two requests, one skipped); Remove tag; a grammar refusal sends nothing; Reopen of a closed task in a
  closed initiative fails with the server's message and stays ticked; Mark done of a row whose lease another actor
  started after the confirm opened (through a separate actor's API context, as `e2e/force_done.spec.ts` does; a lease
  of the browser's own actor would be ended by the done) fails and stays ticked; a shift range from a Needs attention card into the table;
  on desktop the column headers still cycle the sort with the checkbox column present, and on the phone the sort
  select changes it, with shift ranges following the sorted order on both; on the phone the New task button is hidden
  while rows are ticked, and the bar's buttons and the last card are tappable (element at point); while a filter
  change's read is held by a route gate, and after it fails, the bulk buttons and select-all are disabled.

#### R8 The Backlog acts on a selection of tiles

- Each tile gets a checkbox; each initiative group gets its own select-all; shift ranges stay within a group. The
  bulk bar offers **To top**, **To bottom** and **Close**.
- **To top and To bottom move the ticked work tiles of each group as a block in their current relative order.** To
  top sends `POST /tasks/{ref}/move {top: true}` for that group's ticked tiles **from last to first** (the one request
  order that is not display order); To bottom sends `{bottom: true}` from first to last; groups go in display order.
  Watch tiles (no reorder controls) are skipped with their reason. A group whose ticked tiles already form the block
  at the top (for To top) or at the bottom (for To bottom), in that order, sends nothing for that group, and its tiles
  count as `ok` (unticked, in the `Moved` count), as does a move the store reports as changing nothing. The new order
  shows at once, and live refreshes are held while the batch runs. When it settles, the view reads the order once from
  the server: successful moves stay, nothing is rolled back, and failed tiles stay ticked with their error.
- Close works as on Now (R4), with the lease lines of the decisions above (they can appear only for tiles shown under
  **Show not ready** or **Show watch**, since a ready task holds no live lease).
- After a batch, the selection follows R3: ok tiles are unticked, failed and skipped ones stay ticked.
- **Tests:** Vitest for the block-move plan by name: To top and To bottom of tiles spread through a group; two groups;
  a watch tile skipped in a mixed group; a block already at the top, and one already at the bottom, sends nothing and
  counts as ok; a batch of a stationary group and a moving group (the toast and the unticked tiles); the request order; a failure in the middle of the batch (the moves before and after it are sent, the failed tile stays
  ticked). Playwright `backlog-bulk.spec.ts` at desktop and phone: tick three non-adjacent tiles and To top puts them
  first in their order (and it survives a reload); To bottom likewise; a bulk close of two; a refusal injected with
  `page.route` on the middle tile's move leaves the other two moved (read back after a reload) and the middle one
  ticked with its error.

### Phase E: the spec, the quality bars and the sweep

#### R9 The spec matches the code

SPEC.md is updated **inside each task that changes behaviour**, never in a docs-only task: §8 and the protocol text
(R1, R2), §11 (the selection model, the bulk bar, the Now bands, Tasks, the Backlog, the confirm dialogs), §15 (the
new specs and features by file name), §16 (a Phase 7 row, present tense, one line). `ci/repocheck` and every existing
spec-consistency test stay green. No tracked report, record or narrative is added.

#### R10 UI quality bars extend to the new surfaces

`a11y.spec.ts` (axe, both themes) and `overflow.spec.ts` (no horizontal scroll), at phone, desktop and wide, cover
exactly these states, through the existing theme and viewport helpers: Now with ticked rows in each of the two bands
and the bulk bar showing; each of the eight confirms open (Now close, Now acknowledge, Tasks close, Mark done, Reopen,
Add tag, Remove tag, Backlog close); the Tasks list with ticked rows at table and card widths; the Backlog with
ticked tiles. `touch.spec.ts` covers the 44 px targets (R5).

#### R11 Green at the swept head

All lanes are green at the final pushed sha: the push build and one extended build with full mutation (Stability and
Mutation stages run, empty flaky and leg-divergence files, and no `<flakyFailure>` or `<flakyError>` in
`junit-playwright.xml`). The
mutation and coverage gates hold unchanged for every new Go file and every new `web/src/lib` module.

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

- **Run and repo.**
  - Commit per task and push to `origin main`. Commit title: `<area>: <imperative summary> (task NNN, R#)`, using the
    git identity in `/config/creds/gitconfig`.
  - Never rebase, amend, squash or force-push main. If a push is refused because main moved, `git pull --no-rebase`,
    re-run the task's own tests, and push.
- **No AI attribution.** No `Co-Authored-By`, `Claude-Session` or "Generated with" trailer, and no model or tool
  name, anywhere. Before every push,
  `git log --format=%B origin/main..HEAD | grep -iE 'co-authored-by|claude-session|generated with'` must print
  nothing.
- **Test recipes, verbatim.** Run them from a shell with no `BOARD_*` or `VH_*` variable set, except those a recipe
  sets. Each runs one sibling container at a time, with the parallelism its tool defaults to.
  - one Go package: `ci/run.sh go test -count=1 ./internal/<pkg>/`
  - one scenario file on SQLite: `BOARD_GODOG_PATHS=<file>.feature BOARD_DB_LEG=sqlite ci/run.sh go test -count=1 ./features/ -run TestFeatures`
  - the same on Postgres: `BOARD_GODOG_PATHS=<file>.feature BOARD_DB_LEG=postgres ci/run.sh go test -count=1 ./features/ -run TestFeatures`
  - one Vitest file: `ci/run.sh sh -c 'cd web && npx vitest run src/lib/<file>.test.ts'`
  - one Playwright spec, after any change under `web/`:
    `ci/run.sh sh -c 'cd web && npm run build' && ci/run.sh sh -c 'cd e2e && npx playwright test <file>.spec.ts'`
    (`e2e/serve.sh` builds the UI only when `internal/webui/dist` is missing)
  - lint: `ci/run.sh ci/lint.sh`, before every push
- **Only the sweep runs a whole tier.** No task runs `ci/suite.sh`, `ci/quality.sh`, `ci/perf.sh`, the whole Vitest
  suite or the whole Playwright suite locally. Whole-tier evidence comes from Jenkins builds of pushed commits.
- **No local mutation.** Never run `ci/mutation.sh`, Gremlins or Stryker on this host.
- **Playwright retries only as configured.** The config's `retries: 1` stays; no test, spec or config adds a retry.
  A test that passed only on its retry is red.
- **One CI container at a time.** Before any `ci/run.sh`, check
  `docker ps --filter label=ralphd.run=<run> --filter ancestor=board-ci:local`. Label siblings
  `--label ralphd.run=<run> --label ralphd.role=sibling --user 1000:1000`. Remove only the run's own leftovers, by
  exact name. Never remove, prune or recreate a Docker volume. Local timings are never evidence.
- **Credentials.** `set -a; . /config/creds/jenkins.env; set +a`, then `curl -g -u "$JENKINS_USER:$JENKINS_TOKEN"`.
  `…` means `$JENKINS_URL/job/village-hall/job/ci`. Never print a token, credential file or auth header.
- **CI dispatch.** CI is Jenkins, the multibranch job `village-hall/ci`, branch `main`, built on push by webhook.
  **Jenkins nodes are shared: never wait for an idle node before dispatching.**
  - After every push, at the start of the next iteration and before picking a task, find the build of the sha with
    `GET …/job/main/api/json?tree=builds[number,result,building,actions[lastBuiltRevision[SHA1]]]{0,10}` (a build
    lists two `lastBuiltRevision` SHA1s, the shared library's and the repo's; it is of a sha when either equals it).
    If none appears in 10 min, `POST …/job/main/build`.
  - Poll `…/job/main/<n>/api/json`; read `…/job/main/<n>/consoleText` and the archived `ci-results/`.
  - A FAILURE or UNSTABLE build of your sha is the next task, fixed at its root. A flaky test counts as red. An
    ABORTED build superseded by a newer push (its description says so) is not judged; judge the newer one. A build
    that never reached the Suite stage (agent provisioning, an API 5xx) is not judged; trigger another.
  - Never stop a Jenkins build by hand.
- **Waits.** A wait longer than about 85 % of the iteration cap is spanned with `deferred` (`until` = the estimated
  end), never by sleeping past the cap.
- **Judges use the CI evidence (review, verdict gate).** The gate results at a sha are its Jenkins builds. A judge
  reads their status, consoles and archived `ci-results/`, and may run targeted single-package or single-spec checks;
  it never re-runs `ci/suite.sh`, `ci/quality.sh`, `ci/mutation.sh`, Gremlins or Stryker in full. If a build the
  judge needs is still running, it says so as a finding rather than waiting.
- **Screenshots for the operator.** Whenever a task changes how a view looks, take Playwright screenshots of it at
  phone and desktop in both themes into `/run/ralphd/artifacts/screenshots/` (never committed) and look at them
  before calling the task done. Send a few to the operator with the telegram-notify skill at each milestone: Phase A
  done, Now (R4 to R6), Tasks (R7), Backlog (R8), sweep green. A send that was missed goes out with the next one; a
  missed send is never a blocking ground.
- **Plan shape.** Pre-split at plan time, in this order, each task carrying its own spec edits:
  1. R1 (the command, the output and the exit rule; then `--json` and the protocol text);
  2. R2;
  3. R3 (the selection store; the batch runner and its summary; the bulk bar component);
  4. R4 (the confirm model; the band wiring; the Playwright spec), with R5 in the same tasks;
  5. R6;
  6. R7 (the applies-to, tag plan and visible-order module; the section, table and card wiring; the Playwright spec);
  7. R8 (the block-move plan module; the wiring; the Playwright spec);
  8. R10, one task per spec file;
  9. a spec-against-code read of SPEC §8 and §11 against the live behaviour (R9), which the sweep depends on;
  - then the sweep.
- **The sweep.** One task, `sweep: true`, last, committing nothing, at the final `origin/main` head:
  1. Under `ci/run.sh`: `go build ./...`, `go vet ./...`, `gofmt -l` on the tracked `.go` files, and in `web/`
     `npm run test` and `npm run build`.
  2. The push build of the head is build 1. It must end `SUCCESS`, with `ci-results/flaky-go.txt`,
     `flaky-features.txt`, `flaky-playwright.txt` and `leg-divergence.txt` empty or absent
     (`GET …/job/main/<n>/artifact/ci-results/<file>`), and no `<flakyFailure>` or `<flakyError>` in
     `ci-results/junit-playwright.xml`.
  3. Only after build 1 has ended `SUCCESS` (a queued parameterized build stops a running push build, docs/ci.md
     "Superseded builds"), `POST …/job/main/buildWithParameters?EXTENDED=true&MUTATION_FULL=true` is build 2,
     dispatched at once (never waiting for an idle node) and polled to its result. It must end `SUCCESS`, with the
     Stability and Mutation stages run and the same files clean.

  If a build fails, cure the root cause and re-sweep at the new head (a cure pass reopens this same `sweep: true`
  task). If the nightly holds main, wait for it; it does not count. **Nothing is committed after the sweep:** no
  CI-run report, record, close-out, notes file or doc touch-up. `origin/main`'s head when the run ends is the swept
  sha. If `origin/main` moved past the swept sha, the sweep is stale and re-runs. A review cure is the only thing that
  may land after the sweep, and it re-runs the whole sweep on the cured sha. Issue closure is a comment, not a tracked
  file.
- **Escape hatch.** A requirement the run proves contradictory or impossible is petitioned with the evidence, not
  silently dropped. A threshold real code cannot meet is a petition, never an edit to `ci/quality.json`. An axe rule
  real markup cannot meet is a petition naming the rule and the evidence, not a disabled rule.
- **Engine defects to avoid by hand.**
  - Every task names its finite cases.
  - Do not signal COMPLETE while tasks are pending.
  - When an approach ends in review, read the findings before replanning.
  - After any cure pass, check `tasks.json` for a task that depends on itself, and repair it by steer.

## Non-negotiables

- **No weakened test, and no gate loosened or skipped.** No `enabled: false`, no warn-only mode, no exemption or
  baseline file, no `// nolint` or `eslint-disable` without a stated reason on the line, no axe rule disabled, and no
  `skip` in a feature, spec or test. A test pinning behaviour this wave changes (the one-ref close usage line, the
  note usage line, the protocol text, the Now band, Tasks row and Backlog tile markup, the Tasks column set) is
  rewritten in the same commit, names the covering node it was rewritten to, and keeps every behaviour it asserted
  that still holds.
- **No raised timeout, budget, worker count, retry count or per-test bound.**
- **No visual-snapshot (pixel-diff) assertions.** Live-refresh tests wait on the DOM (at most a 5 s timeout), never
  on a fixed sleep.
- **Nothing in the UI polls on a timer.** Live data comes from the stream.
- **No API change**: no new endpoint, request field, parameter or response field. Existing clients and scripts work
  unchanged except where R1 and R2 change the CLI on purpose (`vh note ls`, `vh note list` and the one-word summaries
  R2 refuses; a malformed ref among several refs to `vh task close`); a single-ref `vh task close` is byte-for-byte
  unchanged.
- **No secret** in a commit, a log line, an event, a golden file, a screenshot or a test fixture.
- **No homelab specifics in the repository** (hostnames, tailnet names, personal paths, the operator's notifier URL),
  except the Jenkins job URL in `docs/ci.md` and the badge URLs in the README.
- **No external network request** from the UI or from tests beyond the containers and `httptest` receivers the
  suite starts.
- **No migration** (this phase needs none).

## Budget

- 300 iterations, 4 approaches, a 48 h wall clock and a 120-minute iteration cap.
- Peer plan review and the peer verdict gate are on.
- Vigilant and router task selection are on; reflect is off.
- Docker access is on (sibling toolchain, testcontainers). Host networking is on (Jenkins is tailnet-only).
