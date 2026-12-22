// board CI on the homelab Jenkins: multibranch job village-hall/ci (see docs/ci.md).
//
// Distributed pipeline: every test stage is a "unit" that runs as its own
// parallel branch with its own retry policy and timing, instead of one stage
// after another. Every unit runs on int21h-ws
// (amd64, 12 hardware threads, 4 executors): the arm64 phones of the village-hall-test pool
// were too slow (#16 took 5 h, mutation lanes ran out of 105 minutes and
// agents dropped under load 16-53), so no unit asks for them any more. Units
// that find all 4 executors busy queue for one.
//
// Retry policy, per unit (on the same node: there is only one):
//   - infrastructure failure (agent lost, Docker unavailable, checkout or CI
//     image build failed, the attempt went silent, no executor free within
//     the 30-minute queue cap): another attempt, up to 3 infrastructure
//     failures;
//   - the unit's command fails (an attempt outcome fail:<exit status>): the
//     unit fails and is not rerun, and nothing marks a build UNSTABLE for a
//     flake: a rerun that passed would only hide a test that cannot be
//     trusted. ci/rerun-decision.sh makes the call: only infra:* outcomes
//     rerun. A non-empty flaky list (ci-results/flaky-*.txt) or leg-divergence
//     list (ci-results/leg-divergence.txt) fails the build in the report
//     (ci/flakygate.sh);
//   - the unit runs out its own time bound on a node (its minutes below): a
//     failure, not an infrastructure failure, and never retried (operator
//     ruling 001-WAVE: three 45-minute attempts of a Suite that cannot fit
//     cost a push build 2 h 15 min). Only a queue wait stays infra.
// A unit's wait for a node is capped at 30 minutes (QUEUE_CAP_MINUTES, which
// ci/queue-cap.sh decides on, tested by ci/repocheck): an attempt still queued
// then is cancelled, one that got its node after more than the cap fails on
// it, either way as infra:queue-wait, and keeps its infrastructure retries. The
// cap covers the wait only: the unit's own bound starts with its node. The
// published summaries name every infrastructure attempt and each queue wait:
// ci/attempts-summary.sh reads the timing table, ci/jenkins-report.sh puts its
// "Unit attempts" section (unit, attempt, node, queue, outcome, "queue wait over
// 30 min") on the CI summary page and its line ("3 infrastructure attempts (2
// queue waits over 30 min)") in ci-summary/attempts.txt, which the build page's
// "Distributed" line carries.
// A unit may cap its attempts (maxAttempts: each full mutation unit has one).
// Each attempt labels its containers with the id ci/attempt-id.sh prints (job,
// build, unit, attempt) and removes them by it.
// Superseded builds (R8): a newer push build of a branch stops the branch's
// older build, so a branch never runs two builds at once. Pushes only queue
// behind a running build under a plain disableConcurrentBuilds, so the pipeline
// asks for its abortPrevious option, and only while the build running it is a push build
// (supersedable(): its causes are a branch push event or branch indexing, no
// timer, and EXTENDED, MUTATION and MUTATION_FULL are all false). The job
// property is the one the running build set, so a push queued behind main's
// nightly (the timer) or a parameterized build finds abortPrevious false and
// waits: neither is ever stopped by a push. A superseded build ends ABORTED,
// not FAILURE or NOT_BUILT. Jenkins stops it with NOT_BUILT and a
// CancelledCause ("Superseded by #N"), terminates the steps of one still
// running seconds later, then kills it; isSuperseded() knows the stop by a
// newer build of the branch existing (only abortPrevious starts one while
// this build runs), supersededBy() by that cause or that test. classify()
// lets the stop propagate, so no unit retries it, and no attempt it cut short
// is rerun or judged; the attempt that sees it, or post { always }, sets
// ABORTED (endSuperseded(): the worst result, so nothing later lowers it, and
// the description says superseded). Every attempt's finally removes its
// containers by the attempt id, and a superseded build skips the report, so it
// ends at that point instead of being killed, and frees its executor; the next
// report takes the Allure history from the newest build that is neither
// ABORTED nor NOT_BUILT (historyBuild()). Nothing reads the interruption's
// result, which the script sandbox refuses. (A queued nightly or parameterized
// build does stop a push build running before it.)
// Each attempt reports node, queue wait and run time; the build page gets a
// per-unit timing table (ci-results/distributed/timing.md).
//
// Each unit checks out the build's commit in its own workspace, provides
// board-ci:local (ci/jenkins-image.sh: pulled from the site's registry by the hash
// of its inputs when BOARD_CI_REGISTRY is set, else built, or on a failed pull
// built; cached by the Docker daemon), runs,
// removes the sibling containers it labelled (ralphd.run=<attempt id>, by
// exact ID; the id names the job, so another branch's build with the same
// number never matches) and stashes its ci-results.
//
// The web UI is built once per build (R9 l): the Web UI unit runs
// ci/web-build.sh (`npm ci`, `npm run build` into internal/webui/dist, a marker
// file beside it) and stashes dist as web-dist. Suite, E2E, Image and Quality
// unstash it (`needs`); Suite, E2E and Image also wait for the unit's signal
// without holding an executor (`after`) and do not run when it failed.
// The extended lane's units (Stability runs, Mutation diff, the full mutation
// units) unstash it as well, after Core: internal/server's UI tests need it.
// ci/suite.sh and the release dry run (ci/release-build.sh) find the marker and
// run no `npm run build`. Suite still runs `npm ci` in web/ for Vitest, and
// Quality runs `npm ci` only because crap-ts and the openapi gates read
// web/node_modules. The Image unit's image embeds that same build, on both
// architectures: ci/image-build.sh hands dist to the root Dockerfile as the named
// build context `web`, which replaces the Dockerfile's `web` stage, so the image
// runs no web build either (a standalone `docker build .` has no marker and builds
// the UI in the Dockerfile's `webbuild` stage). ci/repocheck webbuildonce_test.go
// pins the stash reuse and webbuildimage_test.go the image path.
//
// Quality waits for Suite (coverage),
// E2E (Playwright's results) and Image (the image tar; the Image unit builds the
// image once and its release dry run reuses that tar). The report runs once
// at the end over every unit's stash. An attempt cut off before its stash (its
// own limit, a lost agent) writes ci-results/unit-cut-<unit>.txt, stashes and
// archives the logs, JUnit files and finished mutation reports written so far,
// so Quality reads them (ci/mutation.sh writes each package's report as soon as
// the package finishes, so a cut mutation unit keeps every finished package's;
// the gate names only the unfinished ones as missing: "the package never ran").
//
// Unit runs: the Suite and E2E units and the three full mutation units run
// their command through unitSh, which runs it under ci/unitrun.sh with a bound
// a little inside the attempt's own limit (the limit less the time checkout
// and the image build used and 2 minutes). A command that outlives it is
// killed by the script (exit 124, an attempt outcome fail:timeout, never
// retried) instead of by the Jenkins timeout; one that fails or is cut keeps
// every junit-*.xml, log, flaky list and finished report in ci-results, and
// the script's failure summary (how the unit ended, then each failing test
// read from the junit files: spec file and title, or package and test) goes
// to the console and the build description and to
// ci-results/unit-failure-<unit>.txt in the unit's stash.
//
// Load samples (R6): the Suite and E2E units (sample: true) and the Perf unit (its body
// wraps its command itself) run under ci/loadsample.sh,
// on int21h-ws, for the whole run of their commands: one row per minute of load
// average (1 minute), CPU busy and iowait in ci-results/load-samples-suite.txt (Suite),
// ci-results/load-samples.txt (E2E) and ci-results/load-samples-perf.txt (Perf), and the
// runnable threads by process name and cgroup beside each (load-samples-suite-procs.txt,
// load-samples-procs.txt, load-samples-perf-procs.txt;
// ci/loadsample.sh header), which the report archives. The ceiling (load at most 12 on every row) and the
// Playwright worker count are judged on that file.
//
// CPU caps (R6, task 020): a unit's cpus: is exported as BOARD_CI_CPUS, which
// ci/run.sh passes as docker run --cpus and ci/image-build.sh as its BuildKit
// container's cpu-quota, so the Core phase cannot run the agent's 12 hardware
// threads past a load of 12 (an uncapped cold Go build ran 25-30 threads). The
// four largest caps sum to 11 (ci/repocheck/cpucap_test.go); empty is no cap. Image
// holds 1 CPU: at 2 its two cross-compiles ran 8 compile threads in the third minute
// and one load row passed 12.
//
// Playwright workers (R6, task 010): E2E_WORKERS below, 2, at most 3 (ci/suitecheck
// pins it). It is exported as BOARD_E2E_WORKERS to ci/suite.sh, which hands it
// to e2e/playwright.config.ts (ci/suite.sh header). Chosen from builds #288 and
// #291 at one worker: E2E alone held a load of 1.3 to 2.7 (about 2 per worker),
// its last stretch 7 to 11, so a third worker would cross the ceiling of 12.
//
// Package test-time budget (R9 e): after ci/quality.sh, the Quality unit runs
// ci/pkgtime over the Suite unit's ci-results/junit-go.xml and
// ci/pkgtime/budgets.json (budgets-race.json for a -race build, whose slowdown is
// the detector's). -load names the Suite unit's ci-results/load-samples-suite.txt:
// under trusted load (no row's load1 over 12) a plain-budget overrun fails the unit;
// under untrusted load it is reported ("advisory: over budget under load <max
// load1>"); with no samples the load is unknown and the check fails. The -race
// budget is advisory in every case, by operator ruling. A budgeted package
// (internal/server) that has no testsuite in the junit fails the unit.
//
// Phases; each phase's units run in parallel:
//   1. Core (every build): Lint, Web UI, Suite, E2E, Image, Allure smoke, then
//      Quality (4 executors: Quality waits for Suite, E2E and Image without
//      holding one). Suite is ci/suite.sh with BOARD_CI_PLAYWRIGHT=skip (45
//      minutes, 120 EXTENDED) and E2E is the same script with
//      BOARD_CI_PLAYWRIGHT=only: the Playwright suite on E2E_WORKERS workers
//      (2, R6: see Playwright workers below), run once (the script repeats
//      no failed run, of Playwright or anything else; 60 minutes), in
//      parallel with Suite, which no longer waits for it. E2E's bound keeps
//      its slowest measured run at most 70 % of it (board-64: #57 and #58 cut
//      at the old 40 with 3 and 17 of 1993 tests left; the runs it is judged
//      on are ci/repocheck/testdata/e2e_unit_minutes.json).
//   2. Stability and Mutation, side by side, once Core passed:
//      - Stability (EXTENDED=true, or nightly on main): one unit (one
//        executor) running the three stability runs side by side, each in its
//        own clone of the checkout and its own stage (about 11 minutes; until
//        #238 one unit each, which kept mutation units waiting for an
//        executor); EXTENDED also adds -race and fresh vulnerability
//        databases to Core.
//      - Mutation (MUTATION, MUTATION_FULL, or the nightly of main: the
//        timer, or EXTENDED=true on main), in one of three modes:
//        - full (MUTATION_FULL=true, MUTATION_MODE=full, Sunday's nightly,
//          or a nightly that cannot be incremental): four units (FULL_MUTATION
//          below), each ci/mutation.sh over its own lanes of ci/quality.json
//          into its own outdir, every lane in exactly one unit and Stryker in
//          the unit with lane base; then the Mutation gate unit merges their
//          reports and judges every package once (ci/mutation-merge.sh, lane
//          all). Three units start together, beside the Stability unit: 1 + 3
//          units fit the 4 executors. The fourth (base+Stryker, waitFor
//          Stability) waits for Stability's signal without holding an
//          executor and then takes the one Stability freed, so no build asks
//          for a fifth executor (the 30-minute queue cap would end it).
//          Each gremlins runs nproc/4 workers at GOMAXPROCS 2 (nproc/3 with
//          three units, nproc/2 with at most two), nproc workers in all on
//          int21h-ws once Stability has ended; Stryker, at the end of the
//          fourth unit, runs nproc/2 test processes. Each unit has one attempt
//          under 145 minutes and a hard memory cap (MUTATION_MEMORY).
//          History: #242 ran 12 workers at 81-99% CPU and its three units took
//          72-85 minutes; #244 halved the workers and a unit hit the
//          110-minute limit; #325's three units (65.8, 74.8 and 59.4 minutes)
//          were balanced from a per-lane table. #638 (EXTENDED, 0c78522) was
//          the first full run of the Backlog phase: the three units took 108
//          (cut at the limit, internal/server#ops unfinished), 95 and 106
//          minutes, the work having grown to about 320 unit-minutes
//          (internal/tasks 27, Stryker 59), more than three units of 110. So
//          the work is split in four units of at most 90 predicted minutes
//          each (testdata/mutation_lane_minutes.json, re-measured from #638),
//          with no bound or worker total raised. #55 (EXTENDED, 7ed6f22, the
//          node shared with other builds) cut core+streams+cli-core at the
//          110-minute bound 46 minutes into internal/cli#core, its report
//          missing, with logic at 108 and ops+cli at 102: on #53's minutes
//          (same sha) the units ran at 81 to 88 % of 110, and the work, 335
//          unit-minutes, fits no four units at 70 % of 110. So the bound is
//          145 minutes, every unit predicted at most 70 % of it (board-61).
//        - incremental (the nightly's default, MUTATION_MODE=incremental):
//          the reference is the last successful build of this job whose
//          description says mutation(full). The Mutation plan unit copies
//          its mutation reports and commit and runs ci/mutation-plan.sh: a
//          unit no change since that commit can reach (ci/mutationgate
//          -stale) reuses its report, the rest run in the full-mode units
//          (a unit with nothing stale is skipped), Stryker runs only when
//          web/ changed, and the gate merges the units' reports with the
//          reused ones, so every package is still judged exactly once. Full
//          instead on Sunday's nightly, with no reference, or when a shared
//          input changed (go.mod, go.sum, the CI image, the scripts that run
//          gremlins, mutation_go's packages, scopes or parts). The build's
//          description says mutation(incremental: N run, M reused from #K).
//        - diff (MUTATION=true on any other build): one unit, only the lines
//          changed since a base, under 45 minutes (minutes when few packages
//          changed; a changed internal/server still pays its covered suite
//          run once). A branch or PR build diffs against the merge base with
//          its target (origin/main, or CHANGE_TARGET), fetched into the
//          workspace first because the multibranch checkout fetches the
//          built branch only. A build of main itself would get HEAD as that
//          merge base, so it diffs against HEAD~1 (the last commit; the
//          nightly full run covers the rest). ci/mutation.sh and
//          ci/mutationgate -diff: a package with no mutant passes, one with
//          mutants keeps the 80 efficacy floor; Stryker runs only if
//          web/src/lib changed.
//   3. Perf (with Stability): the SPEC 14 harness, 30 minutes, after phase 2,
//      alone on the agent, when the Stability unit passed (a red
//      mutation gate does not cost the build its perf numbers).
// A phase runs only if every earlier one passed (UNSTABLE counts as passed).
// Nightly with full mutation: about 130 minutes (Core about 33); incremental
// with internal/server unchanged: about an hour.
@Library('homelab') _
import groovy.transform.Field

