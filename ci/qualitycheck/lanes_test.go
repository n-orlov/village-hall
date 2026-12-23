package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// R4: with one lane's output missing, the gates that do not read it still
// report a verdict, the gate that does fails naming the lane, and Quality is
// not retried.

const lanesConfig = `{
	"coverage": {"enabled": true, "total_floor": 85, "package_floor": 80, "fixture_floor": 50},
	"crap": {"enabled": true, "ceiling": 1000000, "fixture_ceiling": 1000000},
	"frontend_coverage": {"enabled": true, "total_floor": 85, "file_floor": 80}
}`

// gateSection is the report's section of the named gate.
func gateSection(t *testing.T, report, name string) string {
	t.Helper()
	_, rest, found := strings.Cut(report, "=== "+name+" gate ===\n")
	if !found {
		t.Fatalf("no section for the %s gate:\n%s", name, report)
	}
	section, _, _ := strings.Cut(rest, "\n=== ")
	return section
}

// lanesOutdir holds what the Go shards and the Vitest lane leave, less what
// missing names.
func lanesOutdir(t *testing.T, missing string) string {
	t.Helper()
	outdir := t.TempDir()
	write := func(name, text string) {
		path := filepath.Join(outdir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	const metric = `{"statements":{"pct":100},"lines":{"pct":100}}`
	if missing != "Vitest" {
		write("web-coverage/coverage-summary.json", `{"total":`+metric+`,"web/src/a.ts":`+metric+`}`)
	}
	if missing != "every Go shard" {
		write("coverage-merged.out", "mode: set\ngithub.com/n-orlov/village-hall/ci/qualitycheck/main.go:1.1,1.1 1 1\n")
	}
	switch missing {
	case "go-02":
		write("coverage-missing.txt", "go-02\n")
	case "every Go shard":
		write("coverage-missing.txt", "go-01\ngo-02\n")
	}
	return outdir
}

func TestAGateNamesTheLaneThatLeftItsInputMissing(t *testing.T) {
	for _, tc := range []struct {
		missing string
		// failing are the gates that read the missing output, and names what
		// they say of it.
		failing []string
		names   string
	}{
		{"Vitest", []string{"frontend-coverage"}, "the Vitest lane"},
		{"go-02", []string{"crap", "coverage"}, "shard go-02"},
		{"every Go shard", []string{"crap", "coverage"}, "shard go-01, go-02"},
	} {
		t.Run(tc.missing, func(t *testing.T) {
			stdout, _, _, code := runQualitySh(t, lanesOutdir(t, tc.missing), lanesConfig)
			if code != 1 {
				t.Fatalf("ci/quality.sh exited %d, want 1 (a failed gate, no broken run):\n%s", code, stdout)
			}
			for _, gate := range []string{"crap", "coverage", "frontend-coverage"} {
				section := gateSection(t, stdout, gate)
				if !strings.Contains(section, "gate verdict: ") {
					t.Errorf("the %s gate reports no verdict:\n%s", gate, section)
				}
				reads := false
				for _, f := range tc.failing {
					reads = reads || f == gate
				}
				if named := strings.Contains(section, "input missing") && strings.Contains(section, tc.names); named != reads {
					t.Errorf("the %s gate names %s: %t, want %t:\n%s", gate, tc.names, named, reads, section)
				}
				if reads && !strings.Contains(section, "gate verdict: failed") {
					t.Errorf("the %s gate did not fail:\n%s", gate, section)
				}
			}
			// The gates that read what is there still pass on it: crap over
			// the profile, frontend coverage over Vitest's.
			passing := "crap"
			if tc.missing != "Vitest" {
				passing = "frontend-coverage"
			}
			if section := gateSection(t, stdout, passing); !strings.Contains(section, "gate verdict: passed") {
				t.Errorf("the %s gate did not pass on the input that is there:\n%s", passing, section)
			}

			// Quality's command failed: ci/attempt-class.sh ends the unit, no retry.
			log := filepath.Join(t.TempDir(), "gates.log")
			if err := os.WriteFile(log, []byte(stdout), 0o644); err != nil {
				t.Fatal(err)
			}
			verdict, err := exec.Command("sh", filepath.Join(repoRoot(t), "ci", "attempt-class.sh"), "1", "run", "1", log).CombinedOutput()
			if err != nil || strings.TrimSpace(string(verdict)) != "stop: test failure" {
				t.Errorf("the failed gate's verdict on the unit is %q (%v), want it not retried", verdict, err)
			}
		})
	}
}

func TestTheImageGatesNameTheImageBuildLane(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "board-image.tar")
	_, image, err := runTrivyImageGate(trivyOptions{Severity: "HIGH,CRITICAL", CacheDir: t.TempDir(), Image: missing})
	if err != nil || !strings.Contains(image, "input missing or empty: "+missing) || !strings.Contains(image, "Image build lane") {
		t.Errorf("trivy-image says %q (%v)", image, err)
	}
	ok, sbom, err := runSBOMGate(sbomOptions{Name: "sbom-image", Kind: "image", Input: missing, OutDir: t.TempDir(), OutFile: "s.json"})
	if err != nil || ok || !strings.Contains(sbom, "input missing: "+missing) || !strings.Contains(sbom, "Image build lane") {
		t.Errorf("sbom-image says %q (%v)", sbom, err)
	}
}
