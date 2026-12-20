package cli

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// scriptServer answers each request for a ref with the exact bytes its script
// gives for that attempt (from 0), "" closing the connection unanswered; a ref
// with no script gets a good 200. It serves over TLS when tlsOn is set.
type scriptServer struct {
	srv    *httptest.Server
	mu     sync.Mutex
	counts map[string]int
	script map[string][]string
}

func newScriptServer(t *testing.T, tlsOn bool, script map[string][]string) *scriptServer {
	t.Helper()
	s := &scriptServer{counts: map[string]int{}, script: script}
	s.srv = httptest.NewUnstartedServer(http.HandlerFunc(s.serve))
	s.srv.EnableHTTP2 = false
	if tlsOn {
		s.srv.StartTLS()
	} else {
		s.srv.Start()
	}
	t.Cleanup(s.srv.Close)
	return s
}

func (s *scriptServer) serve(w http.ResponseWriter, r *http.Request) {
	_, _ = io.Copy(io.Discard, r.Body)
	ref := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/tasks/"), "/close")
	s.mu.Lock()
	n := s.counts[ref]
	s.counts[ref]++
	s.mu.Unlock()
	steps, ok := s.script[ref]
	if !ok {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(taskJSON(2)))
		return
	}
	conn, _, err := w.(http.Hijacker).Hijack()
	if err != nil {
		return
	}
	defer func() { _ = conn.Close() }()
	if n < len(steps) {
		_, _ = conn.Write([]byte(steps[n]))
	}
}

func (s *scriptServer) requests(ref string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.counts[ref]
}

// redirector answers every request with status and a Location on target, the
// same path.
func redirector(t *testing.T, tlsOn bool, status int, target string) *httptest.Server {
	t.Helper()
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Location", target+r.URL.EscapedPath())
		w.WriteHeader(status)
	}))
	srv.EnableHTTP2 = false
	if tlsOn {
		srv.StartTLS()
	} else {
		srv.Start()
	}
	t.Cleanup(srv.Close)
	return srv
}

// useTransport makes commands trust the httptest certificate, through proxy
// when it is not nil.
func useTransport(t *testing.T, proxy *url.URL) {
	t.Helper()
	tr := (&http.Transport{TLSClientConfig: trustTest(t)})
	if proxy != nil {
		tr.Proxy = http.ProxyURL(proxy)
	}
	old := baseTransport
	baseTransport = tr
	t.Cleanup(func() { baseTransport = old; tr.CloseIdleConnections() })
}

// trustTest is a TLS config that trusts the httptest certificate.
func trustTest(t *testing.T) *tls.Config {
	t.Helper()
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	return srv.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
}

func boardEnv(url string) Env {
	return envWith(map[string]string{"BOARD_URL": url, "BOARD_API_KEY": "brd_abcdefgh" + strings.Repeat("0", 44), "BOARD_ACTOR": "claude:test", "BOARD_WAY_BACK": "wb"})
}

// checkFirstEntry runs a two-ref close against url and checks aa-1's entry
// failed with status, aa-2 closed, and the text form exits the same way.
func checkFirstEntry(t *testing.T, url string, status float64) {
	t.Helper()
	code, out, errs := runEnv(boardEnv(url), "task", "close", "aa-1", "aa-2", "--json")
	if errs != "" {
		t.Fatalf("stderr %q", errs)
	}
	got := closeEntries(t, out)
	if len(got) != 2 || got[0]["ok"] != false || got[0]["status"] != status || got[0]["task"] != nil {
		t.Fatalf("entries %v, want aa-1 failed with status %v", got, status)
	}
	if got[1]["ok"] != true || got[1]["status"] != float64(200) {
		t.Errorf("next entry %v", got[1])
	}
	if code != ExitError {
		t.Errorf("exit %d, want %d", code, ExitError)
	}
	if textCode, _, _ := runEnv(boardEnv(url), "task", "close", "aa-1", "aa-2"); textCode != code {
		t.Errorf("text exit %d, json exit %d", textCode, code)
	}
}

const (
	nanLength = "HTTP/1.1 428 Precondition Required\r\nContent-Length: NaN\r\n\r\n"
	gone      = "HTTP/1.1 410 Gone\r\nContent-Length: 1\r\nContent-Length: 2\r\n\r\n"
)

