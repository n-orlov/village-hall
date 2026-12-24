package features

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeBoard is a harness whose binary is a script of testdata. The scripts are
// checked in, not written by the test: a file that was just written cannot
// always be executed while other tests fork.
func fakeBoard(t *testing.T, script string) *harness {
	t.Helper()
	binary, err := filepath.Abs(filepath.Join("testdata", script))
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{binary: binary, leg: "sqlite"}
	t.Cleanup(h.stopServer)
	return h
}

// A server on a slow node may log that it listens later than any fixed time:
// the harness waits for it while its process lives (branch build #63, where 15
// seconds were not enough on a phone).
func TestHarnessWaitsForAServerThatListensAfterFifteenSeconds(t *testing.T) {
	t.Parallel()
	h := fakeBoard(t, "slow-server.sh")
	started := time.Now()
	if _, err := h.startServer(context.Background()); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(started); took < 15*time.Second {
		t.Fatalf("the server listened after %s: the test proves nothing", took)
	}
}

// A server that ends before it listens is reported with its log at once, long
// before the bound of a hung one (600 times the 1 s its migrate takes).
func TestHarnessReportsAServerThatEndsBeforeItListens(t *testing.T) {
	t.Parallel()
	h := fakeBoard(t, "ending-server.sh")
	started := time.Now()
	_, err := h.startServer(context.Background())
	took := time.Since(started)
	if err == nil {
		t.Fatal("a server that ended was taken as listening")
	}
	for _, want := range []string{"ended before it listened", "exit status 3", "the store would not open"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not say %q", err, want)
		}
	}
	if took > time.Minute {
		t.Fatalf("the end of the server took %s to be reported: the wait ran out", took)
	}
}
