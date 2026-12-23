// Runs the Jenkinsfile's own untilSuperseded, isSuperseded and what they call,
// with stub pipeline steps, over the builds of supersede_test.go, and prints one
// JSON result per build and Jenkinsfile. Arguments: the directory holding
// scenarios.json and the Jenkinsfiles it names. Groovy 2.4, as on the Jenkins
// controller.
import groovy.json.JsonOutput
import groovy.json.JsonSlurper

def dir = new File(args[0])
def input = new JsonSlurper().parseText(new File(dir, 'scenarios.json').text)

def loader = new GroovyClassLoader(this.class.classLoader)
loader.parseClass('''package org.jenkinsci.plugins.workflow.steps
class FlowInterruptedException extends Exception {
  List causes
  FlowInterruptedException(List causes) { super('interrupted ' + causes); this.causes = causes }
}''')
// A build of the branch: the causes that started it and the next build.
def buildClass = loader.parseClass('''class Build {
  String description = ''
  String result
  List causes = []
  volatile Build nextBuild
  List getBuildCauses(String c) { causes.findAll { it == c } }
}''')
def kinds = [
  push    : ['jenkins.branch.BranchEventCause'],
  indexing: ['jenkins.branch.BranchIndexingCause'],
  timer   : ['hudson.triggers.TimerTrigger$TimerTriggerCause'],
  user    : ['hudson.model.Cause$UserIdCause'],
]
def started = { String kind -> def b = buildClass.newInstance(); b.causes = kinds[kind]; b }

input.jenkinsfiles.each { file ->
  def source = new File(dir, file).text
  source = source.substring(0, source.indexOf('\npipeline {'))
                 .replace("@Library('homelab') _", '')
                 .replaceAll('@NonCPS\n', '')
  def pipeline = new GroovyShell(loader).parse(source).getClass()
  input.scenarios.each { sc ->
    def build = started(sc.build)
    // The newer builds of the branch, in order; they exist from the start
    // (the build waited for its turn) or appear while its Core phase runs.
    def newer = sc.newer.collect(started)
    for (int i = 1; i < newer.size(); i++) {
      newer[i - 1].nextBuild = newer[i]
    }
    if (sc.waited && newer) {
      build.nextBuild = newer[0]
    }
    boolean ran = false
    boolean cut = false
    String error = null
    def script = pipeline.newInstance()
    def binding = new Binding()
    [
      params: sc.params, currentBuild: build, env: [:], echo: { },
      error: { String s -> throw new RuntimeException(s) },
      waitUntil: { Map m, Closure c ->
        while (!c()) {
          Thread.sleep(10)
        }
      },
      // Branches side by side; failFast interrupts the others at the first failure.
      parallel: { Map m ->
        boolean failFast = m.failFast
        def failures = Collections.synchronizedList([])
        def threads = []
        m.findAll { it.key != 'failFast' }.each { name, c ->
          threads << new Thread({
            try {
              c()
            } catch (InterruptedException e) {
            } catch (Throwable e) {
              failures << e
              if (failFast) {
                threads.findAll { it != Thread.currentThread() }*.interrupt()
              }
            }
          })
        }
        threads*.start()
        threads*.join()
        if (failures) {
          throw failures[0]
        }
      },
    ].each { k, v -> binding.setVariable(k, v) }
    script.binding = binding
    script.run()
    try {
      script.untilSuperseded {
        ran = true
        if (!sc.waited && newer) {
          build.nextBuild = newer[0]
        }
        try {
          // Long enough for the watch to see a newer build many times over.
          Thread.sleep(sc.stops ? 5000 : 200)
        } catch (InterruptedException e) {
          cut = true
          throw e
        }
      }
    } catch (Throwable e) {
      error = e.message ?: e.toString()
    }
    println 'RESULT ' + JsonOutput.toJson([
      jenkinsfile: file, name: sc.name, ran: ran, cut: cut, error: error,
      result: build.result, superseded: script.isSuperseded(),
    ])
  }
}
