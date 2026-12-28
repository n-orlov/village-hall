# Phase 9: structured asks, an Answer dialog that reads well, and readable Markdown

## What the operator gets

1. **Asks with real options.** An option has a label, an optional Markdown description and a recommended mark. An ask
   can allow several picks. The answer comes back as picks plus an optional note (R1, R2).
2. **An Answer dialog that reads and scrolls well** on desktop and phone: the question stays at the top, the buttons
   stay at the bottom, options are full-width cards, and the recommended one is marked, listed first and pre-selected
   (R5).
3. **The asks list shows each ask's options**, with what was picked (R6).
4. **Markdown that covers what agents write**: tables, nested lists, task items, strikethrough, bare links, hard line
   breaks (R3).
5. **Readable descriptions**: a comfortable line length and hierarchy, and long ones collapse in previews and dialogs
   (R4).
6. **Agents that ask better questions**, because the bundled skill and `vh help agent` tell them how (R7).
7. **The pending minor security fixes** in the build toolchain (R8).

This is the whole of Phase 9. `SPEC.md` is the product spec; where this PRD and `SPEC.md` disagree, **this PRD wins**
and the task that changes the behaviour corrects the spec in the same commit.

### Decisions already made by the operator (do not re-litigate)

- An option is `{label, description?, recommended}`. `label` is short plain text, unique within the ask; `description`
  is Markdown. The ask has `multi`, default false.
- An answer is `picks` and `note`. Either may be empty, not both. A single-choice ask takes at most one pick. The text
  form is `Picked: A, B. <note>`, or just the note, and the existing `answer` string holds it.
- Existing clients keep working: one that raises an ask with plain string options, and one that posts a plain `answer`.
- `vh block` takes the same option flags as `vh ask`.
- In the Answer dialog the recommended options are listed first and pre-selected, and can be unticked.
- The in-house Markdown renderer stays. No Markdown library is added.
- Full pages show a task's or an initiative's description in full; previews and dialogs collapse a long one.

### Decisions made in this PRD

- **Reading stays compatible too.** Installed `vh` binaries are older than the server and decode `options` as a list of
  strings, in the check-in as well as in `vh ask`. So in every **response** `options` stays the list of labels, and a
  new field **`choices`** holds the list of `{label, description, recommended}`, in the same order. In a **request**, an
  item of `options` is either a string (a label) or an object `{label, description?, recommended?}`. A request has no
  `choices` field, and no existing request gains a required field.
- **400 or 422.** A malformed request is 400 with a `next`, as for every other field. A well-formed answer that the
  stored ask does not allow (a pick that is not one of its options, or more than one pick on a single-choice ask) is
  422.
- **A plain `answer` is a note.** It is stored as `note` with no picks, even when its text equals a label.
- **Order.** `options`, `choices` and `picks` are in the order the asker gave the options. Listing recommended ones
  first is a matter of the Answer dialog only.
