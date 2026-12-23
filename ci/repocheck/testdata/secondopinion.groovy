// Runs the Jenkinsfile's own runMap, runShard and runUnit over a plan of one
// shard, with stub pipeline steps and each command's exit status from the
// scenario, and prints one JSON result per scenario of secondopinion_test.go.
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
def buildClass = loader.parseClass('''class Build {
  String description = ''
  String result
  List causes = []
  Object nextBuild
  List getBuildCauses(String c) { causes.findAll { it == c } }
}''')
def causes = [
  user : 'jenkins.model.CauseOfInterruption$UserInterruption@1',
  bound: 'org.jenkinsci.plugins.workflow.steps.TimeoutStepExecution$ExceededTimeout@1',
]

new JsonSlurper().parseText(new File(dir, 'scenarios.json').text).each { sc ->
  def script = pipeline.newInstance()
  def env = [:]
  def build = buildClass.newInstance()
  def root = "/tmp/second/${sc.name.replaceAll('[^A-Za-z0-9]+', '-')}"
  def stashes = [] as Set
  def files = [] as Set  // of the workspace of the try
  def commands = []      // what the shard's two units ran
  def bounds = [:]
  def archived = []
  def seconds = new LinkedList(sc.second ?: [])
  def secondTry = null   // how this try of the second run ends
  def error = null
  // The online nodes a label names: without those it excludes, and only the
  // amd64 ones, when the scenario names them, if it asks for those.
  def matching = { String label ->
    def excluded = (label =~ /!"([^"]+)"/).collect { it[1] }
    sc.online.findAll { !excluded.contains(it) && (!sc.amd64 || !label.contains('amd64') || it in sc.amd64) }
  }

  def shell = { String s ->
    def p = ['sh', '-c', s].execute(['BOARD_POOL=' + env.BOARD_POOL, 'PATH=' + System.getenv('PATH')], new File('/tmp'))
    def out = p.inputStream.text
    if (p.waitFor() != 0) {
      throw new RuntimeException('script returned exit code ' + p.exitValue())
    }
    return out
  }
  // The exit status of a unit's command, by its own text.
  def command = { String c ->
    if (!c.contains('go-01')) {
      return 0
    }
    commands << [c.trim(), env.NODE_NAME, env.BOARD_CI_OUT ?: '', script.results['go-01'] ?: '']
    if (c.contains('-second go-01')) {
      if (sc.selected) {
        files << 'ci-results/second/go-01/selected'
      }
      return 0
    }
    if (c.contains('--only')) {
      secondTry = seconds.removeFirst()
      switch (secondTry) {
        case 'fail': return 1
        case 'lost': throw new IOException('channel closed')
        case 'bound': throw interrupted.newInstance([[causes.bound]] as Object[])
        case 'user': throw interrupted.newInstance([[causes.user]] as Object[])
        default: return 0
      }
    }
    if (c.contains('-verdict go-01')) {
      return secondTry == 'pass' ? 0 : 1
    }
    switch (sc.first) {
      case 'fail': return 1
      case 'bound': throw interrupted.newInstance([[causes.bound]] as Object[])
      default: return 0
    }
  }

  def binding = new Binding()
  [
    env: env, scm: 1, params: [:], currentBuild: build,
    echo: { String s ->
      def m = (s =~ /^unit (go-01.*): try \d+ on .*, bound (\d+) minutes$/)
      if (m.find()) {
        bounds[m.group(1)] = m.group(2) as int
      }
    },
    error: { String s -> throw new RuntimeException(s) },
    stage: { String n, Closure c -> c() },
    catchError: { Map m, Closure c ->
      try {
        c()
      } catch (RuntimeException e) {
        build.result = m.buildResult
      }
    },
    waitUntil: { Map m, Closure c -> if (!c()) { throw new RuntimeException('waits for ever') } },
    parallel: { Map m -> m.values().each { it() } },
    timeout: { Map m, Closure c -> c() },
    withEnv: { List l, Closure c ->
      def before = new HashMap(env)
      l.each { def kv = it.toString().split('=', 2); env[kv[0]] = kv[1] }
      try {
        c()
      } finally {
        def node = env.NODE_NAME
        env.clear()
        env.putAll(before)
        env.NODE_NAME = node
      }
    },
    writeFile: { Map m ->
      def path = m.file.toString()
      def f = new File(path.startsWith('/') ? path : "${env.WORKSPACE}/${path}")
      f.parentFile.mkdirs()
      f.text = m.text.toString()
    },
    readFile: { String p -> '' },
    fileExists: { String p -> p in files },
    readTrusted: { String p -> new File(dir, p.replace('ci/', '')).text },
    labelNodes: { String l -> matching(l) },
    checkout: { }, deleteDir: { }, dir: { String d, Closure c -> c() },
    stash: { Map m -> stashes << m.name.toString() },
    unstash: { String s ->
      if (s.startsWith('select-') && !(s in stashes)) {
        throw new RuntimeException('no such saved stash ' + s)
      }
    },
    archiveArtifacts: { Map m -> archived << m.artifacts.toString() },
    cleanWs: { Map m -> },
    node: { String label, Closure c ->
      if (!matching(label)) {
        // The unit waits in the queue until another node comes online.
        sc.online = sc.online + (sc.later ?: [])
        sc.later = []
      }
      if (!matching(label)) {
        throw new Error('waits for ever for a node of ' + label)
      }
      env.NODE_NAME = matching(label)[0]
      env.WORKSPACE = "${root}/${env.NODE_NAME}"
      new File(env.WORKSPACE).mkdirs()
      files.clear()
      c()
    },
    sh: { Object x ->
      Map m = x instanceof Map ? x : [script: x]
      String s = m.script.toString()
      if (s.contains('/attempt-class.sh') || s.contains('/node-label.sh')) {
        return shell(s)
      }
      if (s.startsWith('ci/unit-step.sh')) {
        def step = new File((s =~ /'([^']+\.sh)'$/)[0][1]).text
        if (step.contains('ci/unitrun.sh')) {
          step = new File("${env.WORKSPACE}/.unit-command").text
        }
        return command(step)
      }
      return m.returnStatus ? 0 : m.returnStdout ? (s.contains('REGISTRY') ? '' : 'x') : null
    },
  ].each { k, v -> binding.setVariable(k, v) }
  script.binding = binding
  script.run()
  script.signals['Web UI'] = true
  script.results['Web UI'] = 'pass'

  def returned = []
  try {
    returned = script.runMap([shards: [[id: 'go-01', cls: 'light', members: ['./pkg']]], pinned: sc.pinned ? ['./pkg'] : []]).collect { it.toString() }
  } catch (Throwable e) {
    error = e.message ?: e.toString()
  }
  def units = script.attemptLog.findAll { it.key.startsWith('go-01') }.collectEntries { name, tries ->
    [name, [labels: tries.collect { it.label.toString() }, nodes: tries.collect { it.node }, outcomes: tries.collect { it.outcome },
            result: script.results[name], bound: bounds[name]]]
  }
  println 'RESULT ' + JsonOutput.toJson([
    name: sc.name, units: units, returned: returned.findAll { it.startsWith('go-01') }, buildResult: build.result,
    commands: commands, archived: archived.findAll { it.contains('second-opinion') }, error: error,
  ])
}
