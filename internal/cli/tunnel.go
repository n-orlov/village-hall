package cli

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// tlsDialer dials the TLS connection of an https request, straight to the
// server or through the proxy the request carries (tunnelKey): an HTTP CONNECT
// proxy (http or https) or a SOCKS5 one, as http.Transport would. Doing it here
// rather than in the transport is what lets answerSeen read the answers inside
// the TLS. A proxy's refusal to open the tunnel is an answer that came, and is
// noted as one.
type tlsDialer struct {
	dial dialFunc
	tr   *http.Transport
	seen *answerSeen
}

func (d *tlsDialer) dialTLS(ctx context.Context, network, addr string) (net.Conn, error) {
	conn, err := d.route(ctx, network, addr)
	if err != nil {
		return nil, err
	}
	return d.secure(ctx, conn, addr)
}

// route is a plain connection to addr, through the request's proxy if it has one.
func (d *tlsDialer) route(ctx context.Context, network, addr string) (net.Conn, error) {
	p, _ := ctx.Value(tunnelKey{}).(*url.URL)
	if p == nil {
		return d.dial(ctx, network, addr)
	}
	switch p.Scheme {
	case "http", "https":
		return d.connect(ctx, network, p, addr)
	case "socks5", "socks5h":
		return d.socks(ctx, network, p, addr)
	}
	return nil, fmt.Errorf("proxy %s: unsupported scheme %q", p.Redacted(), p.Scheme)
}

// secure runs the TLS handshake for addr over conn, closing conn if it fails.
func (d *tlsDialer) secure(ctx context.Context, conn net.Conn, addr string) (net.Conn, error) {
	cfg := &tls.Config{}
	if d.tr.TLSClientConfig != nil {
		cfg = d.tr.TLSClientConfig.Clone()
	}
	if cfg.ServerName == "" {
		cfg.ServerName = hostOf(addr)
	}
	if d.tr.TLSHandshakeTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, d.tr.TLSHandshakeTimeout)
		defer cancel()
	}
	secured := tls.Client(conn, cfg)
	if err := secured.HandshakeContext(ctx); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return secured, nil
}

// hostOf is the host of a host:port address, the address itself when it has no port.
func hostOf(addr string) string {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	return host
}

// proxyAddr is the host:port a proxy URL is dialled at, its scheme's port when it names none.
func proxyAddr(p *url.URL) string {
	if port := p.Port(); port != "" {
		return net.JoinHostPort(p.Hostname(), port)
	}
	port := map[string]string{"http": "80", "https": "443", "socks5": "1080", "socks5h": "1080"}[p.Scheme]
	return net.JoinHostPort(p.Hostname(), port)
}

// bounded runs f on conn, which it unblocks once ctx is done.
func bounded(ctx context.Context, conn net.Conn, f func() error) error {
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Unix(1, 0)) })
	err := f()
	if !stop() {
		return errors.Join(ctx.Err(), err)
	}
	return err
}

// connect opens a tunnel to addr through an HTTP CONNECT proxy.
func (d *tlsDialer) connect(ctx context.Context, network string, p *url.URL, addr string) (net.Conn, error) {
	conn, err := d.dial(ctx, network, proxyAddr(p))
	if err != nil {
		return nil, err
	}
	if p.Scheme == "https" {
		if conn, err = d.secure(ctx, conn, proxyAddr(p)); err != nil {
			return nil, err
		}
	}
	if err := bounded(ctx, conn, func() error { return d.tunnel(ctx, conn, p, addr) }); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("proxy %s: %w", p.Redacted(), err)
	}
	return conn, nil
}

// tunnelOpened reports whether a CONNECT answer of status opened the tunnel:
// any 2xx does (RFC 9110 9.3.6), every other final status refuses it.
func tunnelOpened(status int) bool {
	return status >= http.StatusOK && status < http.StatusMultipleChoices
}

