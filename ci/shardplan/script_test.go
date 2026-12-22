package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// ci/shard-plan.sh takes the four JUnit files of the named build, gives curl
// the token on stdin only, and plans from what it downloaded.
func TestShardPlanScript(t *testing.T) {
	script, err := os.ReadFile("../shard-plan.sh")
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	writeFile(t, root, "ci/shard-plan.sh", string(script))
	writeFile(t, root, "ci/run.sh", "#!/bin/sh\necho \"run $*\" >> log\n")
	writeFile(t, root, "bin/curl", "#!/bin/sh\necho \"curl $*\" >> log\nsed 's/^/stdin /' >> log\n")
	for _, f := range []string{"ci/shard-plan.sh", "ci/run.sh", "bin/curl"} {
		if err := os.Chmod(filepath.Join(root, f), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	sh := func(env []string, args ...string) (string, error) {
		cmd := exec.Command(filepath.Join(root, "ci", "shard-plan.sh"), args...)
		cmd.Env = append([]string{"PATH=" + filepath.Join(root, "bin") + ":" + os.Getenv("PATH")}, env...)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	env := []string{"JENKINS_URL=http://jenkins.invalid/", "JENKINS_USER=u", "JENKINS_TOKEN=sekrit"}
	if out, err := sh(env, "12", "ci/x"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	data, err := os.ReadFile(filepath.Join(root, "log"))
	if err != nil {
		t.Fatal(err)
	}
	log := string(data)
	for _, file := range []string{goJUnit, sqliteJUnit, postgresJUnit, e2eJUnit} {
		want := "http://jenkins.invalid/job/village-hall/job/ci/job/ci%252Fx/12/artifact/ci-results/" + file + "\n"
		if !strings.Contains(log, want) {
			t.Errorf("no download of %s:\n%s", want, log)
		}
	}
	if !strings.Contains(log, `stdin user = "u:sekrit"`) || strings.Count(log, "sekrit") != 4 {
		t.Errorf("the token must reach curl on stdin only:\n%s", log)
	}
	if !strings.Contains(log, "run go run ./ci/shardplan -junit ci-results/shardplan/ci-x-12 -build ci/x #12\n") {
		t.Errorf("the planner was not run on the download:\n%s", log)
	}
	for name, c := range map[string]struct {
		env, args []string
	}{
		"no argument":  {env, nil},
		"not a number": {env, []string{"last"}},
		"no site":      {nil, []string{"12"}},
	} {
		if out, err := sh(c.env, c.args...); err == nil {
			t.Errorf("%s passed:\n%s", name, out)
		}
	}
}
