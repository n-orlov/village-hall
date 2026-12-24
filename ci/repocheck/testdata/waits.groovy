// Runs the Jenkinsfile's whole pipeline block, its stages in order and then its
// post section, with runUnit replaced by a recorder, over the scenarios of
// waits_test.go, and prints for each the units that had ended when Quality,
// Perf and the report started, with the build's result and description. A branch of a parallel step sees only what had
// ended before the step and in its own branch, so a unit beside Quality or the
// report is not taken for one that ended before it.
// Arguments: the directory holding Jenkinsfile, scenarios.json and shards.json.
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
  def build = [description: '', currentResult: 'SUCCESS', previousSuccessfulBuild: null,
               getBuildCauses: { String c -> sc.timer ? ['timer'] : [] }]
  boolean skipped = false
  def binding = new Binding()
  def mark = { String what -> if (!at.containsKey(what)) { at[what] = done.collect { it } } }
  def ignore = { Closure c -> }
  def run = { Closure c -> c() }
  [
    env: new HashMap([BRANCH_NAME: 'main', JOB_NAME: 'job', BOARD_CI_OUT: 'ci-results'] + (sc.env ?: [:])),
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
    node: { String l, Closure c -> c() },
    readTrusted: { String path -> new File(dir, 'shards.json').text },
    labelNodes: { String l -> ['node-a'] },
    sh: { Object a -> if (a.toString().contains('ci/flakygate.sh')) { mark('report') }; 0 },
    checkout: { Object s -> }, stash: { Map m -> }, unstash: { String s -> },
  ].each { k, v -> binding.setVariable(k, v) }
  script.binding = binding
  script.metaClass.notePool = { -> }
  script.metaClass.outerMinutes = { -> 180 }
  script.metaClass.noteOuterLimit = { -> }
  script.metaClass.untilSuperseded = { Closure c -> c() }
  script.metaClass.isSuperseded = { -> false }
  script.metaClass.wipeWorkspace = { -> }
  script.metaClass.mutationReference = { -> sc.ref ?: '' }
  script.metaClass.runUnit = { Map u ->
    String name = u.name.toString()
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
  println 'RESULT ' + JsonOutput.toJson([name: sc.name, ran: ran, at: at, needs: needs,
                                          result: build.currentResult, description: build.description])
}
