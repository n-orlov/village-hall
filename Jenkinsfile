// board CI on the homelab Jenkins: multibranch job village-hall/ci (see docs/ci.md).
//
// Distributed pipeline: every test stage is a "unit" that runs as its own
// parallel branch with its own retries and timing, instead of one stage after
// another. Every unit takes its node through one wrapper, runUnit, and
// ci/repocheck fails on a unit that calls node() itself. Labels are settings of
// the site with defaults, never literals inside a node(): BOARD_CI_POOL_LABEL
// (default 'village-hall-test && docker') is the pool; BOARD_CI_AMD64_LABEL
// and BOARD_CI_ARM64_LABEL (default the pool's amd64 and arm64 nodes) are its
// two architectures; BOARD_CI_DOCKER_LABEL (default the pool's nodes of 8 GB
// or more) is where a shard of the docker class runs; Perf asks for a node of
// both the arm64 and the docker label.
//
// Bounds (R5). A unit's bound starts when its node starts it; time queued for
// a node is not part of it, is not a failure and uses no try. By kind
// (BOUND_MINUTES): a test shard 20 minutes, a Stability run 60, a mutation unit
// (Go or Stryker) 120; every other lane keeps the minutes it declares below. A push build
// has an outer limit of 3 hours, an extended one (the nightly timer, or
// EXTENDED, MUTATION or MUTATION_FULL) of 300 minutes; a build that reaches it
// names the units still waiting in its description. Go's own test alarm in a
// shard (ci/shard.sh, 25 minutes, 40 for a go shard with -race) is longer than the shard
// bound, so a slow node ends as a timed-out shard that moves, not as a failed
// test.
//
// Retries (R5). ci/attempt-class.sh says what ended a try that did not pass and
// whether the unit gets another, at most 3 in all:
//   - retried: the agent lost or silent, Docker unavailable, the disk full,
//     checkout, the toolchain image or an unstash failed, the bound reached, the
//     race detector unable to run on the node's kernel.
//     The unit ends red as "timed out on 3 nodes" or "infrastructure: <cause>
//     on 3 nodes";
//   - never retried: the unit's command fails (outcome fail:<exit status>), and
//     an abort by a person or a newer build, one that lands in a try's cleanup
//     included (stopsBuild(); the cleanup's own timeout is not an abort). An
//     interruption is an abort unless every cause it names is a timeout or a
//     lost agent (interruptionStatus()): the forced termination that follows an
//     abort names none.
// A unit whose command asks for another run (runUnit's again: Perf, when its
// judge wants one) gets one, which is no failure but one of its 3 tries, on a
// node none of its tries used, whatever is online.
// Each new try excludes every node the unit has failed on (ci/node-label.sh:
// (<pool>) && !"<node>"), unless no other node of its pool is online
// (labelNodes, from the homelab library). The two scripts are read from the
// build's commit (readTrusted) and run on the try's own node, or on another
// node of the pool when that one was lost. When neither can run them,
// unjudgedVerdict retries the try with the same cause and count, and nextLabel
// excludes the same nodes by the same rule. A command's output reaches the
// classifier through ci/unit-step.sh; a failed command whose log its own node
// can no longer read is retried as "log not read", since a full disk is one
// reason for that.
// The colour (R7): the build is SUCCESS when every lane and shard ended green,
// and so did Quality, each Stability and Perf unit, each mutation unit and the
// Mutation gate the build ran, whatever was retried, and FAILURE otherwise, one
// stopped at its outer limit too (withinOuterLimit(), cause: timeout); it is
// never UNSTABLE (a superseded or aborted build ends ABORTED). A failed
// Mutation plan fails no build: mutation runs in full instead. A failed
// mutation unit or Mutation gate fails the build and does not stop Perf. A
// leg-divergence list
// (ci-results/leg-divergence.txt: SQLite and Postgres gave different final
// answers) fails the build in the report (ci/flakygate.sh); a flaky list fails
// nothing. A report that cannot be made does not change the colour. The CI
// summary page lists, in this order, what failed and why, what passed on a
// second node or on Playwright's retry, the infrastructure retries and the
// timing table (ci/summary.sh); a failed build's description gets the line
// "cause: ..." with test, gate, infrastructure or timeout (ci/cause.sh).
// The published summaries name every infrastructure try:
// ci/attempts-summary.sh reads the timing table, ci/jenkins-report.sh puts its
// "Unit attempts" section (unit, attempt, node, queue, outcome, reason) on the
// CI summary page and its line ("3 infrastructure attempts") in
// ci-summary/attempts.txt, which the build page's "Distributed" line carries.
// Each try labels its containers with the id ci/attempt-id.sh prints (job,
// build, unit, attempt) and removes them by it.
// Superseded builds (R4, R8): a branch runs one build at a time, and a newer
// push build of it stops the older push build. Every build takes the branch's
// turn, a lock named after the job (the pipeline's lock option; the outer limit
// starts with the turn, so the wait is no part of it), and holds it until it ends,
// its notification sent. So a build started while another one of the branch
// runs, the nightly (the timer) too, waits for that one to end and aborts
// nothing.
// disableConcurrentBuilds is not used: under its abortPrevious, which only the
// running build can set, any newer build stops the running one, the nightly as
// well. Instead a push build (supersedable(): a branch push event or branch
// indexing, no timer, and EXTENDED, MUTATION and MUTATION_FULL all false)
// watches for a newer push build of its branch (newerPushBuild()) beside each
// thing it does, its Core phase (the only phase it runs), its report and its
// notification, and stops itself (untilSuperseded()); each watch looks once
// more when its work is done, so the last look is the build's last step. One
// that already has a newer push build when its turn comes does no work. A
// nightly, a parameterized build and a build started by hand stop nothing, and
// a push stops neither a nightly nor a parameterized build. A superseded build
// ends ABORTED, not FAILURE or NOT_BUILT: the watch's failFast interrupts the
// work beside it, isSuperseded() knows why and remembers it for the rest of the
// build.
// endStatus() lets the stop propagate, so no unit retries it, and no attempt it
// cut short is rerun or judged. The units run side by side, so one may see the
// stop while another judges a failed try, reads the online nodes or has not
// started yet: each looks right before it asks for a node, and again when it
// gets one (stopSuperseded()). The watch, the attempt that sees the stop, or
// post { always } sets ABORTED (endSuperseded(): the worst result, so nothing
// later lowers it, and the description says superseded). Every attempt's
// finally removes its containers by the attempt id, and a superseded build
// skips the report and the notification (the newer build has its own), so it
// ends at once and gives up its turn and executors; the next report takes the
// Allure history from the newest build that is neither ABORTED nor NOT_BUILT
// (historyBuild()). Nothing reads the interruption's result, which the script
// sandbox refuses.
// Second opinion (R6). A shard whose tests failed writes, on the node that ran
// it, the tests to run again (ci/shardmerge -second; none when the shard is red
// at once: more than 10 of them, a build error, a gate, a failure naming no
// test) and stashes them as select-<shard>. runShard then runs them in a unit of
// its own, "<shard> second opinion", through runUnit: the shard's bound, never
// the node the tests failed on, whatever is online (secondLabel(): with no other
// node online it waits for one, which uses no try and no bound), infrastructure
// retries of its own and no further second opinion. A shard pinned to amd64
// uses another amd64 node, or with none online any other node of its class. It
// runs inside the shard's branch of the map, so the shard has ended for Quality
// and the report only when it has. ci/shardmerge -verdict writes
// second-opinion-<shard>.tsv, archived as soon as the run ends; the shard is
// green when every failed test passed, else red.
// Each try reports node, queue time and run time; the build page gets a
// per-unit timing table (ci-results/distributed/timing.md).
//
// Each unit checks out the build's commit in its own workspace, provides the
// toolchain image as board-ci:<hash of its inputs> (ci/jenkins-image.sh: pulled
// from the site's registry when BOARD_CI_REGISTRY is set, else built, or on a
// failed pull built; cached by the Docker daemon), runs,
// removes the sibling containers it labelled (ci/cleanup-containers.sh:
// ralphd.run=<attempt id>, by exact ID; the id names the job, so another
// branch's build with the same number never matches) and stashes its
// ci-results.
//
// Image names (R9, ci/image-name.sh): a node's Docker daemon is shared by the
// builds that run on it. The toolchain image's tag is the hash of its inputs, so
// a build with other inputs cannot replace it; the product image of the image
// lanes is board:ci-<job>-<hash>-<build number>, and Image build and Deployed
// check remove that tag, and no other, when they end. The Two builds lane shows
// on a node that shards of two builds run beside each other and that the
// cleanup of one leaves the other's containers (ci/two-builds-check.sh;
// docs/ci.md "Two builds on a node").
//
// The web UI is built once per build (R9 l): the Web UI unit runs
// ci/web-build.sh (`npm ci`, `npm run build` into internal/webui/dist, a marker
// file beside it) and stashes dist as web-dist. The shards, Image build, Release
// dry run and Quality unstash it (`needs`); the shards and the image lanes do not
// run when it failed.
// The extended lane's units (Stability runs and the mutation
// units) unstash it as well: internal/server's UI tests need it.
// ci/shard.sh and the release dry run (ci/release-build.sh) find the marker and
// run no `npm run build`. Quality runs `npm ci` only because crap-ts and the
// openapi gates read web/node_modules. The Image build lane's image embeds that same
// build, on both architectures: ci/image-build.sh hands dist to the root
// Dockerfile as the named build context `web`, which replaces the Dockerfile's
// `web` stage, so the image runs no web build either (a standalone
// `docker build .` has no marker and builds the UI in the Dockerfile's
// `webbuild` stage). ci/repocheck webbuildonce_test.go pins the stash reuse and
// webbuildimage_test.go the image path.
//
// The map (R4). Core publishes the toolchain image of each architecture
// (ci/image-publish.sh, which builds nothing when the registry holds the tag
// of the image's inputs, or when the site has no registry) and builds the web
// UI, then starts every lane and every shard of ci/shards.json in one parallel
// map (runMap): Lint and Vitest and each `light` shard on any pool node, each
// `docker` shard on a node of 8 GB or more, a shard with a pinned member on an
// amd64 node of its class, and on amd64 Allure smoke and the three image lanes:
// Image build, then, beside each other, Deployed check and Release dry run,
// which wait for Image build alone; and Two builds on a node of 8 GB or more.
// The same map holds the Stability units of an
// extended or nightly build and the Go mutation and Stryker units of a mutation
// build (MUTATION, MUTATION_FULL or the nightly of main), each without the other.
// ci/shard.sh runs each shard under its own CPU and memory limits. Quality and
// the report start when the whole map has ended, every unit of it passed or
// failed. Quality:
// ci/shard-merge.sh merges every shard's results and prints "N/M shards
// passed", the gates read the merged files, and ci/shard-check.sh fails a
// merged report that misses or doubles a test of the commit. A gate whose
// input a failed lane left missing fails naming the lane, the other gates
// report their verdicts, and Quality is not retried. The report runs
// once at the end over every unit's stash. An attempt cut off before its stash
// (its own limit, a lost agent) writes ci-results/unit-cut-<unit>.txt, stashes
// and archives the logs, JUnit files and finished mutation reports written so
// far, so Quality reads them (ci/mutation.sh writes each package's report as
// soon as the package finishes, so a cut mutation unit keeps every finished
// package's; the gate names only the unfinished ones as missing: "the package
// never ran").
//
// Unit runs: the shards, Vitest and the mutation units run
// their command through unitSh, which runs it under ci/unitrun.sh with a bound
// a little inside the try's own (the bound less the time checkout
// and the image build used and 2 minutes). A command that outlives it is
// killed by the script (exit 124, the bound reached: outcome fail:timeout,
// retried on another node) instead of by the Jenkins timeout; one that fails or is cut keeps
// every junit-*.xml, log, flaky list and finished report in ci-results, and
// the script's failure summary (how the unit ended, then each failing test
// read from the junit files: spec file and title, or package and test) goes
// to the console and the build description and to
// ci-results/unit-failure-<unit>.txt in the unit's stash.
//
// Load samples (R6): the shard that runs internal/server (sample: true) and the
// Perf unit (its body wraps its command itself) run under ci/loadsample.sh,
// for the whole run of their commands: one row per minute of load average
// (1 minute), CPU busy and iowait in ci-results/load-samples-suite.txt (the
// shard) and ci-results/load-samples-perf-<run>.txt (each Perf run), and the
// runnable threads by process name and cgroup beside each
// (load-samples-suite-procs.txt, load-samples-perf-<run>-procs.txt; ci/loadsample.sh header), which the report
// archives.
//
// CPU caps (R6, task 020): a unit's cpus: is exported as BOARD_CI_CPUS, which
// ci/run.sh passes as docker run --cpus and ci/image-build.sh as its BuildKit
// container's cpu-quota (ci/repocheck/cpucap_test.go); empty is no cap. A shard
// and Vitest set their own limits (ci/shard.sh). Image build holds 1 CPU: at 2 its two
// cross-compiles ran 8 compile threads in the third minute and one load row
// passed 12. The two checks after it hold 3: at 1 a phone with a cold Go cache
// took 14 to 20 minutes for the dry run's four binaries.
//
// Playwright workers: each e2e shard's count is the plan's (ci/shards.json,
// written by ci/shardplan): 1, but 2 for worker-isolation.spec.ts.
//
// Package test-time budget (R9 e): after ci/quality.sh, the Quality unit runs
// ci/pkgtime over the merged ci-results/junit-go.xml and
// ci/pkgtime/budgets.json (budgets-race.json for a -race build, whose slowdown is
// the detector's). -load names the samples of the shard that ran the package,
// ci-results/load-samples-suite.txt:
// under trusted load (no row's load1 over 12) a plain-budget overrun fails the unit;
// under untrusted load it is reported ("advisory: over budget under load <max
// load1>"); with no samples the load is unknown and the check fails. The -race
// budget is advisory in every case, by operator ruling. A budgeted package
// (internal/server) that has no testsuite in the junit fails the unit.
//
// Phases; each phase's units run in parallel:
//   1. Core (every build): the toolchain publish units and Web UI, then the map
//      (Lint, Vitest, the three image lanes, Allure smoke, Two builds and every
//      shard of the plan), then Quality. EXTENDED runs the shards and Vitest with -race where Go has it.
//      In the map, beside the lanes and shards, neither waiting for the other:
//      - Stability (EXTENDED=true, or nightly on main): three units,
//        Stability 1 to 3, each ci/stability.sh 1 in its own checkout on any
//        pool node, bound at 60 minutes and retried like any unit
//        (runStability; 21-22 minutes a run on a phone, 17 on int21h-ws);
//        run 3 at go test -parallel 1. EXTENDED also adds -race and fresh
//        vulnerability databases to Core.
//      - Mutation (MUTATION, MUTATION_FULL, or the nightly of main: the
//        timer, or EXTENDED=true on main), in one of three modes:
//        - full (MUTATION_FULL=true, a nightly with MUTATION_MODE=full, the
//          timer's on a Sunday, or a nightly that cannot be incremental): one unit for each lane
//          of ci/quality.json's mutation_go.lanes and one for Stryker
//          (FULL_MUTATION below), each ci/mutation.sh into its own outdir,
//          every lane in exactly one unit; then the Mutation gate unit merges
//          their reports and judges every package once (ci/mutation-merge.sh,
//          lane all). The Go units run on any pool node, the Stryker unit on
//          amd64. No unit is over 45 minutes of the per-package minutes
//          measured on int21h-ws
//          (ci/repocheck/testdata/mutation_lane_minutes.json), so a phone,
//          about 1.8 times as slow, ends well inside the 120-minute bound
//          (BOUND_MINUTES). Each gremlins runs nproc/4 workers at GOMAXPROCS
//          2; Stryker runs nproc/2 test processes. A Go unit has a hard
//          memory cap that fits an 8 GB node (MUTATION_MEMORY), Stryker's
//          keeps 12 GB (STRYKER_MEMORY).
//        - incremental (the nightly's default, MUTATION_MODE=incremental):
//          the reference is the last successful build of this job whose
//          description says mutation(full). The Mutation plan unit copies
//          its mutation reports and commit and runs ci/mutation-plan.sh: a
//          unit no change since that commit can reach (ci/mutationgate
//          -stale) reuses its report, the rest run in the full-mode units
//          (a unit with nothing stale is skipped), Stryker runs only when
//          web/ changed, and the gate merges the units' reports with the
//          reused ones, so every package is still judged exactly once. Full
//          instead in the timer's nightly on a Sunday, with no reference, when the
//          Mutation plan unit fails or otherwise makes no plan (its failure draws
//          its stage red and fails no build), or when a shared
//          input changed (go.mod, go.sum, the CI image, the scripts that run
//          gremlins, mutation_go's packages, scopes or parts). The build's
//          description says mutation(incremental: N run, M reused from #K).
//        - diff (MUTATION=true on any other build): only the lines changed
//          since a base, in two units (DIFF_MUTATION), each bound at 120
//          minutes: one that runs all the Go packages (lane go) on any pool
//          node and Stryker on amd64, then the Mutation gate unit (minutes when few packages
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
//   2. Perf (EXTENDED=true or the nightly timer): the SPEC 14 harness, 30
//      minutes, after every other unit of the build, when every lane and
//      shard, Quality and all three Stability units passed (a failed mutation
//      unit or Mutation gate fails the build and does not stop Perf, and a
//      failed Mutation plan does neither). It runs on an arm64 node of 8 GB or more,
//      never on amd64 (perfLabel(): the arm64 and docker settings). The judge
//      (ci/perf/judge) decides from every run so far; when it asks for another
//      run, the whole of Perf runs again on a node none of its earlier tries
//      used (with no such node online it waits), at most 3 tries in all,
//      infrastructure retries among them, and the third is judged as final.
//      Each run's report and load samples are kept as perf-run-<n>.json and
//      load-samples-perf-<n>.txt; perf.json is the last run's.
// Nightly with full mutation: about two hours; incremental
// with internal/server unchanged: about an hour.
@Library('homelab') _
import groovy.transform.Field

