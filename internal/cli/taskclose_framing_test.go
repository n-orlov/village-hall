package cli

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// rawBoard is a board that answers with exact bytes, so that an answer the Go
// transport rejects (bad framing) can be sent. script gives the bytes for the
// nth request (from 0) of a ref, and "" closes the connection unanswered; a
// ref with no script entry gets a good 200.
type rawBoard struct {
	ln     net.Listener
	mu     sync.Mutex
	counts map[string]int
	script map[string][]string
}

func newRawBoard(t *testing.T, script map[string][]string) *rawBoard {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	b := &rawBoard{ln: ln, counts: map[string]int{}, script: script}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go b.serve(conn)
		}
	}()
	return b
}

func (b *rawBoard) serve(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	req, err := http.ReadRequest(bufio.NewReader(conn))
	if err != nil {
		return
	}
	_, _ = io.Copy(io.Discard, req.Body)
	ref := strings.TrimSuffix(strings.TrimPrefix(req.URL.Path, "/api/v1/tasks/"), "/close")
	b.mu.Lock()
	n := b.counts[ref]
	b.counts[ref]++
	b.mu.Unlock()
	if steps, ok := b.script[ref]; ok {
		if n >= len(steps) || steps[n] == "" {
			return
		}
		_, _ = conn.Write([]byte(steps[n]))
		return
	}
	body := taskJSON(2)
	answer := "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: " + strconv.Itoa(len(body)) + "\r\nConnection: close\r\n\r\n" + body
	_, _ = conn.Write([]byte(answer))
}

func (b *rawBoard) requests(ref string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.counts[ref]
}

func (b *rawBoard) env() Env {
	return envWith(map[string]string{"BOARD_URL": "http://" + b.ln.Addr().String(), "BOARD_API_KEY": "brd_abcdefgh" + strings.Repeat("0", 44), "BOARD_ACTOR": "claude:test", "BOARD_WAY_BACK": "wb"})
}

const (
	badLength  = "HTTP/1.1 200 OK\r\nContent-Length: nope\r\n\r\n"
	badChunk   = "HTTP/1.1 201 Created\r\nTransfer-Encoding: chunked\r\n\r\nzz\r\nxx\r\n"
	badHeader  = "HTTP/1.1 404 Not Found\r\nthis is not a header\r\n\r\n"
	twoLengths = "HTTP/1.1 409 Conflict\r\nContent-Length: 3\r\nContent-Length: 4\r\n\r\nabc"
	badEncode  = "HTTP/1.1 500 Oops\r\nTransfer-Encoding: gzip\r\nContent-Length: 3\r\n\r\nabc"
	unavail    = "HTTP/1.1 503 Service Unavailable\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"
	bareStatus = "HTTP/1.1 418\r\nContent-Length: x\r\n\r\n"
	interim    = "HTTP/1.1 102 Processing\r\n\r\nHTTP/1.1 507 Insufficient Storage\r\nContent-Length: -1\r\n\r\n"
	notHTTP    = "SSH-2.0-nothing\r\n\r\n"
	halfLine   = "HTTP/1.1 200"
)

// TestSeveralCloseJSONStatusIsTheLastAnswerWhoseFramingWasRejected pins that
// the status of an entry is the HTTP status of the last final answer that came
// even when the transport rejected the answer's framing before handing a
// response back, on the first request and on the resend after a 5xx, and that
// it is 0 only when neither attempt got a final answer.
func TestSeveralCloseJSONStatusIsTheLastAnswerWhoseFramingWasRejected(t *testing.T) {
	cases := []struct {
		name   string
		steps  []string
		status float64
		sent   int
	}{
		{"bad Content-Length, both attempts", []string{badLength, badLength}, 200, 0},
		{"bad chunk size is a body that cannot be read, not sent again", []string{badChunk, badChunk}, 201, 1},
		{"malformed header line", []string{badHeader, badHeader}, 404, 0},
		{"two different Content-Lengths", []string{twoLengths, twoLengths}, 409, 0},
		{"unsupported transfer encoding", []string{badEncode, badEncode}, 500, 0},
		{"status line with no reason", []string{bareStatus, bareStatus}, 418, 0},
		{"interim answer then a rejected final one", []string{interim, interim}, 507, 0},
		{"rejected after a retryable answer", []string{unavail, badLength}, 200, 0},
		{"rejected first, then no answer", []string{badHeader, ""}, 404, 0},
		{"retryable first, then no answer", []string{unavail, ""}, 503, 0},
		{"rejected first, then a retryable answer", []string{badLength, unavail}, 503, 0},
		{"no answer first, then a rejected one", []string{"", twoLengths}, 409, 0},
		{"no answer at all", []string{"", ""}, 0, 0},
		{"not an HTTP answer", []string{notHTTP, notHTTP}, 0, 0},
		{"status line cut off", []string{halfLine, halfLine}, 0, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			noRetryPause(t)
			b := newRawBoard(t, map[string][]string{"aa-1": tc.steps})
			code, out, errs := runEnv(b.env(), "task", "close", "aa-1", "aa-2", "--json")
			if errs != "" {
				t.Fatalf("stderr %q", errs)
			}
			got := closeEntries(t, out)
			if len(got) != 2 || got[0]["ok"] != false || got[0]["status"] != tc.status || got[0]["task"] != nil {
				t.Errorf("entry %v, want status %v", got[0], tc.status)
			}
			if got[1]["ok"] != true || got[1]["status"] != float64(200) {
				t.Errorf("next entry %v", got[1])
			}
			sent := tc.sent
			if sent == 0 {
				sent = 2
			}
			if b.requests("aa-1") != sent {
				t.Errorf("aa-1 was sent %d times, want %d", b.requests("aa-1"), sent)
			}
			if textCode, _, _ := runEnv(b.env(), "task", "close", "aa-1", "aa-2"); textCode != code {
				t.Errorf("text exit %d, json exit %d", textCode, code)
			}
		})
	}
}