// Units' results and attempts, shared by the parallel branches.
@Field def results = [:]        // unit -> 'pass' | 'fail'
@Field def attemptLog = [:]     // unit -> [attempt maps]
@Field def signals = [:]        // 'Suite' / 'E2E' / 'Image' / 'Stability' -> true once the unit ended (pass or fail)
@Field def stashedUnits = [:]   // unit -> true once an attempt stashed its results
@Field String commitSha = ''
@Field String imageVersion = ''
@Field String mutationBase = ''  // diff mode: the commit the mutation diff starts from
@Field String mutationPlanText = ''  // incremental mode: ci/mutation-plan.sh's plan file
// A newer build of this branch stopped this one (R8). Not named superseded:
// Groovy would read that field through isSuperseded(), its getter, which
// reads the field again (a StackOverflowError on a superseded build).
@Field boolean supersedeSeen = false
@Field final String AMD = 'village-hall-test && amd64 && docker'
// The longest an attempt waits for a node (see the header); ci/queue-cap.sh's
// default cap is the same number (ci/repocheck pins both).
@Field final int QUEUE_CAP_MINUTES = 30
// The E2E unit's Playwright worker count, the one place it is set (R6, task
// 010; at most 3, ci/suitecheck pins that). It reaches e2e/playwright.config.ts
// as BOARD_E2E_WORKERS, through ci/suite.sh (see its header). Why 2: header.
@Field final int E2E_WORKERS = 2
// Full mutation's units (see the header): every lane of ci/quality.json's
// mutation_go.lanes in exactly one unit (ci/repocheck checks the union), and
// lane base carries Stryker, which ci/mutation.sh runs after the unit's
// gremlins. Balanced from the per-package minutes table
// ci/repocheck/testdata/mutation_lane_minutes.json (TestFullMutationUnitsAre
// BalancedFromTheLaneTable and TestFullMutationUnitsKeepHeadroomUnderTheir
// Bound sum it over these units by ci/quality.json's lanes and fail on a unit
// predicted past 70 % of runFullMutation's 145-minute bound, 101.5 minutes).
// Minutes per lane, measured in #53 (EXTENDED, 7ed6f22; three units side by
// side beside Stability, each package its covered run plus gremlins'
// elapsed_time): logic 92.3, server-ops 43.3, cli 45.0, server-core 35.5,
// server-streams 18.8, cli-core 40.4, base 17.0, Stryker 43.2, plus 3.2 a
// unit of overhead: 95.5, 91.5, 97.9 and 63.4 minutes in the four units
// below (66, 63, 68 and 44 % of 145; #53 measured 95.5, 89.5, 96.3 and 61.6).
// No other split does better: lane logic alone is 95.5, and server-streams in
// the base+Stryker unit, which starts after Stability, would only end that
// unit about 20 minutes later. Internal/server's parts are spread over the units (at
// most two in one unit), so an incremental run with internal/server changed
// runs them side by side where it can. The first three start together beside
// the one Stability unit (4 executors); the fourth waits for Stability to end
// (waitFor). dir is its outdir under ci-results/mutation-units/. The
// prediction is re-measured by an EXTENDED build.
// Every mutation unit's hard memory cap (ci/run.sh's BOARD_CI_MEMORY, see the
// header): its container's cgroup, swap included, so a mutant that runs away
// is OOM-killed alone (go test exits 1: gremlins counts it KILLED) instead of
// the host's global OOM killer picking anything on int21h-ws. A mutated
// cli.test of #242 reached 54 GB (about 20 global OOMs since 10 Nov, every
// full cli run). A normal unit peaks near 5.5 GB with 2 workers, nearly all
// of it page cache of gremlins' work copies (anonymous memory under 0.5 GB,
// and the cgroup reclaims page cache before it kills); 4 x 12 GB beside
// Stability and the Postgres testcontainers (outside the cap) leave the 64 GB
// host headroom. A probe of internal/cli under 12g reproduced the runaway:
// the cgroup OOM killer took that cli.test alone within 15 s
// (CONSTRAINT_MEMCG) and gremlins went on, every mutant judged; in #244 a
// runaway cli.test (12.3 GB anonymous) was killed the same way, with no
// global OOM on the host.
@Field final String MUTATION_MEMORY = 'BOARD_CI_MEMORY=12g'
@Field final List FULL_MUTATION = [
  [name: 'Mutation logic', dir: 'logic', lanes: 'logic'],
  [name: 'Mutation ops+cli', dir: 'server-ops', lanes: 'server-ops,cli'],
  [name: 'Mutation core+streams+cli-core', dir: 'server-core', lanes: 'server-core,server-streams,cli-core'],
  [name: 'Mutation base+Stryker', dir: 'base', lanes: 'base', waitFor: 'Stability'],
]

