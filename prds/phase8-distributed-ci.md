# Phase 8: CI spread over the whole worker pool, and red only for a real problem

## What the operator gets

1. **A push build runs as many small shards on every worker of the pool**, the arm64 phones and the amd64 laptop
   node alike, instead of a few long units on one node (R1 to R4).
2. **Every piece of work is time bound**, counted from when it starts running, never while it queues (R5).
3. **Every piece of work is retried on another node** when a node, a wait or a time limit lets it down, with a capped
   number of tries (R5, R6).
4. **A busy fleet makes a build slower, never red** (R5 to R8).
5. **Green means success; red means a real problem.** A test that failed once and passed elsewhere is listed, not
   punished (R6, R7).

This is the whole of Phase 8. No product behaviour changes. `docs/ci.md` and `SPEC.md` §15 describe CI; where they
disagree with this PRD, **this PRD wins** and they are corrected in the same commit as the behaviour (R10).

### Decisions already made by the operator (do not re-litigate)

- CI work is spread over the phones and the laptop nodes, each piece time bound, retryable and tolerant of a busy
  fleet and of other builds running at the same time.
- A small share of tests passing on a retry is acceptable: that is what a retry is for. A green build is success. A
  red build must point at a real problem.
- Earlier rulings this replaces: "every unit runs on the one amd64 node", "a unit that runs out its time bound is
  never retried", and "a non-empty flaky list fails the build".

### Decisions made in this PRD

- **Many small tasks, few slots.** The plan has more shards than the pool has executors, and the Jenkins queue hands
  the next shard to whichever node frees up. That is how load follows the online and free nodes. The pipeline does
  not count nodes, reserve them or wait for an idle one.
- **A failed test gets one second opinion.** The failed tests alone run once more on a different node. Failing there
  too is red. Passing there is green and listed (R6).
- **Whole modules move, except where one is too big.** A shard holds whole Go packages, feature files or spec files. A
  file whose recorded time is above the target is split by test (`a11y.spec.ts` and `overflow.spec.ts` today).
- **Stability and Go mutation move to the pool.** Measured on both, they give the same verdicts on a phone (see
  "Measured on both kinds of node"). Each Stability run and each Go mutation lane is a unit of its own (R4).
- **Pinned to amd64:** the image build and its two checks, which run the amd64 `vh`; and Stryker, which was not
  measured on a phone. They stay bounded and retried under R5.
