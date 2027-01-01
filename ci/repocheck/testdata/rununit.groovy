// Runs the Jenkinsfile's own runUnit, with stub pipeline steps, over the
// scenarios of rununit_test.go, and prints one JSON result per scenario.
// Arguments: the directory holding Jenkinsfile, attempt-class.sh,
// node-label.sh and scenarios.json. Groovy 2.4, as on the Jenkins controller.
import groovy.json.JsonOutput
import groovy.json.JsonSlurper

def dir = new File(args[0])
def source = new File(dir, 'Jenkinsfile').text
// Everything before the declarative block: the constants and the functions.
source = source.substring(0, source.indexOf('\npipeline {'))
               .replace("@Library('homelab') _", '')
               .replaceAll('@NonCPS\n', '')

def loader = new GroovyClassLoader(this.class.classLoader)
loader.parseClass('''package org.jenkinsci.plugins.workflow.steps
class FlowInterruptedException extends Exception {
  List causes
  FlowInterruptedException(List causes) { super('interrupted ' + causes); this.causes = causes }
}''')
def interrupted = loader.loadClass('org.jenkinsci.plugins.workflow.steps.FlowInterruptedException')
def pipeline = new GroovyShell(loader).parse(source).getClass()
// currentBuild. link says how its nextBuild reads: 'vanishes' or 'unreadable'
// once a read has seen the newer build, 'broken' never.
def buildClass = loader.parseClass('''class Build {
  String description = ''
  String result
  String link
  List causes = ['jenkins.branch.BranchEventCause']
  Object newer
  boolean seen
  Object getNextBuild() {
    if (link == 'broken' || (seen && link == 'unreadable')) {
      throw new RuntimeException('nextBuild cannot be read')
    }
    if (seen && link == 'vanishes') {
      return null
    }
    seen = newer != null
    return newer
  }
  List getBuildCauses(String c) { causes.findAll { it == c } }
}''')

// The causes as Jenkins prints them. The forced termination of a build that
// still runs seconds after its abort (WorkflowRun.doTerm) names none: 'forced'
// after a person's abort, 'termination' after a newer build's. 'cancelled' is
// a newer build's stop while that build cannot be read: only its cause tells.
// The 'newer…' ones name a timeout or a lost agent once a newer build exists:
// only that build tells they are its stop.
def causes = [
  user       : 'jenkins.model.CauseOfInterruption$UserInterruption@1',
  forced     : [],
  termination: [],
  unlisted   : 'org.example.SomeOtherCause@1',
  userOnTimeout: ['org.jenkinsci.plugins.workflow.steps.TimeoutStepExecution$ExceededTimeout@1',
                  'jenkins.model.CauseOfInterruption$UserInterruption@1'],
  supersede  : 'org.jenkinsci.plugins.workflow.job.properties.DisableConcurrentBuildsJobProperty$CancelledCause@1',
  cancelled  : 'org.jenkinsci.plugins.workflow.job.properties.DisableConcurrentBuildsJobProperty$CancelledCause@1',
  outer      : 'org.jenkinsci.plugins.workflow.steps.TimeoutStepExecution$ExceededTimeout@1',
  timeout    : 'org.jenkinsci.plugins.workflow.steps.TimeoutStepExecution$ExceededTimeout@1',
  offline    : 'org.jenkinsci.plugins.workflow.support.steps.ExecutorStepExecution$RemovedNodeCause@1',
  gone       : 'org.jenkinsci.plugins.workflow.support.steps.ExecutorStepExecution$RemovedNodeTimeoutCause@1',
]
causes.newerTimeout = causes.timeout
causes.newerOffline = causes.offline
causes.newerGone = causes.gone

