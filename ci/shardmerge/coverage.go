package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// The coverage files, under the names ci/suite.sh gives them: ci/quality.sh
// reads the merged profile, ci/jenkins-report.sh the summary.
const (
	unitProfile     = "coverage-unit.out"
	featuresProfile = "coverage-features.out"
	mergedProfile   = "coverage-merged.out"
	coverageSummary = "coverage-summary.txt"
	// coverageLost names the go and features shards whose coverage is not all
	// in the profiles, one to a line: ci/quality.sh's gates over the profile
	// fail naming them (ci/qualitycheck profileGate).
	coverageLost = "coverage-missing.txt"
)

func hasCounters(dir, id string) bool {
	found, _ := filepath.Glob(filepath.Join(dir, "covdata-"+id, "covcounters.*"))
	return len(found) > 0
}

// covdataDirs are the covdata directories the go shards and the features shards
// left.
func covdataDirs(dir string, shards []shard) (unit, features []string) {
	for _, s := range shards {
		if s.Kind == kindE2E {
			continue
		}
		// A second run covered what it ran too.
		for _, from := range []string{dir, secondDir(dir, s.ID)} {
			if !hasCounters(from, s.ID) {
				continue
			}
			covdata := filepath.Join(from, "covdata-"+s.ID)
			if s.Kind == kindGo {
				unit = append(unit, covdata)
			} else {
				features = append(features, covdata)
			}
		}
	}
	return unit, features
}

// writeLostCoverage lists the go and features shards that left no coverage
// data, or never ended (cut off: what they left is a part of it). No file when
// none did.
func writeLostCoverage(dir string, shards []shard) error {
	var lost strings.Builder
	for _, s := range shards {
		counted := hasCounters(dir, s.ID) || hasCounters(secondDir(dir, s.ID), s.ID)
		if s.Kind != kindE2E && (!counted || status(dir, s.ID) == "") {
			lost.WriteString(s.ID + "\n")
		}
	}
	if lost.Len() == 0 {
		return nil
	}
	return os.WriteFile(filepath.Join(dir, coverageLost), []byte(lost.String()), 0o644) //nolint:gosec // G306: a report the build publishes
}

// mergeCoverage writes the unit, features and merged profiles from the covdata
// of the go and features shards, as ci/suite.sh does from its two passes. The
// e2e shards' data is left out: the gates' profile never held it, and adding it
// would loosen them. With no data at all no file is written.
func mergeCoverage(dir string, shards []shard) error {
	if err := writeLostCoverage(dir, shards); err != nil {
		return err
	}
	unit, features := covdataDirs(dir, shards)
	if len(unit)+len(features) == 0 {
		return nil
	}
	unitText, err := textfmt(filepath.Join(dir, unitProfile), unit)
	if err != nil {
		return err
	}
	featuresText, err := textfmt(filepath.Join(dir, featuresProfile), features)
	if err != nil {
		return err
	}
	if _, err := textfmt(filepath.Join(dir, mergedProfile), append(unit, features...)); err != nil {
		return err
	}
	table := coverageTable(unitText, featuresText)
	return os.WriteFile(filepath.Join(dir, coverageSummary), []byte(table), 0o644) //nolint:gosec // G306: a report the build publishes
}

// textfmt writes the covdata of the directories as one profile and returns it.
func textfmt(out string, dirs []string) (string, error) {
	if len(dirs) > 0 {
		cmd := exec.CommandContext(context.Background(), "go", "tool", "covdata", "textfmt", "-i="+strings.Join(dirs, ","), "-o="+out) //nolint:gosec // G204: the directories are the shards' own results
		if said, err := cmd.CombinedOutput(); err != nil {
			return "", fmt.Errorf("go tool covdata textfmt: %w: %s", err, bytes.TrimSpace(said))
		}
	}
	data, err := os.ReadFile(out) //nolint:gosec // G304: the profile this function writes
	if err != nil || len(data) == 0 {
		data = []byte("mode: set\n")
		if err := os.WriteFile(out, data, 0o644); err != nil { //nolint:gosec // G306: a profile the build publishes
			return "", err
		}
	}
	return string(data), nil
}

// statements are the covered and all statements of a package or of a profile.
type statements struct{ covered, total int }

func (s statements) add(n int, hit bool) statements {
	s.total += n
	if hit {
		s.covered += n
	}
	return s
}

func (s statements) percent() string {
	if s.total == 0 {
		return "0.0%"
	}
	return fmt.Sprintf("%.1f%%", float64(s.covered)*100/float64(s.total))
}

// byPackage reads a legacy coverage profile into the statements of each package
// and of all of them.
func byPackage(profile string) (map[string]statements, statements) {
	packages := map[string]statements{}
	var all statements
	for _, line := range strings.Split(profile, "\n") {
		fields := strings.Fields(line)
		if len(fields) != 3 || fields[0] == "mode:" {
			continue
		}
		file, _, _ := strings.Cut(fields[0], ":")
		n, errN := strconv.Atoi(fields[1])
		count, errCount := strconv.Atoi(fields[2])
		if errN != nil || errCount != nil {
			continue
		}
		pkg := path.Dir(file)
		packages[pkg] = packages[pkg].add(n, count > 0)
		all = all.add(n, count > 0)
	}
	return packages, all
}

// coverageTable is ci/suite.sh's coverage_table: a column for each pass, and a
// TOTAL row, whose unit column is the build page's coverage.
func coverageTable(unit, features string) string {
	u, allUnit := byPackage(unit)
	f, allFeatures := byPackage(features)
	var names []string
	for name := range u {
		names = append(names, name)
	}
	for name := range f {
		if _, ok := u[name]; !ok {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	cell := func(m map[string]statements, name string) string {
		s, ok := m[name]
		if !ok {
			return "-"
		}
		return s.percent()
	}
	var b strings.Builder
	row := func(name, unit, features string) {
		fmt.Fprintf(&b, "%-55s %10s %18s\n", name, unit, features)
	}
	row("package", "unit", "features/ (black-box)")
	for _, name := range names {
		row(name, cell(u, name), cell(f, name))
	}
	row("TOTAL", allUnit.percent(), allFeatures.percent())
	return b.String()
}
