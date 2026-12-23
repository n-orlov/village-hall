// gocachefallback_test.go runs ci/shard.sh's container half with the real go
// command and a shared Go cache it cannot use: a shard goes on without it (R9).
package repocheck

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

// cacheGo stands in front of the real go: it notes the cache each command was
// given, runs gotestsum as the image has it (no download) and has no Allure
// writer to run. STUB_GO is the real go.
const cacheGo = `#!/bin/sh
echo "${GOCACHE:-unset} $*" >> "$STUB_LOG"
if [ "$1" = run ]; then
    case $2 in
        gotest.tools/gotestsum@*) shift 2; exec gotestsum "$@" ;;
        ./ci/junit2allure) exit 0 ;;
    esac
fi
exec "$STUB_GO" "$@"
`

// cacheRun is one run of shard go-01 of a small module against a shared cache.
type cacheRun struct {
	console string
	status  int
	private string   // the directory a cache of the shard's own is made in
	calls   []string // "<GOCACHE> <arguments>" of each go command
}

// shardWithCache runs ci/shard.sh --inside go-01 with cache as the shared Go
// cache, limit as the try's limit in seconds and the bodies of further stubs by
// their name.
func shardWithCache(t *testing.T, cache, limit string, further map[string]string) cacheRun {
	t.Helper()
	goBinary, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	dir := shardFixture(t)
	writeShardFile(t, filepath.Join(dir, "ci", "gocache-check.sh"), readRepoFile(t, "ci", "gocache-check.sh"), 0o755)
	writeShardFile(t, filepath.Join(dir, "go.mod"), "module fixture\n\ngo 1.24\n", 0o644)
	for _, pkg := range []string{"ci/a", "internal/b"} {
		name := filepath.Base(pkg)
		writeShardFile(t, filepath.Join(dir, pkg, name+".go"),
			"package "+name+"\n\n// One is one.\nfunc One() int { return 1 }\n", 0o644)
		writeShardFile(t, filepath.Join(dir, pkg, name+"_test.go"),
			"package "+name+"\n\nimport \"testing\"\n\nfunc TestOne(t *testing.T) {\n\tif One() != 1 {\n\t\tt.Fatal(One())\n\t}\n}\n", 0o644)
	}
	stubs := cpuStubs(t, 8)
	writeShardFile(t, filepath.Join(stubs, "go"), cacheGo, 0o755)
	for name, body := range further {
		writeShardFile(t, filepath.Join(stubs, name), body, 0o755)
	}
	run := cacheRun{private: t.TempDir()}
	// -trimpath: each run's checkout is another directory, and without it no run
	// would find an earlier one's outputs of the module's packages. In a sibling
	// the checkout is always /w.
	log := filepath.Join(t.TempDir(), "go.log")
	run.console, run.status = runShard(t, dir, stubs, []string{
		"GOCACHE=" + cache, "BOARD_CI_GOCACHE_TRY_LIMIT=" + limit, "TMPDIR=" + run.private,
		"STUB_GO=" + goBinary, "STUB_LOG=" + log, "GOTOOLCHAIN=local", "GOFLAGS=-trimpath",
	}, "--inside", "go-01")
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatalf("no go command ran: %v\n%s", err, run.console)
	}
	run.calls = strings.Split(strings.TrimSpace(string(data)), "\n")
	return run
}

// testsCache is the cache the shard's own test command was given.
func (r cacheRun) testsCache(t *testing.T) string {
	t.Helper()
	for _, call := range r.calls {
		if cache, args, _ := strings.Cut(call, " "); strings.HasPrefix(args, "run gotest.tools/gotestsum@") {
			return cache
		}
	}
	t.Fatalf("the shard ran no test command: %q\n%s", r.calls, r.console)
	return ""
}

// cacheLines are the console's lines about the shared cache.
func (r cacheRun) cacheLines() []string {
	var lines []string
	for _, line := range strings.Split(r.console, "\n") {
		if strings.Contains(line, "shared Go cache") {
			lines = append(lines, line)
		}
	}
	return lines
}