new JsonSlurper().parseText(new File(dir, 'scenarios.json').text).each { sc ->
  def online = ['node-a', 'node-b', 'node-c']
  // What one unit did. The steps below act for the unit now: go-01, or, while a
  // step of go-01 is out, the other unit of sc.other (beside).
  def unitState = { String name, String body, Map cleanup ->
    [name: name, body: body, cleanup: cleanup, labels: [], archived: [], wiped: [], thrown: [], ran: [],
     online: 0, cutNoted: false, error: null]
  }
  def first = unitState('go-01', sc.body, sc.cleanup)
  def other = unitState('go-02', 'lost', sc.other ? [archive: sc.other.stop] : [:])
  def now = first
  String lastScript = ''
  def probed = []
  boolean besideRan = false
  def script = pipeline.newInstance()
  def env = [JOB_NAME: 'job', BUILD_NUMBER: '1']
  def build = buildClass.newInstance()
  build.link = sc.link

  def interrupt = { String kind ->
    if (kind == 'io') {
      return new IOException('channel closed')
    }
    if (kind == 'supersede' || kind == 'termination' || kind.startsWith('newer')) {
      build.newer = buildClass.newInstance()
    }
    if (kind == 'outer') {
      script.@turnTaken = 1L
    }
    return interrupted.newInstance([[causes[kind]].flatten()] as Object[])
  }
  // A step of the first try throws what the scenario names for it; a step on
  // the second node (the one that judges a lost try) as '<step> elsewhere'.
  def beside
  def reach = { String step ->
    beside(step)
    if (now.cleanup[step]) {
      now.thrown << step
      throw interrupt(now.cleanup[step])
    }
  }
  def cleanupStep = { String name ->
    if (now.labels.size() <= 2) {
      reach(now.labels.size() == 1 ? name : name + ' elsewhere')
    }
  }
  def log = { String node, String text ->
    def d = new File("${env.WORKSPACE}@tmp/unit")
    d.mkdirs()
    new File(d, 'step.log').text = text
  }

  def binding = new Binding()
  [
    env: env, scm: 1, params: [:], currentBuild: build,
    echo: { },
    timeout: { Map m, Closure c -> c() },
    withEnv: { List l, Closure c ->
      l.each { def kv = it.toString().split('=', 2); if (kv[0] == 'BOARD_POOL') { env.BOARD_POOL = kv[1] } }
      c()
    },
    writeFile: { Map m -> lastScript = m.text.toString(); def f = new File(m.file.toString()); f.parentFile.mkdirs(); f.text = m.text.toString() },
    readTrusted: { String p -> new File(dir, p.replace('ci/', '')).text },
    labelNodes: { String l ->
      now.online++
      reach('nodes ' + now.online)
      online
    },
    checkout: { }, unstash: { }, deleteDir: { }, dir: { String d, Closure c -> c() },
    stash: { Map m ->
      if (now.cutNoted) {
        cleanupStep('stash')
      } else if (now.labels.size() == 1 && now.body == 'stashFails') {
        throw new IOException('stash failed')
      }
    },
    archiveArtifacts: { Map m -> cleanupStep('archive'); now.archived << now.labels.size() },
    cleanWs: { Map m -> cleanupStep('wipe'); now.wiped << now.labels.size() },
    error: { String s -> throw new RuntimeException(s) },
    node: { String label, Closure c ->
      now.labels << label
      beside('queue ' + now.labels.size())
      def excluded = (label =~ /!"([^"]+)"/).collect { it[1] }
      env.NODE_NAME = online.find { !excluded.contains(it) }
      env.WORKSPACE = "/tmp/ws/${sc.name.replaceAll('[^A-Za-z0-9]+', '-')}/${now.name}/${env.NODE_NAME}"
      new File(env.WORKSPACE).mkdirs()
      now.cutNoted = false
      c()
    },
    sh: { Object x ->
      Map m = x instanceof Map ? x : [script: x]
      String s = m.script.toString()
      if (s.contains('/attempt-class.sh')) {
        cleanupStep('judge')
      }
      if (s.contains('/attempt-class.sh') || s.contains('/node-label.sh')) {
        def p = ['sh', '-c', s].execute(['BOARD_POOL=' + env.BOARD_POOL, 'PATH=' + System.getenv('PATH')], new File('/tmp'))
        def out = p.inputStream.text
        if (p.waitFor() != 0) {
          throw new RuntimeException('script returned exit code ' + p.exitValue())
        }
        return out
      }
      if (s.contains('ci/cleanup-containers.sh')) {
        cleanupStep('containers')
      }
      if (s.contains('unit-cut-')) {
        now.cutNoted = true
        cleanupStep('note')
      }
      // The race probe ends with the scenario's status on the first node, 0 on a later one.
      if (lastScript.trim() == 'ci/run.sh ci/race-probe.sh' && m.returnStatus) {
        log(env.NODE_NAME, 'ci/race-probe.sh\n')
        lastScript = ''
        probed << now.labels.size()
        return now.labels.size() == 1 ? (sc.race ?: 0) : 0
      }
      return m.returnStatus ? 0 : m.returnStdout ? (s.contains('REGISTRY') ? '' : 'x') : null
    },
  ].each { k, v -> binding.setVariable(k, v) }

  script.binding = binding
  script.run()
  def run = {
    def me = now
    script.runUnit([name: me.name, kind: 'shard', label: 'pool', race: sc.race, body: {
      me.ran << me.labels.size()
      if (me.labels.size() > 1) {
        return 0
      }
      beside('command')
      switch (me.body) {
        case 'fail':
          log(env.NODE_NAME, '--- FAIL: TestX\n')
          return 1
        case 'lost':
          throw new IOException('channel closed')
        case 'bound':
          throw interrupt('timeout')
        case 'gone':
          throw interrupt('gone')
        case 'userAbort':
          throw interrupt('user')
        case 'cancelledAbort':
          throw interrupt('cancelled')
        case 'forcedAbort':
          throw interrupt('forced')
        case 'newerTimeoutAbort':
          throw interrupt('newerTimeout')
        default:
          return 0
      }
    }])
  }
  def attempt = {
    try {
      run()
    } catch (Throwable e) {
      now.error = e.message ?: e.toString()
    }
  }
  // Another unit runs, on nodes of its own, while go-01 is at the step
  // sc.other.at: parallel branches switch only while a step is out. Its agent is
  // lost, and sc.other.stop lands while its partial results are archived.
  beside = { String step ->
    if (besideRan || sc.other?.at != step) {
      return
    }
    besideRan = true
    def held = [NODE_NAME: env.NODE_NAME, WORKSPACE: env.WORKSPACE, BOARD_POOL: env.BOARD_POOL]
    now = other
    attempt()
    now = first
    env.putAll(held)
  }
  beside('start')
  attempt()
  println 'RESULT ' + JsonOutput.toJson([
    name: sc.name, error: first.error, labels: first.labels, thrown: first.thrown, wiped: first.wiped,
    archived: first.archived, ran: first.ran, probed: probed,
    otherThrown: other.thrown, otherLabels: other.labels, otherOutcomes: script.attemptLog['go-02'].collect { it.outcome },
    outcomes: script.attemptLog['go-01'].collect { it.outcome },
    result: build.result, description: build.description,
    // What post { always } asks before the report, which a superseded build skips.
    superseded: script.isSuperseded(),
  ])
}
