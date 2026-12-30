package postgres_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"example.com/go-backend/db/migrations"
	"example.com/go-backend/internal/infra/postgres"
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
