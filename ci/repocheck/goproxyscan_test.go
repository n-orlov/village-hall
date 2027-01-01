// goproxyscan_test.go: ci/image-goproxy-check.sh runs the real ci/image-build.sh against a
// fake Go proxy and hands everything a build could have kept the proxy address in to
// ci/goproxy-leak-scan.sh. The probe needs the docker CLI, so it runs in the Image unit
// (ci/image-check.sh); these tests show here that the scanner fails on a part of the proxy
// setting in each of those places, in each form it can take, and that the probe is wired
// to look in every place for each way the cache can look to a build.
package repocheck

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const scanProxy = "http://tok3n@10.9.8.7:3128/go|https://upstream.invalid,direct"

// scan runs the scanner over files (label -> content) for GOPROXY=proxy and returns its
// exit status and what it printed.
func scan(t *testing.T, proxy string, files map[string]string, extra ...string) (int, string) {
	t.Helper()
	root, err := repositoryRoot()
	if err != nil {
		t.Fatalf("repositoryRoot: %v", err)
	}
	dir := t.TempDir()
	args := []string{filepath.Join(root, "ci", "goproxy-leak-scan.sh")}
	for label, content := range files {
		path := filepath.Join(dir, label)
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		args = append(args, label+"="+path)
	}
	args = append(args, extra...)
	cmd := exec.Command("sh", args...)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "GOPROXY=" + proxy}
	out, err := cmd.CombinedOutput()
	if err == nil {
		return 0, string(out)
	}
	var ee *exec.ExitError
	if !errors.As(err, &ee) {
		t.Fatalf("running the scanner: %v", err)
	}
	return ee.ExitCode(), string(out)
}

func TestGoproxyLeakScanFindsEachPartInEachPlace(t *testing.T) {
	places := []string{"build-output", "fail-record", "build-1-record", "image-1-history", "image-2-inspect"}
	parts := map[string]string{
		"the whole value":                   scanProxy,
		"the cache element":                 "http://tok3n@10.9.8.7:3128/go",
		"the upstream element":              "https://upstream.invalid",
		"the host with its port":            "10.9.8.7:3128",
		"the bare host":                     "10.9.8.7",
		"the userinfo":                      "tok3n",
		"a failing download's own message":  `go: example.test/m@v1.0.0: reading http://tok3n@10.9.8.7:3128/go/example.test/m/@v/v1.0.0.mod: 404 Not Found`,
		"a build arg's history entry":       `|1 GOPROXY=http://tok3n@10.9.8.7:3128/go|https://upstream.invalid,direct /bin/sh -c go mod download`,
		"a dial error naming only the host": `dial tcp 10.9.8.7:3128: connect: connection refused`,
	}
	clean := "go: downloading example.test/m v1.0.0\n|0 /bin/sh -c go build, direct and off are not addresses\n"
	for partName, part := range parts {
		for _, place := range places {
			files := map[string]string{}
			for _, p := range places {
				files[p] = clean
			}
			files[place] = clean + part + "\n"
			code, out := scan(t, scanProxy, files)
			if code != 1 {
				t.Errorf("%s in %s: exit %d, want 1\n%s", partName, place, code, out)
			}
			if !strings.Contains(out, place+": line 3") {
				t.Errorf("%s in %s: the report %q does not name the place and line", partName, place, out)
			}
			for _, secret := range []string{"10.9.8.7", "tok3n", "upstream.invalid"} {
				if strings.Contains(out, secret) {
					t.Errorf("%s in %s: the report repeats the address: %q", partName, place, out)
				}
			}
			for _, p := range places {
				if p != place && strings.Contains(out, p+":") {
					t.Errorf("%s in %s: the report blames %s: %q", partName, place, p, out)
				}
			}
		}
	}
}

func TestGoproxyLeakScanPassesCleanFilesAndRejectsBadUse(t *testing.T) {
	files := map[string]string{
		"build-output": "go: downloading example.test/m v1.0.0\ngo mod download: a line naming the module proxy is withheld\n",
		"empty":        "",
	}
	if code, out := scan(t, scanProxy, files); code != 0 || out != "" {
		t.Errorf("clean files: exit %d, printed %q, want 0 and nothing", code, out)
	}
	// "direct" and "off" are Go's own keywords, not addresses to look for.
	if code, out := scan(t, "http://10.9.8.7:3128|off", map[string]string{"x": "direct off\n"}); code != 0 {
		t.Errorf("keywords flagged: exit %d\n%s", code, out)
	}
	if code, _ := scan(t, scanProxy, map[string]string{}, "missing=/nonexistent/file"); code != 2 {
		t.Errorf("an unreadable file: exit %d, want 2", code)
	}
	if code, _ := scan(t, "", map[string]string{"x": "y\n"}); code != 2 {
		t.Errorf("no GOPROXY to look for: exit %d, want 2", code)
	}
}

