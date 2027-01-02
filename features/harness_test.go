package features

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/cucumber/godog"

	"github.com/n-orlov/village-hall/internal/oidc/oidctest"
	"github.com/n-orlov/village-hall/internal/testport"
	_ "modernc.org/sqlite" // the driver the schema-version step writes through
)

const usageLine = "usage: vh <serve|version|healthcheck|update|help|whoami|init|task|lease|start|new|finish|block|ping|catchup|now|milestone|check|events|ask|answer|note|notes|attention|admin>"

// dbLeg returns the database leg named by BOARD_DB_LEG.
func dbLeg() (string, error) {
	switch leg := strings.TrimSpace(os.Getenv("BOARD_DB_LEG")); leg {
	case "", "sqlite":
		return "sqlite", nil
	case "postgres":
		return "postgres", nil
	default:
		return "", fmt.Errorf("BOARD_DB_LEG=%q: want sqlite or postgres", leg)
	}
}

// featuresBuildTag is the build tag of the binary every scenario drives
// (boardBuildArgs).
const featuresBuildTag = "vhfeatures"

// boardPackage is the import path of the binary every scenario drives.
const boardPackage = "github.com/n-orlov/village-hall/cmd/vh"

// boardBuildArgs is the `go build` argument list for the black-box board
// binary. With a coverDir (the suite's GOCOVERDIR) the binary is built with
// -cover, and with a coverMode (the suite's BOARD_FEATURES_COVERMODE, the
// unit pass's mode) -covermode=<mode> too: `go tool covdata` cannot merge
// atomic counters (a -race unit pass) with a set-mode binary's. Neither set:
// the plain build. A mode without a coverDir is ignored. Every build carries
// -tags vhfeatures, which only swaps in internal/cli/pollsecond_features.go:
// the binary then reads BOARD_FEATURES_POLL_SECOND, so a scenario can make a
// --poll deadline pass in under a second, and is the shipped binary otherwise.
func boardBuildArgs(binary, coverDir, coverMode string) []string {
	args := []string{"build", "-tags", featuresBuildTag, "-o", binary}
	if coverDir != "" {
		args = append(args, "-cover")
		if coverMode != "" {
			args = append(args, "-covermode="+coverMode)
		}
	}
	return append(args, boardPackage)
}

// compileBoard builds the real board binary at bin, instrumented for coverage
// whenever GOCOVERDIR is supplied, the way the suite supplies it.
func compileBoard(bin string) ([]byte, error) {
	cmd := exec.Command("go", boardBuildArgs(bin, os.Getenv("GOCOVERDIR"), os.Getenv("BOARD_FEATURES_COVERMODE"))...)
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	return cmd.CombinedOutput()
}

// buildBoard compiles the real binary once for the whole run.
func buildBoard(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "board")
	if out, err := compileBoard(bin); err != nil {
		t.Fatalf("building the board binary: %v\n%s", err, out)
	}
	return bin
}

// harness is one scenario's state.
type harness struct {
	binary     string
	leg        string
	remembered map[string]string

	exit   int
	stdout string
	stderr string
	// took is how long the last command run in the foreground ran.
	took time.Duration
	// pollSecond, once a scenario sets it, is BOARD_FEATURES_POLL_SECOND for
	// every client command: how long a second of --poll lasts in the binary
	// the harness builds (internal/cli/pollsecond_features.go).
	pollSecond string

	status int

	// operations is the operation list read from api/openapi.yaml and the
	// status each answered to a request with no credential.
	operations []operation
	answers    map[string]int

	// web is the browser of the OIDC scenarios, idp the mock provider they
	// start (nil until a scenario asks for one) and idpSecret its client secret.
	web       browser
	idp       *oidctest.Provider
	idpSecret string

	// key is the API key a scenario remembered from stdout.
	key string
	api apiState

	// eventRef is the event ref a scenario remembered; <event> in a client
	// command line stands for it.
	eventRef string

	// stdin is the text the next command reads from standard input, and
	// textFile a file of text a command line names as <file>; both are the
	// scenario's own (the file is removed when the scenario ends).
	stdin    string
	textFile string

	// background is the client command a scenario left running.
	background *backgroundClient

	server *exec.Cmd
	addr   string
	// releaseAddr gives addr back to reserveListenAddr once server is stopped.
	releaseAddr func()
	dir         string
	dbURL       string

	// shared is the Postgres every scenario of the run gets a database on
	// (nil on the SQLite leg). own is a container private to the running
	// scenario, started for one tagged @dedicated-database so that it may stop
	// the database without disturbing the others.
	shared    *postgresServer
	dedicated bool
	own       *postgresServer

	// empty is set for a scenario tagged @empty-database: its Postgres
	// database holds no table, where any other scenario's is a copy of the
	// migrated template. templated records that the scenario's database is
	// such a copy.
	empty     bool
	templated bool
}

