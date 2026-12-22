package repocheck

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

// groovyImage runs the Jenkinsfile's functions under the controller's Groovy.
const groovyImage = "groovy:2.4-jdk8@sha256:5e954fda0be19633f72372b56da32b6b054402cd746bcfcb908f9414092eef98"

// unitScenario is one run of runUnit over one unit: how the first try's command
// ends, and what its cleanup steps throw (containers, note, stash, archive,
// wipe: an interruption's kind, or io). A later try passes.
type unitScenario struct {
	Name    string            `json:"name"`
	Body    string            `json:"body"`
	Cleanup map[string]string `json:"cleanup"`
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
}

// runUnits runs testdata/rununit.groovy in a throwaway Groovy container over the
// repository's Jenkinsfile and classifier scripts.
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
	var files []testcontainers.ContainerFile
	for name, content := range map[string]string{
		"rununit.groovy":   string(probe),
		"scenarios.json":   string(in),
		"Jenkinsfile":      readRepoFile(t, "Jenkinsfile"),
		"attempt-class.sh": readRepoFile(t, "ci", "attempt-class.sh"),
		"node-label.sh":    readRepoFile(t, "ci", "node-label.sh"),
	} {
		files = append(files, testcontainers.ContainerFile{
			Reader: strings.NewReader(content), ContainerFilePath: "/tmp/" + name, FileMode: 0o644,
		})
	}
	t.Setenv("TESTCONTAINERS_RYUK_DISABLED", "true")
	if host := strings.TrimSpace(os.Getenv("BOARD_CI_DOCKER_HOST")); host != "" {
		t.Setenv("TESTCONTAINERS_HOST_OVERRIDE", host)
	}
	labels := map[string]string{"ralphd.role": "sibling", "board.ci": "groovy"}
	if id := strings.TrimSpace(os.Getenv("BOARD_CI_RUN_ID")); id != "" {
		labels["ralphd.run"] = id
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	c, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{Started: true, ContainerRequest: testcontainers.ContainerRequest{
		Image:      groovyImage,
		Cmd:        []string{"groovy", "/tmp/rununit.groovy", "/tmp"},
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
	runs := map[string]unitRun{}
	lines := bufio.NewScanner(strings.NewReader(string(out)))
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
// asked for, however the try had ended, and a superseded build ends ABORTED. A
// cleanup step's own timeout, or a lost agent, costs only that step, and the
// retries go on away from the failed node.
func TestRunUnitAbortsFromATrysCleanup(t *testing.T) {
	type kase struct {
		unitScenario
		// aborts: the abort leaves runUnit. retried: a second try runs on a
		// node other than the first. Neither: the first try decides.
		aborts, retried bool
		// ends is part of the error of a unit its first try decides red.
		ends string
	}
	var cases []kase
	add := func(name, body string, cleanup map[string]string, aborts, retried bool, ends string) {
		cases = append(cases, kase{unitScenario{name, body, cleanup}, aborts, retried, ends})
	}
	// The container cleanup follows every try.
	for _, body := range []string{"pass", "fail", "lost", "bound", "stashFails"} {
		for _, stop := range []string{"user", "supersede", "termination", "outer"} {
			add(body+" then "+stop+" in containers", body, map[string]string{"containers": stop}, true, false, "")
		}
	}
	// The partial results are kept of a try cut off before its stash.
	for _, step := range []string{"note", "stash", "archive"} {
		for _, body := range []string{"lost", "bound", "stashFails"} {
			for _, stop := range []string{"user", "supersede"} {
				add(body+" then "+stop+" in "+step, body, map[string]string{step: stop}, true, false, "")
			}
		}
		add("termination in "+step, "bound", map[string]string{step: "termination"}, true, false, "")
		add("outer limit in "+step, "lost", map[string]string{step: "outer"}, true, false, "")
	}
	add("abort then a cleanup timeout", "bound", map[string]string{"containers": "user", "archive": "timeout"}, true, false, "")
	add("abort then a failed wipe", "lost", map[string]string{"containers": "user", "wipe": "io"}, true, false, "")
	add("abort in the wipe", "pass", map[string]string{"wipe": "user"}, true, false, "")
	add("body abort then a cleanup timeout", "userAbort", map[string]string{"containers": "timeout"}, true, false, "")
	// A cleanup step's own failure changes nothing about the try.
	for _, own := range []string{"timeout", "offline", "io"} {
		add("pass, containers "+own, "pass", map[string]string{"containers": own}, false, false, "")
		add("test failure, containers "+own, "fail", map[string]string{"containers": own}, false, false, "test failure")
		for _, step := range []string{"containers", "note", "stash", "archive"} {
			for _, body := range []string{"lost", "bound", "stashFails"} {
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
			if r.Error == nil || !strings.HasPrefix(*r.Error, "interrupted ") {
				t.Errorf("%s: the interruption did not leave runUnit: %+v", c.Name, r)
			}
			if len(r.Labels) != 1 || !slices.Equal(r.Outcomes, []string{"aborted"}) {
				t.Errorf("%s: asked for %q with outcomes %q, want one node and an aborted try", c.Name, r.Labels, r.Outcomes)
			}
			superseded := false
			for _, kind := range c.Cleanup {
				superseded = superseded || kind == "supersede" || kind == "termination"
			}
			marked := r.Result != nil && *r.Result == "ABORTED" && strings.Contains(r.Description, "superseded")
			if superseded && !marked {
				t.Errorf("%s: a superseded build is not marked ABORTED: %+v", c.Name, r)
			}
			if !superseded && (r.Result != nil || strings.Contains(r.Description, "superseded")) {
				t.Errorf("%s: an abort marked as superseded: %+v", c.Name, r)
			}
			// The rest of the cleanup still runs.
			if _, atWipe := c.Cleanup["wipe"]; !atWipe && !slices.Equal(r.Wiped, []int{1}) {
				t.Errorf("%s: the workspace was wiped on tries %v, want the first", c.Name, r.Wiped)
			}
		case c.retried:
			if r.Error != nil || len(r.Labels) != 2 || r.Labels[1] != `(pool) && !"node-a"` {
				t.Errorf("%s: want a second try away from node-a that passes: %+v", c.Name, r)
			}
			if len(r.Outcomes) != 2 || r.Outcomes[1] != "pass" || r.Outcomes[0] == "aborted" {
				t.Errorf("%s: outcomes %q", c.Name, r.Outcomes)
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