// cacheFiles lists the files under a cache.
func cacheFiles(t *testing.T, cache string) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(cache, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			files = append(files, path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// copyCache is a copy of the sound cache that a case may spoil.
func copyCache(t *testing.T, sound string) string {
	t.Helper()
	cache := filepath.Join(t.TempDir(), "shared")
	if out, err := exec.Command("cp", "-a", sound, cache).CombinedOutput(); err != nil {
		t.Fatalf("cp -a %s: %v\n%s", sound, err, out)
	}
	return cache
}

// damageCache overwrites each output of the cache that holds the text with
// other bytes of the same length, which the go command reads and does not check.
func damageCache(t *testing.T, cache, text string) {
	t.Helper()
	damaged := 0
	for _, path := range cacheFiles(t, cache) {
		if !strings.HasSuffix(path, "-d") {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), text) {
			continue
		}
		writeShardFile(t, path, strings.Repeat("x", len(data)), 0o644)
		damaged++
	}
	if damaged == 0 {
		t.Fatalf("%s holds no output to damage", cache)
	}
}

// setCacheModes gives every directory of the cache the mode.
func setCacheModes(t *testing.T, cache string, mode os.FileMode) {
	t.Helper()
	root, err := os.OpenRoot(cache)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	err = fs.WalkDir(root.FS(), ".", func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			return root.Chmod(path, mode)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

// lockCache holds the lock the go command takes on the cache's trim record, as
// a process that hangs while it writes it does.
func lockCache(t *testing.T, cache string) {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(cache, "trim.txt"), os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
}

func TestShardGoCacheTry(t *testing.T) {
	t.Parallel()
	// The control: a sound cache, cold at first, is what the tests use.
	sound := filepath.Join(t.TempDir(), "shared")
	control := shardWithCache(t, sound, "600", nil)
	if control.status != 0 || control.testsCache(t) != sound || len(control.cacheLines()) != 0 {
		t.Fatalf("a sound cache: exit %d, the tests' cache %s, want %s and no line about it\n%s",
			control.status, control.testsCache(t), sound, control.console)
	}
	if len(cacheFiles(t, sound)) == 0 {
		t.Fatalf("a sound cache: nothing was written to %s", sound)
	}

	const limit = "30"
	// The lock case's limit is one a sound cache that is filled meets.
	t.Run("sound and filled", func(t *testing.T) {
		t.Parallel()
		cache := copyCache(t, sound)
		if run := shardWithCache(t, cache, limit, nil); run.status != 0 || run.testsCache(t) != cache || len(run.cacheLines()) != 0 {
			t.Errorf("exit %d, the tests' cache %s, want %s\n%s", run.status, run.testsCache(t), cache, run.console)
		}
	})
	for _, tc := range []struct {
		name, why string
		spoil     func(t *testing.T, cache string)
		further   map[string]string
	}{
		{"cannot be written to", "(it cannot be written to)", func(t *testing.T, cache string) {
			if os.Geteuid() == 0 {
				t.Skip("root writes past file modes")
			}
			setCacheModes(t, cache, 0o555)
			t.Cleanup(func() { setCacheModes(t, cache, 0o755) })
		}, nil},
		{"its lock is held", "(the try did not end within " + limit + " s)", lockCache, nil},
		{"damaged entries", "(the try failed: ", func(t *testing.T, cache string) { damageCache(t, cache, "") }, nil},
		// The small program needs none of these.
		{"damaged entries of the shard's own packages", "(it is damaged: ", func(t *testing.T, cache string) {
			damageCache(t, cache, "fixture/internal/b")
		}, nil},
		{"too large to read in time", "(reading it did not end within " + limit + " s)", func(*testing.T, string) {},
			map[string]string{"sha256sum": "#!/bin/sh\nexec sleep 600\n"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cache := copyCache(t, sound)
			tc.spoil(t, cache)
			before := cacheFiles(t, cache)
			run := shardWithCache(t, cache, limit, tc.further)
			other := run.testsCache(t)
			if run.status != 0 || !strings.Contains(run.console, "shard go-01 is green") {
				t.Fatalf("exit %d, want a green shard\n%s", run.status, run.console)
			}
			if !strings.HasPrefix(other, run.private+string(os.PathSeparator)) {
				t.Errorf("the tests' cache is %s, want one of the shard's own under %s", other, run.private)
			}
			if lines := run.cacheLines(); len(lines) != 1 || !strings.Contains(lines[0], cache+" "+tc.why) {
				t.Errorf("want one line that says %q of %s, got %q", tc.why, cache, lines)
			}
			// The shared cache is neither emptied nor removed.
			for _, path := range before {
				if _, err := os.Stat(path); err != nil {
					t.Errorf("the fallback removed %s of the shared cache: %v", path, err)
					break
				}
			}
			for _, call := range run.calls {
				if strings.Contains(call, " clean") {
					t.Errorf("the fallback ran go %s", call)
				}
			}
		})
	}
}

// cacheEntry writes an output of the cache as the go command does, under the
// hash of sound with content in it, and the entry that records its size (none
// when size is negative). It returns the output's path.
func cacheEntry(t *testing.T, cache, sound, content, program string, size int) string {
	t.Helper()
	output := fmt.Sprintf("%x", sha256.Sum256([]byte(sound)))
	action := fmt.Sprintf("%x", sha256.Sum256([]byte("action of "+sound)))
	path := filepath.Join(cache, output[:2], output+"-d", program)
	writeShardFile(t, path, content, 0o644)
	if size >= 0 {
		writeShardFile(t, filepath.Join(cache, action[:2], action+"-a"),
			fmt.Sprintf("v1 %s %s %20d %20d\n", action, output, size, 1), 0o644)
	}
	return path
}

// What ci/gocache-check.sh calls damage: an output the go command would use,
// with other bytes than its name says.
func TestGoCacheCheck(t *testing.T) {
	t.Parallel()
	root, err := repositoryRoot()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, content, program string
		size                   int
		mode                   os.FileMode
		want                   string
	}{
		{"sound", "output", "", 6, 0o644, ""},
		{"a sound program", "output", "board", 6, 0o755, ""},
		{"other bytes", "0utput", "", 6, 0o644, "1 damaged outputs, the first "},
		{"other bytes in a program", "0utput", "board", 6, 0o755, "1 damaged outputs, the first "},
		{"unreadable", "output", "", 6, 0o000, "an output cannot be read: "},
		// The go command builds these again.
		{"cut short", "outp", "", 6, 0o644, ""},
		{"still being written", "outp", "", -1, 0o644, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if tc.mode == 0 && os.Geteuid() == 0 {
				t.Skip("root reads past file modes")
			}
			cache := t.TempDir()
			cacheEntry(t, cache, "another", "another", "", len("another"))
			path := cacheEntry(t, cache, "output", tc.content, tc.program, tc.size)
			if err := os.Chmod(path, tc.mode); err != nil {
				t.Fatal(err)
			}
			before := cacheFiles(t, cache)
			out, err := exec.Command("sh", filepath.Join(root, "ci", "gocache-check.sh"), cache).CombinedOutput()
			if tc.want == "" {
				if err != nil || len(out) != 0 {
					t.Errorf("want no damage, got %v: %s", err, out)
				}
			} else if err == nil || !strings.HasPrefix(string(out), tc.want) || !strings.Contains(string(out), filepath.Base(path)) {
				t.Errorf("want %q with %s, got %v: %s", tc.want, path, err, out)
			}
			if after := cacheFiles(t, cache); !slices.Equal(before, after) {
				t.Errorf("the check changed the cache: %q, was %q", after, before)
			}
		})
	}
}

// Nor does a script a shard runs through remove or empty the volume.
func TestShardScriptsKeepTheGoCacheVolume(t *testing.T) {
	for _, name := range []string{"shard.sh", "run.sh", "gocache-check.sh"} {
		script := readRepoFile(t, "ci", name)
		for _, forbidden := range []string{"volume rm", "volume prune", "system prune", "go clean", `rm -rf "$shared`, `rm -rf "$GOCACHE`} {
			if strings.Contains(script, forbidden) {
				t.Errorf("ci/%s holds %q", name, forbidden)
			}
		}
	}
}
