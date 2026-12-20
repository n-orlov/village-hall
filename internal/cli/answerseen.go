package cli

import (
	"bytes"
	"context"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"sync"
)

// answerSeen is a transport that remembers the status of the last final
// (non-1xx) answer that came for a request and the redirects it is sent to. Two things feed it: the
// responses its base transport returns (redirects included), and, when the base
// is a plain *http.Transport (or nil), the status line read off the connection
// itself, which is all that is left of an answer whose framing the transport
// rejects (a bad Content-Length, a bad chunk size, a malformed header) before
// it hands a response back. Every connection is read, plain or TLS, whatever
// the scheme of the first URL: a redirect from http to https (or back) is read
// on its own connection, and an https request through a proxy is tunnelled by
// answerSeen itself (tunnel.go), so that its answers are read inside the TLS.
type answerSeen struct {
	base http.RoundTripper
	// status is the last answer's status, read through last once requests may
	// still be running.
	status int
	mu     sync.Mutex
	// owned is the transport answerSeen cloned for its request, closed after it.
	owned *http.Transport
	// proxy is the base's proxy choice, applied by answerSeen to https
	// requests (the clone's own Proxy leaves them unproxied); nil when the
	// transport keeps to its own proxying.
	proxy func(*http.Request) (*url.URL, error)
}

// tunnelKey is the request context key under which RoundTrip passes the proxy
// an https request goes through to the TLS dialer.
type tunnelKey struct{}

// dialFunc dials a connection, as http.Transport.DialContext does.
type dialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

// newAnswerSeen wraps base for one request and its redirects. A nil base is
// the default transport; a *http.Transport is cloned so that its connections
// can be read for the status line. Any other RoundTripper is used as it is.
func newAnswerSeen(base http.RoundTripper) *answerSeen {
	a := &answerSeen{base: base}
	tr := cloneTransport(base)
	if tr == nil {
		return a
	}
	dial := plainDialer(tr)
	tr.DialContext = a.sniffing(dial)
	if custom := tr.DialTLSContext; custom != nil {
		tr.DialTLSContext = a.sniffing(custom)
	} else {
		td := &tlsDialer{dial: dial, tr: tr, seen: a}
		a.proxy, tr.Proxy = tr.Proxy, plainProxy(tr.Proxy)
		tr.DialTLSContext = a.sniffing(td.dialTLS)
	}
	// A custom TLS dialer turns HTTP/2 off; the CLI speaks HTTP/1.1.
	tr.ForceAttemptHTTP2 = false
	a.base, a.owned = tr, tr
	return a
}

// cloneTransport is a clone of base when it is a *http.Transport (the default
// one for nil), else nil.
func cloneTransport(base http.RoundTripper) *http.Transport {
	var tr *http.Transport
	switch b := base.(type) {
	case nil:
		tr, _ = http.DefaultTransport.(*http.Transport)
	case *http.Transport:
		tr = b
	}
	if tr == nil {
		return nil
	}
	return tr.Clone()
}

// plainDialer is how tr dials a plain connection. (The deprecated Dial and
// DialTLS fields are not carried: DialContext and DialTLSContext, set on the
// clone, take priority over them.)
func plainDialer(tr *http.Transport) dialFunc {
	if tr.DialContext != nil {
		return tr.DialContext
	}
	return (&net.Dialer{}).DialContext
}

// plainProxy is proxy for http requests only: an https request is tunnelled by
// the TLS dialer itself.
func plainProxy(proxy func(*http.Request) (*url.URL, error)) func(*http.Request) (*url.URL, error) {
	return func(req *http.Request) (*url.URL, error) {
		if proxy == nil || req.URL.Scheme == "https" {
			return nil, nil
		}
		return proxy(req)
	}
}

// sniffing is dial with every connection it returns read for status lines.
func (a *answerSeen) sniffing(dial dialFunc) dialFunc {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := dial(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		return &sniffConn{Conn: conn, p: statusParser{onFinal: a.note}}, nil
	}
}

func (a *answerSeen) RoundTrip(req *http.Request) (*http.Response, error) {
	base := a.base
	if base == nil {
		base = http.DefaultTransport
	}
	req, err := a.route(req)
	if err != nil {
		return nil, err
	}
	resp, err := base.RoundTrip(req)
	if resp != nil && finalStatus(resp.StatusCode) {
		a.note(resp.StatusCode)
	}
	return resp, err
}

// route is req carrying, for the TLS dialer, the proxy the base would send an
// https request through.
func (a *answerSeen) route(req *http.Request) (*http.Request, error) {
	if a.proxy == nil || req.URL.Scheme != "https" {
		return req, nil
	}
	p, err := a.proxy(req)
	if err != nil || p == nil {
		return req, err
	}
	return req.WithContext(context.WithValue(req.Context(), tunnelKey{}, p)), nil
}

func (a *answerSeen) note(status int) {
	a.mu.Lock()
	a.status = status
	a.mu.Unlock()
}