// ciInternalPrefixes are the BOARD_ names that belong to CI, not to the
// product: the suite and its scripts read them, and the binary under test
// ignores them. Every other BOARD_ name and every VH_ name is a product
// variable (or a lookalike) and never reaches a process the suite starts.
var ciInternalPrefixes = []string{
	"BOARD_CI_", "BOARD_GODOG_", "BOARD_DB_LEG", "BOARD_MUTATION_",
	"BOARD_IMAGE_", "BOARD_ALLURE_", "BOARD_FEATURES_",
}

// scrubProductEnv drops the BOARD_* and VH_* entries of environ, except the
// CI-internal names.
func scrubProductEnv(environ []string) []string {
	var kept []string
	for _, kv := range environ {
		if (strings.HasPrefix(kv, "BOARD_") || strings.HasPrefix(kv, "VH_")) && !ciInternal(kv) {
			continue
		}
		kept = append(kept, kv)
	}
	return kept
}

func ciInternal(kv string) bool {
	for _, p := range ciInternalPrefixes {
		if strings.HasPrefix(kv, p) {
			return true
		}
	}
	return false
}

// env is the environment of a process the suite starts: the test process's,
// scrubbed of product variables, a coverage directory of its own when the suite
// takes coverage (processCoverDir), plus extra.
func (h *harness) env(extra ...string) []string {
	env := scrubProductEnv(os.Environ())
	dir, err := processCoverDir()
	if err != nil {
		panic(fmt.Sprintf("a coverage directory for a process: %v", err))
	}
	if dir != "" {
		env = append(env, "GOCOVERDIR="+dir)
	}
	return append(env, extra...)
}

func (h *harness) run(ctx context.Context, line string) error {
	return h.runWith(ctx, line)
}

func (h *harness) runWithVar(ctx context.Context, line, name, value string) error {
	return h.runWith(ctx, line, name+"="+value)
}

func (h *harness) runWith(ctx context.Context, line string, extra ...string) error {
	fields := strings.Fields(line)
	if len(fields) == 0 || fields[0] != "vh" {
		return fmt.Errorf("command %q must start with board", line)
	}
	return h.runArgs(ctx, fields[1:], extra...)
}

// runArgs runs the board binary with args and records its exit code and output.
func (h *harness) runArgs(ctx context.Context, args []string, extra ...string) error {
	var out, errb bytes.Buffer
	cmd := exec.CommandContext(ctx, h.binary, args...)
	if h.dbURL != "" {
		extra = append([]string{"BOARD_DB_URL=" + h.dbURL}, extra...)
	}
	cmd.Env = h.env(extra...)
	cmd.Stdout, cmd.Stderr = &out, &errb
	if h.stdin != "" {
		cmd.Stdin, h.stdin = strings.NewReader(h.stdin), ""
	}
	started := time.Now()
	err := cmd.Run()
	h.took = time.Since(started)
	h.stdout, h.stderr = out.String(), errb.String()
	var exitErr *exec.ExitError
	switch {
	case err == nil:
		h.exit = 0
	case errors.As(err, &exitErr):
		h.exit = exitErr.ExitCode()
	default:
		return err
	}
	return nil
}

