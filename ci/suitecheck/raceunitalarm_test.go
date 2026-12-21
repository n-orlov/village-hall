package suitecheck

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"
)

// TestSuiteScriptGivesARaceUnitPassALongerAlarmThanAPlainOne holds the alarm of
// the unit pass of a -race build (EXTENDED, the nightly) above the plain pass's:
// internal/store alone takes minutes under the race detector on an idle machine
// and several times that on a loaded CI node, so the plain alarm failed the
// package for its time and not for any test. The alarm stays a guard against a
// hang, so it is bounded above too (the Suite's own limit under -race is 120
// minutes), and BOARD_CI_UNIT_TEST_TIMEOUT still overrides it.
func TestSuiteScriptGivesARaceUnitPassALongerAlarmThanAPlainOne(t *testing.T) {
	root, err := repositoryRoot()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(root, "ci", "suite.sh"))
	if err != nil {
		t.Fatal(err)
	}
	content := stripCommentLines(string(raw))
	plain, ok := minuteDurationFlag(assignmentDefault(content, "unit_test_timeout"))
	if !ok {
		t.Fatal("the plain unit alarm has no <N>m default")
	}
	m := regexp.MustCompile(`\*' -race '\*\) unit_test_timeout=\$\{BOARD_CI_UNIT_TEST_TIMEOUT:-(\d+)m\}`).FindStringSubmatch(content)
	if m == nil {
		t.Fatal("a -race build sets no unit_test_timeout of its own, overridable by BOARD_CI_UNIT_TEST_TIMEOUT")
	}
	race, err := strconv.Atoi(m[1])
	if err != nil {
		t.Fatal(err)
	}
	if race < 2*plain {
		t.Errorf("a -race unit pass has %dm against %dm for a plain one: want at least twice as much", race, plain)
	}
	if race > 60 {
		t.Errorf("a -race unit pass has %dm: an alarm over an hour guards against no hang inside a 120-minute Suite", race)
	}
}
