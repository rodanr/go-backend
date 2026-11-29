package pg

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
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

// EmbeddedVersions returns every migration version embedded in fsys, ascending.
func EmbeddedVersions(fsys fs.FS) ([]int64, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, fmt.Errorf("read migrations: %w", err)
	}
	var versions []int64
	for _, e := range entries {
		m := migrationFile.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		v, err := strconv.ParseInt(m[1], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("parse migration version %q: %w", e.Name(), err)
		}
		versions = append(versions, v)
	}
	slices.Sort(versions)
	return versions, nil
}

// appliedVersions returns the versions recorded as applied, or none when the
// history table does not exist yet.
func appliedVersions(ctx context.Context, q Querier) (map[int64]bool, error) {
	rows, err := q.Query(ctx, `SELECT version_id FROM goose_db_version WHERE is_applied`)
	if err != nil {
		if isUndefinedTable(err) {
			return map[int64]bool{}, nil
		}
		return nil, fmt.Errorf("read applied migration versions: %w", err)
	}
	defer rows.Close()
	applied := map[int64]bool{}
	for rows.Next() {
		var v int64
		if err := rows.Scan(&v); err != nil {
			return nil, fmt.Errorf("read applied migration versions: %w", err)
		}
		applied[v] = true
	}
	if err := rows.Err(); err != nil {
		if isUndefinedTable(err) {
			return map[int64]bool{}, nil
		}
		return nil, fmt.Errorf("read applied migration versions: %w", err)
	}
	return applied, nil
}

// MigrationsCurrent returns an error unless the database has applied every
// migration embedded in the binary. Readiness uses it so a new binary never
// serves traffic against an old schema. It checks each version, not only the
// highest: a database whose history merely reaches the same number (an old
// history from before a squash, or a version missing from the middle) is not
// current.
func MigrationsCurrent(ctx context.Context, q Querier, fsys fs.FS) error {
	want, err := EmbeddedVersions(fsys)
	if err != nil {
		return err
	}
	applied, err := appliedVersions(ctx, q)
	if err != nil {
		return err
	}
	var missing []int64
	for _, v := range want {
		if !applied[v] {
			missing = append(missing, v)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("database lacks migration(s) %v of the %d the binary expects: run `app migrate`", missing, len(want))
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
