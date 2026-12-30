// Package testutil provides test infrastructure: a fresh, fully migrated
// PostgreSQL database per test.
//
// It imports only platform packages (and the embedded migrations) so any
// package, including bootstrap's end-to-end tests, can use it without import
// cycles.
//
// How it stays fast: one migrated "template" database exists per migration
// set (named by a hash of the migration files). Each test clones it with
// CREATE DATABASE ... TEMPLATE, a file-level copy that takes milliseconds,
// connects as the runtime role `app` (so missing grants fail tests, not
// production), and drops the clone on cleanup.
//
// Where the server comes from: TEST_DATABASE_URL (a superuser URL, used by CI
// service containers) or, when unset, a postgres:18 testcontainer started once
// per test binary. If neither is available the test is skipped, unless
// REQUIRE_DOCKER=1, where it fails: a skipped test must never look like a pass.
package testutil

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"

	"example.com/go-backend/db/migrations"
	"example.com/go-backend/internal/infra/postgres"
	"example.com/go-backend/internal/platform/ids"
)

const postgresImage = "postgres:18-alpine"

var (
	setupOnce sync.Once
	setup     serverSetup
)

type serverSetup struct {
	adminURL string // superuser URL
	template string // migrated template database name
	err      error
}

// NewDB returns a pool on a fresh database, migrated and connected as the
// runtime role `app`. The database is dropped when the test ends.
func NewDB(t testing.TB) *pgxpool.Pool {
	t.Helper()
	if testing.Short() {
		// `make test-unit` is the Docker-free loop. `make test` never passes
		// -short and sets REQUIRE_DOCKER=1, so skips cannot hide there.
		t.Skip("database tests are skipped with -short")
	}
	ctx := context.Background()

	setupOnce.Do(func() { setup = prepareServer(ctx) })
	if setup.err != nil {
		if os.Getenv("REQUIRE_DOCKER") == "1" {
			t.Fatalf("test database unavailable and REQUIRE_DOCKER=1: %v", setup.err)
		}
		t.Skipf("test database unavailable (set TEST_DATABASE_URL or start Docker): %v", setup.err)
	}

	name := "t_" + strings.ReplaceAll(ids.New().String(), "-", "")
	admin, err := pgx.Connect(ctx, setup.adminURL)
	if err != nil {
		t.Fatalf("connect as admin: %v", err)
	}
	defer func() { _ = admin.Close(ctx) }()

	stmt := fmt.Sprintf(`CREATE DATABASE %s TEMPLATE %s OWNER app_owner STRATEGY FILE_COPY`,
		pgx.Identifier{name}.Sanitize(), pgx.Identifier{setup.template}.Sanitize())
	if _, err := admin.Exec(ctx, stmt); err != nil {
		t.Fatalf("clone template database: %v", err)
	}

	pool, err := postgres.Connect(ctx, userURL(t, setup.adminURL, "app", "app", name), postgres.PoolOptions{
		MaxConns: 3, MaxConnLifetime: time.Hour, MaxConnIdleTime: time.Minute,
	})
	if err != nil {
		t.Fatalf("connect as runtime role: %v", err)
	}
	t.Cleanup(func() {
		pool.Close()
		cleanup, err := pgx.Connect(context.Background(), setup.adminURL)
		if err != nil {
			t.Logf("cleanup connect: %v", err)
			return
		}
		defer func() { _ = cleanup.Close(context.Background()) }()
		drop := fmt.Sprintf(`DROP DATABASE IF EXISTS %s WITH (FORCE)`, pgx.Identifier{name}.Sanitize())
		if _, err := cleanup.Exec(context.Background(), drop); err != nil {
			t.Logf("drop %s: %v", name, err)
		}
	})
	return pool
}

// OwnerExec runs DDL (or setup SQL) as the schema owner against the test
// database behind db. The runtime role cannot create tables, so tests that need
// extra tables use this.
func OwnerExec(t testing.TB, db *pgxpool.Pool, sql string) {
	t.Helper()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, userURLFor(setup.adminURL, "app_owner", "app_owner", db.Config().ConnConfig.Database))
	if err != nil {
		t.Fatalf("connect as schema owner: %v", err)
	}
	defer func() { _ = conn.Close(ctx) }()
	if _, err := conn.Exec(ctx, sql); err != nil {
		t.Fatalf("owner exec: %v", err)
	}
}

func prepareServer(ctx context.Context) serverSetup {
	adminURL := os.Getenv("TEST_DATABASE_URL")
	if adminURL == "" {
		var err error
		if adminURL, err = startContainer(ctx); err != nil {
			return serverSetup{err: err}
		}
	}
	tpl, err := ensureTemplate(ctx, adminURL)
	return serverSetup{adminURL: adminURL, template: tpl, err: err}
}

