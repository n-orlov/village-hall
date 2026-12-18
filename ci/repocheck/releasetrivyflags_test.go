package repocheck

// releasetrivyflags_test.go: every trivy call of ci/release-build.sh runs in a sibling
// (ci/run.sh sh -c "...") that asks `ci/qualitycheck -trivy-db-args` for its database
// flags first. The sibling must check the helper's exit status before it runs trivy: a
// helper that fails, however it fails, stops the scan with a non-zero exit, so no
// release scan reaches trivy's native defaults while a cache is configured (SPEC 15.3).
// Each case replays the script's own two sibling commands, expanded the way the
// script's shell expands them, against a stub trivy that logs its arguments.

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const (
	releaseCacheDB   = "cache.invalid:5000/aquasec/trivy-db:2"
	releaseCacheJava = "cache.invalid:5000/aquasec/trivy-java-db:1"
)

// releaseTrivySiblings returns the script's db_args_set definition line and the body
// of each ci/run.sh sibling that runs trivy, as written in ci/release-build.sh.
func releaseTrivySiblings(t *testing.T) (def string, bodies []string) {
	t.Helper()
	script := readRepoFile(t, "ci", "release-build.sh")
	sibling := regexp.MustCompile(`^\s*ci/run\.sh sh -c "(.*)"$`)
	for _, line := range strings.Split(script, "\n") {
		if strings.HasPrefix(line, "db_args_set='") {
			def = line
		}
		if m := sibling.FindStringSubmatch(line); m != nil && strings.Contains(m[1], "trivy ") {
			bodies = append(bodies, m[1])
		}
	}
	if def == "" {
		t.Fatal("ci/release-build.sh defines no db_args_set")
	}
	if len(bodies) != 2 {
		t.Fatalf("ci/release-build.sh has %d trivy siblings, want 2 (rootfs per binary, image)", len(bodies))
	}
	for _, b := range bodies {
		if !strings.HasPrefix(b, "$db_args_set && ") {
			t.Errorf("trivy sibling does not start by checking the flag helper: %s", b)
		}
	}
	return def, bodies
}

// expandSibling expands body the way ci/release-build.sh's shell does, with the
// script's variables pointed into dir, and moves the sibling's /tmp paths into dir.
func expandSibling(t *testing.T, def, body, dir string) string {
	t.Helper()
	vars := "target=linux_amd64 work='" + dir + "/work' rel='" + dir + "/rel' image_tar='" + dir + "/board-image.tar'\n"
	out, err := exec.Command("sh", "-c", def+"\n"+vars+`printf '%s' "`+body+`"`).CombinedOutput()
	if err != nil {
		t.Fatalf("expanding the sibling: %v\n%s", err, out)
	}
	cmd := strings.ReplaceAll(string(out), "/tmp/sbom", dir+"/sbom")
	return strings.ReplaceAll(cmd, "/tmp/trivy-cache", dir+"/trivy-cache")
}

// pathWithoutGo is PATH minus the directory go is found in.
func pathWithoutGo(t *testing.T) []string {
	t.Helper()
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Fatalf("no go on PATH: %v", err)
	}
	var keep []string
	for _, d := range filepath.SplitList(os.Getenv("PATH")) {
		if d != filepath.Dir(goBin) {
			keep = append(keep, d)
		}
	}
	return keep
}

type releaseSiblingRun struct {
	err   error
	out   string
	trivy []string // one line per trivy call: its arguments
}

