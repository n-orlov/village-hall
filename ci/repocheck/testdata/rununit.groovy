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
  long startTimeInMillis = System.currentTimeMillis()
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
  List getBuildCauses(String c) { [] }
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
  def labels = [], archived = [], wiped = [], thrown = []
  boolean cutNoted = false
  def env = [JOB_NAME: 'job', BUILD_NUMBER: '1']
  def build = buildClass.newInstance()
  build.link = sc.link

  def interrupt = { String kind ->
    if (kind == 'io') {
      return new IOException('channel closed')
    }
    if (kind == 'supersede' || kind == 'termination' || kind.startsWith('newer')) {
      build.newer = new Object()
    }
    if (kind == 'outer') {
      build.startTimeInMillis = 0L
    }
    return interrupted.newInstance([[causes[kind]].flatten()] as Object[])
  }
  // A step of the first try throws what the scenario names for it; a step on
  // the second node (the one that judges a lost try) as '<step> elsewhere'.
  def cleanupStep = { String name ->
    String step = labels.size() == 1 ? name : name + ' elsewhere'
    if (labels.size() <= 2 && sc.cleanup[step]) {
      thrown << step
      throw interrupt(sc.cleanup[step])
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
    writeFile: { Map m -> def f = new File(m.file.toString()); f.parentFile.mkdirs(); f.text = m.text.toString() },
    readTrusted: { String p -> new File(dir, p.replace('ci/', '')).text },
    labelNodes: { String l -> online },
    checkout: { }, unstash: { }, deleteDir: { }, dir: { String d, Closure c -> c() },
    stash: { Map m ->
      if (cutNoted) {
        cleanupStep('stash')
      } else if (labels.size() == 1 && sc.body == 'stashFails') {
        throw new IOException('stash failed')
      }
    },
    archiveArtifacts: { Map m -> cleanupStep('archive'); archived << labels.size() },
    cleanWs: { Map m -> cleanupStep('wipe'); wiped << labels.size() },
    error: { String s -> throw new RuntimeException(s) },
    node: { String label, Closure c ->
      labels << label
      def excluded = (label =~ /!"([^"]+)"/).collect { it[1] }
      env.NODE_NAME = online.find { !excluded.contains(it) }
      env.WORKSPACE = "/tmp/ws/${sc.name.replaceAll('[^A-Za-z0-9]+', '-')}/${env.NODE_NAME}"
      new File(env.WORKSPACE).mkdirs()
      cutNoted = false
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
      if (s.contains('docker ps -aq')) {
        cleanupStep('containers')
      }
      if (s.contains('unit-cut-')) {
        cutNoted = true
        cleanupStep('note')
      }
      return m.returnStatus ? 0 : m.returnStdout ? (s.contains('REGISTRY') ? '' : 'x') : null
    },
  ].each { k, v -> binding.setVariable(k, v) }

  def script = pipeline.newInstance()
  script.binding = binding
  script.run()
  def error = null
  try {
    script.runUnit([name: 'go-01', kind: 'shard', label: 'pool', body: {
      if (labels.size() > 1) {
        return 0
      }
      switch (sc.body) {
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
  } catch (Throwable e) {
    error = e.message ?: e.toString()
  }
  println 'RESULT ' + JsonOutput.toJson([
    name: sc.name, error: error, labels: labels, thrown: thrown, wiped: wiped, archived: archived,
    outcomes: script.attemptLog['go-01'].collect { it.outcome },
    result: build.result, description: build.description,
    // What post { always } asks before the report, which a superseded build skips.
    superseded: script.isSuperseded(),
  ])
}
