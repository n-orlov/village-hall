package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// allureDir is the one Allure results directory ci/allure-report.sh reads.
const allureDir = "allure-results"

// mergeAllure copies the shards' Allure results into one directory. The
// Postgres shards' are left out, as ci/suite.sh writes none on that leg: a
// scenario of both legs has one historyId, and Allure would take the second
// result for a retry of the first.
func mergeAllure(dir string, shards []shard) error {
	out := filepath.Join(dir, allureDir)
	copied := 0
	for _, s := range shards {
		if s.Kind == kindPostgres {
			continue
		}
		// A second run's results are later: Allure shows them as retries of
		// the first run's.
		for _, from := range []string{dir, secondDir(dir, s.ID)} {
			n, err := copyFiles(resultsOf(from, s), out)
			if err != nil {
				return err
			}
			copied += n
		}
	}
	if copied == 0 {
		return nil
	}
	return describeRun(out)
}

// resultsOf is the directory of a shard's Allure results. ci/shard.sh moves a
// spec shard's out of Playwright's own directory when the run ends, so a run
// that was cut still has them there.
func resultsOf(dir string, s shard) string {
	moved := filepath.Join(dir, allureDir+"-"+s.ID)
	if _, err := os.Stat(moved); s.Kind == kindE2E && errors.Is(err, fs.ErrNotExist) {
		return filepath.Join(dir, "playwright-"+s.ID, allureDir)
	}
	return moved
}

// copyFiles copies the files of from into to and counts them. A shard with no
// results has no such directory.
func copyFiles(from, to string) (int, error) {
	entries, err := os.ReadDir(from)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if err := os.MkdirAll(to, 0o750); err != nil {
		return 0, err
	}
	n := 0
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		if err := copyFile(filepath.Join(from, e.Name()), filepath.Join(to, e.Name())); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

func copyFile(from, to string) error {
	data, err := os.ReadFile(from) //nolint:gosec // G304: a shard's result in the named directory
	if err != nil {
		return err
	}
	return os.WriteFile(to, data, 0o644) //nolint:gosec // G306: a report the build publishes
}

// describeRun writes the Environment and Executor widgets' files, as
// ci/suite.sh does, from the variables the pipeline sets for it.
func describeRun(out string) error {
	sha := os.Getenv("BOARD_CI_SHA")
	if sha == "" {
		sha = "unknown"
	}
	race := "no"
	if strings.Contains(os.Getenv("BOARD_CI_GO_EXTRA_FLAGS"), "-race") {
		race = "yes"
	}
	environment := fmt.Sprintf("git.sha=%s\nrace=%s\n", sha, race)
	executor := `{"name":"local run","type":"local","buildName":"local shard run","reportName":"board CI"}`
	if url := os.Getenv("BOARD_CI_RUN_URL"); url != "" {
		executor = fmt.Sprintf(`{"name":"Jenkins","type":"jenkins","buildName":%q,"buildUrl":%q,"reportName":"board CI"}`,
			os.Getenv("BOARD_CI_BUILD_NAME"), url)
	}
	if err := os.WriteFile(filepath.Join(out, "environment.properties"), []byte(environment), 0o644); err != nil { //nolint:gosec // G306: a report the build publishes
		return err
	}
	return os.WriteFile(filepath.Join(out, "executor.json"), []byte(executor+"\n"), 0o644) //nolint:gosec // G306: a report the build publishes
}