// TestSeveralCloseJSONStatusIsReadOnTheConnectionARedirectLeadsTo pins that a
// rejected answer's status is read on whichever connection the request ends
// on: a redirect from http to https, or from https to http, still reports the
// final status line, on the first request and on the resend after a retryable
// answer; a redirect followed by no answer keeps the redirect's status.
func TestSeveralCloseJSONStatusIsReadOnTheConnectionARedirectLeadsTo(t *testing.T) {
	cases := []struct {
		name           string
		fromTLS, toTLS bool
		redirect       int
		steps          []string
		status         float64
		sent           int
	}{
		{"http 307 to https, NaN length on both attempts", false, true, 307, []string{nanLength, nanLength}, 428, 2},
		{"https 308 to http, malformed header", true, false, 308, []string{badHeader, badHeader}, 404, 2},
		{"http 307 to https, retryable answer then two Content-Lengths", false, true, 307, []string{unavail, gone}, 410, 2},
		{"http 307 to https, rejected then no answer", false, true, 307, []string{badLength, ""}, 307, 2},
		{"http 307 to https, interim then rejected after a 504", false, true, 307, []string{gateway, bigHints}, 429, 2},
		{"https 307 to https, bad chunk is not sent again", true, true, 307, []string{badChunk, badChunk}, 201, 1},
		{"http 307 to https, no answer either time", false, true, 307, []string{"", ""}, 307, 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			noRetryPause(t)
			useTransport(t, nil)
			target := newScriptServer(t, tc.toTLS, map[string][]string{"aa-1": tc.steps})
			front := redirector(t, tc.fromTLS, tc.redirect, target.srv.URL)
			checkFirstEntry(t, front.URL, tc.status)
			if got := target.requests("aa-1"); got != 2*tc.sent {
				t.Errorf("the target got aa-1 %d times over both runs, want %d", got, 2*tc.sent)
			}
		})
	}
}

// proxy is a forward proxy for tests: HTTP CONNECT (over TLS when tlsOn) or
// SOCKS5, checking credentials when user is set.
type proxy struct {
	ln      net.Listener
	socks   bool
	user    *url.Userinfo
	refuse  string
	tunnels atomic.Int32
}

func newProxy(t *testing.T, scheme string, user *url.Userinfo, refuse string) (*proxy, *url.URL) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &proxy{socks: scheme == "socks5", user: user, refuse: refuse}
	if scheme == "https" {
		srv := httptest.NewTLSServer(http.NotFoundHandler())
		cert := srv.TLS.Certificates
		srv.Close()
		ln = tls.NewListener(ln, &tls.Config{Certificates: cert})
	}
	p.ln = ln
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go p.serve(conn)
		}
	}()
	return p, &url.URL{Scheme: scheme, Host: ln.Addr().String(), User: user}
}

func (p *proxy) serve(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	br := bufio.NewReader(conn)
	var addr string
	var ok bool
	if p.socks {
		addr, ok = p.socksOpen(br, conn)
	} else {
		addr, ok = p.connectOpen(br, conn)
	}
	if !ok {
		return
	}
	up, err := net.Dial("tcp", addr)
	if err != nil {
		return
	}
	defer func() { _ = up.Close() }()
	p.tunnels.Add(1)
	go func() { _, _ = io.Copy(up, br); _ = up.Close() }()
	_, _ = io.Copy(conn, up)
}

func (p *proxy) connectOpen(br *bufio.Reader, conn net.Conn) (string, bool) {
	req, err := http.ReadRequest(br)
	if err != nil || req.Method != http.MethodConnect {
		return "", false
	}
	if p.user != nil {
		pw, _ := p.user.Password()
		want := "Basic " + base64.StdEncoding.EncodeToString([]byte(p.user.Username()+":"+pw))
		if req.Header.Get("Proxy-Authorization") != want {
			_, _ = conn.Write([]byte("HTTP/1.1 407 Proxy Authentication Required\r\nContent-Length: 0\r\n\r\n"))
			return "", false
		}
	}
	if p.refuse != "" {
		_, _ = conn.Write([]byte(p.refuse))
		return "", false
	}
	_, _ = conn.Write([]byte("HTTP/1.1 200 Connection established\r\n\r\n"))
	return req.Host, true
}

