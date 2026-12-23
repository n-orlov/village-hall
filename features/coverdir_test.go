package features

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"testing"
)

// procCoverPrefix names the directories processCoverDir makes.
const procCoverPrefix = "proc-"

// processCoverDir makes, under the suite's coverage directory, a directory for
// one process of the instrumented binary. Go writes the covmeta file of every
// such process through a temporary file named by nothing but the time, so of
// two processes that share a directory and start within one tick of the clock
// (some 50 ns on a phone) one finds its file gone and says so on its stderr,
// which scenarios read. It returns "" when there is no coverage directory.
func processCoverDir() (string, error) {
	base := os.Getenv("GOCOVERDIR")
	if base == "" {
		return "", nil
	}
	return os.MkdirTemp(base, procCoverPrefix)
}

// gatherCoverage moves what the processes left in their own directories under
// base to base itself, where `go tool covdata` and the CI scripts read it. The
// counter files are named by process and time, and the covmeta files of one
// binary are the same.
func gatherCoverage(base string) error {
	if base == "" {
		return nil
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	files, err := fs.Glob(root.FS(), procCoverPrefix+"*/*")
	if err != nil {
		return err
	}
	var errs []error
	for _, f := range files {
		errs = append(errs, root.Rename(f, path.Base(f)))
	}
	dirs, err := fs.Glob(root.FS(), procCoverPrefix+"*")
	errs = append(errs, err)
	for _, dir := range dirs {
		errs = append(errs, root.Remove(dir))
	}
	return errors.Join(errs...)
}

// TestEveryProcessWritesItsCoverageAlone holds the harness to giving no two
// processes one coverage directory, and to leaving all they wrote in the
// suite's own directory at the end.
func TestEveryProcessWritesItsCoverageAlone(t *testing.T) {
	base := t.TempDir()
	h := &harness{binary: builtBoard(t, base, "set"), leg: "sqlite"}
	const runs = 3
	for range runs {
		if err := h.run(t.Context(), "vh version"); err != nil {
			t.Fatal(err)
		}
		if h.exit != 0 || h.stderr != "" {
			t.Fatalf("vh version: exit %d, stderr %q", h.exit, h.stderr)
		}
	}
	metas, err := filepath.Glob(filepath.Join(base, "*", "covmeta.*"))
	if err != nil {
		t.Fatal(err)
	}
	if shared, _ := filepath.Glob(filepath.Join(base, "cov*")); len(metas) != runs || len(shared) != 0 {
		t.Fatalf("%d processes wrote covmeta files %v and, in the shared directory, %v: want one directory each", runs, metas, shared)
	}
	if err := gatherCoverage(base); err != nil {
		t.Fatal(err)
	}
	if got := counterFiles(t, base); len(got) != runs {
		t.Errorf("gathered counter files %v, want %d", got, runs)
	}
	left, err := os.ReadDir(base)
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != runs+1 {
		t.Errorf("the coverage directory holds %v, want %d counter files and one covmeta", left, runs)
	}
}

// TestGatherCoverageWithoutADirectoryDoesNothing covers a run that takes no
// coverage, whose processes get no directory either.
func TestGatherCoverageWithoutADirectoryDoesNothing(t *testing.T) {
	t.Setenv("GOCOVERDIR", "")
	if dir, err := processCoverDir(); dir != "" || err != nil {
		t.Errorf("processCoverDir = %q, %v; want none", dir, err)
	}
	if err := gatherCoverage(""); err != nil {
		t.Error(err)
	}
}
