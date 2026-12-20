package cli

import (
	"crypto/tls"
	"crypto/x509"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
)

// tlsBoard is a board over TLS whose answer to the n-th request for a ref is
// script[n] (the last entry repeats). With h2Only it negotiates HTTP/2 and
// nothing else, as an HTTP/2-only endpoint does; without it, HTTP/1.1 only.
// It records the protocol of every request beside what closeAnswers records.
type tlsBoard struct {
	*closeAnswers
	mu     sync.Mutex
	protos []string
	base   string
	cert   *x509.Certificate
}

func newTLSBoard(t *testing.T, h2Only bool, script []func(http.ResponseWriter)) *tlsBoard {
	t.Helper()
	b := &tlsBoard{closeAnswers: &closeAnswers{answer: func(_ string, n int, w http.ResponseWriter, _ *http.Request) {
		script[min(n, len(script)-1)](w)
	}}}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b.mu.Lock()
		b.protos = append(b.protos, r.Proto)
		b.mu.Unlock()
		b.ServeHTTP(w, r)
	}))
	srv.EnableHTTP2 = h2Only
	srv.Config.Protocols = new(http.Protocols)
	srv.Config.Protocols.SetHTTP1(!h2Only)
	srv.Config.Protocols.SetHTTP2(h2Only)
	srv.StartTLS()
	t.Cleanup(srv.Close)
	b.base = srv.URL
	b.cert = srv.Certificate()
	return b
}

// trustBoardCerts makes the HTTP client the CLI already uses
// (http.DefaultTransport: its HTTP/2 negotiation, its pooling, its proxy rule)
// trust the test servers' certificates, and changes nothing else about it.
func trustBoardCerts(t *testing.T, boards ...*tlsBoard) {
	t.Helper()
	old := http.DefaultTransport
	tr := old.(*http.Transport).Clone()
	pool := x509.NewCertPool()
	for _, b := range boards {
		pool.AddCert(b.cert)
	}
	tr.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	http.DefaultTransport = tr
	t.Cleanup(func() {
		tr.CloseIdleConnections()
		http.DefaultTransport = old
	})
}

// closeRun is what one `vh task close` printed, its exit, and what the board saw.
type closeRun struct {
	code          int
	stdout        string
	stderr        string
	paths, bodies []string
	keys, protos  []string
	behalf        []string
}

func runCloseOver(t *testing.T, b *tlsBoard, args []string) closeRun {
	t.Helper()
	code, out, errs := runEnv(noAnswerEnv(b.base), append([]string{"task", "close"}, args...)...)
	return closeRun{code, out, errs, b.paths, b.bodies, b.keys, b.protos, b.behalf}
}

var (
	closedOK   = func(w http.ResponseWriter) { _, _ = w.Write([]byte(taskJSON(1))) }
	busy       = problemAnswer(503, "board is busy", "")
	notFound   = problemAnswer(404, "no task vf-1", "GET /api/v1/tasks")
	conflicted = problemAnswer(409, "task is already closed", "POST /api/v1/tasks/vf-1/reopen")
	refusedKey = problemAnswer(401, "unknown key", "")
)