// startServer starts `vh serve` on a free port and waits until it listens.
func (h *harness) startServer(ctx context.Context) (context.Context, error) {
	return h.startServerWith(ctx)
}

// startServerWithVar starts the server with one extra BOARD_* variable set.
func (h *harness) startServerWithVar(ctx context.Context, name, value string) (context.Context, error) {
	return h.startServerWith(ctx, name+"="+value)
}

func (h *harness) startServerWith(ctx context.Context, extra ...string) (context.Context, error) {
	if h.releaseAddr != nil { // a restart: the server that held the old address has ended
		h.releaseAddr()
		h.releaseAddr = nil
	}
	addr, release, err := reserveListenAddr()
	if err != nil {
		return ctx, err
	}
	h.addr, h.releaseAddr = addr, release
	if err := h.freshDatabase(); err != nil {
		return ctx, err
	}
	for i, kv := range extra {
		extra[i] = strings.ReplaceAll(kv, "{addr}", h.addr)
	}
	bound, err := h.listenBound()
	if err != nil {
		return ctx, err
	}
	h.server = exec.Command(h.binary, "serve")
	h.server.Env = h.env(append([]string{"BOARD_LISTEN=" + h.addr, "BOARD_DB_URL=" + h.dbURL}, extra...)...)
	logs := &serverLog{}
	h.server.Stdout, h.server.Stderr = logs, logs
	if err := h.server.Start(); err != nil {
		return ctx, err
	}
	return ctx, awaitListening(logs, h.addr, endedBy(h.server), bound)
}

// endedBy gives cmd.Wait's result once the started process has ended and all it
// wrote is in its output. endServer may still be used to stop the process.
func endedBy(cmd *exec.Cmd) <-chan error {
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	return ended
}

// awaitListening waits until the server logged that it listens on addr, for as
// long as its process lives: a slow or loaded node may take any time to start
// one. A process that ends first is reported at once with its log; bound only
// ends the wait for a server that hangs (listenBound).
func awaitListening(logs *serverLog, addr string, ended <-chan error, bound time.Duration) error {
	poll := time.NewTicker(25 * time.Millisecond)
	defer poll.Stop()
	expired := time.NewTimer(bound)
	defer expired.Stop()
	for !logs.listeningOn(addr) {
		select {
		case err := <-ended:
			if logs.listeningOn(addr) {
				return nil
			}
			how := "exit status 0"
			if err != nil {
				how = err.Error()
			}
			return fmt.Errorf("server ended before it listened on %s (%s): %s", addr, how, logs.String())
		case <-expired.C:
			return fmt.Errorf("server never listened on %s within %s: %s", addr, bound, logs.String())
		case <-poll.C:
		}
	}
	return nil
}

// listenBoundMultiple times the measured operation of listenBound is what a
// server that neither listens nor ends is given.
const listenBoundMultiple = 600

// listenBounds holds, for a server binary, the function that measures its
// bound once per test run.
var listenBounds sync.Map

// listenBound is listenBoundMultiple times what `<binary> admin migrate` of an
// empty SQLite database takes on this node: the binary's start, its store and
// every migration, more than `vh serve` does before it listens.
func (h *harness) listenBound() (time.Duration, error) {
	once, _ := listenBounds.LoadOrStore(h.binary, sync.OnceValues(h.measureListenBound))
	return once.(func() (time.Duration, error))()
}

func (h *harness) measureListenBound() (time.Duration, error) {
	dir, err := os.MkdirTemp("", "board-godog-bound-")
	if err != nil {
		return 0, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	// the measurement itself has no measurement to go by
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, h.binary, "admin", "migrate")
	cmd.Env = h.env("BOARD_DB_URL=sqlite://" + filepath.Join(dir, "bound.db"))
	started := time.Now()
	if out, err := cmd.CombinedOutput(); err != nil {
		return 0, fmt.Errorf("measuring how long a server may take to listen: board admin migrate: %w: %s", err, out)
	}
	return listenBoundMultiple * time.Since(started), nil
}