// The probe covers the three ways the cache can look to a build, runs the failing and the
// succeeding builds of the real script (the final image and the Go stage), and gives the
// scanner each place the address could have been kept. Image-check runs it.
func TestImageGoproxyProbeIsWired(t *testing.T) {
	probe := readRepoFile(t, "ci", "image-goproxy-check.sh")
	for _, want := range []string{
		`run_case healthy healthy "$proxies" cache`,
		`run_case unhealthy unhealthy "$proxies" upstream`,
		`run_case unset "" "" none`,
		"sh ci/image-build.sh",
		"BOARD_IMAGE_TARGET=$target",
		`for target in "" build`,
		// Every build of each run is scanned: its refs are taken before it and each ref
		// it adds is inspected, two for a successful run (the OCI and the load build).
		`snapshot "$out/fail"`,
		`snapshot "$out/ok$n"`,
		`sh ci/buildx-records.sh refs "$builder" >"$1.before"`,
		`sh ci/buildx-records.sh since "$builder" "$1.before" "$2" "$1.record"`,
		`record "$out/fail" 1 ""`,
		`record "$out/ok$n" 2 "$tag"`,
		"docker history --no-trunc",
		"docker image inspect",
		`"build-output=$out/fail.out"`,
		`"fail-record=$out/fail.record"`,
		`"build-$n-output=$out/ok$n.out"`,
		`"build-$n-record=$out/ok$n.record"`,
		`"image-$n-history=$out/ok$n.history"`,
		`"image-$n-inspect=$out/ok$n.inspect"`,
		"sh ci/goproxy-leak-scan.sh",
	} {
		if !strings.Contains(probe, want) {
			t.Errorf("ci/image-goproxy-check.sh lacks %q", want)
		}
	}
	if strings.Contains(probe, "history ls") || strings.Contains(probe, "head -n 1") {
		t.Error("ci/image-goproxy-check.sh lists the build history itself instead of through ci/buildx-records.sh")
	}
	if !strings.Contains(readRepoFile(t, "ci", "buildx-records.sh"), "docker buildx history inspect \"$ref\" --builder \"$builder\" --format json") {
		t.Error("ci/buildx-records.sh does not inspect each new build record")
	}
	if !strings.Contains(readRepoFile(t, "ci", "image-check.sh"), "\nci/image-goproxy-check.sh\n") {
		t.Error("ci/image-check.sh does not run ci/image-goproxy-check.sh")
	}
}

// stubBuildxHistory is a docker that knows only `buildx history ls` and `buildx history
// inspect` of builder "probe-builder": ls prints $STUB/refs (newest first, as buildx does)
// and fails when $STUB/ls-fails exists; inspect prints $STUB/rec/<ref, '/' as '_'> and
// fails when there is no such file.
const stubBuildxHistory = `#!/bin/sh
[ "$1 $2" = "buildx history" ] || { echo "stub docker: unexpected $*" >&2; exit 99; }
case " $* " in *" --builder probe-builder "*) ;; *) echo "stub docker: no --builder probe-builder" >&2; exit 98 ;; esac
case $3 in
ls) [ ! -e "$STUB/ls-fails" ] || exit 1; cat "$STUB/refs" ;;
inspect) f="$STUB/rec/$(printf %s "$4" | tr / _)"; [ -f "$f" ] || { echo "no build record $4" >&2; exit 1; }; cat "$f" ;;
*) exit 99 ;;
esac
`

