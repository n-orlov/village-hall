# Phase 10: collapsible Backlog groups, a message when a view fails to load, and two spec corrections

## What the operator gets

1. **Backlog groups that collapse** to their header, one by one or all at once, and stay so in this browser: after a
   reload, in a new tab, and on every return to the view (R1, R2).
2. **A message instead of a blank page** when the code of a view cannot be loaded, for example after a deploy (R3).
3. **Two corrections in the documents**: handles always include the host, and the text of migration `00020` shows two
   real spellings of one label (R4).

This is the whole of Phase 10. `SPEC.md` is the product spec; where this PRD and `SPEC.md` disagree, **this PRD wins**
and the task that changes the behaviour corrects the spec in the same commit.

### Decisions already made by the operator (do not re-litigate)

- The collapsed groups are kept in `localStorage`, per browser. They do not expire and are not synced.
- On a first visit every group is expanded.
- A collapsed initiative that is later closed or gone is dropped from what is saved.
- A live refresh leaves a collapsed group collapsed. Adding a task to it with the quick-add box expands it.
- A handle is `<kind>:<host>:<rest>`. The documents give this as a generic rule and name no further agent tool.

### Decisions made in this PRD

- **The key is `vh.view.v1.backlog-collapsed`**, holding `{"v":1,"collapsed":["<slug>", …]}`. `vh.view.v1.backlog` is
  taken: it holds the filters, and is removed when they are cleared.
- **Collapse is not part of the filters.** It is not in the fragment, makes no history entry, and Clear filters does
  not change it. Unlike the filters, it is restored on Back, Forward and reload too. The Timeline's collapse, which is
  kept per history entry, does not change.
- **Collapse all and Expand all act on the groups drawn.** A group that the filters hide keeps its state.
- **A group expands when the user needs to see into it**: after a quick-add to it, and when a bulk action ends with a
  failed or skipped tile in it, because the reason is written on the tile.
- **Tiles cannot be dragged between initiatives**, so nothing is dropped into a collapsed group and nothing expands on
  hover.
- **A view that failed to load offers Reload, not a retry in place.** After a deploy the running page names files that
  no longer exist, and only a new page has the new names. The page never reloads by itself.

## Context the run needs

Facts below were read at `63a1a59`. Where the code has moved since, the code wins and the requirement still holds.

- **Backlog.** `web/src/Backlog.svelte` draws `groupByInitiative(view.tasks)`; a group is
  `[data-testid=backlog-group][data-initiative]` with a header (`select-group`, `backlog-group-link`,
  `backlog-group-count`) and the list `backlog-tiles`. An initiative with no drawn task has no group.
- **Selection.** `selection.setVisible(…)` prunes the ticks of every key it is not given, and `ticked`, `movable` and
  `planBlockMove` read `groups`. `Selection.fail` stores a reason only for a visible key. So the tiles of a collapsed
  group stay in `groups` and in what `setVisible` gets.
- **Quick-add.** `quickAdd` files into `quickInitiative`. The tile comes from the live stream, or from the create
  response when the stream is down (`store.created`).
- **Initiatives.** `readOpenInitiatives` reads the open ones on mount and on every live refresh, and keeps the old list
  when the read fails. An initiative can be closed only when its tasks are closed. A slug never changes.
- **Drag.** `DragController` in `web/src/lib/backlogDrag.ts` reads the group's boxes from the page; Escape cancels.
- **Saved view state.** `web/src/lib/viewState.ts` has the key prefix and the storage access that tolerates a storage
  that throws. Signing out removes every `vh.*` key (`clearOwnKeys` in `web/src/lib/storageMigration.ts`).
- **Lazy views.** `web/src/App.svelte` loads `timeline`, `now`, `backlog` and `tasks` through `LOADERS`. `loadLazy` has
  no failure path and marks the view as requested for good, so a failed import leaves the main area empty.
  `web/src/bundle.test.ts` caps the size of the entry chunk and keeps the Timeline and the code of the bulk actions out
  of it. An unknown name under `/assets` is a 404; `index.html` is served with `no-cache`.
- **End-to-end specs that touch this**: `backlog`, `backlog-order`, `backlog-bulk`, `backlog-quickadd`,
  `backlog-quickadd-offline`, `shell`, `a11y`, `touch` (44 × 44 px targets).
- **Documents.** The identity template is in `SPEC.md` §9, and `ci/repocheck/skill_test.go` checks its variables and
  commands. `INSTALL-AGENT.md` step 8 has an example handle that already includes the host.

## Issues in scope

The tracker tasks board-85 (R1, R2), board-98 (R3), and board-97 and the repository part of board-100 (R4). Read them
for background where the tracker is reachable; this PRD wins where they differ. The operator closes them; the run
changes no tracker task but its own.

## Requirements

