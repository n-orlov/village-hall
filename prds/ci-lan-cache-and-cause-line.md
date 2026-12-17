# Village Hall CI: dependencies through the LAN cache, and a cause line that names every cause

Repository: `n-orlov/village-hall` (Village Hall), workspace `~/Projects/board`, branch `main`. The symbols below were
checked against `252c695`; the run starts at the commit that adds this PRD. Treat any drift since then as expected, not
as a finding: if a reference has drifted, find the current site and carry on. The workspace is clean at launch: an
untracked file or directory that appears later belongs to a hat's own probe and is removed by that hat, never committed
and never a finding.

## What the operator gets

1. **CI fetches Go modules, npm packages and the Trivy databases from the homelab LAN dependency cache** whenever the
   Jenkins site sets its addresses, and from upstream when it does not or when the cache is down. No address is
   written in the repository.
2. **Per-worker cache volumes keep only what the cache cannot serve**: the Go build cache, bounded in size by the
   nightly. Module downloads, the npm cache and the Trivy database copies are no longer kept on the volumes.
3. **The build cause line is exact**: a flaky Godog scenario whose title has non-printable Unicode is reported `flaky`,
   and a build that failed for two reasons names both.
4. **A before-and-after build-time comparison** in the run's artifacts (`/run/ralphd/artifacts/cache-timing.md`). It
   is run evidence, not a requirement, and it is never committed.

## Context the run needs

- Read `SPEC.md` §15 (CI), `docs/ci.md`, `Jenkinsfile`, `ci/run.sh`, `ci/jenkins-image.sh`, `ci/Dockerfile`,
  `ci/quality.sh`, `ci/cause.sh`, `ci/cause/` (its tests and `testdata/`), `ci/flakygate.sh`, `ci/summary.sh` and
  `ci/repocheck/` before planning.