// runReleaseSibling runs one expanded sibling with stub trivy first on PATH; goStub,
// when non-empty, replaces go with that script; noGo drops go from PATH entirely.
func runReleaseSibling(t *testing.T, def, body string, env []string, goStub string, noGo bool) releaseSiblingRun {
	t.Helper()
	root, err := repositoryRoot()
	if err != nil {
		t.Fatalf("repositoryRoot: %v", err)
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "work", "linux_amd64"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "work", "linux_amd64", "vh"), []byte("vh"), 0o755); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(dir, "trivy.log")
	if err := os.WriteFile(filepath.Join(bin, "trivy"), []byte("#!/bin/sh\necho \"$*\" >> \""+log+"\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.SplitList(os.Getenv("PATH"))
	if noGo {
		path = pathWithoutGo(t)
	}
	if goStub != "" {
		if err := os.WriteFile(filepath.Join(bin, "go"), []byte("#!/bin/sh\n"+goStub+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("sh", "-c", expandSibling(t, def, body, dir))
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "PATH="+strings.Join(append([]string{bin}, path...), string(os.PathListSeparator)))
	cmd.Env = append(cmd.Env, env...)
	out, err := cmd.CombinedOutput()
	run := releaseSiblingRun{err: err, out: string(out)}
	if raw, rerr := os.ReadFile(log); rerr == nil {
		run.trivy = strings.Split(strings.TrimSpace(string(raw)), "\n")
	}
	return run
}

func releaseCacheEnv() []string {
	return []string{"DEPS_TRIVY_DB_REPOSITORY=" + releaseCacheDB, "DEPS_TRIVY_JAVA_DB_REPOSITORY=" + releaseCacheJava}
}

// releaseNoCacheEnv clears the two variables for the case where the site sets none
// (or ci/deps-env.sh dropped them for an unhealthy cache).
func releaseNoCacheEnv() []string {
	return []string{"DEPS_TRIVY_DB_REPOSITORY=", "DEPS_TRIVY_JAVA_DB_REPOSITORY="}
}

// flagValue is the word after flag in args, "" when flag is absent.
func flagValue(args []string, flag string) string {
	for i, a := range args {
		if a == flag && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

// TestReleaseTrivySiblingsStopWhenTheFlagHelperFails: with both cache variables set, a
// flag helper that exits non-zero (47, the reviewer's case), prints cache-first flags and
// then fails, is not on PATH, or is killed by a signal, leaves trivy unrun and the sibling
// non-zero, saying why. No failure path reaches trivy with no database flags.
func TestReleaseTrivySiblingsStopWhenTheFlagHelperFails(t *testing.T) {
	def, bodies := releaseTrivySiblings(t)
	cases := []struct {
		name   string
		goStub string
		noGo   bool
	}{
		{"helper exits 47", "exit 47", false},
		{"helper prints cache-first flags, then fails", "echo '--db-repository " + releaseCacheDB + ",x --java-db-repository " + releaseCacheJava + ",y'; exit 3", false},
		{"no go on PATH", "", true},
		{"helper killed by a signal", "kill -9 $$", false},
	}
	for _, body := range bodies {
		kind := "rootfs"
		if strings.Contains(body, "trivy image") {
			kind = "image"
		}
		for _, c := range cases {
			t.Run(kind+"/"+c.name, func(t *testing.T) {
				run := runReleaseSibling(t, def, body, releaseCacheEnv(), c.goStub, c.noGo)
				if run.err == nil {
					t.Errorf("the sibling exited 0 although the flag helper failed\n%s", run.out)
				}
				if len(run.trivy) != 0 {
					t.Errorf("trivy ran although the flag helper failed: %q", run.trivy)
				}
				if !strings.Contains(run.out, "ci/qualitycheck -trivy-db-args failed") {
					t.Errorf("the sibling does not say the flag helper failed:\n%s", run.out)
				}
			})
		}
	}
}

// TestReleaseTrivySiblingsTakeTheHelpersFlags: with the real helper, both siblings run
// trivy once, with each cache repository first and trivy's defaults behind it when the
// variables are set, and with neither database flag when they are empty.
func TestReleaseTrivySiblingsTakeTheHelpersFlags(t *testing.T) {
	def, bodies := releaseTrivySiblings(t)
	for _, body := range bodies {
		kind := "rootfs"
		if strings.Contains(body, "trivy image") {
			kind = "image"
		}
		t.Run(kind+"/cache configured", func(t *testing.T) {
			run := runReleaseSibling(t, def, body, releaseCacheEnv(), "", false)
			if run.err != nil || len(run.trivy) != 1 {
				t.Fatalf("sibling: err %v, trivy calls %q\n%s", run.err, run.trivy, run.out)
			}
			args := strings.Fields(run.trivy[0])
			for flag, cache := range map[string]string{"--db-repository": releaseCacheDB, "--java-db-repository": releaseCacheJava} {
				list := strings.Split(flagValue(args, flag), ",")
				if list[0] != cache || len(list) < 2 {
					t.Errorf("trivy %s = %q, want %s first and trivy's defaults behind it", flag, list, cache)
				}
			}
		})
		t.Run(kind+"/no cache", func(t *testing.T) {
			run := runReleaseSibling(t, def, body, releaseNoCacheEnv(), "", false)
			if run.err != nil || len(run.trivy) != 1 {
				t.Fatalf("sibling: err %v, trivy calls %q\n%s", run.err, run.trivy, run.out)
			}
			if strings.Contains(run.trivy[0], "db-repository") {
				t.Errorf("trivy got a database flag with no cache configured: %s", run.trivy[0])
			}
		})
	}
}
