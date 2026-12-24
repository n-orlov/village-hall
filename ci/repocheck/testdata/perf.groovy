// Runs the Jenkinsfile's own Perf stage, its script block with the functions it
// calls (runUnit and the classifier included), over the scenarios of
// perfstage_test.go, and prints one JSON result per scenario. A unit's commands
// run in a real shell, in a workspace of each try's own, against a stub
// ci/run.sh (the harness and the judge) and the repository's ci/loadsample.sh;
// stash and unstash copy files to and from a store, as the controller does.
// Arguments: the directory holding Jenkinsfile, attempt-class.sh,
// node-label.sh, loadsample.sh, run.sh and scenarios.json. Groovy 2.4, as on
// the Jenkins controller.
import groovy.json.JsonOutput
import groovy.json.JsonSlurper

def dir = new File(args[0])
def jenkinsfile = new File(dir, 'Jenkinsfile').text
// The functions before the declarative block, and the stage's script block as
// one more of them.
def block = { String text, String opening ->
  int at = text.indexOf(opening)
  assert at >= 0: "no ${opening} in the Jenkinsfile"
  int from = at + opening.length()
  int depth = 1
  int i = from
  while (depth > 0) {
    char c = text.charAt(i++)
    if (c == '{' as char) { depth++ }
    if (c == '}' as char) { depth-- }
  }
  text.substring(from, i - 1)
}
def stage = block(block(jenkinsfile, "\n    stage('Perf') {"), 'script {')
def source = jenkinsfile.substring(0, jenkinsfile.indexOf('\npipeline {'))
               .replace("@Library('homelab') _", '')
               .replaceAll('@NonCPS\n', '') + '\ndef perfStage() {' + stage + '}\n'

def loader = new GroovyClassLoader(this.class.classLoader)
loader.parseClass('''package org.jenkinsci.plugins.workflow.steps
class FlowInterruptedException extends Exception {
  List causes
  FlowInterruptedException(List causes) { super('interrupted ' + causes); this.causes = causes }
}''')
def interrupted = loader.loadClass('org.jenkinsci.plugins.workflow.steps.FlowInterruptedException')
def pipeline = new GroovyShell(loader).parse(source).getClass()
def buildClass = loader.parseClass('''class Build {
  String description = ''
  String result
  Object nextBuild
  List getBuildCauses(String c) { [] }
}''')

// An Ant include pattern, as stash reads it.
def pattern = { String ant ->
  '^' + ant.trim().replace('.', '\\.').replace('**', '\u0001').replace('*', '[^/]*').replace('\u0001', '.*') + '$'
}