Each requirement is a behaviour plus the tests that prove it. Every task that changes behaviour edits the `SPEC.md`
sections describing it (§11: the Backlog view, its bulk actions, saved view state, browser storage, the lazy views) in
the same commit.

**R1. A Backlog group collapses to its header, and this is remembered.**

- **The toggle.** Each group header starts with a chevron button (`backlog-group-toggle`), at least 44 × 44 px, named
  `Tasks in <slug>`, with `aria-expanded`. Click, Enter and Space toggle it, and it keeps the focus.
- **Collapsed**, the group shows its header only: the toggle, the group's checkbox, its link and its count. No tile is
  in the page or in the tab order. The count is the number of tasks in the group in either state, and follows live
  changes.
- **All at once.** The toolbar (`backlog-toggles`) has the buttons **Collapse all** (`backlog-collapse-all`) and
  **Expand all** (`backlog-expand-all`) while at least one group is drawn. They act on the groups drawn.
- **Remembered.** Every change is saved at once under the key above. The view opens with the saved groups collapsed from
  the first time they are drawn: after a reload, in a new tab, by Back and Forward, and through the navigation, with or
  without a query in the fragment. A change in one tab keeps what another tab saved for other groups; an open tab does
  not follow another one live.
- **Dropped.** A saved slug is removed only when both hold, in whichever order they come about: the accepted read of the
  open initiatives does not have it, and no group of it is drawn. A successful read is accepted unless one started later
  has already been accepted; a failed read changes nothing, also when it started later. A read counts for a slug only if
  it started after this tab loaded that slug from storage or collapsed its group. A slug that another tab saved since
  then is not removed. A filter that hides a group removes nothing.
- **Bad storage.** A value that is malformed or of another version, and a storage that throws on reading, mean that all
  groups are expanded. When saving fails, the toggles still work until the view is left.
- Tests: Vitest for the saved state (a round trip, a malformed value, another version, a storage that throws on read and
  on write, a change that keeps another tab's slugs, dropping a closed slug, keeping a slug whose group is only hidden,
  a failed read, a group that goes only after the read, two successful reads answered in reverse order, an older read
  that succeeds after a newer one failed, and a group collapsed after the last successful read, whose next read fails
  and which a filter then hides). A new `e2e/backlog-collapse.spec.ts`, phone and desktop: collapse one of two groups,
  by click and by keyboard; it is still collapsed with the right count, and the other expanded, after a reload, in a new
  tab of the same browser context, after leaving through the navigation and returning, and after Back; Collapse all and
  Expand all; Clear filters leaves it collapsed; a task created through the API in a collapsed group raises its count
  and leaves it collapsed; closing the initiative removes its slug from the saved value, also when the task read is held
  until the initiative read has ended: the slug stays saved and the group collapsed while it is held. `touch.spec.ts`
  covers the toggle and both buttons, and `a11y.spec.ts` the view with a collapsed group in both themes.

**R2. The Backlog's other functions work with a collapsed group.**

- **Quick-add.** When a task is filed into a collapsed initiative, its group expands, with the live stream up and with
  it down. The focus stays in the title box. A refused or empty title expands nothing.
- **Bulk selection.** Collapsing keeps the ticks. The bar counts the ticked tiles of collapsed groups, and To top, To
  bottom and Close act on them. The group's checkbox works while it is collapsed. When a bulk action has ended
  and the list is up to date again, a collapsed group with a failed or skipped tile still in the filtered result expands
  and shows the reason. A tile that has left the result is treated as today and expands nothing.
- **Drag.** Collapsing the group of a tile that is being dragged cancels the drag, as Escape does: no move is sent,
  live refreshes go on, and another drag can start.
- These expansions are saved like a click on the toggle.
- Tests: in `e2e/backlog-collapse.spec.ts`, quick-add into a collapsed group with the stream up and with it aborted; two
  ticked tiles that stay ticked and counted through a collapse, and are then moved to the top by the bar while
  collapsed; the group checkbox ticking the tiles of a collapsed group; a bulk move with one request refused and the
  task read after it held, where the group stays collapsed until that read lands and then expands and shows the reason;
  the same with the refused tile gone from the result while another tile of its group remains, where the group stays
  collapsed; a drag cancelled by a collapse from the keyboard, after which no move was sent, a task created through the
  API arrives, and a new drag moves a tile.

**R3. A view whose code cannot be loaded says so.** This covers the four lazy views: Timeline, Now, Backlog and Tasks.

- When the import fails, the main area shows an alert (`view-load-error`): "This view could not be loaded. The app may
  have been updated. Reload the page to try again.", and a **Reload** button (`view-reload`) that reloads the page at
  the same address. The navigation stays usable and other views work.
