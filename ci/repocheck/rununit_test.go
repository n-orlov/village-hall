package repocheck

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

// groovyImage runs the Jenkinsfile's functions under the controller's Groovy.
const groovyImage = "groovy:2.4-jdk8@sha256:5e954fda0be19633f72372b56da32b6b054402cd746bcfcb908f9414092eef98"

// unitScenario is one run of runUnit over one unit: how the first try's command
// ends, and what its later steps throw (judge, containers, note, stash,
// archive, wipe: an interruption's kind, or io; "<step> elsewhere" on the node
// that judges a try its own node could not; "nodes <n>" is the nth reading of the
// pool's online nodes). A later try passes. Link is how the
// link to a newer build reads: "vanishes" or "unreadable" once it was seen,
// "broken" never.
type unitScenario struct {
	Name    string            `json:"name"`
	Body    string            `json:"body"`
	Cleanup map[string]string `json:"cleanup"`
	Link    string            `json:"link"`
	Other   *besideUnit       `json:"other"`
	// Race is the exit status of ci/race-probe.sh on the first node; 0 is a unit
	// that does not ask for the probe.
	Race int `json:"race"`
}

// besideUnit is another unit of the build, whose run falls into the step At of
// the first: "start" (before it), "queue <n>" (its nth node not granted yet),
// command, or a step as above. The agent of its first try is lost, and Stop
// lands while the partial results of that try are archived.
type besideUnit struct {
	At   string `json:"at"`
	Stop string `json:"stop"`
}

type unitRun struct {
	Name        string   `json:"name"`
	Error       *string  `json:"error"`
	Labels      []string `json:"labels"`
	Thrown      []string `json:"thrown"`
	Wiped       []int    `json:"wiped"`
	Archived    []int    `json:"archived"`
	Outcomes    []string `json:"outcomes"`
	Result      *string  `json:"result"`
	Description string   `json:"description"`
	Superseded  bool     `json:"superseded"`
	// Ran are the nodes, by number, the unit's command ran on.
	Ran []int `json:"ran"`
	// Probed are the nodes ci/race-probe.sh ran on.
	Probed        []int    `json:"probed"`
	OtherThrown   []string `json:"otherThrown"`
	OtherLabels   []string `json:"otherLabels"`
	OtherOutcomes []string `json:"otherOutcomes"`
}

// groovyAtOnce is how many Groovy containers run at a time. A test that runs
// one is parallel (TestGroovyTestsRunInParallel): one after another, the
// containers took most of this package's time on a phone.
const groovyAtOnce = 2

var groovySlots = make(chan struct{}, groovyAtOnce)

// startGroovy is groovyContainer, but for the test of runGroovy.
var startGroovy = groovyContainer

// runGroovy runs one script of the files in a throwaway Groovy container, with
// the directory holding them as its argument, and returns what it printed. It
// waits while groovyAtOnce containers run.
func runGroovy(t *testing.T, script string, contents map[string]string) string {
	t.Helper()
	groovySlots <- struct{}{}
	defer func() { <-groovySlots }()
	return startGroovy(t, script, contents)
}

// testcontainersSettings are the same for every container, so they are set once
// and not by t.Setenv, which a parallel test cannot call.
var testcontainersSettings = sync.OnceValue(func() error {
	err := os.Setenv("TESTCONTAINERS_RYUK_DISABLED", "true")
	if host := strings.TrimSpace(os.Getenv("BOARD_CI_DOCKER_HOST")); host != "" {
		err = errors.Join(err, os.Setenv("TESTCONTAINERS_HOST_OVERRIDE", host))
	}
	return err
})

func groovyContainer(t *testing.T, script string, contents map[string]string) string {
	t.Helper()
	var files []testcontainers.ContainerFile
	for name, content := range contents {
		files = append(files, testcontainers.ContainerFile{
			Reader: strings.NewReader(content), ContainerFilePath: "/tmp/" + name, FileMode: 0o644,
		})
	}
	if err := testcontainersSettings(); err != nil {
		t.Fatal(err)
	}
	labels := map[string]string{"ralphd.role": "sibling", "board.ci": "groovy"}
	if id := strings.TrimSpace(os.Getenv("BOARD_CI_RUN_ID")); id != "" {
		labels["ralphd.run"] = id
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	c, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{Started: true, ContainerRequest: testcontainers.ContainerRequest{
		Image:      groovyImage,
		Cmd:        []string{"groovy", "/tmp/" + script, "/tmp"},
		Files:      files,
		Labels:     labels,
		WaitingFor: wait.ForExit().WithExitTimeout(4 * time.Minute),
	}})
	if c != nil {
		defer func() { _ = c.Terminate(context.Background(), testcontainers.StopTimeout(0)) }()
	}
	if err != nil {
		t.Fatalf("running Groovy through the docker socket: %v", err)
	}
	logs, err := c.Logs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = logs.Close() }()
	out, err := io.ReadAll(logs)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// runUnits runs testdata/rununit.groovy over the repository's Jenkinsfile and