// One ref, alone or what the case-fold of several left, is the command it was
// before several refs were allowed, against an endpoint that speaks only
// HTTP/2: the client negotiates HTTP/2 with it, sends the same requests (one
// key, kept on the one resend of a 503), and prints, in text and in --json,
// exactly what it prints against an HTTP/1.1 endpoint, with the same exit.
func TestOneRefCloseOverNegotiatedHTTP2IsTheCommandItWasInBothModes(t *testing.T) {
	noRetryPause(t)
	taskLine := taskJSON(1) + "\n"
	scripts := []struct {
		name   string
		script []func(http.ResponseWriter)
		posts  int
		code   int
		text   string // stdout on success, else stderr, without --json
		json   string // the same with --json
	}{
		{"closed", []func(http.ResponseWriter){closedOK}, 1, ExitOK, "ok task aa-1 closed\n", taskLine},
		{"503 then closed", []func(http.ResponseWriter){busy, closedOK}, 2, ExitOK, "ok task aa-1 closed\n", taskLine},
		{"503 twice", []func(http.ResponseWriter){busy}, 2, ExitError, "board is busy\n", "board is busy\n"},
		{"503 then 404", []func(http.ResponseWriter){busy, notFound}, 2, ExitNotFound, "no task vf-1 → vh task ls\n", "no task vf-1 → vh task ls\n"},
		{"404", []func(http.ResponseWriter){notFound}, 1, ExitNotFound, "no task vf-1 → vh task ls\n", "no task vf-1 → vh task ls\n"},
		{"409", []func(http.ResponseWriter){conflicted}, 1, ExitConflict, "task is already closed → vh task show vf-1\n", "task is already closed → vh task show vf-1\n"},
		{"401", []func(http.ResponseWriter){refusedKey}, 1, ExitAuth, "unknown key → " + authNext + "\n", "unknown key → " + authNext + "\n"},
	}
	argSets := [][]string{
		{"vf-1"},
		{"vf-1", "VF-1"},
		{"vf-1", "Vf-1", "VF-1", "--resolution", "dropped"},
		{"VF-1", "vf-1", "--resolution", "superseded", "--for", "operator"},
	}
	for _, s := range scripts {
		for _, args := range argSets {
			for _, asJSON := range []bool{false, true} {
				a := slices.Clone(args)
				want := s.text
				if asJSON {
					a = append(a, "--json")
					want = s.json
				}
				// The fold keeps the first spelling given: that ref is the one sent and named.
				want = strings.ReplaceAll(want, "vh task show vf-1", "vh task show "+a[0])
				h2 := newTLSBoard(t, true, s.script)
				h1 := newTLSBoard(t, false, s.script)
				trustBoardCerts(t, h2, h1)
				got, base := runCloseOver(t, h2, a), runCloseOver(t, h1, a)
				name := s.name + " " + strings.Join(a, " ")
				checkSameClose(t, name, got, base)
				out, errs := got.stdout, got.stderr
				if s.code == ExitOK {
					if out != want || errs != "" {
						t.Errorf("%s: stdout %q stderr %q, want stdout %q and no stderr", name, out, errs, want)
					}
				} else if out != "" || errs != want {
					t.Errorf("%s: stdout %q stderr %q, want no stdout and stderr %q", name, out, errs, want)
				}
				if got.code != s.code {
					t.Errorf("%s: exit %d, want %d", name, got.code, s.code)
				}
				checkHTTP2Posts(t, name, got, a[0], s.posts)
			}
		}
	}
}

// checkSameClose holds the run over HTTP/2 to the run over HTTP/1.1: the same
// exit, output, paths and bodies.
func checkSameClose(t *testing.T, name string, got, base closeRun) {
	t.Helper()
	if got.code != base.code || got.stdout != base.stdout || got.stderr != base.stderr {
		t.Errorf("%s: over HTTP/2 exit %d stdout %q stderr %q, over HTTP/1.1 exit %d stdout %q stderr %q",
			name, got.code, got.stdout, got.stderr, base.code, base.stdout, base.stderr)
	}
	if !slices.Equal(got.paths, base.paths) || !slices.Equal(got.bodies, base.bodies) || !slices.Equal(got.behalf, base.behalf) {
		t.Errorf("%s: over HTTP/2 paths %q bodies %q on behalf of %q, over HTTP/1.1 paths %q bodies %q on behalf of %q",
			name, got.paths, got.bodies, got.behalf, base.paths, base.bodies, base.behalf)
	}
	if slices.ContainsFunc(base.protos, func(p string) bool { return p != "HTTP/1.1" }) {
		t.Errorf("%s: the HTTP/1.1 board saw %q", name, base.protos)
	}
}

