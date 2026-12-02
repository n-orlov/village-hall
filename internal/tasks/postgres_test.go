package tasks

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib" // the driver the admin connection uses
	"github.com/moby/moby/api/types/network"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"

	"github.com/n-orlov/village-hall/internal/store"
)

// postgresImage is the same pinned image the features' Postgres leg runs.
const postgresImage = "postgres:16-alpine@sha256:0cefaabd882e42bcb2a2f3dc56d3ce4770560ba62fd7f197f1a2e008fd5731ab"

// pgTemplate is the database the container's migrations are applied to once, and every test database is copied
// from: CREATE DATABASE ... TEMPLATE takes a few milliseconds where migrating an empty database takes ~0.2 s.
const pgTemplate = "board_template"

// TestMain removes the package's one Postgres container, if a test started it, once every test has ended.
func TestMain(m *testing.M) {
	code := m.Run()
	pg.close()
	os.Exit(code)
}

// legsOf is the databases a test runs against: BOARD_DB_LEG names one, and an unset variable means both, as the
// whole-suite Go pass runs it. Mutation's covered and mutant runs set sqlite, so they never start a container.
func legsOf(t *testing.T) []string {
	t.Helper()
	switch leg := strings.TrimSpace(os.Getenv("BOARD_DB_LEG")); leg {
	case "":
		return []string{"sqlite", "postgres"}
	case "sqlite", "postgres":
		return []string{leg}
	default:
		t.Fatalf("BOARD_DB_LEG=%q: want sqlite or postgres", leg)
		return nil
	}
}

// eachLeg runs fn as a subtest named for each leg of legsOf(t).
func eachLeg(t *testing.T, fn func(t *testing.T, leg string)) {
	t.Helper()
	for _, leg := range legsOf(t) {
		t.Run(leg, func(t *testing.T) { fn(t, leg) })
	}
}

// newStoreOn is a Store over a migrated database of the leg given whose clock advances one second per call, so ids
// sort in creation order.
func newStoreOn(t *testing.T, leg string) Store {
	t.Helper()
	dsn := "sqlite://" + filepath.Join(t.TempDir(), "b.db")
	if leg == "postgres" {
		dsn = pg.database(t)
	}
	st, err := store.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	n := 0
	return Store{Store: st, Now: func() time.Time { n++; return t0.Add(time.Duration(n) * time.Second) }}
}

// pgServer is the package's one Postgres container, started through the docker socket on first use the way
// features/postgres_test.go does, with its data directory in memory.
type pgServer struct {
	once      sync.Once
	err       error
	container testcontainers.Container
	host      string
	port      string
	admin     *sql.DB
	count     atomic.Int64
}

var pg pgServer

func pgDSN(host, port, db string) string {
	u := url.URL{Scheme: "postgres", User: url.UserPassword("board", "board-test"), Host: host + ":" + port, Path: "/" + db,
		RawQuery: "sslmode=disable&connect_timeout=5"}
	return u.String()
}

// database returns the URL of a new database on the container, a copy of the migrated template, and drops it when
// the test ends. It fails on BOARD_DB_LEG=sqlite, so no SQLite-leg run starts a container.
func (p *pgServer) database(t *testing.T) string {
	t.Helper()
	if strings.TrimSpace(os.Getenv("BOARD_DB_LEG")) == "sqlite" {
		t.Fatal("a Postgres database on BOARD_DB_LEG=sqlite: run the test through eachLeg")
	}
	p.once.Do(func() { p.err = p.start() })
	if p.err != nil {
		t.Fatal(p.err)
	}
	name := fmt.Sprintf("tasks_%d_%d", os.Getpid(), p.count.Add(1))
	if _, err := p.admin.ExecContext(context.Background(), "CREATE DATABASE "+name+" TEMPLATE "+pgTemplate); err != nil {
		t.Fatalf("creating database %s: %v", name, err)
	}
	t.Cleanup(func() {
		_, _ = p.admin.ExecContext(context.Background(), "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
	})
	return pgDSN(p.host, p.port, name)
}

// start starts the container, opens the admin pool and migrates the template, then closes the template's store: a
// database with a session on it cannot be copied.
func (p *pgServer) start() error {
	c, err := startContainer()
	if c != nil {
		p.container = c
	}
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if p.host, err = c.Host(ctx); err != nil {
		return err
	}
	mapped, err := c.MappedPort(ctx, "5432/tcp")
	if err != nil {
		return err
	}
	p.port = mapped.Port()
	if p.admin, err = sql.Open("pgx", pgDSN(p.host, p.port, "postgres")); err != nil {
		return err
	}
	if _, err := p.admin.ExecContext(ctx, "CREATE DATABASE "+pgTemplate); err != nil {
		return fmt.Errorf("creating database %s: %w", pgTemplate, err)
	}
	st, err := store.Open(pgDSN(p.host, p.port, pgTemplate))
	if err != nil {
		return fmt.Errorf("opening database %s: %w", pgTemplate, err)
	}
	if err := st.Migrate(ctx); err != nil {
		_ = st.Close()
		return fmt.Errorf("migrating database %s: %w", pgTemplate, err)
	}
	return st.Close()
}

func startContainer() (testcontainers.Container, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	_ = os.Setenv("TESTCONTAINERS_RYUK_DISABLED", "true")
	if host := strings.TrimSpace(os.Getenv("BOARD_CI_DOCKER_HOST")); host != "" {
		_ = os.Setenv("TESTCONTAINERS_HOST_OVERRIDE", host)
	}
	labels := map[string]string{"ralphd.role": "sibling", "board.ci": "postgres"}
	if id := strings.TrimSpace(os.Getenv("BOARD_CI_RUN_ID")); id != "" {
		labels["ralphd.run"] = id
	}
	c, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{Started: true, ContainerRequest: testcontainers.ContainerRequest{
		Image:        postgresImage,
		ExposedPorts: []string{"5432/tcp"},
		Env:          map[string]string{"POSTGRES_USER": "board", "POSTGRES_PASSWORD": "board-test", "POSTGRES_DB": "postgres"},
		Tmpfs:        map[string]string{"/var/lib/postgresql/data": "rw"},
		Labels:       labels,
		WaitingFor: wait.ForSQL("5432/tcp", "pgx", func(host string, port network.Port) string { return pgDSN(host, port.Port(), "postgres") }).
			WithStartupTimeout(90 * time.Second),
	}})
	if err != nil {
		return c, fmt.Errorf("starting Postgres through the docker socket: %w", err)
	}
	return c, nil
}

// close drops the admin pool and removes the container, if a test started one.
func (p *pgServer) close() {
	if p.admin != nil {
		_ = p.admin.Close()
	}
	if p.container != nil {
		_ = p.container.Terminate(context.Background(), testcontainers.StopTimeout(0))
	}
}