// buildxRecords runs ci/buildx-records.sh with the stub docker; records maps each ref of
// the history (refs, newest first) to its record.
func buildxRecords(t *testing.T, stub string, refs []string, records map[string]string, args ...string) (int, string) {
	t.Helper()
	root, err := repositoryRoot()
	if err != nil {
		t.Fatalf("repositoryRoot: %v", err)
	}
	bin := filepath.Join(stub, "bin")
	for _, d := range []string{bin, filepath.Join(stub, "rec")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(stubBuildxHistory), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stub, "refs"), []byte(strings.Join(refs, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for ref, record := range records {
		if err := os.WriteFile(filepath.Join(stub, "rec", strings.ReplaceAll(ref, "/", "_")), []byte(record), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("sh", append([]string{filepath.Join(root, "ci", "buildx-records.sh")}, args...)...)
	cmd.Env = []string{"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH"), "STUB=" + stub}
	out, err := cmd.CombinedOutput()
	if err == nil {
		return 0, string(out)
	}
	var ee *exec.ExitError
	if !errors.As(err, &ee) {
		t.Fatalf("running ci/buildx-records.sh: %v", err)
	}
	return ee.ExitCode(), string(out)
}

// A successful ci/image-build.sh run starts two builds, the multi-platform OCI build and
// then the amd64 load. A build arg given to the first is kept only in its record, which is
// not the newest one: the probe scans the record of every build the run added, so that leak
// fails it.
func TestBuildxRecordsCoverEveryBuildOfARun(t *testing.T) {
	const (
		old  = "probe-builder/probe-builder0/oldbuild"
		oci  = "probe-builder/probe-builder0/ocibuild"
		load = "probe-builder/probe-builder0/loadbuild"
	)
	leaky := `{"Ref":"ocibuild","BuildArgs":[{"Name":"GOPROXY","Value":"` + scanProxy + `"},{"Name":"VERSION","Value":"v1"}]}` + "\n"
	clean := `{"Ref":"loadbuild","BuildArgs":[{"Name":"VERSION","Value":"v1"}]}` + "\n"
	records := map[string]string{old: `{"Ref":"oldbuild","Note":"OLD-RUN"}` + "\n", oci: leaky, load: clean}

	stub := t.TempDir()
	code, before := buildxRecords(t, stub, []string{old}, records, "refs", "probe-builder")
	if code != 0 || before != old+"\n" {
		t.Fatalf("refs before the run: exit %d, printed %q", code, before)
	}
	beforeFile := filepath.Join(stub, "before")
	if err := os.WriteFile(beforeFile, []byte(before), 0o644); err != nil {
		t.Fatal(err)
	}
	outFile := filepath.Join(stub, "record")
	after := []string{load, oci, old}
	if code, out := buildxRecords(t, stub, after, records, "since", "probe-builder", beforeFile, "2", outFile); code != 0 {
		t.Fatalf("since, two new builds: exit %d\n%s", code, out)
	}
	got, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"## build record " + oci + "\n", "## build record " + load + "\n", leaky, clean} {
		if !strings.Contains(string(got), want) {
			t.Errorf("the records lack %q:\n%s", want, got)
		}
	}
	if strings.Contains(string(got), "OLD-RUN") {
		t.Errorf("the records hold a build from before the run:\n%s", got)
	}
	code, out := scan(t, scanProxy, map[string]string{"build-1-record": string(got)})
	if code != 1 || !strings.Contains(out, "build-1-record: line") {
		t.Errorf("a GOPROXY build arg on the OCI build only: the scan exits %d, want 1\n%s", code, out)
	}
	// The newest record alone, all a newest-only probe would read, is clean: the leak is
	// found only because the older build of the run is scanned too.
	if code, out := scan(t, scanProxy, map[string]string{"build-1-record": clean}); code != 0 {
		t.Errorf("the load build's record alone: exit %d, want 0\n%s", code, out)
	}
}

// A record that cannot be listed, inspected or found fails the collection, so a probe
// never passes on a record it did not read.
func TestBuildxRecordsFailWhenARecordIsMissing(t *testing.T) {
	const old, oci, load = "b/n/old", "b/n/oci", "b/n/load"
	records := map[string]string{old: "{}\n", oci: "{}\n", load: "{}\n"}
	for _, tc := range []struct {
		name   string
		refs   []string
		min    string
		lsFail bool
		want   int
	}{
		{"one new build where the run started two", []string{load, old}, "2", false, 1},
		{"no new build at all", []string{old}, "1", false, 1},
		{"a new ref with no record to inspect", []string{"b/n/gone", load, old}, "2", false, 1},
		{"the history cannot be listed", []string{load, oci, old}, "2", true, 1},
		{"a minimum that is not a count", []string{load, oci, old}, "two", false, 2},
	} {
		stub := t.TempDir()
		if tc.lsFail {
			if err := os.WriteFile(filepath.Join(stub, "ls-fails"), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		beforeFile := filepath.Join(stub, "before")
		if err := os.WriteFile(beforeFile, []byte(old+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		code, out := buildxRecords(t, stub, tc.refs, records, "since", "probe-builder", beforeFile, tc.min, filepath.Join(stub, "record"))
		if code != tc.want {
			t.Errorf("%s: exit %d, want %d\n%s", tc.name, code, tc.want, out)
		}
	}
	stub := t.TempDir()
	if err := os.WriteFile(filepath.Join(stub, "ls-fails"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if code, out := buildxRecords(t, stub, nil, records, "refs", "probe-builder"); code != 1 {
		t.Errorf("refs, the history cannot be listed: exit %d, want 1\n%s", code, out)
	}
	if code, _ := buildxRecords(t, t.TempDir(), nil, records, "since", "probe-builder"); code != 2 {
		t.Errorf("since with too few arguments: exit %d, want 2", code)
	}
}

// A phone's /tmp is memory (2.7 GB on a 6 GB node) and does not hold the image tars
// of every case, so the real check drops a case's tars once it has its records.
func TestGoproxyCheckDropsTheImageTarsOfEachCase(t *testing.T) {
	drops := func(script string) []string {
		recorded := strings.Index(script, "\t\trecord \"$out/ok$n\" 2 \"$tag\"\n")
		dropped := strings.Index(script, "\t\trm -rf \"$out/ok$n/out\"\n")
		next := strings.Index(script, "if [ \"$asked\" = none ]; then")
		if recorded < 0 || dropped < 0 || dropped > next {
			return []string{"the tars of a case stay until the check ends"}
		}
		return nil
	}
	script := readRepoFile(t, "ci", "image-goproxy-check.sh")
	expectProblems(t, script, drops, map[string]string{
		"tars that stay": replaceOnce(t, script, "\t\trm -rf \"$out/ok$n/out\"\n", ""),
	})
}
