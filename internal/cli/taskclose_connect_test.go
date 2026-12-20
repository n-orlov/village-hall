package cli

import (
	"bufio"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

const (
	// proxyTunnel, proxyEOF and proxySilent are script entries of a
	// connectProxy besides a raw reply: open a tunnel to the target, answer
	// 200 and then hang up before any TLS, and read the CONNECT and hang up
	// without a word.
	proxyTunnel = "tunnel"
	proxyEOF    = "eof"
	proxySilent = "silent"

	refused407    = "HTTP/1.1 407 Proxy Authentication Required\r\nContent-Length: 0\r\n\r\n"
	refused407NaN = "HTTP/1.1 407 Proxy Authentication Required\r\nContent-Length: NaN\r\n\r\n"
	refused407Hdr = "HTTP/1.1 407 Proxy Authentication Required\r\nnot a header\r\n\r\n"
	refused407Two = "HTTP/1.1 407 Proxy Authentication Required\r\nContent-Length: 1\r\nContent-Length: 2\r\n\r\n"
	refused502    = "HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\n\r\n"
	hints103      = "HTTP/1.1 103 Early Hints\r\nLink: </x>\r\n\r\n"
	hintsThen407  = hints103 + refused407
	hintsThenNaN  = hints103 + refused407NaN
	hintsThen200  = hints103 + "HTTP/1.1 200 OK\r\n\r\n"
	refused504    = "HTTP/1.1 504 Gateway Timeout\r\nContent-Length: 0\r\n\r\n"
	refused300    = "HTTP/1.1 300 Multiple Choices\r\nContent-Length: 0\r\n\r\n"
	refused101    = "HTTP/1.1 101 Switching Protocols\r\n\r\n"
	opened204     = "HTTP/1.1 204 No Content\r\n\r\n"
	opened206     = "HTTP/1.1 206 Partial Content\r\n\r\n"
	opened299     = "HTTP/1.1 299 Whatever\r\n\r\n"
	opened204NaN  = "HTTP/1.1 204 No Content\r\nContent-Length: NaN\r\n\r\n"
)

// proxyEOFWith and proxyTunnelWith are proxyEOF and proxyTunnel answered
// with reply in place of the 200.
func proxyEOFWith(reply string) string    { return proxyEOF + ":" + reply }
func proxyTunnelWith(reply string) string { return proxyTunnel + ":" + reply }

// connectProxy is an HTTP CONNECT proxy whose n-th connection is answered as
// the n-th entry of its script says; every connection after the script is
// tunnelled.
type connectProxy struct {
	mu     sync.Mutex
	script []string
	conns  int
}

func newConnectProxy(t *testing.T, script []string) (*connectProxy, *url.URL) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &connectProxy{script: script}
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
	return p, &url.URL{Scheme: "http", Host: ln.Addr().String()}
}

func (p *connectProxy) serve(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	br := bufio.NewReader(conn)
	req, err := http.ReadRequest(br)
	if err != nil || req.Method != http.MethodConnect {
		return
	}
	p.mu.Lock()
	step := proxyTunnel
	if p.conns < len(p.script) {
		step = p.script[p.conns]
	}
	p.conns++
	p.mu.Unlock()
	kind, reply, custom := strings.Cut(step, ":")
	if !custom || (kind != proxyEOF && kind != proxyTunnel) {
		kind, reply = step, "HTTP/1.1 200 Connection established\r\n\r\n"
	}
	switch kind {
	case proxySilent:
		return
	case proxyEOF:
		_, _ = conn.Write([]byte(reply))
		return
	case proxyTunnel:
		_, _ = conn.Write([]byte(reply))
		up, err := net.Dial("tcp", req.Host)
		if err != nil {
			return
		}
		defer func() { _ = up.Close() }()
		go func() { _, _ = io.Copy(up, br); _ = up.Close() }()
		_, _ = io.Copy(conn, up)
		return
	}
	_, _ = conn.Write([]byte(step))
}