// @NonCPS: timingReport (@NonCPS) calls it for an attempt still running, and a
// CPS method called from a @NonCPS one does not return its value (writeFile
// was handed a Long for the timing table, and the report failed).
@NonCPS
long nowMs() { System.currentTimeMillis() }

// Whether a newer build of this branch may stop this one (R8, see the header):
// only a push build may be stopped, never a timer-triggered (nightly) build
// or one started with EXTENDED, MUTATION or MUTATION_FULL. Read when the
// pipeline's options are applied; a failure to tell means not supersedable
// (the build then only queues the newer one, as a plain disableConcurrentBuilds does).
boolean supersedable() {
  try {
    boolean timer = !currentBuild.getBuildCauses('hudson.triggers.TimerTrigger$TimerTriggerCause').isEmpty()
    boolean pushed = !currentBuild.getBuildCauses('jenkins.branch.BranchEventCause').isEmpty() ||
                     !currentBuild.getBuildCauses('jenkins.branch.BranchIndexingCause').isEmpty()
    boolean parameterized = params.EXTENDED == true || params.MUTATION == true || params.MUTATION_FULL == true
    return pushed && !timer && !parameterized
  } catch (Throwable e) {
    return false
  }
}

// The causes of an interruption as text, 'unknown' when they cannot be read.
String interruptionCauses(Throwable e) {
  try {
    return e.causes.collect { it.toString() }.join(' ')
  } catch (Throwable ignored) {
    return 'unknown'
  }
}

// Whether a newer build of this branch stopped this one (R8). Under
// disableConcurrentBuilds a newer build of the branch starts while this one
// runs only when abortPrevious lets it, and then Jenkins interrupts this one
// with the result NOT_BUILT and DisableConcurrentBuildsJobProperty's
// CancelledCause ("Superseded by #N"); a build still running seconds later has
// its steps terminated, then is killed. So a newer build existing is the test.
boolean isSuperseded() {
  if (supersedeSeen) {
    return true
  }
  try {
    return currentBuild.nextBuild != null
  } catch (Throwable e) {
    return false
  }
}

// Whether an exception is that stop: an interruption with the CancelledCause,
// or any interruption (the termination too) once a newer build exists.
boolean supersededBy(Throwable e) {
  if (!(e instanceof org.jenkinsci.plugins.workflow.steps.FlowInterruptedException)) {
    return false
  }
  String causes = interruptionCauses(e)
  return causes.contains('CancelledCause') || causes.contains('Superseded by') || isSuperseded()
}

// A superseded build ends ABORTED, not NOT_BUILT (Jenkins' result for it) or
// FAILURE (R8). ABORTED is the worst result, so it holds whatever a catchError
// or the interruption itself sets after it. The description says so once.
def endSuperseded() {
  if (!supersedeSeen) {
    supersedeSeen = true
    currentBuild.description = (currentBuild.description ?: '') + ' | superseded by a newer build of this branch'
    echo 'superseded by a newer build of this branch: this build ends ABORTED'
  }
  currentBuild.result = 'ABORTED'
}

// The newest completed build of this branch that ran the report, for the
// Allure history: a superseded build skips it (R8), and so may an ABORTED or
// NOT_BUILT one. '' falls back to the last completed build.
String historyBuild() {
  try {
    def b = currentBuild.previousCompletedBuild
    int looked = 0
    while (b != null && looked < 20 && (b.result == 'ABORTED' || b.result == 'NOT_BUILT')) {
      b = b.previousCompletedBuild
      looked++
    }
    return b != null ? b.number.toString() : ''
  } catch (Throwable e) {
    return ''
  }
}

// Agents are ephemeral: every node block deletes its own workspace (and its @tmp)
// when it ends. Only this block's $WORKSPACE, never a @2 sibling: on a shared agent
// that is another block's live workspace. Not while an sh step runs. CPS, never
// @NonCPS: it runs steps.
def wipeWorkspace() {
  cleanWs(deleteDirs: true, disableDeferredWipeout: true, notFailBuild: true)
  dir("${env.WORKSPACE}@tmp") { deleteDir() }
}

@NonCPS
String slug(String s) { s.toLowerCase().replaceAll('[^a-z0-9]+', '-') }

// Runs body (the attempt's node block) beside a watcher that ends the wait for
// a node at the cap: a still-queued attempt is cancelled (failFast interrupts
// the branch waiting in the queue) and a.capped is set, so runUnit names it
// infra:queue-wait. The watcher ends as soon as the node is taken or the body
// ends. The cap covers the wait only, never the unit's run on its node.
def queueCapped(Map a, Closure body) {
  parallel([
    failFast: true,
    'run': {
      try {
        body()
        a.runEnded = true
      } catch (Throwable e) {
        a.runEnded = true
        throw e
      }
    },
    'queue cap': {
      while (!a.node && !a.runEnded) {
        if (nowMs() - a.queued > QUEUE_CAP_MINUTES * 60000L) {
          a.capped = true
          error("queue wait: no node within ${QUEUE_CAP_MINUTES} minutes")
        }
        sleep time: 10, unit: 'SECONDS'
      }
    },
  ])
}

// What ended an attempt that threw. Returns null for an abort of the whole
// build, which must propagate; otherwise an 'infra:<why>' outcome, or
// 'fail:timeout' for a unit that ran out its own time bound on a node.
String classify(Throwable e, Map a) {
  if (e instanceof org.jenkinsci.plugins.workflow.steps.FlowInterruptedException) {
    // getCauses needs a script approval; without it, treat as an abort.
    String causes = interruptionCauses(e)
    // A newer push build stopped this one (abortPrevious, R8): an abort of the
    // whole build, never an attempt to repeat.
    if (supersededBy(e)) {
      return null
    }
    if (causes.contains('ExceededTimeout') || causes.contains('Timeout')) {
      // On a node, the unit ran out its own bound: a failure that is not
      // retried. No node yet is only a queue wait (infrastructure).
      return a.node ? 'fail:timeout' : 'infra:no-node'
    }
    if (causes.contains('RemovedNode') || causes.contains('Offline') || causes.contains('QueueTaskCancelled')) {
      return 'infra:agent-lost'
    }
    if (causes.contains('UserInterruption') || causes == 'unknown') {
      return null
    }
    return 'infra:interrupted'
  }
  // A pipeline-code error (serialization, sandbox) fails the same on any
  // node: never worth another node.
  if (e instanceof java.io.NotSerializableException ||
      e.toString().contains('RejectedAccessException') ||
      e instanceof groovy.lang.MissingPropertyException ||
      e instanceof groovy.lang.MissingMethodException) {
    return null
  }
  return 'infra:' + e.toString().take(80)
}

// Runs a unit's command through ci/unitrun.sh (see the header): under a bound
// a little inside the attempt's own limit, so a command that outlives it is
// killed by the script, which then writes the failure summary, instead of by
// the Jenkins timeout with nothing said. The command is written to a file
// first, so quotes and newlines in it reach sh unchanged. A failed or cut
// command's summary (the failing tests read from its junit-*.xml) goes to the
// console and the build description; the results it wrote so far stay in
// ci-results, which runUnit stashes and archives. Returns the command's exit
// status (124: cut by the bound). Only runUnit's units call it.
int unitSh(Map m) {
  writeFile file: '.unit-command', text: m.script + '\n'
  // A unit marked sample: true runs under ci/loadsample.sh, which appends a
  // row of load average, CPU busy and iowait per minute to the unit's own
  // ci-results file (its samples: key; Suite and E2E are stashed and unstashed
  // into one ci-results/, so each unit has a file name of its own) for the
  // whole run of its command.
  String sampler = env.BOARD_UNIT_SAMPLE ? "ci/loadsample.sh \"\$BOARD_CI_OUT/${env.BOARD_UNIT_SAMPLES_FILE}\" -- " : ''
  int rc = sh(returnStatus: true,
              script: sampler + 'ci/unitrun.sh "$BOARD_UNIT_NAME" "$BOARD_UNIT_BOUND_SECONDS" "$BOARD_CI_OUT" -- sh -xe .unit-command')
  String summary = "${env.BOARD_CI_OUT}/unit-failure-${slug(env.BOARD_UNIT_NAME)}.txt"
  if (rc != 0 && fileExists(summary)) {
    String text = readFile(summary).trim()
    echo text
    // The first five lines, gathered into a list: take() on the String[]
    // split returns is not on the sandbox whitelist (RejectedAccessException).
    List lines = []
    text.split('\n').each { line ->
      if (lines.size() < 5) {
        lines << line
      }
    }
    currentBuild.description = (currentBuild.description ?: '') + ' | ' + lines.join('; ')
  }
  return rc
}