- Today (at `252c695`, commit `d08c8de`):
  - The Jenkins site sets `GOPROXY` and `npm_config_registry` (also `npm_config_fetch_timeout`,
    `npm_config_fetch_retries`). `ci/jenkins-image.sh` passes them to the ci image build and `ci/run.sh` forwards
    them by name into the sibling; an unset variable adds nothing. `GOPROXY` carries its own upstream fallback
    (`<cache>|https://proxy.golang.org|direct`); npm has none.
  - The Jenkins site also sets `DEPS_HEALTH_URL` (the cache's health endpoint, 200 when it serves),
    `DEPS_TRIVY_DB_REPOSITORY` and `DEPS_TRIVY_JAVA_DB_REPOSITORY` (the Trivy databases through the image mirror,
    each a `<registry>/<repo>:<tag>` reference). They are deliberately not `TRIVY_*`: trivy reads those natively and
    would lose its upstream fallback. Nothing in this repository forwards or uses them yet.
  - `ci/run.sh` mounts the `board-go-cache-jenkins` volume at `/go-cache` (Go build and module caches, the Trivy
    cache at `/go-cache/trivy`, govulncheck's cache) and the `board-npm-cache-jenkins` volume for npm.
  - The nightly Quality unit deletes `/go-cache/trivy/db`, `/go-cache/trivy/java-db` and
    `/go-cache/xdg-cache/govulncheck` before it runs.
  - Base images from docker.io already come through the cache: every Jenkins worker's dockerd has it as a
    `registry-mirrors` entry. That needs nothing in this repository.
  - `ci/cause.sh` prints at most one line, `cause: <test|timing|flaky|infra>`, and pairs Godog scenario titles with
    Go subtest names byte for byte.
- Jenkins controller configuration is outside this run. If a build's console shows one of the variables above unset,
  the run petitions; it does not work around it.

## Issues in scope

Three Village Hall items: board-53 (the LAN dependency cache), board-36 (Unicode subtest names in the cause line) and
board-37 (two causes at once). **This PRD is the whole statement and wins wherever an item's text differs**; the run
does not need to read them. The operator updates the items after the run.

**Not in scope:** pip and uv (this repository uses neither); images from registries other than docker.io (only
`ci/release-publish.sh` pulls one, quay.io's skopeo, and only on a release); Playwright browser downloads; BuildKit's
cache; the release pipeline (`Jenkinsfile.release`) beyond what it shares with `ci/run.sh`; Jenkins node labels and
controller configuration; the homelab-pi repository; the product's API, CLI and web UI.

## Requirements

### R1 The cache's health decides whether a build uses it

- `ci/deps-env.sh` (new), sourced by `ci/run.sh` and by `ci/jenkins-image.sh` before they forward variables, probes
  `DEPS_HEALTH_URL` once (`curl` with a connect timeout of 3 s and a total timeout of 5 s) when it is set:
  - **200**: the cache variables stay as they are;
  - **anything else, or no answer**: it unsets `npm_config_registry` and `COREPACK_NPM_REGISTRY`, sets `GOPROXY` to
    the part of its value after the first `|` (so `https://proxy.golang.org|direct`), unsets
    `DEPS_TRIVY_DB_REPOSITORY` and `DEPS_TRIVY_JAVA_DB_REPOSITORY`, and prints one line
    `deps: cache unhealthy (<code or "no answer">), upstream`;
  - **`DEPS_HEALTH_URL` unset**: it probes nothing and changes nothing.
  - It prints `deps: cache healthy` on the healthy path. It never prints a credential or a URL.
- The result is decided once per `ci/run.sh` call, not cached across calls.
- **Tests** (`ci/depscheck/`, Go, using a local `httptest` server and running the script through `sh`): 200 keeps
  every variable; 503 applies the fallback; a server that accepts the connection and never answers applies the
  fallback within 6 s; a refused connection applies the fallback; unset `DEPS_HEALTH_URL` probes nothing (the
  test server sees no request); a `GOPROXY` with no `|` is unset, not left pointing at the cache. ci/repocheck pins
  that `ci/run.sh` and `ci/jenkins-image.sh` source `ci/deps-env.sh` before forwarding.

### R2 Trivy reads its databases through the cache, with upstream behind it

- `ci/run.sh` forwards `DEPS_TRIVY_DB_REPOSITORY` and `DEPS_TRIVY_JAVA_DB_REPOSITORY` by name, the same way as
  `GOPROXY`.
- `ci/quality.sh` (and every other trivy call in `ci/` that downloads a database, `ci/release-build.sh` included)
  passes `--db-repository "$DEPS_TRIVY_DB_REPOSITORY,<trivy's default list>"` and the matching
  `--java-db-repository` when the variable is set, so trivy tries the cache first and its own defaults after it;
  with the variable unset it passes neither flag and trivy behaves as today. The default lists are written once,
  in one place in `ci/`, next to the pinned trivy version they belong to.
- **Tests:** a ci tooling test runs the flag-building function for set and unset variables and checks the exact
  arguments; ci/repocheck pins that `ci/run.sh` forwards both variables and that no trivy call in `ci/` that
  downloads a database bypasses the function.

### R3 Cache volumes keep only the Go build cache

- Inside the sibling, the Go module cache (`GOMODCACHE`), the npm cache and the Trivy cache directory move off the
  volumes to a directory inside the container, removed with it. `/go-cache` keeps the Go build cache (`GOCACHE`) and
  govulncheck's cache. `ci/run.sh` no longer mounts the npm volume.
- **The volume is bounded.** The nightly Quality unit, where it already removes the Trivy databases today, runs
  `go clean -cache` when the build cache on `/go-cache` is over `BOARD_CI_GOCACHE_MAX_MB` (default `8192`) and
  prints the size before and after. No other build trims the volume (concurrent builds share it).
- The nightly's removal of `/go-cache/trivy/*` goes, since nothing is kept there.
- **Tests:** ci/repocheck pins that `ci/run.sh` sets `GOMODCACHE` and the npm cache outside `/go-cache`, mounts no
  npm volume, and that only the nightly branch trims the cache; a ci tooling test of the trim decision (under the
  cap: no clean; over: clean; unset cap: the default).

### R4 The cause line matches Go's rewrite of subtest names

- `ci/cause.sh` (or the Go helper it calls in `ci/cause/`) rewrites a Godog scenario title exactly as Go's `testing`
  package rewrites a subtest name before comparing, as Go 1.26's `rewrite` in `testing/match.go` does: each space rune
  (that file's `isSpace`, tabs included) becomes `_`, and each rune that `strconv.IsPrint` rejects becomes its
  `strconv.QuoteRune` escape without the quotes.
- SPEC §15 and `docs/ci.md` describe the comparison as it now is (they overstate parity today).
- **Tests:** `ci/cause/` fixtures with titles carrying U+200B, U+00AD and a tab, each paired with the name Go actually
  produces (generated once by a real `go test -run` of a subtest with that name, committed as testdata), report
  `cause: flaky`; the existing ASCII fixtures are unchanged.

### R5 The cause line names every cause

- `ci/cause.sh` prints one line naming every cause that applies, in the fixed order `test`, `timing`, `flaky`,
  `infra`, joined by `, ` (for example `cause: test, flaky`). One cause prints as today. `ci/summary.sh` and every
  reader of the line (the build description, ci tests) take the new form.
- `flaky` and `test` apply together when a listed flaky or leg divergence explains some failures and a unit also
  failed on a command error that no list explains (for example a report-converter failure).
- SPEC §15 and `docs/ci.md` state the order and the joined form.
- **Tests:** in `ci/cause/`, one fixture per pair that can occur: flaky with an independent command error
  (`test, flaky`); a timing failure with a flaky list (`timing, flaky`); a command error with an infra ending
  (`test, infra`); and each single cause, unchanged. A test that `ci/summary.sh` carries a joined line into the
  description.

### R6 The spec matches the code

- SPEC §15 and `docs/ci.md` describe R1 to R5 in the present tense, in the same commits as the code: the health
  probe and its fallback, which variables come from the Jenkins site, what the volumes keep and the nightly trim,
  and the cause line's form.

## Definition of done

- R1 to R6 are in the code, with their named tests green.
- The sweep (below) passes at the final head, and nothing is committed after it.

## Materiality rubric

Reject only on substance:

- a requirement's behaviour is absent or wrong in the live code;
- a test a requirement names is missing, red, or asserts the opposite of the requirement;
- the spec (SPEC.md, docs/ci.md) contradicts the live code;
- a secret is exposed.

Everything else verifies, with the gap recorded as a residual note: wording, form, provenance, process, and any number
or claim in prose outside the spec (commit messages, notes, issue comments, run artifacts). Prose outside the spec is
never a blocking ground. The build-time comparison is run evidence: its numbers, its form and whether builds got
faster are never blocking. A sweep build that went red only under untrusted load is reported advisory by design, not a
finding.

- **Who it binds.** This rubric binds every hat that can block: verify, review, plan review and the verdict gate.
  An operator ruling (`/run/ralphd/rulings/`) or applied steer that narrows or clarifies materiality binds them the
  same way from the moment it is recorded, the verdict gate included; a gate that sees one applies it and says so.
  A finding that is non-blocking under the rubric or a ruling is a residual note, never a reason to reject.
- **Working clauses:**
  - file the rule, not the example;
  - read the direction of the evidence;
  - a review after a cure pass confirms the cure, and doesn't re-audit;
  - judge a hat or router by its contract;
  - a stale sweep is never process.

## Standing rules

- **Run and repo.**
  - Commit per task and push to `origin main`. Commit title: `<area>: <imperative summary> (task NNN, R#)`, using the
    git identity in /config/creds/gitconfig.
  - Never rebase, amend, squash or force-push main. If a push is refused because main moved, `git pull --no-rebase`,
    re-run the task's own tests, and push.
- **No AI attribution.**
  - No `Co-Authored-By`, `Claude-Session` or "Generated with" trailer, and no model or tool name, anywhere.
  - Before every push, `git log --format=%B origin/main..HEAD | grep -iE 'co-authored-by|claude-session|generated
    with'` must print nothing.
- **Test recipes, verbatim.** Run them from a shell with no `BOARD_*` or `VH_*` variable set.
  - one Go package: `ci/run.sh go test -count=1 ./internal/<pkg>/`
  - ci tooling tests: `ci/run.sh go test -count=1 ./ci/...`
  - one spec file: `ci/run.sh npx playwright test e2e/<file>.spec.ts`
  - lint: `ci/run.sh ci/lint.sh`, before every push
- **Only the sweep runs a whole tier.** No task runs `ci/suite.sh`, `ci/quality.sh`, `ci/perf.sh` or the whole
  Playwright suite locally. Whole-tier evidence comes from Jenkins builds of pushed commits.
- **No local mutation.** Never run `ci/mutation.sh`, gremlins or Stryker on this host.
- **One CI container at a time.** Before any `ci/run.sh`, check `docker ps --filter label=ralphd.run=<run> --filter
  ancestor=board-ci:local`.
  - Label siblings `--label ralphd.run=<run> --label ralphd.role=sibling --user 1000:1000`.
  - Remove only the run's own leftovers, by exact name. Local timings are never evidence.
  - Never remove, prune or recreate a Docker volume on this host or a Jenkins worker; R3 changes what CI mounts, not
    what exists.
- **Credentials.**
  - `set -a; . /config/creds/jenkins.env; set +a`, then `curl -g -u "$JENKINS_USER:$JENKINS_TOKEN"`. `…` means
    `$JENKINS_URL/job/board/job/ci`.
  - Never print a token, credential file or auth header.
- **CI dispatch.** The node is always shared: never wait for it to be idle.
  - After every push, find the build of the sha with `GET
    …/job/main/api/json?tree=builds[number,result,building,actions[lastBuiltRevision[SHA1]]]{0,10}`. If none appears in
    10 min, `POST …/job/main/build`.
  - Poll `…/job/main/<n>/api/json`. Read `…/job/main/<n>/consoleText` and
    `…/artifact/ci-results/distributed/timing.md`.
  - A non-SUCCESS build of your sha is the next task, fixed at its root. A flaky test counts as red.
  - Never stop a Jenkins build by hand.
  - Span a wait longer than about 100 min with `deferred` (`until` = the estimated end).
- **The build-time comparison.** Before the first change, read `timing.md` of the five newest SUCCESS builds of
  `main` and write their unit times to `/run/ralphd/artifacts/cache-timing.md`; after the sweep's builds, add theirs
  beside them. The file is never committed and never a task's acceptance criterion.
- **Escape hatch.** A requirement proven contradictory or impossible (for example a Jenkins variable the run needs is
  not set) is petitioned with the evidence. It is never met by a weakened test, a lowered floor or a narrowed scope.
- **Engine defects to avoid.**
  - Every task names its finite cases.
  - No COMPLETE while tasks are pending.
  - A re-sweep is a new `sweep: true` task.
- **Plan shape.** In this order, each item a task of at most one requirement, each carrying its own spec edits:
  1. R1;
  2. R2;
  3. R3;
  4. R4;
  5. R5;
  6. a spec-against-code read of SPEC §15 and `docs/ci.md` (R6), which the sweep depends on;
  - then the sweep.

### The sweep

One task, `sweep: true`, last, committing nothing. It runs at the final origin/main head, dispatching each build as soon
as an executor is free:

1. The push build of the head is build 1. Its console shows `deps: cache healthy` from every unit that runs
   `ci/run.sh`.
2. `POST …/job/main/buildWithParameters?EXTENDED=true&MUTATION_FULL=true` is build 2. Check that its description starts
   `int21h-ws: core + stability + mutation(full)`.

Both must end SUCCESS with empty flaky and leg-divergence lists. If a build fails, cure the root cause and re-sweep at the
new head. If the nightly holds main, wait for it; it doesn't count.

## Non-negotiables

- **No weakened test, and no gate loosened:** no skip, exemption or baseline; coverage, CRAP, mutation, Trivy,
  govulncheck, SBOM and OpenAPI floors unchanged. A test pinning behaviour this run changes (the single-cause line,
  the npm volume mount, the nightly's Trivy removal) is rewritten in the same commit, keeping every other behaviour
  it asserts.
- **No raised bound:** no raised per-test timeout, expect timeout, unit bound, worker count or load ceiling.
- **No retries:** none in Playwright, Go or Godog, and no rerun of a unit that failed on its command. Flakygate stays
  hard.
- **Out of bounds:** the homelab-pi repo, Jenkins controller configuration and the shared library. No tag, release or
  registry push.
- **No secret, and no homelab specifics,** in the repository beyond what is already there: no cache host name, URL or
  tailnet name; every address comes from the environment.

## Budget

- 500 iterations, 5 approaches, 72 h wall clock, 120 min iteration cap.
- Peer plan review and the verdict gate are on.
- Docker and host networking are on (Jenkins and the cache are tailnet-only).