// ephemeralPorts is the kernel's local port range: the ports it hands to
// net.Listen(":0") and to the source side of every outgoing connection.
func ephemeralPorts() (lo, hi int) {
	lo, hi = 32768, 60999
	raw, err := os.ReadFile("/proc/sys/net/ipv4/ip_local_port_range")
	if err != nil {
		return lo, hi
	}
	var l, h int
	if n, _ := fmt.Sscanf(string(raw), "%d %d", &l, &h); n == 2 && l > 0 && h >= l && h <= 65535 {
		return l, h
	}
	return lo, hi
}

// reservablePorts are the ports reserveListenAddr draws from: the ones below
// the kernel's ephemeral range when it leaves room, else the ones above it.
func reservablePorts(lo, hi int) (first, last int) {
	const floor = 10000
	if lo-floor >= 1000 {
		return floor, lo - 1
	}
	return hi + 1, 65535
}

// listenPorts are the loopback ports reserveListenAddr has handed out and not
// yet taken back.
var listenPorts = struct {
	sync.Mutex
	held map[int]bool
}{held: map[int]bool{}}

// reserveListenAddr returns a free loopback address for a `vh serve` to listen
// on, one no other server this test binary started still holds; release hands
// it back once that server is stopped. Scenarios run concurrently, and a port
// the kernel offers through net.Listen(":0") is free only until the listener
// closes: two scenarios were handed one port, one server failed to bind it,
// and that scenario's requests reached the other scenario's server, whose keys
// answered 401 (main build #323, task_transitions.feature:151). The same gap
// let a process outside this binary take the port: the kernel gives its
// ephemeral range to the source side of any outgoing connection on the shared
// node, and a server that then found its port taken never listened (main
// build #455, oidc_login.feature:73, 127.0.0.1:33425). So the port is drawn
// from outside that range, where only a service bound to a fixed port could
// hold it, and checked free at the moment it is chosen.
// Nor is it a port a browser refuses to open: the @browser scenarios drive one
// against the server.
func reserveListenAddr() (addr string, release func(), err error) {
	return reserveListenAddrIn(reservablePorts(ephemeralPorts()))
}

// reserveListenAddrIn draws the port of reserveListenAddr from first-last.
func reserveListenAddrIn(first, last int) (addr string, release func(), err error) {
	listenPorts.Lock()
	defer listenPorts.Unlock()
	if last < first {
		return "", nil, errors.New("the kernel's ephemeral port range leaves no port to reserve")
	}
	for range 256 {
		port := first + rand.IntN(last-first+1) //nolint:gosec // a port to try, not a secret
		if listenPorts.held[port] || testport.BrowserRefuses(port) {
			continue
		}
		ln, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(port))
		if err != nil {
			continue // another process holds it
		}
		_ = ln.Close()
		listenPorts.held[port] = true
		return "127.0.0.1:" + strconv.Itoa(port), func() {
			listenPorts.Lock()
			defer listenPorts.Unlock()
			delete(listenPorts.held, port)
		}, nil
	}
	return "", nil, errors.New("no free loopback port outside the ephemeral range that no running server holds")
}

// serverLog is a started server's stdout and stderr, safe to read while the
// process writes it.
type serverLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *serverLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *serverLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// listeningOn reports whether the server logged that it listens on addr (the
// "listening" record internal/server writes once its listener is bound). A
// connection to addr alone does not tell this server from another one that
// holds the port.
func (l *serverLog) listeningOn(addr string) bool {
	for _, line := range strings.Split(l.String(), "\n") {
		var rec struct{ Msg, Addr string }
		if json.Unmarshal([]byte(line), &rec) == nil && rec.Msg == "listening" && rec.Addr == addr {
			return true
		}
	}
	return false
}

