// Runs the Jenkinsfile's whole pipeline block, its own wrapper and its post
// section over the scenarios of outerlimit_test.go: in each the build's outer
// limit, or a person's abort, lands while one unit's command runs. Prints how
// the build ended: its result, its description and the records of its report.
// The steps stand in for Jenkins' own: an interruption that nothing converts
// makes the build ABORTED, through a catchError too, and no later result
// improves on a worse one. Parallel branches switch only while a step waits: one
// thread runs at a time. There is one executor, so while that unit holds it the
// others queue for a node or wait for a signal, and the stop finds them there.
// Arguments: the directory holding the Jenkinsfiles, scenarios.json, shards.json,
// summary.sh and cause.sh. Groovy 2.4, as on the Jenkins controller.
import groovy.json.JsonOutput
import groovy.json.JsonSlurper
import java.util.concurrent.locks.ReentrantLock

def dir = new File(args[0])
def loader = new GroovyClassLoader(this.class.classLoader)
loader.parseClass('''package org.jenkinsci.plugins.workflow.steps
class FlowInterruptedException extends Exception {
  List causes
  FlowInterruptedException(List causes) { super('interrupted ' + causes); this.causes = causes }
}''')
def interrupted = loader.loadClass('org.jenkinsci.plugins.workflow.steps.FlowInterruptedException')
def buildClass = loader.parseClass('''class Build {
  static final List ORDER = ['SUCCESS', 'UNSTABLE', 'FAILURE', 'NOT_BUILT', 'ABORTED']
  String description = ''
  String result = 'SUCCESS'
  List causes = []
  Object nextBuild
  Object previousSuccessfulBuild
  void setResult(String r) { if (ORDER.indexOf(r) > ORDER.indexOf(result)) { result = r } }
  String getCurrentResult() { result }
  Closure onRead
  List getBuildCauses(String c) { onRead(); causes.findAll { it == c } }
}''')
def causes = [
  limit: ['org.jenkinsci.plugins.workflow.steps.TimeoutStepExecution$ExceededTimeout@1'],
  user : ['jenkins.model.CauseOfInterruption$UserInterruption@1'],
  none : [],
]
// A closure of a plain Groovy script writes an @Field into the binding, where a
// method does not see it; on Jenkins both reach the one variable.
final String FIELDS = '''
void setProperty(String name, Object value) {
  def field = this.class.declaredFields.find { it.name == name }
  if (field) {
    field.accessible = true
    field.set(this, field.type == String ? value?.toString() : value)
  } else {
    super.setProperty(name, value)
  }
}
'''
def input = new JsonSlurper().parseText(new File(dir, 'scenarios.json').text)

