package postgres_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"example.com/go-backend/db/migrations"
	"example.com/go-backend/internal/infra/postgres"
	"example.com/go-backend/internal/platform/clock"
	"example.com/go-backend/internal/platform/metrics"
	"example.com/go-backend/internal/testutil"
)

func TestMigrationsAreCurrentAfterSetup(t *testing.T) {
	t.Parallel()
	db := testutil.NewDB(t)

	if err := postgres.MigrationsCurrent(context.Background(), db, migrations.FS); err != nil {
		t.Fatalf("MigrationsCurrent: %v", err)
	}
}

func TestMigrationsAreNotCurrentWhenAVersionInTheMiddleIsMissing(t *testing.T) {
	t.Parallel()
	db := testutil.NewDB(t)
	testutil.OwnerExec(t, db, `DELETE FROM goose_db_version WHERE version_id = 3`)

	err := postgres.MigrationsCurrent(context.Background(), db, migrations.FS)
	if err == nil || !strings.Contains(err.Error(), "[3]") {
		t.Fatalf("err = %v, want it to name the missing version 3", err)
	}
}

func TestMigrationsAreNotCurrentOnAnEmptyDatabase(t *testing.T) {
	t.Parallel()
	db := testutil.NewDB(t)
	testutil.OwnerExec(t, db, `DELETE FROM goose_db_version WHERE version_id > 0`)

	if err := postgres.MigrationsCurrent(context.Background(), db, migrations.FS); err == nil {
		t.Fatal("a database with no applied migration is not current")
	}
}

func TestRuntimeRoleHasDefaultPrivilegesButCannotCreateTables(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := testutil.NewDB(t)

	testutil.OwnerExec(t, db, `CREATE TABLE grants_probe (id int PRIMARY KEY)`)

	if _, err := db.Exec(ctx, `INSERT INTO grants_probe (id) VALUES (1)`); err != nil {
		t.Fatalf("runtime role cannot insert into an owner-created table: %v", err)
	}
	if _, err := db.Exec(ctx, `CREATE TABLE forbidden (id int)`); err == nil {
		t.Fatal("runtime role must not be able to create tables")
	}
}

func TestInTxRollsBackAgainstPostgres(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := testutil.NewDB(t)
	testutil.OwnerExec(t, db, `CREATE TABLE tx_probe (id int PRIMARY KEY)`)

	errForce := errors.New("force rollback")
	err := postgres.InTx(ctx, db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO tx_probe (id) VALUES (1)`); err != nil {
			return err
		}
		return errForce
	})
	if !errors.Is(err, errForce) {
		t.Fatalf("err = %v", err)
	}

	var n int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM tx_probe`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("rolled-back insert is visible: %d rows", n)
	}
}

func TestInTxCommitsAgainstPostgres(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := testutil.NewDB(t)
	testutil.OwnerExec(t, db, `CREATE TABLE tx_probe (id int PRIMARY KEY)`)

	if err := postgres.InTx(ctx, db, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO tx_probe (id) VALUES (1)`)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	var n int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM tx_probe`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("committed row missing: n=%d err=%v", n, err)
	}
}

func TestUniqueViolationMapsConstraintNameAgainstPostgres(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := testutil.NewDB(t)
	testutil.OwnerExec(t, db, `CREATE TABLE u_probe (email text, CONSTRAINT u_probe_email_key UNIQUE (email))`)

	if _, err := db.Exec(ctx, `INSERT INTO u_probe VALUES ('a@x.io')`); err != nil {
		t.Fatal(err)
	}
	_, err := db.Exec(ctx, `INSERT INTO u_probe VALUES ('a@x.io')`)
	if name, ok := postgres.UniqueViolation(err); !ok || name != "u_probe_email_key" {
		t.Fatalf("UniqueViolation = %q %v (err=%v)", name, ok, err)
	}
}

var rlT0 = time.Date(2026, 11, 18, 10, 0, 30, 0, time.UTC)

func TestPostgresLimiter(t *testing.T) {
	t.Parallel()
	clk := clock.NewManual(rlT0)
	l := postgres.NewRateLimiter(testutil.NewDB(t), clk)
	ctx := context.Background()
	const limit = 3

	for i := range limit {
		if ok, _, err := l.Allow(ctx, "k", limit, time.Minute); err != nil || !ok {
			t.Fatalf("hit %d: ok=%v err=%v", i+1, ok, err)
		}
	}
	ok, retry, err := l.Allow(ctx, "k", limit, time.Minute)
	if err != nil || ok {
		t.Fatalf("hit over limit must be refused: ok=%v err=%v", ok, err)
	}
	if retry < time.Second || retry > time.Minute {
		t.Fatalf("retryAfter = %s, want within the window", retry)
	}
	clk.Advance(time.Minute)
	if ok, _, _ := l.Allow(ctx, "k", limit, time.Minute); !ok {
		t.Fatal("budget must reset in the next window")
	}
}

func TestPostgresLimiterCountsEachConcurrentRequestExactlyOnce(t *testing.T) {
	t.Parallel()
	l := postgres.NewRateLimiter(testutil.NewDB(t), clock.NewManual(rlT0))
	ctx := context.Background()

	const requests, limit = 40, 10
	var wg sync.WaitGroup
	results := make(chan bool, requests)
	for range requests {
		wg.Go(func() {
			ok, _, err := l.Allow(ctx, "burst", limit, time.Minute)
			if err != nil {
				t.Errorf("allow: %v", err)
			}
			results <- ok
		})
	}
	wg.Wait()
	close(results)

	allowed := 0
	for ok := range results {
		if ok {
			allowed++
		}
	}
	if allowed != limit {
		t.Fatalf("%d of %d concurrent requests allowed, want %d", allowed, requests, limit)
	}
}

func TestPurgeClearsABacklogLargerThanOneHundredBatches(t *testing.T) {
	t.Parallel()
	pool := testutil.NewDB(t)
	clk := clock.NewManual(rlT0)
	ctx := context.Background()

	const stale = 105_000
	if _, err := pool.Exec(ctx, `
		INSERT INTO rate_limits (key, window_start, hits)
		SELECT 'old:' || g, $1, 1 FROM generate_series(1, $2) g`, rlT0.Add(-48*time.Hour), stale); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO rate_limits (key, window_start, hits) VALUES ('live', $1, 1)`, rlT0); err != nil {
		t.Fatal(err)
	}

	if err := postgres.PurgeRateLimits(ctx, pool, clk); err != nil {
		t.Fatal(err)
	}

	var left int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM rate_limits`).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != 1 {
		t.Fatalf("%d rows left, want only the live window", left)
	}
}

func TestRuntimeAndPoolCollectorsReport(t *testing.T) {
	t.Parallel()
	pool := testutil.NewDB(t)
	r := metrics.NewRegistry()
	r.Register(metrics.NewRuntime(time.Now().Add(-time.Minute)))
	r.Register(postgres.NewPoolMetrics(pool))

	rec := httptest.NewRecorder()
	r.Handler().ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/metrics", nil))
	out := rec.Body.String()

	for _, want := range []string{"process_uptime_seconds ", "go_goroutines ", "db_pool_max_connections ", `db_pool_connections{state="idle"}`, "db_pool_empty_acquires_total "} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}
