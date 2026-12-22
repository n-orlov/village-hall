// TEMPORARY (task 009, R8): go-01 and go-04 again, their tests reading the real
// Jenkinsfile. A one-off measurement, not the pipeline. The build of
// this commit runs every shard of ci/shards.json (and Vitest) twice on an amd64
// pool node and twice on an arm64 one, and internal/store under -race on arm64.
// The next commit puts the pipeline back.
import groovy.transform.Field

@Field List rows = []
@Field final List SHARDS = [['go-01', 'light'], ['go-04', 'docker']]

// One run of one shard. An attempt that ran no shard to its end (no node, no
// image, a lost agent) is repeated, at most 3 in all; a red shard is a result.
def measure(String id, String arch, int rep, String label) {
  String run = "${id}.${arch}.${rep}"
  String out = "measure/${run}"
  for (int attempt = 1; attempt <= 6; attempt++) {
    String result = 'no-result'
    String nodeName = '-'
    int secs = 0
    long t0 = 0
    try {
      node(label) {
        nodeName = env.NODE_NAME
        String rid = null
        try {
          timeout(time: 60, unit: 'MINUTES') {
            checkout scm
            sh 'git checkout -q --detach fa7d09ae4113245d87d7eb3dcb2ec021917d22d9 && git clean -ffdxq'
            if (sh(returnStatus: true, script: 'ci/jenkins-image.sh') != 0) {
              error('no CI image')
            }
          }
          unstash 'web-dist'
          rid = sh(returnStdout: true, script: "ci/attempt-id.sh '${env.JOB_NAME}' '${env.BUILD_NUMBER}' 'm-${run}' '${attempt}'").trim()
          sh "mkdir -p ${out} && { uptime; nproc; free -m; df -h .; } > ${out}/node.txt 2>&1"
          timeout(time: 60, unit: 'MINUTES') {
            withEnv(["RALPHD_RUN_ID=${rid}", "BOARD_CI_OUT=${out}",
                     'BOARD_CI_UNIT_TEST_TIMEOUT=55m', 'BOARD_CI_FEATURES_TEST_TIMEOUT=55m']) {
              t0 = System.currentTimeMillis()
              int rc = sh(returnStatus: true, script: "ci/shard.sh ${id}")
              secs = (int) ((System.currentTimeMillis() - t0) / 1000)
              result = fileExists("${out}/status-${id}.txt") ? readFile("${out}/status-${id}.txt").trim() : "no-status-rc-${rc}"
            }
          }
        } finally {
          if (result == 'no-result' && t0 > 0) {
            secs = (int) ((System.currentTimeMillis() - t0) / 1000)
            if (secs >= 3500) {
              result = 'timeout'
            }
          }
          if (rid) {
            sh(returnStatus: true, script: "ids=\$(docker ps -aq --filter label=ralphd.run=${rid}); [ -z \"\$ids\" ] || docker rm -f \$ids")
          }
          sh "mkdir -p ${out} && printf '%s\\t%s\\t%s\\t%s\\t%s\\t%s\\t%s\\n' '${id}' '${arch}' '${rep}' '${nodeName}' '${secs}' '${result}' '${attempt}' > ${out}/meta-${attempt}.txt"
          archiveArtifacts artifacts: "${out}/*.txt, ${out}/*.xml, ${out}/*.log", allowEmptyArchive: true
          cleanWs(deleteDirs: true, disableDeferredWipeout: true, notFailBuild: true)
        }
      }
    } catch (Throwable e) {
      echo "${run}: attempt ${attempt} on ${nodeName}: ${e}"
    }
    rows << "${id}\t${arch}\t${rep}\t${nodeName}\t${secs}\t${result}\t${attempt}"
    echo "MEASURE ${id} ${arch} ${rep} ${nodeName} ${secs}s ${result} attempt ${attempt}"
    if (result != 'no-result' && !result.startsWith('no-status')) {
      return
    }
  }
}