- **Perf moves to the phones, with limits of its own (operator's decision).** The laptop node's load is nearly always
  over the trusted ceiling, so a breach there is only an advisory line. Phones stay under it, and production runs on
  the same class of phone (R12).

## Context the run needs

- Phases 0 to 7 are done at `7fa51c0`. Read `docs/ci.md`, `Jenkinsfile`, `ci/suite.sh`, `ci/unitrun.sh`,
  `ci/jenkins-image.sh`, `ci/run.sh`, `ci/rerun-decision.sh`, `ci/queue-cap.sh`, `ci/flakygate.sh`, `ci/summary.sh`,
  `ci/jenkins-report.sh`, `ci/cause.sh`, `ci/qualitycheck`, `ci/repocheck`, `ci/suitecheck`,
  `e2e/playwright.config.ts`, `features/` (the `BOARD_GODOG_PATHS` and `BOARD_DB_LEG` selectors) and `SPEC.md` §15
  before planning. Drift from `7fa51c0` is expected and is not a finding.
- **Where the time goes** (build of `b67952d`, 59 min, all on one node): E2E 50 min, Suite 25, Image 24, Lint 2.4,
  Quality 2.0. E2E is 94 worker-minutes over 103 spec files, of which `a11y.spec.ts` is 23 and `overflow.spec.ts` 11;
  no single test is over 71 s. Image is the build (8 min), then the deployed-configuration check (11), then the
  release dry run (5), one after another.
- **How busy nodes made builds red without a product defect:** a 15-minute Go test alarm under `-race`; an Image unit
  cut at 30 min that normally takes 24, after which Quality failed three times on the image stash it never got.
- **What failed on phones before:** whole units on a phone took hours, and agents dropped at load 16 to 53. The
  phones have 6, 8 or 12 GB, run two executors each, and share them with other projects' builds.
- **Measured on both kinds of node** (22 Dec, at `7fa51c0`; phones are 8-core arm64, the laptop node 12-thread amd64):

  | Work | Phone | Laptop node |
  |---|---|---|
  | One Stability run | 21 and 22 min, mean load 4; no failure from timing | 17 min, mean load 11 |
  | Go mutation, 4 packages | 21 min; every count and score the same | 12 min |
  | Image build | 9 min; both checks fail, they run the amd64 `vh` | 2.4 min |
  | Perf, `/now` p99 (limit 20 ms) | 40 to 77 ms, load always under 12 | 14 to 40 ms, load always over 12 |
  | CI toolchain image, built locally | 5 to 12 min | cached |

- **Two phones could not resolve the package mirror** from inside `docker build`, one of them on three tries in a row,
  while five others could. A retry on the same node does not help there: R5 moves the work.
- **Known arm64 test bug:** `internal/cli`'s `TestUpdate*` tests serve only an amd64 release asset, so some of them
  fail on every phone (`vh_linux_arm64.tar.gz: status 404`). Fix the fixture to follow the running architecture
  before that package's shard may run on a phone.
- **What has worked:** another project on the same phones ran 8 of 8 Playwright shards green. Its one red shard was a
  test whose assertion depended on a deadline racing a busy machine: expect that class here (R8).
- The pattern to follow is a sharded pipeline with a generated plan, one parallel map, and a node wrapper that
  classifies a failure before it retries on `(<label>) && !"<failed node>"`.

## Issues in scope

Village Hall item board-72. Read it for context; **this PRD is the whole statement and wins wherever they differ.**

**Not in scope:** product changes; Jenkins controller, agent or label configuration; new nodes; running CI on the node
that hosts production; moving Stryker to the phones; making the product faster; changing what the tests cover.

## Requirements

"Pool" is the nodes matching the configured pool label. Labels come from pipeline settings with defaults, never from a
literal inside a `node()`.

### Phase A: the pieces

#### R1 A toolchain image every node can use

- The CI toolchain image is built natively for amd64 and for arm64 and published to the site registry under a tag that
  is the hash of its inputs. A build whose tag already exists for both architectures builds nothing.
- A shard pulls that image. When the registry does not answer or the tag is missing, the shard builds the image
  locally as today and carries on.
- With no registry configured, every node builds locally, as today.
- **Tests:** the tag changes when an input file changes and only then; an existing tag builds nothing; a failed pull
  falls back to a local build (fake `docker` on `PATH`, as `ci/repocheck` does today).

#### R2 A generated shard plan

- A committed plan file lists every shard: id, kind (`go`, `features-sqlite`, `features-postgres`, `e2e`), its
  members, its recorded seconds and its class (`light`: no Docker siblings; `docker`: needs Postgres or a browser).
- A planner cuts it from recorded timings to a target of **240 recorded seconds** per shard. A member above the target
  is split by test when it is a spec file, and otherwise is a shard alone. The planner regenerates the plan from the
  JUnit files of a named build.
- **Nothing falls out of the plan.** A test compares the plan with the packages, feature files and spec files on disk
  and fails when one is in no shard or in two. A member with no recorded time gets a default and still runs.
- `worker-isolation.spec.ts` keeps its two workers and the list specs keep a store of their own.
- **Tests:** the cut on fixture timings; the split of an oversized spec, whose parts together hold each test exactly
  once; a new file with no timing; a missing and a doubled member.

#### R3 One command runs one shard

- `ci/shard.sh <id>` runs one shard of the plan under `ci/run.sh` on either architecture and writes its JUnit,
  coverage, Allure results and logs under names that carry the shard id. The same command runs on a workstation.
- Its container has CPU and memory limits set so that two shards of its class fit together on the smallest node its
  class may use. A shard on a phone uses one Playwright worker.
- Vitest and Lint are single lanes; both may run on any pool node.
- **Tests:** the command and limits for one shard of each kind (dry run); an unknown id is a usage error; two shards'
  result files never share a name.

### Phase B: the pipeline

#### R4 One parallel map over the pool

- After the web UI build, all shards and lanes start in one parallel map; none waits for another except on an input it
  reads. The Image unit becomes three lanes: image build, deployed-configuration check, release dry run. The last two
  need only the first and run beside each other.
- `light` shards may run on any pool node; `docker` shards on any pool node of 8 GB or more.
- In an extended or nightly build, each Stability run is a unit on any pool node, and so is each Go mutation lane of
  `ci/quality.json`. Neither waits for the other. A lane whose recorded laptop time is over 45 minutes is split by
  package, since a phone takes about 1.8 times as long. The mutation gate still judges every package once, on the
  merged reports. Perf starts after the build's other units, as today.
- Quality and the report start when every shard and lane has ended, merge every shard's results, and print
  `N/M shards passed`. The merged report holds the same tests as an unsharded run of the same commit. The coverage
  gates read the merged coverage with their thresholds unchanged.
- Quality runs whatever gates have their inputs. A gate whose input is missing because a lane failed says so, names the
  lane, and does not retry.
- A newer push still supersedes the branch's older build. A timer build does not: when the branch already has a build
  running, the nightly waits for it to end, then runs. (Build #143 of `7fa51c0` was aborted by the nightly this way.)
- **Tests:** `ci/repocheck` on the pipeline's shape (every shard goes through the one node wrapper; no `node()` holds a
  literal label); merging fixtures of three shards; a missing input names its lane; a push supersedes a running build and
  a timer does not; every Go mutation package is in exactly one unit and no unit is over 45 recorded minutes.

#### R5 Bounded, and retried elsewhere

- **Bound:** a test shard has **20 minutes** from the moment its node starts it, a Stability run **60** and a Go
  mutation unit **120**. Other lanes keep today's bounds. Queueing never counts.
- **Queue:** waiting for an executor is not a failure and uses no try. A push build has an outer limit of 3 hours
  (an extended build keeps today's limits), and a build that reaches it says which shards were still waiting.
- **Retried on another node, at most 3 tries in all:** the agent is lost or goes silent; Docker is unavailable; the
  disk is full; checkout, image pull or unstash fails; or the shard runs out its bound. Each new try excludes every
  node the shard has already failed on. When no other pool node is online, it may use the same node again.
- **Red after the last try**, with a cause that says which it was: `timed out on 3 nodes` or
  `infrastructure: <reason> on 3 nodes`.
- An abort by a person or a newer build is never retried.
- The bound for Go's own test alarm is longer than the shard's bound, so a slow node ends as a timed-out shard that
  moves, not as a failed test.
- **Tests:** a table over the classifier, one row per cause above plus `test failure` and `abort`; the label
  expression after one and two failed nodes; the fallback when no other node is online; queue time left out of the
  bound.

#### R6 A failed test gets one second opinion

- When a shard ends with failed tests, those tests alone run once more on a different node. If all pass, the shard is
  green and each is listed as `passed on a second node` with both nodes and the first failure's message. If any fails
  again, the shard is red with both failures kept.
- A Go build error, a lint or gate failure, or a shard that fails without naming a failed test is red at once.
- More than **10** failed tests in one shard is red at once: that is a broken change, not a flake.
- The second run has R5's bound and infrastructure retries of its own. It is never itself given a second opinion.
- Playwright's `retries: 1` stays as it is, and applies on both nodes.
- **Tests:** the decision table (0, 1, 10 and 11 failures; a build error; no named test); the selectors made from JUnit
  for each kind, including a Go subtest and a scenario outline row; the merged report counts such a test once, as
  passed.

#### R7 Colour means something

- `ci/flakygate.sh` no longer fails a build on a flaky list. It still fails on a leg divergence (SQLite and Postgres
  gave different final answers), which is a product fault.
- The build is `SUCCESS` when every shard and lane ended green, whatever was retried. It is `FAILURE` otherwise. It is
  never `UNSTABLE`.
- The build summary lists, in this order: what failed and why, tests that passed on a second node or on Playwright's
  retry, infrastructure retries, and the timing table (shard, node, tries, queue and run minutes).
- The cause line says `test`, `gate`, `infrastructure` or `timeout`.
- **Tests:** the summary and cause for: all green; green with one second opinion; green with one infrastructure retry;
  a test red on two nodes; timed out on 3 nodes; a leg divergence.

### Phase C: load tolerance

#### R8 Tests that depend on the machine's speed

- Run every shard on both the amd64 node and a phone, twice each. Every test that fails on the phone and not
  on the amd64 node is in scope, and so is every test that needed a second opinion in a build of this run.
- Each is fixed at its cause: wait on the condition instead of a time; inject the clock; or make the bound a multiple
  of a measured operation. What the test asserts about the product stays.
- A test whose subject is a real-time limit, and which no such fix can make steady on a phone, is pinned to amd64 by
  a named entry in the plan with its reason. A test fails when the list is longer than **10** entries.
- A real defect found this way (arm64 is what production runs) is fixed, with a test.
- **Tests:** the pinned list's limit and reasons. The fixed tests themselves are the rest.

#### R9 Two builds at once

- Two builds of different branches can share a node: container names, networks, ports, volumes, workspaces and
  result paths carry the build and shard, and cleanup removes only its own.
- The Go build cache may be shared by shards on one node; a shard that finds it locked or damaged goes on without it.
- **Tests:** two shards of one plan run together on one host under different build ids, both green, and each leaves the
  other's containers alone.

#### R12 Perf is a gate that works

- Perf runs on an arm64 pool node of 8 GB or more, never on the amd64 node, with nothing else of the same build on it.
- These limits replace the present ones for the CI gate. They are 1.5 times the worst of six phone runs, rounded:

  | Gate | Limit now | Worst measured on a phone | New CI limit |
  |---|---|---|---|
  | `GET /now` p99 | 20 ms | 77 ms | 115 ms |
  | `GET /attention` p99 | 20 ms | 100 ms | 150 ms |
  | lease renew p99 | 10 ms | 34 ms | 50 ms |
  | `vh now` p95 | 100 ms | 75 ms | 115 ms |
  | `vh version` p95 | 20 ms | 19 ms | 30 ms |
  | errors in the sustained load (12,000 requests) | 0 | 295 | 450 |

  Every other gate keeps its limit. SPEC §14 keeps today's table as the product's targets and gains this table as what
  CI enforces, saying why they differ.
- **A breach is confirmed before it is red.** A run with a breached or unmeasured gate runs once more, whole, on a
  different phone. Red needs a gate that fails in both runs under trusted load; the summary shows both values.
- **A run over the load ceiling is no verdict.** If it breached a limit, Perf moves to another phone, 3 tries in all.
  If every try was over the ceiling, the breach is listed as advisory and Perf is green. The ceiling stays 12.
- If these limits still break without a product change, petition with the values. Do not raise them.
- **Tests:** the judge on fixtures: within limits; breached on one phone and not the next; breached on both; breached
  over the ceiling and then clean; over the ceiling three times; a gate unmeasured once and twice.

#### R10 The documents match

`docs/ci.md` and `SPEC.md` §15 describe the plan, the classes, the bounds, the retry rules, the second opinion, the
colours, and how to regenerate the plan, run one shard locally and add a node. Passages about the single-node design
are removed, the `Jenkinsfile` header included.

#### R11 Green at the swept head

The sweep in the standing rules passes at the final `origin/main` head.

**Target, not a blocking ground:** the longest chain of run time in the push build, queueing left out, is 25 minutes
or less, against 59 today. If it is missed, the run reports the chain and what holds it, and the target is a residual.

## Materiality rubric

Reject only on substance:

- a requirement's behaviour is absent or wrong in the live code or pipeline;
- a test the requirement names is missing, red, or asserts the opposite of the requirement;
- `docs/ci.md` or `SPEC.md` §15 contradicts the live pipeline;
- a test, scenario or gate that ran at `7fa51c0` no longer runs in a push build;
- a secret is exposed.

Everything else verifies, with the gap recorded as a residual note: wording, form, provenance, process, build duration,
which node ran what, and any number or claim in prose outside the spec. **A test that passed on a retry or a second node
is never a blocking ground, and neither is an infrastructure retry in a green build.**

Working clauses: file the rule, not the example; read the direction of the evidence; a review after a cure pass
confirms the cure and does not re-audit the whole; judge by the contract, not by taste; a stale sweep is never process.

## Standing rules

- **Run and repo.** Commit per task. Commit title: `<area>: <imperative summary> (task NNN, R#)`, using the git
  identity in `/config/creds/gitconfig`. Never rebase, amend, squash or force-push main.
- **Pipeline changes prove themselves on a branch first.** Phase B is built on the branch `ci/distributed-v2`, which the
  multibranch job builds, and reaches main by a merge commit once a build of the branch head is `SUCCESS`. Phase A and
  Phase C commits may go straight to main. Main stays releasable throughout.
- **No AI attribution** in any commit, comment or file: no `Co-Authored-By`, no session link, no model or tool name.
- **Test recipes, verbatim**, from a shell with no `BOARD_*` or `VH_*` variable set except those a recipe sets:
  - one Go package: `ci/run.sh go test -count=1 ./<path>/`
  - one feature file: `BOARD_GODOG_PATHS=<file>.feature BOARD_DB_LEG=sqlite ci/run.sh go test -count=1 ./features/ -run TestFeatures`
    (and `BOARD_DB_LEG=postgres`)
  - one Vitest file: `ci/run.sh sh -c 'cd web && npx vitest run src/lib/<file>.test.ts'`
  - one Playwright spec: `ci/run.sh sh -c 'cd web && npm run build' && ci/run.sh sh -c 'cd e2e && npx playwright test <file>.spec.ts'`
  - one shard, once R3 exists: `ci/shard.sh <id>`
  - lint: `ci/run.sh ci/lint.sh`, before every push
- **Only the sweep runs a whole tier.** Whole-tier evidence comes from Jenkins. No mutation run on this host.
- **One CI container at a time on this host**, except R9's own test. Remove only the run's own leftovers, by exact
  name. Never prune, and never remove or recreate a Docker volume.
- **Credentials.** `set -a; . /config/creds/jenkins.env; set +a`, then `curl -g -u "$JENKINS_USER:$JENKINS_TOKEN"`. Never
  print a token, credential file or auth header.
- **CI dispatch.** Job `village-hall/ci`, built on push by webhook. The nodes are shared: **never wait for an idle node
  before dispatching.** After a push, find the build of the sha through `lastBuiltRevision`; if none appears in 10
  minutes, `POST …/job/<branch>/build`. A `FAILURE` is the next task, fixed at its root. A superseded `ABORTED` build is
  not judged. Never stop a build by hand, and never change a node, label or controller setting.
- **An hour is too long to reproduce one failure.** Reproduce with the one test or shard. If it has not reproduced in
  30 minutes, fix from the evidence in the build's artifacts or petition.
- **Waits** longer than about 85 % of the iteration cap are spanned with `deferred`, never by sleeping.
- **Judges use the CI evidence** and targeted single-shard checks. They never re-run a whole tier.
- **Plan shape**, in this order, each task carrying its own documentation edits: R1; R2 (planner; completeness check;
  spec split); R3; the R8 measurement, using R3 on a phone through the branch pipeline; R5 (classifier; node wrapper);
  R4 (map; Image lanes; merge); R6; R7; R9; R12; the R8 fixes, one task per package or spec file; a read of `docs/ci.md` and
  SPEC §15 against the live pipeline, which the sweep depends on; then the sweep.
- **The sweep.** One task, `sweep: true`, last, committing nothing, at the final `origin/main` head:
  1. `go build ./...`, `go vet ./...`, `gofmt -l`, and in `web/` `npm run test` and `npm run build`, under `ci/run.sh`.
  2. The push build of the head ends `SUCCESS`, with test shards run on at least one arm64 and one amd64 node.
  3. Then `POST …/job/main/buildWithParameters?EXTENDED=true&MUTATION_FULL=true` ends `SUCCESS`, with Stability,
     mutation and Perf run, Perf on an arm64 node.

  A failed build is cured at its root and re-swept. Nothing is committed after the sweep; `origin/main`'s head when the
  run ends is the swept sha. If main moved, the sweep is stale and re-runs.
- **Escape hatch.** A requirement proved contradictory or impossible is petitioned with the evidence, not dropped.

## Non-negotiables

- **No weakened test and no gate loosened**, except the flaky-list ground R7 removes and the Perf limits R12 sets. A test that pins the pipeline
  shape this phase replaces is rewritten in the same commit and keeps every behaviour that still holds.
- **No raised bound, threshold, worker count or Playwright retry count**, except those R4, R5, R6 and R12 set.
- **No product behaviour, API or migration change**, except a defect found under R8.
- **No secret** in a commit, log, artifact or image layer.
- **No homelab specifics in the repository**: no new host name, tailnet name or registry address. They are settings.

## Budget

- 250 iterations, 4 approaches, a 48 h wall clock and a 120-minute iteration cap.
- Peer plan review and the peer verdict gate are on. Vigilant and router task selection are on; reflect is off.
- Docker access and host networking are on.

## Before launch (operator side, not the run's work)

- The `village-hall` Jenkins folder already holds the registry push credential (`registry-ci-push`, there for the
  release job). Only the registry address, user and credential id are still to be set for `village-hall/ci`. Without
  them R1 still works through its local-build path, at the cost of one image build per node.