// Units' results and attempts, shared by the parallel branches.
@Field def results = [:]        // unit -> 'pass' | 'fail'
@Field def attemptLog = [:]     // unit -> [attempt maps]
@Field def signals = [:]        // 'Web UI' / 'Image build' -> true once the unit ended (pass or fail)
@Field def secondUnits = []      // the second opinion units (R6) the map started
@Field int perfRuns = 0          // the Perf runs the judge has seen and asked another after (R12)
@Field def stashedUnits = [:]   // unit -> true once an attempt stashed its results
@Field String commitSha = ''
@Field String imageVersion = ''
@Field String mutationBase = ''  // diff mode: the commit the mutation diff starts from
@Field String mutationPlanText = ''  // incremental mode: ci/mutation-plan.sh's plan file
// A newer push build of this branch stopped this one (R8). Not named superseded:
// Groovy would read that field through isSuperseded(), its getter, which
// reads the field again (a StackOverflowError on a superseded build).
@Field boolean supersedeSeen = false
@Field boolean supersedeNoted = false  // endSuperseded() has said so once
// When the build got its branch's turn: the outer limit counts from here, not
// from the build's start, which may be long before.
@Field long turnTaken = 0L
// The default pool, when the site sets no BOARD_CI_POOL_LABEL (poolLabel()).
@Field final String POOL_LABEL_DEFAULT = 'village-hall-test && docker'
// The bound in minutes of a unit of a kind (R5), from the moment its node
// starts it; every other lane keeps the minutes it declares.
@Field final Map BOUND_MINUTES = [shard: 20, stability: 60, mutation: 120]
@Field def waiting = [:]         // unit -> what it waits for while it runs on no node
@Field boolean limitSeen = false  // the outer limit stopped this build
@Field String limitText = ''      // what noteOuterLimit() said of it
// What the earlier Perf runs left for the judge and the report: each run's
// report and load samples, under its number.
@Field final String PERF_RUN_FILES = 'ci-results/perf-run-*.json, ci-results/load-samples-perf-*.txt, ci-results/perf-verdict.txt'
// The package with a test-time budget (ci/pkgtime/budgets.json): the shard
// that runs it samples the node's load, which the budget is judged by.
@Field final String BUDGETED_PACKAGE = './internal/server'
@Field boolean imageTarStashed = false  // the Image build lane stashed its image tars
// Full mutation's units (see the header): one for each lane of
// ci/quality.json's mutation_go.lanes, on any pool node, and Stryker in a unit
// of its own on amd64 (it was not measured on a phone). No unit is over 45
// recorded minutes (ci/repocheck/testdata/mutation_lane_minutes.json, measured
// on int21h-ws; TestFullMutationUnitsAreBalancedFromTheLaneTable sums it over
// these units), since a phone takes about 1.8 times as long as the laptop;
// lane logic was cut for it (internal/tasks is a lane of its own). dir is its
// outdir under ci-results/mutation-units/.
// Memory caps (ci/run.sh's BOARD_CI_MEMORY): the container's cgroup, swap
// included, so a mutant that runs away is OOM-killed alone (go test exits 1:
// gremlins counts it KILLED) instead of the node's global OOM killer picking
// anything on it. A mutated cli.test of #242 reached 54 GB (about 20 global
// OOMs since 10 Nov, every full cli run). A Go unit's cap fits an 8 GB node
// with room for the node's own processes: a normal unit's anonymous memory
// stays under 0.5 GB, the rest up to 5.5 GB being page cache of gremlins' work
// copies, which the cgroup reclaims before it kills. Stryker's unit keeps
// 12 GB, on amd64. The Postgres testcontainers are outside the caps.
@Field final String MUTATION_MEMORY = 'BOARD_CI_MEMORY=5g'
@Field final String STRYKER_MEMORY = 'BOARD_CI_MEMORY=12g'
@Field final List FULL_MUTATION = [
  [name: 'Mutation base', dir: 'base', lanes: 'base'],
  [name: 'Mutation logic', dir: 'logic', lanes: 'logic'],
  [name: 'Mutation tasks', dir: 'tasks', lanes: 'tasks'],
  [name: 'Mutation logic-rest', dir: 'logic-rest', lanes: 'logic-rest'],
  [name: 'Mutation server-ops', dir: 'server-ops', lanes: 'server-ops'],
  [name: 'Mutation server-streams', dir: 'server-streams', lanes: 'server-streams'],
  [name: 'Mutation server-core', dir: 'server-core', lanes: 'server-core'],
  [name: 'Mutation cli', dir: 'cli', lanes: 'cli'],
  [name: 'Mutation cli-core', dir: 'cli-core', lanes: 'cli-core'],
  [name: 'Mutation Stryker', dir: 'stryker', lanes: 'stryker'],
]
// Diff mode's two units: the changed lines of all the Go packages in one, on any
// pool node, and Stryker on amd64.
@Field final List DIFF_MUTATION = [
  [name: 'Mutation diff', dir: 'diff', lanes: 'go'],
  [name: 'Mutation diff Stryker', dir: 'diff-stryker', lanes: 'stryker'],
]

// @NonCPS: timingReport (@NonCPS) calls it for an attempt still running, and a
// CPS method called from a @NonCPS one does not return its value (writeFile
// was handed a Long for the timing table, and the report failed).
@NonCPS
long nowMs() { System.currentTimeMillis() }

// Whether a push started build b: a branch push event or branch indexing, and
// not the nightly timer.
boolean startedByPush(def b) {
  return b.getBuildCauses('hudson.triggers.TimerTrigger$TimerTriggerCause').isEmpty() &&
         (!b.getBuildCauses('jenkins.branch.BranchEventCause').isEmpty() ||
          !b.getBuildCauses('jenkins.branch.BranchIndexingCause').isEmpty())
}