// internal/store under -race on a phone, with a shard's limits.
def storeRace(String label) {
  String out = 'measure/store-race.arm64.1'
  node(label) {
    String nodeName = env.NODE_NAME
    String rid = null
    try {
      timeout(time: 60, unit: 'MINUTES') {
        checkout scm
        sh 'git clean -ffdxq'
        if (sh(returnStatus: true, script: 'ci/jenkins-image.sh') != 0) {
          error('no CI image')
        }
      }
      rid = sh(returnStdout: true, script: "ci/attempt-id.sh '${env.JOB_NAME}' '${env.BUILD_NUMBER}' 'm-store-race' '1'").trim()
      timeout(time: 120, unit: 'MINUTES') {
        withEnv(["RALPHD_RUN_ID=${rid}"]) {
          sh """
            mkdir -p ${out}
            { uptime; nproc; free -m; } > ${out}/node.txt 2>&1
            cpus=\$((\$(getconf _NPROCESSORS_ONLN) / 2)); [ \$cpus -le 4 ] || cpus=4
            t0=\$(date +%s); rc=0
            BOARD_CI_MEMORY=3g BOARD_CI_CPUS=\$cpus ci/run.sh go test -race -count=1 -timeout=110m ./internal/store/ > ${out}/store-race.log 2>&1 || rc=\$?
            t1=\$(date +%s)
            result=green; [ \$rc -eq 0 ] || result=failed-rc-\$rc
            printf 'internal/store -race\\tarm64\\t1\\t%s\\t%s\\t%s\\t1\\n' '${nodeName}' \$((t1 - t0)) \$result > ${out}/meta-1.txt
            tail -n 60 ${out}/store-race.log; cat ${out}/meta-1.txt
          """
        }
      }
    } finally {
      if (rid) {
        sh(returnStatus: true, script: "ids=\$(docker ps -aq --filter label=ralphd.run=${rid}); [ -z \"\$ids\" ] || docker rm -f \$ids")
      }
      archiveArtifacts artifacts: "${out}/*.txt, ${out}/*.log", allowEmptyArchive: true
      cleanWs(deleteDirs: true, disableDeferredWipeout: true, notFailBuild: true)
    }
  }
}

def measureAll() {
  String pool = env.BOARD_CI_POOL_LABEL ?: 'village-hall-test'
  String amd = "${pool} && amd64 && docker"
  String armAny = "${pool} && arm64 && docker"
  String armBig = "${pool} && arm64 && docker && (mem-8g || mem-12g)"
  currentBuild.description = 'task 009: shard measurement, amd64 and arm64'

      stage('Web UI') {
        node(amd) {
          try {
            checkout scm
            sh 'git clean -ffdxq'
            if (sh(returnStatus: true, script: 'ci/jenkins-image.sh') != 0) {
              error('no CI image')
            }
            sh 'ci/run.sh ci/web-build.sh'
            stash name: 'web-dist', includes: 'internal/webui/dist/**'
          } finally {
            cleanWs(deleteDirs: true, disableDeferredWipeout: true, notFailBuild: true)
          }
        }
      }
      stage('Measure') {
        def branches = [:]
          // An index loop: each closure takes its own values.
        for (int rep = 1; rep <= 2; rep++) {
          for (int i = 0; i < SHARDS.size(); i++) {
            String id = SHARDS[i][0]
            String arm = SHARDS[i][1] == 'light' ? armAny : armBig
            int r = rep
            branches["${id} arm64 ${r}"] = { measure(id, 'arm64', r, arm) }
            branches["${id} amd64 ${r}"] = { measure(id, 'amd64', r, amd) }
          }
        }
        try {
          parallel branches
        } finally {
          node(amd) {
            try {
              writeFile file: 'measure/attempts.tsv', text: 'shard\tarch\trep\tnode\tseconds\tresult\tattempt\n' + rows.join('\n') + '\n'
              archiveArtifacts artifacts: 'measure/attempts.tsv'
            } finally {
              cleanWs(deleteDirs: true, disableDeferredWipeout: true, notFailBuild: true)
            }
          }
        }
      }
}

// The measuring build must survive a newer push of the branch: that one queues.
// Declarative options, as only they replace the property the pipeline's set.
pipeline {
  agent none

  options {
    disableConcurrentBuilds(abortPrevious: false)
    buildDiscarder(logRotator(numToKeepStr: '30'))
    timestamps()
    timeout(time: 600, unit: 'MINUTES')
  }

  environment {
    BOARD_CI_CACHE_VOLUME = 'board-go-cache-jenkins'
  }

  stages {
    stage('Measure') {
      steps {
        script {
          measureAll()
        }
      }
    }
  }
}