new JsonSlurper().parseText(new File(dir, 'scenarios.json').text).each { sc ->
  def script = pipeline.newInstance()
  def root = new File("/tmp/perf/${sc.name.replaceAll('[^A-Za-z0-9]+', '-')}")
  def env = [BOARD_CI_OUT: 'ci-results', JOB_NAME: 'job', BUILD_NUMBER: '1']
  env.putAll(sc.env ?: [:])
  def labels = [], nodes = [], stashes = [:], unstashed = []
  int tries = 0
  boolean waits = false
  def error = null
  def shell = { String command, File cwd ->
    def vars = System.getenv().collectEntries { k, v -> [k, v] }
    vars.putAll(env.collectEntries { k, v -> [k, v.toString()] })
    def plan = tries && tries <= sc.tries.size() ? sc.tries[tries - 1] : [harness: 0, judge: 0]
    vars.putAll([STUB_HARNESS: plan.harness.toString(), STUB_JUDGE: plan.judge.toString(),
                 STUB_LOG: new File(root, 'judge.log').path])
    def p = ['sh', '-c', command].execute(vars.collect { k, v -> "${k}=${v}" }, cwd)
    def out = new StringBuffer(), err = new StringBuffer()
    p.waitForProcessOutput(out, err)
    [status: p.exitValue(), out: out.toString()]
  }
  def workspace = { new File(env.WORKSPACE) }

  def binding = new Binding()
  [
    env: env, scm: 1, params: [:], currentBuild: buildClass.newInstance(),
    echo: { },
    timeout: { Map m, Closure c -> c() },
    catchError: { Map m, Closure c ->
      try { c() } catch (RuntimeException e) { error = e.message; binding.currentBuild.result = m.buildResult }
    },
    withEnv: { List l, Closure c ->
      def held = new HashMap(env)
      l.each { def kv = it.toString().split('=', 2); env[kv[0]] = kv.length > 1 ? kv[1] : '' }
      try { c() } finally {
        env.clear()
        env.putAll(held)
      }
    },
    writeFile: { Map m ->
      def f = new File(m.file.toString())
      if (!f.absolute) { f = new File(workspace(), m.file.toString()) }
      f.parentFile.mkdirs()
      f.text = m.text.toString()
    },
    readTrusted: { String p -> new File(dir, p.replace('ci/', '')).text },
    labelNodes: { String l ->
      def excluded = (l =~ /!"([^"]+)"/).collect { it[1] }
      sc.online.findAll { !excluded.contains(it) }
    },
    checkout: { },
    stash: { Map m ->
      def held = [:]
      def includes = m.includes.toString().split(',').collect { pattern(it) }
      workspace().eachFileRecurse(groovy.io.FileType.FILES) { f ->
        def path = f.path.substring(workspace().path.length() + 1)
        if (includes.any { path ==~ it }) { held[path] = f.text }
      }
      stashes[m.name.toString()] = held
    },
    unstash: { String name ->
      if (!stashes.containsKey(name)) { throw new RuntimeException("No such saved stash ${name}") }
      unstashed << "${tries}:${name}".toString()
      stashes[name].each { path, text ->
        def f = new File(workspace(), path)
        f.parentFile.mkdirs()
        f.text = text
      }
    },
    archiveArtifacts: { Map m -> },
    cleanWs: { Map m -> workspace().deleteDir() },
    deleteDir: { },
    dir: { String d, Closure c -> c() },
    fileExists: { String p -> new File(p).exists() || new File(workspace(), p).exists() },
    readFile: { String p -> new File(p).text },
    error: { String s -> throw new RuntimeException(s) },
    node: { String label, Closure c ->
      labels << label
      def excluded = (label =~ /!"([^"]+)"/).collect { it[1] }
      def name = sc.online.find { !excluded.contains(it) }
      if (name == null) {
        // The unit waits in the queue; a person ends the build.
        waits = true
        throw interrupted.newInstance([['jenkins.model.CauseOfInterruption$UserInterruption@1']] as Object[])
      }
      nodes << name
      tries++
      env.NODE_NAME = name
      env.WORKSPACE = new File(root, "try-${tries}/ws").path
      def ci = new File(env.WORKSPACE, 'ci')
      ci.mkdirs()
      ['loadsample.sh', 'run.sh'].each { new File(ci, it).text = new File(dir, it).text }
      ['loadsample.sh', 'run.sh'].each { new File(ci, it).setExecutable(true) }
      c()
    },
    sh: { Object x ->
      Map m = x instanceof Map ? x : [script: x]
      String s = m.script.toString()
      def done = [status: 0, out: '']
      if (s.startsWith('ci/unit-step.sh')) {
        def files = (s =~ /'([^']+)'/).collect { it[1] }
        done = shell("sh -xe '${files[1]}' >'${files[0]}' 2>&1", workspace())
      } else if (s.contains('/attempt-class.sh') || s.contains('/node-label.sh')) {
        done = shell(s, root)
      } else if (s.contains('ci/attempt-id.sh') || s.contains('git ')) {
        done.out = 'x'
      }
      if (m.returnStatus) { return done.status }
      if (done.status != 0) { throw new RuntimeException('script returned exit code ' + done.status) }
      return m.returnStdout ? done.out : null
    },
  ].each { k, v -> binding.setVariable(k, v) }

  root.mkdirs()
  script.binding = binding
  script.run()
  try {
    script.perfStage()
  } catch (Throwable e) {
    error = e.message ?: e.toString()
  }
  def judged = new File(root, 'judge.log')
  println 'RESULT ' + JsonOutput.toJson([
    name: sc.name, labels: labels, nodes: nodes, waits: waits, error: error,
    outcomes: script.attemptLog['Perf'].collect { it.outcome },
    result: script.results['Perf'], stashes: stashes, unstashed: unstashed,
    judged: judged.exists() ? judged.text : '',
    runs: script.perfRuns,
  ])
}