func (p *proxy) socksOpen(br *bufio.Reader, conn net.Conn) (string, bool) {
	head := make([]byte, 2)
	if _, err := io.ReadFull(br, head); err != nil {
		return "", false
	}
	methods := make([]byte, head[1])
	if _, err := io.ReadFull(br, methods); err != nil {
		return "", false
	}
	if p.user == nil {
		_, _ = conn.Write([]byte{5, 0})
	} else if !p.socksLogin(br, conn) {
		return "", false
	}
	req := make([]byte, 4)
	if _, err := io.ReadFull(br, req); err != nil || req[3] != 1 {
		return "", false
	}
	rest := make([]byte, 6)
	if _, err := io.ReadFull(br, rest); err != nil {
		return "", false
	}
	host := net.IP(rest[:4]).String()
	port := int(rest[4])<<8 | int(rest[5])
	_, _ = conn.Write([]byte{5, 0, 0, 3, 4, 'h', 'o', 's', 't', 0, 80})
	return net.JoinHostPort(host, strconv.Itoa(port)), true
}

func (p *proxy) socksLogin(br *bufio.Reader, conn net.Conn) bool {
	_, _ = conn.Write([]byte{5, 2})
	head := make([]byte, 2)
	if _, err := io.ReadFull(br, head); err != nil {
		return false
	}
	name := make([]byte, head[1])
	if _, err := io.ReadFull(br, name); err != nil {
		return false
	}
	size := make([]byte, 1)
	if _, err := io.ReadFull(br, size); err != nil {
		return false
	}
	pw := make([]byte, size[0])
	if _, err := io.ReadFull(br, pw); err != nil {
		return false
	}
	want, _ := p.user.Password()
	if string(name) != p.user.Username() || string(pw) != want {
		_, _ = conn.Write([]byte{1, 1})
		return false
	}
	_, _ = conn.Write([]byte{1, 0})
	return true
}

// TestSeveralCloseJSONStatusIsReadInsideAProxyTunnel pins that an https
// request through a proxy (HTTP CONNECT, over TLS too, or SOCKS5) reads the
// rejected answer's status inside the tunnel, and that a proxy's refusal of
// the tunnel is the answer that came.
func TestSeveralCloseJSONStatusIsReadInsideAProxyTunnel(t *testing.T) {
	login := url.UserPassword("vh", "s3cret")
	cases := []struct {
		name    string
		scheme  string
		user    *url.Userinfo
		refuse  string
		steps   []string
		status  float64
		sent    int
		tunnels int32
	}{
		{"CONNECT proxy with a login, bad Content-Length", "http", login, "", []string{badLength, badLength}, 200, 2, 6},
		{"CONNECT proxy, retryable answer then a malformed header", "http", nil, "", []string{unavail, badHeader}, 404, 2, 6},
		{"CONNECT proxy over TLS, bad chunk", "https", nil, "", []string{badChunk, badChunk}, 201, 1, 4},
		{"SOCKS5 proxy with a login, interim then rejected", "socks5", login, "", []string{interim, interim}, 507, 2, 6},
		{"SOCKS5 proxy, rejected then no answer", "socks5", nil, "", []string{twoLengths, ""}, 409, 2, 6},
		{"CONNECT proxy refuses the tunnel", "http", nil, "HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\n\r\n", nil, 403, 0, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			noRetryPause(t)
			target := newScriptServer(t, true, map[string][]string{"aa-1": tc.steps})
			p, proxyURL := newProxy(t, tc.scheme, tc.user, tc.refuse)
			useTransport(t, proxyURL)
			if tc.refuse != "" {
				code, out, _ := runEnv(boardEnv(target.srv.URL), "task", "close", "aa-1", "aa-2", "--json")
				got := closeEntries(t, out)
				if code != ExitError || len(got) != 2 || got[0]["status"] != tc.status || got[1]["status"] != tc.status {
					t.Fatalf("exit %d, entries %v, want both refused with %v", code, got, tc.status)
				}
				return
			}
			checkFirstEntry(t, target.srv.URL, tc.status)
			if got := target.requests("aa-1"); got != 2*tc.sent {
				t.Errorf("the target got aa-1 %d times over both runs, want %d", got, 2*tc.sent)
			}
			if got := p.tunnels.Load(); got != tc.tunnels {
				t.Errorf("%d tunnels, want %d: every request goes through the proxy", got, tc.tunnels)
			}
		})
	}
}