// classifier scripts.
func runUnits(t *testing.T, scenarios []unitScenario) map[string]unitRun {
	t.Helper()
	in, err := json.Marshal(scenarios)
	if err != nil {
		t.Fatal(err)
	}
	probe, err := os.ReadFile("testdata/rununit.groovy")
	if err != nil {
		t.Fatal(err)
	}
	out := runGroovy(t, "rununit.groovy", map[string]string{
		"rununit.groovy":   string(probe),
		"scenarios.json":   string(in),
		"Jenkinsfile":      readRepoFile(t, "Jenkinsfile"),
		"attempt-class.sh": readRepoFile(t, "ci", "attempt-class.sh"),
		"node-label.sh":    readRepoFile(t, "ci", "node-label.sh"),
	})
	runs := map[string]unitRun{}
	lines := bufio.NewScanner(strings.NewReader(out))
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		_, line, found := strings.Cut(lines.Text(), "RESULT ")
		if !found {
			continue
		}
		var r unitRun
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatalf("%v in %q", err, line)
		}
		runs[r.Name] = r
	}
	if len(runs) != len(scenarios) {
		t.Fatalf("%d results for %d scenarios:\n%s", len(runs), len(scenarios), out)
	}
	return runs
}

// An abort that lands in a try's cleanup stops the unit: no further node is
// asked for, however the try had ended, and a superseded build ends ABORTED.
// The forced termination Jenkins sends after an abort names no cause and is
// one too, as is any cause that is not a timeout or a lost agent; after a newer
// build's stop it never hides that the build is superseded. A
// cleanup step's own timeout, or a lost agent, costs only that step, and the
// retries go on away from the failed node.
func TestRunUnitAbortsFromATrysCleanup(t *testing.T) {
	t.Parallel()
	type kase struct {
		unitScenario
		// aborts: the abort leaves runUnit. retried: a second try runs on a
		// node other than the first. Neither: the first try decides.
		aborts, retried bool
		// ends is part of the error of a unit its first try decides red.
		ends string
		// nodes is how many nodes an aborted unit had asked for, 1 when unset.
		nodes int
	}
	var cases []kase
	add := func(name, body string, cleanup map[string]string, aborts, retried bool, ends string) {
		cases = append(cases, kase{unitScenario{Name: name, Body: body, Cleanup: cleanup}, aborts, retried, ends, 0})
	}
	// The container cleanup follows every try.
	for _, body := range []string{"pass", "fail", "lost", "bound", "stashFails"} {
		for _, stop := range []string{"user", "forced", "unlisted", "userOnTimeout", "supersede", "termination", "outer"} {
			add(body+" then "+stop+" in containers", body, map[string]string{"containers": stop}, true, false, "")
		}
	}
	// The partial results are kept of a try cut off before its stash.
	for _, step := range []string{"note", "stash", "archive"} {
		for _, body := range []string{"lost", "bound", "stashFails"} {
			for _, stop := range []string{"user", "forced", "unlisted", "userOnTimeout", "supersede", "termination"} {
				add(body+" then "+stop+" in "+step, body, map[string]string{step: stop}, true, false, "")
			}
		}
		add("outer limit in "+step, "lost", map[string]string{step: "outer"}, true, false, "")
	}
	add("abort then a cleanup timeout", "bound", map[string]string{"containers": "user", "archive": "timeout"}, true, false, "")
	add("abort then a failed wipe", "lost", map[string]string{"containers": "user", "wipe": "io"}, true, false, "")
	for _, stop := range []string{"user", "forced"} {
		add(stop+" abort in the wipe", "pass", map[string]string{"wipe": stop}, true, false, "")
		add("judge "+stop+" abort then a failed wipe", "bound", map[string]string{"judge": stop, "wipe": "io"}, true, false, "")
	}
	for _, stop := range []string{"user", "forced", "supersede", "termination"} {
		add(stop+" abort while another node judges", "lost", map[string]string{"judge": "io", "judge elsewhere": stop, "wipe elsewhere": "io"}, true, false, "")
		cases[len(cases)-1].nodes = 2
	}
	add("forced abort of the command", "forcedAbort", map[string]string{}, true, false, "")
	add("body abort then a failed wipe", "userAbort", map[string]string{"wipe": "io"}, true, false, "")
	add("forced body abort then a failed wipe", "forcedAbort", map[string]string{"wipe": "io"}, true, false, "")
	add("body abort then a forced termination", "userAbort", map[string]string{"containers": "forced"}, true, false, "")
	add("body abort then a cleanup timeout", "userAbort", map[string]string{"containers": "timeout"}, true, false, "")
	// A newer build's stop is known by its cause alone, and the termination that
	// follows it, which names none, lands in a later step of the same try: the
	// build is superseded whichever of the two leaves the try.
	later := []string{"containers", "note", "stash", "archive", "wipe"}
	for i, step := range later {
		for _, body := range []string{"lost", "bound", "stashFails"} {
			add(body+" then cancelled in "+step, body, map[string]string{step: "cancelled"}, true, false, "")
			for _, last := range later[i+1:] {
				// Of the three steps in one bounded block the first to throw is the last to run.
				if i > 0 && last != "wipe" {
					continue
				}
				add(body+" then cancelled in "+step+", terminated in "+last, body, map[string]string{step: "cancelled", last: "forced"}, true, false, "")
				add(body+" then terminated in "+step+", cancelled in "+last, body, map[string]string{step: "forced", last: "cancelled"}, true, false, "")
			}
		}
	}
	for _, body := range []string{"pass", "fail"} {
		add(body+" then cancelled in containers, terminated in wipe", body, map[string]string{"containers": "cancelled", "wipe": "forced"}, true, false, "")
	}
	for _, last := range later {
		add("cancelled command, terminated in "+last, "cancelledAbort", map[string]string{last: "forced"}, true, false, "")
	}
	for _, last := range []string{"containers", "wipe"} {
		add("cancelled judge, terminated in "+last, "fail", map[string]string{"judge": "cancelled", last: "forced"}, true, false, "")
	}
	add("cancelled judge, terminated in archive", "bound", map[string]string{"judge": "cancelled", "archive": "forced"}, true, false, "")
	add("cancelled in containers, then a cleanup timeout", "bound", map[string]string{"containers": "cancelled", "archive": "timeout"}, true, false, "")
	add("cancelled while another node judges, terminated in its wipe", "lost", map[string]string{"judge": "io", "judge elsewhere": "cancelled", "wipe elsewhere": "forced"}, true, false, "")
	cases[len(cases)-1].nodes = 2
	// A cleanup step's own failure changes nothing about the try.
	add("pass, wipe io", "pass", map[string]string{"wipe": "io"}, false, false, "")
	add("test failure, wipe io", "fail", map[string]string{"wipe": "io"}, false, false, "test failure")
	add("agent gone, wipe io", "gone", map[string]string{"wipe": "io"}, false, true, "")
	for _, own := range []string{"timeout", "offline", "gone", "io"} {
		add("pass, containers "+own, "pass", map[string]string{"containers": own}, false, false, "")
		add("test failure, containers "+own, "fail", map[string]string{"containers": own}, false, false, "test failure")
		for _, step := range []string{"containers", "note", "stash", "archive"} {
			for _, body := range []string{"lost", "gone", "bound", "stashFails"} {
				add(body+", "+step+" "+own, body, map[string]string{step: own}, false, true, "")
			}
		}
	}

	scenarios := make([]unitScenario, len(cases))
	for i, c := range cases {
		scenarios[i] = c.unitScenario
	}
	runs := runUnits(t, scenarios)

	for _, c := range cases {
		r := runs[c.Name]
		for step := range c.Cleanup {
			if !slices.Contains(r.Thrown, step) {
				t.Errorf("%s: the %s step never threw, so the case tests nothing: %+v", c.Name, step, r)
			}
		}
		switch {
		case c.aborts:
			// The build's outer limit leaves as an error: a catchError that meets
			// an interruption makes the build ABORTED, and this one is red.
			atLimit := slices.Contains(slices.Collect(maps.Values(c.Cleanup)), "outer")
			left := "interrupted "
			if atLimit {
				left = "stopped, the build's outer limit was reached"
			}
			if noted := strings.Count(r.Description, "outer limit of 180 minutes reached"); atLimit != (noted == 1) {
				t.Errorf("%s: the outer limit is named %d times: %+v", c.Name, noted, r)
			}
			if r.Error == nil || !strings.HasPrefix(*r.Error, left) {
				t.Errorf("%s: the interruption did not leave runUnit: %+v", c.Name, r)
			}
			if len(r.Labels) != max(c.nodes, 1) || !slices.Equal(r.Outcomes, []string{"aborted"}) {
				t.Errorf("%s: asked for %q with outcomes %q, want %d node(s) and an aborted try", c.Name, r.Labels, r.Outcomes, max(c.nodes, 1))
			}
			superseded := c.Body == "cancelledAbort"
			for _, kind := range c.Cleanup {
				superseded = superseded || kind == "supersede" || kind == "termination" || kind == "cancelled"
			}
			marked := r.Result != nil && *r.Result == "ABORTED" && strings.Contains(r.Description, "superseded")
			if superseded && (!marked || strings.Count(r.Description, "superseded") != 1) {
				t.Errorf("%s: a superseded build is not marked ABORTED: %+v", c.Name, r)
			}
			if !superseded && (r.Result != nil || strings.Contains(r.Description, "superseded")) {
				t.Errorf("%s: an abort marked as superseded: %+v", c.Name, r)
			}
			// The rest of the cleanup still runs.
			if _, atWipe := c.Cleanup["wipe"]; !atWipe && c.nodes == 0 && !slices.Equal(r.Wiped, []int{1}) {
				t.Errorf("%s: the workspace was wiped on tries %v, want the first", c.Name, r.Wiped)
			}
		case c.retried:
			if r.Error != nil || len(r.Labels) != 2 || r.Labels[1] != `(pool) && !"node-a"` {
				t.Errorf("%s: want a second try away from node-a that passes: %+v", c.Name, r)
			}
			// stashFails: the results are lost with the agent's channel.
			first := "infra:agent-lost"
			if c.Body == "bound" {
				first = "fail:timeout"
			}
			if !slices.Equal(r.Outcomes, []string{first, "pass"}) {
				t.Errorf("%s: outcomes %q, want %s and pass", c.Name, r.Outcomes, first)
			}
		case c.ends != "":
			if r.Error == nil || !strings.Contains(*r.Error, c.ends) || len(r.Labels) != 1 {
				t.Errorf("%s: want one try ending %q: %+v", c.Name, c.ends, r)
			}
		default:
			if r.Error != nil || len(r.Labels) != 1 || !slices.Equal(r.Outcomes, []string{"pass"}) {
				t.Errorf("%s: want one passing try: %+v", c.Name, r)
			}
		}
	}
}