// board-ci:local on the node the caller holds (ci/jenkins-image.sh): pulled from
// the site's registry when one is set, else built. The registry is three settings
// of the site, read from the node's environment (docs/ci.md, "Toolchain image"):
// BOARD_CI_REGISTRY, BOARD_CI_REGISTRY_USER and BOARD_CI_REGISTRY_CREDENTIALS_ID,
// a secret text credential (the user's password) bound for this one step.
def ciImage() {
  String id = sh(returnStdout: true, script: 'printf %s "${BOARD_CI_REGISTRY:+${BOARD_CI_REGISTRY_CREDENTIALS_ID:-}}"').trim()
  int rc = 0
  if (id) {
    withCredentials([string(credentialsId: id, variable: 'REGISTRY_PASSWORD')]) {
      rc = sh(returnStatus: true, script: 'ci/jenkins-image.sh')
    }
  } else {
    rc = sh(returnStatus: true, script: 'ci/jenkins-image.sh')
  }
  return rc
}

// Runs one unit on int21h-ws (AMD; every attempt asks for the same label,
// which matches that one node). u: name, minutes (the attempt's hard limit),
// body (closure on the node, returns the command's exit status), needs
// (stash names to unstash first), extraStash (closure on the node, after a
// run), maxAttempts (default 4).
def runUnit(Map u) {
  def attempts = []
  attemptLog[u.name] = attempts
  int infra = 0
  int maxAttempts = u.maxAttempts ?: 4
  while (true) {
    def a = [n: attempts.size() + 1, label: AMD, node: null, queued: nowMs(), start: 0L, end: 0L, outcome: null]
    attempts << a
    // The cleanup id comes from ci/attempt-id.sh (tested by ci/repocheck): it
    // names the job, because build numbers repeat across branches and PR-1 #3's
    // cleanup once removed PR-2 #3's running E2E container. It is set on the node
    // once the checkout has the script; until then the attempt has started no
    // container, so a null id means there is nothing to clean up.
    String runId = null
    try {
      // Queue wait (no free executor) is capped: 30 minutes (queueCapped).
      queueCapped(a) {
        node(AMD) {
          a.node = env.NODE_NAME
          a.start = nowMs()
          echo "unit ${u.name}: attempt ${a.n} of at most ${maxAttempts} on ${env.NODE_NAME}"
          try {
            // One hard limit per attempt, no inner activity timeout: when the
            // hard limit fired first, the orphaned activity timer later found
            // no thread and Jenkins force-killed the whole build (#12).
            timeout(time: u.minutes, unit: 'MINUTES') {
              if (sh(returnStatus: true, script: 'docker info >/dev/null 2>&1') != 0) {
                a.outcome = 'infra:docker'
                return
              }
              checkout scm
              sh 'git clean -ffdxq'
              // A node taken just past the cap (the watcher polls every 10 s):
              // ci/queue-cap.sh decides, and the attempt is infrastructure.
              int waited = (int) ((a.start - a.queued) / 1000)
              if (sh(returnStatus: true, script: "ci/queue-cap.sh ${waited} ${QUEUE_CAP_MINUTES}") != 0) {
                a.outcome = 'infra:queue-wait'
                return
              }
              if (!commitSha) {
                commitSha = sh(returnStdout: true, script: 'git rev-parse HEAD').trim()
                imageVersion = sh(returnStdout: true, script: 'git describe --tags --exact-match HEAD 2>/dev/null || git rev-parse --short=7 HEAD').trim()
              }
              if (ciImage() != 0) {
                a.outcome = 'infra:ci-image'
                return
              }
              runId = sh(returnStdout: true, script: "ci/attempt-id.sh '${env.JOB_NAME}' '${env.BUILD_NUMBER}' '${u.name}' '${a.n}'").trim()
              (u.needs ?: []).each { unstash it }
              // The command's bound (unitSh): the attempt's limit less what
              // checkout and the image build used and 2 minutes for the summary.
              int left = u.minutes * 60 - (int) ((nowMs() - a.start) / 1000) - 120
              withEnv(["RALPHD_RUN_ID=${runId}", "BOARD_CI_SHA=${commitSha}",
                       "BOARD_IMAGE_REVISION=${commitSha}", "BOARD_IMAGE_VERSION=${imageVersion}",
                       "BOARD_UNIT_NAME=${u.name}", "BOARD_UNIT_SAMPLE=${u.sample ? 'yes' : ''}", "BOARD_UNIT_SAMPLES_FILE=${u.sample ? u.samples : ''}", "BOARD_CI_CPUS=${u.cpus ?: ''}", "BOARD_UNIT_BOUND_SECONDS=${left > 60 ? left : 60}"]) {
                int rc = u.body()
                // -1: the durable-task wrapper died (agent restart killed its
                // process group), so the command never finished. 124: the
                // command outlived its bound and ci/unitrun.sh cut it: the
                // unit's own timeout, with its results kept.
                a.outcome = rc == 0 ? 'pass' : rc == -1 ? 'infra:process-lost' : rc == 124 ? 'fail:timeout' : "fail:${rc}"
                if (a.outcome != 'pass') {
                  // ci/rerun-decision.sh: exit 0 only for an infra:* outcome.
                  a.rerun = sh(returnStatus: true, script: "ci/rerun-decision.sh '${a.outcome}'") == 0
                }
              }
              stash name: 'res-' + slug(u.name), includes: 'ci-results/**',
                    excludes: 'ci-results/board-image.tar,ci-results/board-image-oci.tar', allowEmpty: true
              stashedUnits[u.name] = true
              a.stashed = true
              if (u.extraStash) {
                u.extraStash()
              }
            }
          } finally {
            // Sibling and Testcontainers containers of this attempt, by exact
            // ID. Bounded: on a lost agent this would wait for it forever.
            try {
              timeout(time: 3, unit: 'MINUTES') {
                if (runId) {
                  sh(returnStatus: true, script: """
                    ids=\$(docker ps -aq --filter label=ralphd.run=${runId})
                    [ -z "\$ids" ] || { echo "removing leftover containers: \$ids"; docker rm -f \$ids; }
                  """)
                }
              }
            } catch (Throwable c) {
              echo "unit ${u.name}: container cleanup on ${a.node} skipped: ${c}"
            }
            // An attempt cut off before its stash (its own limit fired, or the
            // agent went away) keeps what its command had written so far: it
            // leaves unit-cut-<unit>.txt (how it was cut), stashes ci-results so
            // Quality and the report read the partial JUnit files and logs and
            // name the unit (ci/qualitycheck's units gate), and archives them too
            // (PR-1 #8 lost a cut E2E's playwright.log and JUnit files). The post
            // report wipes ci-results in this workspace.
            if (!a.stashed && a.outcome == null) {
              try {
                timeout(time: 3, unit: 'MINUTES') {
                  sh(returnStatus: true, script: """
                    mkdir -p ci-results
                    echo "unit ${u.name}: attempt ${a.n} cut at ${u.minutes} min (the attempt's own limit) or lost with its agent; the results it had written so far are kept" > ci-results/unit-cut-${slug(u.name)}.txt
                  """)
                  stash name: 'res-' + slug(u.name), includes: 'ci-results/**',
                        excludes: 'ci-results/board-image.tar,ci-results/board-image-oci.tar', allowEmpty: true
                  stashedUnits[u.name] = true
                  archiveArtifacts artifacts: 'ci-results/*.log, ci-results/junit-*.xml, ci-results/flaky-*.txt, ci-results/unit-cut-*.txt, ci-results/mutation/*.json, ci-results/mutation-units/*/*.json', allowEmptyArchive: true
                }
              } catch (Throwable c) {
                echo "unit ${u.name}: partial results on ${a.node} not kept: ${c}"
              }
            }
            // Agents are ephemeral: the workspace goes with the attempt, after the
            // results are stashed (the stash is on the controller).
            wipeWorkspace()
          }
        }
      }
    } catch (Throwable e) {
      String why = (a.capped && !isSuperseded()) ? 'infra:queue-wait' : classify(e, a)
      if (why == null) {
        a.outcome = 'aborted'
        a.end = nowMs()
        if (supersededBy(e)) {
          endSuperseded()
        }
        throw e
      }
      a.outcome = why
      echo "unit ${u.name}: attempt ${a.n} on ${a.node ?: '(none)'} failed: ${why} (${e})"
    }
    a.end = nowMs()
    if (a.outcome == 'pass') {
      results[u.name] = 'pass'
      return
    }
    // Superseded (R8): an attempt the stop cut short (its command killed, its
    // steps terminated) is neither rerun nor judged; nothing more runs here.
    if (isSuperseded()) {
      endSuperseded()
      results[u.name] = 'fail'
      error("${u.name}: stopped, a newer build of this branch superseded this one (" + attemptSummary(attempts) + ')')
    }
    if (a.outcome == 'fail:timeout') {
      // Its own bound: failing again would take the same time, so no rerun.
      results[u.name] = 'fail'
      error("${u.name}: timed out after ${u.minutes} minutes on ${a.node}, not retried (" + attemptSummary(attempts) + ')')
    }
    // ci/rerun-decision.sh already answered for an outcome reached on the
    // node. One classified off a node (no node, agent lost: the exception
    // path) has nothing to run it on, and is rerun only if infrastructure.
    boolean again = a.rerun != null ? a.rerun : a.outcome.startsWith('infra')
    if (!again) {
      // A failed command is a result, not an accident: no rerun, no UNSTABLE.
      results[u.name] = 'fail'
      error("${u.name}: failed, not rerun (" + attemptSummary(attempts) + ')')
    }
    infra++
    if (infra >= 3 || attempts.size() >= maxAttempts) {
      results[u.name] = 'fail'
      error("${u.name}: gave up after ${attempts.size()} attempt" + (attempts.size() == 1 ? '' : 's') + ' (' + attemptSummary(attempts) + ')')
    }
  }
}