// TestTLSDialerProxyErrors pins the errors of a proxy that cannot be used.
func TestTLSDialerProxyErrors(t *testing.T) {
	seen := &answerSeen{}
	d := &tlsDialer{dial: (&net.Dialer{}).DialContext, tr: &http.Transport{}, seen: seen}
	ctx := context.WithValue(context.Background(), tunnelKey{}, &url.URL{Scheme: "ftp", Host: "127.0.0.1:1", User: url.UserPassword("u", "p")})
	if _, err := d.dialTLS(ctx, "tcp", "127.0.0.1:2"); err == nil || err.Error() != `proxy ftp://u:xxxxx@127.0.0.1:1: unsupported scheme "ftp"` {
		t.Errorf("err %v", err)
	}
	_, proxyURL := newProxy(t, "http", url.UserPassword("vh", "right"), "")
	proxyURL.User = url.UserPassword("vh", "wrong")
	ctx = context.WithValue(context.Background(), tunnelKey{}, proxyURL)
	_, err := d.dialTLS(ctx, "tcp", "127.0.0.1:2")
	if err == nil || !strings.HasSuffix(err.Error(), ": the tunnel was refused: 407 Proxy Authentication Required") || seen.last() != 407 {
		t.Errorf("err %v, status %d", err, seen.last())
	}
	_, socksURL := newProxy(t, "socks5", url.UserPassword("vh", "right"), "")
	socksURL.User = url.UserPassword("vh", "wrong")
	ctx = context.WithValue(context.Background(), tunnelKey{}, socksURL)
	if _, err := d.dialTLS(ctx, "tcp", "127.0.0.1:2"); err == nil || !strings.HasSuffix(err.Error(), ": the username or password was refused") {
		t.Errorf("err %v", err)
	}

	// A proxy that never answers is given up on once the dial is cancelled.
	near, far := net.Pipe()
	defer func() { _ = far.Close() }()
	cancelled, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		_, _ = http.ReadRequest(bufio.NewReader(far))
		cancel()
	}()
	d.dial = func(context.Context, string, string) (net.Conn, error) { return near, nil }
	ctx = context.WithValue(cancelled, tunnelKey{}, &url.URL{Scheme: "http", Host: "p:1"})
	if _, err := d.dialTLS(ctx, "tcp", "b:443"); !errors.Is(err, context.Canceled) || !strings.HasPrefix(err.Error(), "proxy http://p:1: context canceled\n") {
		t.Errorf("cancelled err %v", err)
	}
}

// TestConnectRequestCarriesTheProxyHeaders pins the CONNECT request: the
// transport's proxy headers (GetProxyConnectHeader before ProxyConnectHeader)
// and the proxy URL's credentials.
func TestConnectRequestCarriesTheProxyHeaders(t *testing.T) {
	d := &tlsDialer{tr: &http.Transport{ProxyConnectHeader: http.Header{"X-A": {"1"}}}}
	p := &url.URL{Scheme: "http", Host: "proxy:3128", User: url.UserPassword("vh", "pw")}
	req, err := d.connectRequest(context.Background(), p, "board:443")
	var b bytes.Buffer
	if err == nil {
		err = req.Write(&b)
	}
	want := "CONNECT board:443 HTTP/1.1\r\nHost: board:443\r\nUser-Agent: Go-http-client/1.1\r\nProxy-Authorization: Basic dmg6cHc=\r\nX-A: 1\r\n\r\n"
	if err != nil || b.String() != want {
		t.Errorf("err %v, request %q, want %q", err, b.String(), want)
	}
	if d.tr.ProxyConnectHeader.Get("Proxy-Authorization") != "" {
		t.Error("the transport's own headers were changed")
	}
	d.tr.GetProxyConnectHeader = func(context.Context, *url.URL, string) (http.Header, error) { return nil, nil }
	if req, err := d.connectRequest(context.Background(), &url.URL{Host: "proxy"}, "board:443"); err != nil || len(req.Header) != 0 {
		t.Errorf("err %v, header %v, want none", err, req.Header)
	}
	d.tr.GetProxyConnectHeader = func(context.Context, *url.URL, string) (http.Header, error) { return nil, io.ErrClosedPipe }
	if _, err := d.connectRequest(context.Background(), p, "board:443"); !errors.Is(err, io.ErrClosedPipe) {
		t.Errorf("err %v", err)
	}
}

// fakeConn is a connection whose reads come from in and whose writes are kept.
type fakeConn struct {
	net.Conn
	in  *strings.Reader
	out bytes.Buffer
}

