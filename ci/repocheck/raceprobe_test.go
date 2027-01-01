package repocheck

// A unit that runs binaries built with -race leaves a node whose kernel the
// race detector does not support at once (ci/race-probe.sh), before its tests
// compile there and end on it.

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRaceProbeRefusesOnlyAnUnsupportedKernel(t *testing.T) {
	script := repoScript(t, "ci/race-probe.sh")
	const refusal = "FATAL: ThreadSanitizer: unsupported VMA range"
	for name, c := range map[string]struct {
		goStub string
		rc     int
		says   string
	}{
		// The stub's build writes the program the probe then runs.
		"a supported kernel":    {`printf '#!/bin/sh\n' >"$4"; chmod +x "$4"`, 0, "the race detector runs here"},
		"an unsupported kernel": {`printf '#!/bin/sh\necho "` + refusal + `" >&2\nexit 66\n' >"$4"; chmod +x "$4"`, 1, refusal},
		"another failure":       {`printf '#!/bin/sh\necho killed\nexit 137\n' >"$4"; chmod +x "$4"`, 0, "another reason"},
		"a failed build":        {`echo "no space left" >&2; exit 1`, 0, "another reason"},
	} {
		bin := t.TempDir()
		stub := "#!/bin/sh\n[ \"$1 $2 $3\" = 'build -race -o' ] || exit 2\n" + c.goStub + "\n"
		if err := os.WriteFile(filepath.Join(bin, "go"), []byte(stub), 0o755); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("sh", script)
		cmd.Env = []string{"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH"), "TMPDIR=" + t.TempDir()}
		out, _ := cmd.CombinedOutput()
		if rc := cmd.ProcessState.ExitCode(); rc != c.rc || !strings.Contains(string(out), c.says) {
			t.Errorf("%s: exit %d, want %d and %q in:\n%s", name, rc, c.rc, c.says, out)
		}
	}
}

// The refusing node's try ends before the unit's command, and the next try runs
// on another node.
func TestRunUnitProbesForTheRaceDetectorBeforeTheCommand(t *testing.T) {
	t.Parallel()
	runs := runUnits(t, []unitScenario{
		{Name: "refused", Body: "pass", Race: 1, Cleanup: map[string]string{}},
		{Name: "refused, not judged", Body: "pass", Race: 1, Cleanup: map[string]string{"judge": "io", "judge elsewhere": "io"}},
		{Name: "no race", Body: "pass", Cleanup: map[string]string{}},
	})
	r := runs["refused"]
	outcomes := []string{"infra:race-detector-unavailable", "pass"}
	if r.Error != nil || !slices.Equal(r.Probed, []int{1, 2}) || !slices.Equal(r.Ran, []int{2}) || !slices.Equal(r.Outcomes, outcomes) ||
		len(r.Labels) != 2 || r.Labels[1] != `(pool) && !"node-a"` {
		t.Errorf("a node without the race detector: want its try ended before the command and a second one elsewhere: %+v", r)
	}
	// The second node only judges the first try, and cannot either.
	if r := runs["refused, not judged"]; r.Error != nil || !slices.Equal(r.Ran, []int{3}) || !slices.Equal(r.Outcomes, outcomes) {
		t.Errorf("a refused try no node could judge: want the same cause and a second try: %+v", r)
	}
	if r := runs["no race"]; len(r.Probed) != 0 || !slices.Equal(r.Ran, []int{1}) {
		t.Errorf("a unit without -race: want its command run and no probe: %+v", r)
	}
}

// raceUnitProblems: in a build without -race only the shard of ci/suitecheck,
// whose fixtures run under it, asks for the probe; in one with it every Go and
// features shard does and no e2e shard, lane or mutation unit.
func raceUnitProblems(t *testing.T, jf, plan string, shards []mapShard) []string {
	t.Helper()
	runs := runMaps(t, jf, []mapScenario{
		{Name: "plain", Plan: &plan},
		{Name: "race", Plan: &plan, Env: map[string]string{"BOARD_CI_GO_EXTRA_FLAGS": "-race"}},
		{Name: "extended", Extended: true},
	})
	want := map[string]map[string]bool{"plain": {}, "race": {}, "extended": {"Stability 1": true, "Stability 2": true, "Stability 3": true}}
	for _, s := range shards {
		e2e := slices.ContainsFunc(s.Members, func(m string) bool { return strings.HasPrefix(m, "e2e/") })
		want["plain"][s.ID] = slices.Contains(s.Members, "./ci/suitecheck")
		want["race"][s.ID] = !e2e
	}
	var problems []string
	for name, run := range runs {
		for _, u := range run.Started {
			if u.Race != want[name][u.Name] {
				problems = append(problems, "in the "+name+" build "+u.Name+" is wrong about the probe")
			}
		}
	}
	return problems
}

func TestUnitsThatRunUnderRaceAskForTheProbe(t *testing.T) {
	t.Parallel()
	jf := readRepoFile(t, "Jenkinsfile")
	plan := readRepoFile(t, "ci", "shards.json")
	var committed mapPlan
	if err := json.Unmarshal([]byte(plan), &committed); err != nil {
		t.Fatal(err)
	}
	shards := committed.Shards
	for _, p := range raceUnitProblems(t, jf, plan, shards) {
		t.Error(p)
	}
	for name, doctored := range map[string]string{
		"shards that never ask":        replaceOnce(t, jf, "race: runsRace(shard.members)", "race: false"),
		"ci/suitecheck left out":       replaceOnce(t, jf, "members.contains('./ci/suitecheck') ||", "false ||"),
		"e2e shards that ask":          replaceOnce(t, jf, "&& !members.any { it.startsWith('e2e/') }", ""),
		"Stability runs without probe": replaceOnce(t, jf, "needs: ['web-dist'], race: true,", "needs: ['web-dist'],"),
	} {
		if len(raceUnitProblems(t, doctored, plan, shards)) == 0 {
			t.Errorf("%s was not caught", name)
		}
	}
	if !strings.Contains(functionBody(jf, "Map secondUnit(Map u, String node) {"), "race: u.race,") {
		t.Error("a second opinion does not ask for the probe its shard asks for")
	}
}
