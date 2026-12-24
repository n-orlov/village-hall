// Runs the Jenkinsfile's whole pipeline block, its stages in order and then its
// post section, with runUnit replaced by a recorder, over the scenarios of
// waits_test.go, and prints for each the units that had ended when Quality,
// Perf and the report started, with the build's result and description. A branch of a parallel step sees only what had
// ended before the step and in its own branch, so a unit beside Quality or the
// report is not taken for one that ended before it.
// A scenario's tries say how each try of its Mutation plan unit ends: that unit
// then runs through the Jenkinsfile's own runUnit, over the steps stubbed here.
// Arguments: the directory holding Jenkinsfile, scenarios.json, shards.json,
// attempt-class.sh and node-label.sh.
// Groovy 2.4, as on the Jenkins controller.
import groovy.json.JsonOutput
import groovy.json.JsonSlurper

def dir = new File(args[0])
def source = new File(dir, 'Jenkinsfile').text
               .replace("@Library('homelab') _", '')
               .replaceAll('@NonCPS\n', '')

def loader = new GroovyClassLoader(this.class.classLoader)
loader.parseClass('''package org.jenkinsci.plugins.workflow.steps
class FlowInterruptedException extends Exception {
  List causes
}''')

new JsonSlurper().parseText(new File(dir, 'scenarios.json').text).each { sc ->
  def script = new GroovyShell(loader).parse(source)
  def done = new LinkedHashSet()
  def ran = []
  def at = [:]
  def needs = [:]
  def outcomes = []
  def build = [description: '', currentResult: 'SUCCESS', previousSuccessfulBuild: null,
               getBuildCauses: { String c -> sc.timer ? ['timer'] : [] }]
  boolean skipped = false
  // The try of the Mutation plan unit that runs: how it ends, null outside it.
  String ends = null
  def tries = (sc.tries ?: []).collect { it }
  def env = new HashMap([BRANCH_NAME: 'main', JOB_NAME: 'job', BUILD_NUMBER: '8', BOARD_CI_OUT: 'ci-results'] + (sc.env ?: [:]))
  def interrupt = { String cause ->
    def e = loader.loadClass('org.jenkinsci.plugins.workflow.steps.FlowInterruptedException').newInstance()
    e.causes = [cause]
    return e
  }
  def planSh = { Map m ->
    String s = m.script.toString()
    if (s.contains('/attempt-class.sh') || s.contains('/node-label.sh')) {
      def p = ['sh', '-c', s].execute(['BOARD_POOL=pool', 'PATH=' + System.getenv('PATH')], new File('/tmp'))
      String out = p.inputStream.text
      if (p.waitFor() != 0) {
        throw new RuntimeException('script returned exit code ' + p.exitValue())
      }
      return out
    }
    if (s.contains('ci/unit-step.sh')) {
      return ends == 'command fails' ? 1 : 0
    }
    return m.returnStdout ? (s.contains('REGISTRY') ? '' : 'x') : 0
  }
  def planStash = {
    switch (ends) {
      case 'stash fails':
        throw new IOException('stash failed')
      case 'stash finds no disk':
        throw new RuntimeException('script returned exit code 1')
      case 'agent lost at the stash':
        throw interrupt('org.jenkinsci.plugins.workflow.support.steps.ExecutorStepExecution$RemovedNodeCause@1')
      case 'bound reached at the stash':
        throw interrupt('org.jenkinsci.plugins.workflow.steps.TimeoutStepExecution$ExceededTimeout@1')
    }
  }
  def binding = new Binding()
  def mark = { String what -> if (!at.containsKey(what)) { at[what] = done.collect { it } } }
  def ignore = { Closure c -> }
  def run = { Closure c -> c() }
  [
    env: env,
    params: new HashMap(sc.params ?: [:]),
    currentBuild: build, scm: 'scm', none: null,
    // The declarative pipeline.
    pipeline: run, agent: { Object a -> }, options: ignore, parameters: ignore, triggers: ignore, environment: ignore,
    stages: { Closure c -> try { c() } catch (RuntimeException e) { build.currentResult = 'FAILURE' } },
    stage: { String n, Closure c -> boolean was = skipped; c(); skipped = was },
    when: run, beforeAgent: { boolean b -> }, expression: { Closure c -> if (!c()) { skipped = true } },
    steps: { Closure c -> if (!skipped) { c() } },
    script: run,
    post: run, always: run, cleanup: run,
    success: { Closure c -> if (build.currentResult == 'SUCCESS') { c() } },
    // The steps.
    echo: { },
    error: { String s -> throw new RuntimeException(s) },
    catchError: { Map m, Closure c ->
      try { c() } catch (RuntimeException e) { if (m.buildResult == 'FAILURE') { build.currentResult = 'FAILURE' } }
    },
    waitUntil: { Map m, Closure c -> if (!c()) { throw new RuntimeException('waits for ever') } },
    parallel: { Map m ->
      def before = done.collect { it }
      def all = new LinkedHashSet(before)
      m.values().each { branch ->
        done.clear()
        done.addAll(before)
        branch()
        all.addAll(done)
      }
      done.clear()
      done.addAll(all)
    },
    timeout: { Map m, Closure c -> c() },
    node: { String l, Closure c ->
      if (!sc.tries || !tries || ends != 'plan') {
        c()
        return
      }
      ends = tries.remove(0)
      env.NODE_NAME = 'node-a'
      env.WORKSPACE = '/tmp/ws/' + sc.name.replaceAll('[^A-Za-z0-9]+', '-')
      try { c() } finally { ends = 'plan' }
    },
    withEnv: { List l, Closure c -> c() },
    writeFile: { Map m -> if (ends) { def f = new File(m.file.toString()); f.parentFile.mkdirs(); f.text = m.text.toString() } },
    readFile: { String path -> ends ? sc.plan : '' },
    specific: { String n -> n }, copyArtifacts: { Map m -> }, archiveArtifacts: { Map m -> },
    readTrusted: { String path -> new File(dir, path.replace('ci/', '')).text },
    labelNodes: { String l -> ['node-a'] },
    sh: { Object a ->
      if (ends) {
        return planSh(a instanceof Map ? a : [script: a])
      }
      if (a.toString().contains('ci/flakygate.sh')) { mark('report') }
      return 0
    },
    checkout: { Object s -> }, stash: { Map m -> planStash() }, unstash: { String s -> },
  ].each { k, v -> binding.setVariable(k, v) }
  script.binding = binding
  script.metaClass.notePool = { -> }
  script.metaClass.outerMinutes = { -> 180 }
  script.metaClass.noteOuterLimit = { -> }
  script.metaClass.untilSuperseded = { Closure c -> c() }
  script.metaClass.isSuperseded = { -> false }
  script.metaClass.wipeWorkspace = { -> }
  script.metaClass.mutationReference = { -> sc.ref ?: '' }
  def runUnit = script.metaClass.getMetaMethod('runUnit', [Map] as Class[])
  script.metaClass.runUnit = { Map u ->
    String name = u.name.toString()
    if (sc.tries && name == 'Mutation plan') {
      ends = 'plan'
      ran << name
      try {
        runUnit.invoke(script, [u] as Object[])
      } finally {
        ends = null
        done << name
        // Outside Jenkins a closure's write to a @Field lands in the binding.
        if (binding.hasVariable('mutationPlanText')) {
          script.@mutationPlanText = binding.getVariable('mutationPlanText')
        }
        outcomes = script.attemptLog[name].collect { it.outcome }
      }
      return
    }
    mark(name)
    needs[name] = (u.needs ?: []).collect { it.toString() }
    // A unit that never got a node, or lost its agent, stashed nothing.
    script.stashedUnits[u.name] = !(name in (sc.lost ?: []))
    boolean failed = name in (sc.failed ?: [])
    script.results[u.name] = failed ? 'fail' : 'pass'
    script.attemptLog[u.name] = [[n: 1, node: 'node-a', queued: 1L, start: 1L, end: 1L, outcome: failed ? 'fail:1' : 'pass']]
    ran << name
    done << name
    if (failed) {
      throw new RuntimeException(name + ' failed')
    }
  }
  script.run()
  println 'RESULT ' + JsonOutput.toJson([name: sc.name, ran: ran, at: at, needs: needs, planTries: outcomes,
                                          result: build.currentResult, description: build.description])
}
