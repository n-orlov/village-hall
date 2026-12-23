// propagated.go: a Go parent that failed by a call of its own as well as through a
// subtest, and whether it would have failed had its subtests passed.
package main

import (
	"slices"
	"strings"
)

// What a test says of itself on the line after its "--- FAIL:" when it failed as
// well by itself as through a subtest, or in the run made for it alone
// (ci/go-test-names.sh).
const (
	failedByRace = "failed by a data race of its own"
	failedByCall = "failed by a call of its own"
)

// ownFailure is that line, "" when there is none.
func ownFailure(c junitCase) string {
	if c.Failure == nil {
		return ""
	}
	lines := strings.Split(c.Failure.Text, "\n")
	at := slices.IndexFunc(lines, func(line string) bool {
		return strings.HasPrefix(strings.TrimSpace(line), "--- FAIL: "+c.Name+" (")
	})
	if at < 0 || at+1 == len(lines) {
		return ""
	}
	switch line := strings.TrimSpace(lines[at+1]); line {
	case failedByRace, failedByCall:
		return line
	}
	return ""
}

// byItself: the failed parent would have failed had no subtest of it. A data race
// of its own is one whatever the subtests did. A failing call says nothing yet: it
// may be the subtests' failure passed on, as Go itself passes it on
// (`if !t.Run(…) { t.FailNow() }`), and a parent that made none may not have come to
// its own check (`if ready && got != want`). alone says whether the parent failed
// when it ran again as if its subtests passed (neutral.go).
func byItself(c junitCase, alone func() (bool, error)) (bool, error) {
	if ownFailure(c) == failedByRace {
		return true, nil
	}
	return alone()
}
