package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// Every trivy call that can reach a database takes its flags from trivyDBArgs: the
// vulnerability gates, and the SBOM and license scans, which ask for the Java database
// whenever a Java archive is in what they scan (SPEC 15.3).

// TestSBOMArgsCarryTheDBFlags: the three SBOM gates put the function's flags on the
// command line (before the staged directory for fs), and none when it gave none.
func TestSBOMArgsCarryTheDBFlags(t *testing.T) {
	work := t.TempDir()
	t.Chdir(work)
	for _, f := range []string{"go.mod", "go.sum", "web/package.json", "web/package-lock.json", "tar"} {
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	with := trivyDBArgs(envOf(map[string]string{"DEPS_TRIVY_DB_REPOSITORY": testCacheDB, "DEPS_TRIVY_JAVA_DB_REPOSITORY": testCacheJava}))
	base := sbomOptions{CacheDir: "cache", OutDir: work}
	for name, o := range map[string]sbomOptions{"module": sbomModule(base), "frontend": sbomFrontend(base), "image": sbomImage(base)} {
		if o.Kind == "image" {
			o.Input = "tar"
		}
		o.DBArgs = with
		args, cleanup, problem, err := sbomArgs(o, "out.json")
		cleanup()
		got := strings.Join(args, " ")
		for _, want := range []string{"--db-repository " + testCacheDB + "," + defaultDBList, "--java-db-repository " + testCacheJava + "," + defaultJava} {
			if err != nil || problem != "" || !strings.Contains(got, want) {
				t.Errorf("%s: argv lacks %q (problem %q, err %v): %s", name, want, problem, err, got)
			}
		}
		o.DBArgs = nil
		args, cleanup, _, _ = sbomArgs(o, "out.json")
		cleanup()
		if got := strings.Join(args, " "); strings.Contains(got, "db-repository") {
			t.Errorf("%s: a database flag with none configured: %s", name, got)
		}
	}
}

// TestDBArgsLine: the line ci/release-build.sh splices into its trivy calls is the
// function's flags, space-separated; empty when nothing is configured.
func TestDBArgsLine(t *testing.T) {
	if got := dbArgsLine(envOf(nil)); got != "" {
		t.Errorf("dbArgsLine with nothing set = %q, want empty", got)
	}
	got := dbArgsLine(envOf(map[string]string{"DEPS_TRIVY_JAVA_DB_REPOSITORY": testCacheJava}))
	if want := "--java-db-repository " + testCacheJava + "," + defaultJava; got != want {
		t.Errorf("dbArgsLine = %q, want %q", got, want)
	}
}

// TestPrintDBArgsMode: -trivy-db-args prints the function's line and stops the run;
// without the flag nothing is printed and the run goes on.
func TestPrintDBArgsMode(t *testing.T) {
	cases := []struct {
		name      string
		requested bool
		env       map[string]string
		wantOut   string
		wantStop  bool
	}{
		{"requested, set", true, map[string]string{"DEPS_TRIVY_JAVA_DB_REPOSITORY": testCacheJava},
			"--java-db-repository " + testCacheJava + "," + defaultJava + "\n", true},
		{"requested, unset", true, nil, "\n", true},
		{"not requested, set", false, map[string]string{"DEPS_TRIVY_DB_REPOSITORY": testCacheDB}, "", false},
		{"not requested, unset", false, nil, "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var out strings.Builder
			stop := printDBArgsMode(c.requested, envOf(c.env), &out)
			if stop != c.wantStop || out.String() != c.wantOut {
				t.Errorf("printDBArgsMode = (stop %v, %q), want (%v, %q)", stop, out.String(), c.wantStop, c.wantOut)
			}
		})
	}
}

// TestFinishTo: a usage error goes to stderr with its exit code and prints no report;
// a finished run prints its report to stdout and returns its code.
func TestFinishTo(t *testing.T) {
	var out, errOut strings.Builder
	if got := finishTo(&out, &errOut, "ignored", 2, errors.New("boom")); got != 2 || out.String() != "" || errOut.String() != "qualitycheck: boom\n" {
		t.Errorf("error: code %d stdout %q stderr %q", got, out.String(), errOut.String())
	}
	out.Reset()
	errOut.Reset()
	if got := finishTo(&out, &errOut, "report\n", 1, nil); got != 1 || out.String() != "report\n" || errOut.String() != "" {
		t.Errorf("report: code %d stdout %q stderr %q", got, out.String(), errOut.String())
	}
}

