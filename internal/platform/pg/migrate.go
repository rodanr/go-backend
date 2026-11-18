package pg

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"strconv"

	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
)

// Migrate applies every pending migration in fsys. Concurrent callers (several
// instances starting together) serialise on a Postgres session advisory lock.
// Migrations are forward-only: there is no rollback path in production.
func Migrate(ctx context.Context, url string, fsys fs.FS) error {
	db, err := sql.Open("pgx", url)
	if err != nil {
		return fmt.Errorf("open migration connection: %w", err)
	}
	defer func() { _ = db.Close() }()

	locker, err := lock.NewPostgresSessionLocker()
	if err != nil {
		return fmt.Errorf("create migration locker: %w", err)
	}
	provider, err := goose.NewProvider(goose.DialectPostgres, db, fsys, goose.WithSessionLocker(locker))
	if err != nil {
		return fmt.Errorf("create migration provider: %w", err)
	}
	if _, err := provider.Up(ctx); err != nil {
		return fmt.Errorf("apply migrations: %w", err)
	}
	return nil
}

var migrationFile = regexp.MustCompile(`^(\d+)_.*\.sql$`)

// LatestVersion returns the highest migration version embedded in fsys.
func LatestVersion(fsys fs.FS) (int64, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return 0, fmt.Errorf("read migrations: %w", err)
	}
	var latest int64
	for _, e := range entries {
		m := migrationFile.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		v, err := strconv.ParseInt(m[1], 10, 64)
		if err != nil {
			return 0, fmt.Errorf("parse migration version %q: %w", e.Name(), err)
		}
		latest = max(latest, v)
	}
	return latest, nil
}

// AppliedVersion returns the highest applied migration version, or 0 when the
// history table does not exist yet.
func AppliedVersion(ctx context.Context, q Querier) (int64, error) {
	var v sql.NullInt64
	err := q.QueryRow(ctx,
		`SELECT max(version_id) FROM goose_db_version WHERE is_applied`).Scan(&v)
	if err != nil {
		if isUndefinedTable(err) {
			return 0, nil
		}
		return 0, fmt.Errorf("read applied migration version: %w", err)
	}
	return v.Int64, nil
}

// MigrationsCurrent returns an error unless the database has applied every
// migration embedded in the binary. Readiness uses it so a new binary never
// serves traffic against an old schema.
func MigrationsCurrent(ctx context.Context, q Querier, fsys fs.FS) error {
	latest, err := LatestVersion(fsys)
	if err != nil {
		return err
	}
	applied, err := AppliedVersion(ctx, q)
	if err != nil {
		return err
	}
	if applied < latest {
		return fmt.Errorf("database at migration %d, binary expects %d: run `app migrate`", applied, latest)
	}
	return nil
}

func isUndefinedTable(err error) bool {
	// SQLSTATE 42P01
	var pgErr interface{ SQLState() string }
	return errors.As(err, &pgErr) && pgErr.SQLState() == "42P01"
}

// ensure the pgx stdlib driver registers under the name "pgx".
var _ = stdlib.GetDefaultDriver