// freshDatabase names a database file in the scenario's temp directory, once.
// A scenario that already prepared one (a migrated or too-new store) keeps it.
func (h *harness) freshDatabase() error {
	if h.dbURL != "" {
		return nil
	}
	if h.leg == "postgres" {
		return h.freshPostgres(false)
	}
	dir, err := os.MkdirTemp("", "board-godog-")
	if err != nil {
		return err
	}
	h.dir = dir
	h.dbURL = "sqlite://" + filepath.Join(dir, "board.db")
	return nil
}

// emptyDatabase is freshDatabase for a step that exercises the migrations
// themselves: the database it names has no table. A scenario whose database was
// already copied from the migrated template must be tagged @empty-database.
func (h *harness) emptyDatabase() error {
	if h.templated {
		return errors.New("the scenario's database is already migrated: tag the scenario @empty-database")
	}
	if h.dbURL != "" {
		return nil
	}
	if h.leg == "postgres" {
		return h.freshPostgres(true)
	}
	return h.freshDatabase()
}

// freshPostgres names a database on the run's Postgres, or on a private
// container for a scenario tagged @dedicated-database: empty when asked, or
// when the scenario is tagged @empty-database or @dedicated-database, else a
// copy of the migrated template.
func (h *harness) freshPostgres(empty bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	server := h.shared
	if h.dedicated {
		own, err := startPostgres(ctx)
		if err != nil {
			return err
		}
		h.own, server = own, own
	}
	empty = empty || h.empty || h.dedicated
	create := server.newDatabase
	if empty {
		create = server.newEmptyDatabase
	}
	url, err := create(ctx)
	if err != nil {
		return err
	}
	h.dbURL, h.templated = url, !empty
	return nil
}

// openDB opens the scenario's database with the driver of the leg.
func (h *harness) openDB() (*sql.DB, error) {
	if h.leg == "postgres" {
		return sql.Open("pgx", h.dbURL)
	}
	return sql.Open("sqlite", strings.TrimPrefix(h.dbURL, "sqlite://"))
}

// recordSchemaVersion makes the scenario's database claim goose version v as
// applied, the way a newer binary's migration would have.
func (h *harness) recordSchemaVersion(ctx context.Context, v int) error {
	if err := h.emptyDatabase(); err != nil {
		return err
	}
	db, err := h.openDB()
	if err != nil {
		return err
	}
	defer db.Close()
	insert := "INSERT INTO goose_db_version (version_id, is_applied) VALUES (?, 1)"
	if h.leg == "postgres" {
		insert = "INSERT INTO goose_db_version (version_id, is_applied) VALUES ($1, true)"
	}
	_, err = db.ExecContext(ctx, insert, v)
	return err
}

// phase0Tables are the tables the embedded migrations create: the Phase 0 ones
// and, since Phase 1, tasks and task_deps.
var phase0Tables = []string{"actors", "initiatives", "events", "api_keys", "initiative_tags", "sessions", "tasks", "task_deps"}

// hasPhase0Tables reads every table the migrations create, which fails when one
// is missing.
func (h *harness) hasPhase0Tables(ctx context.Context) error {
	db, err := h.openDB()
	if err != nil {
		return err
	}
	defer db.Close()
	for _, table := range phase0Tables {
		var n int
		if err := db.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&n); err != nil {
			return fmt.Errorf("table %s: %w", table, err)
		}
	}
	return nil
}

// databaseStopped stops the database the way an outage would. Only a scenario
// with its own container may do it.
func (h *harness) databaseStopped(ctx context.Context) error {
	if h.own == nil {
		return errors.New("only a scenario tagged @dedicated-database on the Postgres leg may stop its database")
	}
	return h.own.stop(ctx)
}

