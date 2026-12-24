// Command judge decides the Jenkins Perf unit's exit status (SPEC §14, §15.4):
// after ci/loadsample.sh has exited it reads the unit's load samples and the
// harness's perf.json, applies the trusted / untrusted / unknown load cases to
// the latency and throughput gates (idle RSS stays hard), and records the case
// and the maximum load1 in perf.json.
//
//	go run ./ci/perf/judge -dir ci-results -load ci-results/load-samples-perf.txt
//
// Given the runs of up to three nodes it answers for them together: green
// (exit 0), red (1, or 3 on latency and throughput breaches alone) or another
// run on another node is needed (4).
//
//	go run ./ci/perf/judge -run first/perf.json,first/load.txt -run second/perf.json,second/load.txt
//
// -final says no further run can follow, so the answer is green or red, and
// -harness gives the exit status of the last run's harness: non-zero with every
// gate of that run measured is a failure of its own (1).
package main

import (
	"os"

	"github.com/n-orlov/village-hall/ci/perf"
)

// exit ends the process; a test replaces it.
var exit = os.Exit

func main() { exit(perf.RunJudge(os.Args[1:], os.Stdout, os.Stderr)) }
