// Command migrateroundtrip proves every migration can be applied, fully rolled
// back and applied again. It is a verification tool for `make db-check` against a
// throwaway database; production never rolls back, and nothing in the server
// binary can.
//
//	MIGRATE_DATABASE_URL=postgres://app_owner:...@host/db go run ./tools/migrateroundtrip
package main

import (
	"context"
	"database/sql"
	"fmt"
	"os"

	_ "github.com/jackc/pgx/v5/stdlib" // registers the "pgx" database/sql driver
	"github.com/pressly/goose/v3"

	"example.com/go-backend/db/migrations"
)

func main() {
	if err := run(context.Background()); err != nil {
		fmt.Fprintln(os.Stderr, "migrateroundtrip:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	url := os.Getenv("MIGRATE_DATABASE_URL")
	if url == "" {
		return fmt.Errorf("MIGRATE_DATABASE_URL is required")
	}
	db, err := sql.Open("pgx", url)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()

	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS)
	if err != nil {
		return err
	}
	steps := []struct {
		name string
		run  func() (int, error)
	}{
		{"up", func() (int, error) { r, err := p.Up(ctx); return len(r), err }},
		{"down to zero", func() (int, error) { r, err := p.DownTo(ctx, 0); return len(r), err }},
		{"up again", func() (int, error) { r, err := p.Up(ctx); return len(r), err }},
	}
	for _, s := range steps {
		n, err := s.run()
		if err != nil {
			return fmt.Errorf("%s: %w", s.name, err)
		}
		fmt.Printf("    %s: %d migrations\n", s.name, n)
	}
	return nil
}