- A failure belongs to its view: it is not shown on another one, also when it arrives after the user has moved on.
- Tests: a new `e2e/view-load-error.spec.ts`. For each of the four views, its script is aborted, the alert appears, the
  script is let through, and Reload loads a new document (seen by the test, for example by a mark on `window` that is
  gone) and shows the view at the same address. For one view, the same with a 404, as after a deploy. For the Backlog,
  the same with filters in the fragment: the full address and the filters are still there after Reload. For one view,
  another view opens from the navigation while the alert is up and shows no alert. For one view, its script is held, the
  user moves to another view, and the script is then aborted: that view shows no alert and works, and the first one
  shows its alert on return, also if it tries the import again and that fails. For one view, the alert passes axe in
  both themes, on phone and desktop. `bundle.test.ts` stays green with its cap unchanged.

**R4. The documents.** No code, server or skill change.

- `SPEC.md` §9: the identity template says that a handle is `<kind>:<host>:<rest>` and that the host is always included.
  Every handle in the template follows it. Its entries for an autonomous run and for a session manager become generic
  (`<tool>:<host>:<run id>`, `<tool>:<host>:<session name>`, with a generic way back): they name no product and none of
  a product's own variables. The four `VH_*` variables, their `BOARD_*` aliases and the note on them stay.
- `INSTALL-AGENT.md` step 8 says in one sentence that the handle includes the host.
- `SPEC.md`, migration `00020`: the two JSON spellings of one label are shown as `"x"` and `"\u0078"`.
- The example handles elsewhere in `SPEC.md` and in tests stay as they are.
- Tests: the existing document checks in `ci/repocheck/skill_test.go` stay green. No test is added for this wording.

## Out of scope

- Moving a task between initiatives by drag, and collapsing anything outside the Backlog.
- Syncing the collapsed groups between browsers or between open tabs.
- A loading indicator for a view, an automatic reload, and noticing a new version before a view fails.
- Wrappers and scripts outside this repository that build handles, and any rule in the CLI or the server that checks the
  form of a handle.

## Materiality rubric

Reject only on substance:

- a requirement's behaviour is absent or wrong in the live code;
- a test the requirement names is missing, red, or asserts the opposite of the requirement;
- the spec contradicts the live code;
- a document change that R4 names is absent or says something else;
- a secret is exposed.

Everything else verifies, with the gap recorded as a residual note: wording, form, provenance, process, and **any number
or claim in prose outside the spec** (commit messages, notes, issue comments, run artifacts). Apart from what R4 names,
prose outside the spec is never a blocking ground.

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
- **Screenshots.** A task that changes how a view looks takes screenshots at phone and desktop in both themes into
  `/run/ralphd/artifacts/screenshots/` (never committed) and looks at them before it is done. A few go to the operator
  with the telegram-notify skill after R2, R3 and the sweep. A missed send is never a blocking ground.
- **Plan shape**, in this order, each task carrying its own spec edits: R4; R3; R1 (the saved state and its unit tests;
  then the header, the toolbar and the end-to-end tests); R2; a read of the `SPEC.md` sections this phase touched
  against the live code, which the sweep depends on; then the sweep. Every task names its finite cases.
- **The sweep.** One task, `sweep: true`, last, committing nothing, at the final `origin/main` head:
  1. `go build ./...`, `go vet ./...`, `gofmt -l` on the tracked `.go` files, and in `web/` `npm run test` and `npm run
     build`, under `ci/run.sh`.
  2. The push build of the head, or the build dispatched for the same sha when no push build appeared, ends `SUCCESS`.
  3. Then `POST …/buildWithParameters?EXTENDED=true` ends `SUCCESS`. On main this includes the mutation gate.

  A failed build is cured at its root and re-swept. Nothing is committed after the sweep; `origin/main`'s head when the
  run ends is the swept sha. If main moved, the sweep is stale and re-runs.
- **Escape hatch.** A requirement proved contradictory or impossible is petitioned with the evidence, not dropped.
- **Engine habits.** No COMPLETE while a task is pending. Read the findings before replanning. After a cure pass, check
  `tasks.json` for a task that depends on itself.

## Non-negotiables

- **No weakened test and no gate loosened or skipped.** A test that pins behaviour this phase changes (the Backlog
  group's header and toolbar) is rewritten in the same commit and keeps every behaviour that still holds.
- **No raised timeout, budget, threshold, size cap, worker count or retry count.**
- **No pixel-diff snapshots**, no new fixed sleep in a test, and nothing in the UI polls on a timer.
- **No API change, no CLI change and no migration.** The file of migration `00020` does not change.
- **No new runtime dependency**, in Go or in `web/`.
- **No external network request** from the UI or from tests.
- **No secret** in a commit, log, artifact or fixture.
- **No homelab specifics in the repository**: no new host name, tailnet name or registry address.

## Budget

- 120 iterations, 3 approaches, a 24 h wall clock and a 120-minute iteration cap.
- Peer plan review and the peer verdict gate are on. Vigilant and router task selection are on; reflect is off.
- Docker access and host networking are on.