// A newer build seen once stays seen, though its link is gone or unreadable
// afterwards: the unit asks for no further node, the build ends ABORTED and the
// report is skipped. Without a newer build an infrastructure failure is still
// retried away from the failed node.
func TestRunUnitRemembersANewerBuildWhoseLinkIsLost(t *testing.T) {
	t.Parallel()
	var lost, control []unitScenario
	nodes := map[string]int{}
	add := func(name, body string, cleanup map[string]string, asked int) {
		for _, link := range []string{"vanishes", "unreadable"} {
			sc := unitScenario{Name: name + ", link " + link, Body: body, Cleanup: cleanup, Link: link}
			lost = append(lost, sc)
			nodes[sc.Name] = asked
		}
	}
	for _, stop := range []string{"termination", "newerTimeout", "newerOffline", "newerGone"} {
		for _, body := range []string{"pass", "fail", "lost", "bound", "stashFails"} {
			add(body+" then "+stop+" in containers", body, map[string]string{"containers": stop}, 1)
			add(body+" then "+stop+" in the wipe", body, map[string]string{"wipe": stop}, 1)
		}
		for _, step := range []string{"note", "stash", "archive"} {
			for _, body := range []string{"lost", "bound", "stashFails"} {
				add(body+" then "+stop+" in "+step, body, map[string]string{step: stop}, 1)
			}
		}
	}
	// Seen before the cleanup, and then the cleanup's own failures.
	add("command stopped", "newerTimeoutAbort", map[string]string{}, 1)
	add("command stopped, then cleanup timeouts", "newerTimeoutAbort", map[string]string{"containers": "timeout", "wipe": "io"}, 1)
	add("judge stopped", "fail", map[string]string{"judge": "newerTimeout"}, 1)
	add("judge elsewhere stopped", "lost", map[string]string{"judge": "io", "judge elsewhere": "newerOffline"}, 2)

	for _, body := range []string{"lost", "bound", "gone", "stashFails"} {
		for _, step := range []string{"note", "stash", "archive"} {
			for _, own := range []string{"timeout", "offline", "io"} {
				control = append(control, unitScenario{
					Name: "no newer build: " + body + ", " + step + " " + own, Body: body,
					Cleanup: map[string]string{step: own}, Link: "broken",
				})
			}
		}
	}

	runs := runUnits(t, append(slices.Clone(lost), control...))

	for _, sc := range append(slices.Clone(lost), control...) {
		for step := range sc.Cleanup {
			if !slices.Contains(runs[sc.Name].Thrown, step) {
				t.Errorf("%s: the %s step never threw, so the case tests nothing: %+v", sc.Name, step, runs[sc.Name])
			}
		}
	}
	for _, sc := range lost {
		r := runs[sc.Name]
		if r.Error == nil || len(r.Labels) != nodes[sc.Name] || !slices.Equal(r.Outcomes, []string{"aborted"}) {
			t.Errorf("%s: want the unit aborted after %d node(s): %+v", sc.Name, nodes[sc.Name], r)
		}
		if r.Result == nil || *r.Result != "ABORTED" || strings.Count(r.Description, "superseded") != 1 || !r.Superseded {
			t.Errorf("%s: want the build ABORTED as superseded, its report skipped: %+v", sc.Name, r)
		}
	}
	for _, sc := range control {
		r := runs[sc.Name]
		if r.Error != nil || len(r.Labels) != 2 || r.Labels[1] != `(pool) && !"node-a"` {
			t.Errorf("%s: want a second try away from node-a that passes: %+v", sc.Name, r)
		}
		if r.Result != nil || strings.Contains(r.Description, "superseded") || r.Superseded {
			t.Errorf("%s: a build nothing superseded is marked so: %+v", sc.Name, r)
		}
	}
}