// checkHTTP2Posts is that the board saw that many closes of ref, each over
// HTTP/2, all with the one Idempotency-Key.
func checkHTTP2Posts(t *testing.T, name string, got closeRun, ref string, posts int) {
	t.Helper()
	if len(got.paths) != posts || slices.ContainsFunc(got.paths, func(p string) bool { return p != ref }) {
		t.Errorf("%s: closes %q, want %s %d times", name, got.paths, ref, posts)
	}
	if len(got.protos) != posts || slices.ContainsFunc(got.protos, func(p string) bool { return p != "HTTP/2.0" }) {
		t.Errorf("%s: protocols %q, want HTTP/2.0 %d times", name, got.protos, posts)
	}
	if len(got.keys) == 0 || got.keys[0] == "" || slices.ContainsFunc(got.keys, func(k string) bool { return k != got.keys[0] }) {
		t.Errorf("%s: keys %q, want one key, the same on the resend", name, got.keys)
	}
}

// The HTTP/2-only board above is one: an HTTP/1.1 client that trusts it gets
// no answer from it, and the board serves nothing.
func TestTheHTTP2OnlyBoardAnswersNoHTTP1Client(t *testing.T) {
	b := newTLSBoard(t, true, []func(http.ResponseWriter){closedOK})
	pool := x509.NewCertPool()
	pool.AddCert(b.cert)
	tr := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}, Protocols: new(http.Protocols)}
	tr.Protocols.SetHTTP1(true)
	t.Cleanup(tr.CloseIdleConnections)
	resp, err := (&http.Client{Transport: tr}).Post(b.base+"/api/v1/tasks/vf-1/close", "application/json", strings.NewReader("{}"))
	if err == nil {
		_ = resp.Body.Close()
		t.Errorf("an HTTP/1.1 client got %s from the HTTP/2-only board", resp.Status)
	}
	if len(b.paths) != 0 {
		t.Errorf("the HTTP/2-only board served %q to an HTTP/1.1 client", b.paths)
	}
}

// Several refs over negotiated HTTP/2 go through the same client as one: each
// ref is sent over HTTP/2 with its own key, kept on its one resend, and its
// entry carries the status of the response that client returned.
func TestSeveralCloseOverNegotiatedHTTP2SendsEachRefThroughTheSameClient(t *testing.T) {
	noRetryPause(t)
	b := newTLSBoard(t, true, nil)
	b.answer = func(ref string, n int, w http.ResponseWriter, _ *http.Request) {
		switch {
		case ref == "vf-1" && n == 0:
			busy(w)
		case strings.EqualFold(ref, "vf-2"):
			notFound(w)
		default:
			closedOK(w)
		}
	}
	trustBoardCerts(t, b)
	got := runCloseOver(t, b, []string{"vf-1", "VF-2", "vf-2", "--json"})
	entries := closeEntries(t, got.stdout)
	// Every ref that failed failed with a 404: the exit is the one they share.
	if got.code != ExitNotFound || got.stderr != "" || len(entries) != 2 {
		t.Fatalf("got %d stdout %q stderr %q", got.code, got.stdout, got.stderr)
	}
	if entries[0]["ref"] != "vf-1" || entries[0]["ok"] != true || entries[0]["status"] != float64(200) {
		t.Errorf("vf-1 entry %v", entries[0])
	}
	want := map[string]any{"ref": "VF-2", "ok": false, "status": float64(404), "error": "no task vf-1", "next": "vh task ls"}
	if !maps.Equal(entries[1], want) {
		t.Errorf("VF-2 entry %v, want %v", entries[1], want)
	}
	if !slices.Equal(got.paths, []string{"vf-1", "vf-1", "VF-2"}) || !slices.Equal(got.protos, []string{"HTTP/2.0", "HTTP/2.0", "HTTP/2.0"}) {
		t.Errorf("closes %q over %q, want vf-1 twice then VF-2, all over HTTP/2.0", got.paths, got.protos)
	}
	if got.keys[0] == "" || got.keys[1] != got.keys[0] || got.keys[2] == "" || got.keys[2] == got.keys[0] {
		t.Errorf("keys %q, want vf-1's kept on its resend and VF-2 its own", got.keys)
	}
}
