package cli

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/n-orlov/village-hall/internal/envvar"
)

// ExitAuth is the exit code of a refused or missing key (SPEC §8.1).
const ExitAuth = 5

// requestTimeout bounds one request to the server.
const requestTimeout = 30 * time.Second

// Host facts the fallback identity reads. Tests replace them.
var (
	hostnameFn = os.Hostname
	ppidFn     = os.Getppid
	getwdFn    = os.Getwd
)

// identity is who the CLI acts as: a handle and the way back to it.
type identity struct {
	Actor   string
	WayBack string
}

// resolveIdentity reads VH_ACTOR and VH_WAY_BACK. With no VH_ACTOR it
// falls back to agent:<hostname>:<ppid> (SPEC §9), which never reads a
// tool-specific variable.
func resolveIdentity(env Env) identity {
	id := identity{Actor: envvar.Actor.Get(env), WayBack: envvar.WayBack.Get(env)}
	if id.Actor != "" {
		return id
	}
	host, err := hostnameFn()
	if err != nil || host == "" {
		host = "unknown"
	}
	ppid := ppidFn()
	id.Actor = "agent:" + host + ":" + strconv.Itoa(ppid)
	if id.WayBack == "" {
		cwd, err := getwdFn()
		if err != nil {
			cwd = "unknown"
		}
		id.WayBack = fmt.Sprintf("pid %d on %s, cwd %s", ppid, host, cwd)
	}
	return id
}

// apiError is an answer the server gave that is not a success: a problem
// document, or a bare status.
type apiError struct {
	Status int
	Detail string
	Next   string
	// ExpiredAt is the `expired_at` of the 410 of an expired lease, when sent.
	ExpiredAt string
	// Exit, when not zero, is the exit code this error ends the command with
	// instead of the one its status maps to.
	Exit int
	// Served is the `next` the server's problem document carried, kept when
	// the CLI words Next itself, so a command that shows the server's own
	// guidance (vh task move, SPEC §8.3) still has it.
	Served string
}

func (e *apiError) Error() string {
	if e.Next == "" {
		return e.Detail
	}
	return e.Detail + " → " + e.Next
}

// exitCode maps the status to the exit codes of SPEC §8.1.
func (e *apiError) exitCode() int {
	if e.Exit != 0 {
		return e.Exit
	}
	switch e.Status {
	case http.StatusUnauthorized:
		return ExitAuth
	case http.StatusNotFound:
		return ExitNotFound
	default:
		return ExitError
	}
}

// hintError is a failure no answer of the server came with (no server named,
// none reached): the detail, and the next action the CLI suggests for it.
type hintError struct {
	Detail string
	Next   string
}

func (e *hintError) Error() string { return e.Detail + " → " + e.Next }

// authNext is what an agent does about a key the server refused (SPEC §8.1).
const authNext = "check VH_API_KEY (vh admin keys list shows which keys are active)"

// withNext replaces the suggested next action of an apiError with the given
// status by a command the CLI knows to be the right one: the server's own
// `next` names an HTTP call, the CLI names the command. Any other error stays.
func withNext(err error, status int, next string) error {
	var ae *apiError
	if errors.As(err, &ae) && ae.Status == status {
		return &apiError{Status: ae.Status, Detail: ae.Detail, Next: next, Served: ae.Served}
	}
	return err
}

// problem is the part of an RFC 9457 document the CLI prints.
type problem struct {
	Title  string `json:"title"`
	Detail string `json:"detail"`
	Next   string `json:"next"`
	// ExpiredAt is carried by the 410 of a lease that ran out.
	ExpiredAt string `json:"expired_at"`
}

// newAPIError reads the body of a non-2xx answer.
func newAPIError(status int, body []byte) *apiError {
	var p problem
	_ = json.Unmarshal(body, &p)
	detail := p.Detail
	if detail == "" {
		detail = p.Title
	}
	if detail == "" {
		detail = "server answered " + strconv.Itoa(status)
	}
	return &apiError{Status: status, Detail: detail, Next: p.Next, ExpiredAt: p.ExpiredAt, Served: p.Next}
}

// client calls the board API as one environment and one actor.
type client struct {
	base string
	key  string
	id   identity
	http *http.Client
	// onBehalf, when not empty, is sent as Board-On-Behalf-Of: the actor a
	// write is made for.
	onBehalf string
	// observe makes finish read the status of every answer off the
	// connections (answerSeen), for a caller that reports it (the several-ref
	// close). It is off for everything else, which keeps the transport as the
	// environment and baseTransport give it.
	observe bool
}

// newClient checks the environment: VH_API_KEY and VH_URL. The key comes
// from the environment only.
func newClient(env Env) (*client, error) {
	key := envvar.APIKey.Get(env)
	if key == "" {
		return nil, &apiError{Status: http.StatusUnauthorized, Detail: envvar.APIKey.Unset(), Next: "export " + envvar.APIKey.Name() + " (this environment's key)"}
	}
	base := strings.TrimRight(envvar.URL.Get(env), "/")
	if base == "" {
		return nil, &hintError{Detail: envvar.URL.Unset(), Next: "export " + envvar.URL.Name() + " (the address of the board server)"}
	}
	return &client{base: base, key: key, id: resolveIdentity(env), http: &http.Client{Timeout: requestTimeout, Transport: baseTransport}}, nil
}

// baseTransport is the transport requests go through, the default one when
// nil. Tests set it.
var baseTransport http.RoundTripper

// retryPause is how long a write waits before its one retry. Tests set it to zero.
var retryPause = 250 * time.Millisecond