func (c *fakeConn) Read(p []byte) (int, error)  { return c.in.Read(p) }
func (c *fakeConn) Write(p []byte) (int, error) { return c.out.Write(p) }
func (c *fakeConn) Close() error                { return nil }
func (c *fakeConn) SetDeadline(time.Time) error { return nil }

// TestTunnelAnswers pins how a CONNECT answer is taken.
func TestTunnelAnswers(t *testing.T) {
	cases := []struct {
		in, err string
		status  int
	}{
		// An opened tunnel is not an answer to the request.
		{"HTTP/1.1 200 OK\r\n\r\n", "", 0},
		{"HTTP/1.1 200 OK\r\n\r\nearly", "the proxy sent data before the tunnel was used", 0},
		{"HTTP/1.1 200 OK\r\nContent-Length: x\r\n\r\n", `bad Content-Length "x"`, 0},
		// Any 2xx opens it (RFC 9110 9.3.6), whatever the framing; 300 is the first refusal.
		{"HTTP/1.1 201 Created\r\n\r\n", "", 0},
		{"HTTP/1.1 204 No Content\r\n\r\n", "", 0},
		{"HTTP/1.1 299 X\r\n\r\n", "", 0},
		{"HTTP/1.1 204 No Content\r\nContent-Length: x\r\n\r\n", `bad Content-Length "x"`, 0},
		{"HTTP/1.1 206 X\r\nbad header line\r\n\r\n", `malformed MIME header: missing colon: "bad header line"`, 0},
		{"HTTP/1.1 204 No Content\r\n\r\nearly", "the proxy sent data before the tunnel was used", 0},
		{"HTTP/1.1 103 Early Hints\r\n\r\nHTTP/1.1 204 No Content\r\n\r\n", "", 0},
		{"HTTP/1.1 300 Multiple Choices\r\n\r\n", "the tunnel was refused: 300 Multiple Choices", 300},
		// 101 refuses the tunnel and, being informational, is not an answer either.
		{"HTTP/1.1 101 Switching Protocols\r\n\r\n", "the tunnel was refused: 101 Switching Protocols", 0},
		{"HTTP/1.1 103 Early Hints\r\n\r\nHTTP/1.1 101 Switching Protocols\r\n\r\n", "the tunnel was refused: 101 Switching Protocols", 0},
		{"HTTP/1.1 101 X\r\nbad header line\r\n\r\n", `malformed MIME header: missing colon: "bad header line"`, 0},
		{"HTTP/1.1 101 Switching Protocols\r\n\r\nHTTP/1.1 407 X\r\n\r\n", "the tunnel was refused: 101 Switching Protocols", 0},
		{"HTTP/1.1 199 X\r\n\r\nHTTP/1.1 200 OK\r\n\r\n", "", 0},
		{"HTTP/1.1 407 Proxy Authentication Required\r\n\r\n", "the tunnel was refused: 407 Proxy Authentication Required", 407},
		// A refusal is an answer, whatever the framing after its status line.
		{"HTTP/1.1 407 Proxy Authentication Required\r\nContent-Length: x\r\n\r\n", `bad Content-Length "x"`, 407},
		{"HTTP/1.1 502 Bad Gateway\r\nbad header line\r\n\r\n", `malformed MIME header: missing colon: "bad header line"`, 502},
		{"HTTP/1.1 407 Proxy Authentication Required\r\n", "unexpected EOF", 407},
		{"HTTP/1.1 429 X\r\nContent-Length: 1\r\nContent-Length: 2\r\n\r\n", `http: message cannot contain multiple Content-Length headers; got ["1" "2"]`, 429},
		// Informational answers are not final: they are skipped, and when no final one follows nothing came.
		{"HTTP/1.1 103 Early Hints\r\nLink: x\r\n\r\n", "unexpected EOF", 0},
		{"HTTP/1.1 100 Continue\r\n\r\nHTTP/1.1 103 Early Hints\r\n", "unexpected EOF", 0},
		{"HTTP/1.1 103 Early Hints\r\nLink: x\r\n\r\nHTTP/1.1 200 OK\r\n\r\n", "", 0},
		{"HTTP/1.1 103 Early Hints\r\n\r\nHTTP/1.1 407 Proxy Authentication Required\r\n\r\n", "the tunnel was refused: 407 Proxy Authentication Required", 407},
		{"HTTP/1.1 103 Early Hints\r\n\r\nHTTP/1.1 407 X\r\nContent-Length: x\r\n\r\n", `bad Content-Length "x"`, 407},
		{"nope\r\n\r\n", `malformed HTTP response "nope"`, 0},
		{"", "unexpected EOF", 0},
	}
	for _, tc := range cases {
		seen := &answerSeen{}
		d := &tlsDialer{tr: &http.Transport{}, seen: seen}
		err := d.tunnel(context.Background(), &fakeConn{in: strings.NewReader(tc.in)}, &url.URL{Host: "p"}, "b:443")
		if (err == nil && tc.err != "") || (err != nil && err.Error() != tc.err) || seen.last() != tc.status {
			t.Errorf("%q: err %v, status %d, want %q, %d", tc.in, err, seen.last(), tc.err, tc.status)
		}
	}
	d := &tlsDialer{tr: &http.Transport{OnProxyConnectResponse: func(context.Context, *url.URL, *http.Request, *http.Response) error {
		return io.ErrNoProgress
	}}, seen: &answerSeen{}}
	if err := d.tunnel(context.Background(), &fakeConn{in: strings.NewReader("HTTP/1.1 200 OK\r\n\r\n")}, &url.URL{Host: "p"}, "b:443"); !errors.Is(err, io.ErrNoProgress) {
		t.Errorf("err %v, want the callback's", err)
	}
}