// Whether a newer push build of this branch may stop this one (R4, see the
// header): only a push build may be stopped, never a timer-triggered (nightly)
// build or one started with EXTENDED, MUTATION or MUTATION_FULL. A failure to
// tell means not supersedable.
boolean supersedable() {
  try {
    boolean parameterized = params.EXTENDED == true || params.MUTATION == true || params.MUTATION_FULL == true
    return startedByPush(currentBuild) && !parameterized
  } catch (Throwable e) {
    return false
  }
}

// Whether the branch has a push build newer than this one. Every newer build is
// looked at: a nightly or a build started by hand may sit in between.
boolean newerPushBuild() {
  for (def b = currentBuild.nextBuild; b != null; b = b.nextBuild) {
    if (startedByPush(b)) {
      return true
    }
  }
  return false
}

// Runs body, a build's Core phase, its report or its notification, and in a push
// build stops it once a newer push build of the branch exists (R4): a watch
// beside it, whose failFast interrupts it. The watch looks once more after body
// ended, for a newer push since its last look. A build superseded before body
// starts, while it waited for its turn say, does not run it.
def untilSuperseded(Closure body) {
  if (!supersedable()) {
    body()
    return
  }
  String stopped = 'a newer push build of this branch superseded this one'
  if (isSuperseded()) {
    endSuperseded()
    error(stopped)
  }
  boolean done = false
  parallel(
    failFast: true,
    'Watched': {
      try {
        body()
      } finally {
        done = true
      }
    },
    'Newer push': {
      waitUntil(initialRecurrencePeriod: 15000, quiet: true) { done || isSuperseded() }
      if (isSuperseded()) {
        endSuperseded()
        error(stopped)
      }
    })
}

// The causes of an interruption as text, 'unknown' when they cannot be read.
String interruptionCauses(Throwable e) {
  try {
    return e.causes.collect { it.toString() }.join(' ')
  } catch (Throwable ignored) {
    return 'unknown'
  }
}

// Whether a newer push build of this branch stops this one (R4): this build is
// supersedable and such a build exists. Once seen it holds for the whole build
// (supersedeSeen): the link to the newer build cannot always be read
// afterwards.
boolean isSuperseded() {
  if (!supersedeSeen) {
    try {
      supersedeSeen = supersedable() && newerPushBuild()
    } catch (Throwable e) {
      return false
    }
  }
  return supersedeSeen
}

// Whether an exception is that stop: any interruption (the watch's failFast, or
// a forced termination) once a newer push build supersedes this one, or
// Jenkins' own CancelledCause ("Superseded by #N"). The CancelledCause is
// remembered for the whole build, as a sighting of the newer build is: a
// termination that follows it names no cause and may take its exception's place
// on the way out of a try, and the newer build cannot always be read.
boolean supersededBy(Throwable e) {
  if (!(e instanceof org.jenkinsci.plugins.workflow.steps.FlowInterruptedException)) {
    return false
  }
  String causes = interruptionCauses(e)
  if (causes.contains('CancelledCause') || causes.contains('Superseded by')) {
    supersedeSeen = true
  }
  return isSuperseded()
}

// A superseded build ends ABORTED, not NOT_BUILT or FAILURE (R8). ABORTED is
// the worst result, so it holds whatever a catchError, the watch's error or the
// interruption itself sets after it. The description says so once.
def endSuperseded() {
  supersedeSeen = true
  if (!supersedeNoted) {
    supersedeNoted = true
    currentBuild.description = (currentBuild.description ?: '') + ' | superseded by a newer build of this branch'
    echo 'superseded by a newer build of this branch: this build ends ABORTED'
  }
  currentBuild.result = 'ABORTED'
}