func startContainer(ctx context.Context) (string, error) {
	ctr, err := tcpostgres.Run(ctx, postgresImage,
		tcpostgres.WithDatabase("postgres"),
		tcpostgres.WithUsername("postgres"),
		tcpostgres.WithPassword("postgres"),
		// Durability is irrelevant for throwaway test data; this is much faster.
		testcontainers.WithCmd("-c", "fsync=off", "-c", "synchronous_commit=off", "-c", "full_page_writes=off"),
		tcpostgres.BasicWaitStrategies(),
	)
	if err != nil {
		return "", fmt.Errorf("start postgres container: %w", err)
	}
	// The container lives until the test binary exits; Ryuk reaps it.
	u, err := ctr.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		return "", fmt.Errorf("container connection string: %w", err)
	}
	return u, nil
}

// ensureTemplate creates (once per migration set, serialised across test
// binaries with an advisory lock) a template database with roles, schema and
// all migrations applied, and returns its name.
func ensureTemplate(ctx context.Context, adminURL string) (string, error) {
	hash, err := migrationsHash()
	if err != nil {
		return "", err
	}
	name := "tpl_" + hash

	admin, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		return "", fmt.Errorf("connect as admin: %w", err)
	}
	defer func() { _ = admin.Close(ctx) }()

	const lockKey = 7_302_411
	if _, err := admin.Exec(ctx, `SELECT pg_advisory_lock($1)`, lockKey); err != nil {
		return "", fmt.Errorf("lock: %w", err)
	}
	defer func() { _, _ = admin.Exec(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock($1)`, lockKey) }()

	if _, err := admin.Exec(ctx, rolesSQL); err != nil {
		return "", fmt.Errorf("create roles: %w", err)
	}

	var exists bool
	if err := admin.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`, name).Scan(&exists); err != nil {
		return "", fmt.Errorf("check template: %w", err)
	}
	if exists {
		return name, nil
	}

	ident := pgx.Identifier{name}.Sanitize()
	if _, err := admin.Exec(ctx, fmt.Sprintf(`CREATE DATABASE %s OWNER app_owner`, ident)); err != nil {
		return "", fmt.Errorf("create template database: %w", err)
	}
	fail := func(err error) (string, error) {
		_, _ = admin.Exec(context.WithoutCancel(ctx), fmt.Sprintf(`DROP DATABASE IF EXISTS %s WITH (FORCE)`, ident))
		return "", err
	}

	tplAdmin, err := pgx.Connect(ctx, withDatabase(adminURL, name))
	if err != nil {
		return fail(fmt.Errorf("connect to template: %w", err))
	}
	_, err = tplAdmin.Exec(ctx, `
		REVOKE ALL ON SCHEMA public FROM PUBLIC;
		CREATE SCHEMA app AUTHORIZATION app_owner;`)
	_ = tplAdmin.Close(ctx)
	if err != nil {
		return fail(fmt.Errorf("create schema: %w", err))
	}

	ownerURL := userURLFor(adminURL, "app_owner", "app_owner", name)
	if err := postgres.Migrate(ctx, ownerURL, migrations.FS); err != nil {
		return fail(err)
	}
	return name, nil
}

// rolesSQL mirrors db/init-roles.sh so tests exercise the same
// privilege model as production. It is idempotent.
const rolesSQL = `
DO $$
BEGIN
  IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'app_owner') THEN
    CREATE ROLE app_owner LOGIN PASSWORD 'app_owner';
  END IF;
  IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'app') THEN
    CREATE ROLE app LOGIN PASSWORD 'app';
  END IF;
END
$$;
ALTER ROLE app_owner SET search_path = app;
ALTER ROLE app SET search_path = app;
ALTER ROLE app SET statement_timeout = '10s';
ALTER ROLE app SET lock_timeout = '5s';
ALTER ROLE app SET idle_in_transaction_session_timeout = '30s';
`

func migrationsHash() (string, error) {
	h := sha256.New()
	err := fs.WalkDir(migrations.FS, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(migrations.FS, path)
		if err != nil {
			return err
		}
		h.Write([]byte(path))
		h.Write(b)
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("hash migrations: %w", err)
	}
	return hex.EncodeToString(h.Sum(nil))[:16], nil
}

func withDatabase(raw, db string) string {
	u, _ := url.Parse(raw)
	u.Path = "/" + db
	return u.String()
}

func userURLFor(adminURL, user, pass, db string) string {
	u, _ := url.Parse(adminURL)
	u.User = url.UserPassword(user, pass)
	u.Path = "/" + db
	return u.String()
}

func userURL(t testing.TB, adminURL, user, pass, db string) string {
	t.Helper()
	if _, err := url.Parse(adminURL); err != nil {
		t.Fatalf("parse admin url: %v", err)
	}
	return userURLFor(adminURL, user, pass, db)
}

// InsertUser creates a minimal account row and returns its id, for tests of
// features whose tables reference users. (Identity's own tests use its Store.)
func InsertUser(t testing.TB, db *pgxpool.Pool) ids.ID {
	t.Helper()
	id := ids.New()
	OwnerExec(t, db, fmt.Sprintf(
		`INSERT INTO users (id, email, password_hash) VALUES ('%s', 'user-%s@test.example', 'not-a-real-hash')`, id, id))
	return id
}
