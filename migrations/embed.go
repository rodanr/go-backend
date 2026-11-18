// Package migrations embeds the goose SQL migrations so the binary carries its
// own schema history. Migrations are forward-only and immutable once merged.
package migrations

import "embed"

// FS holds every *.sql migration.
//
//go:embed *.sql
var FS embed.FS