// tunnel sends CONNECT addr on conn and reads the proxy's answer: a 2xx opens it.
func (d *tlsDialer) tunnel(ctx context.Context, conn net.Conn, p *url.URL, addr string) error {
	req, err := d.connectRequest(ctx, p, addr)
	if err != nil {
		return err
	}
	if err := req.Write(conn); err != nil {
		return err
	}
	tap := &statusTap{r: conn}
	tap.p.onFinal = func(status int) { tap.status = status }
	br := bufio.NewReader(tap)
	// The body of an answer to CONNECT is never read: on a 2xx it is the
	// tunnel itself, and a refused tunnel's connection is closed instead.
	resp, err := readTunnelAnswer(br, req) //nolint:bodyclose // the body is the tunnel; the connection is closed or handed on instead
	// A refusal is an answer that came, whatever the rest of it looked like:
	// the status is read off the bytes, so it counts even when the framing
	// after it is rejected. An opened tunnel (any 2xx, RFC 9110 9.3.6) is
	// not an answer to the request, and an informational answer (1xx, 101
	// included) is not final: a 101 refuses the tunnel and is not noted.
	if tap.status != 0 && !tunnelOpened(tap.status) {
		d.seen.note(tap.status)
	}
	if err != nil {
		return err
	}
	if cb := d.tr.OnProxyConnectResponse; cb != nil {
		if err := cb(ctx, p, req, resp); err != nil {
			return err
		}
	}
	if !tunnelOpened(resp.StatusCode) {
		return errors.New("the tunnel was refused: " + resp.Status)
	}
	if br.Buffered() > 0 {
		return errors.New("the proxy sent data before the tunnel was used")
	}
	return nil
}

// statusTap is a reader that finds the status of the final answer in the
// bytes read through it.
type statusTap struct {
	r io.Reader
	p statusParser
	// status is the final answer's status, 0 until one has been read.
	status int
}

func (t *statusTap) Read(b []byte) (int, error) {
	n, err := t.r.Read(b)
	t.p.feed(b[:n])
	return n, err
}

// readTunnelAnswer reads the proxy's final answer to req, past any
// informational (1xx, but 101) ones.
func readTunnelAnswer(br *bufio.Reader, req *http.Request) (*http.Response, error) {
	for {
		resp, err := http.ReadResponse(br, req)
		if err != nil || resp.StatusCode >= http.StatusOK || resp.StatusCode == http.StatusSwitchingProtocols {
			return resp, err
		}
	}
}

// connectRequest is the CONNECT request for addr, with the transport's proxy
// headers and the proxy URL's credentials.
func (d *tlsDialer) connectRequest(ctx context.Context, p *url.URL, addr string) (*http.Request, error) {
	hdr := d.tr.ProxyConnectHeader
	if get := d.tr.GetProxyConnectHeader; get != nil {
		var err error
		if hdr, err = get(ctx, p, addr); err != nil {
			return nil, err
		}
	}
	hdr = hdr.Clone()
	if hdr == nil {
		hdr = http.Header{}
	}
	if u := p.User; u != nil {
		pw, _ := u.Password()
		hdr.Set("Proxy-Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(u.Username()+":"+pw)))
	}
	return &http.Request{Method: http.MethodConnect, URL: &url.URL{Opaque: addr}, Host: addr, Header: hdr}, nil
}

// socks opens a connection to addr through a SOCKS5 proxy.
func (d *tlsDialer) socks(ctx context.Context, network string, p *url.URL, addr string) (net.Conn, error) {
	conn, err := d.dial(ctx, network, proxyAddr(p))
	if err != nil {
		return nil, err
	}
	if err := bounded(ctx, conn, func() error { return socksHandshake(conn, p.User, addr) }); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("socks proxy %s: %w", p.Redacted(), err)
	}
	return conn, nil
}

// socksHandshake asks a SOCKS5 server (RFC 1928) on rw to connect to addr,
// with the username and password of user (RFC 1929) when there is one.
func socksHandshake(rw io.ReadWriter, user *url.Userinfo, addr string) error {
	connect, err := socksConnectRequest(addr)
	if err != nil {
		return err
	}
	if err := socksAuth(rw, user); err != nil {
		return err
	}
	if _, err := rw.Write(connect); err != nil {
		return err
	}
	return socksReply(rw)
}