// Ends a unit of a superseded build (R8), whichever unit saw the stop: a, its
// last try (null before the first), is neither rerun nor judged. runUnit calls
// it right before each node() of a try, with no step between the two in which
// another unit could see the stop.
def stopSuperseded(Map u, Map a) {
  if (!isSuperseded()) {
    return
  }
  if (a) {
    a.outcome = 'aborted'
  }
  endSuperseded()
  results[u.name] = 'fail'
  error("${u.name}: stopped, a newer build of this branch superseded this one")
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

// The pool a unit's node comes from (R5): settings of the site, read from the
// environment, with defaults. No node() holds a literal label.
String poolLabel() {
  return env.BOARD_CI_POOL_LABEL ?: POOL_LABEL_DEFAULT
}

String amd64Label() {
  return env.BOARD_CI_AMD64_LABEL ?: '(' + poolLabel() + ') && amd64'
}

String arm64Label() {
  return env.BOARD_CI_ARM64_LABEL ?: '(' + poolLabel() + ') && arm64'
}

// The pool's nodes of 8 GB of memory or more, for a shard of the docker class.
String dockerLabel() {
  return env.BOARD_CI_DOCKER_LABEL ?: '(' + poolLabel() + ') && (mem-8g || mem-12g || mem-16g || mem-32g || mem-64g)'
}

// Where Perf runs (R12): an arm64 node of 8 GB or more, never an amd64 one.
String perfLabel() {
  return '(' + arm64Label() + ') && (' + dockerLabel() + ')'
}

// The nodes a shard may use: its class's, and of those the amd64 ones when a
// member of it is pinned there.
String shardLabel(String cls, boolean pinned) {
  String label = cls == 'docker' ? dockerLabel() : poolLabel()
  if (!pinned) {
    return label
  }
  return cls == 'docker' ? '(' + label + ') && (' + amd64Label() + ')' : amd64Label()
}

// Whether a node of the label is online. A list that cannot be read says yes.
boolean anyOnline(String label) {
  try {
    return !labelNodes(label).isEmpty()
  } catch (Throwable e) {
    if (endStatus(e, [start: 1L, stage: 'run']) == null) {
      throw e
    }
    echo "the online nodes of '${label}' cannot be read: ${e}"
    return true
  }
}

// The pool and its online nodes, for the build's log only: a list that cannot
// be read fails nothing.
def notePool() {
  String online = 'unknown'
  try {
    online = labelNodes(poolLabel()).join(', ')
  } catch (Throwable e) {
    if (endStatus(e, [start: 1L, stage: 'run']) == null) {
      throw e
    }
    echo "the online nodes of '${poolLabel()}' cannot be read: ${e}"
  }
  echo "pool '${poolLabel()}', online: ${online}"
}

// A unit's time bound in minutes: its kind's (BOUND_MINUTES), else its lane's
// own minutes.
int boundMinutes(Map u) {
  return u.kind ? BOUND_MINUTES[u.kind] : u.minutes
}

// The build's outer limit in minutes (R5): 3 hours for a push build, 300 for
// an extended one (the nightly timer, or EXTENDED, MUTATION or MUTATION_FULL).
int outerMinutes() {
  boolean timer = !currentBuild.getBuildCauses('hudson.triggers.TimerTrigger$TimerTriggerCause').isEmpty()
  boolean extended = timer || params.EXTENDED == true || params.MUTATION == true || params.MUTATION_FULL == true
  return extended ? 300 : 180
}

// Counted from the build's turn (turnTaken): the last minute of the limit counts
// as reached.
boolean outerLimitReached() {
  return turnTaken > 0 && nowMs() - turnTaken >= (outerMinutes() - 1) * 60000L
}

@NonCPS
String stillWaiting(int minutes) {
  String reached = "outer limit of ${minutes} minutes reached"
  if (!waiting) {
    return reached
  }
  return reached + '; still waiting: ' +
         waiting.keySet().sort().collect { it + ' (for ' + waiting[it] + ')' }.join(', ')
}

// Whether an interruption is the build's outer limit (withinOuterLimit): a
// timeout once the limit is reached. Remembered for the whole build (limitSeen),
// since Jenkins may end steps that outlive it with an interruption that names no
// cause. A person's abort and a newer build's stop are never the limit.
boolean atOuterLimit(Throwable e) {
  if (!(e instanceof org.jenkinsci.plugins.workflow.steps.FlowInterruptedException) || supersededBy(e)) {
    return false
  }
  String causes = interruptionCauses(e)
  if (outerLimitReached() && interruptionStatus(causes) == 'bound') {
    limitSeen = true
  }
  return limitSeen && !causes.contains('UserInterruption')
}

// Once, at the outer limit: the build names the units that never got to run.
// All units are stopped at the same moment, and outerMinutes() lets the others
// run while it reads the build's causes, so it is asked before the check.
def noteOuterLimit() {
  int minutes = outerMinutes()
  if (!limitSeen || limitText) {
    return
  }
  limitText = stillWaiting(minutes)
  currentBuild.description = (currentBuild.description ?: '') + ' | ' + limitText
  echo limitText
}

// Runs body under what is left of the build's outer limit. A build that reaches
// it is red, not aborted (R7): Jenkins ends a timeout's body with an
// interruption, whose result is ABORTED, so the interruption goes no further
// than endAborted() in a unit and this step elsewhere, and an error takes its
// place. post { always } runs after it, so such a build still has its report.
def withinOuterLimit(Closure body) {
  int left = outerMinutes() * 60 - (int) ((nowMs() - turnTaken) / 1000)
  try {
    timeout(time: left > 1 ? left : 1, unit: 'SECONDS') {
      body()
    }
  } catch (Throwable e) {
    if (!atOuterLimit(e)) {
      throw e
    }
  }
  if (limitSeen) {
    noteOuterLimit()
    error(limitText)
  }
}

// The Core phase: a newer push build and the outer limit each stop it.
def runCore(Closure body) {
  withinOuterLimit { untilSuperseded(body) }
}

// After the outer limit a unit asks for no node; its earlier tries keep their
// outcomes. runUnit calls it before each try.
def stopAtLimit(Map u) {
  if (limitSeen) {
    results[u.name] = 'fail'
    error("${u.name}: not run, the build's outer limit was reached")
  }
}

// The exit status a failed sh step's exception carries, '' when it is none.
@NonCPS
String exitStatusOf(Throwable e) {
  String said = 'script returned exit code '
  String message = e.message ?: ''
  return message.startsWith(said) ? message.substring(said.length()).trim() : ''
}

// What an interruption's causes (interruptionCauses) say of a try: lost (its
// agent was removed or did not come back), bound (a timeout step ran out) or
// null, an abort. Only an interruption whose every cause is one of the first two
// is the try's own end. All others stop the build: a person's abort, a cancelled
// queue item, a cause not known here or not readable, and the one that names no
// cause at all, which is how Jenkins terminates the steps of a build that still
// runs seconds after its abort ("Forcibly terminating running steps").
@NonCPS
String interruptionStatus(String causes) {
  List named = causes.tokenize(' ')
  boolean lost = named.any { it.contains('RemovedNode') || it.contains('Offline') }
  boolean own = named.every { it.contains('RemovedNode') || it.contains('Offline') || it.contains('ExceededTimeout') }
  if (!named || !own) {
    return null
  }
  return lost ? 'lost' : 'bound'
}

// How a try that threw ended, as ci/attempt-class.sh reads it: bound, lost or
// an exit status. null: not the try's own end (an abort by a person or a newer
// build, the build's outer limit, an error of the pipeline's code): it
// propagates and nothing is retried.
String endStatus(Throwable e, Map a) {
  if (e instanceof org.jenkinsci.plugins.workflow.steps.FlowInterruptedException) {
    if (supersededBy(e) || atOuterLimit(e)) {
      return null
    }
    String ended = interruptionStatus(interruptionCauses(e))
    if (ended == 'bound') {
      // Only a try on a node has a bound; no time queued is ever one.
      return a.start ? 'bound' : null
    }
    return ended
  }
  // A pipeline-code error (serialization, sandbox) fails the same on any
  // node: never worth another one.
  if (e instanceof java.io.NotSerializableException ||
      e.toString().contains('RejectedAccessException') ||
      e instanceof groovy.lang.MissingPropertyException ||
      e instanceof groovy.lang.MissingMethodException) {
    return null
  }
  String status = exitStatusOf(e)
  if (status) {
    return status
  }
  // A step of the run that threw without a status is the agent's doing.
  return a.stage == 'run' ? 'lost' : '1'
}

// One command of a unit's body: its output goes to the console and to the
// try's log, which the classifier reads (ci/unit-step.sh). Returns the
// command's exit status. name keeps the files of parallel steps apart.
int unitStep(String script, String name = 'step') {
  String dir = "${env.WORKSPACE}@tmp/unit"
  writeFile file: "${dir}/${name}.sh", text: script + '\n'
  return sh(returnStatus: true, script: "ci/unit-step.sh '${dir}/${name}.log' '${dir}/${name}.sh'")
}

// Runs a unit's command through ci/unitrun.sh (see the header): under a bound
// a little inside the try's own, so a command that outlives it is killed by
// the script, which then writes the failure summary, instead of by the Jenkins
// timeout with nothing said. The command is written to a file first, so quotes
// and newlines in it reach sh unchanged. A failed or cut command's summary
// (the failing tests read from its junit-*.xml) goes to the console and the
// build description; the results it wrote so far stay in ci-results, which the
// try stashes and archives. Returns the command's exit status (124: cut by the
// bound). Only runUnit's units call it.
int unitSh(Map m) {
  writeFile file: '.unit-command', text: m.script + '\n'
  // A unit marked sample: true runs under ci/loadsample.sh, which appends a
  // row of load average, CPU busy and iowait per minute to the unit's own
  // ci-results file (its samples: key; every unit's stash is unstashed into one
  // ci-results/, so a sampled unit has a file name of its own) for the whole
  // run of its command.
  String sampler = env.BOARD_UNIT_SAMPLE ? "ci/loadsample.sh \"\$BOARD_CI_OUT/${env.BOARD_UNIT_SAMPLES_FILE}\" -- " : ''
  int rc = unitStep(sampler + 'ci/unitrun.sh "$BOARD_UNIT_NAME" "$BOARD_UNIT_BOUND_SECONDS" "$BOARD_CI_OUT" -- sh -xe .unit-command')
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

// The toolchain image, board-ci:<hash of its inputs>, on the node the caller
// holds (ci/jenkins-image.sh): pulled from
// the site's registry when one is set, else built. The registry is three settings
// of the site, read from the node's environment (docs/ci.md, "Toolchain image"):
// BOARD_CI_REGISTRY, BOARD_CI_REGISTRY_USER and BOARD_CI_REGISTRY_CREDENTIALS_ID,
// a secret text credential (the user's password) bound for this one step.
def ciImage() {
  int rc = 0
  withRegistryPassword { rc = sh(returnStatus: true, script: 'ci/jenkins-image.sh') }
  return rc
}

// Runs body with the registry's password bound, when the site names the
// credential that holds it.
def withRegistryPassword(Closure body) {
  String id = sh(returnStdout: true, script: 'printf %s "${BOARD_CI_REGISTRY:+${BOARD_CI_REGISTRY_CREDENTIALS_ID:-}}"').trim()
  if (id) {
    withCredentials([string(credentialsId: id, variable: 'REGISTRY_PASSWORD')]) {
      body()
    }
  } else {
    body()
  }
}

// A publish unit's command: the toolchain image of this node's architecture,
// built and pushed only when the registry does not hold it (R1).
int publishImage() {
  int rc = 0
  withRegistryPassword { rc = unitStep('ci/image-publish.sh') }
  return rc
}

// One try of a unit on the node the caller holds, under the unit's bound: the
// timeout starts here, on the node, so no time queued is part of it. Sets
// a.stage to what the try was doing and a.status to how it ended: '0', or what
// ci/attempt-class.sh reads (an exit status, bound or lost).
def tryUnit(Map u, Map a, int bound) {
  try {
    // One hard limit per try, no inner activity timeout: when the hard limit
    // fired first, the orphaned activity timer later found no thread and
    // Jenkins force-killed the whole build (#12).
    timeout(time: bound, unit: 'MINUTES') {
      int rc = sh(returnStatus: true, script: 'docker info >/dev/null 2>&1')
      if (rc != 0) {
        a.status = "${rc}"
        return
      }
      a.stage = 'checkout'
      checkout scm
      sh 'git clean -ffdxq'
      if (!commitSha) {
        commitSha = sh(returnStdout: true, script: 'git rev-parse HEAD').trim()
        imageVersion = sh(returnStdout: true, script: 'git describe --tags --exact-match HEAD 2>/dev/null || git rev-parse --short=7 HEAD').trim()
      }
      a.stage = 'image'
      // A publish unit builds the image itself, and only when it is missing.
      if (!u.publishes) {
        rc = ciImage()
        if (rc != 0) {
          a.status = "${rc}"
          return
        }
      }
      // The cleanup id comes from ci/attempt-id.sh (tested by ci/repocheck): it
      // names the job, because build numbers repeat across branches and PR-1
      // #3's cleanup once removed PR-2 #3's running E2E container. Until the
      // checkout has the script the try has started no container, so a null
      // id means there is nothing to clean up.
      a.runId = sh(returnStdout: true, script: "ci/attempt-id.sh '${env.JOB_NAME}' '${env.BUILD_NUMBER}' '${u.name}' '${a.n}'").trim()
      a.stage = 'unstash'
      (u.needs ?: []).each { unstash it }
      if (u.prepare) {
        u.prepare()
      }
      // A node whose kernel the race detector cannot run on gives the unit back
      // at once, before its tests compile for minutes and then end on it.
      if (u.race) {
        a.stage = 'race'
        withEnv(['RALPHD_RUN_ID=' + a.runId, 'BOARD_CI_CPUS=2']) {
          rc = unitStep('ci/run.sh ci/race-probe.sh', 'race')
        }
        if (rc != 0) {
          a.status = "${rc}"
          return
        }
      }
      a.stage = 'run'
      // The command's bound (unitSh): the try's bound less what checkout and
      // the image build used and 2 minutes for the summary.
      int left = bound * 60 - (int) ((nowMs() - a.start) / 1000) - 120
      withEnv(["RALPHD_RUN_ID=${a.runId}", "BOARD_CI_SHA=${commitSha}",
               "BOARD_IMAGE_REVISION=${commitSha}", "BOARD_IMAGE_VERSION=${imageVersion}",
               "BOARD_UNIT_NAME=${u.name}", "BOARD_UNIT_SAMPLE=${u.sample ? 'yes' : ''}", "BOARD_UNIT_SAMPLES_FILE=${u.sample ? u.samples : ''}", "BOARD_CI_CPUS=${u.cpus ?: ''}", "BOARD_UNIT_BOUND_SECONDS=${left > 60 ? left : 60}"]) {
        a.status = "${u.body()}"
      }
      stash name: 'res-' + slug(u.name), includes: 'ci-results/**',
            excludes: 'ci-results/board-image.tar,ci-results/board-image-arm64.tar,ci-results/board-image-oci.tar', allowEmpty: true
      stashedUnits[u.name] = true
      a.stashed = true
      if (u.extraStash) {
        u.extraStash()
      }
    }
  } catch (Throwable e) {
    String status = endStatus(e, a)
    if (status == null) {
      throw e
    }
    // A command that had failed keeps its own status: what broke after it (the
    // stash of its results) does not make a failed test a lost agent.
    if (!a.status || a.status == '0') {
      a.status = status
    }
    echo "unit ${u.name}: try ${a.n} ended while at ${a.stage}: ${status} (${e})"
  }
}

// What a try leaves behind on its node: its containers go, a try cut off
// before its stash keeps what it wrote, and the workspace is deleted. A cleanup
// step's own failure (its 3 minutes, a lost agent) is logged and passed over;
// an abort that lands in one (stopsBuild()) is thrown once the rest of the
// cleanup is done, so it reaches runUnit's abort path however the try ended.
def cleanUpTry(Map u, Map a, int bound) {
  Throwable stop = null
  // Sibling and Testcontainers containers of this try, by exact ID. Bounded:
  // on a lost agent this would wait for it forever.
  try {
    timeout(time: 3, unit: 'MINUTES') {
      if (a.runId) {
        sh(returnStatus: true, script: "ci/cleanup-containers.sh '${a.runId}'")
      }
    }
  } catch (Throwable c) {
    if (stopsBuild(c, a)) {
      stop = c
    } else {
      echo "unit ${u.name}: container cleanup on ${a.node} skipped: ${c}"
    }
  }
  // A try cut off before its stash (its bound fired, or the agent went away)
  // keeps what its command had written so far: it leaves unit-cut-<unit>.txt
  // (how it was cut), stashes ci-results so Quality and the report read the
  // partial JUnit files and logs and name the unit (ci/qualitycheck's units
  // gate), and archives them too (PR-1 #8 lost a cut E2E's playwright.log and
  // JUnit files). The post report wipes ci-results in this workspace.
  if (!a.stashed && (a.stage == 'run' || a.status == 'bound')) {
    try {
      timeout(time: 3, unit: 'MINUTES') {
        sh(returnStatus: true, script: """
          mkdir -p ci-results
          echo "unit ${u.name}: try ${a.n} cut at ${bound} min (the unit's bound) or lost with its agent; the results it had written so far are kept" > ci-results/unit-cut-${slug(u.name)}.txt
        """)
        stash name: 'res-' + slug(u.name), includes: 'ci-results/**',
              excludes: 'ci-results/board-image.tar,ci-results/board-image-arm64.tar,ci-results/board-image-oci.tar', allowEmpty: true
        stashedUnits[u.name] = true
        archiveArtifacts artifacts: 'ci-results/*.log, ci-results/junit-*.xml, ci-results/flaky-*.txt, ci-results/unit-cut-*.txt, ci-results/mutation/*.json, ci-results/mutation-units/*/*.json', allowEmptyArchive: true
      }
    } catch (Throwable c) {
      if (stopsBuild(c, a)) {
        stop = stop ?: c
      } else {
        echo "unit ${u.name}: partial results on ${a.node} not kept: ${c}"
      }
    }
  }
  // Agents are ephemeral: the workspace goes with the try, after the results
  // are stashed (the stash is on the controller).
  try {
    wipeWorkspace()
  } catch (Throwable c) {
    // A failed wipe is never thrown: it would take the place of an abort on its
    // way out of the try, and the unit would be retried.
    if (endStatus(c, a) == null) {
      stop = stop ?: c
    } else {
      echo "unit ${u.name}: workspace on ${a.node} not deleted: ${c}"
    }
  }
  if (stop) {
    throw stop
  }
}

// Whether what a cleanup step threw stops more than that step: an abort by a
// person or a newer build, the termination Jenkins sends after either, or the
// build's outer limit (endStatus() null). Its
// own timeout and a lost agent are not, nor is any other error.
boolean stopsBuild(Throwable e, Map a) {
  return e instanceof org.jenkinsci.plugins.workflow.steps.FlowInterruptedException && endStatus(e, a) == null
}

// Whether a try that did not pass gets another one, and where: a.verdict is
// ci/attempt-class.sh's line and, for a retry, a.next is ci/node-label.sh's
// label, which excludes the nodes the unit failed on. labelNodes (the homelab
// library) names the pool's online nodes. The verdict comes first and needs no
// node list, so it stands when the label cannot be made (nextLabel then makes
// it). The scripts are read from the build's commit (readTrusted), so a try
// whose checkout failed is judged like any other. here: the caller holds the
// try's own node, so its logs are read.
def judge(Map a, String pool, List failed, boolean here) {
  try {
    timeout(time: 5, unit: 'MINUTES') {
      String dir = "${env.WORKSPACE}@tmp/judge"
      writeFile file: "${dir}/attempt-class.sh", text: readTrusted('ci/attempt-class.sh')
      String logs = here ? "'${env.WORKSPACE}@tmp/unit'/*.log" : ''
      a.verdict = sh(returnStdout: true, script: "sh '${dir}/attempt-class.sh' ${a.n} ${a.stage} '${a.status}' ${logs}").trim()
      if (a.verdict.startsWith('retry:')) {
        writeFile file: "${dir}/node-label.sh", text: readTrusted('ci/node-label.sh')
        writeFile file: "${dir}/online", text: labelNodes(pool).join('\n')
        String excluded = failed.collect { "'" + it + "'" }.join(' ')
        withEnv(["BOARD_POOL=${pool}"]) {
          a.next = sh(returnStdout: true, script: "sh '${dir}/node-label.sh' \"\$BOARD_POOL\" \"\$(cat '${dir}/online')\" ${excluded}").trim()
        }
      }
    }
  } catch (Throwable e) {
    // Read here, before the caller's cleanup can throw in its place
    // (supersededBy() remembers a newer build's stop).
    endStatus(e, a)
    throw e
  }
}

// ci/node-label.sh's rule for when that script did not run: the pool without
// the nodes the unit failed on, or the whole pool when no other node of it is
// online. It needs no node. When the online nodes cannot be read, the failed
// ones stay excluded: the unit then waits for another node, which uses no try.
String nextLabel(String pool, List failed) {
  if (!failed) {
    return pool
  }
  try {
    List others = labelNodes(pool).findAll { !failed.contains(it) }
    if (!others) {
      return pool
    }
  } catch (Throwable e) {
    if (endStatus(e, [start: 1L, stage: 'run']) == null) {
      throw e
    }
    echo "the online nodes of '${pool}' cannot be read: ${e}"
  }
  return '(' + pool + ')' + failed.collect { ' && !"' + it + '"' }.join('')
}

// Whether a try reached its bound, as ci/attempt-class.sh reads it.
@NonCPS
boolean boundReached(Map a) {
  return a.status == 'bound' || (a.stage == 'run' && a.status == '124')
}

// What ended a try no node could judge, in ci/attempt-class.sh's words, as far
// as the stage and the status tell. 'log not read': the command failed, and
// only its log, on a node that no longer runs a script, could tell a failed
// test from a full disk.
@NonCPS
String unjudgedCause(Map a) {
  if (boundReached(a)) {
    return 'shard bound reached'
  }
  if (a.status == 'lost') {
    return 'agent lost'
  }
  if (a.status == '-1' || a.status == '-2') {
    return 'agent silent'
  }
  if (a.stage == 'docker' || (a.stage in ['race', 'run'] && a.status == '125')) {
    return 'Docker unavailable'
  }
  return [checkout: 'checkout failed', image: 'image pull failed', unstash: 'unstash failed',
          race: 'race detector unavailable'][a.stage] ?: 'log not read'
}

// The verdict on a try no node could judge: such a try is an infrastructure
// failure or a reached bound, so it is retried, 3 tries in all, and its third
// ends the unit with the same words as the classifier's.
@NonCPS
String unjudgedVerdict(Map a) {
  String cause = unjudgedCause(a)
  if (a.n < 3) {
    return 'retry: ' + cause
  }
  return boundReached(a) ? 'stop: timed out on 3 nodes' : 'stop: infrastructure: ' + cause + ' on 3 nodes'
}

// The end of a try an abort stopped (endStatus() null), whether it landed on the
// try's node or while another node judged it. The caller then throws e: no
// further node is asked for. At the outer limit it throws an error itself, since
// a catchError that meets the interruption sets the build ABORTED.
def endAborted(Map a, Throwable e) {
  a.outcome = 'aborted'
  a.end = a.end ?: nowMs()
  if (supersededBy(e)) {
    endSuperseded()
  }
  if (atOuterLimit(e)) {
    noteOuterLimit()
    error("stopped, the build's outer limit was reached")
  }
}

// A try whose own node could not judge it (the agent was lost) is judged on
// another node of its pool, unless its log has to be read: no other node has
// it, and without it a full disk would pass for a failed test. When no node
// judged it, unjudgedVerdict does. In a superseded build it asks for no node and
// judges nothing: runUnit then stops the unit. After the outer limit it asks for
// none either, and unjudgedVerdict tells how the try ended.
def judgeElsewhere(Map u, Map a, String pool, List failed) {
  if (unjudgedCause(a) != 'log not read' && !limitSeen) {
    try {
      String elsewhere = nextLabel(pool, failed)
      if (isSuperseded()) {
        return
      }
      waiting[u.name] = 'a node'
      node(elsewhere) {
        waiting.remove(u.name)
        try {
          if (!isSuperseded()) {
            judge(a, pool, failed, false)
          }
        } finally {
          try {
            wipeWorkspace()
          } catch (Throwable c) {
            // As in cleanUpTry: a failed wipe never takes an abort's place.
            if (endStatus(c, a) == null) {
              throw c
            }
            echo "unit ${u.name}: workspace on ${env.NODE_NAME} not deleted: ${c}"
          }
        }
      }
    } catch (Throwable e) {
      if (endStatus(e, [start: 1L, stage: 'run']) == null) {
        endAborted(a, e)
        throw e
      }
      echo "unit ${u.name}: try ${a.n} not judged on another node: ${e}"
    }
  }
  if (!a.verdict) {
    a.verdict = unjudgedVerdict(a)
  }
}

// The outcome a judged try has in the timing table (ci/cause.sh and
// ci/attempts-summary.sh read it): fail:<status>, fail:timeout or infra:<why>.
@NonCPS
String outcomeOf(Map a) {
  String cause = a.verdict.substring(a.verdict.indexOf(' ') + 1)
  if (cause == 'test failure') {
    return "fail:${a.status}"
  }
  if (boundReached(a)) {
    return 'fail:timeout'
  }
  return 'infra:' + slug(cause.replaceFirst('^infrastructure: ', '').replaceFirst(' on [0-9]+ nodes$', ''))
}

// The one way a unit takes a node (R5, see the header). u: name, minutes (the
// lane's own bound) or kind (BOUND_MINUTES), label (the pool its node comes
// from, amd64Label() when unset), body (closure on the node, returns the
// command's exit status), needs (stash names to unstash first), prepare
// (closure that fetches further inputs), extraStash (closure on the node, after
// a run), again (the status by which its command asks for the whole unit to run
// once more on a node none of its tries used: no failure, one of its 3 tries).
def runUnit(Map u) {
  def attempts = []
  attemptLog[u.name] = attempts
  String pool = u.label ?: amd64Label()
  String home = pool  // pool loses nodes once another run is asked for
  String label = pool
  boolean asked = false  // the command has asked for another run
  int bound = boundMinutes(u)
  List failed = []  // the nodes the unit failed on
  def a = null
  while (true) {
    stopAtLimit(u)
    // Another unit may have seen the stop while this one waited to start, was
    // judged or read the online nodes (R8).
    stopSuperseded(u, a)
    a = [n: attempts.size() + 1, label: label, node: null, queued: nowMs(), start: 0L, end: 0L,
             stage: 'docker', status: null, verdict: null, next: null, outcome: null]
    attempts << a
    try {
      waiting[u.name] = 'a node'
      node(label) {
        waiting.remove(u.name)
        a.node = env.NODE_NAME
        a.start = nowMs()
        echo "unit ${u.name}: try ${a.n} on ${env.NODE_NAME}, bound ${bound} minutes"
        try {
          // The build may have been superseded while the unit was queued.
          if (!isSuperseded()) {
            tryUnit(u, a, bound)
            if (a.status != '0' && !asksAgain(u, a)) {
              judge(a, pool, failed + [a.node], true)
            }
          }
        } finally {
          cleanUpTry(u, a, bound)
        }
      }
    } catch (Throwable e) {
      String status = endStatus(e, a)
      if (status == null) {
        endAborted(a, e)
        throw e
      }
      // A try that had already ended keeps its own status.
      a.status = a.status ?: status
      echo "unit ${u.name}: try ${a.n} on ${a.node ?: '(none)'}: ${e}"
    }
    a.end = nowMs()
    if (a.status == '0') {
      a.outcome = 'pass'
      results[u.name] = 'pass'
      return
    }
    // Superseded (R8): a try the stop cut short (its command killed, its steps
    // terminated) is neither rerun nor judged; nothing more runs here.
    stopSuperseded(u, a)
    if (a.node) {
      failed << a.node
    }
    if (asksAgain(u, a)) {
      asked = true
      a.outcome = 'again'
      echo "unit ${u.name}: try ${a.n} on ${a.node}: another run on another node is needed"
    } else {
      if (!a.verdict) {
        judgeElsewhere(u, a, pool, failed)
        stopSuperseded(u, a)
      }
      a.outcome = outcomeOf(a)
      echo "unit ${u.name}: try ${a.n} on ${a.node ?: '(none)'}: ${a.verdict}"
      if (!a.verdict.startsWith('retry:')) {
        results[u.name] = 'fail'
        error("${u.name}: ${a.verdict.substring(a.verdict.indexOf(' ') + 1)} (" + attemptSummary(attempts) + ')')
      }
    }
    if (asked) {
      // Whatever is online: the unit waits for a node no try of it used.
      pool = withoutNodesOf(home, attempts)
      label = pool
      continue
    }
    try {
      label = a.next ?: nextLabel(pool, failed)
    } catch (Throwable e) {
      // nextLabel throws only an abort.
      endAborted(a, e)
      throw e
    }
  }
}

// Whether a try's command asked for another run (runUnit's again), with a try
// left for it.
boolean asksAgain(Map u, Map a) {
  return u.again != null && a.stage == 'run' && a.status == u.again && a.n < 3
}

// The label without the nodes the tries ran on.
@NonCPS
String withoutNodesOf(String label, List tries) {
  List used = tries.collect { it.node }.findAll { it }.unique()
  return '(' + label + ')' + used.collect { ' && !"' + it + '"' }.join('')
}

// "2 infrastructure failures, 1 timeout: node-a infra:docker-unavailable, ..."
@NonCPS
String attemptSummary(List attempts) {
  int timeouts = attempts.count { it.outcome == 'fail:timeout' }
  int fails = attempts.count { it.outcome?.startsWith('fail') } - timeouts
  int infras = attempts.count { it.outcome?.startsWith('infra') }
  def parts = []
  if (infras) {
    parts << "${infras} infrastructure failure" + (infras == 1 ? '' : 's')
  }
  if (timeouts) {
    parts << "${timeouts} timeout" + (timeouts == 1 ? '' : 's')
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
// plan unit failed, even after it had made one, or made none. The unit's stash
// carries the reused reports (ci-results/mutation-ref) to the gate.
Map mutationPlan() {
  String groups = FULL_MUTATION.collect { "'" + it.dir + '=' + it.lanes + "'" }.join(' ')
  boolean timer = !currentBuild.getBuildCauses('hudson.triggers.TimerTrigger$TimerTriggerCause').isEmpty()
  String weekly = timer ? 'BOARD_MUTATION_WEEKLY_FULL=yes ' : ''
  def u = [name: 'Mutation plan', minutes: 15,
           prepare: {
             copyArtifacts projectName: env.JOB_NAME, selector: specific(env.CI_MUTATION_REF), optional: true,
                           filter: 'ci-results/mutation/*.json, ci-results/mutation/unit-verdict.txt, ci-results/mutation/stryker/mutation.json, ci-results/commit.txt, ci-results/release-candidate.json',
                           target: 'mutation-ref-raw', fingerprintArtifacts: false
           },
           body: {
             int rc = unitStep(weekly + 'ci/run.sh ci/mutation-plan.sh mutation-ref-raw ci-results/mutation-ref ci/quality.json ci-results/mutation-plan.txt ' + groups)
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
  // The text alone is no plan: a unit that failed after it was read (its stash
  // failed, its agent was lost) left the gate no reused reports.
  if (results[u.name] != 'pass' || !mutationPlanText) {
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

// A unit as a parallel branch: its failure fails the stage and the build,
// never the sibling branches.
def unitBranch(Map u) {
  return {
    stage(u.name) {
      unitMarkingStage(u)
    }
  }
}

// Waits for a unit's signal. The outer limit that ends the wait leaves it as an
// error, for the reason endAborted() gives.
def waitForSignal(String unit) {
  try {
    waitUntil(initialRecurrencePeriod: 5000) { signals[unit] == true }
  } catch (Throwable e) {
    if (atOuterLimit(e)) {
      noteOuterLimit()
      error("not run, the build's outer limit was reached")
    }
    throw e
  }
}

// A unit that marks the stage it runs in FAILURE when it fails. A unit run
// straight inside a declarative stage (Perf) uses this and no
// stage of its own: catchError's stageResult marks the nearest enclosing stage,
// so a stage opened inside the declarative one takes the mark and the
// declarative stage the stage view shows stays green (build 463's Perf).
def unitMarkingStage(Map u) {
  catchError(buildResult: 'FAILURE', stageResult: 'FAILURE') {
    try {
      if (u.after) {
        // A unit that needs another's stash waits for it without holding an
        // executor, and does not run when that unit left no build to use.
        waiting[u.name] = "the ${u.after} unit"
        waitForSignal(u.after)
        if (results[u.after] != 'pass') {
          waiting.remove(u.name)
          results[u.name] = 'fail'
          error("${u.name}: not run, the ${u.after} unit it needs did not pass")
        }
      }
      if (u.second) {
        runShard(u)
      } else {
        runUnit(u)
      }
    } finally {
      if (u.signal) {
        signals[u.signal] = true
      }
    }
  }
}

// A shard's unit and, when its tests failed, their second opinion (see the
// header): red on the first run's failure when there is none, and when a test
// fails again.
def runShard(Map u) {
  try {
    runUnit(u)
  } catch (org.jenkinsci.plugins.workflow.steps.FlowInterruptedException e) {
    throw e
  } catch (Throwable e) {
    List tries = attemptLog[u.name]
    Map last = tries ? tries[tries.size() - 1] : null
    // Only tests that failed: no abort, bound or infrastructure, and none of a
    // unit that never had a try.
    if (!last || !u.selectionStashed || !last.outcome?.startsWith('fail:') || last.outcome == 'fail:timeout') {
      throw e
    }
    Map again = secondUnit(u, last.node)
    secondUnits << again.name
    runUnit(again)
    results[u.name] = 'pass'
    currentBuild.description = (currentBuild.description ?: '') + " | ${u.name}: passed on a second node"
  }
}

// The command of a shard's unit: the shard, and after failed tests the choice
// of those to run again, made where its results are.
int shardRun(Map u) {
  u.selected = false
  u.selectionStashed = false
  int rc = unitSh(script: 'ci/shard.sh ' + u.name)
  if (rc != 0 && rc != 124) {
    String file = "ci-results/second/${u.name}/selected"
    unitStep("ci/run.sh ci/goexec.sh ./ci/shardmerge -dir ci-results -second ${u.name} -select ${file} -node \"\$NODE_NAME\"", 'second')
    u.selected = fileExists(file)
  }
  return rc
}

// Where a second opinion may run: the shard's nodes without the one its tests
// failed on. That is the pool of the unit, so no retry and no fallback of
// runUnit comes back to that node. With no other node online the unit waits in
// the queue for one. The pin of a shard to amd64 gives way when no other amd64
// node is online, for the pool may have one alone: any other node of the
// shard's class then runs the failed tests, which passes none that is too slow
// there.
String secondLabel(Map u, String node) {
  String other = ' && !"' + node + '"'
  String label = '(' + u.label + ')' + other
  return anyOnline(label) ? label : '(' + u.classLabel + ')' + other
}

// The second opinion of shard unit u, whose tests failed on node.
Map secondUnit(Map u, String node) {
  String id = u.name
  return [name: id + ' second opinion', kind: 'shard', label: secondLabel(u, node),
          needs: ['web-dist', 'select-' + id], race: u.race, body: { secondRun(id) }]
}

// The failed tests of shard id once more, the results in a directory of their
// own, and what became of each (ci/shardmerge -verdict). A test that did not
// pass is a failed test, whatever the run itself said.
int secondRun(String id) {
  String dir = "ci-results/second/${id}"
  int rc = 0
  withEnv(["BOARD_CI_OUT=${dir}"]) {
    rc = unitSh(script: "ci/shard.sh --only ${dir}/selected ${id}")
  }
  if (rc == 124) {
    return rc
  }
  int found = unitStep("ci/run.sh ci/goexec.sh ./ci/shardmerge -dir ci-results -verdict ${id} -node \"\$NODE_NAME\"", 'verdict')
  archiveArtifacts artifacts: "ci-results/second-opinion-${id}.tsv", allowEmptyArchive: true
  return rc != 0 ? rc : found
}

// The Perf unit (SPEC 14, R14, R12): the harness against the real binary on an
// arm64 node of 8 GB or more, under a bound of 30 minutes. The unit's exit
// status is the judge's (ci/perf/judge), which
// answers for all the runs so far: green, red, or 4, another run. Another run
// is the whole unit once more on a node none of its tries used (runUnit's
// again), 3 tries in all, the infrastructure retries among them.
Map perfUnit() {
  Map u = [name: 'Perf', minutes: 30, label: perfLabel(), again: '4']
  // The earlier runs' reports and samples, which the judge reads again.
  u.prepare = {
    if (perfRuns > 0) {
      unstash 'perf-runs'
    }
  }
  u.body = { perfRun(u) }
  return u
}

// One Perf run, numbered after the runs the judge has seen. The body calls
// unitStep, not unitSh, so the harness runs under ci/loadsample.sh itself (as
// unitSh does for a sampled shard), into a samples file of the run's own, and
// the judge is a step after it: the sampler writes its closing row when the
// sampled command ends, so a judge inside that command would miss it. The
// harness measures and fails only on a measurement it could not take; the judge
// applies the trusted/untrusted/unknown load cases to every run's gates and
// writes the case and the maximum load1 into each report. A status 125 of the
// harness is docker run's own: no run to judge, and the classifier retries it.
// ci/goexec.sh (go build, then run) keeps the judge's own status, which go run
// would make 1: 3 is red on the trusted budget verdict alone, written into
// perf.json first, the unit's fail:3 that ci/cause.sh reports as over its
// budget (with the harness's recorded status at 0). perf.json is the last
// judged run's report, perf-verdict.txt the judge's lines (ci/summary.sh).
int perfRun(Map u) {
  int run = perfRuns + 1
  String judged = ''
  for (int i = 1; i <= run; i++) {
    judged += ' -run "$BOARD_CI_OUT/perf-run-' + i + '.json,$BOARD_CI_OUT/load-samples-perf-' + i + '.txt"'
  }
  String last = attemptLog[u.name].size() >= 3 ? ' -final' : ''
  int rc = unitStep('run=' + run + '''
rc=0
mkdir -p "$BOARD_CI_OUT"
rm -f "$BOARD_CI_OUT/perf.json" "$BOARD_CI_OUT/perf-run-$run.json"
ci/loadsample.sh "$BOARD_CI_OUT/load-samples-perf-$run.txt" -- ci/run.sh ci/perf.sh "$BOARD_CI_OUT" || rc=$?
[ "$rc" -ne 125 ] || exit 125
echo "$rc" > "$BOARD_CI_OUT/perf-harness-rc.txt"
[ ! -f "$BOARD_CI_OUT/perf.json" ] || mv "$BOARD_CI_OUT/perf.json" "$BOARD_CI_OUT/perf-run-$run.json"
j=0
ci/run.sh ci/goexec.sh ./ci/perf/judge -harness "$rc"''' + last + judged + ''' > "$BOARD_CI_OUT/perf-verdict.txt" 2>&1 || j=$?
cat "$BOARD_CI_OUT/perf-verdict.txt"
[ ! -f "$BOARD_CI_OUT/perf-run-$run.json" ] || cp "$BOARD_CI_OUT/perf-run-$run.json" "$BOARD_CI_OUT/perf.json"
exit $j
''')
  if (rc == 4) {
    // A stash of its own: a later try that is cut off may replace res-perf.
    stash name: 'perf-runs', includes: PERF_RUN_FILES, allowEmpty: true
    perfRuns = run
  }
  return rc
}

// The toolchain publish units, one to an architecture with a node online. A
// publish that fails costs no build: a unit that finds no image in the registry
// builds its own.
def publishBranches() {
  def branches = [:]
  for (arch in [[name: 'amd64', label: amd64Label()], [name: 'arm64', label: arm64Label()]]) {
    if (anyOnline(arch.label)) {
      Map u = [name: 'Toolchain ' + arch.name, minutes: 30, label: arch.label, publishes: true, body: { publishImage() }]
      branches[u.name] = publishBranch(u)
    } else {
      echo "no ${arch.name} node is online: its toolchain image is not published by this build"
    }
  }
  return branches
}

def publishBranch(Map u) {
  return {
    stage(u.name) {
      catchError(buildResult: 'SUCCESS', stageResult: 'FAILURE', catchInterruptions: false) {
        runUnit(u)
      }
    }
  }
}

// ci/shards.json as the map needs it: each shard's id, class and members, and
// the pinned members. Read line by line, one field or member to a line, the
// form ci/shardplan writes and ci/shard.sh reads.
@NonCPS
Map readShardPlan(String text) {
  def shards = []
  def pinned = []
  Map shard = null
  boolean members = false
  for (String raw : text.split('\n')) {
    String line = raw.trim()
    String[] quoted = line.split('"')
    if (line.startsWith('"id": "')) {
      shard = [id: quoted[3], cls: '', members: []]
      shards << shard
    } else if (line.startsWith('"class": "')) {
      shard.cls = quoted[3]
    } else if (line.startsWith('"member": "')) {
      pinned << quoted[3]
    } else if (line.startsWith('"members": [') && line.endsWith('[')) {
      members = true
    } else if (members && line.startsWith(']')) {
      members = false
    } else if (members) {
      shard.members << quoted[1]
    }
  }
  return [shards: shards, pinned: pinned]
}

// The lanes of the map. Each runs on any node of the pool, whatever its
// architecture: the image lanes run the image and the vh of the node's own.
// Image build compiles in a BuildKit container, outside ci/run.sh's memory cap,
// and Two builds runs a shard of the docker class, so both ask for that class.
List laneUnits() {
  def units = []
  // gofmt, go vet, tidy drift, golangci-lint.
  units << [name: 'Lint', minutes: 30, cpus: 2, label: poolLabel(), body: { unitStep('ci/run.sh ci/lint.sh') }]
  units << [name: 'Vitest', minutes: 30, label: poolLabel(), body: { unitSh(script: 'ci/shard.sh vitest') }]
  // The image in three lanes (R4). Image build cross-builds both platforms,
  // never pushed, with the one ci/image-build.sh of the build, so the root
  // Dockerfile is built once per architecture, and stashes the OCI tar and the
  // docker-save tar of each architecture as `image`. The two checks wait for it
  // alone, unstash that stash and run beside each other: Deployed check inspects
  // both platforms and runs the image of its node's architecture
  // (ci/image-check.sh), and Release dry run
  // (ci/release-check.sh) reuses the tars and builds no image of its own
  // (ci/repocheck imagebuildonce_test.go). Image build and Release dry run also
  // unstash the Web UI unit's build, so the image (ci/image-build.sh's named
  // context `web`) and the dry run's release binaries embed it and nothing
  // builds the UI again (ci/release-build.sh).
  units << [name: 'Image build', minutes: 30, cpus: 1, after: 'Web UI', needs: ['web-dist'], signal: 'Image build', label: dockerLabel(),
            body: { unitStep('ci/image-build.sh "$BOARD_CI_OUT/board-image.tar"') },
            extraStash: {
              stash name: 'image', includes: 'ci-results/board-image.tar,ci-results/board-image-arm64.tar,ci-results/board-image-oci.tar', allowEmpty: true
              imageTarStashed = true
            }]
  units << [name: 'Deployed check', minutes: 30, cpus: 3, after: 'Image build', needs: ['image'], label: poolLabel(),
            body: { unitStep('ci/image-check.sh "$BOARD_CI_OUT"') }]
  // The release dry run (SPEC 12.5): every asset built at this commit and
  // checked, nothing published.
  units << [name: 'Release dry run', minutes: 30, cpus: 3, after: 'Image build', needs: ['web-dist', 'image'], label: poolLabel(),
            body: { unitStep('ci/release-check.sh "$BOARD_CI_OUT"') }]
  units << [name: 'Allure smoke', minutes: 15, cpus: 1, label: poolLabel(),
            body: {
              unitStep('''
                set -e
                mkdir -p allure-smoke/fixture/allure-results
                BOARD_ALLURE_FIXTURE_OUT=/w/allure-smoke/fixture/allure-results \
                  ci/run.sh go test -count=1 -run '^TestAllureFormatterWritesResultsForAFixtureRun$' ./features/
                ALLURE_CACHE_DIR="$HOME/.cache/board-allure" ci/allure-smoke.sh allure-smoke/fixture allure-smoke/report
              ''')
            }]
  // Two builds beside each other on one node (R9): two shards, each in a
  // checkout of its own under a build id of its own, and the cleanup of one
  // while the other's containers run (ci/two-builds-check.sh). One of the two
  // shards is of the docker class, so the lane is too.
  units << [name: 'Two builds', minutes: 30, label: dockerLabel(), after: 'Web UI', needs: ['web-dist'],
            body: { unitStep('ci/two-builds-check.sh') }]
  return units
}

// Whether a shard of these members runs binaries built with -race: every Go and
// features shard of a build whose tests run under it, and in every build
// ci/suitecheck, whose fixtures run ci/suite.sh under it.
boolean runsRace(List members) {
  return members.contains('./ci/suitecheck') ||
    ((env.BOARD_CI_GO_EXTRA_FLAGS ?: '').contains('-race') && !members.any { it.startsWith('e2e/') })
}

// The unit of one shard of the plan (R2, R4): ci/shard.sh runs it on a node of
// its class, any pool node for `light` and one of 8 GB or more for `docker`,
// that is an amd64 one too when a member of it is pinned there.
Map shardUnit(Map shard, List pinned) {
  String id = shard.id
  String label = shardLabel(shard.cls, shard.members.any { pinned.contains(it) })
  Map u = [name: id, kind: 'shard', label: label, after: 'Web UI', needs: ['web-dist'], second: true,
           classLabel: shardLabel(shard.cls, false), race: runsRace(shard.members)]
  u.body = { shardRun(u) }
  u.extraStash = {
    if (u.selected) {
      stash name: 'select-' + id, includes: "ci-results/second/${id}/selected*"
      u.selectionStashed = true
    }
  }
  // ci/pkgtime judges the budgeted package's time by the load of its own shard.
  if (shard.members.contains(BUDGETED_PACKAGE)) {
    u.sample = true
    u.samples = 'load-samples-suite.txt'
  }
  return u
}

// The parallel map (R4): every lane and every shard of the plan, each a unit of
// its own, started together, beside them the extended lane's Stability and
// mutation units (extendedBranches()); none waits for another but on an input
// it reads. Returns the names of the lanes' and shards' units, the second
// opinions among them: the units whose results Quality reads.
List runMap(Map plan) {
  def units = laneUnits()
  for (shard in plan.shards) {
    units << shardUnit(shard, plan.pinned)
  }
  def branches = extendedBranches()
  units.each { u -> branches[u.name] = unitBranch(u) }
  parallel branches
  return units.collect { it.name } + secondUnits
}

// One run of the extended lane's stability runs (R4): ci/stability.sh 1 in a
// unit of its own, so in a checkout of its own, on any pool node, under the
// bound of a Stability run. Its log and summary stay under
// ci-results/stability/run-<i>/ (the script's TMPDIR), where ci/cause.sh reads
// them. settings are variables set in front of the script.
Map stabilityUnit(int i, String settings) {
  String run = '"$BOARD_CI_OUT/stability/run-' + i + '"'
  return [name: 'Stability ' + i, kind: 'stability', label: poolLabel(), needs: ['web-dist'], race: true,
          body: { unitStep('mkdir -p ' + run + ' && ' + settings + 'TMPDIR="$WORKSPACE/$BOARD_CI_OUT/stability/run-' + i + '" ci/stability.sh 1') }]
}

// The three stability runs, started together. Run 3 is at go test -parallel 1
// (ci/stability.sh, BOARD_STABILITY_PARALLEL): a test racing a wall-clock
// instant against its queue time fails there every time. Returns the units'
// names.
List runStability() {
  def units = [stabilityUnit(1, ''), stabilityUnit(2, ''), stabilityUnit(3, 'BOARD_STABILITY_PARALLEL=1 ')]
  def branches = [:]
  units.each { u -> branches[u.name] = unitBranch(u) }
  parallel branches
  return units.collect { it.name }
}

// The branches of the map an extended, nightly or mutation build adds: the
// Stability runs, and mutation in its mode (see the header). Each catches what
// its own script throws, so the map ends, and Quality starts, whatever
// happened in it.
def extendedBranches() {
  def branches = [:]
  if (env.CI_NIGHTLY == 'true') {
    branches['Stability'] = {
      stage('Stability') {
        catchError(buildResult: 'FAILURE', stageResult: 'FAILURE') {
          List ran = runStability()
          env.STABILITY_RESULT = ran.every { results[it] == 'pass' } ? 'passing' : 'failing'
        }
      }
    }
  }
  if (env.CI_MUTATION == 'true') {
    branches['Mutation'] = {
      stage('Mutation') {
        catchError(buildResult: 'FAILURE', stageResult: 'FAILURE') {
          runMutation()
        }
      }
    }
  }
  return branches
}

// Mutation in the build's mode: incremental (full when there is no plan to
// reuse), full or diff.
def runMutation() {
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
    runDiffMutation()
  }
}

// One mutation unit: ci/mutation.sh over lanes into its own outdir. Stryker's
// runs on amd64 under its own cap, with half the threads of its node; a Go
// unit runs on any pool node, with share of the node's threads as gremlins
// workers at GOMAXPROCS 2 each: a quarter in full mode, where the two
// executors of a phone, and the four of int21h-ws, then run about nproc
// threads in all, and half for diff mode's one Go unit. In diff mode the run
// is held to the lines changed since mutationBase, which the unit's prepare
// sets before its body runs.
Map mutationUnit(Map m, String lanes, String share, boolean diff) {
  boolean stryker = m.lanes == 'stryker'
  String tune = stryker ?
      STRYKER_MEMORY + ' BOARD_MUTATION_STRYKER_CONCURRENCY=$(( $(nproc) / 2 ))' :
      MUTATION_MEMORY + ' BOARD_MUTATION_WORKERS=$(( $(nproc) / ' + share + ' )) BOARD_MUTATION_TEST_CPU=2'
  return [name: m.name, kind: 'mutation', label: stryker ? amd64Label() : poolLabel(),
          needs: ['web-dist'],
          body: { unitSh(script: (diff ? "BOARD_MUTATION_DIFF=${mutationBase} " : '') + tune +
                                 " ci/run.sh ci/mutation.sh ci-results/mutation-units/${m.dir} ci/quality.json '${lanes}'") }]
}

// The mutation units side by side.
def runMutationUnits(List units) {
  def branches = [:]
  units.each { u -> branches[u.name] = unitBranch(u) }
  if (branches) {
    parallel branches
  }
}

// What the Mutation gate reads: the results of the units, those that left any.
def unstashMutation(List names) {
  names.each { name ->
    try {
      unstash 'res-' + slug(name)
    } catch (org.jenkinsci.plugins.workflow.steps.FlowInterruptedException e) {
      // An abort is no missing stash.
      throw e
    } catch (Throwable e) {
      echo "no results stashed for ${name}"
    }
  }
}

// Full mutation's units, then the gate over their union (see the header).
// With an incremental plan, only the units it gives work run, each over the
// lane list it names, and the gate also merges the reports it reused.
def runFullMutation(Map plan) {
  def selected = FULL_MUTATION.findAll { plan == null || plan['group.' + it.dir] }
  def units = []
  selected.each { m ->
    units << mutationUnit(m, plan == null ? m.lanes : plan['group.' + m.dir], '4', false)
  }
  runMutationUnits(units)
  // Runs whatever the units' results: a unit that left no reports fails here
  // as a missing report of every package it owned, and the CI summary still
  // gets one verdict.
  def gate = [name: 'Mutation gate', minutes: 15,
              body: {
                unstashMutation(selected.collect { it.name } + (plan == null ? [] : ['Mutation plan']))
                def dirs = selected.collect { 'ci-results/mutation-units/' + it.dir } + (plan == null ? [] : ['ci-results/mutation-ref'])
                unitStep('ci/run.sh ci/mutation-merge.sh ci-results/mutation ci/quality.json ' + dirs.join(' '))
              }]
  // No stage of its own: it runs inside the map's Mutation stage, and its
  // catchError marks that stage red (a stage nested in it would take the mark
  // and leave the Mutation stage green).
  catchError(buildResult: 'FAILURE', stageResult: 'FAILURE') {
    runUnit(gate)
  }
}

// Diff mode's two units (see the header), then the gate over both.
def runDiffMutation() {
  def units = []
  DIFF_MUTATION.each { m ->
    Map u = mutationUnit(m, m.lanes, '2', true)
    u.prepare = {
      mutationBase = mutationDiffBase()
      currentBuild.description = currentBuild.description.replaceAll('mutation\\(diff[^)]*\\)', "mutation(diff ${mutationBase.take(7)})")
    }
    units << u
  }
  runMutationUnits(units)
  def gate = [name: 'Mutation gate', minutes: 15,
              prepare: { mutationBase = mutationDiffBase() },
              body: {
                unstashMutation(DIFF_MUTATION.collect { it.name })
                def dirs = DIFF_MUTATION.collect { 'ci-results/mutation-units/' + it.dir }
                unitStep("BOARD_MUTATION_DIFF=${mutationBase} ci/run.sh ci/mutation-merge.sh ci-results/mutation ci/quality.json " + dirs.join(' '))
              }]
  catchError(buildResult: 'FAILURE', stageResult: 'FAILURE') {
    runUnit(gate)
  }
}

// The results of every unit of the map that stashed any, into this workspace.
// A unit that left none (it never got a node, or its agent was lost before the
// partial stash) is named; its failure has failed the build already.
def unstashResults(List names) {
  def lost = names.findAll { !stashedUnits[it] }
  if (lost) {
    echo 'Quality: no results to read from ' + lost.join(', ') + ' (' +
         lost.collect { it + ': ' + (results[it] ?: 'no result') + ', ' + (attemptLog[it] ? attemptSummary(attemptLog[it]) : 'no attempt') }.join('; ') + ')'
  }
  for (name in names) {
    if (stashedUnits[name]) {
      unstash 'res-' + slug(name)
    }
  }
  if (imageTarStashed) {
    unstash 'image'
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
    // The branch's turn: never two builds of a branch at once, and a newer one,
    // the nightly too, waits for the running one (see the header: a newer push
    // build stops a push build itself). The outer limit is no option here: a
    // timeout option would end the build ABORTED and its report with it, so
    // withinOuterLimit() holds Core and Perf to it, from the turn on.
    lock(resource: "village-hall-ci/${env.JOB_NAME}")
    copyArtifactPermission('/village-hall/release,/village-hall/ci/*')
  }

  parameters {
    booleanParam(name: 'EXTENDED', defaultValue: false,
                 description: 'Extended CI: -race, fresh vulnerability databases, then the stability runs')
    booleanParam(name: 'MUTATION', defaultValue: false,
                 description: 'Mutation testing in diff mode: only the lines changed since the merge base with main (on main: since HEAD~1), in the map beside the shards')
    booleanParam(name: 'MUTATION_FULL', defaultValue: false,
                 description: 'Full mutation testing: a unit per lane of ci/quality.json and one for Stryker, side by side, and one gate (120-minute bound per unit), as the nightly build of main does on Sundays')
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
          turnTaken = nowMs()
          boolean timer = !currentBuild.getBuildCauses('hudson.triggers.TimerTrigger$TimerTriggerCause').isEmpty()
          boolean nightly = params.EXTENDED || timer
          env.CI_NIGHTLY = nightly ? 'true' : 'false'
          notePool()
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
          def lanes = ['core'] + (nightly ? ['stability'] : []) + (env.CI_MUTATION == 'true' ? ["mutation(${env.CI_MUTATION_MODE})"] : [])
          currentBuild.description = 'pool: ' + lanes.join(' + ') + (nightly ? ' (-race)' : '')
          // Before the map: the toolchain image of both architectures, and the
          // web UI, built once per build (R9 l): ci/web-build.sh writes
          // internal/webui/dist, which the unit stashes as web-dist. The shards,
          // Image build, Release dry run and Quality (needs) unstash it and run no web build of their own
          // (ci/shard.sh finds the build's marker), and the Image build lane's image embeds
          // it too (ci/image-build.sh passes it as the Dockerfile's named context `web`).
          def webUI = [name: 'Web UI', minutes: 15, cpus: 2, signal: 'Web UI', label: poolLabel(),
                       body: { unitStep('ci/run.sh ci/web-build.sh') },
                       extraStash: { stash name: 'web-dist', includes: 'internal/webui/dist/**', allowEmpty: true }]
          // A push build stops here once a newer push build of the branch exists,
          // and every build at its outer limit (outerMinutes()): each unit has
          // its own bound, and the limit ends a build whose units are still
          // waiting for a node, which it then names (noteOuterLimit()).
          runCore {
            def before = publishBranches()
            before['Web UI'] = unitBranch(webUI)
            parallel before
            // The map, and Quality once every unit of it has ended, pass or
            // fail, the extended lane's units included.
            waiting['Quality'] = 'the map to end'
            List mapped = runMap(readShardPlan(readTrusted('ci/shards.json')))
            waiting.remove('Quality')
            stage('Quality') {
              catchError(buildResult: 'FAILURE', stageResult: 'FAILURE') {
                env.QUALITY_RESULT = 'failing'
                // Last of the phase, so every build waits out its whole run: 9 minutes on a
                // phone, 3 on an amd64 node.
                runUnit([name: 'Quality', minutes: 30, cpus: 4, label: amd64Label(), needs: stashedUnits['Web UI'] ? ['web-dist'] : [], prepare: { unstashResults(mapped) },
                         body: {
                           if (env.CI_NIGHTLY == 'true') {
                             // Nightly only (concurrent builds share the volume): fresh govulncheck
                             // data, and the Go build cache bounded by BOARD_CI_GOCACHE_MAX_MB.
                             int trim = unitStep("ci/run.sh sh -c 'rm -rf /go-cache/xdg-cache/govulncheck && ci/gocache-trim.sh'", 'trim')
                             if (trim != 0) {
                               return trim
                             }
                           }
                           // Quality builds no web UI: it unstashes the Web UI unit's dist
                           // (needs above), when that unit left one: no gate reads it, so a
                           // lost Web UI unit does not keep the gates from their verdicts. It runs `npm ci` only because crap-ts and the
                           // openapi gates read web/node_modules.
                           int rc = unitStep("ci/run.sh sh -c '[ -d web/node_modules ] || (cd web && npm ci --no-audit --no-fund)'", 'npm')
                           if (rc != 0) {
                             return rc
                           }
                           // Every shard's results merged, and "N/M shards passed". Status 1
                           // is a shard that did not pass, whose unit is red by itself, or a
                           // leg divergence, which the report's ci/flakygate.sh fails: only a
                           // merge that could not be made (2) stops Quality.
                           int merged = unitStep('ci/run.sh ci/shard-merge.sh "$BOARD_CI_OUT"', 'merge')
                           if (merged > 1) {
                             return merged
                           }
                           int gates = unitStep('ci/run.sh ci/quality.sh "$BOARD_CI_OUT" ci/quality.json --mutation-deferred', 'gates')
                           // The gates' own status, for ci/cause.sh: it reports the unit as over
                           // its test time budget, on ci/pkgtime's trusted-load line, only when
                           // the gates passed (quality-gates-rc.txt is 0).
                           writeFile file: "${env.BOARD_CI_OUT}/quality-gates-rc.txt", text: "${gates}\n"
                           // R9 e: the merged Go junit holds each budgeted package
                           // (ci/pkgtime/budgets.json) to its test time; the gates above and
                           // this check both run, and either failing fails the unit.
                           // A -race build (nightly, EXTENDED) is held to ci/pkgtime/budgets-race.json,
                           // R9 e's 110 s (raised once, by operator ruling,): the race detector's slowdown is not the package's.
                           // -load names the samples of the shard that ran the budgeted package
                           // (ci-results/load-samples-suite.txt) and
                           // makes the plain budget hard under trusted load (no row's load1 over 12): an
                           // overrun then fails the unit. Under untrusted load (a row over 12) it is an
                           // "advisory: over budget under load <max load1>" line, and with no samples file
                           // or no row the load is unknown and the check fails. The -race budget is
                           // advisory in every case (operator ruling: the detector's slowdown is not the
                           // package's); -race only names it in the advisory line. A missing testsuite fails.
                           // ci/goexec.sh (go build, then run) keeps pkgtime's own status, which go run
                           // would make 1: 3 is a failure on the trusted budget verdict alone, the unit's
                           // fail:3 that ci/cause.sh reports as over its budget; any other failure is 1.
                           String budgetsFile = (env.BOARD_CI_GO_EXTRA_FLAGS ?: '').contains('-race') ? 'ci/pkgtime/budgets-race.json' : 'ci/pkgtime/budgets.json'
                           String raceFlag = budgetsFile.contains('-race') ? '-race' : ''
                           int budgets = unitStep("ci/run.sh ci/goexec.sh ./ci/pkgtime -junit \"\$BOARD_CI_OUT/junit-go.xml\" -budgets ${budgetsFile} -load \"\$BOARD_CI_OUT/load-samples-suite.txt\" ${raceFlag}", 'budgets')
                           // The merged report holds the tests of this commit, none missing and
                           // none doubled (ci/shard-check.sh). Last: its npm installs are not
                           // part of what the gates scan.
                           int same = unitStep('ci/run.sh ci/shard-check.sh "$BOARD_CI_OUT"', 'check')
                           gates != 0 ? gates : budgets != 0 ? budgets : same
                         }])
                env.QUALITY_RESULT = results['Quality'] == 'fail' ? 'failing' : 'passing'
                // Perf's condition, with STABILITY_RESULT: every lane and shard and
                // Quality passed. Mutation is no part of it.
                env.CORE_RESULT = results['Quality'] == 'pass' && mapped.every { results[it] == 'pass' } ? 'passing' : 'failing'
              }
            }
          }
        }
      }
    }

    stage('Perf') {
      when {
        beforeAgent true
        expression { env.CI_NIGHTLY == 'true' && env.STABILITY_RESULT == 'passing' && env.CORE_RESULT == 'passing' }
      }
      steps {
        script {
          // Perf (perfUnit) runs after every other unit of the build, so
          // nothing of this build runs beside it: its p99 and RSS gates measure
          // the product, not suites or mutants. Its failure fails the build
          // like any unit's.
          def perf = perfUnit()
          withinOuterLimit {
            unitMarkingStage(perf)
          }
        }
      }
    }
  }

  post {
    always {
      script {
        // Superseded (R8), whether or not a unit saw the stop (NOT_BUILT is
        // the result Jenkins' own supersession stops a build with, and nothing
        // else here sets it): ABORTED, and no report, so the build ends at once
        // and gives up its turn and executors to the newer build, which reports
        // this branch.
        if (isSuperseded() || currentBuild.currentResult == 'NOT_BUILT') {
          endSuperseded()
          echo timingReport()
          return
        }
        noteOuterLimit()
        // The report on one pool node over every unit's stash.
        // A newer push build stops a push build's report too.
        untilSuperseded {
          try {
            timeout(time: 30, unit: 'MINUTES') {
              node(poolLabel()) {
                try {
                  sh 'rm -rf ci-results ci-summary allure-report previous'
                  // The report runs the build's own scripts (ci/flakygate.sh, ci/cause.sh,
                  // ci/jenkins-report.sh), so it checks out the build's revision: a
                  // report workspace no unit used holds no checkout at all, and one a
                  // unit used may hold another build's.
                  checkout scm
                  // The Perf runs before the last, in case a try after them was
                  // cut off; res-perf, unstashed below, holds the newer files.
                  if (perfRuns > 0) {
                    try {
                      unstash 'perf-runs'
                    } catch (Throwable e) {
                      echo "the earlier Perf runs are not stashed: ${e}"
                    }
                  }
                  // Plain lists: a map's key view is not serializable across steps.
                  for (String name : attemptLog.collect { it.key }) {
                    try {
                      unstash 'res-' + slug(name)
                    } catch (Throwable e) {
                      echo "no results stashed for ${name}"
                    }
                  }
                  // A leg-divergence list with a line in it fails the build
                  // (ci/flakygate.sh), whatever else the report does.
                  catchError(buildResult: 'FAILURE', stageResult: 'FAILURE') {
                    sh 'ci/flakygate.sh "$BOARD_CI_OUT"'
                  }
                  writeFile file: 'ci-results/distributed/timing.md', text: timingReport()
                  echo timingReport()
                  // Why a build stopped at its outer limit is red (ci/cause.sh).
                  if (limitText) {
                    writeFile file: 'ci-results/outer-limit.txt', text: limitText + '\n'
                  }
                  // A failed build's description gets its cause line (ci/summary.sh --cause,
                  // which prints ci/cause.sh's line whole, from the records the units
                  // wrote: timing.md, outer-limit.txt, the shards' records, leg-divergence.txt): every
                  // cause that applies, in the order test, gate, infrastructure,
                  // timeout, joined by ", ". It runs on the agent itself (a POSIX shell,
                  // grep and awk; no CI image, no Docker), so a build that failed on
                  // infrastructure still gets its cause. Never fatal to the report.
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
                  // A report that cannot be made is logged and leaves the colour to
                  // the lanes and shards.
                  catchError(buildResult: 'SUCCESS', stageResult: 'FAILURE') {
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
                  // infrastructure attempts.
                  String infraAttempts = fileExists('ci-summary/attempts.txt') ? readFile('ci-summary/attempts.txt').trim() : ''
                  addSummary(icon: 'symbol-time-outline plugin-ionicons-api',
                             text: 'Distributed: ' + attemptLog.size() + ' units on ' +
                                   attemptLog.values().flatten().collect { it.node }.findAll { it }.unique().sort().join(', ') +
                                   (infraAttempts ? '; ' + infraAttempts : '') +
                                   ' (<a href="' + env.BUILD_URL + 'artifact/ci-results/distributed/timing.md">timing</a>, ' +
                                   '<a href="' + env.BUILD_URL + 'CI_20summary/">infrastructure retries</a>)')
                  // The commit, for a later incremental mutation run that reuses
                  // this build's reports (ci/mutation-plan.sh).
                  if (commitSha) {
                    writeFile file: 'ci-results/commit.txt', text: commitSha + '\n'
                  }
                  archiveArtifacts artifacts: 'ci-results/**/*.txt, ci-results/**/*.xml, ci-results/**/*.out, ci-results/*.cdx.json, ci-results/mutation/*.json, ci-results/mutation/stryker/mutation.json, ci-results/stability/**/*.log, ci-results/perf.json, ci-results/perf-run-*.json, ci-results/distributed/**, ci-summary/**, allure-history/**',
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
    }
    cleanup {
      script {
        def watched = env.BRANCH_NAME == 'main' || env.CI_NIGHTLY == 'true' || env.CI_MUTATION == 'true'
        // A newer push build stops a push build's notification too, the last
        // thing it does, and a build superseded before it sends none.
        untilSuperseded {
          // agent none: notifyTelegram's sh needs a workspace.
          try {
            timeout(time: 10, unit: 'MINUTES') {
              node(poolLabel()) {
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
}
