# CI

This is the only CI document, for Village Hall (`vh`). CI-internal names keep their `board` spelling
(`BOARD_CI_*`, `BOARD_GODOG_*`, `BOARD_DB_LEG`, `BOARD_MUTATION_*`, `BOARD_IMAGE_*`, `board-ci:local`,
`board:ci`, the Jenkins job paths, labels and credential IDs): SPEC §13.1 lists what is kept. It grows with the pipeline; this section covers
the toolchain image and how every command runs in it.

## Toolchain image

`ci/Dockerfile` builds the toolchain image, `board-ci:local` outside Jenkins:

- Go on the 1.26.x line, Node 24, and the Playwright 1.64.1 Chromium
  (only: no firefox, no webkit) under `/ms-playwright`;
- gotestsum, golangci-lint, govulncheck, gremlins, shellcheck and trivy.

Every `FROM` and every `COPY --from` image is pinned by `@sha256:` digest, and
the tool versions are pinned in the file. The stage that builds the Go tools
names the same Go image, tag and digest, as the final stage.
`ci/repocheck/dockerfiledigest_test.go` fails on an unpinned image and on two Go
stages that differ. Build it once by hand:

    docker build -t board-ci:local -f ci/Dockerfile ci

### On a Jenkins node: pulled, else built

`ci/jenkins-image.sh` provides `board-ci:<tag>` on the node a unit holds, and
`ci/run.sh` runs that name ("Image names on a node"). With no registry set it
builds it there, as above. With one set it pulls
`<registry>/board-ci:<tag>` for the node's own architecture, `amd64` or `arm64`,
and tags it `board-ci:<tag>`.
`<tag>` is printed by `ci/image-tag.sh`: a hash of `ci/Dockerfile`, the files its
`COPY` and `ADD` lines take from `ci/`, and `ci/.dockerignore` if there is one.
Another file under `ci/` does not change it. A `COPY` source the script cannot
read back (a wildcard, a variable, a URL, a JSON array, a heredoc) is an error:
name each file.

A registry that does not answer, a missing tag, a tag that does not serve this
architecture, a refused login or any other failure there falls back to the local
build (a login is cut after 60 seconds, a pull after 10 minutes), so a build never
depends on the registry.

The registry is three settings, environment variables the Jenkins site sets for
the job (like the dependency cache below); no address or user is in this
repository:

| setting | what it holds |
|---|---|
| `BOARD_CI_REGISTRY` | the registry's address, with an optional path; unset: every node builds locally |
| `BOARD_CI_REGISTRY_USER` | the user that logs in |
| `BOARD_CI_REGISTRY_CREDENTIALS_ID` | the ID of the Jenkins secret text credential holding that user's password |

With no user or no credential ID the pull is anonymous. The `Jenkinsfile` binds the
credential as `REGISTRY_PASSWORD` around `ci/jenkins-image.sh` alone, and the script
passes it to `docker login` on stdin. The login and the pull run in a temporary
docker config that the script removes, so these settings are the only source of a
login: one the node holds itself (its docker config, a keychain helper,
`DOCKER_AUTH_CONFIG`) is never used, for an anonymous pull either.
A credential ID that names no credential fails the unit. `ci/repocheck/ciimage_test.go`
runs both scripts, the image one against a stub `docker`.

### Image names on a node

A pool node's Docker daemon is shared by the builds that run on it, so in a
Jenkins build (`JOB_NAME` and `BUILD_NUMBER` set) no image is named by a tag that
another build can move. `ci/image-name.sh toolchain|product` prints the names:

| name a node holds | what it is | owned by | removed by |
|---|---|---|---|
| `board-ci:<tag>` | the toolchain image, `<tag>` the hash of its inputs | the builds whose checkout has those inputs, which may share it | no build |
| `<registry>/board-ci:<tag>` | the same image as pulled, when a registry is set | as above | no build |
| `board:ci-<job>-<8 hex>-<build number>` | the product image, amd64 in Image build and of the node's architecture in Deployed check; `<job>` and the hex tell the job's name | that build alone | its Image build and Deployed check lanes, each when it ends |

Outside Jenkins the two names are `board-ci:local` and `board:ci`, and both stay.

- A change of the image's inputs gives a new `<tag>`. The older
  `board-ci:<tag>` stays on the node, since a build of another branch may run it.
- A lane removes the product tag of its own build and no other. A node lost in the
  middle of a lane keeps that tag; no later build uses it.
- Image build's tars carry what the build keeps: Deployed check loads the tag
  from the tar of its node's architecture, and Release dry run and Quality read the tars without
  loading them.

`ci/repocheck/imagenames_test.go` runs two builds on one node against a stub
`docker`.

### Two builds on a node

A pool node runs units of two builds at once, of one branch's job and another's.

| two builds share | how neither harms the other |
|---|---|
| the node's Docker daemon, its CPUs and memory | a shard's container is limited so that two of its class fit ("Running one shard") |
| the toolchain image, when their image inputs are the same, and the images pulled to run tests (Postgres, Groovy) | no unit moves or removes them; other inputs give another `<tag>` ("Image names on a node") |
| Docker's build cache | it is read and written by content |
| the Go build cache, one named volume (`board-go-cache-jenkins`) | the go command allows concurrent users; a shard that finds it locked or damaged goes on with a cache of its own ("Running one shard") |

They share nothing else:

- **Checkout and results.** Each try has its own workspace; its results stay in
  that checkout's `ci-results`, a shard's under names with the shard id.
- **Containers.** The sibling and Testcontainers containers of a try carry
  `ralphd.run=<attempt id>`, the id of its job, build, unit and try
  (`ci/attempt-id.sh`), and `ci/cleanup-containers.sh <attempt id>` removes by
  that exact id, never by role, image or name pattern.
- **Names, networks and ports.** No shard names a container or a network, and
  Testcontainers publishes on ports Docker picks. The image lanes name their
  containers and builders with their process id and publish on a free port.
- **Product image tags** carry the build's id ("Image names on a node").
- **Go modules and npm packages** are downloaded inside each container and go
  with it.

The **Two builds** lane shows this on a real node in every build:
`ci/two-builds-check.sh` runs two shards of `ci/shards.json` at the same time
(`features-sqlite-03` and `features-postgres-01`), each from a checkout of its own
under `.two-builds/` with a build id of its own. Beside its shard each of the two
builds holds one container that cannot end by itself. When the first shard ends,
the check runs `ci/cleanup-containers.sh` for that build while the other's
containers run. It passes when both shards are green, the cleanup left no
container of its own build and the other build still has the one that cannot end by
itself (a container of its shard may end while the cleanup runs).
It removes what it started, however it ends, and leaves the shards' logs in
`ci-results/two-builds/`; their tests are not part of the build's merged results.
It runs on a node of the `docker` class, after Web UI, bound at 30 minutes, and on
a workstation as `ci/two-builds-check.sh [<shard id> <shard id>]`, over the
committed `HEAD`. `ci/repocheck/twobuilds_test.go` runs it against a stub `docker`,
where a cleanup that selects by role alone fails it.

### Publishing the image

`ci/image-publish.sh`, run from the repository root, publishes the image for the
node's own architecture. It takes the three settings above, and the password in
`REGISTRY_PASSWORD`; the user must be allowed to push. Run it on an amd64 node and
on an arm64 node: each builds natively (the same `docker build` as the local one,
never emulated), pushes `<registry>/board-ci:<tag>-<arch>` and puts that image in
`<registry>/board-ci:<tag>`, a list of the architectures published so far (`docker
manifest`). Once both have run it that one tag, which is what `ci/jenkins-image.sh`
pulls, serves both.

- The list decides. An architecture `<tag>` serves is not built or pushed again,
  whether or not its `<tag>-<arch>` name is still in the registry: with both
  served, a run on either builds nothing and pushes nothing.
- With one architecture served, only a run on the other builds, and the list
  keeps the first one's image.
- An image that is pushed but not in the list is added to it without a build. The
  script reads the list back, so two nodes publishing at once still leave both in
  it.
- With no registry it does nothing. A refused login, a failed build or a failed
  push exits non-zero. No build depends on it: a node that finds no image builds
  its own.
- `docker manifest` reaches the registry from the docker CLI, over HTTPS with a
  certificate the node trusts, whatever the daemon's insecure registries are.

The pipeline runs it before the map, on one node of each architecture ("The map"),
with the registry's password bound as for a pull; a failed publish costs no build.
`ci/repocheck/imagepublish_test.go` runs the script against a stub `docker`.

## The shard plan

`ci/shards.json` lists the shards the test suite is cut into; `ci/shard.sh` runs
one (below). The pipeline starts one unit to each ("The map"). Each shard has:

- `id`: its kind and a number, such as `go-01`;
- `kind`: `go`, `features-sqlite`, `features-postgres` or `e2e`;
- `class`: `light` (starts no Docker sibling and no browser) or `docker` (needs
  Postgres or a browser);
- `members`: Go packages (`./ci/cause`, every test but `TestFeatures`), or feature
  or spec files;
- `seconds`: the members' recorded time;
- `workers`: of an `e2e` shard, its Playwright worker count: 1, but 2 for the
  shard of `worker-isolation.spec.ts`;
- `tests` or `rest`: of a part of a split spec file or Go package (below): the
  tests the part runs, or `true` for the part that runs the rest of them.

The plan also has a list, `pinned`, of the members that run on amd64 only,
because their subject is a real-time limit that a phone cannot keep steady.
Each entry names a `member`, its `limit` as a duration (`40s`, `115ms`) and a
`reason` that quotes that limit. The list holds at most 10 entries. The pipeline's
map places a shard with a pinned member on an amd64 node of its class; only its
second opinion may run elsewhere ("The second opinion").
`internal/server` is pinned: its test time budget (`ci/pkgtime`, "Quality gates") was set on the amd64 node, and a
phone takes more than twice as long (`ci/repocheck`
`TestBudgetedPackagesArePinnedToAMD64` holds every budgeted package to that).

`ci/repocheck` fails when the plan and the checkout differ: when a package of
`go list ./...` or an `e2e/*.spec.ts` is in no shard of its kind or in two, when
a `features/*.feature` is not in exactly one shard of each database leg, when a
shard lists what the checkout does not hold, and when an entry of `pinned`
breaks a rule above. So a change that adds, renames or removes a package,
feature file or spec file regenerates the plan.

The plan is generated; `pinned` is the only part edited by hand, and a
regeneration carries it over. Regenerate it from the JUnit files of a
build of `village-hall/ci`, given its number (the branch is `main` unless named):

    JENKINS_URL=<the Jenkins site> ci/shard-plan.sh <build number> [branch]

With `JENKINS_USER` and `JENKINS_TOKEN` set the download logs in; the token goes
to `curl` on stdin. The script keeps the four files it reads (`junit-go.xml`,
the two `junit-features-*gotestsum.xml` and `junit-playwright.xml`) under
`ci-results/shardplan/`, and runs `go run ./ci/shardplan` on them in `ci/run.sh`
(which on a workstation needs `board-ci:local`, "Running one shard").
Take a green build: a test a build did not run has no time there.

The planner plans what the checkout holds: every package `go list ./...` names,
every `features/*.feature` once for each database leg, and every
`e2e/*.spec.ts`. A member the build has no time for gets 60 seconds and is in a
shard all the same. Shards are cut to 240 recorded seconds, longest member first;
a member above that is split when it is a spec file or a Go package (below), and is
else a shard alone. `./ci/repocheck` shares no shard with another package whatever
it records (`aloneMembers` in `ci/shardplan`): its tests start containers and
whole shard runs, and a phone takes many times the recorded seconds for it.
A Go package that leaves no coverage counters, having no test or none that runs
code of the module (`./ci/suitecheck`), is never split and never in a shard
without one that leaves some, because `ci/shard.sh` fails a shard that counted
nothing: such a shard gets the quickest package another shard can spare.
A feature file's time on a leg is the sum
over its scenarios of the mean time of the scenario's name there. Packages of the
two classes are not mixed, and neither are specs of different Playwright projects
(`e2e/playwright.config.ts`), so the `lists` specs' store holds nothing another
project's spec added.

A member is of the `docker` class when it needs Docker or runs a browser:

- a Go package, when its test binary depends on testcontainers, or one of its
  test files has the line `//shardplan:browser`, in any build a shard may run
  (below);
- a feature file, on the Postgres leg always, and on the SQLite leg when it or
  one of its scenarios is tagged `@browser`;
- a spec file, always.

Whoever adds a test that starts a browser adds that line or tag and regenerates
the plan. A light shard has no browser (`ci/shard.sh` points
`PLAYWRIGHT_BROWSERS_PATH` at no directory), so work that is not declared fails
in its shard, and `ci/repocheck` fails when a declared member is in a light one.

A shard runs on a node of either architecture, and the nightly adds `-race`, so
the planner and `ci/repocheck` ask `go list` for all four of these builds (Linux,
`amd64` and `arm64`, with and without `-race`). A browser declared in
`login_arm64_test.go` or under `//go:build race` puts its package in the `docker`
class on every node, and the plan is the same from whichever machine it is made
on. A package with no Go file at all for one of the builds is refused, because
`go test` would fail on it there: give it a file with no constraint, such as a
`doc.go`.

### Split spec files

A spec file whose recorded time is above 240 seconds is cut into parts, each an
`e2e` shard with that file as its one member, by test title (the describes and
the test's name, joined by ` › `). The tests are packed like members, their times
scaled so that they add up to the file's time, hooks included. A test
the build gives no time above zero weighs the mean of the file's timed tests (a
skipped one weighs nothing), so a file is split by its titles even when none of
them is timed: each then weighs the same. A file with one title stays whole. The part
with the least time takes the rest: it has `rest` and lists no test, and runs
every test of the file that no other part lists. Titles are compared whole, so a
test `Checkout` and the tests of a describe `Checkout` may be in different parts,
and a test added or renamed after the plan was cut runs in the rest part alone,
once, until the plan is regenerated. A part whose every test is gone fails, and
asks for a new plan.

Whole means to the character, the ends of lines included. Playwright's JUnit
file cannot hold every title: it drops control characters. So the plan writes
such a character, and a noncharacter or half a surrogate pair, as `\uXXXX` (and
the backslash of a title that spells `\uXXXX` itself as `\u005c`), and
`e2e/part-reporter.ts`, which is in every run of the config, leaves every test's
title in that form in the JUnit file, as the test's property
`shard-plan-title-id`. A test's own annotations are properties too, and one of
them may have that name, so the reporter appends its own after them and the
planner reads the last one, over the name: no annotation changes which title a
test is. A report made with a `--reporter` flag has no property of the
reporter's: do not plan from one.

`worker-isolation.spec.ts` is never split: its two tests meet in one run.
`ci/repocheck` holds each split file to one rest part and to no title in two
parts.

`ci/shard.sh <id>` runs a part as it runs any shard (below). It lets the planner
write the part's titles:

    go run ./ci/shardplan -select <shard id> -list <file>

The file is JSON: `tests`, the part's titles, and `rest`, which is `true` for the
rest part, whose `tests` are the other parts' titles, to leave out. For a shard
that is not a part, `-select` writes nothing. `ci/shard.sh` names the file to
Playwright in `E2E_PART`, and `e2e/part-reporter.ts`, one of the config's
reporters, leaves the other tests out before the run starts (so a `--reporter`
flag, which replaces the config's list, would run the whole file). Playwright's
own `--test-list` is not used: it matches the start of a title path, so the line
of a test `Checkout` also takes every test of a describe `Checkout`.
`TestSplitSpecRunsEachTestInOnePart` in `ci/repocheck` cuts a spec into parts and
runs them with Playwright.

### Split Go packages

A Go package whose recorded time is above 240 seconds is cut the same way, by
top-level test function: each part is a `go` shard with that package as its one
member, and lists its tests by name or takes the rest. A subtest runs with its
top-level test. The tests' times are scaled to the package's own, which is less
than their sum when they run side by side, and a test `go test` reports with no
time was too quick to be timed and weighs next to nothing. A package with an entry
in `pinned` is never split: its limit is one of the whole package.

`ci/shard.sh <id>` reads the names from the plan: a part that lists tests runs
them with `-run`, and the rest part runs the package with the names of its other
parts in `-skip`, so a test added after the plan was cut runs once, in the rest
part. `ci/repocheck` holds each split package to the rules of a split file.

## Running one shard: `ci/shard.sh`

    ci/shard.sh <id>              # e.g. ci/shard.sh go-01 or e2e-02
    ci/shard.sh vitest            # the Vitest lane
    ci/shard.sh --dry-run <id>    # print the commands a run makes, run nothing
    ci/shard.sh --results <id>    # print the names the run may write
    ci/shard.sh --only <file> <id>  # run only the tests the file selects

One command runs one shard of the plan under `ci/run.sh`, on an amd64 or arm64
node and on a workstation alike (which needs `board-ci:local`, built with
`docker build -t board-ci:local -f ci/Dockerfile ci`). It runs every kind of the
plan; the pipeline runs every shard and the Vitest lane with it. A `go` shard runs every test of its
packages, or of its part of one, but `TestFeatures`; a features shard runs `TestFeatures` over its files
on its leg. An `e2e` shard runs `npm ci` in `e2e/` and then Playwright over its
spec files, or its part of one, with `--no-deps`, so the `worker-isolation`
project the others depend on runs only in its own shard. It uses the plan's
worker count (1 on a phone as anywhere, 2 for `worker-isolation.spec.ts`), and
the one retry of `e2e/playwright.config.ts` applies. The web UI the binary
embeds is the stashed build when its marker is there, else it is built first.
`BOARD_CI_GO_EXTRA_FLAGS` (`-race`) reaches `go test`; no other `BOARD_*` or
`VH_*` variable of the caller reaches a test.

`ci/shard.sh vitest` is the Vitest lane, a single command that is not a shard of
the plan: `npm ci` in `web/`, then `npm run test`. It needs no web build.

It exits 0 when the shard is green, 1 when it is not (a failed test, or a run
that wrote no JUnit file or no coverage data) and 2 on a usage error, an unknown
id included. The results go to `$BOARD_CI_OUT` (`ci-results` when unset), a
directory inside the checkout. Each name carries the shard id, so the results of
all shards can be put in one directory:

- `junit-<id>.xml`: of a `go` shard, gotestsum's; of a features shard, Godog's,
  one test case per scenario, with `junit-<id>-serial.xml` for the scenarios
  that run one at a time; of an `e2e` shard, Playwright's, and for a run that
  was cut before it ended, `junit-<id>-partial.xml` in its place;
- `junit-<id>-gotestsum.xml`: a features shard's run as `go test` saw it;
- `covdata-<id>/`: coverage counters, for `go tool covdata`, in `atomic` mode
  under `-race` and `set` mode otherwise. An `e2e` shard's are those of the
  board binary its specs ran against: `e2e/serve.sh` builds it with `-cover`
  when `GOCOVERDIR` is set, and on stopping waits for the server to exit, which
  is when the counters are written. A features shard gives every process of the
  board binary a directory of its own in it while it runs and gathers the files
  at its end: two processes that write to one directory within one clock tick
  fail each other's coverage files;
- `allure-results-<id>/`: Allure results (a `go` shard's are converted from its
  JUnit file);
- `playwright-<id>/`: an `e2e` shard's traces, screenshots and part titles (`part.json`);
  `e2e-install-<id>.log`: its `npm ci`;
- `<id>.log`: what the console showed;
- `status-<id>.txt`: `green` or `failed`, written when the run ends;
- `gate-<id>.txt`: written for a failure that is no test's (the Allure results
  could not be written, or tests that passed left no coverage data); such a
  shard gets no second opinion. The run of a second opinion (`--only`) is not
  red for writing no coverage data: the tests it selects may be of a package that
  imports no code of the module (`ci/suitecheck`), and `ci/shard-merge.sh` wants
  counters of one of the shard's two runs;
- `web-build-<id>.log`: the web build, when the shard ran it.

The Vitest lane writes `junit-vitest.xml`, `web-coverage/`, `vitest.log` and
`status-vitest.txt`.

The container is limited so that two shards of its class fit on the smallest
node the class may use:

| class | memory | smallest node |
|---|---|---|
| `light` (and the Vitest lane) | 2500m | 6 GB |
| `docker` | 3g | 8 GB, which also holds each shard's Postgres container, outside the limit |

A `light` shard and the Vitest lane find no browser: `PLAYWRIGHT_BROWSERS_PATH`
names no directory in their container.