// get sends a GET to the running server and records the status. headers are
// added to the request; none means a credential-less request.
func (h *harness) get(ctx context.Context, path string, headers map[string]string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+h.addr+path, nil)
	if err != nil {
		return err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	h.status = resp.StatusCode
	h.api.body, err = io.ReadAll(resp.Body)
	return err
}

func (h *harness) getWithoutCredentials(ctx context.Context, path string) error {
	return h.get(ctx, path, nil)
}

// getWithKey sends the remembered key and an actor.
func (h *harness) getWithKey(ctx context.Context, path string) error {
	if h.key == "" {
		return errors.New("no key was remembered")
	}
	return h.get(ctx, path, map[string]string{"Authorization": "Bearer " + h.key, "Board-Actor": "godog"})
}

// getWithKeyAndNoActor sends the remembered key and no Board-Actor header.
func (h *harness) getWithKeyAndNoActor(ctx context.Context, path string) error {
	if h.key == "" {
		return errors.New("no key was remembered")
	}
	return h.get(ctx, path, map[string]string{"Authorization": "Bearer " + h.key})
}

// foreignKey is the key every scenario that holds "a key made on another
// database" shares: it is minted once per run, on a throwaway database that is
// gone by the time the scenarios use the key, because a key's validity against
// the scenario's own database does not depend on which scenario asks.
var foreignKey struct {
	once   sync.Once
	stdout string // what the key creation printed
	err    error
}

// keyFromAnotherDatabase remembers a genuine key the scenario's own
// (unmigrated) database has never seen. The key comes from a migrated
// throwaway SQLite database, created and the key minted on it once per run
// (foreignKey), however many scenarios use the step.
func (h *harness) keyFromAnotherDatabase(_ context.Context) error {
	foreignKey.once.Do(func() { foreignKey.stdout, foreignKey.err = h.mintForeignKey() })
	if foreignKey.err != nil {
		return foreignKey.err
	}
	h.stdout = foreignKey.stdout
	return h.rememberKey()
}

// mintForeignKey migrates a throwaway SQLite database, mints a key on it and
// returns what the minting printed.
func (h *harness) mintForeignKey() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	dir, err := os.MkdirTemp("", "board-godog-other-")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	url := "BOARD_DB_URL=sqlite://" + filepath.Join(dir, "other.db")
	var printed string
	for _, args := range [][]string{{"admin", "migrate"}, {"admin", "keys", "create", "elsewhere"}} {
		cmd := exec.CommandContext(ctx, h.binary, args...)
		cmd.Env = h.env(url)
		var out, errb bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errb
		if err := cmd.Run(); err != nil {
			return "", fmt.Errorf("board %s: %w: %s", strings.Join(args, " "), err, errb.String())
		}
		printed = out.String()
	}
	return printed, nil
}

func (h *harness) stopServer() {
	if h.api.releases != nil {
		h.api.releases.Close()
		h.api.releases = nil
	}
	if h.api.installedVH != "" {
		_ = os.RemoveAll(filepath.Dir(h.api.installedVH))
		h.api.installedVH = ""
	}
	if h.api.stubBoard != nil {
		h.api.stubBoard.Close()
		h.api.stubBoard = nil
	}
	if h.server != nil && h.server.Process != nil {
		endServer(h.server)
	}
	if h.releaseAddr != nil {
		h.releaseAddr()
		h.releaseAddr = nil
	}
	if h.dir != "" {
		_ = os.RemoveAll(h.dir)
	}
	if h.textFile != "" {
		_ = os.Remove(h.textFile)
		h.textFile = ""
	}
	h.stdin = ""
	if h.own != nil {
		h.own.terminate(context.Background())
	} else if h.shared != nil && strings.HasPrefix(h.dbURL, "postgres://") {
		// the shared Postgres keeps its data in memory: give the scenario's
		// database back (the server above has ended)
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		_ = h.shared.dropDatabase(ctx, h.dbURL)
		cancel()
	}
	if h.idp != nil {
		h.idp.Close()
	}
	h.web, h.idp, h.idpSecret = browser{}, nil, ""
	h.dir, h.dbURL, h.own, h.dedicated, h.key, h.api = "", "", nil, false, "", apiState{}
	h.templated = false
}

