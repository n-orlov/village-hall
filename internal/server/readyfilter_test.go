package server

import "testing"

// A ready filter is one more condition in the statement that reads the page, so a ready list costs at most one
// reader statement more than the same list without it, and a ready count at most one more than the plain count. The
// board is the one of the statement-count pins: two initiatives, a live lease, a done task each.
func TestAReadyFilterCostsAtMostOneReaderStatementMore(t *testing.T) {
	for _, c := range []struct{ name, plain, ready string }{
		{"list", "/api/v1/tasks", "/api/v1/tasks?ready=true"},
		{"list of not ready", "/api/v1/tasks", "/api/v1/tasks?ready=false"},
		{"list of an initiative", "/api/v1/tasks?initiative=aa", "/api/v1/tasks?initiative=aa&ready=true"},
		{"count", "/api/v1/tasks/count", "/api/v1/tasks/count?ready=true"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, rec := recordedBoard(t)
			plain, plainWrites := readStatements(t, s, rec, c.plain)
			ready, readyWrites := readStatements(t, s, rec, c.ready)
			if ready > plain+1 {
				t.Errorf("GET %s = %d reader statements, want at most %d (GET %s costs %d)", c.ready, ready, plain+1, c.plain, plain)
			}
			if plainWrites != 0 || readyWrites != 0 {
				t.Errorf("the reads wrote %d and %d statements, want 0 and 0", plainWrites, readyWrites)
			}
			if n := dueLookups(rec); n > 1 {
				t.Errorf("GET %s looked for a due lease %d times, want at most once", c.ready, n)
			}
		})
	}
}