// TestSocksHandshake pins the SOCKS5 exchange byte for byte.
func TestSocksHandshake(t *testing.T) {
	ok := "\x05\x00\x00\x01\x00\x00\x00\x00\x00\x00"
	cases := []struct {
		name, addr, in, out, err string
		user                     *url.Userinfo
	}{
		{"domain, no login", "board:443", "\x05\x00" + ok, "\x05\x01\x00" + "\x05\x01\x00\x03\x05board\x01\xbb", "", nil},
		{"IPv4", "10.1.2.3:8443", "\x05\x00" + ok, "\x05\x01\x00" + "\x05\x01\x00\x01\x0a\x01\x02\x03\x20\xfb", "", nil},
		{"IPv6, bound to a domain", "[::1]:80", "\x05\x00\x05\x00\x00\x03\x02ab\x00\x50", "\x05\x01\x00" + "\x05\x01\x00\x04" + strings.Repeat("\x00", 15) + "\x01\x00\x50", "", nil},
		{"bound to IPv6", "b:1", "\x05\x00\x05\x00\x00\x04" + strings.Repeat("\x00", 18), "\x05\x01\x00\x05\x01\x00\x03\x01b\x00\x01", "", nil},
		{"login", "b:1", "\x05\x02\x01\x00" + ok, "\x05\x02\x00\x02\x01\x02vh\x02pw\x05\x01\x00\x03\x01b\x00\x01", "", url.UserPassword("vh", "pw")},
		{"login offered, none needed", "b:1", "\x05\x00" + ok, "\x05\x02\x00\x02\x05\x01\x00\x03\x01b\x00\x01", "", url.UserPassword("vh", "pw")},
		{"login refused", "b:1", "\x05\x02\x01\x01", "\x05\x02\x00\x02\x01\x02vh\x02pw", "the username or password was refused", url.UserPassword("vh", "pw")},
		{"login asked without one", "b:1", "\x05\x02", "\x05\x01\x00", "no acceptable authentication method (2)", nil},
		{"no method", "b:1", "\x05\xff", "\x05\x01\x00", "no acceptable authentication method (255)", nil},
		{"not SOCKS5", "b:1", "\x04\x00", "\x05\x01\x00", "not a SOCKS5 server (version 4)", nil},
		{"reply not SOCKS5", "b:1", "\x05\x00\x04\x00\x00\x01", "\x05\x01\x00\x05\x01\x00\x03\x01b\x00\x01", "not a SOCKS5 server (version 4)", nil},
		{"connection refused", "b:1", "\x05\x00\x05\x05\x00\x01", "\x05\x01\x00\x05\x01\x00\x03\x01b\x00\x01", "the connection was refused (reply 5)", nil},
		{"unknown address type", "b:1", "\x05\x00\x05\x00\x00\x07", "\x05\x01\x00\x05\x01\x00\x03\x01b\x00\x01", "unknown address type 7", nil},
		{"reply cut short", "b:1", "\x05\x00\x05\x00\x00\x01\x00", "\x05\x01\x00\x05\x01\x00\x03\x01b\x00\x01", "unexpected EOF", nil},
		{"domain length cut short", "b:1", "\x05\x00\x05\x00\x00\x03", "\x05\x01\x00\x05\x01\x00\x03\x01b\x00\x01", "EOF", nil},
		{"no reply", "b:1", "", "\x05\x01\x00", "EOF", nil},
		{"no connect reply", "b:1", "\x05\x00", "\x05\x01\x00\x05\x01\x00\x03\x01b\x00\x01", "EOF", nil},
		{"no port", "board", "", "", "address board: missing port in address", nil},
		{"bad port", "b:65536", "", "", `bad port "65536"`, nil},
		{"long host", strings.Repeat("h", 256) + ":1", "", "", `host name "` + strings.Repeat("h", 256) + `" is longer than 255 bytes`, nil},
		{"long login", "b:1", "\x05\x02", "\x05\x02\x00\x02", "the username or password is longer than 255 bytes", url.UserPassword(strings.Repeat("u", 256), "pw")},
		{"long password", "b:1", "\x05\x02", "\x05\x02\x00\x02", "the username or password is longer than 255 bytes", url.UserPassword("u", strings.Repeat("p", 256))},
	}
	for _, tc := range cases {
		c := &fakeConn{in: strings.NewReader(tc.in)}
		err := socksHandshake(c, tc.user, tc.addr)
		if (err == nil) != (tc.err == "") || (err != nil && err.Error() != tc.err) || c.out.String() != tc.out {
			t.Errorf("%s: err %v, wrote %q; want err %q, wrote %q", tc.name, err, c.out.String(), tc.err, tc.out)
		}
		if tc.err == "" && c.in.Len() != 0 {
			t.Errorf("%s: %d reply bytes left unread", tc.name, c.in.Len())
		}
	}
}

