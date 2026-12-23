package cause

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The names ci/cause.sh gives a failed unit's tests are ci/unitrun.sh's
// summary's (unit-failure-<unit>.txt).

// runTool runs a command in dir and returns its exit status and stdout.
func runTool(t *testing.T, dir string, name string, args ...string) (int, string) {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	var out strings.Builder
	cmd.Stdout = &out
	err := cmd.Run()
	var ee *exec.ExitError
	switch {
	case err == nil:
		return 0, out.String()
	case errors.As(err, &ee):
		return ee.ExitCode(), out.String()
	}
	t.Fatalf("%s: %v", name, err)
	return 0, ""
}

// TestUnitRunDecodesXMLReferences: ci/unitrun.sh names a failing test as its
// writer named it, with every XML reference decoded once.
func TestUnitRunDecodesXMLReferences(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "junit-refs.xml", `<testsuites><testsuite name="s">`+
		`<testcase classname="p" name="actor&#39;s &#34;q&#34; &#x27;h&#X27; caf&#xE9; &#233; &#x1F600; &lt;n&gt; &quot;n&quot; &apos;n&apos;"><failure/></testcase>`+
		`<testcase classname="p" name="kept &amp;#39; &amp;amp; &#0; &#xD800; &#1114112; &bogus; a&b"><error/></testcase>`+
		`</testsuite></testsuites>`)
	abs, err := filepath.Abs("../unitrun.sh")
	if err != nil {
		t.Fatal(err)
	}
	if rc, _ := runTool(t, dir, "sh", abs, "Suite", "60", dir, "--", "sh", "-c", "exit 1"); rc != 1 {
		t.Fatalf("ci/unitrun.sh: exit %d, want 1", rc)
	}
	b, err := os.ReadFile(filepath.Join(dir, "unit-failure-suite.txt"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`  junit-refs.xml: p :: actor's "q" 'h' café é 😀 <n> "n" 'n'` + "\n",
		`  junit-refs.xml: p :: kept &#39; &amp; &#0; &#xD800; &#1114112; &bogus; a&b` + "\n",
	} {
		if !strings.Contains(string(b), want) {
			t.Errorf("summary lacks %q:\n%s", want, b)
		}
	}
}