// "3 infrastructure failures, 1 test failure: int21h-ws infra:no-node, ..."
@NonCPS
String attemptSummary(List attempts) {
  int fails = attempts.count { it.outcome?.startsWith('fail') }
  int infras = attempts.count { it.outcome?.startsWith('infra') }
  def parts = []
  if (infras) {
    String waits = ''
    int queued = attempts.count { it.outcome == 'infra:queue-wait' }
    if (queued) {
      waits = " (${queued} queue wait over ${QUEUE_CAP_MINUTES} min)"
    }
    parts << "${infras} infrastructure failure" + (infras == 1 ? '' : 's') + waits
  }
  if (fails) {
    parts << "${fails} test failure" + (fails == 1 ? '' : 's')
  }
  return parts.join(', ') + ': ' + attempts.collect { (it.node ?: 'none') + ' ' + it.outcome }.join(', ')
}

// The commit diff-mode mutation starts from (see the header), on the unit's
// node, in its checkout. A failed fetch throws: an infrastructure failure.
String mutationDiffBase() {
  if (env.BRANCH_NAME == 'main') {
    return sh(returnStdout: true, script: 'git rev-parse HEAD~1').trim()
  }
  String target = env.CHANGE_TARGET ?: 'main'
  withCredentials([gitUsernamePassword(credentialsId: 'github-n-orlov', gitToolName: 'Default')]) {
    sh "git fetch --no-tags --quiet origin +refs/heads/${target}:refs/remotes/origin/${target}"
  }
  return sh(returnStdout: true, script: "git merge-base origin/${target} HEAD").trim()
}

// Incremental mutation's reference (see the header): the number of the last
// successful build of this job whose description says mutation(full), or ''
// when none of the builds kept has one.
String mutationReference() {
  def b = currentBuild.previousSuccessfulBuild
  int left = 30
  while (b != null && left > 0) {
    if ((b.description ?: '').contains('mutation(full)')) {
      return b.number.toString()
    }
    b = b.previousSuccessfulBuild
    left--
  }
  return ''
}

// Replaces the build description's mutation(incremental) with text.
def describeMutation(String text) {
  currentBuild.description = currentBuild.description.replace('mutation(incremental)', text)
}

// Incremental mutation's plan (ci/mutation-plan.sh, see the header) as a map
// of its key=value lines, or [mode: 'full', reason: ...] when the Mutation
// plan unit made none. The unit's stash carries the reused reports
// (ci-results/mutation-ref) to the gate.
Map mutationPlan() {
  String groups = FULL_MUTATION.collect { "'" + it.dir + '=' + it.lanes + "'" }.join(' ')
  boolean timer = !currentBuild.getBuildCauses('hudson.triggers.TimerTrigger$TimerTriggerCause').isEmpty()
  String weekly = timer ? 'BOARD_MUTATION_WEEKLY_FULL=yes ' : ''
  def u = [name: 'Mutation plan', minutes: 15, maxAttempts: 2,
           body: {
             copyArtifacts projectName: env.JOB_NAME, selector: specific(env.CI_MUTATION_REF), optional: true,
                           filter: 'ci-results/mutation/*.json, ci-results/mutation/unit-verdict.txt, ci-results/mutation/stryker/mutation.json, ci-results/commit.txt, ci-results/release-candidate.json',
                           target: 'mutation-ref-raw', fingerprintArtifacts: false
             int rc = sh(returnStatus: true, script: weekly + 'ci/run.sh ci/mutation-plan.sh mutation-ref-raw ci-results/mutation-ref ci/quality.json ci-results/mutation-plan.txt ' + groups)
             if (rc == 0) {
               mutationPlanText = readFile('ci-results/mutation-plan.txt')
             }
             return rc
           }]
  stage(u.name) {
    // No plan is no failure: the build runs in full instead.
    catchError(buildResult: 'SUCCESS', stageResult: 'FAILURE', catchInterruptions: false) {
      runUnit(u)
    }
  }
  if (!mutationPlanText) {
    return [mode: 'full', reason: 'the Mutation plan unit made no plan']
  }
  def plan = [:]
  mutationPlanText.split('\n').each { line ->
    int i = line.indexOf('=')
    if (i > 0) {
      plan[line.substring(0, i)] = line.substring(i + 1)
    }
  }
  return plan
}

// Full mutation's units, then the gate over their union (see the header).
// With an incremental plan, only the units it gives work run, each over the
// lane list it names, and the gate also merges the reports it reused.
def runFullMutation(Map plan) {
  def selected = FULL_MUTATION.findAll { plan == null || plan['group.' + it.dir] }
  // Thread budget (see the header): nproc/4 workers per unit with four units
  // (the whole host's workers stay nproc), nproc/3 with three, nproc/2 with
  // at most two. Stryker (lane base's unit, after its gremlins) gets half
  // the threads, beside the other units' gremlins.
  String share = selected.size() > 3 ? '4' : selected.size() > 2 ? '3' : '2'
  String fullTune = MUTATION_MEMORY + ' BOARD_MUTATION_WORKERS=$(( $(nproc) / ' + share + ' )) BOARD_MUTATION_TEST_CPU=2' +
                    ' BOARD_MUTATION_STRYKER_CONCURRENCY=$(( $(nproc) / 2 ))'
  def branches = [:]
  selected.each { m ->
    String lanes = plan == null ? m.lanes : plan['group.' + m.dir]
    def u = [name: m.name, minutes: 145, maxAttempts: 1, waitFor: m.waitFor,
             needs: ['web-dist'],
             body: { unitSh(script: fullTune + " ci/run.sh ci/mutation.sh ci-results/mutation-units/${m.dir} ci/quality.json '${lanes}'") }]
    // 4 executors: Stability holds one, the three units without waitFor the rest;
    // the fourth unit waits for Stability's signal (no executor held) and takes its.
    branches[u.name] = unitBranch(u)
  }
  if (branches) {
    parallel branches
  }
  // Runs whatever the units' results: a unit that left no reports fails here
  // as a missing report of every package it owned, and the CI summary still
  // gets one verdict.
  def gate = [name: 'Mutation gate', minutes: 15,
              body: {
                def stashes = selected.collect { it.name } + (plan == null ? [] : ['Mutation plan'])
                stashes.each { name ->
                  try {
                    unstash 'res-' + slug(name)
                  } catch (Throwable e) {
                    echo "no results stashed for ${name}"
                  }
                }
                def dirs = selected.collect { 'ci-results/mutation-units/' + it.dir } + (plan == null ? [] : ['ci-results/mutation-ref'])
                sh(returnStatus: true, script: 'ci/run.sh ci/mutation-merge.sh ci-results/mutation ci/quality.json ' + dirs.join(' '))
              }]
  // No stage of its own: it runs inside the declarative Mutation stage, and its
  // catchError marks that stage red (a stage nested in it would take the mark
  // and leave the Mutation stage green).
  catchError(buildResult: 'FAILURE', stageResult: 'FAILURE') {
    runUnit(gate)
  }
}

// A unit as a parallel branch: its failure fails the stage and the build,
// never the sibling branches.
def unitBranch(Map u) {
  return {
    stage(u.name) {
      unitMarkingStage(u)
    }
  }
}

// A unit that marks the stage it runs in FAILURE when it fails. A unit run
// straight inside a declarative stage (Stability runs, Perf) uses this and no
// stage of its own: catchError's stageResult marks the nearest enclosing stage,
// so a stage opened inside the declarative one takes the mark and the
// declarative stage the stage view shows stays green (build 463's Perf).
def unitMarkingStage(Map u) {
  catchError(buildResult: 'FAILURE', stageResult: 'FAILURE') {
    try {
      if (u.waitFor && env.CI_NIGHTLY == 'true') {
        // A unit that starts only once another has ended, pass or fail: it
        // waits for the signal without holding an executor, so the node
        // request it then makes is not queued behind the one it waits for
        // (the queue cap would end it). Without that unit in the build
        // (CI_NIGHTLY is not set) there is no signal and nothing to wait for.
        waitUntil(initialRecurrencePeriod: 5000) { signals[u.waitFor] == true }
      }
      if (u.after) {
        // A unit that needs another's stash waits for it without holding an
        // executor, and does not run when that unit left no build to use.
        waitUntil(initialRecurrencePeriod: 5000) { signals[u.after] == true }
        if (results[u.after] != 'pass') {
          results[u.name] = 'fail'
          error("${u.name}: not run, the ${u.after} unit it needs did not pass")
        }
      }
      runUnit(u)
    } finally {
      if (u.signal) {
        signals[u.signal] = true
      }
    }
  }
}

@NonCPS
String timingReport() {
  def lines = ['| unit | result | attempt | node | queue (min) | run (min) | outcome |',
               '|------|--------|---------|------|-------------|-----------|---------|']
  attemptLog.keySet().sort().each { name ->
    attemptLog[name].each { a ->
      def q = a.start ? String.format('%.1f', (a.start - a.queued) / 60000.0) : String.format('%.1f', ((a.end ?: nowMs()) - a.queued) / 60000.0)
      def r = a.start ? String.format('%.1f', ((a.end ?: nowMs()) - a.start) / 60000.0) : '-'
      lines << "| ${name} | ${results[name] ?: '?'} | ${a.n} | ${a.node ?: '-'} | ${q} | ${r} | ${a.outcome} |"
    }
  }
  return lines.join('\n') + '\n'
}

