// Runs the Jenkinsfile's own runMap and publishBranches, and for an extended
// scenario runStability and runFullMutation (or runDiffMutation), with runUnit and the commands of
// a unit's body replaced by recorders, over the scenarios of shardmap_test.go
// and extendedlane_test.go, and prints one JSON result per scenario.
// Arguments: the directory holding Jenkinsfile and scenarios.json. Groovy 2.4,
// as on the Jenkins controller.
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
}''')

new JsonSlurper().parseText(new File(dir, 'scenarios.json').text).each { sc ->
  def script = new GroovyShell(loader).parse(source)
  def started = []
  def parallels = []
  def current = null
  def binding = new Binding()
  [
    env: new HashMap(sc.env ?: [:]), params: [:],
    echo: { },
    error: { String s -> throw new RuntimeException(s) },
    stage: { String n, Closure c -> c() },
    // As the step: a unit's error() ends its branch, not the map. A failed
    // assertion is no RuntimeException and still ends the probe.
    catchError: { Map m, Closure c -> try { c() } catch (RuntimeException e) { } },
    // The branches run one after another here, so a wait whose end has not come
    // would never end: it ends the branch, and its unit is not started.
    waitUntil: { Map m, Closure c -> if (!c()) { throw new RuntimeException('waits for ever') } },
    parallel: { Map m ->
      parallels << m.keySet().collect { it.toString() }
      m.values().each { it() }
    },
    labelNodes: { String l -> l in (sc.offline ?: []) ? [] : ['node-a'] },
    stash: { Map m -> },
    unstash: { String s -> },
  ].each { k, v -> binding.setVariable(k, v) }
  script.binding = binding
  script.run()
  // unitStep has a default parameter, so it is two methods; writeFile and sh
  // under it record the command whichever one is called.
  binding.setVariable('writeFile', { Map m -> current.commands << m.text.toString().trim() })
  binding.setVariable('sh', { Map m -> 0 })
  script.metaClass.unitSh = { Map m -> current.commands << m.script.toString(); 0 }
  script.metaClass.publishImage = { -> current.commands << 'publishImage'; 0 }
  script.metaClass.runUnit = { Map u ->
    current = [name: u.name.toString(), kind: u.kind, label: u.label?.toString(), after: u.after,
               signal: u.signal, bound: script.boundMinutes(u), needs: u.needs ?: [], sample: u.sample ? u.samples : null, publishes: u.publishes ?: false, race: u.race ?: false, commands: []]
    started << current
    u.body()
    script.results[u.name] = u.name in (sc.failed ?: []) ? 'fail' : 'pass'
  }
  // The Web UI unit has ended and passed.
  script.signals['Web UI'] = true
  script.results['Web UI'] = 'pass'
  def names = []
  def pinned = []
  if (sc.diff) {
    // runUnit is replaced, so no unit's prepare sets the base.
    script.mutationBase = 'abc1234'
    script.runDiffMutation()
  } else if (sc.extended) {
    names = script.runStability().collect { it.toString() }
    script.runFullMutation(null)
  } else if (sc.plan != null) {
    def plan = script.readShardPlan(sc.plan)
    pinned = plan.pinned.collect { it.toString() }
    names = script.runMap(plan).collect { it.toString() }
  } else {
    script.publishBranches().values().each { it() }
  }
  println 'RESULT ' + JsonOutput.toJson([name: sc.name, started: started, parallels: parallels, returned: names, pinned: pinned])
}