Its CPUs are half the node's, at most 4. `go test`'s alarm is 25 minutes (40 for
a `-race` `go` shard), longer than the bound of a test shard.

### A locked or damaged Go build cache

The shards of a node share the Go build cache on `/go-cache`, so before the tests
a shard of any kind of the plan tries it (the Vitest lane, which runs no Go, does
not):

- the cache and the directories in it take new entries, and a file can be written
  there;
- `go build` of a small program, made afresh in the container, succeeds within
  `BOARD_CI_GOCACHE_TRY_LIMIT` seconds (default 120). It reads the entries of the
  standard packages the program imports (`database/sql`, `encoding/json`,
  `net/http/httptest`, `os/exec`, `testing`) and waits for a lock another process
  holds on the cache;
- `ci/gocache-check.sh` reads the whole cache, within the same limit again, and
  finds no damaged output. The go command names an output by the SHA-256 of its
  content but compares only its size when it uses one, so a node that lost power
  can leave an output of the right size with other bytes in it, for a package of
  the repository as well as for a standard one. The check compares the content. An
  output whose size is not the recorded one, or that no entry records, is not
  damage: another build is writing it, or was cut while it did, and the go command
  builds it again.

When the try fails, the shard goes on with a `GOCACHE` of its own, a directory
inside its container that goes with it, and compiles from nothing there. One line
of its log says why:

    ci/shard.sh: not using the shared Go cache /go-cache/build (<why>): this shard's cache is <dir>, in its container

where `<why>` is `it cannot be written to`, `the try did not end within 120 s`,
`the try failed: <go's first line>`, `it is damaged: <count> damaged outputs, the
first <file>` or `reading it did not end within 120 s`. The check reads about 1 GB
a second on an amd64 node and the nightly holds a node's cache to 8 GB (below), so
the last is for a workstation's cache that nobody trims: trim it, or give a longer
limit. The fallback removes and empties nothing: the shared cache and its volume
stay as they were for whoever looks into it, and each shard of that node goes on
without it until the damaged outputs are gone.
`ci/repocheck/gocachefallback_test.go` runs the container half with the real `go`
against a sound cache, one that cannot be written to, one whose lock is held, one
with damaged entries throughout and one where only the repository's own packages'
are damaged.

## Adding a node

The pipeline names, counts and reserves no node, so a node is added on the Jenkins
site alone, with no change in this repository. The next unit that asks for one of
its labels may run on it.

- It is a Linux node, amd64 or arm64, with 6 GB of memory or more. Its agent has
  `git`, a POSIX shell, `curl`, `timeout`, `sha256sum` and a `docker` client, and
  its user can use the node's own Docker daemon: the CI container bind-mounts the
  agent's workspace.
- Its agent carries the pool's labels, `village-hall-test` and `docker`, and its
  architecture, `amd64` or `arm64`.
- With 8 GB or more it also carries the label of its memory size (`mem-8g`,
  `mem-12g`, `mem-16g`, `mem-32g` or `mem-64g`). Then it takes `docker` shards and
  Two builds and Image build, and an arm64 node takes Perf.
- An amd64 node also takes the units that ask for amd64 ("The node wrapper"),
  whatever its memory.

A site that sets one of the `BOARD_CI_*_LABEL` settings ("The node wrapper") gives
the node the labels that setting asks for. The node needs no toolchain: its first
unit pulls or builds the image ("Toolchain image").

## The second opinion

A shard's failed tests run once more on another node (R6). `ci/shardmerge`
decides it, names the tests, judges the second run and merges both.

For a `go` shard the unit is the top-level test function: when a test or any of
its subtests fails, that whole top-level test runs again, its passed subtests
included. No judgement is made about why a parent failed: its own assertions run
again with its subtests. Features shards run the failed scenarios and `e2e`
shards the failed spec tests.

    ci/run.sh go run ./ci/shardmerge -dir <results dir> -second <id> -select <file> [-node <name>]
    BOARD_CI_OUT=<another dir> ci/shard.sh --only <file> <id>

The first command reads the shard's results. It writes `<file>`, beside it
`<file>.first.json` (each failed test with its file, seconds, first failure
message and the node), and names the tests when the shard gets a second opinion,
writes no file and says why when the shard is red at once, and exits 2 when it
cannot tell. It is red at once when:

- the shard is green, or did not end;
- it has a `gate-<id>.txt`, or left no JUnit report;
- no failed test is named, or more than 10 failed. For a `go` shard the count is
  read from the JUnit names alone and is approximate by design: a failed case
  whose name is a prefix, up to a `/`, of another failed case of its package is
  not counted, so a parent does not count beside its failed subtests;
- a Go package did not build or failed outside its tests, or a test ended its
  test binary (a panic, an exit, the alarm), so that later tests did not run;
- a features shard's `go test` view shows a failure that Godog's report does not
  name (a data race, a crash, a timeout).

`--only` takes the file by a path relative to the checkout. What it holds, by
kind:

| kind | a line of the file | what runs |
|---|---|---|
| `go` | import path, a tab, `-run` pattern | one `go test` to a package, of each top-level test named, whole |
| `features-*` | `features/x.feature:<line>` | the scenario, or the one example row of an outline, at that line |
| `e2e` | a spec file | the files with `E2E_PART=<file>.part.json`, which names each failed test under its file |

Godog picks a scenario by its line but an outline only whole, so for a row's
line `TestFeatures` hands it the outline with the other rows blanked
(`features/godog_rows_test.go`). Such a second report numbers the rows that are
left, so its names need not be the first run's.

A spec test that waits for another test of its file fails when it runs alone:
the two of `worker-isolation.spec.ts` pass a second opinion only when both
failed.

### In the pipeline

When a shard's command fails, its unit runs the first command above on the same
node, with the file `ci-results/second/<id>/selected`, and stashes what it wrote
as `select-<id>`. A shard that then ends red on a failed test (not on its bound,
an infrastructure failure or an abort) and has a selection gets a unit of its
own, `<id> second opinion`, run through `runUnit` inside the shard's branch of
the map: the 20-minute bound, infrastructure and timeout retries of its own, and
no further second opinion. It never runs on the node the tests failed on: its
label is the shard's with `&& !"<that node>"`, on every try. When no other node
of the label is online the unit waits in the queue for one, which uses no try
and none of its bound; the build's outer limit ends the wait and names the unit
in the description. A shard pinned to amd64 uses another amd64 node, or when none
is online any other node of its class, since the pool may have one amd64 node
alone. It runs `ci/shard.sh --only` with `BOARD_CI_OUT=ci-results/second/<id>`
and then, unless the bound cut the run,

    ci/run.sh go run ./ci/shardmerge -dir ci-results -verdict <id> [-node <name>]

which writes `ci-results/second-opinion-<id>.tsv`, archived by the unit at once,
so that a red or aborted build keeps it. It has a header line and a line to each
test: the test, its file, the first node, the second node, the outcome (`passed`
or `failed again`), the seconds on both and the first failure's message. It lists
each test as `passed on a second node` or `failed again`, and exits 1 unless
every one passed: a selected test the second run skipped or did not run did not
pass. A second run that did not end, or left no report, gives no table.

The shard is green when the second run is green and every test passed, else red,
with the first failures in its own results and the second ones under
`second/<id>/`. Quality starts only when the second unit has ended. The build's
summary lists a test that passed there apart from one that failed again, which is
among the failures (`ci/summary.sh`, "The colour, the summary and the cause line").

## Merging the shards' results: `ci/shard-merge.sh`

    ci/run.sh ci/shard-merge.sh <results dir> [<plan>]

With every shard's results in one directory, this writes there the files the
gates and the build report read, under the names `ci/suite.sh` gives them, and
prints `N/M shards passed`, over the shards of the plan. The Quality unit calls
it once the map has ended.

A shard passed when its `status-<id>.txt` says `green`, its JUnit file is there
and reads as JUnit and, for a `go` or features shard, it left coverage counters.
One that failed passed all the same when its second run is green and every
failed test passed in it.

A test that passed on a second node is one test case of the merged files, the
first run's, without its failure; the second run's cases are not added, so no
test is counted twice. That holds for each such test, also in a shard that stays
red. The `go test` view of a features shard is cleared only when all passed. The
coverage counters and Allure results of a second run are merged with the first
run's.
Any other shard is named on a line of its own with the reason: `no results`, a
run that did not end, a failed one, or a green one that lacks a file. The Vitest
lane is not a shard of the plan: it is named when it left no results, and it is
not counted.

- `junit-go.xml`, `junit-merged/junit-go.xml`: the `go` shards' test suites.
- `junit-merged/junit-features.xml` (SQLite), `junit-merged/junit-features-postgres.xml`:
  each leg's scenarios as Godog wrote them, one to a test case, with the feature
  as its `classname`. A shard Godog wrote nothing for gives its `go test` view.
- `junit-features-gotestsum.xml`, `junit-features-postgres-gotestsum.xml`: each
  leg as `go test` saw it, which `ci/shard-plan.sh` takes times from.
- `junit-playwright.xml`: the `e2e` shards', the partial file of a cut run among
  them.
- `passed-again.txt`: the shards that failed and then passed on a second node,
  one to a line; no file when there are none. The gates' units section leaves
  them out.
- `coverage-missing.txt`: the `go` and features shards that left no counters or
  never ended, one to a line; no file when there are none. The crap and coverage
  gates fail naming them.
- `coverage-merged.out`, `coverage-unit.out`, `coverage-features.out`,
  `coverage-summary.txt`: from the counters of the `go` and features shards.
  The `e2e` shards' counters are left out, as the gates' profile never held
  them; the thresholds of `ci/quality.json` apply as before.
- `allure-results/`: the results of every shard but the Postgres leg's, whose
  scenarios Allure would take for retries of the SQLite leg's. Those of a spec
  shard that was cut are still in its `playwright-<id>/allure-results`, and are
  taken from there.
- `leg-divergence.txt`: `ci/legcompare` over the two legs' merged files, so a
  scenario green on one and red on the other is named whichever shards ran it.
  `ci/flakygate.sh` fails on it.

Test suites are copied as they were written and never folded by name. A file
that no shard gave anything to is not written, so its reader reports the input
as missing. What an earlier merge of the directory wrote is removed first. It
exits 0 when every shard passed and the legs agree, 1 when not, and 2 when the
results could not be merged or compared.

## The same tests as the commit: `ci/shard-check.sh`

    ci/run.sh ci/shard-check.sh <results dir> [<plan>]

A merged report can be green and still have lost a test, or ran one twice. This
command lists the tests of the checkout it lies in, writes the list to
`<results dir>/test-inventory.json` and compares the merged files of
`ci/shard-merge.sh` with it. Run it on the build's own commit, after the merge.
The reference is never the report of another commit. The Quality unit calls it
last.

`ci/test-inventory.sh [-C <checkout>] <out file>` writes the list without running
a test and without reading the shard plan, as names with their counts:

- the top-level Go tests of each package (`Test` and `Fuzz` functions and the
  examples that state their output, in the files `go list` picks for Linux, with
  `-race` when `BOARD_CI_GO_EXTRA_FLAGS` has it), but not `TestFeatures`;
- each database leg's scenarios by feature file, every outline row counted, the
  `@postgres` ones on the Postgres leg alone;
- the Playwright tests of each project, as `playwright test --list` names them;
- the Vitest tests, as `vitest list` collects them.

It runs `npm ci` in `e2e/` and `web/`. The tests of the image lanes (the build
tags `imagedeploy` and `releasebuild`) and of Perf (`perf`) are no shard's and
are not listed.

A test is **missing** when the report has fewer of its name than the commit,
**doubled** when it has more, a Go subtest included (the list holds no subtests,
so one is doubled when two test cases name it), and **unexpected** when the
commit has no such test. A test Playwright retried and a skipped test are one
test case each. A test missing from, or unexpected in, a shard that did not pass
is counted against that shard and not named, since the shard already fails the
build; the plan is read only to tell which shard that is, of a split spec the
part that runs the test. A doubled test is never explained so. Every other
mismatch is named on a line of its own, and the last line counts them:

    the same tests as the commit: 0 missing, 0 doubled, 0 unexpected

When shards that did not pass lack tests, that line says how many, so it never
reads as a whole report: `the same tests as the commit but for 556 in shards that
did not pass: 0 missing, 0 doubled, 0 unexpected`.

It exits 0 when no mismatch is left, 1 when one is, and 2 when the comparison
could not be made (the tests could not be listed, a kind of test has none, or a
merged file cannot be read).

## Retrying a unit elsewhere: `ci/attempt-class.sh` and `ci/node-label.sh`

Two scripts hold the retry rules of the distributed pipeline: what ended a try of
a unit that did not pass, and which nodes its next try may use. `runUnit`, the
`Jenkinsfile`'s node wrapper (below), runs both.

`ci/attempt-class.sh <try> <stage> <status> [<log file>...]` prints
`retry: <cause>` or `stop: <cause>`. `<stage>` is `docker`, `checkout`, `image`,
`unstash`, `race` or `run`. `<status>` is the step's exit status, or `lost`, `silent`,
`bound` or `abort`. The first rule that fits names the cause:

| What ended the try | Cause | Another try |
| --- | --- | --- |
| `abort` | `abort` | no |
| `lost` | `agent lost` | yes |
| `silent`, or status `-1` or `-2` (Jenkins lost the command, or never started it) | `agent silent` | yes |
| `bound`, or status `124` of a `run` | `shard bound reached` | yes |
| a log says the disk is full (`no space left on device`, `ENOSPC`, `disk quota exceeded`) | `disk full` | yes |
| stage `docker`, a log line the Docker client starts with "cannot connect to the daemon", or status `125` of a `race` or a `run` | `Docker unavailable` | yes |
| stage `checkout` | `checkout failed` | yes |
| stage `image` | `image pull failed` | yes |
| stage `unstash` | `unstash failed` | yes |
| stage `race`: `ci/race-probe.sh` found that the race detector cannot run on the node | `race detector unavailable` | yes |
| a `run` whose log holds the line `FATAL: ThreadSanitizer: unsupported VMA range`, indented or not: under `-race`, a node whose kernel the race detector cannot run on (some arm64 phones). Indented, a test printed it from a run it started (`ci/suitecheck`). A Stability run keeps its log in a file, so `ci/stability.sh` repeats the line in the excerpt it prints | `race detector unavailable` | yes |
| any other `run` | `test failure` | no |

A unit has 3 tries in all. After the third, the cause reads `timed out on 3 nodes`
for the bound and `infrastructure: <cause> on 3 nodes` for the others.

`ci/node-label.sh <pool label> <online nodes> [<failed node>...]` prints the label
expression of the next try: `(<pool label>) && !"<failed node>" && ...`.
`<online nodes>` are the pool's online node names, one per line. When none of them
is a node the unit has not failed on, it prints the pool label alone, so the unit
may run on the same node again.

`ci/repocheck/attemptclass_test.go` covers both.

## Running a command: `ci/run.sh`

`ci/run.sh <command...>` runs the command in a throwaway sibling container of
the image above, on the host docker daemon:

- the bind source is `$RALPHD_HOST_WORKSPACE` (a HOST path), else `$PWD`;
- the sibling runs as the caller's `uid:gid`, so it leaves no root-owned files;
- one named volume carries the one cache a download does not refill:
  `board-go-cache` (`/go-cache`: the Go build cache, `GOCACHE`, plus
  govulncheck's data). The Go module cache
  (`GOMODCACHE=/tmp/gomod`), the npm cache (`/tmp/npm-cache`), golangci-lint's
  cache (`GOLANGCI_LINT_CACHE=/tmp/golangci`) and Trivy's cache
  directory live in the sibling itself, which `--rm` removes with it, so they are
  filled from the LAN dependency cache (or upstream) on each run; there is no npm
  volume;
- every `BOARD_*` variable in the caller's environment is forwarded, and so is
  each dependency-cache setting the caller has once `ci/deps-env.sh` has run (next
  section): `GOPROXY`, `npm_config_registry`, `COREPACK_NPM_REGISTRY`,
  `npm_config_fetch_timeout`, `npm_config_fetch_retries`,
  `DEPS_TRIVY_DB_REPOSITORY` and `DEPS_TRIVY_JAVA_DB_REPOSITORY`. An unhealthy
  cache has already unset the addresses among them (and cut `GOPROXY` to its
  upstream part); with `DEPS_HEALTH_URL` unset they pass through as the caller set
  them. `DEPS_HEALTH_URL` itself is not forwarded, since `ci/run.sh` probes it
  before the sibling starts. No other variable is forwarded (bar the cache
  locations above, which `ci/run.sh` sets itself, with or without the docker
  socket).
  `BOARD_CI_IMAGE` and `BOARD_CI_CACHE_VOLUME` override the image (else
  `ci/image-name.sh toolchain`, "Image names on a node") and the volume names;
- when the docker socket exists (`/var/run/docker.sock`, or
  `BOARD_CI_DOCKER_SOCK`) it is bind-mounted into the sibling, the sibling joins
  the socket's group so its non-root uid can use it (when the path is a symbolic
  link, the group of the link's target), and `host.docker.internal` resolves to
  the docker host. See the next section.

`ci/repocheck/runsh_test.go` runs the script against a stub `docker` and checks
that argv.

## The LAN dependency cache: `ci/deps-env.sh`

The Jenkins site (the job's folder, outside this repository) can point the build at a
dependency cache on the LAN. It provides `GOPROXY` (the cache first, a `|`, then the
upstream list), `npm_config_registry`, `COREPACK_NPM_REGISTRY`,
`DEPS_TRIVY_DB_REPOSITORY`, `DEPS_TRIVY_JAVA_DB_REPOSITORY` and `DEPS_HEALTH_URL`, the
cache's health endpoint. It may also set `npm_config_fetch_timeout` and
`npm_config_fetch_retries` for npm's requests; `ci/run.sh` forwards both and
`ci/jenkins-image.sh` passes them as build args, and an unhealthy cache leaves them as
they are (they are not addresses). Every address comes from the environment; none is written in
this repository.

`ci/run.sh`, `ci/jenkins-image.sh` and `ci/image-build.sh` source `ci/deps-env.sh` before they
forward a variable to the sibling or pass a build arg to `docker build` or `docker buildx build`. Once per call, the script
probes `DEPS_HEALTH_URL` with `curl` (3 seconds to connect, 5 seconds in all):

- HTTP 200: every variable stays as it is, and the script prints `deps: cache healthy`;
- any other status, or no answer (a refused connection, a timeout): the script prints
  `deps: cache unhealthy (<status>), upstream`, or `deps: cache unhealthy (no answer),
  upstream`, unsets `npm_config_registry`, `COREPACK_NPM_REGISTRY`,
  `DEPS_TRIVY_DB_REPOSITORY` and `DEPS_TRIVY_JAVA_DB_REPOSITORY`, and sets `GOPROXY` to
  the part after its first `|` (it unsets `GOPROXY` when it has no `|`), so Go, npm and
  Trivy reach upstream;
- `DEPS_HEALTH_URL` unset or empty: nothing is probed, nothing is printed and nothing
  changes, so a run outside Jenkins behaves as it always did.

The line goes to standard error and never holds the health URL or a credential.
`ci/repocheck/depsenv_test.go` sources the script against a loopback server for each
case (healthy, 503, a server that never answers, a refused connection, no health URL,
a `GOPROXY` with no `|`), runs `ci/run.sh` against a stub `docker` to see what reaches
the sibling, and pins that all three scripts source it before they forward anything.

The Image build lane calls `ci/image-build.sh` directly, so that script probes the cache itself
and hands `GOPROXY` to each of its `docker buildx build` calls, the two-platform OCI build,
the amd64 load and the arm64 tar, as the BuildKit secret `goproxy` (`--secret id=goproxy,env=GOPROXY`:
buildx reads the value from the environment, so no address is on a command line; with
`GOPROXY` unset no secret is passed). The root `Dockerfile`'s `build` stage mounts it as
`GOPROXY` on the one `RUN` that downloads modules (`--mount=type=secret,id=goproxy,
env=GOPROXY,required=false`), so a healthy cache serves the module downloads and an
unhealthy or unconfigured one leaves Go on its default upstream. It is a secret and not a
build arg because BuildKit keeps a build arg in the build's metadata (`docker buildx
history inspect`) and in the history of the Go stage's image, while a secret mount is in
neither; the stage declares no `ARG GOPROXY`, and the final stage is `scratch`. A failed
download prints the proxy's URL, host and address, so the step holds its output back and
prints only the lines that name no part of `GOPROXY` (each element, its userinfo, its host
with and without the port), saying a line was withheld, and fails the build; the script
prints only the probe's one line.
`ci/repocheck/imagegoproxy_test.go` runs the real script against a stub `docker` for a
healthy cache, a 503, a refused connection, no health URL, a `GOPROXY` with no `|` and no
`GOPROXY` at all, and reads the secret flag and the proxy each build was started with; it
also pins the Dockerfile (the secret mount on the download, no `ARG GOPROXY`, no mention
in the final stage).

What a real build keeps is shown by `ci/image-goproxy-check.sh`, which `ci/image-check.sh`
runs in the Deployed check lane (it needs the docker CLI). A throwaway
container of the Dockerfile's Go image serves a fake proxy on two ports of its bridge
address, 8080 for the cache (it also answers `/healthy` 200 and `/unhealthy` 503 for
`DEPS_HEALTH_URL`) and 8081 for upstream, each answering every module 404 and logging the
request. The probe runs the real `ci/image-build.sh` and `Dockerfile` in a scratch
repository of one module on a builder of its own (`BOARD_IMAGE_BUILDER`, which
`ci/image-build.sh` then uses and leaves alone), for three cases: a healthy cache (the
cache is asked, then upstream), an unhealthy one (only upstream is asked, since
`ci/deps-env.sh` dropped the cache) and no `GOPROXY` (the fake proxy is not asked). With a
proxy it runs one failing download (a module no proxy has) and two successful builds, one
of the final image and one of the Go stage (`BOARD_IMAGE_TARGET=build`, the intermediate
image where a build arg would be kept). `ci/goproxy-leak-scan.sh` then fails the probe when
any part of that case's `GOPROXY` (the whole value, an element, userinfo, host with port,
bare host) appears in the failing build's output, in the `docker buildx history inspect`
record of every build a run started, or in any image's `docker history --no-trunc` or
`docker image inspect`; its report names the place and line, never the address. The
records come from `ci/buildx-records.sh`, which lists the builder's history before each
`ci/image-build.sh` run and inspects every build the run added, so both builds of a
successful run (the multi-platform OCI build, the amd64 load and the arm64 tar) are scanned, not only the
newest; fewer new records than the run started (two, or one for the failing download), or
one that cannot be listed or inspected, fails the probe. `ci/repocheck/goproxyscan_test.go`
gives the scanner each part in each place, runs `ci/buildx-records.sh` against a stub
`docker` (a `GOPROXY` build arg kept only in the OCI build's record, the older of the two,
is found; a missing or unreadable record fails), and pins the probe's wiring.

### What the cache volume keeps, and the nightly trim

`/go-cache` holds the Go build cache (`/go-cache/build`), govulncheck's cache
(`/go-cache/xdg-cache`), and nothing else. Everything a download refills (the Go
module cache, the npm cache, Trivy's databases) and golangci-lint's cache
(`/tmp/golangci`) are inside the sibling and go with it. In the nightly Quality unit only (`CI_NIGHTLY`: the
timer and `EXTENDED=true`) the Jenkinsfile removes govulncheck's cached data and runs
`ci/gocache-trim.sh`: it prints the size of `GOCACHE` in megabytes, runs
`go clean -cache` when that is over `BOARD_CI_GOCACHE_MAX_MB` (default `8192`), and
prints the size again after a clean. No other build trims the volume, because
concurrent builds share it. `ci/repocheck/gocachetrim_test.go` covers under the cap
(no clean), over it (clean) and an unset cap (8192).

`ci/repocheck/runsh_test.go` holds the volume to that set. Every non-test file under
`ci/`, the `Jenkinsfile` and the root `Dockerfile` may name only `/go-cache`,
`/go-cache/build`, `/go-cache/xdg-cache` and `/go-cache/xdg-cache/govulncheck`, with
each path compared whole, so `/go-cache/xdg-cache/golangci` fails. They may set a
`/go-cache` path only as `GOCACHE`, quality.sh's `govuln_cache` or the mount's `dst`.
The test also runs `ci/golangci.sh` with a stub `golangci-lint` in the environment a
sibling really gets: the CI image's `ENV` (read from `ci/Dockerfile`'s final stage, so
`GOCACHE=/go-cache/build` and `HOME=/tmp` are set) overridden by the `NAME=value`
arguments `ci/run.sh` passes, with and without govulncheck's `XDG_CACHE_HOME`
inherited. The cache the linter would use must resolve outside `/go-cache`, so a path
built from `$GOCACHE` fails too.

### How Trivy reaches its databases

`ci/run.sh` forwards `DEPS_TRIVY_DB_REPOSITORY` and `DEPS_TRIVY_JAVA_DB_REPOSITORY` to
the sibling by name, the same way as `GOPROXY`; the probe above has already dropped them
when the cache is unhealthy. `trivyDBArgs` (`ci/qualitycheck/trivydb.go`) is the one
function that builds Trivy's database flags from them. With a variable set it yields
`--db-repository "$DEPS_TRIVY_DB_REPOSITORY,<default list>"` and/or
`--java-db-repository "$DEPS_TRIVY_JAVA_DB_REPOSITORY,<default list>"`: the cache first,
then Trivy's own default repositories. With both unset it yields no flag.

Trivy (0.72.0) tries the next repository in the list only when the one before it
answers a manifest or layer request with a retryable OCI registry error:

- an error body whose OCI codes are all `UNKNOWN`, `UNAVAILABLE`, `TOOMANYREQUESTS` or
  `BLOB_UPLOAD_INVALID`;
- a body with no OCI error code and HTTP status 408, 429, 500, 502, 503 or 504;
- an error that carries `BLOB_UNKNOWN`.

The status alone does not decide it: a 503 carrying `MANIFEST_UNKNOWN` is not
retryable. Every other failure ends the download with an error, and the gate fails
without trying upstream: a 404 with `MANIFEST_UNKNOWN`, `NAME_UNKNOWN` or no code (the
cache does not hold that database), a 401 or 403, a refused connection, and a layer that
breaks off part-way (an unexpected EOF is not a registry error). So a cache that is down or unhealthy is kept out by the health probe above,
which drops both variables and leaves Trivy on its defaults alone, and a healthy cache
must hold both databases. The default lists are written once, in
that file, beside `trivyVersion` (the release `ci/Dockerfile` pins). Every Trivy call in `ci/` that can reach a database takes its flags from `trivyDBArgs`.
The `trivy fs` and `trivy image` gates download the vulnerability database. The SBOM and
license scans do not run the vulnerability scanner, but a Java archive in what they scan
makes Trivy 0.72.0 request the Java database in either mode, with or without `--scanners
license`, and fail when it cannot get it, so they take the same flags: the Quality image
CycloneDX inventory (`trivy image --input <tar> --format cyclonedx`), the Quality module and
frontend SBOMs (`trivy fs --scanners license`, over the staged manifests only) through
`sbomOptions.DBArgs`, and the explicit license scans of `ci/release-build.sh` (`trivy rootfs
--scanners license` per binary, `trivy image --scanners license`). The shell script gets the
flags from the same function: inside the sibling that runs each call it runs `go run
./ci/qualitycheck -trivy-db-args`, which prints them on one line, so they follow the health
probe that sibling's `ci/run.sh` made. The sibling checks that command's exit status before
Trivy runs: if it fails (a non-zero exit, a signal, no `go`), the sibling prints
`ci/qualitycheck -trivy-db-args failed` and exits 1 without running Trivy, and the release
build stops, so a configured cache is never bypassed. With the variables unset the line is
empty and Trivy uses its defaults. Whether the Java database is requested is a property of the input:
a Java-free image or root filesystem requests no database, one holding a JAR requests the
Java database from the cache repository first, and a license-only scan never requests the
vulnerability database. `TestTrivyAsksForTheJavaDatabaseOnlyForJavaInputs`
(`ci/qualitycheck/trivyjava_test.go`) runs the pinned Trivy against a loopback registry that
logs requests, over an image tar and a root filesystem, each with and without a JAR, for the
Quality image SBOM, the release image and root filesystem license scans and the image
vulnerability gate; the SBOM argument lists carry the flags (same file). `ci/qualitycheck/trivydb_test.go` checks the exact arguments for the four
combinations of the two variables; `ci/repocheck/trivydb_test.go` pins the forwarding, the
inventory of Trivy calls in `ci/` and that each takes its flags from the function;
`ci/repocheck/releasetrivyflags_test.go` replays the script's two Trivy siblings against a stub
Trivy, with the real helper (cache-first flags, or none when unset) and with a helper that
exits 47, prints flags and then fails, is missing or is killed (Trivy never runs, the sibling
fails).

## The database matrix and the docker socket

The scenarios in `features/` run on two database legs, chosen by
`BOARD_DB_LEG=sqlite|postgres` (SQLite when unset):

    BOARD_GODOG_PATHS=health.feature BOARD_DB_LEG=postgres ci/run.sh go test -count=1 ./features/ -run TestFeatures

`BOARD_GODOG_PATHS` takes comma separated feature files relative to `features/`
(each optionally `:<line>`); the repository's `features/` prefix is accepted
too. `keys.feature` is a named bundle (`godogBundles` in
`features/godog_test.go`) that runs `admin_keys.feature`, `api_keys.feature`
and `ui_keys.feature`, each once. A selector that names no existing file or
bundle, or a bundle with a missing member, fails the run before any scenario
starts; unset, the whole directory runs.

The Postgres leg starts a Postgres 16 container (pinned by digest in
`features/postgres_test.go`) with testcontainers-go through the docker socket
`ci/run.sh` mounted, so the container is a sibling of the toolchain container on
the host daemon, not a child of it:

- it publishes its port on the host, and the harness reaches it at
  `host.docker.internal` (`BOARD_CI_DOCKER_HOST`, which `ci/run.sh` sets while
  the socket is mounted);
- it carries the labels `ralphd.role=sibling`, `board.ci=postgres` and, when the
  caller runs inside a ralphd job, `ralphd.run=<run id>` (`BOARD_CI_RUN_ID`), so
  the job that owns the run can reap a leaked one without matching anything else;
- the testcontainers reaper is off (`TESTCONTAINERS_RYUK_DISABLED`): the harness
  terminates each container it started when the run, or the scenario that owns
  it, ends;
- one container serves the whole run, with a fresh database per scenario: a
  copy of a template database migrated once per container
  (`CREATE DATABASE ... TEMPLATE`, over one admin connection), so no scenario
  migrates a database of its own for its set-up. A scenario that exercises the
  migrations gets an empty database instead: one tagged `@empty-database`, or
  one whose step seeds an older schema (`MigrateTo`) or records a schema
  version. The Go tests of `features/` that need a Postgres of their own
  (`clock_edges_test.go`, `lease_expiry_postgres_test.go`,
  `serve_upgrade_postgres_test.go`) take an empty database from that same
  container (`sharedPostgres` and `emptyDatabaseOn` in `features/postgres_test.go`,
  started on first use and removed by the package's `TestMain`), and
  `internal/feed`'s two-feeds test takes one from the package's own container
  (`startPostgres` in `internal/feed/postgres_test.go`, `TestMain` the same), so
  no test starts a container for itself. A scenario tagged `@dedicated-database` gets a container of its own
  with an empty database, so that `the database is stopped` cannot disturb
  another scenario. A scenario tagged
  `@postgres` runs on the Postgres leg only (the SQLite leg runs `~@postgres`).
- scenarios run concurrently: `TestFeatures` builds a harness for each scenario
  (its own temporary directory, free port, server and database) and runs the
  default Godog suite `godogConcurrency` (2) scenarios at a time, the number set
  once in `features/godog_test.go` (more took the agent past the load ceiling
  of 12 beside the Playwright run, because the Postgres container is outside the unit's CPU cap). The scenarios tagged `@dedicated-database`
  and `@serve-upgrade` (every scenario of `serve_upgrade.feature`) are left out
  of that suite and run after it in a second suite of one scenario at a time.
  Godog's JUnit formatter writes one file per suite, so the second suite's
  scenarios are in `junit-features-serial.xml`, which `ci/suite.sh` merges with
  `junit-features.xml`. `ci/suitecheck` fails when the default suite's
  concurrency is not above 1, or when either exclusion is dropped from it.
  A scenario's port comes from `reserveListenAddr`, which never hands out a
  port another running server of the test binary holds, and the harness counts
  its server started only when that server logs `listening` on that address: a
  bare connection could reach another scenario's server, whose keys answer 401.
  It waits for that record for as long as the server process lives, because a
  slow node can take any time, and a process that ends first fails the step at
  once with its log. Only a server that hangs is bounded: at 600 times what
  `vh admin migrate` of an empty SQLite database takes on the node, measured
  once per test run. The port is never one a browser refuses to open
  (`testport.BrowserRefuses`, 10080 among them), and neither `Reserve` nor the
  Playwright `freePort` below hands one out.
  `internal/testport` is the same draw for Go unit tests that start a server: its
  `Reserve` returns a free loopback address outside the kernel's ephemeral
  range: below it (from port 10000) when the range starts at 11000 or higher,
  else above it, up to 65535 (the `internal/server` Serve test, the
  `internal/cli` serve tests and the perf harness's `vh serve` take their
  address from it), where a `127.0.0.1:0` port could be taken by an outgoing
  connection before the bind.
  `TestFreeAddrIsOutsideTheEphemeralRange` in `ci/perf` pins the harness's draw.

`ci/suite.sh` runs the `features/` pass once per leg of `BOARD_CI_DB_LEGS`
(default `sqlite postgres`; SQLite is always first and keeps the file names it
had before the matrix). Each leg runs once, with no rerun of a failed scenario, and
the other legs write files named for them: `features-<leg>.log` and
`junit-features-<leg>-gotestsum.xml`. Both legs
write a merged JUnit, `junit-merged/junit-features-<leg>.xml`, kept apart so that
one scenario run on both legs is never read as a retry of itself, and
`ci/legcompare` reads them: a scenario green on one leg and red on another is
written to `leg-divergence.txt` and fails the suite. `ci/suite.sh` builds the
tool and runs the binary, never `go run` (which exits 1 for any failing status),
so it keeps the tool's own exit status: 1 is the divergence, recorded as
`divergence` in `suite-failures.txt`; 2 (an input error, a leg's merged JUnit
missing among them) is `error: ci/legcompare exit 2`, and a tool that does not
build is `error: ci/legcompare build`. A scenario red on both legs
fails its legs, not the comparison, and one that only some legs run is not
compared. `ci/summary.sh` counts every leg. Allure covers the SQLite leg only:
the same scenario on a second leg would share a history id with it and read as
its retry.

`ci/suitecheck/legfixture_test.go` runs the real `ci/suite.sh` against
`testdata/legfixture/`, a `TestFeatures` that reads `BOARD_DB_LEG` and is red on
the leg `LEGFIXTURE_RED_ON` names, and requires the suite to fail and name the
scenario.

## Disposable-clone measurement: `ci/review.sh`

`ci/review.sh` clones the repository into the git-ignored `.review-clone/` and,
through `ci/run.sh`, asserts that the module path is `github.com/n-orlov/village-hall`
and that `go list ./internal/...` resolves only to directories under the clone,
never the original checkout. With no argument (or `--smoke`) it stops there and
exits 0; any other arguments are passed to `go test` inside the same clone.
The clone is of the committed HEAD, so commit before running it.

## The Jenkinsfile

`Jenkinsfile` is the multibranch job `village-hall/ci`
(`https://jenkins.wisent-owl.ts.net/job/village-hall/job/ci/`; `@Library('homelab')`,
`agent none`, one build of a branch at a time ("One build of a branch at a time"), an outer
limit of 3 hours on a push build and 300 minutes on an extended one). The
header comment of the file is the authoritative description. Every test stage is
a **unit**: its own parallel branch that checks the build's commit out into its
own workspace, provides the toolchain image (`ci/jenkins-image.sh`, pulled or
built, see "Toolchain image"; cached by the Docker daemon; the cache volume
`board-go-cache-jenkins`, chowned to the agent's uid once), runs, and removes the
sibling and Testcontainers containers its try labelled (`ci/cleanup-containers.sh`:
`ralphd.run=<attempt id>`, by exact ID; the id comes from `ci/attempt-id.sh` (job, build number, unit
and attempt, tested by `ci/repocheck/attemptid_test.go`), so a build of another
branch with the same number never matches).

### The map

Once it has read the build's mode, Core runs three steps.

1. **Before the map**, beside one another: one **toolchain publish** unit to an
   architecture (`Toolchain amd64`, `Toolchain arm64`: `ci/image-publish.sh`, "Toolchain
   image"), and **Web UI**. A publish unit takes no image of its own first, so where
   the registry holds the tag, or the site has no registry, it builds nothing. Its
   failure marks its stage and leaves the build's result alone, and an architecture
   with no node online is left out, so a build never waits for one to publish.
2. **The map** (`runMap`): one `parallel` of every lane and every shard of
   `ci/shards.json`, read from the build's commit (`readShardPlan` over
   `readTrusted`). No unit of it waits for another but on an input it reads: the
   web build, and for the two image checks the tars of Image build. The same
   `parallel` holds the Stability units and mutation (`extendedBranches`), beside
   the lanes and shards, each started without the other: Stability with
   `EXTENDED=true` or the nightly timer, and mutation with `MUTATION=true`,
   `MUTATION_FULL=true` or the nightly of `main` (the timer, or `EXTENDED=true`
   on `main`). So `EXTENDED=true` on another branch starts Stability and no
   mutation, and `MUTATION_FULL=true` alone starts mutation and no Stability.
   Quality and the report wait for the units of these two kinds that the build
   starts, and for no unit it does not start.

   | unit | node | runs |
   |---|---|---|
   | each `light` shard | any pool node | `ci/shard.sh <id>` |
   | each `docker` shard | a pool node of 8 GB or more | `ci/shard.sh <id>` |
   | a shard with a pinned member | an amd64 node of its class: of 8 GB or more for a `docker` shard | `ci/shard.sh <id>` |
   | Lint | any pool node | `ci/run.sh ci/lint.sh` |
   | Vitest | any pool node | `ci/shard.sh vitest` |
   | Image build | a pool node of 8 GB or more | `ci/image-build.sh`; stashes the image tars as `image` |
   | Deployed check | any pool node, after Image build | `ci/image-check.sh` over those tars ("The image") |
   | Release dry run | any pool node, after Image build | `ci/release-check.sh` over those tars ("Release build") |
   | Allure smoke | any pool node | the Godog formatter fixture, then `ci/allure-smoke.sh` |
   | Two builds | a pool node of 8 GB or more, after Web UI | `ci/two-builds-check.sh` ("Two builds on a node") |

   A shard is a unit of kind `shard` named by its id, bound at 20 minutes, with the
   retries of "The node wrapper". The Jenkins queue hands the next one to whichever
   node frees up: the pipeline counts and reserves no node.

   The image is three lanes of their own, each bound at 30 minutes under 1 CPU.
   Deployed check and Release dry run wait for Image build and for nothing else,
   so they run beside each other; when Image build failed, neither runs and both
   are red. Each may run on another node than the build did, and of another
   architecture: it unstashes the `image` stash, and Deployed check loads the image
   of its own node's architecture from it
   (`docker load`) before it runs it, under a tag with the build's id ("Image names
   on a node"), so it never runs an image the node happened to hold.
3. **Quality**. Quality and the report start only when every unit of the map
   has ended, passed or failed: the plan's shards, Lint, Vitest, Allure smoke,
   Two builds, Image build, Deployed check and Release dry run; the Stability units in a
   build that starts them; and the Go mutation units, Stryker and the Mutation
   gate in a build that starts mutation.
   The report is the pipeline's `post { always }`, after every stage. Quality
   unstashes what each lane and shard left (a unit that left nothing is named), runs
   `ci/shard-merge.sh ci-results` (`N/M shards passed`), the gates
   (`ci/quality.sh ci-results ci/quality.json --mutation-deferred`) and
   `ci/pkgtime` over the merged files, and last `ci/shard-check.sh ci-results`
   ("The same tests as the commit"). A shard that did not pass is red by its own
   unit and a leg divergence by the report's `ci/flakygate.sh`, so the merge's
   status 1 is not Quality's failure; a merge that cannot be made is.

A gate whose input a failed or cut lane left missing fails naming the lane, and
the other gates still report their verdicts:

| input | left by | gates that name it |
|---|---|---|
| `coverage-merged.out` (`coverage-missing.txt` lists the shards it lacks) | the `go` and features shards | crap, coverage |
| `junit-go.xml`, the budgeted package's testsuite | the shard that runs it | `ci/pkgtime` |
| `web-coverage/` | Vitest | crap-ts, frontend-coverage |
| `board-image.tar` | Image build | trivy-image, sbom-image |

Quality is not retried for it: its command failed, which `ci/attempt-class.sh`
ends as `test failure`. It unstashes the web build only when the Web UI unit left
one (no gate reads it), so a lost Web UI unit does not stop the gates.

`ci/repocheck` `waits_test.go` runs the whole pipeline block under Groovy and
holds that Quality and the report start after the end of every unit of the map,
in a push, an extended, a nightly and a diff-mutation build, with and without
failed units, and in a branch's build with only `MUTATION_FULL` and one with only
`EXTENDED`, which start one of the two kinds each; copies that drop a lane, the
Stability or the mutation units from the wait, wait only when the lanes passed,
or start both kinds in either of those two builds, fail.

A shard with failed tests may run a second unit ("The second opinion"), inside
its own branch of the map.

`ci/repocheck` `shardmap_test.go` runs `runMap` and `publishBranches` under Groovy:
every shard id of the plan is started once through `runUnit`, beside the lanes, in
one `parallel`, on the node of its class, and doctored copies that drop, double or
misplace a shard fail. It also holds the order of the three steps and that each
shard's recorded time, slowed as on a phone, is at most 70 % of the shard bound.

### The node wrapper: `runUnit`

Every unit takes its node through `runUnit`; `ci/repocheck`
(`wrapper_test.go`) fails on a unit that calls `node()` itself and on a `node()`
that holds a literal label. The labels are settings of the site, environment
variables with defaults:

| setting | default | what it names |
| --- | --- | --- |
| `BOARD_CI_POOL_LABEL` | `village-hall-test && docker` | the pool |
| `BOARD_CI_AMD64_LABEL` | `(<pool label>) && amd64` | Quality (the last unit of Core, about 3 minutes there and 9 on a phone), the units that ask for no other label (the Stryker unit, Mutation plan and Mutation gate), a shard with a pinned member and the amd64 toolchain publish |
| `BOARD_CI_ARM64_LABEL` | `(<pool label>) && arm64` | the arm64 toolchain publish, and with the docker label Perf |
| `BOARD_CI_DOCKER_LABEL` | `(<pool label>) && (mem-8g \|\| mem-12g \|\| mem-16g \|\| mem-32g \|\| mem-64g)` | a shard of the `docker` class and the Image build and Two builds lanes, and with the arm64 label Perf (`(<arm64 label>) && (<docker label>)`, `perfLabel()`): the pool's nodes of 8 GB or more |

**The race probe.** A unit that runs binaries built with `-race` (`race: true`) first
runs `ci/race-probe.sh`, which builds and starts an empty one. On a node whose kernel the
race detector cannot run on, the try ends there as `race detector unavailable`, before
its tests compile, and the next try excludes that node. These units are the three
Stability runs and the shard of `ci/suitecheck` (its fixtures run under `-race` in every
build), and in an extended or nightly build every Go and features shard; a second opinion
asks when its shard does. `ci/repocheck` `raceprobe_test.go` holds this.

**Bounds.** A unit's bound starts when its node starts it. Time queued for a node
is not part of it, is not a failure and uses no try; there is no queue cap. By
kind (`BOUND_MINUTES`): a test shard 20 minutes, a Stability run 60, a
mutation unit (Go or Stryker) 120. Every other lane keeps the minutes its entry declares. A build
that reaches its outer limit (3 hours for a push build, 300 minutes for the
nightly timer, `EXTENDED`, `MUTATION` or `MUTATION_FULL`) ends `FAILURE`, with
`cause: timeout`, and its description names what was still waiting: `outer limit
of 180 minutes reached; still waiting: go-07 (for a node), ...`. The limit holds
Core and Perf (`withinOuterLimit`); the report and the notification of such a
build run after it, under bounds of their own (30 and 10 minutes). It is no
`timeout` option of the pipeline: Jenkins ends such a build `ABORTED`, and stops
its report with it. Go's test alarm in a shard (25 minutes,
40 for a `go` shard with `-race`; "Running one shard") is longer than the shard bound, so a slow
node ends as a timed-out shard, which moves, and not as a failed test.

**Retries.** A try that did not pass is judged by `ci/attempt-class.sh` and the
next try's label is `ci/node-label.sh`'s ("Retrying a unit elsewhere"): the agent
lost or silent, Docker unavailable, a full disk, a failed checkout, image or
unstash, and a reached bound get another try on a node the unit has not failed
on, three tries in all; a failed command and an abort by a person or a newer
build get none. The pool's online nodes come from the `homelab` library's
`labelNodes`. The scripts are read from the build's commit (`readTrusted`) and
run on the try's own node, or on another node of the pool when that node was
lost. The verdict comes before the label and needs no list of online nodes. When
no node can run the scripts, the `Jenkinsfile` applies their rules itself:
`unjudgedVerdict` names the cause from the stage and the status, with the same
words and the same three tries, and `nextLabel` excludes the failed nodes. When
the pool's online nodes cannot be read either, the failed nodes stay excluded.
One cause is the pipeline's own: a command failed and its node could not run the
classifier afterwards, so nothing can tell a failed test from a full disk. No
other node has that log, so the try is not judged elsewhere; it is retried as
`log not read`. A command that failed keeps its status when a later step of the
try (the stash) fails too.

**Another run.** A unit entry may name a status (`again`) by which its command
asks for the whole unit to run once more, on a node none of its tries used. The
Perf unit does ("Perf" below). Such a try is no failure and is not judged by the
classifier; it is one of the unit's three tries (outcome `again`), and every
later try's label excludes the node of each earlier one, whatever is online, so
the unit waits when no other node is (waiting uses no try; the outer limit ends
it).

**Aborts in a try's cleanup.** After a try its containers are removed and, when
it was cut off before its stash, its partial results are kept. An abort by a
person or a newer build (or the build's outer limit) that lands in one of those
steps ends the unit like one that lands in its command, whether the try had
passed, failed or was about to be retried: the rest of the cleanup runs, no
further node is asked for, and a superseded build is ABORTED. A cleanup step's
own 3-minute timeout, a lost agent or any other error of it is logged and passed
over, and the try keeps its own outcome and retry. An interruption counts as an
abort unless every cause it names is a timeout or a lost agent
(`interruptionStatus`). So a cause the pipeline does not know is an abort, and so
is an interruption that names none: Jenkins terminates the steps of a build that
still runs seconds after its abort that way ("Forcibly terminating running
steps"), and that termination often lands in the cleanup. It may land there after
the abort itself and take its place, so a newer build's stop is remembered from
its first sighting, an interruption that names it (`supersededBy`) or the newer
build itself (`isSuperseded`), in the command, the judging or the cleanup. The
build then ends ABORTED whatever is thrown last, even when the newer build can
no longer be read. The units run side by side, so one may see that stop while
another is judged, reads the pool's online nodes or has not started. Each
therefore looks right before it asks for a node, for a try or to have one judged,
and stops instead (`stopSuperseded`); a unit that gets a node it was queued for
runs nothing on it.
`ci/repocheck` (`rununit_test.go`) runs `runUnit` itself over these cases, under
Groovy in a container.

Each command of a unit runs under `ci/unit-step.sh <log> <command file>`, which
shows its output, keeps it for the classifier and ends with its status. A unit
ends red with the cause: `test failure`, `timed out on 3 nodes` or
`infrastructure: <cause> on 3 nodes`. In the timing table a try's outcome is
`pass`, `fail:<status>`, `fail:timeout` (the bound), `infra:<cause>`, `again`
(another run asked for) or `aborted`.

A leg-divergence list (`ci-results/leg-divergence.txt`) with a line in it fails
the build: the report runs `ci/flakygate.sh ci-results` over every unit's
unstashed results and sets the build to FAILURE (no list, or only an empty one,
passes; the lines of a flaky list are printed and fail nothing). The published
summaries name each infrastructure try: `ci/attempts-summary.sh <timing.md>`
(plain sh and awk, tested by `ci/suitecheck`) reads the timing table, `ci/summary.sh`
puts its lines under "infrastructure retries" (unit, attempt, node, queue
minutes, outcome, reason), and `ci/jenkins-report.sh` writes its count line
(`--line`: "3 infrastructure attempts", or "no infrastructure attempt") to
`ci-summary/attempts.txt`, which the build page's "Distributed" line carries. The
build page carries a per-unit timing table (`ci-results/distributed/timing.md`).

The Mutation units are no exception to the container cleanup (each parallel unit
has its own attempt id, so none reaps another's containers): `ci/mutation.sh`
scrubs every `BOARD_*` variable but hands two on to gremlins: `BOARD_CI_RUN_ID`
(the attempt id `ci/run.sh`
forwards from `RALPHD_RUN_ID`, so any container a mutant's test run labels is
reaped by the cleanup) and `BOARD_DB_LEG=sqlite`. Mutation runs the SQLite leg
only: gremlins' covered run and every mutant's test run for `internal/server`,
`internal/store` and `internal/feed` start no Postgres container (one per mutant
was a large share of a mutant's time): a test of those packages that exists only
for Postgres (two servers or two feeds on one Postgres database) runs as a
`postgres` subtest only when `BOARD_DB_LEG` is unset or `postgres`, and their
Postgres helpers fail a test that asks for a container on `BOARD_DB_LEG=sqlite`. The Postgres leg of those packages, and
both legs of `features/TestFeatures`, run in the plan's shards, where a `go` shard
still runs both legs.

### Stage results of a failing unit

A unit that fails the build also draws the stage it runs in red (FAILURE) in the
stage view: `catchError(buildResult: 'FAILURE', stageResult: 'FAILURE')` marks the
nearest enclosing stage. The toolchain publish units, Web UI, every lane and shard of
the map, the three Stability runs and the mutation units run in a stage of their own that `unitBranch` opens around
`unitMarkingStage`, which holds that `catchError`; Quality and the report's
`ci/flakygate.sh` step have their own `catchError`. A unit run straight in a
declarative stage (Mutation gate in Mutation, Perf in Perf) calls `unitMarkingStage` (or the same `catchError`) and opens
no stage of its own: a stage nested in the declarative one took the mark and left the
declarative stage green, so Perf's failure in build 463 drew every stage green.
`ci/repocheck` `TestFailingUnitsMarkTheirStage` names each of these units and fails when
the marking is gone from any one of them. It walks the `Jenkinsfile`'s block structure
(strings and comments skipped) and follows the code that runs: every `catchError` marks
its stage FAILURE, every `runUnit` call sits directly inside such a `catchError`, the
branch maps `parallel` runs are written only through `unitBranch`, and the direct units call `unitMarkingStage` with no stage or block of their
own inside the declarative stage. A single unit routed past the mark (its branch
replaced after the registration, or picked out by name in `unitBranch` or the helper)
fails it by that unit's name.

The red stage of the Mutation plan, like that of a toolchain publish unit, can be
part of a green build: the plan's own `catchError` has `buildResult: 'SUCCESS'`,
so a failed plan fails no build and mutation runs in full instead.

### Unit runs: `ci/unitrun.sh`

The shards, the Vitest lane and the mutation units run their command
through `unitSh` in the `Jenkinsfile`, which calls `ci/unitrun.sh <unit name>
<bound seconds> <results dir> -- <command>`. The script runs the command under
`timeout(1)` with a bound a little inside the try's own (`tryUnit`
passes the unit's bound less the time checkout and the image build used, less 2
minutes; the command's bound is only ever lower than the unit's). A command that
outlives it is killed with its process group (TERM, then KILL 15 s later), the
sibling containers of the attempt are removed by exact ID (label
`ralphd.run=<attempt id>` and `ralphd.role=sibling`, never the job's own
container), and the script exits 124, which counts as the unit's bound reached:
`fail:timeout`, retried on another node. That holds for busybox's `timeout`, on
the pool's phones, too: it ends the command alone and exits with its status 143
where GNU's exits 124, so a 143 at or past the bound is a cut. Any other exit
status passes through.

Nothing is deleted: every `junit-*.xml`, log, `flaky-*.txt` and finished
mutation report the command wrote before it failed or was cut stays in
`ci-results`, where the unit's stash and the cut-off archive take it, and
`unit-kept-<unit>.txt` lists them. On a failure or a cut the script writes
`unit-failure-<unit>.txt` and prints the same text: how the unit ended (`cut at
N min`, or `failed with exit status N`), then every failing test read from the
results directory's `junit-*.xml`, one line each, grouped by file (the test's
classname and name: spec file and title for Playwright and Vitest, package and
test for Go, feature file and scenario for Godog), as its writer named it:
the five XML entities and every decimal or hex character reference are decoded
once (Go's `encoding/xml` writes an apostrophe as `&#39;`). `unitSh` echoes it to the
console and appends its first lines to the build description. A pass writes no
summary. `ci/repocheck/unitrun_test.go` runs the script against a stub command
that writes a failing junit case and finished reports and is killed by a short
bound, and fails for a plain pass-through.

### Load samples: `ci/loadsample.sh`

`ci/pkgtime` judges `internal/server`'s test time by the load it ran under, so the
shard that runs that package (`sample: true` in the `Jenkinsfile`'s `shardUnit`) runs
its command under `ci/loadsample.sh ci-results/load-samples-suite.txt --
ci/unitrun.sh ...`, on the node itself, outside the CI container. The Perf unit's body
calls `sh` directly (not `unitSh`), so it wraps its command itself, run `<n>` into
a file of its own:
`ci/loadsample.sh ci-results/load-samples-perf-<n>.txt -- ci/run.sh ci/perf.sh ...`.
Each has a samples file of its own, because the report unstashes every unit's
results into one `ci-results/`. The script appends one row per
interval (60 s by default, `-i`) to the file: a UTC timestamp, `load1=` (the
first field of `/proc/loadavg`), `busy=` and `iowait=` (percent of all CPU time
between two reads of the `cpu` line of `/proc/stat`). The first row is written 1 s
(`-w`) after the start and the command starts once it is on disk; a final row is
written when the command ends, and the script exits with the command's exit
status. Without a command it samples until TERM or INT, writes its last row and
exits 0. The report archives both files (`ci-results/**/*.txt`) with the build's other
artifacts. Each covers its unit's command; other units may share the node, and Perf
(nightly and EXTENDED builds only) runs after Core, so after every other unit.

The load average says how much, not whose. After each row the script also takes
`-n` snapshots (5 by default when the interval is a whole number of at least 10
seconds, none otherwise), one second apart, of every thread that is runnable or in
uninterruptible sleep (the states the load average counts, from
`/proc/<pid>/task/<tid>/stat`), and appends one line to
`ci-results/<file without .txt>-procs.txt`
(`load-samples-suite-procs.txt`, `load-samples-perf-<n>-procs.txt`): the time, `runnable=` (the mean per snapshot),
the ten largest process names (`comm`, a node process as `node:<script>`) and the five
largest cgroups (`cgroup`: a CI container, the agent's service, anything else on the
host), each as `<name>=<mean threads>`. The wait after a row is shortened by the
snapshot time, so rows stay one interval apart. It is the evidence for which phase
and which process push the load past 12 (task 020).
`ci/repocheck/loadsample_test.go` runs the script against a fake proc directory
at a short interval (rows, fields, the exact percentages, a clean stop on TERM,
the command's exit status) and checks that the budgeted package's shard samples into
a file of its own which the report archives (`TestBudgetedShardSamplesLoad`) and
that the Perf unit's command runs under it into another (`TestPerfUnitSamplesLoad`).

### CPU caps on Core units (R6, task 020)

The load ceiling of 12 is the hardware thread count of `int21h-ws`, the pool's
amd64 node it was set on, and an uncapped Go build of a cold cache runs 25-30
threads there (measured on main #304). The lanes and Quality therefore run under a CPU cap, the `cpus:`
field of their entry in the `Jenkinsfile` (Lint 2, Web UI 2, Image build 1,
Deployed check and Release dry run 3 each, Allure smoke 1, Quality 4): the attempt exports it as `BOARD_CI_CPUS`, `ci/run.sh` turns it into
`docker run --cpus` (the kernel throttles the container's threads at that many
CPUs, and a throttled thread is not runnable, so it adds nothing to the load
average), and `ci/image-build.sh` gives its BuildKit container the same quota
(`--driver-opt cpu-quota`, over a 100 ms period) and passes it to both `docker buildx
build` calls as the Dockerfile's `GOMAXPROCS` build arg, because a BuildKit step
cgroup hides the quota from Go and the two cross-compiles otherwise ran 28 runnable
compile threads in #310's first minutes. Image build holds 1 CPU, not 2: at 2 its two
cross-compiles still ran about 8 compile threads and one load row crossed 12. The two checks
after it hold 3: at 1 a phone with a cold Go cache took 14 to 20 minutes for the dry run. A shard
and the Vitest lane take their limits from `ci/shard.sh` instead: half the node's
CPUs, at most 4 ("Running one shard"). Postgres testcontainers start outside the
cap. Empty or unset means no cap (a local run, the mutation and stability units).
`ci/repocheck/cpucap_test.go` pins the lanes' caps, their sum, the export,
`ci/run.sh`'s `--cpus` and the BuildKit quota.

### Playwright worker count

In the pipeline each `e2e` shard's Playwright worker count is the plan's
(`ci/shards.json`, written by `ci/shardplan`): 1, but 2 for
`worker-isolation.spec.ts`, whose two tests meet in one run. `ci/shard.sh` refuses
anything but 1 to 3 and passes it as `E2E_WORKERS`. A local run of `ci/suite.sh`
takes `BOARD_E2E_WORKERS` (a whole number from 1 to 3) and hands it on the same way.
`e2e/playwright.config.ts` reads `E2E_WORKERS` for `workers`: the config has no
number of its own and a run with none uses one worker. The `Jenkinsfile` sets no
count and passes Playwright no flag. `ci/suitecheck`
(`TestE2EWorkerCountHasOneSourceAndAtMostThree`,
`TestE2EWorkerCountProblemFlagsDoctoredFiles` and
`TestSuiteHandsTheWorkerCountToPlaywrightAndRefusesMoreThanThree`) pins the source
and the limit, and `ci/repocheck` (`TestJenkinsfilePassesPlaywrightNoFlag`) the
absence of a flag.

### The colour, the summary and the cause line

**Colour.** A build is `SUCCESS` when every lane and shard ended green, and so
did Quality, each Stability and Perf unit, each mutation unit and the Mutation
gate the build ran, whatever was retried: an infrastructure retry, a second
opinion and Playwright's one retry all leave it green. The toolchain publish
units and Mutation plan fail no build: after a failed Mutation plan, mutation
runs in full instead. A failed mutation unit or Mutation gate fails the build
and does not stop a Perf that is otherwise eligible.
It is `FAILURE` otherwise, also when it was stopped at its
outer limit (`ci/repocheck/outerlimit_test.go`). It is never `UNSTABLE`: a
superseded or aborted build ends `ABORTED`, a flaky list fails nothing, a report
that cannot be made is logged and changes no colour, and the `junit` step is told
not to mark the build (`ci/repocheck/buildcolour_test.go`). A leg divergence
(SQLite and Postgres gave different final answers, a fault of the product) fails
the build through `ci/flakygate.sh`.

**Summary.** The CI summary page (`ci/summary.sh`, through
`ci/jenkins-report.sh`) begins with four sections, always in this order, written
with or without merged results:

1. `failures`: what failed and why, one line a thing with its cause
   (`ci/cause.sh --failures`): a test that failed again on a second node with
   both nodes and the first failure's message; any other failed unit with its
   status, node, the tests its `unit-failure-<unit>.txt` names, the failed
   quality gates or budget, or `timed out on 3 nodes` /
   `infrastructure: <why> on 3 nodes`; and each leg divergence. A build stopped
   at its outer limit begins the list, with what was still waiting.
2. `passed on a second node or on Playwright's retry`: the tests of each
   `second-opinion-<shard>.tsv` that passed there, with both nodes and the first
   failure's message, and the tests Playwright passed on its retry.
3. `infrastructure retries`: every infrastructure try, and every timed-out try
   that was run again (`ci/attempts-summary.sh`).
4. `timing`: one row a unit: shard, node (each it ran on), tries, queue and run
   minutes (summed over its tries).

A build that ran Perf has a section `Perf gates` after them, from
`perf-verdict.txt` (the lines of the last judge call): every gate that breached or
was not measured in any run, with its limit and what each run read (`FAIL` when it
failed the build, `advisory` on a green Perf, `unconfirmed` while a run was still
owed), and the verdict (`ci/cause/perfsummary_test.go`).

The pass/fail/skip/flaky counts, the slowest packages, the coverage, the
stability runs and the quality gates follow.

**Cause line.** The report step checks out the build's revision on its node
(`checkout scm`: it runs the build's own `ci/flakygate.sh`, `ci/cause.sh` and
`ci/jenkins-report.sh`, and a report workspace no unit used has no checkout),
and runs `ci/summary.sh --cause ci-results` on the agent itself once
`ci-results/distributed/timing.md` is written, for a FAILURE build only. It
appends `| ` and what that prints to the build description.
`ci/summary.sh --cause <results dir>` prints the line `ci/cause.sh` derives,
whole, so the description's cause comes from `ci/summary.sh` and the Jenkinsfile
runs no `ci/cause.sh` pipeline of its own. `ci/cause.sh` needs only a POSIX
shell, `grep` and `awk`, never `ci/run.sh`, the CI image, Go or Docker, so a
build that failed on infrastructure gets its cause while Docker is down. The line
is `cause: ` followed by every cause of the `failures` list, in the fixed order
`test`, `gate`, `infrastructure`, `timeout`, joined by `, ` (for example
`cause: test, gate`); one cause prints as that single word. A unit is judged by
its last try; a unit whose row ended `pass` is no failure.

| cause | the record |
| --- | --- |
| `test` | the command of a test unit failed (`fail:<status>`): a shard, Vitest, a Stability run, or a shard's second opinion |
| `gate` | the command of any other unit failed (Lint, Quality, the image lanes, Web UI, mutation, Perf), a test unit failed on something that is no test (`gate-<id>.txt`), or `leg-divergence.txt` has a line |
| `infrastructure` | the unit's last try ended `infra:<why>`; or a failing test's output holds a dependency fetch that failed on the network, matched on the tools' own wording (prose that says "network" is no match): npm's `npm error code` (`npm ERR! code`) `ECONNRESET`, `ETIMEDOUT`, `EAI_AGAIN`, `ECONNREFUSED`, `ENOTFOUND` or `E5xx`, an `npm error network` line or a `npm error 5xx ... - GET http(s)://` line; Go's `go: <module>@<version>:` or `verifying <module>@<version>:` reading the proxy's `/@v/` or the checksum database's `/lookup/` with a 5xx, or its `Get "http(s)://..."` failing on `dial tcp`, `i/o timeout`, `connection reset by peer` or `TLS handshake timeout` (a 404 is no fetch failure). The output is read for a `Stability <i>` unit from each run of `run-<i>` `ci/stability.sh` labelled FAIL (`ci-results/stability/run-<i>/board-stability.*/run-<k>.log`, one `--- FAIL:` block per test), for a `go` shard from the `<failure>` text of its `junit-<id>.xml`, and for a `ci/suite.sh` record from `junit-go.xml`'s. A unit whose every failure is such a fetch is `infrastructure`, not `test`; any other failure beside it keeps `test` (`cause: test, infrastructure`) |
| `timeout` | the unit's last try ran out its bound (`fail:timeout`), or the build reached its outer limit (`outer-limit.txt`, which the report writes) |

The toolchain publish units and Mutation plan fail no build, and an aborted try
is nobody's fault: they are listed with no cause. A Quality unit that ended
`fail:3` (pkgtime's own status for trusted overruns alone; a missing testsuite or
an unknown load is `1`, a usage or input error `2`) with
`ci-results/quality-gates-rc.txt` `0` and only `FAIL ... under trusted load`
lines in `ci-results/pkgtime.txt` is listed as over its test time budget, and a
Perf unit that ended `fail:3` (the judge's status for the trusted budget verdict
alone, returned after it wrote `perf.json` back; any other judge failure is `1`,
a usage error `2`) with `ci-results/perf-harness-rc.txt` `0` and `perf.json`
holding `"timing_breach": true` as over a timing budget. Both tools run through
`ci/goexec.sh`, which builds the package and exits with the program's own status
(`go run` would make `3` a `1`).

`ci/cause/summary_test.go` runs `ci/summary.sh` over six builds (nothing failed,
one second opinion, one infrastructure retry, a test red on two nodes, timed out
on 3 nodes, a leg divergence) and holds each section and the cause line;
`ci/cause/cause_test.go` runs the script with a `PATH` of only `sh`, `awk`,
`grep` and `tr` and an unreachable `DOCKER_HOST`; `ci/cause/budget_test.go` runs
the real judge and pkgtime through `ci/goexec.sh` and checks that this page and
SPEC §15.4 state the status pkgtime exits with; `ci/cause/fetchnet_test.go`
covers the fetch failures; `ci/repocheck/cause_test.go` pins how the report step
calls the cause line.

### What Quality and the report read from a failed or cut unit

Quality runs once every unit of the map has ended, whatever its outcome, and
reads their stashes together. A unit that failed or was cut by its bound
has a stash (`tryUnit` stashes `ci-results` after the command,
failed or not). An attempt that hit the Jenkins limit or lost its agent before
its stash also keeps its results: it writes `ci-results/unit-cut-<unit>.txt`,
stashes `ci-results` and archives the logs and JUnit files. Only a unit that
never ran at all (no node) leaves no stash, and Quality names that unit and its
attempts instead of failing on a missing stash.

`ci/quality.sh` passes the results directory to `ci/qualitycheck` as
`-unit-results`, which adds a **units** section, first in the report, whenever
a unit left a failure to report, and the section fails Quality (the other gates
then judge results that are not a whole run). It prints each
`unit-failure-<unit>.txt` as the unit wrote it (`unit e2e-03: cut at N min ...`
and the failing tests), and for a unit with no summary (a `unit-cut-<unit>.txt`
note, or a failing case in its JUnit files) it names the unit and reads the
failing cases from its JUnit files: a shard's by its id (`junit-<id>*.xml`), the
Vitest lane's from `junit-vitest.xml`; the merged files repeat the shards' cases
and are not read. In a `ci/suite.sh` directory, which has no shard's file, the
units are E2E (`junit-playwright*.xml`) and Suite (the others). A JUnit file cut off
mid-write yields the cases before the cut. A shard whose failed tests passed on
a second node (`passed-again.txt`, from the merge) is no failure and is left
out. The CI summary page shows the section like any gate.

Playwright writes its own JUnit file only when its run ends, so a cut spec shard
would leave none. `e2e/partial-junit-reporter.ts` rewrites
`junit-<id>-partial.xml` (in a `ci/suite.sh` run,
`junit-playwright-partial.xml`) after every failed test and at most
every 20 s otherwise (through a rename), and the run removes it once the
complete file exists; the merge takes the partial one in its place.
`ci/qualitycheck/units_test.go` cuts a stub unit with `ci/unitrun.sh`, runs
`ci/quality.sh` over what it left and asserts the unit, the cut and the failing
test are named.

The pipeline runs Core, whose map holds the Stability units and mutation too,
then Perf, which needs every lane and shard, Quality and the three Stability
units to have passed (a failed mutation unit or Mutation gate fails the build and
does not stop Perf; a failed Mutation plan fails no build). Neither Stability
nor Mutation waits for the other, or for a lane or shard.
How long a build takes depends on how many of the pool's executors are free:

| phase | units | runs |
|---|---|---|
| Core | the toolchain publish units and Web UI (`ci/run.sh ci/web-build.sh`: `npm ci` and the one web build of the whole CI build, stashed as `web-dist`), then the map (Lint, Vitest, Image build, Deployed check, Release dry run, Allure smoke, Two builds and every shard of the plan), then Quality ("The map") | every build |
| Stability | three units, `Stability 1` to `3`, each running `ci/stability.sh 1` on any node of the pool, in the map | `EXTENDED=true` or the nightly timer |
| Mutation | two units and a gate (diff), a unit per lane and one for Stryker and a gate (full), or a plan, the units it gives work and a gate (incremental), in the map beside Stability (below) | `MUTATION=true` or `MUTATION_FULL=true` or the nightly of `main` |
| Perf | the Perf unit (`ci/run.sh ci/perf.sh ci-results`, 30 minutes a run, on an arm64 node of 8 GB or more, run again on another one as the judge asks), after every other unit of the build, when every lane and shard, Quality and all three Stability units passed, whatever Mutation ended as (a failed mutation unit or gate still fails the build) | `EXTENDED=true` or the nightly timer |

Three booleanParams select what runs: `EXTENDED`, `MUTATION` and
`MUTATION_FULL`; the choice `MUTATION_MODE` (`incremental`, the default, or
`full`) sets the nightly's mutation mode. The nightly timer (`17 0 * * *`, clear of the deck, ralphd and s3-browser nightlies, which start from 02:17; on
`main` only; every other branch has no timer) counts as `EXTENDED` plus the
nightly's mutation, and so does `EXTENDED=true` on `main`.

- **Core** runs on every build, a push build of `main` included. `EXTENDED=true`
  and the nightly timer also add `-race` to the Go and feature shards (a `go`
  shard's `go test` alarm goes from 25 to 40 minutes; its bound stays 20), and the
  Quality unit removes govulncheck's cached data and runs
  `ci/gocache-trim.sh` first (below).
- The one Now-read test of a 33000-task board (`//go:build !race`) is left out of
  `-race` runs, where the instrumented SQLite driver takes minutes over it, and runs in
  every other build.
- **Web UI** builds the web UI once per CI build (R9 l): the unit runs
  `ci/web-build.sh` (`npm ci` and `npm run build` in `web/`, which write
  `internal/webui/dist`, then a marker file `dist/.ci-stashed-build`, written only
  after a successful build) and stashes `internal/webui/dist` as `web-dist`.
  `npm run build` is `vite build` followed by `node scripts/precompress/cli.ts`
  (`web/scripts/precompress`, tested by Vitest), which writes a `<name>.gz` beside every
  `.js`, `.css`, `.html`, `.svg` and `.json` file of `dist` (gzip level 9, no timestamp, so
  the bytes are reproducible). The `.gz` files are embedded and stashed with the rest of
  `dist`; the server answers a gzip client with them as they are (SPEC §12.3), so no step
  of CI compresses at request time. A tree built without that step still serves, as
  identity.
  The shards, Image build, Release dry run and Quality unstash it (`needs:
  ['web-dist']`); the shards and the image lanes do not run when it did not pass (Quality then names their missing results). The extended lane's units
  (the three Stability runs and every
  mutation unit) unstash it too, because `internal/server`'s UI tests fail without the real
  build; they start in the map, after the Web UI unit, so no signal is needed. With the marker and
  an `index.html` present, `ci/shard.sh`, `ci/suite.sh` and the Release dry run lane
  (`ci/release-build.sh`, whose release binaries embed the unstashed build) run no `npm run build`: the
  Vitest lane runs `npm ci` in `web/` because Vitest needs `web/node_modules`, a spec shard runs no
  web npm command at all (the specs import only dependency-free files of
  `web/src/lib`), and Quality runs `npm ci` only because the crap-ts and OpenAPI
  gates read `web/node_modules` (a comment in the `Jenkinsfile` says so). With no
  marker (a local run, a dist built another way) the script builds as before, so
  a stale local dist is never taken for the stashed one, and a real release
  builds the UI once. The Image build lane's image embeds the same build on both architectures:
  with the marker and an `index.html` in `internal/webui/dist`, `ci/image-build.sh` passes
  that directory to both of its `docker buildx build` calls as the named build context
  `web` (`--build-context web=<checkout>/internal/webui/dist`), which BuildKit uses in place of the
  `Dockerfile`'s `web` stage (a scratch stage that copies `webbuild`'s output), so `webbuild`, the
  stage that runs `npm ci` and `npm run build`, never runs. A standalone `docker build .` and an
  `ci/image-build.sh` run with no marker (a stale or missing dist) give no context, and `webbuild`
  builds the UI in the image. `ci/repocheck` `webbuildimage_test.go` runs the real
  `ci/image-build.sh` against a stub `docker` with and without the stashed output and models the
  `Dockerfile`'s stages to assert that neither build runs the UI build, and catches a doctored
  `Dockerfile` or script that would. `ci/repocheck`
  `webbuildonce_test.go` pins the single build and the stash dependencies of
  the shards, Image build, Release dry run and Quality against doctored Jenkinsfiles and runs `ci/web-build.sh`
  against a stub `npm`; `ci/suitecheck` `webstash_test.go` runs `ci/suite.sh` with
  a stub `npm` and asserts no build with the stash present and one without it.
- **Stability** is the extended lane: `EXTENDED=true` or the nightly timer.
  Each of the three runs is a unit of its own (`runStability`), so it has its
  own node, checkout and stage (`Stability 1` to `3`): any node of the pool,
  `ci/stability.sh 1` under the 60-minute bound of a Stability run, retried on
  another node like any unit ("The node wrapper"). A run takes 21 to 22 minutes
  on a phone and 17 on `int21h-ws`. Its log and summary are under
  `ci-results/stability/run-<i>/` (the script's `TMPDIR`), and two runs on one
  node share nothing but the Go build cache on `/go-cache`: each run's
  `ci/run.sh` starts its own sibling, whose Go module cache and npm cache
  (`/tmp/gomod`, `/tmp/npm-cache`) are its own and go with it, and Postgres
  testcontainers publish random host ports. The third runs at `go test -parallel 1`
  (`BOARD_STABILITY_PARALLEL=1`): there a `t.Parallel` subtest waits behind
  every other parallel test of its package, so a test that takes a wall-clock
  instant before it queues sees it pass (the race in `askwait_test.go` that
  failed #240's `streams+cli` mutation unit, which runs at `-parallel 2` under
  load, and failed every `-parallel 1` run of `internal/server`). A failed run
  fails its unit, which is not rerun; the other two run to their end. No Go
  mutation unit waits for a Stability run, nor a Stability run for one.
  - The **Perf** unit runs the SPEC 14 harness (`ci/perf.sh`, build tag `perf`) after
    the stability and mutation units, with no other unit of the build beside it, so their load is
    not part of what it measures, under a 30-minute bound a run. It runs on an arm64 node of
    8 GB or more (`(<arm64 label>) && (<docker label>)`), never on amd64: production runs on the
    same class of phone, and the amd64 node's load is nearly always over the judge's ceiling. It seeds 1 M
    events, 50 k notes and 200 live leases, starts the real `vh` binary and checks the
    eight targets (idle RSS, cold start, `/now` and `/attention` p99, lease renew p99,
    200 req/s for 60 s, 500 SSE clients, `vh now` and `vh version` p95). The limits CI
    enforces (`ci/perf/gates.go`) are not the product's targets (SPEC 14 holds both tables
    and says why they differ): `GET /now` p99 115 ms, `GET /attention` p99 150 ms, lease
    renew p99 50 ms, `vh now` p95 115 ms, `vh version` p95 30 ms, 450 errors in the 12,000
    requests of the sustained load, idle RSS 40 MB, cold start 1 s with an empty store and
    3 s with the seeded one, no SSE client without the event, and 5 s for the slowest SSE
    client. The harness
    measures and fails only on a measurement it could not take; the unit's exit status is
    decided by `ci/perf/judge`, a step of its own that runs after `ci/loadsample.sh` has
    exited (the sampler writes its closing row when the sampled command ends, so a judge
    inside that command would miss it). The judge reads each run's `perf.json` and load
    samples and applies the same three load cases as `ci/pkgtime` (ceiling 12, one
    `load:` line naming the case and the maximum load1). The latency gates (cold start,
    the p99s and p95s, the slowest SSE client's wait) and the throughput gates (errors
    under the sustained load, SSE clients that did not get the event) follow the cases:
    *trusted* (no row over 12) a breach fails the unit (`FAIL ... under trusted load`);
    *untrusted* (some row over 12) a breach prints an `advisory: ... max load1 <n>` line
    and the unit passes; *unknown* (no samples file, or no rows) the unit fails with the
    `load: unknown (max load1 unavailable, no samples, ceiling 12)` line. Idle RSS stays
    hard in every case. The judge rebuilds one check per gate from `perf.json`'s `metrics`
    against `ci/perf`'s own list of gates and limits, so a check's own `pass`, `value`,
    `limit` or `measured` decides nothing. A required gate whose measurement is missing
    fails in every case, is never an advisory and is not a timing breach, with a
    `FAIL missing gate <name>: <why>, so it was not measured` line: its metric absent, null
    or negative, no check for it, or a check saying it was not measured. The judge
    writes `load_case` and `max_load1` (null when unknown) into `perf.json`, marks each
    advisory check, and sets `passed` to its verdict. `ci/perf/judge_test.go` drives the verdict through
    `ci/loadsample.sh -p <fake procdir>` (load1 12 at the first row, 13 only in the
    closing row), and `ci/repocheck` pins that the Jenkinsfile runs the judge after the
    sampled command. No baseline is committed. A run that breaks a CI limit is cured in the
    code or petitioned with the `perf.json` numbers; the limit is not raised. The cases above
    are those of one run alone (`-dir`, `-load`).
    - *The verdict over up to three runs.* The unit calls the judge with every run so far, in
      order (`ci/perf/judge -harness <status> [-final] -run <perf.json>,<samples> [-run ...]`),
      and the judge answers green, red or that another run on another node is needed (exit 4).
      Red needs one gate failing (breached or not measured) in two runs under trusted load; a
      run over the load ceiling or without load samples is no verdict on any gate, idle RSS
      included. A run with nothing wrong is green even over the ceiling, as are two runs within
      it that share no failed gate and three runs that are not red; what failed is then listed
      as advisory with every run's value. Two runs without load samples are red, and so are
      three without a `perf.json` or that measured no gate, since nothing can be judged from
      them. SPEC 14 holds the full rule, and `TestVerdictOverUpToThreeRuns` pins it on the
      fixtures of `ci/perf/testdata/verdict`.
    - *Another run.* On the judge's 4 the whole of Perf (harness, sampler, judge) runs again on
      a node none of its earlier tries used (with no such node online it waits), 3 tries in all,
      an infrastructure retry being one of them. The third try is judged with `-final`: no run
      can follow, so what is not red is green, and runs none of which has load samples or
      measured a gate are red. Run `<n>` keeps `ci-results/perf-run-<n>.json` and
      `load-samples-perf-<n>.txt`; the earlier runs are stashed as `perf-runs`, so a later try
      that is cut off loses none. `perf.json` is the last run's report, `perf-verdict.txt` the
      judge's lines and `perf-harness-rc.txt` the last harness's status. All are archived with
      the build, and the CI summary's `Perf gates` section shows every run's values. A harness
      that failed with every gate measured fails the unit (`FAIL harness: ...`), and a harness
      command ending 125 (`docker run`'s own failure) is no run for the judge: the try is
      retried as `Docker unavailable`. `ci/repocheck/perfstage_test.go` runs the Perf stage
      under Groovy over these cases.
- **Mutation** is gated on `MUTATION`, `MUTATION_FULL` or the nightly of `main`
  and on nothing else: `EXTENDED=true` on another branch runs no mutation.
  - *diff* (`MUTATION=true` in a build that is neither full nor the nightly of
    `main`): only the lines changed since a base
    (`BOARD_MUTATION_DIFF=<base>`), in two units side by side, each bound at 120
    minutes: `Mutation diff`, one unit that runs all the Go packages
    (`ci/mutation.sh`'s lane `go`) on any pool node, and `Mutation diff Stryker` (lane `stryker`) on amd64; then the
    Mutation gate unit, `ci/mutation-merge.sh`, judges both with
    `ci/mutationgate -diff`. The base is the merge base
    with `origin/<CHANGE_TARGET, or main>` (fetched into the workspace first,
    because the multibranch checkout fetches only the built branch), and `HEAD~1`
    on `main` itself, where the merge base would be `HEAD`. A package with no
    mutant passes; one with mutants keeps the 80 efficacy floor; Stryker runs
    only if `web/src/lib` changed (its unit otherwise says `stryker: unchanged`,
    which the gate reports as `not run`; a Stryker unit that left no verdict fails).
  - *full* (`MUTATION_FULL=true`, a nightly of `main` with `MUTATION_MODE=full`,
    the timer's nightly on a Sunday, or a nightly that cannot be incremental): one unit for each lane of
    `mutation_go.lanes` and one for Stryker (`FULL_MUTATION` in the
    Jenkinsfile), each `ci/run.sh ci/mutation.sh
    ci-results/mutation-units/<lane> ci/quality.json <lane>` into its own outdir;
    then the Mutation gate unit, `ci/mutation-merge.sh`, which merges their
    reports into `ci-results/mutation` and judges every package once. The nine Go
    units run on any pool node, the Stryker unit on amd64 (Stryker was not
    measured on a phone). No unit is over **45 recorded minutes**, because a
    phone takes about 1.8 times as long as `int21h-ws`, where the minutes were
    measured: `base` 17.0, `logic` (`checkin`, `leases`) 20.2, `tasks` 33.4,
    `logic-rest` 38.7, `server-ops` 43.3, `server-streams` 19.8, `server-core`
    35.5, `cli` 45.0, `cli-core` 40.4 and Stryker 43.2. A lane over it is cut by
    package (`tasks` was cut out of `logic`). The minutes are the committed table
    `ci/repocheck/testdata/mutation_lane_minutes.json`, measured in #53: a row
    is `ci/mutation.sh`'s covered run plus gremlins' `elapsed_time` in the
    package's archived report, a lane the sum of its packages' rows, Stryker its
    own run; `internal/server#streams` is charged a covered run too, since it is
    a unit of its own. `TestFullMutationUnitsAreBalancedFromTheLaneTable` sums
    the table over `FULL_MUTATION` and fails on a unit over 45 minutes, on a
    package of `mutation_go.packages` (or a part of one) in no unit or in two,
    on a lane in no unit or two, and on a package with no row;
    `TestFullMutationUnitsKeepHeadroomUnderTheirBound` also holds each unit, with
    3.2 minutes of overhead, to 70 % of the 120-minute bound. An EXTENDED build
    re-measures the table.
    Each Go unit runs `nproc / 4` gremlins workers at GOMAXPROCS 2 per worker
    (`BOARD_MUTATION_WORKERS`, `BOARD_MUTATION_TEST_CPU`), so a phone's two
    executors, and the four of `int21h-ws`, run about `nproc` threads in all,
    at `nice 10`; diff mode's one Go unit runs `nproc / 2`. Stryker runs
    `nproc / 2` test processes at `nice 10`
    (`BOARD_MUTATION_STRYKER_CONCURRENCY`, read by `web/stryker.config.mjs` as
    `STRYKER_CONCURRENCY`; Stryker's own default is one per CPU less one).
    Stryker's Vitest config (`web/vitest.mutation.config.ts`) leaves out
    `src/bundle.test.ts`: that test runs a production build, which in a Stryker sandbox
    holds the instrumented `src/lib` and is over the entry-chunk cap by construction.
    The Web UI unit still runs it, and the mutated scope is unchanged.
    Every mutation unit runs under a hard memory cap
    (`ci/run.sh`'s `BOARD_CI_MEMORY`, `docker run --memory --memory-swap`):
    5 GB for a Go unit (`MUTATION_MEMORY` in the Jenkinsfile), which fits an 8 GB
    node, and 12 GB for Stryker's (`STRYKER_MEMORY`), on amd64. A mutant that
    allocates without bound is then OOM-killed inside its unit's cgroup, alone:
    `go test` reports `signal: killed` and exits 1, which gremlins counts as
    KILLED, as it would any failing test. Without the cap a mutated `cli.test` of
    #242 grew to 54 GB and set off the host's global OOM killer, about 20 times
    since 10 Nov 2026. A normal unit stays far below the cap: a probe of
    `internal/cli` with 2 workers peaked near 5.5 GB, nearly all of it page cache
    of gremlins' work copies, which the cgroup reclaims before it kills
    (anonymous memory under 0.5 GB). The Postgres testcontainers a unit starts
    through the docker socket are outside its cgroup. `GOMEMLIMIT` is not set: it
    is a soft limit that makes a runaway collect harder rather than stop.
    `ci/mutation.sh` caps one mutant at about 5 minutes (its header): #233's
    single full unit spent two of its four hours on seven hanging
    `internal/server` mutants. #235 (four units, three of them waiting for the
    three stability units) took 128 minutes in all.
  - *incremental* (the nightly's default): the reference is the last
    successful build of this job whose description says `mutation(full)`. The
    Mutation plan unit copies its archived reports, Stryker report and commit
    (`ci-results/commit.txt`) and runs `ci/mutation-plan.sh`: every unit that
    no change since that commit can reach reuses its report, and the full-mode
    units run only the stale ones, each named on its own in the lane list (a
    unit with nothing stale is skipped). `ci/mutationgate -stale <ref>` decides:
    a unit is stale when a changed file lies in its package's directory (tests
    and testdata included), or is a non-test file of a module package its
    package or its tests import (`go list -deps -test`); a split package's parts
    go stale together. Stryker runs again only when `web/` changed. The gate
    then merges the units' reports with the reused ones
    (`ci-results/mutation-ref`), so every package is judged exactly once by
    this build's thresholds. It runs full instead in the timer's nightly on a
    Sunday, with no reference, when the Mutation plan unit fails (also after it
    made its plan, since the reused reports are then not stashed) or otherwise
    makes no plan (its stage is red and the build is not failed for it), or when a
    shared input changed (`go.mod`, `go.sum`, `ci/Dockerfile`, `ci/run.sh`, `ci/mutation.sh`, or
    `mutation_go`'s packages, scopes or parts). The build's description says
    `mutation(incremental: N run, M reused from #K)`, or `mutation(full)
    [<reason>]` when it fell back.

A red Web UI, lane, shard, Quality, Stability, Perf or mutation unit, or a red
Mutation gate, fails the build; a red Mutation plan does not, and mutation then
runs in full. The other units of the map still finish, and Quality still runs;
Perf does not start after a failure of a lane, a shard, Quality or a Stability
unit, and does after one of mutation alone.

**Allure smoke.** `features/allure_formatter_test.go` is Village Hall's Godog formatter
for Allure 2 (selected by `BOARD_GODOG_ALLURE=<absolute results dir>`, which
`ci/suite.sh` sets for the SQLite leg's `features/` run). `features/allure_formatter_fixture_test.go` runs a fixture
feature through it (a pass with an issue link, a failure with attachments, a skip
and a retried scenario). The unit runs that test with `BOARD_ALLURE_FIXTURE_OUT`
set, then `ci/allure-smoke.sh` runs the pinned Allure CLI over the results and
fails unless the report carries the fixture's steps and its `@gh-61` link.

**Quality and Mutation.** `ci/mutation.sh` writes the reports that `mutation-go`
and `stryker` read, in the mutation units of the map, which run only when
`MUTATION`, `MUTATION_FULL` or the nightly asks for them; the Mutation gate unit
judges them. So the Quality unit passes `--mutation-deferred` as `ci/quality.sh`'s third
argument: those two rows print "deferred to the Mutation unit" instead of
reading reports that cannot exist yet. The Mutation unit's `ci/mutation.sh`
judges the same reports against the same `ci/quality.json` thresholds (efficacy,
break, per-module break, no mutant fails) and fails the build below them.
Without the flag (`ci/run.sh ci/quality.sh`, the local recipe) the rows read
`ci-results/mutation/` and fail when it is missing. Every other gate runs in the
Quality unit on every build.

**The quality report format.** Every gate prints a section `=== <name> gate ===`
(its own human-readable body) that ends in exactly one machine-readable line,
`gate verdict: passed`, `gate verdict: failed` or `gate verdict: deferred`.
`ci/qualitycheck` derives it from the gate's result alone: a deferred gate (the
two mutation rows under `--mutation-deferred`) stays ok, so the exit status is
unchanged, but it is never reported as passed. The CI summary page
(`ci/jenkins-report.sh`) reads that line and nothing else, never a gate's
wording: `passed` is a green badge, `failed` a red one with the section open,
`deferred` a neutral grey one, and a section with no verdict line reads
`failed`. The quality tile reads `passed` when the report has at least one gate
and none failed (a deferred gate is not a failure), `failed` otherwise (an
empty or missing report included), so it agrees with `ci/quality.sh`'s exit
status. A deferred `mutation-go` or `stryker`
section says "not run in this build" when the build has no Mutation unit
results. When it has them (`ci-results/mutation/`, unstashed by the report step)
the section shows that unit's verdict for the gate, from
`ci-results/mutation/unit-verdict.txt` (`mutation-go: passed|failed`,
`stryker: passed|failed|not run`, written by `ci/mutation.sh` next to its
reports), and links to the archived reports.

**The image.** The root `Dockerfile` is multi-stage (the Svelte build, a static
`CGO_ENABLED=0` Go build, then `FROM scratch` with the binary, the CA
certificates, the time zone database embedded in the binary with
`-tags timetzdata`, `/data` and uid 65532), every `FROM` pinned by digest. Both
builder stages are `FROM --platform=$BUILDPLATFORM` and the Go build takes
`GOOS=$TARGETOS GOARCH=$TARGETARCH`, so linux/amd64 and linux/arm64 are built by
cross-compiling on the agent, without emulation: the final stage only `COPY`s.
`ci/image-build.sh` (on the agent, outside `ci/run.sh`: it needs the docker CLI)
does the build, in the Image build lane. The agent's docker has no buildx, so the script copies the buildx
plugin out of a digest-pinned `docker/buildx-bin` image into a throwaway docker
config, starts a digest-pinned `moby/buildkit` container as a `docker-container`
builder (removed on exit), builds both platforms into one OCI layout
(`ci-results/board-image-oci.tar`), builds amd64 again from the builder's cache and
loads it under the name `ci/image-name.sh product` prints (`board:ci`, in a Jenkins build a
tag with the build's id, "Image names on a node"), saves it as `ci-results/board-image.tar`, which the
`trivy-image` and `sbom-image` gates scan, and writes the arm64 image, from the cache too, to
`ci-results/board-image-arm64.tar` (not when `BOARD_IMAGE_TAG` is set). `ci/image-check.sh`, in the Deployed
check lane, then inspects what was built and loads that name from the tar of its node's architecture: `go run ./ci/imagecheck` (through `ci/run.sh`) requires a manifest for
each platform, a non-root user, `/vh` as the entrypoint, the OCI title `Village Hall`,
at most 30 MB of compressed layers, and an ELF `/vh` whose machine is that
platform's (so an arm64 manifest holding the build host's binary fails);
`vh version` runs in the loaded image; the `imagedeploy` test in
`ci/imagecheck` (through `ci/run.sh`, JUnit in `ci-results/junit-image-deployed.xml`)
starts the image the way the deployment does (`serve`, `BOARD_*` variables only, a
read-only root, `tmpfs /tmp`, a non-root uid, no capabilities, OIDC on the mock
provider, `/data` holding a SQLite file at the 0315466 schema) and checks `/healthz`,
the existing `brd_` key, the existing `board_session` cookie and the rows; a container
of it must answer `GET /healthz` with 200. The Image build lane's tar is what the
Quality unit scans with `ci/quality.sh`.

The Release dry run lane runs `ci/release-check.sh` (below, "Release build"), beside
Deployed check: it
builds every release asset at the commit being built and asserts them, and publishes nothing. It builds
no image of its own: the root `Dockerfile` is built once per architecture in the build, by the one
`ci/image-build.sh` of the Image build lane, and the dry run reuses that build's tars, so the image the
release check inspects is the image Deployed check runs.
`ci/repocheck` fails when the final stage is not scratch or
distroless static, has a `RUN`, runs as root or sets no user, lacks the CA
certificates or tzdata, when a builder `FROM` lacks `--platform=$BUILDPLATFORM`, or
when the Go build does not cross-compile. Nothing is pushed: the registry push
belongs to the release job ("Release", below).

**Reports.** `post { always }` publishes the JUnit, Allure and CI summary reports,
declares the README badges, adds the build page summary line, and archives
`ci-results/` (the gremlins reports in `ci-results/mutation/` and the CycloneDX
SBOMs `ci-results/*.cdx.json` included). A fully green `main` build (checked in `post { always }`: `SUCCESS`, so a
failed or aborted build never qualifies) archives `ci-results/release-candidate.json`. `notifyTelegram` runs
last, in `post { cleanup }`; a superseded build sends no notification.

- **Build page summary line** (badge plugin `addSummary`): pass/fail/skip/flaky
  counts and unit coverage, with links to the Allure and CI summary reports.
- **README badges** (`embeddable-build-status`): `build` (the plugin's own),
  `tests`, `coverage` and `quality`, which the Jenkinsfile declares on every
  build ("not run" until the build fills them in), served from
  `https://int21h.mooo.com/jenkins-static/village-hall/ci/main/<id>.svg`. The README
  links each to the `main` job the way deck's do: `build` to `lastCompletedBuild/`,
  `tests` to `lastCompletedBuild/Allure/`, `coverage` and `quality` to
  `lastCompletedBuild/CI_20summary/` (the CI summary report), all under
  `https://jenkins.wisent-owl.ts.net/job/village-hall/job/ci/job/main/`.

**One build of a branch at a time.** Every build takes its branch's turn, the Lockable Resources
lock `village-hall-ci/<job name>` (the pipeline's `lock` option), and holds it until it ends, its
notification sent. A build started while another one of the branch runs, main's nightly (the timer) too, waits for
that one to end, then runs, and aborts nothing. The wait is not part of the outer limit,
which counts from the turn (`turnTaken`).

**A newer push supersedes the older push build.** The older build ends ABORTED. It is a push build
(`supersedable()`: a branch push event or branch indexing, no timer cause, and `EXTENDED`, `MUTATION`
and `MUTATION_FULL` all false) that stops itself: beside each thing it does, its Core phase (the only
phase a push build runs), its report and its notification, it looks every few seconds (at most 15) for
a newer push build of its branch (`untilSuperseded`, `newerPushBuild`), and the watch's `failFast`
interrupts it. Each watch looks once more when the work beside it is done, so the last look is the
build's last step, and a push at any point of the build ends it ABORTED, also after its tests and its
report passed. One that was
waiting for its turn when the newer push came ends ABORTED as soon as it gets the turn, having run
nothing. Nothing else stops a running build: a nightly, a parameterized build and a build started by
hand stop no other build, a push stops neither a nightly nor a parameterized build, and a newer build
that is not a push build stops nothing.
The job does not use `disableConcurrentBuilds`: its `abortPrevious` is set by the running build and
applies to any newer one, so a nightly aborted the push build it should have waited for. Nor the
`milestone` step, which also stops older builds that pass no milestone.

A superseded build ends ABORTED, not FAILURE or NOT_BUILT. The pipeline knows the stop by a newer
push build existing (`isSuperseded`) or by Jenkins' `CancelledCause` ("Superseded by #N", a job that
still carries the old option). Whichever is seen first is remembered for the rest of the build, so a
newer build that can no longer be read later changes nothing. `endStatus` lets it propagate (no
attempt is retried), an attempt it cut short is neither rerun nor judged, no other unit asks for a
further node (`stopSuperseded`), and the watch, the attempt that sees it, or `post { always }`, sets
the result ABORTED (`endSuperseded`; ABORTED is the worst result, so nothing that runs after it lowers
it, and the build's description says "superseded by a newer build of this branch"). Each attempt's
`finally` removes its containers by the attempt id; the superseded build then skips the report and the
notification, so it ends at once and gives up its turn and executors to the newer build, which reports
the branch and notifies. A report takes the Allure history from the newest completed build that is neither ABORTED nor NOT_BUILT
(`historyBuild`), so a superseded build does not break it. The pipeline never reads the
interruption's result: the script sandbox refuses `FlowInterruptedException.getResult`.
`ci/repocheck/supersede_test.go` pins the turn and the ABORTED end against doctored copies, and runs
the Jenkinsfile's own functions and its `cleanup` block under Groovy over who stops whom, and when.

`ci/repocheck/jenkinsfile_test.go` pins all of it: Core, then Perf, with the
map's lanes, the Stability and Mutation branches of the map and Quality after it; the Perf unit (30 minutes a run, after the map, only when its lanes and shards, Quality and all three Stability runs passed, whatever Mutation ended as, on an arm64 node and run again as the judge asks (`perfstage_test.go`), each run's report archived); the job shape (`agent none`, the three
booleanParams, the branch's turn, the outer limit, the
per-attempt container cleanup by exact ID); the nightly lane (cron `17 0 * * *`
on `main` only); the Quality unit; the three Mutation modes (diff: a Go unit and
a Stryker unit over the lines changed since the merge base, `HEAD~1` on `main`,
and the gate over both; full: a mutation unit for each lane of
`mutation_go.lanes` and one for Stryker, and the gate over all of them; incremental: the reference search, the
plan, the selected units and the gate over them and the reused reports) and that
Mutation runs only for `MUTATION`, `MUTATION_FULL` or the nightly of `main`; that the job
never releases; the reports, the badges and `notifyTelegram`. Each property has
a case that feeds the check a copy of the Jenkinsfile with it removed or
altered, so a test fails if it is lost. `ci/repocheck/lintgate_test.go` pins that
Lint is the first lane of the map and runs `ci/lint.sh`, and that a red unit fails the
build.

`ci/repocheck/extendedlane_test.go` runs the `Jenkinsfile`'s own `runStability`
and `runFullMutation`: the three Stability runs are units of their own on the
pool under the 60-minute bound, the third at `-parallel 1`, and neither they nor
the mutation units wait for another. It runs `runDiffMutation` too: the Go
mutation units take any pool node under a cap that fits an 8 GB node, Stryker's is
a unit of its own on amd64; it also runs each unit's command line
against a stub `ci/stability.sh`.

## Release

`Jenkinsfile.release` is the pipeline job `release`, in the same Jenkins folder as the CI job and started by
hand. Its stages are Candidate, Checkout, Version check, Build and Publish (SPEC 12.5). Its parameters are
`VERSION` (`vMAJOR.MINOR.PATCH[-pre]`, required), `CI_BUILD` (a `ci/main` build number, empty for the last
successful one), `DRY_RUN` (default `true`), `REGISTRY` (no default), `IMAGE_NAME` (default `village-hall`), `REGISTRY_USER`, and the two
credential IDs: `REGISTRY_CREDENTIALS_ID` (secret text, that user's registry password) and `GITHUB_CREDENTIALS_ID`
(username/password, the password being the GitHub token).

Candidate copies `ci-results/release-candidate.json` from the folder's `ci/main` job (the path is computed from
the job's own `JOB_NAME`; a build that was not fully green has no candidate, so the copy fails). Checkout checks
the candidate commit out and reads the repository from the remote. Version check refuses a malformed or taken
version. Build runs `ci/release-build.sh`, and Publish runs `ci/release-publish.sh` (below). With `DRY_RUN` true
everything is built and nothing is published. The job is never started by CI, and no file names a host.
`ci/repocheck/jenkinsfile_test.go` fails if the stages, the dry-run default, the derived paths, the parameters
or the single publish step change, or if a hostname appears in the file.

## Release build

`ci/release-build.sh <version> <outdir>` (`<version>` is `vMAJOR.MINOR.PATCH[-pre]`; the revision is
`BOARD_IMAGE_REVISION` or the checked-out commit) writes, at the top of `<outdir>`, the release's assets:
`vh_{linux,darwin}_{amd64,arm64}.tar.gz` (a `vh` at the archive root, built with `CGO_ENABLED=0`,
`-trimpath` and `-tags timetzdata`, the version and revision stamped in through `internal/version`,
name-sorted root-owned entries with the commit's own time), one CycloneDX SBOM per tarball
(`vh_<os>_<arch>.cdx.json`, Trivy `rootfs`), `village-hall-image.cdx.json` (Trivy `image` over the
amd64 image), `install.sh` and `INSTALL-AGENT.md` from the commit, and `checksums.txt`, `<sha256>  <file>`
for every other file at the top. The multi-arch image (linux/amd64 and linux/arm64, built by
`ci/image-build.sh` with `BOARD_IMAGE_NAME=village-hall:<version>` and `BOARD_IMAGE_TAG`, so
`board:ci` is untouched) is `<outdir>/image/board-image-oci.tar`: not an asset, it is what the publish
step pushes. When `BOARD_RELEASE_IMAGE_DIR` names a directory holding the `board-image-oci.tar` and
`board-image.tar` of an image `ci/image-build.sh` already built (the dry run sets it), `ci/release-build.sh`
builds no image: `ci/oci-name.sh` copies that OCI layout adding only the `village-hall:<version>` name to
its `index.json` (every blob and digest stays as built) and the image SBOM scans that `board-image.tar`.

`ci/release-check.sh [dir]` is the dry run, in the Release dry run lane: it needs the
two image tars that `ci/image-build.sh` left in `<dir>` (the lane unstashes them) (and stops, naming that command, when they
are missing) and builds `v0.0.0-dryrun` into `<dir>/release-dryrun` from them, with no second image build
(the image carries the build's version, not `v0.0.0-dryrun`; the `vh` tarballs carry the dry-run version), runs `ci/repocheck`'s `TestReleaseBuild*` tests (build
tag `releasebuild`; they assert the four tarballs, that `checksums.txt` verifies and covers every
asset, that the `vh version` of the linux tarball of the node's architecture prints the version, that every SBOM parses and that the OCI
index lists both platforms) through `ci/run.sh`, writes their JUnit to `<dir>/junit-merged/junit-release-dryrun.xml`,
keeps `<dir>/release-dryrun-checksums.txt` and removes the assets and the `village-hall:v0.0.0-dryrun` tag.

## Release publish

`ci/release-publish.sh <outdir>` publishes what `ci/release-build.sh` wrote. Its environment is `VERSION`,
`CI_BUILD`, `REGISTRY`, `IMAGE_NAME` (default `village-hall`) and `DRY_RUN` (default `true`); `CANDIDATE`
(default `candidate/ci-results/release-candidate.json`), `RELEASE_SHA`, `REPO`, `JENKINS_USER`/`JENKINS_TOKEN`, `CI_BUILD_VERIFIED` (Jenkins sets it: the candidate was copied from a green main build, so the build API is not read),
`REGISTRY_USER`/`REGISTRY_PASSWORD` and gh's `GH_TOKEN` are optional. The seven steps (verify the candidate,
refuse an existing tag or release, create a draft, upload every asset, push the image and put its digest in
the notes, publish, read back `immutable: true`) are in SPEC 15.3. A dry run only reads. The tests are
`ci/repocheck/releasepublish_test.go`, against stub `gh`, `docker` and `curl`; nothing in CI reaches GitHub or a
registry.

## Quality gates

Every SPEC section 15.4 gate is in `ci/quality.json` with `enabled: true` at
its threshold. A gate whose input does not exist yet fails; it never passes.

| key | threshold | state |
|---|---|---|
| `coverage` | 85 total, 80 per package, 50 fixture | runs |
| `crap` | ceiling 8, fixture ceiling 8 | runs |
| `crap_ts` | ceiling 8, no baseline | runs (needs `web-coverage/` from `ci/suite.sh` and `web/node_modules`) |
| `frontend_coverage` | 85 total, 80 per file (statements and lines) | runs (needs `web-coverage/coverage-summary.json` from `ci/suite.sh`) |
| `golangci` | zero findings | runs |
| `govulncheck` | zero reachable | runs |
| `trivy` | HIGH, CRITICAL on the source | runs |
| `trivy_image` | HIGH, CRITICAL on the image | runs (`trivy image --input ci-results/board-image.tar`; fails when the tar, which `ci/image-build.sh` writes, is missing or empty) |
| `mutation_go` | efficacy 80 per package, `internal/domain`, `internal/store` and the Phase 2 application logic (see below), zero mutants fails | runs (fails until `ci/mutation.sh` has written `ci-results/mutation/`; with `--mutation-deferred` the Jenkins Mutation phase judges it) |
| `stryker` | break 80, per module 80, `web/src/lib` | runs (fails until `ci/mutation.sh` has written `ci-results/mutation/stryker/mutation.json`; with `--mutation-deferred` the Jenkins Mutation phase judges it) |
| `sbom_module` | CycloneDX of `go.mod`, non-empty | runs |
| `sbom_frontend` | CycloneDX of `web/package.json` and `web/package-lock.json` (dev dependencies included: all of the frontend's are), non-empty | runs |
| `sbom_image` | CycloneDX, non-empty | runs (from the image tar; fails when it is missing) |
| `openapi_lint`, `openapi_drift` | lint clean, no drift | runs (the same commands `ci/lint.sh` runs; fails when `api/openapi.yaml`, the generated code or `web/node_modules` is missing) |

`ci/quality.sh` exits non-zero when any row fails. Each row that fails for a
missing input names the input in the report.

After `ci/quality.sh`, the Quality unit runs `ci/run.sh ci/goexec.sh ./ci/pkgtime -junit
ci-results/junit-go.xml -budgets ci/pkgtime/budgets.json -load ci-results/load-samples-suite.txt`,
and either failing fails the unit. pkgtime exits 0 when it passes, 3 when it failed on plain budget overruns
under trusted load alone, 1 when a package has no testsuite or the load is unknown (beside
an overrun or not), and 2 for a usage or input error (a flag it does not know, a JUnit or
budgets file it cannot read or parse); `ci/goexec.sh` keeps that status, which `go run`
would make 1. `ci/pkgtime` measures each package in `ci/pkgtime/budgets.json` against the test
time (`<testsuite time>`) the merged Go junit records for it: `internal/server`
at 40 s (raised once, by operator ruling, because the CI node is shared and its load adds about 30%). A package missing from the
junit fails the unit. A `-race` build (nightly, EXTENDED) is held to
`ci/pkgtime/budgets-race.json` instead (`internal/server` at 110 s, R9 e, raised once, by operator
ruling, because the CI node is shared), since the race detector's slowdown is not
the package's.

Whether an overrun fails is judged by the load the package ran under, from
`-load`, the `ci/loadsample.sh` rows of its shard (`load-samples-suite.txt`). `ci/pkgtime`
prints one `load:` line naming the case and the maximum load1 of the rows, against the
ceiling of 12, and the case is one of three:

- **trusted** (no row's load1 over 12): a package over its plain budget fails the check
  (`FAIL <package>: ... under trusted load`, exit 3), because the node was not
  oversubscribed and the time is the package's;
- **untrusted** (some row over 12): each package over its budget prints an
  `advisory: over budget under load <max load1>` line and the check passes, because the time
  is the node's;
- **unknown** (the samples file is missing or has no rows): the `load:` line is
  `load: unknown (max load1 unavailable, no samples, ceiling 12)` and the check fails
  (`FAIL load unknown: ...` naming why, exit 1), because it cannot tell the first two apart.

The `-race` budget is advisory in every case, by operator ruling: the detector's slowdown is
not the package's. An overrun prints an `advisory: over race budget` line (with
`under load <max load1>` when untrusted; the Jenkinsfile passes `-race` for a `-race` build)
and never fails; a missing testsuite and an unknown load still fail. No budget is raised and
the ceiling stays 12. Every other budget is only ever lowered. `ci/pkgtime/main_test.go` drives the six
cases with fixture junit and samples files, asserting in each the one `load:` line naming the
case and the maximum load1, and `ci/repocheck/pkgtime_test.go` pins that the
Quality call passes `-load` with that shard's samples file.
To stay inside it, `internal/server`'s ask-wait tests run with sub-second windows
(`WithAskWaitUnit`, the test hook that shortens a second of `?wait=` in a test rig)
and its answer-cannot-be-stored cases run as parallel subtests. Those windows hold a
slot of `go test -parallel` and no CPU, so the package's `TestMain` gives it two
slots per CPU unless the caller named `-parallel` (`ci/stability.sh` at
`-parallel=1` stays serial). Its Postgres leg
migrates one template database per container and creates each test's database from
it (`CREATE DATABASE ... TEMPLATE`), and its SQLite leg migrates one template file
per test binary and writes each test a copy of it (`migratedSQLiteURL`), so no test
pays 23 migrations of its own: on SQLite those cost ~16 ms, and ~200 ms under
`-race`, where the pure-Go driver is instrumented.

## Pipeline tools and scripts

The Go tools under `ci/` have their own tests, and `ci/run.sh go test -count=1
./ci/...` runs them all:

- `ci/mutation.sh` and `ci/mutationgate`: the Go mutation gate, the command of
  the Jenkins Mutation unit (only with `MUTATION=true`, `MUTATION_FULL=true` or the
  nightly of `main`; a push build of `main` skips it). The
  script runs `gremlins unleash` over each package in `mutation_go.packages`
  (`internal/domain`, `internal/store`, its test helper `internal/store/storetest`, and the application logic Phase 2
  introduced or changed: `internal/asks`, `internal/attention`,
  `internal/audit`, `internal/checkin`, `internal/cursors`, `internal/events`,
  `internal/feed`, `internal/idempotency`, `internal/notes`, `internal/tasks`, `internal/server`,
  `internal/cli`), writes one JSON report per package to
  `ci-results/mutation/` and then runs `mutationgate`, which reads the
  threshold from `ci/quality.json` and fails when
  - a package's efficacy (gremlins' definition, killed over killed plus lived)
    is below `mutation_go.efficacy` (80 %), or
  - a package generated no mutant, or judged none (all not covered or timed
    out): a gate that measured nothing has not passed (`fail_on_no_mutants`),
    or
  - a package's report is missing (the package never ran: its unit was cut or
    failed before gremlins finished it) or is not a gremlins report.

  `ci/mutation.sh` writes each package's report the moment that package
  finishes (to `<report>.json.part`, renamed whole), so a unit cut by its bound
  keeps every finished package's report (the unit's stash carries `ci-results`,
  and the cut-off archive lists `ci-results/mutation/*.json` and
  `ci-results/mutation-units/*/*.json`) and leaves no half-written file for the
  package it was running. The merge gate then judges each finished package on
  its efficacy and names only the unfinished ones as missing (`the package
  never ran`), not as unreadable.

  Diff mode (`BOARD_MUTATION_DIFF=<commit>`, read before the `BOARD_*` scrub;
  `ci/mutationgate -diff <commit>`) mutates only the lines changed since the
  merge base with that commit: units with no measured file changed are not run
  and pass, gremlins gets `--diff` (through a `git` shim that adds
  `--relative=<package dir>`, because gremlins 0.6.0 compares root-relative
  diff paths with package-relative file names and would skip every mutant),
  and a unit with no mutant or no judged mutant passes while one with mutants
  keeps the 80 % floor. Stryker runs only if `web/src/lib` changed.
  `BOARD_MUTATION_WORKERS` sets gremlins' workers and `BOARD_MUTATION_TEST_CPU`
  each worker's GOMAXPROCS (gremlins' own `--test-cpu` passes `-cpu N` as one
  argument, which fails every test run and counts every mutant killed).

  `internal/server`, `internal/cli` and `internal/tasks` hold older Phase 1
  code beside Phase 2's, and a gremlins run of a package re-runs that
  package's whole test suite for every mutant, so each is narrowed to the
  files Phase 2 introduced or changed, listed under `mutation_go.scopes` in
  `ci/quality.json` (a listed file is mutated whole, its older lines
  included). `mutation_go.phase_base` is the commit Phase 2 started from:
  `ci/mutationgate -unmeasured` runs `git diff` against it and prints every
  non-test `.go` file under `internal/` or `cmd/` changed since then that no
  unit measures (generated files, marked `Code generated ... DO NOT EDIT.`,
  are left out), exiting 1 if there is one, and a test of the shipped config
  requires none, so a Phase 2 file left out of the scope fails that test.
  `ci/mutationgate -excludes <pkg>`
  prints one `--exclude-files` regexp per other non-test file, and
  `ci/mutation.sh` passes them to gremlins (a scoped file that does not exist
  fails). A gremlins run of `internal/server` re-runs a large suite for every
  mutant, so `mutation_go.parts` splits its scope into three disjoint
  parts (`ops`, `streams` and `core`), and `internal/cli`'s into two (`views`
  and `core`), each set together exactly its scope, which `ci/mutationgate`
  checks: each part is a unit `internal/server#ops` that gremlins runs with
  every file outside the part excluded, with its own report
  (`internal-server-ops.json`) and its own judgement against the same floor.
  `mutation_go.lanes` partitions the packages' units into lanes (a unit in no
  lane, or two, fails `ci/mutationgate`). Jenkins' full mode runs one unit per
  lane and one for Stryker; a list may also name single units
  (`internal/server#core`), which is how incremental mode runs only the stale
  ones (`ci/mutationgate -stale <ref>` lists them, exit 3 when every unit must
  run). A lane is also the way to run part of it by hand:
  `ci/mutation.sh [outdir [config [lane]]]` runs one lane or a comma-separated list
  of them (default `all`, every package and Stryker; `go` is every package
  without Stryker and `stryker` is Stryker alone) and `ci/mutationgate -lane` judges only that lane's
  reports; every lane writes into `ci-results/mutation/`, where `ci/quality.sh`
  judges them all. gremlins takes a
  package's per-mutant bound from the time of its covered `go test` run, which
  go's test cache can answer in milliseconds, so `ci/mutation.sh` runs with
  `GOFLAGS=-count=1`: the covered run is a real run, and `--timeout-coefficient
  60` multiplies the suite's real duration (without it every `internal/server`
  and `internal/cli` mutant timed out unjudged). The efficacy floor, `--timeout-coefficient 60` and the worker count
  (`nproc / 4` workers at GOMAXPROCS 2 per full-mode unit and `nproc / 2` in diff mode's Go unit in Jenkins) apply to every package alike; nothing is raised for the
  scoped ones. `ci/qualitycheck` reports a scope narrowed against the base as a
  loosening, like a dropped package.
  Counts come from the per-mutation statuses, since gremlins' summary fields
  omit timed-out and not-covered mutants. The script passes
  `--timeout-coefficient 60`: with a warm build cache gremlins' default bound
  timed out every `internal/store` mutant. `ci/quality.sh` evaluates the same
  reports as its `mutation-go` gate and fails when `ci-results/mutation/` is
  absent. Run it with `ci/run.sh ci/mutation.sh`, which is also the Jenkinsfile
  Mutation unit's command (see "The Jenkinsfile").
- The frontend gates (`ci/qualitycheck/frontend.go`, tests in `frontend_test.go`
  and in `web/scripts/*/*.test.ts`, which Vitest runs):
  - `web/scripts/crap/` scores every function of `web/src` (`*.ts`, tests
    excluded) as ESLint complexity against the Vitest v8 coverage in
    `coverage-final.json` and fails above `crap_ts.ceiling` (8), which the
    script reads from `ci/quality.json`. There is no baseline and no exemption
    list. Logic that a Svelte component needs belongs in a `src/lib` module,
    where it is scored, covered and mutated. Run it by hand with
    `ci/run.sh sh -c 'cd web && npm run test && npm run crap'`.
  - `frontend_coverage`: `coverage-summary.json` must show statements and lines
    at or above `total_floor` (85) over the frontend and `file_floor` (80) for
    every file; a summary that lists no file fails. Vitest measures
    `src/lib/**/*.ts` only (`web/vitest.config.ts`).
  - `stryker`: `ci/mutation.sh` also runs `npm run mutation` in `web/`
    (`web/stryker.config.mjs`: `src/lib`, `thresholds.break` 80). Stryker's own
    break judges the whole run; `web/scripts/mutation/` also fails any one module
    below `stryker.module_break` (80) and checks that the config's break and path
    equal `ci/quality.json`'s. The report is copied to
    `ci-results/mutation/stryker/mutation.json`, which `ci/quality.sh` judges.
    `web/scripts/mutation/vitestFileRunner.mjs` (from s3-browser) narrows a mutant
    run to the covering test files, not to the covering test names.
- `ci/covgate`: coverage floors from `ci/quality.json` (total, per package,
  fixture) over the merged profile. A package with no statements is named by
  exact path in `zeroStatementPackages`; a stale or missing entry fails.
- `ci/crapgate`: CRAP score (cyclomatic complexity against coverage) per
  function against the ceiling in `ci/quality.json`. There is no baseline file.
- `ci/legcompare`: compares per-leg JUnit and lists the scenarios that are
  green on one database leg and red on another (exit 1).
- `ci/pkgtime`: judges a package whose test time in `ci-results/junit-go.xml` is over
  its budget in `ci/pkgtime/budgets.json` by the load of the shard that ran it (`-load
  ci-results/load-samples-suite.txt`): it fails under trusted load (no row's load1 over 12),
  reports an advisory line under untrusted load, and fails when the load is unknown (no samples
  file or no rows). The `-race` budget is advisory in every case. It also fails when the
  package has no testsuite there (Quality runs it after `ci/quality.sh`). It exits 3 for
  trusted overruns alone, 1 for a missing testsuite or an unknown load, and 2 for a usage
  or input error.
- `ci/perf/judge`: decides the Perf unit's exit status after the unit's sampler has exited,
  from a run's `perf.json` and load samples: the latency and throughput gates
  fail under trusted load, are an advisory line under untrusted load and fail when the load is
  unknown; idle RSS and a gate that was not measured fail in every case. It records the case,
  the maximum load1 and `timing_breach` (failed under trusted load on latency or throughput
  breaches alone) in `perf.json`, and exits 3 for that failure alone once `perf.json` is
  written back, 1 for any other failure (a `perf.json` it cannot read or write back among
  them) and 2 for a usage error (a flag it does not know, an argument). With `-run` (once per
  run, up to three, not beside `-dir` or `-load`) it judges the runs together instead: exit 0
  green, 1 red (3 when red on latency and throughput breaches alone), 4 another run needed; it
  writes each readable `perf.json` back, the last one with the verdict's `passed` and
  `timing_breach`. Beside `-run`, `-final` says no run can follow (the answer is green or red)
  and `-harness <status>` gives the last harness's exit status (non-zero with every gate
  measured is 1).
- `ci/goexec.sh <package> [args]`: `go run` that keeps the program's exit status (it builds
  the package into a temporary directory and runs it); the Jenkinsfile runs `ci/pkgtime` and
  `ci/perf/judge` through it, so their status 3 reaches the unit's outcome.
- `ci/cause.sh`: derives the causes (`test`, `gate`, `infrastructure`, `timeout`, in that order, joined by `, `) for a failed
  build from `ci-results/distributed/timing.md`, the units' records and `leg-divergence.txt`, and with `--failures` lists what
  failed and why, with a POSIX shell, `grep` and `awk` alone; the report step runs it through `ci/summary.sh --cause` on the
  agent, without Docker, and appends the line to the build description.
- `ci/qualitycheck`: the single quality-gate runner behind `ci/quality.sh`. It
  runs whichever gates `ci/quality.json` switches on (every row of the table
  above) and fails if a threshold is loosened against the
  merge-base copy of the file. A table-driven test (`completeness_test.go`)
  holds the real file to SPEC section 15.4 and proves that removing,
  disabling or loosening any gate is noticed.
- `ci/flakygate.sh` (tested by `ci/repocheck/flakygate_test.go`): the build
  failure on a leg divergence; a flaky list fails nothing.
- `ci/attempt-class.sh`, `ci/node-label.sh` (tested by
  `ci/repocheck/attemptclass_test.go`) and `ci/unit-step.sh` (tested by
  `ci/repocheck/wrapper_test.go`): what the node wrapper asks about a try.
- `ci/attempt-id.sh` (tested by `ci/repocheck/attemptid_test.go`): the cleanup id
  of a unit attempt, unique per job, build, unit and attempt.
- `ci/loadsample.sh` (tested by `ci/repocheck/loadsample_test.go`): the per-minute
  load average, CPU busy and iowait samples of the budgeted package's shard and of Perf
  (`load-samples-suite.txt`, `load-samples-perf-<n>.txt`), and the runnable threads by
  process name and cgroup beside them (`*-procs.txt`).
- `ci/junit2allure`, `ci/junitflaky`, `ci/allureverify`: JUnit to Allure
  conversion, the flaky-test list, and the check that the Allure report keeps
  the Godog steps and issue links.
- `ci/suitecheck`: probes of `ci/suite.sh` against small fixture modules (the
  `BOARD_*` scrub, merged coverage, no retries, timeouts, Allure results).
- `ci/lintcheck`: probes of `ci/lint.sh` (stubbed tools: every stage runs in
  order and a failing stage stops the rest) and of the golangci-lint config, plus
  one fixture per added checker (`fixtures_test.go`): ESLint, svelte-check, tsc,
  shellcheck, the OpenAPI lint and the generated-code drift check each pass on an
  unmodified copy of the tree and fail on one planted violation. They run the
  real tools, so they need `web/node_modules` (the test runs `npm ci` itself on a
  fresh checkout).
- `ci/repocheck`: repository probes. Besides the Dockerfile digest and
  `ci/run.sh` argv checks above, it asserts that go.mod carries a
  `toolchain go1.N.P` line naming a patched release no older than the `go`
  directive (`toolchain_test.go`), and that golangci-lint is one shared
  invocation switched on in `ci/quality.json`, while gofmt, `go vet` and
  `go mod tidy` run only in `ci/lint.sh` and in no other CI script or pipeline
  file (`lintgate_test.go`).

Scripts, each run through `ci/run.sh` unless noted:

- `ci/suite.sh`: `BOARD_CI_PLAYWRIGHT` selects the parts that run (`with`, the
  default: everything; `skip`: all but Playwright; `only`:
  the web build and Playwright; anything else is refused; the pipeline runs shards, not this script);
  `ci/suitecheck/playwrightmode_test.go` runs the real script in each mode.
  `go test -count=1 ./...` through gotestsum in two passes
  (every package but `features/TestFeatures`, then `TestFeatures`). The first pass
  runs `-p=2`, two packages at once (`unit_package_parallelism`, set once in the
  script and documented in its header: 2 or 3, never more; each package that needs
  a Postgres has one container for all its tests, so the pass holds at most two);
  the `TestFeatures` pass, and `ci/stability.sh`, stay at `-p=1`.
  `ci/suitecheck/unitparallel_test.go` pins the one source, the limit of 3 (it
  fails on a doctored 4) and the features pass at 1. The script
  repeats nothing: Vitest, Playwright, the Go package matrix and `features/TestFeatures`
  (once per database leg) each run once, with no repeat, no `gotestsum
  --rerun-fails` and no per-scenario Godog rerun, and a failure in any of the four
  makes the script exit non-zero. It writes no flaky list. (Playwright's own one
  retry of a failed test, `retries: 1` in its config, happens inside that single run;
  see the Playwright section below.) A diagnostic rerun of
  failed tests, if one is ever added, must write under the results directory and
  never change the exit status. `ci/suitecheck/noretry_test.go` pins each of the
  four points by running the real script against a fixture whose test fails on its
  first run, and fails against the version of the script before they were removed
  (`SUITECHECK_SUITE_SH` points the package at another copy of the script). It
  unsets every `BOARD_*`
  variable after reading its own `BOARD_CI_*` settings. It empties the unit and
  feature coverage-data directories first, so a run into a results directory
  used before never merges stale counters. `BOARD_CI_OUT` or a
  positional argument names the results directory.
  The feature passes get `GOCOVERDIR` and `BOARD_FEATURES_COVERMODE` (the unit
  pass's mode, `atomic` under `-race`): the Godog harness then builds the real
  `vh` binary with `-cover -covermode=<mode>` (`features/harness_test.go`), and
  stops a scenario's server with SIGTERM so its counters are flushed. The suite
  merges those counters with the unit pass's into `coverage-merged.out`. A
  database leg whose log shows scenarios ran but that left no non-empty counter
  file in the feature coverage directory fails the suite and is named, as does a
  run whose feature profile has no blocks; a unit-only merged profile is never
  accepted. The harness builds that binary with `-tags vhfeatures` as well,
  with or without coverage: it swaps in `internal/cli/pollsecond_features.go`,
  so a scenario can set `BOARD_FEATURES_POLL_SECOND` (a Go duration under a
  second) and a `--poll 1s` deadline passes in that time; the image and the
  release never carry the tag. `features/coverage_test.go` pins the build line, the emitted
  counters and the server flush; `ci/suitecheck` probes the suite's refusal per leg.
  When `web/package.json` exists it first runs `npm ci` and `npm run build` in
  `web/` (the build lands in `internal/webui/dist`, so the Go passes embed the
  real UI rather than the placeholder page; on Jenkins the Web UI unit's stashed
  build, found by its marker, replaces the build and only `npm ci` runs for
  Vitest), then `npm run test` (Vitest with
  `@vitest/coverage-v8`), writing `junit-vitest.xml`, `web-coverage/` and
  `vitest.log` into the results directory. Vitest runs once, and a failure fails
  the suite. `ci/suitecheck/vitest_test.go` pins the files and `noretry_test.go`
  the single run.
  It then starts Playwright (`e2e/`, after `npm ci` there) in the background, beside
  the Go passes and the Godog passes, which share nothing with it (each Playwright worker has a free
  port and a SQLite store of its own); the script waits for it before it merges the
  JUnit files, replays its messages to stderr and fails the suite on its failure. On
  Jenkins that is not how it runs: the spec files are the plan's `e2e` shards (`ci/shard.sh`). The config retries a failed test once
  (`retries: 1`, operator ruling of 7 Dec 2026, after nightly builds #7, #10 and #11 each
  failed on a different test that timed out on a loaded node): a test that passes on its
  retry passes the run and is reported flaky (the junit reporter's `includeRetries` keeps
  its failed attempt as a `<flakyFailure>`, which `ci/summary.sh` counts in the flaky row
  and lists by name; it writes no `flaky-*.txt`, so `ci/flakygate.sh` does not fail the
  build), and a test that fails both attempts fails the run. The partial JUnit reporter
  writes each test once, from its last attempt. The config starts no server: it has no `webServer`, `globalSetup` or
  `globalTeardown`. Only `GET /healthz` is open.
  Each Playwright worker starts a board server of its own (`e2e/worker-server.ts`
  runs `e2e/serve.sh` in a directory of the worker's own) before its first test:
  its own port (`freePort` draws it outside the kernel's ephemeral range, below it
  from 10000 when there is room, else above it, checks it free and claims it with a
  directory under the run's, so no other worker draws it, where a `listen(0)` port
  could be taken by an outgoing connection before `serve.sh` binds it;
  `e2e/worker-port.spec.ts` pins that), work directory (binary and SQLite store) and API key, minted with
  `vh admin keys create` at test time (no key is committed), stopped after its
  last test. These are worker-scoped fixtures of the `test` exported by
  `e2e/fixtures.ts`: a spec reaches its worker's server through `baseURL`, and its
  key and store through `process.env.E2E_API_KEY` and `E2E_WORK`, which the fixture
  sets in that worker's own process; `e2e/store.ts` therefore writes to the calling
  worker's store. Every `e2e/*.spec.ts` imports `test` from `fixtures.ts`, never from
  `@playwright/test` (`TestE2ESpecsTakeTestFromFixtures` in `ci/suitecheck` fails
  otherwise; `SUITECHECK_E2E_DIR` points it at another e2e directory).
  `keyedTest` (smoke, swagger) also sends the key and a `Board-Actor` header on every
  request. `e2e/worker-isolation.spec.ts` seeds a task through each of two workers
  and asks the other worker's server for it; the project `worker-isolation` runs
  it alone, first, so that two workers are alive together. Playwright never shares a
  worker between projects, so each project's workers have servers and stores of
  their own, and that groups the rest: the `lists` project holds `a11y.spec.ts`,
  `dialogs.spec.ts` (it Tabs to a button below the Initiatives list, 150 presses at
  most), `shell.spec.ts`, the `timeline*.spec.ts` specs and `wide.spec.ts`, whose
  cost follows the size of their store (an unfiltered Timeline or Initiatives list,
  a Tab walk past it), so what the other specs add never lengthens it; `chromium`
  holds every other spec. It is store isolation, not an order: no project waits for
  another except on `worker-isolation`, and the specs run in any order.
  `a11y.spec.ts` seeds its board once per worker (a `beforeAll`), loads one page per
  test, runs axe's full rule set in the light pass and colour contrast only
  (`color-contrast` and `link-in-text-block`) in the dark pass (R9 g);
  `TestA11ySpecRunsFullSetLightAndColourRulesDark` in `ci/suitecheck` pins it.
  `sameorigin.spec.ts` seeds in a `beforeAll`, runs its per-view loop at the desktop
  viewport only and waits for explicit readiness (a ready locator, then the recorded
  request list reading the same on two consecutive polls, `e2e/settle.ts`); no `e2e/*.ts` file
  waits for `networkidle` (`TestNoE2EFileWaitsForNetworkIdle` in `ci/suitecheck`, R9 h).
  Only `a11y.spec.ts` scans whole pages with axe; every other spec scopes each of its scans, light and
  dark, to the component under test with `.include(...)`, no rule disabled and no scan removed
  (`TestFeatureSpecAxeScansAreScopedToTheComponent` in `ci/suitecheck`, R9 k). `e2e/run-dir-reporter.ts` removes the run's directory
  of worker directories when the run ends.
  Logic and layout viewports (R9 i): `e2e/viewports.ts` exports `logicViewports` (desktop
  only) and `layoutViewports` (phone and desktop). A spec with no viewport-dependent
  assertion (no branch on the viewport, no phone-only locator, no tap, no width, scroll or
  position measurement, no axe scan) takes its viewports from `logicViewports` and so runs
  at the desktop width only; a spec that checks layout or touch behaviour keeps its phone
  variant (shell, dialogs, touch, density, overflow, timeline-phone, wide, a11y, keys,
  initiatives, history_restore, task_page, tasks-view, needs-me, timeline, timeline-active
  and timeline-rows among them). `wide.spec.ts` measures the R13 caps at 2560 and 3440 px
  and takes the shared `phone` from `e2e/viewports.ts` for its phone variant, which checks
  that below the cap each view and the Timeline frame take the whole main column and a long
  description stays within 75ch and the column. Every phone-dropped spec still runs each
  test it had at desktop. `TestPhoneDroppedSpecsUseLogicViewports` in `ci/suitecheck`
  (`viewports_test.go`) holds the explicit list of phone-dropped specs: each imports
  `logicViewports`, declares no viewport list of its own and contains none of those
  patterns; any other file that uses `logicViewports` fails it. Each spec that must keep its
  phone variant must also run at the phone viewport: it imports `phone` or
  `layoutViewports` from `e2e/viewports.ts`, or declares a 390 px wide viewport
  (`TestKeptSpecsRunAtThePhone`).
  Overflow viewports (R9 j): `e2e/overflow.spec.ts` runs one viewport per distinct layout,
  390, 768 and 1440 px for every state and 1024 px (`nowOnly`) for the states whose hash is
  `#/now`; the wide block (2560, 3440) is unchanged. `TestOverflowViewportsCoverEveryCSSBreakpoint`
  in `ci/suitecheck` (`overflowviewports_test.go`) reads every `min-width`/`max-width` px value
  of a media query under `web/src` and fails on a band with no every-state viewport, a
  breakpoint no viewport sits on, or a spec that does not gate its Now-only viewport.
  Playwright runs once and
  the script does not repeat a failed run: a failure fails the suite.
  `junit-playwright.xml` and the Allure, trace and partial JUnit output (`playwright/`)
  land in the results directory (the config has no `html` and no `json` reporter: nothing reads `playwright-report/` or `results.json`), and `ci/summary.sh` counts the JUnit files.
  `ci/suitecheck/reporters_test.go` fails on a config that re-adds an `html` or `json` reporter (or drops one CI reads) and on a `ci/Dockerfile` that installs firefox or webkit.
  `ci/suitecheck/playwright_test.go` pins this: it fails if `retries` is not the literal 1
  or the junit reporter drops `includeRetries: true`, if
  the config brings back a `webServer`, `globalSetup`, `globalTeardown` or
  `sh serve.sh`, or if the worker-scoped server fixture is dropped.
  `e2e/serve.sh`, which `e2e/worker-server.ts` runs once per worker, also builds and starts `cmd/fake-oidc` (the mock OIDC provider,
  test-only, signing in `operator@example.test`) and starts the binary with browser
  login against it (`BOARD_OIDC_*`, `BOARD_PUBLIC_URL`; the client secret is made
  up per run). `e2e/login.spec.ts` uses `test`, not `keyedTest`: it sends no key,
  the session cookie is its only credential.
  `serve.sh` builds the UI only when `internal/webui/dist` is missing, so after
  changing `web/` locally run `npm run build` there first (the suite always does).
  One spec: `ci/run.sh sh -c 'cd e2e && npx playwright test smoke.spec.ts'`.
- `ci/quality.sh`: scrubs `BOARD_*` and runs `ci/qualitycheck` over
  `ci/quality.json` and the suite's merged coverage profile.
  **CRAP ceiling 8**, for product code and for fixtures alike; coverage floors
  are 85 % total, 80 % per package and 50 % per fixture. No gate may be
  switched off or loosened: `ci/qualitycheck` fails on a change that does.
  There is no baseline or exemption file. The CycloneDX files the SBOM gates
  write go into the results directory.
- `ci/lint.sh`: fail-fast, in this order: gofmt, `go vet`, `go mod tidy` drift,
  `ci/golangci.sh` (the golangci-lint invocation `ci/quality.sh` shares,
  configured by `.golangci.yml`; a `//nolint` must name its linter and give a
  reason), shellcheck over `git ls-files '*.sh'` (no ignore list), then, from
  `web/` (`npm ci` runs first when `web/node_modules` is missing), ESLint
  (`web/eslint.config.mjs`, `--max-warnings 0`), `svelte-check
  --fail-on-warnings`, `tsc --noEmit`, the Redocly lint of `api/openapi.yaml`
  (`web/redocly.yaml`: `recommended-strict`, every finding is an error, plus
  `operationId`, summary, description, licence and tag-description rules; the
  one rule left off is `operation-4xx-response`, because `GET /healthz` has no
  failing client path) and `ci/openapi-drift.sh`. Last comes `go run ./ci/installcheck` (R9): it parses `install.sh` and
  `INSTALL-AGENT.md` (the shared-facts list at the top of the guide) and fails when they disagree on the
  asset name pattern, the OS list, the arch list, the checksum file name, the default install directory
  or the set of `VH_*` variable names; its fixture pairs live in `ci/installcheck/testdata`.
- `ci/openapi-gen.sh` writes the generated code from `api/openapi.yaml`:
  `internal/server/openapi.gen.go` (oapi-codegen in `std-http,strict-server,models`
  mode, pinned by go.mod's `tool` directive, so no image change) and `web/src/lib/api/schema.d.ts`
  (openapi-typescript, pinned by `web/package-lock.json`; its `typescript` peer
  range is overridden in `web/package.json` because it predates TypeScript 6).
  `.golangci.yml` lints generated Go like any other file, so the script
  rewrites the two kinds of line oapi-codegen emits that errcheck,
  staticcheck and gosec reject (an unchecked `Close`, a
  `Write([]byte(fmt.Sprint(...)))`) and fails when the generator stops emitting
  one, so a generator upgrade cannot leave a stale rewrite behind. It makes a
  third rewrite for the CRAP gate (ceiling 8, generated code scored like any
  other): the six-line block oapi-codegen repeats for every query parameter
  that cannot be bound becomes one call of `bindFailed` in
  `internal/server/params.go` (the same two answers), and the now unused
  `errors` import is dropped. A fourth rewrite folds each run of those calls
  into `bind.check(name, runtime.Bind...)` on a `queryBinder`
  (`internal/server/params.go`) that answers only the first failure, closed by
  one `if bind.failed { return }`, so an operation with nine filters
  (`listEvents`) has the complexity of one branch and stays under the ceiling.
  `ci/openapi-drift.sh` regenerates both into a scratch directory and fails when
  either checked-in file differs or is missing. Run
  `ci/run.sh ci/openapi-gen.sh` after every edit of the document and commit the
  result. `web/src/lib/api` is excluded from Vitest coverage and Stryker: it is
  generated type declarations with no statements.
- `ci/image-build.sh [tar]`: builds the root `Dockerfile` for linux/amd64 and
  linux/arm64 (cross-compiled, no emulation, nothing pushed), loads amd64 as
  `board:ci` (in a Jenkins build as the build's own tag, removed at the end) and writes `ci-results/board-image.tar`,
  `ci-results/board-image-arm64.tar` and `ci-results/board-image-oci.tar` (the Jenkins Image build lane; on the agent). It passes the
  image's `VERSION` and `REVISION` build args (`BOARD_IMAGE_VERSION`, `BOARD_IMAGE_REVISION`, set by
  the Jenkinsfile to the commit's tag or short sha and the full commit), which the binary reports in
  `vh version` and `GET /api/v1/meta`.
- `ci/race-probe.sh`: exit 1 when a binary built with `-race` cannot run on this node's kernel
  ("The node wrapper"); every other outcome is exit 0, and the unit's tests decide.
- `ci/image-check.sh [dir]`: loads `<dir>/board-image.tar` on amd64 and
  `<dir>/board-image-arm64.tar` on arm64, then runs `ci/imagecheck`
  over the OCI layout, `vh version`, the deployed-configuration test and a `/healthz`
  probe against that image (the Jenkins Deployed check lane).
- `ci/release-build.sh <version> <outdir>`: builds the release assets of SPEC 12.5 into
  `<outdir>` (inside the checkout; on the agent, outside `ci/run.sh`) and pushes, uploads and tags
  nothing; see "Release build" below. `ci/release-check.sh [dir]` is its dry run: it reuses the Image
  build lane's image tars (`BOARD_RELEASE_IMAGE_DIR`, `ci/oci-name.sh`) and builds no image.
  `ci/repocheck/imagebuildonce_test.go` runs the scripts against stub `docker`, `go`, `trivy` and `ci/run.sh` and counts the
  `ci/image-build.sh` calls: none in the dry run, one in a release.
- `ci/imagecheck`: the Go tool that reads the OCI layout (both manifests, user,
  entrypoint, title, compressed size, the ELF machine of `/vh`); its `imagedeploy`
  test (`deployed_test.go`) starts the loaded image as the deployment does.
- `ci/stability.sh`: the suite N times, each run labelled by the exit status of
  `go test` itself.
- On the Jenkins agent, outside `ci/run.sh`: `ci/jenkins-image.sh` (pulls or builds
  the toolchain image and fixes the cache volume's owner; `ci/image-tag.sh` names the tag and
  `ci/image-name.sh` the images a node holds), `ci/image-publish.sh`
  (publishes that image; `ci/registry-env.sh` is the registry login the two share), `ci/allure-report.sh`
  (pinned, checksum-verified Allure CLI), `ci/allure-smoke.sh`,
  `ci/jenkins-report.sh` and `ci/summary.sh` (the Allure report and CI summary
  pages).

## Known differences from deck

The `ci/` tools and scripts are carried from deck (`DECK_*` renamed to
`BOARD_*`, deck's module, image, volume and label names renamed to this repository's).
Every test in deck's copies of `ci/covgate`, `ci/crapgate`, `ci/qualitycheck`,
`ci/junit2allure`, `ci/junitflaky`, `ci/allureverify`, `ci/suitecheck`,
`ci/lintcheck` and `ci/repocheck` is carried, adapted to Village Hall's tree (CRAP
ceiling 8 instead of 10, the zero-statement list naming `features/`), except:

- **tmux-only tests.** Village Hall has no TUI: `ci/tmuxguard/`, `ci/tmux-guard.sh`
  and the `tmux.version` assertion in deck's `ci/suitecheck/allure_test.go`
  are not carried: this repository has no such directory or script.
- **Install tests, rewritten for Village Hall.** deck's `ci/repocheck/installcheck_test.go`
  and `TestInstallScriptCurlIsHTTPSOnlyAndStatesItsChecksumLimit` are not carried as
  they were (no file of that name is here): `ci/repocheck/install_test.go` runs `sh install.sh` against an httptest
  release server with a fake `uname`, covers SPEC §8.5's immutability check (not
  deck's checksum-only one) and fails any `curl` call without `--proto =https`.
  They run in a `go` shard of the Core phase, like every `ci/repocheck` test.
  `vh update` is tested the same way: `internal/update` and `features/cli_update.feature` point
  `VH_API_URL` and `VH_DOWNLOAD_URL` at a loopback stub release server. The installer and the
  updater download anonymously over HTTPS (the repository is public); no test and no CI step calls
  the real GitHub release API.
- **Jenkinsfile tests, carried here.** deck's `ci/repocheck/jenkinsfile_test.go`
  and its `TestLintJobRunsGolangciLintBeforeTheSuite` (deck's
  `ci/repocheck/lintgate_test.go`, here `TestLintUnitRunsGolangciLintBeforeLaterPhases`)
  are carried against Village Hall's `Jenkinsfile`, renamed (`DECK_*` to `BOARD_*`, the
  `deck/` jobs to `board/`) and rewritten for its three phases (Core, Stability,
  Mutation) and parallel units. Village Hall's pipeline adds Mutation and the image
  build, and drops the tmux-only parts. deck's release
  assertion, `TestJenkinsfileReleasePublishesTheCandidate`, is carried for Village Hall's
  `Jenkinsfile.release` under the same name: it asserts the five stages in order, the
  `DRY_RUN` default, the CI job path derived from the folder of `JOB_NAME`, the repository read
  from the checkout's remote, the `REGISTRY`, `IMAGE_NAME` and two credential-ID parameters, no hostname
  anywhere in the file, and that Publish's only shell step is `ci/release-publish.sh`, with planted violations
  that each must be reported.