// TestProxyAddrAndHostOf pins the default proxy ports and the TLS server name.
func TestProxyAddrAndHostOf(t *testing.T) {
	for in, want := range map[string]string{"http://p": "p:80", "https://p": "p:443", "socks5://p": "p:1080", "socks5h://p": "p:1080", "http://p:3128": "p:3128", "https://[::1]": "[::1]:443"} {
		u, _ := url.Parse(in)
		if got := proxyAddr(u); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
	if hostOf("board:443") != "board" || hostOf("board") != "board" || hostOf("[::1]:443") != "::1" {
		t.Error("hostOf")
	}
}

// TestSeveralCloseJSONStatusIsNeverASwitchingProtocolsAnswer pins that a 101
// the server sends to the close itself is informational, not the answer: the
// ref reports the last final answer before it (a redirect's, or the first
// attempt's when the resend after a 503 got the 101), and 0 when none came.
func TestSeveralCloseJSONStatusIsNeverASwitchingProtocolsAnswer(t *testing.T) {
	const switching = "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: x\r\n\r\n"
	const bare101 = "HTTP/1.1 101 Switching Protocols\r\n\r\n"
	cases := []struct {
		name     string
		tlsOn    bool
		redirect int
		steps    []string
		status   float64
		sent     int
	}{
		{"plain, 101 with an Upgrade", false, 0, []string{switching, switching}, 0, 1},
		{"TLS, bare 101", true, 0, []string{bare101, bare101}, 0, 1},
		{"plain, 503 then 101 on the resend", false, 0, []string{unavail, bare101}, 503, 2},
		{"TLS, 504 then 101 on the resend", true, 0, []string{gateway, switching}, 504, 2},
		{"307 to a 101", false, 307, []string{bare101, bare101}, 307, 1},
		{"308 to https, 101 after 100 Continue", false, 308, []string{"HTTP/1.1 100 Continue\r\n\r\n" + switching, "HTTP/1.1 100 Continue\r\n\r\n" + switching}, 308, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			noRetryPause(t)
			useTransport(t, nil)
			target := newScriptServer(t, tc.tlsOn || tc.redirect == 308, map[string][]string{"aa-1": tc.steps})
			url := target.srv.URL
			if tc.redirect != 0 {
				url = redirector(t, false, tc.redirect, target.srv.URL).URL
			}
			checkFirstEntry(t, url, tc.status)
			if got := target.requests("aa-1"); got != 2*tc.sent {
				t.Errorf("the target got aa-1 %d times over both runs, want %d", got, 2*tc.sent)
			}
		})
	}
}