// TestStatusLine pins the status-line parser alone.
func TestStatusLine(t *testing.T) {
	cases := []struct {
		in     string
		status int
		ok     bool
		final  bool
	}{
		{"HTTP/1.1 200 OK\r\n", 200, true, true},
		{"HTTP/1.0 404 Not Found\n", 404, true, true},
		{"HTTP/1.1 503\r\n", 503, true, true},
		{"HTTP/1.1 100 Continue\r\n\r\n", 100, true, false},
		{"HTTP/1.1 101 Switching\r\n", 101, true, true},
		{"HTTP/1.1 200 OK", 0, false, false},
		{"HTTP/1.1 20 OK\r\n", 0, false, false},
		{"HTTP/1.1 2000 OK\r\n", 0, false, false},
		{"HTTP/1.1 abc OK\r\n", 0, false, false},
		{"HTTP/1.1 099 No\r\n", 0, false, false},
		{"HTTP/1.1\r\n", 0, false, false},
		{"hello\r\n", 0, false, false},
	}
	for _, tc := range cases {
		status, _, ok, final := statusLine([]byte(tc.in))
		if status != tc.status || ok != tc.ok || final != tc.final {
			t.Errorf("%q: got (%d, %v, %v), want (%d, %v, %v)", tc.in, status, ok, final, tc.status, tc.ok, tc.final)
		}
	}
}

// TestSkipHeaderBlock pins the interim-answer skipper alone.
func TestSkipHeaderBlock(t *testing.T) {
	cases := []struct {
		in       string
		after    string
		complete bool
	}{
		{"\r\nHTTP/1.1 200", "HTTP/1.1 200", true},
		{"\nx", "x", true},
		{"A: b\r\nC: d\r\n\r\nrest", "rest", true},
		{"A: b\r\nC: d\r\n", "", false},
		{"A: b", "", false},
		{"", "", false},
	}
	for _, tc := range cases {
		after, ok := skipHeaderBlock([]byte(tc.in))
		if string(after) != tc.after || ok != tc.complete {
			t.Errorf("%q: got (%q, %v), want (%q, %v)", tc.in, after, ok, tc.after, tc.complete)
		}
	}
}

// TestAnswerSeenReadsTheStatusLineThroughTLSAndForPlainBases pins that the
// status of a rejected answer is read on an https connection too (the CLI's
// transport trusts the server's certificate as the base says), and that a base
// that is not a *http.Transport is used as it is.
func TestAnswerSeenReadsTheStatusLineThroughTLSAndForPlainBases(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		_, _ = conn.Write([]byte(badLength))
		_ = conn.Close()
	}))
	srv.EnableHTTP2 = false
	srv.StartTLS()
	defer srv.Close()
	base := srv.Client().Transport.(*http.Transport)
	seen := newAnswerSeen(base, "https")
	defer seen.close()
	req, _ := http.NewRequest("POST", srv.URL+"/x", strings.NewReader("{}"))
	if resp, err := seen.RoundTrip(req); err == nil {
		_ = resp.Body.Close()
		t.Fatal("the transport accepted a bad Content-Length")
	}
	if got := seen.last(); got != 200 {
		t.Errorf("status %d, want 200 read off the TLS connection", got)
	}

	rt := roundTripFunc(func(*http.Request) (*http.Response, error) { return nil, io.EOF })
	if got := newAnswerSeen(rt, "http"); got.owned != nil || got.base == nil {
		t.Errorf("a custom RoundTripper must be used as it is: %+v", got)
	}
	if got := newAnswerSeen(base, "ftp"); got.owned != nil {
		t.Errorf("an unknown scheme must not be sniffed: %+v", got)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
