package cli

import (
	"bytes"
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"strconv"
	"sync"
)

// answerSeen is a transport that remembers the status of the last answer that
// came for a request. Two things feed it: the responses its base transport
// returns (redirects included), and, when the base is a plain *http.Transport
// (or nil), the status line read off the connection itself, which is all that
// is left of an answer whose framing the transport rejects (a bad
// Content-Length, a bad chunk size, a malformed header) before it hands a
// response back.
type answerSeen struct {
	base http.RoundTripper
	// status is the last answer's status, read through last once requests may
	// still be running.
	status int
	mu     sync.Mutex
	// owned is the transport answerSeen cloned for its request, closed after it.
	owned *http.Transport
}

// newAnswerSeen wraps base for one request to a URL of the given scheme. A nil
// base is the default transport; a *http.Transport is cloned so that its
// connections can be read for the status line (an http URL, or an https URL
// dialled directly: through a proxy the connection carries the proxy's own
// answers, and a TLS tunnel's bytes are not readable, so those keep to the
// responses the transport returns). Any other RoundTripper is used as it is.
func newAnswerSeen(base http.RoundTripper, scheme string) *answerSeen {
	a := &answerSeen{base: base}
	var tr *http.Transport
	switch b := base.(type) {
	case nil:
		tr, _ = http.DefaultTransport.(*http.Transport)
	case *http.Transport:
		tr = b
	}
	if tr == nil {
		return a
	}
	tr = tr.Clone()
	dial := tr.DialContext
	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	}
	switch scheme {
	case "http":
		tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			conn, err := dial(ctx, network, addr)
			if err != nil {
				return nil, err
			}
			return &sniffConn{Conn: conn, seen: a}, nil
		}
	case "https":
		if tr.DialTLSContext != nil {
			return a
		}
		cfg := tr.TLSClientConfig
		tr.DialTLSContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			conn, err := dial(ctx, network, addr)
			if err != nil {
				return nil, err
			}
			host, _, splitErr := net.SplitHostPort(addr)
			if splitErr != nil {
				host = addr
			}
			var c *tls.Config
			if cfg != nil {
				c = cfg.Clone()
			} else {
				c = &tls.Config{}
			}
			if c.ServerName == "" {
				c.ServerName = host
			}
			secured := tls.Client(conn, c)
			if err := secured.HandshakeContext(ctx); err != nil {
				_ = conn.Close()
				return nil, err
			}
			return &sniffConn{Conn: secured, seen: a}, nil
		}
		// A custom TLS dialer turns HTTP/2 off; the CLI speaks HTTP/1.1.
		tr.ForceAttemptHTTP2 = false
	default:
		return a
	}
	a.base, a.owned = tr, tr
	return a
}

func (a *answerSeen) RoundTrip(req *http.Request) (*http.Response, error) {
	base := a.base
	if base == nil {
		base = http.DefaultTransport
	}
	resp, err := base.RoundTrip(req)
	if resp != nil {
		a.note(resp.StatusCode)
	}
	return resp, err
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
// transport reads it. Bytes are parsed as they stream past and only the start
// of a status line is kept, so an informational (1xx) answer's header block is
// skipped whatever its size, and the final answer's status is found however
// many interim answers came first. A request written once the previous answer
// was found starts a new one; a write while an answer is still being parsed
// (a request body sent after a 100 Continue) does not.
type sniffConn struct {
	net.Conn
	seen *answerSeen
	mu   sync.Mutex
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

func (s *sniffConn) Write(p []byte) (int, error) {
	s.mu.Lock()
	if s.state == sniffDone {
		s.state, s.line = sniffLine, s.line[:0]
	}
	s.mu.Unlock()
	return s.Conn.Write(p)
}

func (s *sniffConn) Read(p []byte) (int, error) {
	n, err := s.Conn.Read(p)
	if n > 0 {
		s.mu.Lock()
		s.feed(p[:n])
		s.mu.Unlock()
	}
	return n, err
}

// feed parses bytes read and records the final status line once it is complete.
func (s *sniffConn) feed(p []byte) {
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
func (s *sniffConn) lineByte(c byte) {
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
		s.seen.note(status)
		s.state = sniffDone
	default:
		// An informational answer: skip its header block, then look again.
		s.state, s.blank = sniffBlock, true
	}
}

// blockByte takes one byte of an interim answer's header block, which ends at
// the first empty line.
func (s *sniffConn) blockByte(c byte) {
	switch c {
	case '\n':
		if s.blank {
			s.state, s.line = sniffLine, s.line[:0]
		}
		s.blank = true
	case '\r':
	default:
		s.blank = false
	}
}

// statusLine parses a complete "HTTP/x.y NNN ..." line at the start of head.
// ok is false while the line is incomplete or is not a status line; final is
// false for a 1xx answer other than 101, whose header block follows.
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
	final = code >= 200 || code == http.StatusSwitchingProtocols
	return code, true, final
}

// couldBeStatusLine is whether head, still incomplete, may yet become a status line.
func couldBeStatusLine(head []byte) bool {
	const prefix = "HTTP/"
	n := min(len(head), len(prefix))
	return string(head[:n]) == prefix[:n]
}
