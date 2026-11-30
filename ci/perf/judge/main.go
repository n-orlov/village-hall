// Command judge decides the Jenkins Perf unit's exit status (SPEC §14, §15.4):
// after ci/loadsample.sh has exited it reads the unit's load samples and the
// harness's perf.json, applies the trusted / untrusted / unknown load cases to
// the latency and throughput gates (idle RSS stays hard), and records the case
// and the maximum load1 in perf.json.
//
//	go run ./ci/perf/judge -dir ci-results -load ci-results/load-samples-perf.txt
package main

import (
	"os"

	"github.com/n-orlov/village-hall/ci/perf"
)

// exit ends the process; a test replaces it.
var exit = os.Exit

func main() { exit(perf.RunJudge(os.Args[1:], os.Stdout, os.Stderr)) }