pipeline {
  agent none

  options {
    ansiColor('xterm')
    timestamps()
    buildDiscarder(logRotator(numToKeepStr: '30'))
    // Never two builds of a branch at once: a newer push build stops a running
    // push build (it ends ABORTED, endSuperseded()), and waits behind a
    // nightly or parameterized one.
    disableConcurrentBuilds(abortPrevious: supersedable())
    // A backstop only: every unit has its own bound. Core (Suite's 120 on a nightly or E2E's 60
    // minutes on a push build at worst, then Quality), the mutation plan, a 145-minute
    // mutation unit after a stability wait, the gate, and Perf; a nightly
    // takes about an hour (incremental) to 130 minutes (full).
    timeout(time: 300, unit: 'MINUTES')
    copyArtifactPermission('/village-hall/release,/village-hall/ci/*')
  }

  parameters {
    booleanParam(name: 'EXTENDED', defaultValue: false,
                 description: 'Extended CI: -race, fresh vulnerability databases, then the stability runs')
    booleanParam(name: 'MUTATION', defaultValue: false,
                 description: 'Mutation testing in diff mode: only the lines changed since the merge base with main (on main: since HEAD~1), after Core (beside Stability if extended)')
    booleanParam(name: 'MUTATION_FULL', defaultValue: false,
                 description: 'Full mutation testing: every package and Stryker in four parallel units and one gate (145-minute limit per unit), as the nightly build of main does on Sundays')
    choice(name: 'MUTATION_MODE', choices: ['incremental', 'full'],
           description: 'Mutation of the nightly of main (the timer, or EXTENDED=true on main): incremental reuses the last full run\'s reports of every package no change since could reach and runs the rest (full on Sundays, with no full run to reuse, or when a shared input changed); full runs every package')
  }

  triggers {
    cron(env.BRANCH_NAME == 'main' ? '17 0 * * *' : '')
  }

  environment {
    BOARD_CI_OUT = 'ci-results'
    BOARD_CI_CACHE_VOLUME = 'board-go-cache-jenkins'
    BOARD_CI_RUN_URL = "${env.BUILD_URL}"
    BOARD_CI_BUILD_NAME = "${env.JOB_NAME} #${env.BUILD_NUMBER}"
  }

  stages {
    stage('Core') {
      steps {
        script {
          boolean timer = !currentBuild.getBuildCauses('hudson.triggers.TimerTrigger$TimerTriggerCause').isEmpty()
          boolean nightly = params.EXTENDED || timer
          env.CI_NIGHTLY = nightly ? 'true' : 'false'
          // Mutation's mode (see the header): MUTATION_FULL forces full, the
          // nightly of main runs MUTATION_MODE, MUTATION alone is diff mode.
          boolean nightlyMutation = timer || (params.EXTENDED && env.BRANCH_NAME == 'main')
          String mode = params.MUTATION_FULL ? 'full' : nightlyMutation ? (params.MUTATION_MODE ?: 'incremental') : params.MUTATION ? 'diff' : ''
          if (mode == 'incremental') {
            env.CI_MUTATION_REF = mutationReference()
            if (!env.CI_MUTATION_REF) {
              echo 'incremental mutation: no successful full run to reuse; mutation runs in full'
              mode = 'full'
            }
          }
          env.CI_MUTATION = mode ? 'true' : 'false'
          env.CI_MUTATION_MODE = mode ?: 'diff'
          env.BOARD_CI_GO_EXTRA_FLAGS = nightly ? '-race' : ''
          env.BOARD_E2E_WORKERS = "${E2E_WORKERS}"
          def lanes = ['core'] + (nightly ? ['stability'] : []) + (env.CI_MUTATION == 'true' ? ["mutation(${env.CI_MUTATION_MODE})"] : [])
          currentBuild.description = 'int21h-ws: ' + lanes.join(' + ') + (nightly ? ' (-race)' : '')
          def units = []
          // gofmt, go vet, tidy drift, golangci-lint.
          units << [name: 'Lint', minutes: 30, cpus: 2, body: { sh(returnStatus: true, script: 'ci/run.sh ci/lint.sh') }]
          // The web UI, built once per build (R9 l): ci/web-build.sh writes
          // internal/webui/dist, which the unit stashes as web-dist. Suite, E2E and
          // Quality (needs, below) wait for it and unstash it, and run no web build
          // of their own (ci/suite.sh finds the build's marker), and the Image unit's
          // image embeds it too (ci/image-build.sh passes it as the Dockerfile's named
          // context `web`).
          units << [name: 'Web UI', minutes: 15, cpus: 2, signal: 'Web UI',
                    body: { sh(returnStatus: true, script: 'ci/run.sh ci/web-build.sh') },
                    extraStash: { stash name: 'web-dist', includes: 'internal/webui/dist/**', allowEmpty: true }]
          // Everything but Playwright: Vitest, the Go passes and the merged files
          // (BOARD_CI_PLAYWRIGHT=skip, ci/suite.sh header), on the stashed web build.
          units << [name: 'Suite', minutes: nightly ? 120 : 45, cpus: 4, signal: 'Suite', after: 'Web UI', needs: ['web-dist'], sample: true, samples: 'load-samples-suite.txt',
                    body: { unitSh(script: 'BOARD_CI_PLAYWRIGHT=skip ci/run.sh ci/suite.sh') }]
          // Playwright alone (BOARD_CI_PLAYWRIGHT=only): every spec, on
          // E2E_WORKERS workers, run once with no repeat of a failed run. 60 minutes on every build:
          // the slowest recorded run at most 70 % of it (header, board-64).
          units << [name: 'E2E', minutes: 60, cpus: 3, signal: 'E2E', sample: true, after: 'Web UI', needs: ['web-dist'], samples: 'load-samples.txt',
                    body: { unitSh(script: 'BOARD_CI_PLAYWRIGHT=only ci/run.sh ci/suite.sh') }]
          // Both platforms cross-built and never pushed; the amd64 image is run
          // and probed. The root Dockerfile is built once per architecture, by the
          // one ci/image-build.sh below: the release dry run (ci/release-check.sh)
          // reuses that build's OCI tar and docker-save tar and builds no image of
          // its own (ci/repocheck imagebuildonce_test.go). It also unstashes the Web UI
          // unit's build, so the image (ci/image-build.sh's named context `web`) and the dry
          // run's release binaries embed it and nothing builds the UI again
          // (ci/release-build.sh).
          units << [name: 'Image', minutes: 30, cpus: 1, signal: 'Image', after: 'Web UI', needs: ['web-dist'],
                    body: {
                      int rc = sh(returnStatus: true, script: 'ci/image-build.sh "$BOARD_CI_OUT/board-image.tar" && ci/image-check.sh "$BOARD_CI_OUT"')
                      if (rc != 0) {
                        return rc
                      }
                      // The release dry run (SPEC 12.5): every asset built at this commit and
                      // checked, nothing published.
                      sh(returnStatus: true, script: 'ci/release-check.sh "$BOARD_CI_OUT"')
                    },
                    extraStash: { stash name: 'image', includes: 'ci-results/board-image.tar,ci-results/board-image-oci.tar', allowEmpty: true }]
          units << [name: 'Allure smoke', minutes: 15, cpus: 1,
                    body: {
                      sh(returnStatus: true, script: '''
                        set -e
                        mkdir -p allure-smoke/fixture/allure-results
                        BOARD_ALLURE_FIXTURE_OUT=/w/allure-smoke/fixture/allure-results \
                          ci/run.sh go test -count=1 -run '^TestAllureFormatterWritesResultsForAFixtureRun$' ./features/
                        ALLURE_CACHE_DIR="$HOME/.cache/board-allure" ci/allure-smoke.sh allure-smoke/fixture allure-smoke/report
                      ''')
                    }]
          def branches = [:]
          units.each { u -> branches[u.name] = unitBranch(u) }
          // The quality gates read Suite's coverage, E2E's results and Image's tar: wait for all three.
          branches['Quality'] = {
            stage('Quality') {
              waitUntil(initialRecurrencePeriod: 15000) { signals['Suite'] == true && signals['E2E'] == true && signals['Image'] == true }
              catchError(buildResult: 'FAILURE', stageResult: 'FAILURE') {
                env.QUALITY_RESULT = 'failing'
                // A unit that left no stash at all (it never got a node, or its
                // agent was lost before the partial stash) is named here, instead
                // of Quality failing on its missing stash. A unit that failed or
                // was cut has a stash, and Quality's units section names it.
                def lost = ['Suite', 'E2E', 'Image'].findAll { !stashedUnits[it] }
                if (lost) {
                  results['Quality'] = 'fail'
                  error('Quality: no results to read from ' + lost.join(', ') + ' (' +
                        lost.collect { it + ': ' + (results[it] ?: 'no result') + ', ' + (attemptLog[it] ? attemptSummary(attemptLog[it]) : 'no attempt') }.join('; ') + ')')
                }
                runUnit([name: 'Quality', minutes: 30, cpus: 4, needs: ['res-suite', 'res-e2e', 'res-image', 'image', 'web-dist'],
                         body: {
                           if (env.CI_NIGHTLY == 'true') {
                             // Nightly only (concurrent builds share the volume): fresh govulncheck
                             // data, and the Go build cache bounded by BOARD_CI_GOCACHE_MAX_MB.
                             sh "ci/run.sh sh -c 'rm -rf /go-cache/xdg-cache/govulncheck && ci/gocache-trim.sh'"
                           }
                           // Quality builds no web UI: it unstashes the Web UI unit's dist
                           // (needs above). It runs `npm ci` only because crap-ts and the
                           // openapi gates read web/node_modules, which Suite installed in
                           // its own workspace, not this one.
                           int rc = sh(returnStatus: true, script: "ci/run.sh sh -c '[ -d web/node_modules ] || (cd web && npm ci --no-audit --no-fund)'")
                           if (rc != 0) {
                             return rc
                           }
                           int gates = sh(returnStatus: true, script: 'ci/run.sh ci/quality.sh "$BOARD_CI_OUT" ci/quality.json --mutation-deferred')
                           // The gates' own status, for ci/cause.sh: a unit failure that
                           // ci/pkgtime's trusted-load line explains is a timing cause only when
                           // the gates passed (quality-gates-rc.txt is 0).
                           writeFile file: "${env.BOARD_CI_OUT}/quality-gates-rc.txt", text: "${gates}\n"
                           // R9 e: the Suite unit's Go junit holds each budgeted package
                           // (ci/pkgtime/budgets.json) to its test time; the gates above and
                           // this check both run, and either failing fails the unit.
                           // A -race build (nightly, EXTENDED) is held to ci/pkgtime/budgets-race.json,
                           // R9 e's 110 s (raised once, by operator ruling,): the race detector's slowdown is not the package's.
                           // -load names the Suite unit's samples (ci-results/load-samples-suite.txt) and
                           // makes the plain budget hard under trusted load (no row's load1 over 12): an
                           // overrun then fails the unit. Under untrusted load (a row over 12) it is an
                           // "advisory: over budget under load <max load1>" line, and with no samples file
                           // or no row the load is unknown and the check fails. The -race budget is
                           // advisory in every case (operator ruling: the detector's slowdown is not the
                           // package's); -race only names it in the advisory line. A missing testsuite fails.
                           // ci/goexec.sh (go build, then run) keeps pkgtime's own status, which go run
                           // would make 1: 3 is a failure on the trusted budget verdict alone, the unit's
                           // fail:3 that ci/cause.sh reads as a timing cause; any other failure is 1.
                           String budgetsFile = (env.BOARD_CI_GO_EXTRA_FLAGS ?: '').contains('-race') ? 'ci/pkgtime/budgets-race.json' : 'ci/pkgtime/budgets.json'
                           String raceFlag = budgetsFile.contains('-race') ? '-race' : ''
                           int budgets = sh(returnStatus: true, script: "ci/run.sh ci/goexec.sh ./ci/pkgtime -junit \"\$BOARD_CI_OUT/junit-go.xml\" -budgets ${budgetsFile} -load \"\$BOARD_CI_OUT/load-samples-suite.txt\" ${raceFlag}")
                           gates != 0 ? gates : budgets
                         }])
                env.QUALITY_RESULT = results['Quality'] == 'fail' ? 'failing' : 'passing'
              }
            }
          }
          parallel branches
        }
      }
    }

    stage('Stability and Mutation') {
      parallel {
        stage('Stability') {
          when {
            beforeAgent true
            expression { env.CI_NIGHTLY == 'true' && currentBuild.currentResult != 'FAILURE' }
          }
          steps {
            script {
              // One unit, so one executor: the three runs side by side in it,
              // each in its own clone of the checkout (its own tree and
              // TMPDIR; Postgres testcontainers get random host ports), each
              // its own stage and log (ci-results/stability/run-<i>/). The
              // unit fails when any run fails, with no rerun of the three runs;
              // stability.sh prints only at the end (11 min each).
              def u = [name: 'Stability runs', minutes: 40, signal: 'Stability',
                       needs: ['web-dist'],
                       body: {
                         sh '''
                           set -e
                           for i in 1 2 3; do
                             rm -rf "stability-$i" "$BOARD_CI_OUT/stability/run-$i"
                             git clone -q --local --no-checkout . "stability-$i"
                             git -C "stability-$i" checkout -q --detach "$BOARD_CI_SHA"
                             # As the checkout: its remote URL and origin/* refs.
                             git -C "stability-$i" fetch -q --no-tags .. '+refs/remotes/*:refs/remotes/*'
                             git -C "stability-$i" remote set-url origin "$(git remote get-url origin)"
                             # The web build the Web UI unit stashed (unstashed into this
                             # workspace by `needs`): internal/server's UI tests read it, and
                             # a clone carries only tracked files.
                             # The clone already holds dist/ (the tracked .gitkeep), so copy the
                             # directory's contents: `cp -a dist dist` would nest it as dist/dist.
                             mkdir -p "stability-$i/internal/webui/dist"
                             cp -a internal/webui/dist/. "stability-$i/internal/webui/dist/"
                             mkdir -p "$BOARD_CI_OUT/stability/run-$i"
                           done
                         '''
                         // Run 3 at go test -parallel 1 (ci/stability.sh, BOARD_STABILITY_PARALLEL):
                         // a test racing a wall-clock instant against its queue time fails there every time.
                         def rcs = [:]
                         def runs = [:]
                         // A list, not 1..3: an IntRange is not serializable in CPS.
                         [1, 2, 3].each { i ->
                           runs["Stability ${i}"] = {
                             stage("Stability ${i}") {
                               rcs[i] = sh(returnStatus: true, script: "cd stability-${i} && ${i == 3 ? 'BOARD_STABILITY_PARALLEL=1 ' : ''}TMPDIR=\"\$WORKSPACE/\$BOARD_CI_OUT/stability/run-${i}\" ci/stability.sh 1")
                               if (rcs[i] != 0) {
                                 // The run's stage turns red; the unit judges the build.
                                 catchError(buildResult: 'SUCCESS', stageResult: 'FAILURE') {
                                   error("Stability ${i}: ci/stability.sh exited ${rcs[i]}")
                                 }
                               }
                             }
                           }
                         }
                         parallel runs
                         def failed = [1, 2, 3].findAll { rcs[it] != 0 }
                         echo(failed ? "stability: run ${failed.join(', ')} failed" : 'stability: all three runs passed')
                         return failed ? 1 : 0
                       }]
              unitMarkingStage(u)
              env.STABILITY_RESULT = results['Stability runs'] == 'pass' ? 'passing' : 'failing'
            }
          }
        }

        stage('Mutation') {
          when {
            beforeAgent true
            expression { env.CI_MUTATION == 'true' && currentBuild.currentResult != 'FAILURE' }
          }
          steps {
            script {
              // The worker and CPU split is read by ci/mutation.sh before it
              // scrubs BOARD_*, and ci/run.sh forwards only BOARD_* into its
              // container.
              String tune = MUTATION_MEMORY + ' BOARD_MUTATION_WORKERS=$(( $(nproc) / 2 )) BOARD_MUTATION_TEST_CPU=2'
              if (env.CI_MUTATION_MODE == 'incremental') {
                def plan = mutationPlan()
                if (plan.mode == 'incremental') {
                  describeMutation("mutation(incremental: ${plan.run} run, ${plan.reused} reused from #${env.CI_MUTATION_REF})")
                  runFullMutation(plan)
                } else {
                  echo "incremental mutation runs in full: ${plan.reason}"
                  env.CI_MUTATION_MODE = 'full'
                  describeMutation("mutation(full) [${plan.reason}]")
                  runFullMutation(null)
                }
              } else if (env.CI_MUTATION_MODE == 'full') {
                runFullMutation(null)
              } else {
                def u = [name: 'Mutation diff', minutes: 45,
                         needs: ['web-dist'],
                         body: {
                           mutationBase = mutationDiffBase()
                           currentBuild.description = currentBuild.description.replaceAll('mutation\\(diff[^)]*\\)', "mutation(diff ${mutationBase.take(7)})")
                           sh(returnStatus: true, script: "BOARD_MUTATION_DIFF=${mutationBase} " + tune +
                                                          ' ci/run.sh ci/mutation.sh ci-results/mutation ci/quality.json all')
                         }]
                // The declarative Mutation stage is its stage: a red unit marks it.
                catchError(buildResult: 'FAILURE', stageResult: 'FAILURE') {
                  runUnit(u)
                }
              }
            }
          }
        }
      }
    }

    stage('Perf') {
      when {
        beforeAgent true
        expression { env.CI_NIGHTLY == 'true' && env.STABILITY_RESULT == 'passing' }
      }
      steps {
        script {
          // Perf (SPEC 14, R14): the harness against the real binary, 30
          // minutes (about 4 on int21h-ws). It runs after the stability and
          // mutation units, alone on the agent: its p99 and RSS gates measure
          // the product, not suites or mutants running beside it. Its failure
          // fails the build like any unit's; perf.json is archived with the
          // rest. The body calls sh directly, not unitSh, so it runs under
          // ci/loadsample.sh itself (as unitSh does for Suite and E2E), into a
          // samples file of its own: the report unstashes res-perf beside
          // res-suite and res-e2e into one ci-results/, and a shared name would
          // be overwritten. The report archives it (ci-results/**/*.txt).
          // The unit's exit status is the judge's (ci/perf/judge), a step of its
          // own AFTER ci/loadsample.sh has exited: the sampler writes its closing
          // row when the sampled command ends, so a judge inside that command
          // would miss it. The harness measures and fails only on a measurement
          // it could not take; the judge applies the trusted/untrusted/unknown
          // load cases to the latency and throughput gates (idle RSS stays hard)
          // and writes the case and the maximum load1 into perf.json. A failed
          // harness fails the unit whatever the judge says. ci/goexec.sh (go
          // build, then run) keeps the judge's own status, which go run would
          // make 1: 3 is a failure on the trusted budget verdict alone, written
          // into perf.json first, the unit's fail:3 that ci/cause.sh reads as a
          // timing cause (with the harness's recorded status at 0); any other failure,
          // perf.json that cannot be written back among them, is 1.
          def perf = [name: 'Perf', minutes: 30,
                      body: { sh(returnStatus: true, script: '''
rc=0
ci/loadsample.sh "$BOARD_CI_OUT/load-samples-perf.txt" -- ci/run.sh ci/perf.sh "$BOARD_CI_OUT" || rc=$?
echo "$rc" > "$BOARD_CI_OUT/perf-harness-rc.txt"
ci/run.sh ci/goexec.sh ./ci/perf/judge -dir "$BOARD_CI_OUT" -load "$BOARD_CI_OUT/load-samples-perf.txt" || { j=$?; [ "$rc" -ne 0 ] || rc=$j; }
exit $rc
''') }]
          unitMarkingStage(perf)
        }
      }
    }
  }

  post {
    always {
      script {
        // Superseded (R8), whether or not a unit saw the stop (NOT_BUILT is
        // the result Jenkins stops it with, and nothing else here sets it):
        // ABORTED, and no report, so the build ends before Jenkins kills it and
        // frees its executor for the newer build, which reports this branch.
        if (isSuperseded() || currentBuild.currentResult == 'NOT_BUILT') {
          endSuperseded()
          echo timingReport()
          return
        }
        // The report on one pool node over every unit's stash.
        try {
          timeout(time: 30, unit: 'MINUTES') {
            node(AMD) {
              try {
                sh 'rm -rf ci-results ci-summary allure-report previous'
                // The report runs the build's own scripts (ci/flakygate.sh, ci/cause.sh,
                // ci/jenkins-report.sh), so it checks out the build's revision: a
                // report workspace no unit used holds no checkout at all, and one a
                // unit used may hold another build's.
                checkout scm
                // Plain lists: a map's key view is not serializable across steps.
                for (String name : attemptLog.collect { it.key }) {
                  try {
                    unstash 'res-' + slug(name)
                  } catch (Throwable e) {
                    echo "no results stashed for ${name}"
                  }
                }
                // A flaky list or a leg-divergence list with a line in it fails
                // the build (ci/flakygate.sh), whatever else the report does.
                catchError(buildResult: 'FAILURE', stageResult: 'FAILURE') {
                  sh 'ci/flakygate.sh "$BOARD_CI_OUT"'
                }
                writeFile file: 'ci-results/distributed/timing.md', text: timingReport()
                echo timingReport()
                // A failed build's description gets its cause line (ci/summary.sh --cause,
                // which prints ci/cause.sh's line whole, from the records the units
                // wrote: timing.md, pkgtime.txt, perf.json, the flaky lists): every
                // cause that applies, in the order test, timing, flaky, infra, joined
                // by ", ". It runs on the agent itself (a POSIX shell, grep and awk;
                // no CI image, no Docker), so a build that failed on infrastructure
                // still gets its cause. Never fatal to the report.
                if (currentBuild.currentResult == 'FAILURE') {
                  try {
                    String cause = sh(returnStdout: true, script: 'ci/summary.sh --cause "$BOARD_CI_OUT"').trim()
                    if (cause) {
                      currentBuild.description = (currentBuild.description ?: '') + ' | ' + cause
                    }
                  } catch (Throwable e) {
                    echo "cause not derived: ${e}"
                  }
                }
                junit testResults: 'ci-results/junit-merged/*.xml', allowEmptyResults: true,
                      skipMarkingBuildUnstable: true, skipPublishingChecks: true
                // The history of the newest build that ran this report (historyBuild).
                String historyFrom = historyBuild()
                try {
                  copyArtifacts projectName: env.JOB_NAME, selector: historyFrom ? specific(historyFrom) : lastCompleted(),
                                filter: 'allure-history/**', target: 'previous', optional: true, fingerprintArtifacts: false
                } catch (Throwable e) {
                  echo "allure history from build ${historyFrom} not copied (${e}): from the last completed build instead"
                  copyArtifacts projectName: env.JOB_NAME, selector: lastCompleted(), filter: 'allure-history/**',
                                target: 'previous', optional: true, fingerprintArtifacts: false
                }
                catchError(buildResult: 'UNSTABLE', stageResult: 'FAILURE') {
                  sh 'ALLURE_CACHE_DIR="$HOME/.cache/board-allure" ci/jenkins-report.sh "$BOARD_CI_OUT" previous/allure-history'
                }
                publishHTML([reportName: 'Allure', reportDir: 'allure-report', reportFiles: 'index.html',
                             keepAll: true, alwaysLinkToLastBuild: true, allowMissing: true])
                publishHTML([reportName: 'CI summary', reportDir: 'ci-summary', reportFiles: 'index.html',
                             keepAll: true, alwaysLinkToLastBuild: true, allowMissing: true])
                def testsBadge = addEmbeddableBadgeConfiguration(id: 'tests', subject: 'tests', status: 'not run', color: 'lightgrey')
                def coverageBadge = addEmbeddableBadgeConfiguration(id: 'coverage', subject: 'coverage', status: 'not run', color: 'lightgrey')
                def qualityBadge = addEmbeddableBadgeConfiguration(id: 'quality', subject: 'quality', status: 'not run', color: 'lightgrey')
                if (env.QUALITY_RESULT) {
                  qualityBadge.setStatus(env.QUALITY_RESULT)
                  qualityBadge.setColor(env.QUALITY_RESULT == 'passing' ? 'brightgreen' : 'red')
                }
                if (fileExists('ci-summary/counts.txt')) {
                  def c = [:]
                  readFile('ci-summary/counts.txt').split('\n').each { line ->
                    def i = line.indexOf('=')
                    if (i > 0) {
                      c[line.substring(0, i)] = line.substring(i + 1).trim()
                    }
                  }
                  if (c.pass) {
                    def text = 'Tests: ' + c.pass + ' passed, ' + c.fail + ' failed, ' + c.skip + ' skipped, ' + c.flaky + ' flaky'
                    if (c.coverage) {
                      text += '; unit coverage ' + c.coverage
                    }
                    def ok = c.fail == '0'
                    testsBadge.setStatus(ok ? c.pass + ' passed' : c.fail + ' failed')
                    testsBadge.setColor(ok ? 'brightgreen' : 'red')
                    if (c.coverage) {
                      def pct = c.coverage.replace('%', '').toDouble()
                      coverageBadge.setStatus(c.coverage)
                      coverageBadge.setColor(pct >= 80 ? 'brightgreen' : pct >= 60 ? 'yellow' : 'red')
                    }
                    addSummary(icon: ok ? 'symbol-checkmark-circle-outline plugin-ionicons-api'
                                        : 'symbol-close-circle-outline plugin-ionicons-api',
                               text: text + ' (<a href="' + env.BUILD_URL + 'Allure/">Allure</a>, ' +
                                     '<a href="' + env.BUILD_URL + 'CI_20summary/">CI summary</a>)')
                  }
                }
                // ci/attempts-summary.sh's line, via ci/jenkins-report.sh: the
                // infrastructure attempts, naming each queue wait past the cap.
                String infraAttempts = fileExists('ci-summary/attempts.txt') ? readFile('ci-summary/attempts.txt').trim() : ''
                addSummary(icon: 'symbol-time-outline plugin-ionicons-api',
                           text: 'Distributed: ' + attemptLog.size() + ' units on ' +
                                 attemptLog.values().flatten().collect { it.node }.findAll { it }.unique().sort().join(', ') +
                                 (infraAttempts ? '; ' + infraAttempts : '') +
                                 ' (<a href="' + env.BUILD_URL + 'artifact/ci-results/distributed/timing.md">timing</a>, ' +
                                 '<a href="' + env.BUILD_URL + 'CI_20summary/">unit attempts</a>)')
                // The commit, for a later incremental mutation run that reuses
                // this build's reports (ci/mutation-plan.sh).
                if (commitSha) {
                  writeFile file: 'ci-results/commit.txt', text: commitSha + '\n'
                }
                archiveArtifacts artifacts: 'ci-results/**/*.txt, ci-results/**/*.xml, ci-results/**/*.out, ci-results/*.cdx.json, ci-results/mutation/*.json, ci-results/mutation/stryker/mutation.json, ci-results/stability/**/*.log, ci-results/perf.json, ci-results/distributed/**, ci-summary/**, allure-history/**',
                                 allowEmptyArchive: true
                if (currentBuild.currentResult == 'SUCCESS' && env.BRANCH_NAME == 'main') {
                  writeFile file: 'ci-results/release-candidate.json',
                            text: '{"commit": "' + commitSha + '", "build_url": "' + env.BUILD_URL +
                                  '", "build_number": ' + env.BUILD_NUMBER + '}\n'
                  archiveArtifacts artifacts: 'ci-results/release-candidate.json', fingerprint: true
                }
              } finally {
                wipeWorkspace()
              }
            }
          }
        } catch (Throwable e) {
          echo "report failed: ${e}"
          echo timingReport()
        }
      }
    }
    cleanup {
      script {
        def watched = env.BRANCH_NAME == 'main' || env.CI_NIGHTLY == 'true' || env.CI_MUTATION == 'true'
        // agent none: notifyTelegram's sh needs a workspace.
        try {
          timeout(time: 10, unit: 'MINUTES') {
            node(AMD) {
              try {
                notifyTelegram(notifyOn: 'ALL', silent: watched ? null : true,
                               extra: 'distributed' + (env.CI_NIGHTLY == 'true' ? ', extended lane' : '') +
                                      (env.CI_MUTATION == 'true' ? ", mutation(${env.CI_MUTATION_MODE})" : ''))
              } finally {
                wipeWorkspace()
              }
            }
          }
        } catch (Throwable e) {
          echo "notifyTelegram: no node: ${e}"
        }
      }
    }
  }
}