// The units of a build run side by side, so one may recognize the stop in its
// cleanup while another is anywhere in its own run. From then on no unit asks
// for a node, whatever its try had come to and whether or not the newer build
// can still be read; a node it was queued for runs nothing, and the build stays
// ABORTED with its report skipped. When the other unit's cleanup only fails, the
// first is retried away from its failed node.
func TestRunUnitAsksForNoNodeAfterAnotherUnitSawTheStop(t *testing.T) {
	t.Parallel()
	points := []struct {
		at, body string
		cleanup  map[string]string
		// asked is how many nodes the unit has asked for when the stop is seen;
		// ran whether its command ran.
		asked int
		ran   bool
	}{
		{"start", "lost", nil, 0, false},
		{"start", "pass", nil, 0, false},
		{"queue 1", "lost", nil, 1, false},
		{"queue 1", "pass", nil, 1, false},
		{"command", "lost", nil, 1, true},
		{"command", "bound", nil, 1, true},
		{"command", "fail", nil, 1, true},
		{"judge", "bound", nil, 1, true},
		{"nodes 1", "bound", nil, 1, true},
		{"containers", "lost", nil, 1, true},
		{"archive", "bound", nil, 1, true},
		{"wipe", "stashFails", nil, 1, true},
		// The try's own node cannot judge it: the next node judges it.
		{"nodes 1", "lost", map[string]string{"judge": "io"}, 1, true},
		{"nodes 1", "bound", map[string]string{"judge": "io"}, 1, true},
		{"queue 2", "lost", map[string]string{"judge": "io"}, 2, true},
		{"judge elsewhere", "lost", map[string]string{"judge": "io"}, 2, true},
		{"judge elsewhere", "bound", map[string]string{"judge": "io"}, 2, true},
		{"nodes 2", "lost", map[string]string{"judge": "io"}, 2, true},
		{"wipe elsewhere", "lost", map[string]string{"judge": "io"}, 2, true},
		// No node can: the unit reads the online nodes for its next try.
		{"judge elsewhere", "lost", map[string]string{"judge": "io", "judge elsewhere": "io"}, 2, true},
		{"nodes 2", "bound", map[string]string{"judge": "io", "judge elsewhere": "io"}, 2, true},
	}
	stops := []struct {
		stop, link string
		superseded bool
	}{
		{"termination", "vanishes", true},
		{"newerTimeout", "unreadable", true},
		{"cancelled", "broken", true},
		{"cancelled", "", true},
		{"timeout", "broken", false},
		{"io", "", false},
	}
	var scenarios []unitScenario
	name := func(p, s int) string {
		return points[p].body + " with " + strconv.Itoa(len(points[p].cleanup)) + " judges lost, " + stops[s].stop + " beside " + points[p].at + ", link " + stops[s].link
	}
	for p, point := range points {
		for s, stop := range stops {
			cleanup := point.cleanup
			if cleanup == nil {
				cleanup = map[string]string{}
			}
			scenarios = append(scenarios, unitScenario{
				Name: name(p, s), Body: point.body, Cleanup: cleanup, Link: stop.link,
				Other: &besideUnit{At: point.at, Stop: stop.stop},
			})
		}
	}
	// The unit's own reading of the online nodes is stopped.
	for _, stop := range []string{"cancelled", "termination"} {
		scenarios = append(scenarios, unitScenario{
			Name: stop + " before the next try", Body: "lost", Link: "vanishes",
			Cleanup: map[string]string{"judge": "io", "judge elsewhere": "io", "nodes 2": stop},
		})
	}
	runs := runUnits(t, scenarios)

	stopped := func(name string, r unitRun, asked int) {
		if r.Error == nil || len(r.Labels) != asked {
			t.Errorf("%s: want the unit stopped after asking for %d node(s): %+v", name, asked, r)
		}
		if len(r.Outcomes) != min(asked, 1) || (asked > 0 && r.Outcomes[0] != "aborted") {
			t.Errorf("%s: outcomes %q, want one aborted try, none of a unit that had not started", name, r.Outcomes)
		}
		if r.Result == nil || *r.Result != "ABORTED" || strings.Count(r.Description, "superseded") != 1 || !r.Superseded {
			t.Errorf("%s: want the build ABORTED as superseded, its report skipped: %+v", name, r)
		}
	}
	for p, point := range points {
		for s, stop := range stops {
			r := runs[name(p, s)]
			if !slices.Equal(r.OtherThrown, []string{"archive"}) {
				t.Errorf("%s: the other unit's cleanup never threw, so the case tests nothing: %+v", name(p, s), r)
			}
			for step := range point.cleanup {
				// The stop keeps the unit from a second judge.
				if !slices.Contains(r.Thrown, step) && (!stop.superseded || step == "judge") {
					t.Errorf("%s: the %s step never threw: %+v", name(p, s), step, r)
				}
			}
			if stop.superseded {
				stopped(name(p, s), r, point.asked)
				if (len(r.Ran) == 1) != point.ran || len(r.Ran) > 1 {
					t.Errorf("%s: the command ran on nodes %v", name(p, s), r.Ran)
				}
				if len(r.OtherLabels) != 1 || !slices.Equal(r.OtherOutcomes, []string{"aborted"}) {
					t.Errorf("%s: the unit that saw the stop went on: %+v", name(p, s), r)
				}
				continue
			}
			if r.Result != nil || strings.Contains(r.Description, "superseded") || r.Superseded {
				t.Errorf("%s: a build nothing superseded is marked so: %+v", name(p, s), r)
			}
			if !slices.Equal(r.OtherLabels, []string{"pool", `(pool) && !"node-a"`}) || !slices.Equal(r.OtherOutcomes, []string{"infra:agent-lost", "pass"}) {
				t.Errorf("%s: the other unit was not retried away from node-a: %+v", name(p, s), r)
			}
			switch point.body {
			case "pass", "fail":
				if len(r.Labels) != 1 || (r.Error == nil) != (point.body == "pass") {
					t.Errorf("%s: want one try that decides: %+v", name(p, s), r)
				}
			default:
				if r.Error != nil || len(r.Labels) < 2 || r.Labels[len(r.Labels)-1] != `(pool) && !"node-a"` || r.Outcomes[len(r.Outcomes)-1] != "pass" {
					t.Errorf("%s: want a second try away from node-a that passes: %+v", name(p, s), r)
				}
			}
		}
	}
	for _, sc := range scenarios[len(points)*len(stops):] {
		if !slices.Contains(runs[sc.Name].Thrown, "nodes 2") {
			t.Errorf("%s: the reading of the online nodes was not stopped: %+v", sc.Name, runs[sc.Name])
		}
		stopped(sc.Name, runs[sc.Name], 2)
	}
}