var versionPattern = regexp.MustCompile(`^(v[0-9][^\s]*|devel(\+[0-9a-f]+)?)(-dirty)?$`)

func registerSteps(sc *godog.ScenarioContext, h *harness) {
	sc.Before(func(ctx context.Context, scenario *godog.Scenario) (context.Context, error) {
		h.dedicated, h.empty = false, false
		for _, tag := range scenario.Tags {
			switch tag.Name {
			case "@dedicated-database":
				h.dedicated = true
			case "@empty-database":
				h.empty = true
			}
		}
		return ctx, nil
	})
	sc.After(func(ctx context.Context, _ *godog.Scenario, _ error) (context.Context, error) {
		h.stopServer()
		return ctx, nil
	})
	registerKeySteps(sc, h)
	registerAPIKeySteps(sc, h)
	registerKeyGrantSteps(sc, h)
	registerSharedKeySteps(sc, h)
	registerOpenAPISteps(sc, h)
	registerOIDCSteps(sc, h)
	registerUIKeySteps(sc, h)
	registerInitiativeAPISteps(sc, h)
	registerTaskAPISteps(sc, h)
	registerInitiativeEditSteps(sc, h)
	registerInitiativeCloseSteps(sc, h)
	registerCloseAckSteps(sc, h)
	registerCLIInitiativeSteps(sc, h)
	registerCLIOutputSteps(sc, h)
	registerCLITaskSteps(sc, h)
	registerCLITaskCloseRefsSteps(sc, h)
	registerCLINoteLsSteps(sc, h)
	registerCLILeaseSteps(sc, h)
	registerCLIAskSteps(sc, h)
	registerPhase2UpgradeSteps(sc, h)
	registerServeUpgradeSteps(sc, h)
	registerTaskBacklogRankUpgradeSteps(sc, h)
	registerStructuredAsksUpgradeSteps(sc, h)
	registerAccessUpgradeSteps(sc, h)
	registerFirstStartSteps(sc, h)
	registerGrantSteps(sc, h)
	registerTaskRankSteps(sc, h)
	registerTaskMoveSteps(sc, h)
	registerTaskIfMatchSteps(sc, h)
	registerInitiativeInboxSteps(sc, h)
	registerNotificationSteps(sc, h)
	registerHelpAgentSteps(sc, h)
	registerStartSteps(sc, h)
	registerUpdateSteps(sc, h)
	registerFinishSteps(sc, h)
	registerPingSteps(sc, h)
	registerBlockSteps(sc, h)
	registerCatchupSteps(sc, h)
	registerIdempotencySteps(sc, h)
	sc.Step(`^I run "([^"]*)"$`, h.run)
	sc.Step(`^I run "([^"]*)" with (BOARD_[A-Z_]+)=(\w+)$`, h.runWithVar)
	sc.Step(`^I run "([^"]*)" against the server's listen address$`, func(ctx context.Context, line string) error {
		return h.runWith(ctx, line, "BOARD_LISTEN="+h.addr)
	})
	sc.Step(`^the exit code is (\d+)$`, func(want int) error {
		if h.exit != want {
			return fmt.Errorf("exit code %d, want %d (stderr %q)", h.exit, want, h.stderr)
		}
		return nil
	})
	sc.Step(`^stdout is empty$`, func() error {
		if h.stdout != "" {
			return fmt.Errorf("stdout %q, want empty", h.stdout)
		}
		return nil
	})
	sc.Step(`^stderr is empty$`, func() error {
		if h.stderr != "" {
			return fmt.Errorf("stderr %q, want empty", h.stderr)
		}
		return nil
	})
	sc.Step(`^stdout is a single line holding a version$`, func() error {
		line := strings.TrimSuffix(h.stdout, "\n")
		if strings.Contains(line, "\n") || !versionPattern.MatchString(line) {
			return fmt.Errorf("stdout %q is not a single version line", h.stdout)
		}
		return nil
	})
	sc.Step(`^stderr is exactly the usage line$`, func() error {
		if h.stderr != usageLine+"\n" {
			return fmt.Errorf("stderr %q, want exactly %q", h.stderr, usageLine+"\n")
		}
		return nil
	})
	sc.Step(`^a new database for the board commands$`, h.freshDatabase)
	sc.Step(`^the database holds every Phase 0 table$`, h.hasPhase0Tables)
	sc.Step(`^the database is stopped$`, h.databaseStopped)
	sc.Step(`^the database records schema version (\d+) as applied$`, h.recordSchemaVersion)
	sc.Step(`^stderr is exactly one line containing "([^"]*)"$`, func(want string) error {
		plain := withoutLogLines(h.stderr)
		if strings.Count(plain, "\n") != 1 || !strings.HasSuffix(plain, "\n") || !strings.Contains(plain, want) {
			return fmt.Errorf("stderr %q is not exactly one line containing %q (JSON log lines aside)", h.stderr, want)
		}
		return nil
	})
	sc.Step(`^stdout is exactly "([^"]*)"$`, func(want string) error {
		if h.stdout != want+"\n" {
			return fmt.Errorf("stdout %q, want %q", h.stdout, want+"\n")
		}
		return nil
	})
	sc.Step(`^the board server is running on a free port$`, h.startServer)
	sc.Step(`^the board server is running on a free port with (BOARD_[A-Z_]+)=(\w+)$`, h.startServerWithVar)
	sc.Step(`^I request GET "([^"]*)" without credentials$`, h.getWithoutCredentials)
	sc.Step(`^I request GET "([^"]*)" with the remembered key$`, h.getWithKey)
	sc.Step(`^I request GET "([^"]*)" with the remembered key and no Board-Actor header$`, h.getWithKeyAndNoActor)
	sc.Step(`^I hold a key made on another database$`, h.keyFromAnotherDatabase)
	sc.Step(`^the response status is (\d+)$`, func(want int) error {
		if h.status != want {
			return fmt.Errorf("response status %d, want %d", h.status, want)
		}
		return nil
	})
	sc.Step(`^the server accepts connections on its listen address$`, func() error {
		conn, err := net.DialTimeout("tcp", h.addr, 2*time.Second)
		if err != nil {
			return err
		}
		return conn.Close()
	})
}