// isWrite reports whether the method changes the board: every method but the
// two that only read.
func isWrite(method string) bool {
	return method != http.MethodGet && method != http.MethodHead
}

// retryable is the set of answers that mean the request may not have reached
// the handler, so sending it again with the same key is safe (SPEC §6.1).
func retryable(status int) bool {
	return status == http.StatusBadGateway || status == http.StatusServiceUnavailable || status == http.StatusGatewayTimeout
}

// do sends one request and decodes a 2xx JSON answer into out (when not nil).
// Every write carries a fresh random Idempotency-Key. A write that got no
// answer at all, or a 502, 503 or 504, is sent once more with the same key, so
// a dropped answer never makes the effect happen twice.
func (c *client) do(ctx context.Context, method, path string, query url.Values, in, out any) error {
	_, err := c.send(ctx, method, path, query, in, out)
	return err
}

// send is do that also returns the HTTP status of the last answer received,
// whatever its body and whether or not it is a success: the resend's when it
// was answered, else the first attempt's, and 0 when no answer came at all.
func (c *client) send(ctx context.Context, method, path string, query url.Values, in, out any) (int, error) {
	var raw []byte
	if in != nil {
		var err error
		if raw, err = json.Marshal(in); err != nil {
			return 0, err
		}
	}
	target := c.base + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}
	key := ""
	if isWrite(method) {
		key = rand.Text()
	}
	status, err := c.attempt(ctx, method, target, key, raw, out)
	if key == "" || !errors.Is(err, errRetry) || ctx.Err() != nil {
		return status, unretry(err)
	}
	time.Sleep(retryPause)
	again, err := c.attempt(ctx, method, target, key, raw, out)
	return lastAnswered(status, again), unretry(err)
}

// lastAnswered is the status of the last answer of a request sent twice: the
// second's when one came, else the first's (0 when neither was answered).
func lastAnswered(first, second int) int {
	if second != 0 {
		return second
	}
	return first
}

// errRetry marks the failure of an attempt after which a write may be sent again.
var errRetry = errors.New("retry")

// retryError carries the error to show when the retry is not made or fails too.
type retryError struct{ err error }

func (e *retryError) Error() string { return e.err.Error() }
func (e *retryError) Unwrap() []error {
	return []error{e.err, errRetry}
}

// unretry strips the retry marker.
func unretry(err error) error {
	var re *retryError
	if errors.As(err, &re) {
		return re.err
	}
	return err
}

// attempt sends the request once and returns the HTTP status of its answer, 0
// when none came.
func (c *client) attempt(ctx context.Context, method, target, key string, raw []byte, out any) (int, error) {
	var body io.Reader
	if raw != nil {
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return 0, &hintError{Detail: fmt.Sprintf("bad %s %q", envvar.URL.Name(), c.base), Next: "export " + envvar.URL.Name() + " (the address of the board server)"}
	}
	c.headers(req, raw != nil)
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	return c.finish(req, out)
}

func (c *client) headers(req *http.Request, hasBody bool) {
	req.Header.Set("Authorization", "Bearer "+c.key)
	req.Header.Set("Board-Actor", c.id.Actor)
	if c.id.WayBack != "" {
		req.Header.Set("Board-Actor-Way-Back", c.id.WayBack)
	}
	if c.onBehalf != "" {
		req.Header.Set("Board-On-Behalf-Of", c.onBehalf)
	}
	req.Header.Set("Accept", "application/json")
	if hasBody {
		req.Header.Set("Content-Type", "application/json")
	}
}

// finish sends req and returns the HTTP status of the last answer that came
// for it, 0 when none came. That is the status the transport saw, not only the
// one Do hands back: a redirect the client stops following (past its redirect
// limit, a Location it cannot parse, a target that does not answer) fails Do,
// and the redirect that came is still the answer received; so does an answer
// whose framing the transport rejects (answerSeen reads its status line off
// the connection). An informational answer (1xx, 101 included) is never the
// status. Only a client with observe set reads them: without it the status is
// the one Do hands back, and 0 when Do fails.
func (c *client) finish(req *http.Request, out any) (int, error) {
	seen := &answerSeen{}
	hc := c.http
	if c.observe {
		seen = newAnswerSeen(c.http.Transport)
		defer seen.close()
		cp := *c.http
		cp.Transport = seen
		hc = &cp
	}
	resp, err := hc.Do(req)
	if err != nil {
		return seen.last(), &retryError{&hintError{Detail: "server unreachable at " + c.base, Next: "check " + envvar.URL.Name() + " and that vh serve is running"}}
	}
	defer func() { _ = resp.Body.Close() }()
	status := resp.StatusCode
	if c.observe {
		// A 101 that Do hands back is informational, not the answer: the
		// status is the last final one that came (a redirect's), or 0.
		status = seen.last()
	}
	return status, decodeAnswer(resp, out)
}

// decodeAnswer reads an answer that came: a problem for a status outside 2xx
// (marked for a resend on a 502, 503 or 504), else the JSON body into out.
func decodeAnswer(resp *http.Response, out any) error {
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return fmt.Errorf("reading the server's answer: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		failure := withNext(newAPIError(resp.StatusCode, raw), http.StatusUnauthorized, authNext)
		if retryable(resp.StatusCode) {
			return &retryError{failure}
		}
		return failure
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("the server's answer is not the expected JSON: %w", err)
	}
	return nil
}

// report prints err as one stderr line and returns its exit code.
func report(stderr io.Writer, err error) int {
	_, _ = fmt.Fprintln(stderr, err.Error())
	var ae *apiError
	if errors.As(err, &ae) {
		return ae.exitCode()
	}
	return ExitError
}