// fixtureTar writes a tar holding files (name -> body) and returns its path.
func fixtureTar(t *testing.T, path string, files map[string][]byte) {
	t.Helper()
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	for name, body := range files {
		if err := w.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

// jarBytes is a minimal Maven-style JAR: what makes trivy's Java analyzer ask for the Java database.
func jarBytes(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	f, err := z.Create("META-INF/maven/test.review/example/pom.properties")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte("groupId=test.review\nartifactId=example\nversion=1.0\n")); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

var osFiles = map[string][]byte{
	"etc/os-release":      []byte("ID=debian\nVERSION_ID=12\n"),
	"var/lib/dpkg/status": []byte("Package: review-package\nStatus: install ok installed\nArchitecture: amd64\nVersion: 1.0-1\n\n"),
}

// imageFixture writes a docker-archive image tar (a Debian-like layer, plus a JAR when withJar).
func imageFixture(t *testing.T, path string, withJar bool) {
	t.Helper()
	files := map[string][]byte{}
	for k, v := range osFiles {
		files[k] = v
	}
	if withJar {
		files["opt/example.jar"] = jarBytes(t)
	}
	layer := filepath.Join(t.TempDir(), "layer.tar")
	fixtureTar(t, layer, files)
	layerBytes, err := os.ReadFile(layer)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(layerBytes)
	cfg, _ := json.Marshal(map[string]any{"os": "linux", "architecture": "amd64",
		"rootfs": map[string]any{"type": "layers", "diff_ids": []string{"sha256:" + hex.EncodeToString(sum[:])}}})
	manifest, _ := json.Marshal([]map[string]any{{"Config": "config.json", "RepoTags": []string{"review:latest"}, "Layers": []string{"layer.tar"}}})
	fixtureTar(t, path, map[string][]byte{"layer.tar": layerBytes, "config.json": cfg, "manifest.json": manifest})
}

// rootfsFixture writes a root filesystem directory (a Debian-like tree, plus a JAR when withJar).
func rootfsFixture(t *testing.T, withJar bool) string {
	t.Helper()
	root := t.TempDir()
	files := map[string][]byte{}
	for k, v := range osFiles {
		files[k] = v
	}
	if withJar {
		files["opt/example.jar"] = jarBytes(t)
	}
	for name, body := range files {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, body, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// loopbackRegistry answers every OCI request but /v2/ with 403 and logs the paths, so a
// trivy that asks for a database shows up as a request under the repository's name.
func loopbackRegistry(t *testing.T) (host string, requests func() []string) {
	t.Helper()
	var mu sync.Mutex
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.URL.Path)
		mu.Unlock()
		if r.URL.Path == "/v2/" {
			return
		}
		w.WriteHeader(http.StatusForbidden)
	}))
	t.Cleanup(srv.Close)
	return strings.TrimPrefix(srv.URL, "http://"), func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), seen...)
	}
}

// requestedUnder counts the logged requests whose path begins with /v2/<name>/.
func requestedUnder(paths []string, name string) int {
	n := 0
	for _, p := range paths {
		if strings.HasPrefix(p, "/v2/"+name+"/") {
			n++
		}
	}
	return n
}

// TestTrivyAsksForTheJavaDatabaseOnlyForJavaInputs runs the real trivy over the argv this
// package builds (and the ones ci/release-build.sh builds, which differ only in the
// subcommand) against a loopback registry that holds the cache repositories. The Java
// database is requested, from the cache repository first, exactly when the scanned image or
// root filesystem holds a JAR; a Java-free input requests nothing, and a license-only scan
// never requests the vulnerability database.
func TestTrivyAsksForTheJavaDatabaseOnlyForJavaInputs(t *testing.T) {
	trivy, err := exec.LookPath("trivy")
	if err != nil {
		t.Fatalf("trivy is part of the CI image and this probe needs it: %v", err)
	}
	host, requests := loopbackRegistry(t)
	env := map[string]string{
		"DEPS_TRIVY_DB_REPOSITORY":      host + "/vuln-db:2",
		"DEPS_TRIVY_JAVA_DB_REPOSITORY": host + "/java-db:1",
	}
	dbArgs := trivyDBArgs(envOf(env))
	dir := t.TempDir()
	imageFree, imageJar := filepath.Join(dir, "free.tar"), filepath.Join(dir, "jar.tar")
	imageFixture(t, imageFree, false)
	imageFixture(t, imageJar, true)
	out := filepath.Join(dir, "bom.json")
	common := func(extra ...string) []string {
		return append(append([]string{"--format", "cyclonedx", "--output", out, "--skip-version-check", "--quiet"}, extra...), dbArgs...)
	}
	cases := []struct {
		name       string
		argv       func(cache string) []string
		wantJava   bool
		wantVulnDB bool
	}{
		{"quality image SBOM, Java-free", func(c string) []string {
			return append([]string{"image", "--input", imageFree, "--cache-dir", c}, common()...)
		}, false, false},
		{"quality image SBOM, with a JAR", func(c string) []string {
			return append([]string{"image", "--input", imageJar, "--cache-dir", c}, common()...)
		}, true, false},
		{"release image license scan, Java-free", func(c string) []string {
			return append([]string{"image", "--input", imageFree, "--scanners", "license", "--cache-dir", c}, common()...)
		}, false, false},
		{"release image license scan, with a JAR", func(c string) []string {
			return append([]string{"image", "--input", imageJar, "--scanners", "license", "--cache-dir", c}, common()...)
		}, true, false},
		{"release rootfs license scan, Java-free", func(c string) []string {
			return append([]string{"rootfs", "--scanners", "license", "--cache-dir", c}, append(common(), rootfsFixture(t, false))...)
		}, false, false},
		{"release rootfs license scan, with a JAR", func(c string) []string {
			return append([]string{"rootfs", "--scanners", "license", "--cache-dir", c}, append(common(), rootfsFixture(t, true))...)
		}, true, false},
		{"image vulnerability gate, Java-free", func(c string) []string {
			o := trivyOptions{Image: imageFree, Severity: "HIGH,CRITICAL", CacheDir: c, DBArgs: dbArgs, IgnoreFile: filepath.Join(dir, "none")}
			return trivyArgs(o)
		}, false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			before := len(requests())
			ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, trivy, c.argv(t.TempDir())...)
			cmd.Env = append(os.Environ(), "HOME="+t.TempDir())
			_ = cmd.Run() // the registry refuses every database, so a scan that asks for one exits non-zero
			got := requests()[before:]
			if java := requestedUnder(got, "java-db") > 0; java != c.wantJava {
				t.Errorf("Java database requested = %v, want %v (requests %q)", java, c.wantJava, got)
			}
			if vuln := requestedUnder(got, "vuln-db") > 0; vuln != c.wantVulnDB {
				t.Errorf("vulnerability database requested = %v, want %v (requests %q)", vuln, c.wantVulnDB, got)
			}
		})
	}
}