// endServer stops a started `vh serve` so that it can flush the coverage
// counters an instrumented build holds: SIGTERM first, which the server
// handles by shutting down and exiting, and a kill only when it does not
// exit in time.
func endServer(cmd *exec.Cmd) {
	endServerWithin(cmd, endServerGrace)
}

// endServerGrace is how long a server gets to exit on SIGTERM.
var endServerGrace = 10 * time.Second

func endServerWithin(cmd *exec.Cmd, grace time.Duration) {
	done := make(chan struct{})
	go func() {
		_, _ = cmd.Process.Wait()
		close(done)
	}()
	_ = cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-done:
	case <-time.After(grace):
		_ = cmd.Process.Kill()
		<-done
	}
}

// withoutLogLines drops the JSON log lines `vh serve` writes (SPEC §8: objects
// with time, level and msg) from stderr, leaving the plain lines a failed start
// or a client command prints.
func withoutLogLines(stderr string) string {
	var rest strings.Builder
	for _, line := range strings.SplitAfter(stderr, "\n") {
		var rec struct {
			Time, Level, Msg *string
		}
		if json.Unmarshal([]byte(line), &rec) == nil && rec.Time != nil && rec.Level != nil && rec.Msg != nil {
			continue
		}
		rest.WriteString(line)
	}
	return rest.String()
}
