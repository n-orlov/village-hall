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
// transport reads it. A request written on the connection starts a new answer;
// informational (1xx) answers are skipped for the final one.
type sniffConn struct {
	net.Conn
	seen *answerSeen
	mu   sync.Mutex
	head []byte
	done bool
}

// maxHead bounds the bytes kept while looking for a status line.
const maxHead = 8 << 10

func (s *sniffConn) Write(p []byte) (int, error) {
	s.mu.Lock()
	s.head, s.done = s.head[:0], false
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

// feed adds bytes read and records the final status line once it is complete.
func (s *sniffConn) feed(p []byte) {
	if s.done {
		return
	}
	if room := maxHead - len(s.head); len(p) > room {
		p = p[:room]
	}
	s.head = append(s.head, p...)
	for {
		status, rest, ok, final := statusLine(s.head)
		if !ok {
			s.done = len(s.head) >= maxHead || !couldBeStatusLine(s.head)
			return
		}
		if final {
			s.seen.note(status)
			s.done = true
			return
		}
		// An informational answer: skip its header block, then look again.
		after, complete := skipHeaderBlock(rest)
		if !complete {
			return
		}
		s.head = append(s.head[:0], after...)
	}
}

// statusLine parses a complete "HTTP/x.y NNN ..." line at the start of head.
// ok is false while the line is incomplete or is not a status line; final is
// false for a 1xx answer other than 101, whose block is in rest.
func statusLine(head []byte) (status int, rest []byte, ok, final bool) {
	if !bytes.HasPrefix(head, []byte("HTTP/")) {
		return 0, nil, false, false
	}
	eol := bytes.IndexByte(head, '\n')
	if eol < 0 {
		return 0, nil, false, false
	}
	line := bytes.TrimRight(head[:eol], "\r")
	// "HTTP/1.1 200" at least: a version, a space, three digits.
	sp := bytes.IndexByte(line, ' ')
	if sp < 0 || len(line) < sp+4 {
		return 0, nil, false, false
	}
	code, err := strconv.Atoi(string(line[sp+1 : sp+4]))
	if err != nil || code < 100 || code > 999 || (len(line) > sp+4 && line[sp+4] != ' ') {
		return 0, nil, false, false
	}
	final = code >= 200 || code == http.StatusSwitchingProtocols
	return code, head[eol+1:], true, final
}

// couldBeStatusLine is whether head, still incomplete, may yet become a status line.
func couldBeStatusLine(head []byte) bool {
	const prefix = "HTTP/"
	n := min(len(head), len(prefix))
	return string(head[:n]) == prefix[:n]
}

// skipHeaderBlock is what follows the header lines at the start of b, which
// end at the first empty line; complete is false while that line has not come.
func skipHeaderBlock(b []byte) (after []byte, complete bool) {
	for {
		eol := bytes.IndexByte(b, '\n')
		if eol < 0 {
			return nil, false
		}
		empty := len(bytes.TrimRight(b[:eol], "\r")) == 0
		b = b[eol+1:]
		if empty {
			return b, true
		}
	}
}