input.jenkinsfiles.each { file ->
  def source = new File(dir, file).text
                 .replace("@Library('homelab') _", '')
                 .replaceAll('@NonCPS\n', '')
                 .replace('\npipeline {', FIELDS + '\npipeline {')
  def pipeline = new GroovyShell(loader).parse(source).getClass()
  input.scenarios.eachWithIndex { sc, number ->
    def script = pipeline.newInstance()
    def root = new File("/tmp/run/${file}/${number}")
    new File(root, 'ci').mkdirs()
    ['summary.sh', 'cause.sh'].each { new File(root, "ci/${it}").text = new File(dir, it).text }
    def env = new HashMap([BRANCH_NAME: 'feature', JOB_NAME: 'job', BUILD_NUMBER: '1', NODE_NAME: 'node-a',
                           BOARD_CI_OUT: 'ci-results', WORKSPACE: "${root}/ws".toString()])
    def build = buildClass.newInstance()
    build.causes = sc.params ? [] : ['jenkins.branch.BranchEventCause']
    long clock = 1000L
    boolean cut = false      // the build is stopped: what waits is interrupted
    boolean skipped = false
    boolean busy = false     // the executor
    def turn = new ReentrantLock()
    def change = turn.newCondition()
    def idle = Collections.synchronizedSet(new HashSet())  // the threads that wait or ended
    def stop = { interrupted.newInstance([causes[sc.stop]] as Object[]) }
    // Waits, while other threads run, until ready() holds.
    def await = { Closure ready ->
      idle << Thread.currentThread()
      change.signalAll()
      while (!ready()) {
        change.await()
      }
      idle.remove(Thread.currentThread())
    }
    // Reading the build's causes lets the other units run, as on Jenkins.
    build.onRead = {
      if (cut) {
        turn.unlock()
        Thread.sleep(5)
        turn.lock()
      }
    }
    def threads = [Thread.currentThread()]
    def ended = new HashSet()
    int starting = 0         // parallel steps that have not started all their branches
    def fileAt = { path -> path.toString().startsWith('/') ? new File(path.toString()) : new File(root, path.toString()) }
    def ignore = { Closure c -> }
    def run = { Closure c -> c() }
    def binding = new Binding()
    [
      env: env, params: new HashMap(sc.params ?: [:]), currentBuild: build, scm: 'scm', none: null,
      // The declarative pipeline.
      pipeline: run, agent: { Object a -> }, options: ignore, parameters: ignore, triggers: ignore, environment: ignore,
      stages: { Closure c ->
        try {
          c()
        } catch (Throwable e) {
          println "${file}, ${sc.name}: ${e}"
          build.setResult(interrupted.isInstance(e) ? 'ABORTED' : 'FAILURE')
        }
      },
      stage: { String n, Closure c -> boolean was = skipped; c(); skipped = was },
      when: run, beforeAgent: { boolean b -> }, expression: { Closure c -> if (!c()) { skipped = true } },
      steps: { Closure c -> if (!skipped) { c() } },
      script: run, post: run, always: run, cleanup: run,
      // The steps.
      echo: { println "${file}, ${sc.name}: ${it}" },
      error: { String s -> throw new RuntimeException(s) },
      catchError: { Map m, Closure c ->
        try {
          c()
        } catch (Throwable e) {
          if (interrupted.isInstance(e)) {
            if (m.catchInterruptions == false) {
              throw e
            }
            build.setResult('ABORTED')
          } else {
            build.setResult(m.buildResult)
          }
        }
      },
      waitUntil: { Map m, Closure c ->
        await { cut || c() }
        if (cut) {
          throw stop()
        }
      },
      parallel: { Map m ->
        def failures = []
        starting++
        def branches = m.findAll { it.value instanceof Closure }.collect { name, branch ->
          def thread = new Thread({
            turn.lock()
            try {
              branch()
            } catch (Throwable e) {
              failures << e
            } finally {
              ended << Thread.currentThread()
              idle << Thread.currentThread()
              change.signalAll()
              turn.unlock()
            }
          })
          threads << thread
          thread.start()
          await { idle.contains(thread) }
          thread
        }
        starting--
        await { ended.containsAll(branches) }
        if (failures) {
          throw failures[0]
        }
      },
      timeout: { Map m, Closure c ->
        if (m.unit != 'SECONDS') {
          c()
          return
        }
        assert m.time == (sc.params ? 300 : 180) * 60 - (int) ((clock - 1000L) / 1000): "an outer limit of ${m.time} seconds"
        try {
          c()
          if (cut && sc.forced) {
            throw interrupted.newInstance([causes.none] as Object[])
          }
        } finally {
          cut = false
        }
      },
      node: { String l, Closure c ->
        await { cut || !busy }
        if (cut) {
          throw stop()
        }
        busy = true
        try {
          c()
        } finally {
          busy = false
          change.signalAll()
        }
      },
      withEnv: { List l, Closure c ->
        l.each { def kv = it.toString().split('=', 2); env[kv[0]] = kv[1] }
        c()
      },
      sh: { Object x ->
        Map m = x instanceof Map ? x : [script: x]
        String s = m.script.toString()
        // The copies here are not executable.
        s = s.replaceFirst('^ci/summary.sh', 'sh ci/summary.sh')
        if (s.contains('ci/unit-step.sh')) {
          String unit = env.BOARD_UNIT_NAME
          if (unit == sc.at && !cut) {
            // Once every branch has started and waits.
            await { starting == 0 && idle.containsAll(threads) }
            cut = true
            clock += sc.minutes * 60000L
            change.signalAll()
            throw stop()
          }
          return unit in (sc.failed ?: []) ? 1 : 0
        }
        if (s.contains('/attempt-class.sh')) {
          return 'stop: test failure'
        }
        if (s.startsWith('sh ci/summary.sh --cause')) {
          def p = ['sh', '-c', s].execute(['BOARD_CI_OUT=ci-results', 'PATH=' + System.getenv('PATH')], root)
          def out = p.inputStream.text
          assert p.waitFor() == 0: p.errorStream.text
          return out
        }
        return m.returnStatus ? 0 : m.returnStdout ? '' : null
      },
      writeFile: { Map m -> def f = fileAt(m.file); f.parentFile.mkdirs(); f.text = m.text.toString() },
      readFile: { path -> fileAt(path).text },
      fileExists: { path -> false },
      readTrusted: { String path -> path.endsWith('shards.json') ? new File(dir, 'shards.json').text : '' },
      labelNodes: { String l -> ['node-a', 'node-b'] },
      checkout: { Object s -> }, stash: { Map m -> }, unstash: { String s -> }, archiveArtifacts: { Map m -> },
      cleanWs: { Map m -> }, dir: { String d, Closure c -> }, deleteDir: { -> },
    ].each { k, v -> binding.setVariable(k, v) }
    script.binding = binding
    script.metaClass.nowMs = { -> clock }
    script.metaClass.notePool = { -> }
    turn.lock()
    script.run()
    turn.unlock()
    def record = { String path -> def f = new File(root, 'ci-results/' + path); f.exists() ? f.text : '' }
    println 'RESULT ' + JsonOutput.toJson([
      jenkinsfile: file, name: sc.name, result: build.result, description: build.description,
      record: record('outer-limit.txt'), timing: record('distributed/timing.md'),
    ])
  }
}