// socksAuth offers no authentication, and username/password when user is set,
// and runs the method the server picks.
func socksAuth(rw io.ReadWriter, user *url.Userinfo) error {
	offer := []byte{5, 1, 0}
	if user != nil {
		offer = []byte{5, 2, 0, 2}
	}
	reply, err := exchange(rw, offer, 2)
	if err != nil {
		return err
	}
	switch {
	case reply[0] != 5:
		return fmt.Errorf("not a SOCKS5 server (version %d)", reply[0])
	case reply[1] == 0:
		return nil
	case reply[1] == 2 && user != nil:
		return socksLogin(rw, user)
	}
	return fmt.Errorf("no acceptable authentication method (%d)", reply[1])
}

// socksLogin sends user's name and password and reads the verdict.
func socksLogin(rw io.ReadWriter, user *url.Userinfo) error {
	pw, _ := user.Password()
	msg, okName := lenPrefixed([]byte{1}, user.Username())
	msg, okPassword := lenPrefixed(msg, pw)
	if !okName || !okPassword {
		return errors.New("the username or password is longer than 255 bytes")
	}
	reply, err := exchange(rw, msg, 2)
	if err != nil {
		return err
	}
	if reply[1] != 0 {
		return errors.New("the username or password was refused")
	}
	return nil
}

// lenPrefixed is b with s appended after its length byte; false, with b
// unchanged, when s is longer than 255 bytes.
func lenPrefixed(b []byte, s string) ([]byte, bool) {
	n := len(s)
	if n > math.MaxUint8 {
		return b, false
	}
	return append(append(b, uint8(n)), s...), true
}

// socksConnectRequest is the CONNECT request for a host:port address.
func socksConnectRequest(addr string) ([]byte, error) {
	host, portText, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 0 || port > math.MaxUint16 {
		return nil, fmt.Errorf("bad port %q", portText)
	}
	req := []byte{5, 1, 0}
	ip := net.ParseIP(host)
	switch {
	case ip.To4() != nil:
		req = append(append(req, 1), ip.To4()...)
	case ip != nil:
		req = append(append(req, 4), ip.To16()...)
	default:
		var ok bool
		if req, ok = lenPrefixed(append(req, 3), host); !ok {
			return nil, fmt.Errorf("host name %q is longer than 255 bytes", host)
		}
	}
	return binary.BigEndian.AppendUint16(req, uint16(port)), nil
}

// socksReply reads the server's answer to a CONNECT: success, then the bound address.
func socksReply(r io.Reader) error {
	head := make([]byte, 4)
	if _, err := io.ReadFull(r, head); err != nil {
		return err
	}
	if head[0] != 5 {
		return fmt.Errorf("not a SOCKS5 server (version %d)", head[0])
	}
	if head[1] != 0 {
		return fmt.Errorf("the connection was refused (reply %d)", head[1])
	}
	size, err := socksAddrSize(r, head[3])
	if err != nil {
		return err
	}
	_, err = io.ReadFull(r, make([]byte, size+2))
	return err
}

// socksAddrSize is how many address bytes follow an address of type atyp.
func socksAddrSize(r io.Reader, atyp byte) (int, error) {
	switch atyp {
	case 1:
		return net.IPv4len, nil
	case 4:
		return net.IPv6len, nil
	case 3:
		n := make([]byte, 1)
		_, err := io.ReadFull(r, n)
		return int(n[0]), err
	}
	return 0, fmt.Errorf("unknown address type %d", atyp)
}

// exchange writes msg to rw and reads an answer of n bytes.
func exchange(rw io.ReadWriter, msg []byte, n int) ([]byte, error) {
	if _, err := rw.Write(msg); err != nil {
		return nil, err
	}
	reply := make([]byte, n)
	_, err := io.ReadFull(rw, reply)
	return reply, err
}
