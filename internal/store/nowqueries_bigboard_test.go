//go:build !race

package store_test

import "testing"

// This file holds the one Now-read test that runs only without -race. Its 33000
// seeded tasks and their leases take about 2.5 minutes under the race detector
// on an idle machine (the instrumented pure-Go SQLite driver, about 35 times
// slower than without it) and well past the package's test alarm on a loaded CI
// node. The read is one goroutine, so the detector has nothing to find in it;
// every build, the push build included, runs it without -race.

func TestTheNowReadAnswersABoardPastEveryBoundParameterLimit(t *testing.T) {
	// 33000 seeded tasks are all on the board, past SQLite's 32766 bound
	// parameters per statement, which a list of one parameter per task cannot
	// pass
	small := readWithSeededLeases(t, 20)
	large := readWithSeededLeases(t, 33000)
	if small.statements != large.statements {
		t.Errorf("%d statements with %d due leases but %d with %d: the read is not constant",
			small.statements, small.mix.due, large.statements, large.mix.due)
	}
	if large.expired != large.mix.due || large.stillLive != large.mix.liveNotDue {
		t.Errorf("seeded %+v; the read left %d expired and %d live", large.mix, large.expired, large.stillLive)
	}
}