// last is the status of the last answer, 0 when none came.
func (a *answerSeen) last() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.status
}

// close drops the idle connections of the transport answerSeen cloned.
func (a *answerSeen) close() {
	if a.owned != nil {
		a.owned.CloseIdleConnections()
	}
}

// sniffConn reads the status line of every answer off a connection as the
// transport reads it. A request written once the previous answer was found
// starts a new one; a write while an answer is still being parsed (a request
// body sent after a 100 Continue) does not.
type sniffConn struct {
	net.Conn
	mu sync.Mutex
	p  statusParser
}

func (s *sniffConn) Write(p []byte) (int, error) {
	s.mu.Lock()
	if s.p.state == sniffDone {
		s.p.reset()
	}
	s.mu.Unlock()
	return s.Conn.Write(p)
}

func (s *sniffConn) Read(p []byte) (int, error) {
	n, err := s.Conn.Read(p)
	if n > 0 {
		s.mu.Lock()
		s.p.feed(p[:n])
		s.mu.Unlock()
	}
	return n, err
}

// statusParser finds the status of the final answer in the bytes of a
// connection as they stream past. Only the start of a status line is kept, so
// an informational (1xx) answer's header block is skipped whatever its size,
// and the final status is found however many interim answers came first, and
// whatever the framing of the rest of the answer.
type statusParser struct {
	// onFinal is told the status of each final answer found.
	onFinal func(status int)
	// state is where the parser is: in a status line, in an interim answer's
	// header block, or done (the final status found, or not an HTTP answer).
	state sniffState
	// line is the start of the status line being read, at most maxLine bytes.
	line []byte
	// blank is whether the header line being skipped is empty so far.
	blank bool
}

type sniffState int

const (
	sniffLine sniffState = iota
	sniffBlock
	sniffDone
)

// maxLine bounds the bytes kept of a status line: "HTTP/x.y NNN " is all of
// it that is parsed, and the reason phrase after it may be any length.
const maxLine = 64

// reset starts looking for a new answer.
func (s *statusParser) reset() {
	s.state, s.line = sniffLine, s.line[:0]
}

// feed parses bytes read and records the final status line once it is complete.
func (s *statusParser) feed(p []byte) {
	for _, c := range p {
		switch s.state {
		case sniffDone:
			return
		case sniffLine:
			s.lineByte(c)
		case sniffBlock:
			s.blockByte(c)
		}
	}
}

// lineByte takes one byte of a status line.
func (s *statusParser) lineByte(c byte) {
	if c != '\n' {
		if len(s.line) < maxLine {
			s.line = append(s.line, c)
			if !couldBeStatusLine(s.line) {
				s.state = sniffDone
			}
		}
		return
	}
	status, ok, final := statusLine(append(s.line, c))
	switch {
	case !ok:
		s.state = sniffDone
	case final:
		s.onFinal(status)
		s.state = sniffDone
	case status == http.StatusSwitchingProtocols:
		// 101 is informational too, and what follows it on the connection
		// is no longer HTTP: no answer is read after it.
		s.state = sniffDone
	default:
		// An informational answer: skip its header block, then look again.
		s.state, s.blank = sniffBlock, true
	}
}

// blockByte takes one byte of an interim answer's header block, which ends at
// the first empty line.
func (s *statusParser) blockByte(c byte) {
	switch c {
	case '\n':
		if s.blank {
			s.reset()
		}
		s.blank = true
	case '\r':
	default:
		s.blank = false
	}
}

// statusLine parses a complete "HTTP/x.y NNN ..." line at the start of head.
// ok is false while the line is incomplete or is not a status line; final is
// false for every informational (1xx) answer, 101 included.
func statusLine(head []byte) (status int, ok, final bool) {
	if !bytes.HasPrefix(head, []byte("HTTP/")) {
		return 0, false, false
	}
	eol := bytes.IndexByte(head, '\n')
	if eol < 0 {
		return 0, false, false
	}
	line := bytes.TrimRight(head[:eol], "\r")
	// "HTTP/1.1 200" at least: a version, a space, three digits.
	sp := bytes.IndexByte(line, ' ')
	if sp < 0 || len(line) < sp+4 {
		return 0, false, false
	}
	code, err := strconv.Atoi(string(line[sp+1 : sp+4]))
	if err != nil || code < 100 || code > 999 || (len(line) > sp+4 && line[sp+4] != ' ') {
		return 0, false, false
	}
	return code, true, finalStatus(code)
}

// finalStatus is whether status is a final answer: informational (1xx)
// answers, 101 Switching Protocols included (RFC 9110 15.2), are not.
func finalStatus(status int) bool {
	return status >= http.StatusOK
}

// couldBeStatusLine is whether head, still incomplete, may yet become a status line.
func couldBeStatusLine(head []byte) bool {
	const prefix = "HTTP/"
	n := min(len(head), len(prefix))
	return string(head[:n]) == prefix[:n]
}
