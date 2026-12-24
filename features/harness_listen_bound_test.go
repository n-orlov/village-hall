package features

import (
	"strings"
	"testing"
	"time"
)

// The bound of a hung server follows the measured operation: the script's
// `admin migrate` takes 0.2 s.
func TestListenBoundIsAMultipleOfAMeasuredMigrate(t *testing.T) {
	t.Parallel()
	bound, err := fakeBoard(t, "slow-server.sh").listenBound()
	if err != nil {
		t.Fatal(err)
	}
	if least := listenBoundMultiple * 200 * time.Millisecond; bound < least {
		t.Fatalf("bound %s, want at least %s", bound, least)
	}
}

// A server that neither listens nor ends is given up at the bound.
func TestAwaitListeningGivesUpOnAHungServerAtTheBound(t *testing.T) {
	t.Parallel()
	logs := &serverLog{}
	_, _ = logs.Write([]byte("starting\n"))
	err := awaitListening(logs, "127.0.0.1:1", make(chan error), 100*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "never listened on 127.0.0.1:1 within 100ms: starting") {
		t.Fatalf("err = %v, want the bound and the log", err)
	}
}