// TestSeveralCloseJSONStatusIsTheLastFinalAnswerThroughAConnectProxy pins
// SPEC 8.3: the status of a ref is the last final answer to its close over
// both attempts, a proxy's refusal of the tunnel being one even when the
// framing of the refusal is rejected, and an informational reply, a tunnel
// opened by any 2xx that nobody answered on or no reply at all being none; the retry's
// answer replaces the first's, and an unanswered retry keeps it.
func TestSeveralCloseJSONStatusIsTheLastFinalAnswerThroughAConnectProxy(t *testing.T) {
	cases := []struct {
		name   string
		script []string
		steps  []string // what the target says on a tunnelled attempt of aa-1
		status float64
	}{
		{"refusal", []string{refused407, refused407}, nil, 407},
		{"refusal, framing rejected by a bad Content-Length", []string{refused407NaN, refused407NaN}, nil, 407},
		{"refusal, framing rejected by a malformed header", []string{refused407Hdr, refused407Hdr}, nil, 407},
		{"refusal, framing rejected by two Content-Lengths", []string{refused407Two, refused407Two}, nil, 407},
		{"framing-rejected refusal, retry unanswered", []string{refused407NaN, proxySilent}, nil, 407},
		{"framing-rejected refusal, retry opens a tunnel and nobody answers", []string{refused407NaN, proxyEOF}, nil, 407},
		{"framing-rejected refusal, retry only informational", []string{refused407NaN, hints103}, nil, 407},
		{"answer through a tunnel, then a framing-rejected refusal", []string{proxyTunnel, refused407NaN}, []string{unavail}, 407},
		{"answer through a tunnel, retry refused with another status", []string{proxyTunnel, refused502}, []string{unavail}, 502},
		{"refusal, then an answer through the tunnel on the retry", []string{refused407, proxyTunnel}, []string{badLength}, 200},
		{"answer through a tunnel, retry unanswered", []string{proxyTunnel, proxySilent}, []string{unavail}, 503},
		{"answer through a tunnel, retry opens a tunnel and nobody answers", []string{proxyTunnel, proxyEOF}, []string{unavail}, 503},
		{"answer through a tunnel, retry only informational", []string{proxyTunnel, hints103}, []string{unavail}, 503},
		{"refusal, retry unanswered", []string{refused502, proxySilent}, nil, 502},
		{"opened tunnel, nobody answers, either time", []string{proxyEOF, proxyEOF}, nil, 0},
		{"informational only, either time", []string{hints103, hints103}, nil, 0},
		{"informational then a final answer", []string{hintsThen407, hintsThen407}, nil, 407},
		{"informational then a framing-rejected refusal", []string{hintsThenNaN, hintsThenNaN}, nil, 407},
		{"informational then an opened tunnel nobody answers", []string{hintsThen200, hintsThen200}, nil, 0},
		{"informational only, then a refusal", []string{hints103, refused407NaN}, nil, 407},
		{"refusal, then informational only", []string{refused407, hints103}, nil, 407},
		{"nothing at all, either time", []string{proxySilent, proxySilent}, nil, 0},
		{"nothing, then an opened tunnel nobody answers", []string{proxySilent, proxyEOF}, nil, 0},
		// Any 2xx to CONNECT opens the tunnel (RFC 9110 9.3.6): it is never an answer to the close.
		{"204 tunnel nobody answers, retry unanswered", []string{proxyEOFWith(opened204), proxySilent}, nil, 0},
		{"refusal, retry opens a 204 tunnel nobody answers", []string{refused504, proxyEOFWith(opened204)}, nil, 504},
		{"206 tunnel nobody answers, either time", []string{proxyEOFWith(opened206), proxyEOFWith(opened206)}, nil, 0},
		{"refusal, retry opens a 299 tunnel nobody answers", []string{refused407, proxyEOFWith(opened299)}, nil, 407},
		{"framing-rejected 204, retry unanswered", []string{opened204NaN, proxySilent}, nil, 0},
		{"informational then a 204 tunnel nobody answers", []string{hints103 + opened204, hints103 + opened204}, nil, 0},
		{"answer through a 204 tunnel, retry unanswered", []string{proxyTunnelWith(opened204), proxySilent}, []string{unavail}, 503},
		{"refusal, then an answer through a 206 tunnel", []string{refused502, proxyTunnelWith(opened206)}, []string{badLength}, 200},
		{"answer through a 299 tunnel, retry opens a 204 tunnel nobody answers", []string{proxyTunnelWith(opened299), proxyEOFWith(opened204)}, []string{unavail}, 503},
		// 300 is not 2xx: it refuses the tunnel and is the answer.
		{"300 refusal, retry unanswered", []string{refused300, proxySilent}, nil, 300},
		// 101 refuses the tunnel too, but it is informational: never the answer.
		{"101, retry opens a 204 tunnel nobody answers", []string{refused101, proxyEOFWith(opened204)}, nil, 0},
		{"101, either time", []string{refused101, refused101}, nil, 0},
		{"refusal, retry answered 101", []string{refused407, refused101}, nil, 407},
		{"informational then 101, then a refusal", []string{hints103 + refused101, refused502}, nil, 502},
		{"answer through a tunnel, retry answered 101", []string{proxyTunnel, refused101}, []string{unavail}, 503},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			noRetryPause(t)
			target := newScriptServer(t, true, map[string][]string{"aa-1": tc.steps})
			_, proxyURL := newConnectProxy(t, tc.script)
			useTransport(t, proxyURL)
			checkFirstEntry(t, target.srv.URL, tc.status)
		})
	}
}

// TestSingleRefCloseKeepsTheClientTransportOnAnHTTP2OnlyServer pins that a
// close of one ref (or of several that fold to one) goes out through the
// transport the client is given, not through the status-reading one of the
// several-ref close: against a server that speaks HTTP/2 only it makes one
// POST over HTTP/2, prints the single-ref text or JSON and exits 0.
func TestSingleRefCloseKeepsTheClientTransportOnAnHTTP2OnlyServer(t *testing.T) {
	var mu sync.Mutex
	var protos []int
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		protos = append(protos, r.ProtoMajor)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(taskJSON(2)))
	}))
	srv.EnableHTTP2 = true
	srv.TLS = &tls.Config{NextProtos: []string{"h2"}}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	tr := &http.Transport{TLSClientConfig: trustTest(t), ForceAttemptHTTP2: true}
	tr.TLSClientConfig.NextProtos = []string{"h2"}
	old := baseTransport
	baseTransport = tr
	t.Cleanup(func() { baseTransport = old; tr.CloseIdleConnections() })

	for _, args := range [][]string{{"aa-1"}, {"aa-1", "--json"}, {"aa-1", "AA-1"}, {"AA-1", "aa-1", "--json"}} {
		mu.Lock()
		protos = nil
		mu.Unlock()
		code, out, errs := runEnv(boardEnv(srv.URL), append([]string{"task", "close"}, args...)...)
		mu.Lock()
		got := append([]int(nil), protos...)
		mu.Unlock()
		if code != ExitOK || errs != "" || out == "" || len(got) != 1 || got[0] != 2 {
			t.Errorf("%v: exit %d, stdout %q, stderr %q, POSTs over HTTP/%v; want exit 0, one POST over HTTP/2", args, code, out, errs, got)
		}
	}
}