- **`picks` is authoritative.** A label may hold a comma or a full stop; the text form is for reading, not for parsing.
- **`vh answer` does not change.** It posts a plain answer.
- **The Answer dialog gets the existing discard guard** (`Dialog`'s `guard`), which it does not have today.

## Context the run needs

Facts below were read at `b1c2cf3`. Where the code has moved since, the code wins and the requirement still holds.

- **Ask, server side.** `internal/domain/ask.go` (limits: question 200, answer 20000, 10 options of 80;
  `ValidateOptions` allows duplicates today), `internal/asks/{raise,resolve,asks}.go`, `internal/server/askops.go`,
  `internal/server/askraised.go` (builds `AskRaised` by hand), `api/openapi.yaml` schemas `Ask`, `AskRaise`, `AskRaised`
  and `AskAnswer`. `asks.options` is a TEXT column holding a JSON list. Generated: `internal/server/openapi.gen.go`,
  `web/src/lib/api/schema.d.ts`.
- **Migrations** are in `internal/store/migrations/{common,sqlite,postgres}/`; the newest is `00019`. Upgrade scenarios
  to copy: `features/task_backlog_rank_upgrade.feature`.
- **422** is used today only for a reused `Idempotency-Key` (`internal/server/idempotency.go`), and the OpenAPI response
  says only that. A replay returns the stored body as it was.
- **Late answers.** A read as of a deadline rebuilds an ask as open (`internal/asks/asof.go`,
  `internal/server/askwait.go`).
- **CLI.** `internal/cli/asks.go`, `block.go`, `askpoll.go`, `args.go`. `parseArgs` collects values per flag and loses
  the order across flags, which `--desc` needs. `askView` is also read by `now.go` and `catchup.go`.
- **Protocol text.** `internal/cli/protocol.txt`, header `vh protocol v7`, held by tests to 55 lines of 100 characters
  and to commands and flags that exist. `SPEC.md` §8.6 describes it and §10 embeds `skill/SKILL.md` verbatim.
  `ci/repocheck/skill_test.go` holds `SKILL.md` to 25 lines and checks its commands. `internal/cli/start_test.go` also
  pins the protocol version, and `internal/store/store_test.go` and `features/migrate.feature` the newest migration.
- **UI.** `web/src/AnswerForm.svelte` (used by Now, the task page and the initiative page), `web/src/AskList.svelte`
  (the task page, the initiative page and the read-only previews), `web/src/Dialog.svelte` (a bottom sheet below 768 px,
  else centred; today the whole panel scrolls), `web/src/lib/asks.ts` (validating an answer), the three writers of an
  answer (`attentionActions.ts`, `tasks.ts` and `threads.ts` in `web/src/lib/`), `web/src/TaskBody.svelte` (inside
  `TaskPage.svelte` and `TaskPreview.svelte`, the task dialog of the Backlog and the Timeline; Now has none),
  `web/src/NoteList.svelte`, `web/src/InitiativePage.svelte`, `web/src/lib/markdown.ts`, and `.description` in
  `web/src/styles.css`.
- **End-to-end specs that touch this**: `needs-me`, `needs-me-view`, `a11y`, `task_page`, `initiative_page`, `overflow`,
  `dialogs`, `task-dialog-edit`, `notes`, `touch` (44 × 44 px targets and inputs, 16 px input text).
- **The initiative page lists open asks only**; an answered one leaves it.

## Issues in scope

The tracker tasks board-87 (R1, R2), board-88 (R5, R6), board-89 (R7), board-90 (R3) and board-91 (R4), and the pending
security fixes (R8). Read them for background where the tracker is reachable; this PRD wins where they differ. The
operator closes them; the run changes no tracker task but its own.

## Requirements

Each requirement is a behaviour plus the tests that prove it. Every task that changes behaviour edits the `SPEC.md`
sections describing it (§4.5 asks, §6.6 the API, §8 CLI, §10 skill, §11 UI with its general dialog and table rules) in
the same commit.

### Phase A: asks

**R1. Structured options and answers in the model and the API.**

- **Raise.** An option's label is trimmed, 1 to 80 characters, on one line. Its description is at most 2000 characters,
  default empty. `recommended` defaults to false. There are at most 10 options. These are 400: two options with the same
  label after trimming, more than one recommended option on an ask that is not `multi`, `multi` true with no options, a
  `null` item in `options`, and a request that has the key `choices` (it is a response field).
- **Read.** The `Ask` and `AskRaised` documents, nested ones included, have `options` (labels), `choices` and `multi`.
  An answered ask also has `picks` (a list, possibly empty), `note` (a string, possibly empty) and `answer` (the text
  form). An ask that is not answered has none of those three, nor has one rebuilt as open for a deadline. The smaller
  ask summaries (`AttentionAsk`, `ActorAsk`) and replays of a stored idempotent response do not change.
- **Answer.** The request holds either `answer`, or `picks` and/or `note`. Both texts are trimmed first, as `answer` is
  today, then measured and stored, so a whitespace-only note is an empty one. It is a 400 to send the key `answer`
  together with either of the others, whatever their values (`null` too), or neither a pick nor a note. The note and the
  plain `answer` are at most 20000 characters each; the text form may be longer. A label repeated in `picks` counts
  once, and a pick matches a label exactly. An ask that is already answered or withdrawn is refused with 409 as today,
  before its picks are judged. A 422 has a `next` and changes no ask, actor or event; the usual record for an
  `Idempotency-Key` is still kept, and a replay returns the same 422; the OpenAPI document describes both meanings of
  422.
- **Text form.** Picks and note: `Picked: A, B. <note>`. Picks only: `Picked: A, B.`. Note only: the note.
- **Migration `00020`**, for SQLite and Postgres. Each string option becomes a choice with that label, an empty
  description and no recommendation. Labels are copied exactly as stored, also a padded or multi-line one, since the new
  rules apply to new asks only; of labels that are exactly equal within an ask, the first stays. `multi` is false. An
  already answered ask gets no picks and its answer as its note; its `answer` does not change. Its Down puts the
  remaining labels back as a string list and drops the rest.
- Tests: unit tests for the validation and the text form; scenarios in `asks_api.feature` on both databases for raising
  with string options, with object options and with a mix, each 400 and 422 named above, picks returned in option order
  when posted in another order, a plain `answer`, an unknown pick on an answered ask (409), a keyed 422 and its replay,
  a note of 20000 characters with picks, and a padded and a whitespace-only note with picks; a test that an answer after
  the deadline of a wait leaks no `picks` or `note`; Up and Down on both databases with an open ask holding string
  options, one with a duplicate and a padded label, and an answered ask; and a Go test that decodes the new response
  into a struct whose `options` is `[]string`.

**R2. The CLI raises and shows them.**

- `vh ask` and `vh block` both take:
  - `--option "Label"`, repeatable;
  - `--desc TEXT`, the description of the `--option` before it. `--desc -` reads stdin and `--desc @FILE` reads a file.
    It is a usage error before any `--option`, and twice for one option;
  - `--recommend "Label"`, repeatable, at any position on the line. It is a usage error when it names no option of the
    command, and when two different labels are given without `--multi`;
  - `--multi`, a usage error with no `--option`.
- `vh block` also takes `--details file|-`, as `vh ask` does. Stdin can feed one of `--details -` and the `--desc -`
  flags; two readers of stdin are a usage error.
- A usage error is exit 2 with the usage line and sends no request.
- `vh ask show` prints one line per option and its description indented under it:

  ```
  option: [x] Postgres [recommended]
    Already runs here; one more database to back up.
  option: [ ] SQLite
  ```

  The `[x]`/`[ ]` box is there only for an answered ask. An ask with `multi` prints the line `multi: yes` above them.
- `vh ask show`, the check-in, `vh catchup` and `--poll` print the answer's text form, on the lines that print the
  answer today. `--json` prints the response as it came, so it has `picks`, `note` and `choices`.
- Against a server older than this phase, `vh ask show` still prints the options, from `options`.
- An answered ask now carries its text twice, so the CLI's limit on a response (8 MiB, `internal/cli/client.go`) becomes
  64 MiB, which holds a full catch-up batch of 1000 answers of 20000 ASCII characters, with a test on such a batch. An installed
  older binary keeps its own limit; that extreme is accepted.
- Tests: unit tests for the flag parsing (pairing of `--desc`, each usage error above, `--desc -` and `--desc @FILE`) on
  both commands; scenarios in `cli_asks.feature` and `cli_block.feature` for raising with descriptions, a recommendation
  and `--multi`, showing it before and after an answer with picks and a note, and polling to such an answer.

### Phase B: Markdown

**R3. The renderer covers what agents write.** In `web/src/lib/markdown.ts`, so it holds for every field drawn with it:

- **Tables** as in GitHub's Markdown: a header row, a delimiter row with left, centre and right alignment, body rows,
  `\|` for a literal pipe, inline markup in cells. The outer pipes are optional. Lines with no valid delimiter row under
  the first one stay a paragraph. A short row is padded and a long one cut to the header's width. A table of more than
  5000 cells after padding stays a paragraph. A table scrolls sideways in its own container, which can be focused by
  keyboard and has an accessible name.
- **Nested lists**, bullets and numbers mixed, to five levels: an item indented by two or more spaces beyond its
  parent's marker (a tab counts as four) is its child. Deeper items are drawn at the fifth level. An indented line with
  no marker continues its item. A numbered list keeps its start number.
- **Task items** `- [ ]` and `- [x]` (`X` too) as read-only checkboxes that are announced with their state. `[ ]`
  anywhere but at the start of a list item is plain text.
- **Strikethrough** `~~x~~`.
- **Bare `http://` and `https://` URLs** become links, with the scheme check and attributes of an explicit link. A
  trailing `.`, `,`, `;`, `:`, `!`, `?`, quote or unbalanced `)` stays outside the link. A URL inside code or inside an
  explicit link is not linked again.
- **Hard line breaks**: two trailing spaces or a trailing backslash end the line and are not shown, in paragraphs, list
  items and quotes. A single newline in a paragraph keeps breaking the line, as today.
- An unclosed `~~`, a `[ ]` out of place and a table whose delimiter row does not have the header's number of cells are
  shown as the text they are. Existing constructs, an unterminated code fence included, keep their behaviour.
- **Safety is unchanged**: the source is escaped first and only the renderer's own markup is written.
- Tests in `markdown.test.ts`: one per construct above; malformed input (a table with no delimiter row, a delimiter row
  with one cell too few, 50 levels of nesting, an unclosed `~~`); script tags, event-handler attributes and
  `javascript:` URLs in a table cell, a task item, a nested item, strikethrough and next to a bare URL; and three inputs
  of 20000 characters, one of `|`, one of `~`, one of `[`, and a table of 2000 columns with 2000 short rows, that each
  render within the test's default timeout.

**R4. Descriptions are readable, and long ones collapse.**

- `.description`: text at most 70ch wide, line height between 1.5 and 1.6, clear space between blocks, headings that
  differ from body text by size as well as weight, a rule beside quotes and a tint behind inline code. A code block
  scrolls sideways in its own box; long words and URLs wrap; the page never scrolls sideways. Text meets WCAG AA
  contrast in both themes. Links keep the touch target they have today.
- **Collapse.** A description taller than 12 lines of its body text shows its first 12 lines, a fade and a **Show more**
  button; expanded, the button reads **Show less**. The button has `aria-expanded`. One that fits has no button and no
  fade. The height is measured as drawn and measured again when the width or the text changes, without a timer. Keyboard
  focus moving to a link in the hidden part expands it. An expanded description stays expanded when live data refreshes
  it.
- **Where.** It collapses in the task dialog that the Backlog and the Timeline open, and so do the details of each ask
  in an asks list, wherever that list is drawn. It does not collapse for the task's own description on the task page,
  the initiative's on the initiative page, notes, and the details in the Answer dialog.
- Tests: a new `e2e/description.spec.ts`, phone and desktop, for a long and a short description in a Backlog preview
  (collapsed, expanded, collapsed again; no button), long ask details in an asks list, the same task's page in full, and
  a wide table and a wide code block that scroll while the page does not; and, once each, the button appearing when the
  width shrinks, focus on a hidden link, and an expanded one surviving a live refresh. Axe passes on an expanded and a
  collapsed one in both themes.

### Phase C: the ask screens

**R5. The Answer dialog.** One component for Now, the task page and the initiative page.

- **Layout.** The question is fixed at the top. The refusal message, **Send answer** and **Cancel** are fixed at the
  bottom. Only the part between (details, options, note, the initiative link) scrolls, and the page behind does not. A
  question of 200 characters on a phone leaves the middle part usable.
- **From 640 px** (Tailwind's `sm`, not a new literal media query) the dialog's text is about 70ch wide and the dialog
  is as tall as its content needs, up to the viewport less a small margin. **Below 640 px** it fills the screen,
  respecting the safe areas. Other dialogs keep their layout.
- **On-screen keyboard.** The footer stays visible above it and the focused note is scrolled into view. The dialog sizes
  itself to the visual viewport, following its resize and scroll events.
- **Options** are full-width cards, a radio for a single choice and a checkbox for `multi`, each with its label and its
  description as Markdown. The whole card is clickable, except a link in a description, which only opens the link. A
  selected card has a filled control, an accent border, a tinted background and a check mark. A `multi` ask shows `N
  selected`.
- **Recommended** options have a **Recommended** pill and an accent border, are listed first (otherwise the order is the
  asker's) and are selected when the dialog opens. A selected radio can be cleared by clicking it again or with Space.
- **Keyboard.** Arrow keys move between the cards of either kind; they select in a single choice and only move the focus
  in a multi one. Space toggles. The focus ring is visible. Once the ask has loaded, the dialog is scrolled to its top
  and the focus is on the first selected card, else the first card, else the note, without scrolling to it, also when
  that is the note below long details. Later, a focus move by keyboard scrolls the focused card into view, and the
  on-screen keyboard opening scrolls the focused note into view.
- **The note** is labelled `Note (optional)` while something is picked and `Answer` otherwise, when it is required. Its
  text stays when the picks change.
- **Sending** posts `picks` and `note`. Until the reply comes, the options, the note and every way to dismiss the dialog
  are disabled. A refusal is shown and keeps the picks and the text. A live refresh of the ask changes neither. The
  discard guard asks on Cancel, Escape and the backdrop when the user changed the picks or the note; the pre-selection
  alone is not a change.
- Targets and inputs keep the sizes `touch.spec.ts` checks, and the cards are held to them too.
- Tests: Vitest for the option order, the pre-selection, the toggling, the box computed from a visual viewport (its
  height and offset changing) and the structured body each of the three writers sends; a new
  `e2e/answer-dialog.spec.ts`, phone and desktop, for long details scrolled with question and footer in view, a single
  choice, a multi choice, a recommended option pre-selected and then cleared, picks with a note sent and shown by the
  API, keyboard-only answering, a refusal, a plain ask with no options, an ask that loads late with long details, with
  options and without, a click on a link in a description, a refusal and a success on a held POST (nothing can be edited
  or dismissed meanwhile), a draft that survives a live refresh (on the task page: a poll ask whose waiting state
  changes, as in `live.spec.ts`, seen to change in the page before the draft is checked), the guard (changed and
  unchanged), the layout at 639 and 640 px, and simulated visual-viewport resize and scroll events after which the
  footer and the focused note are in view. Dismissing by the backdrop is tested on desktop only. Axe passes in both
  themes.

**R6. The asks lists show the options.** `AskList.svelte` draws each option read-only: label, description as Markdown,
the Recommended pill, and for an answered ask a check mark with a text equivalent on the picked ones, in the asker's
order. An answered ask shows its note under them; one with no picks shows its answer as today. No option in a list is a
control. Tests: an open ask with options, one answered with picks and a note, and one answered with a plain answer, in
`task_page.spec.ts`; an open ask with options that leaves the list once answered with a pick, in
`initiative_page.spec.ts`.

### Phase D: guidance and security

**R7. The skill and the protocol tell agents how to ask.** `skill/SKILL.md` and `internal/cli/protocol.txt` both say:

- for a decision, give 2 to 4 `--option`s, each with a one-line `--desc` naming its trade-off, and no "Other" option,
  because the person can always write a note;
- `--recommend` the preferred one, with the reason in its description; one only, unless `--multi`;
- `--multi` when the options do not exclude each other;
- the question is one sentence, and long context goes in `--details` as Markdown;
- read the picks and the note: a note can qualify or override the picks.

`SKILL.md` has one worked example with options, descriptions, a recommendation and `--multi`; the protocol has a one- or
two-line one. The protocol becomes v8. Its line budget becomes 65 lines of 100 characters, and `SKILL.md`'s 45 lines.
Tests: `helpagent_test.go` and `help_agent.feature` assert v8 and the five points, and the example in `SKILL.md` parses
as a valid `vh ask` or `vh block` in a unit test.

**R8. The pending security fixes in the toolchain.** Product dependencies have no known vulnerability; these are build
and test tools.

- `web/package.json` and its lock file move to `vite` 8.3.7 or later in 8.x and to versions of `eslint`,
  `typescript-eslint` and the two `@stryker-mutator` packages that bring `cross-spawn` 7.1.1 or later. A trial that
  installs cleanly: `vite@8.3.7 eslint@10.17.0 typescript-eslint@8.79.0 @stryker-mutator/core@10.3.0
  @stryker-mutator/vitest-runner@10.3.0`, then `npm audit fix`.
- An npm `overrides` entry moves `qs` under `typed-rest-client` to 6.16.1 or later. If Stryker does not work with it,
  the override is left out.
- The tools stage of `ci/Dockerfile` uses the same Go image and digest as its final stage (1.26.12).
- Acceptance is by the lock file: no `vite` below 8.3.7 and no `cross-spawn` below 7.1.1 in it (GHSA-p4f5-76q4-ffq7,
  GHSA-ghv9-86vm-4v8m, GHSA-m6qr-m48x-3xhh, GHSA-w3gc-668g-rf8f), `npm audit --omit=dev` in `web/` clean of advisories
  published by 28 Dec 2026, and the sweep's builds green. The open `minimatch` advisory, which has no fixed version, is
  accepted, and so is the `qs` one if its override is left out. Later advisories are out of scope.

## Out of scope

- `vh answer` with picks, answering from a notification, and options in the notification payload.
- Editing an ask after it was raised.
- Syntax highlighting, images, footnotes and raw HTML in Markdown.
- HTTP security headers, a new audit gate in CI, and CI speed.
- `golang.org/x/crypto`: its open advisory is in the `openpgp` packages, which this repository does not import.

## Materiality rubric

Reject only on substance:

- a requirement's behaviour is absent or wrong in the live code;
- a test the requirement names is missing, red, or asserts the opposite of the requirement;
- the spec contradicts the live code;
- a secret is exposed.

Everything else verifies, with the gap recorded as a residual note: wording, form, provenance, process, and **any number
or claim in prose outside the spec** (commit messages, notes, issue comments, run artifacts). Prose outside the spec is
never a blocking ground.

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
  - one Vitest file: `ci/run.sh sh -c 'cd web && npx vitest run src/lib/<file>.test.ts'`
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
  with the telegram-notify skill after R4, R5 and the sweep. A missed send is never a blocking ground.
- **Plan shape**, in this order, each task carrying its own spec edits: R8; R1 (model, validation and migration; then
  the API); R2 (`vh ask`; `vh block`; the output); R3 (block constructs; inline constructs); R4 (styles; collapse); R5
  (the dialog layout and keyboard handling; the option cards and sending); R6; R7; a read of the `SPEC.md` sections this
  phase touched against the live code, which the sweep depends on; then the sweep. Every task names its finite cases.
- **The sweep.** One task, `sweep: true`, last, committing nothing, at the final `origin/main` head:
  1. `go build ./...`, `go vet ./...`, `gofmt -l` on the tracked `.go` files, and in `web/` `npm run test` and `npm run
     build`, under `ci/run.sh`.
  2. The push build of the head ends `SUCCESS`.
  3. Then `POST …/buildWithParameters?EXTENDED=true&MUTATION_FULL=true` ends `SUCCESS`.

  A failed build is cured at its root and re-swept. Nothing is committed after the sweep; `origin/main`'s head when the
  run ends is the swept sha. If main moved, the sweep is stale and re-runs.
- **Escape hatch.** A requirement proved contradictory or impossible is petitioned with the evidence, not dropped.
- **Engine habits.** No COMPLETE while a task is pending. Read the findings before replanning. After a cure pass, check
  `tasks.json` for a task that depends on itself.

## Non-negotiables

- **No weakened test and no gate loosened or skipped.** A test that pins behaviour this phase changes (the duplicate and
  string options, the ask and block usage lines, the `option:` lines, the protocol version (also in
  `features/meta.feature` and `cli_start.feature`) and line budget, the skill's line budget, the newest migration (also
  in `features/store.feature` and `internal/cli/cli_test.go`), the Answer dialog's markup, the 75ch width) is rewritten
  in the same commit and keeps every behaviour that still holds.
- **No raised timeout, budget, threshold, worker count or retry count**, except the two line budgets of R7 and the CLI's
  response limit of R2.
- **No pixel-diff snapshots**, no new fixed sleep in a test, and nothing in the UI polls on a timer.
- **No other API change** than R1's, and no other migration than `00020`.
- **No new runtime dependency**, in Go or in `web/`.
- **No external network request** from the UI or from tests.
- **No secret** in a commit, log, artifact or fixture.
- **No homelab specifics in the repository**: no new host name, tailnet name or registry address.

## Budget

- 250 iterations, 4 approaches, a 48 h wall clock and a 120-minute iteration cap.
- Peer plan review and the peer verdict gate are on. Vigilant and router task selection are on; reflect is off.
- Docker access and host networking are on.
