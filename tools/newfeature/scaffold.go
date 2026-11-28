package main

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// The templates are snapshots of the reference feature (internal/notes) with the
// names replaced by sentinels. `newfeature sync` regenerates them from notes, and a
// test fails when they drift, so a scaffold always has the shape of the current
// reference implementation.
//
//go:embed all:templates
var templates embed.FS

// Sentinels stand for the feature's plural and singular names in templates.
const (
	sentPluralTitle   = "@@Plural@@"
	sentPlural        = "@@plural@@"
	sentSingularTitle = "@@Singular@@"
	sentSingular      = "@@singular@@"
)

// Names are the identifiers a feature is generated with.
type Names struct {
	Plural   string // package and route name, for example "projects"
	Singular string // type and operation name, for example "project"
}

var (
	namePattern = regexp.MustCompile(`^[a-z][a-z0-9]{2,29}$`)
	reserved    = map[string]bool{
		"platform": true, "gen": true, "bootstrap": true, "integrations": true, "archtest": true, "testutil": true,
		"handler": true, "app": true, "events": true, "repository": true, "service": true, "domain": true, "worker": true, "postgres": true, "httpapi": true, "internal": true, "cmd": true, "tools": true,
		"identity": true, "notes": true, "auth": true, "webhooks": true, "health": true,
	}
)

// Validate checks that the names make legal, non-conflicting Go package names.
func (n Names) Validate() error {
	var problems []error
	if !namePattern.MatchString(n.Plural) {
		problems = append(problems, fmt.Errorf("--name %q must be 3 to 30 lowercase letters or digits, starting with a letter (for example projects)", n.Plural))
	}
	if !namePattern.MatchString(n.Singular) {
		problems = append(problems, fmt.Errorf("--singular %q must be 3 to 30 lowercase letters or digits, starting with a letter (for example project)", n.Singular))
	}
	if reserved[n.Plural] {
		problems = append(problems, fmt.Errorf("--name %q is reserved", n.Plural))
	}
	if n.Plural == n.Singular {
		problems = append(problems, errors.New("--name and --singular must differ (the plural names the package, the singular names the type)"))
	}
	return errors.Join(problems...)
}

func title(s string) string { return strings.ToUpper(s[:1]) + s[1:] }

// replacer turns sentinels into the feature's names. Longer/title forms first.
func (n Names) replacer() *strings.Replacer {
	return strings.NewReplacer(
		sentPluralTitle, title(n.Plural), sentPlural, n.Plural,
		sentSingularTitle, title(n.Singular), sentSingular, n.Singular,
	)
}

// File is one generated file.
type File struct {
	Path    string // relative to the project root, slash separated
	Content []byte
}

// Render produces every file of the feature without touching disk.
func Render(n Names, migrationNumber int) ([]File, error) {
	if err := n.Validate(); err != nil {
		return nil, err
	}
	rep := n.replacer()
	var files []File
	err := fs.WalkDir(templates, "templates", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := templates.ReadFile(p)
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(p, "templates/")
		out := rep.Replace(strings.TrimSuffix(rel, ".tmpl"))
		if strings.HasPrefix(path.Base(out), "MIGRATION_") {
			out = path.Join("db", "migrations", fmt.Sprintf("%05d_%s.sql", migrationNumber, n.Plural))
		}
		content := rep.Replace(string(raw))
		if strings.HasPrefix(out, "db/migrations/") {
			content = withOwnerForeignKey(content, n.Plural)
		}
		files = append(files, File{Path: out, Content: []byte(content)})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return files, nil
}

// withOwnerForeignKey appends the users foreign key that the reference feature
// keeps in a separate migration: a new feature ships one migration, and its table
// is empty when the constraint is added, so one transaction is safe.
func withOwnerForeignKey(sql, table string) string {
	fk := fmt.Sprintf(`
-- Rows belong to users. NOT VALID then VALIDATE; safe in one transaction because
-- the table was created a few lines above and is empty.
ALTER TABLE %[1]s
    ADD CONSTRAINT %[1]s_owner_id_fkey FOREIGN KEY (owner_id) REFERENCES users (id) NOT VALID;
-- squawk-ignore constraint-missing-not-valid
ALTER TABLE %[1]s VALIDATE CONSTRAINT %[1]s_owner_id_fkey;
`, table)
	marker := "-- +goose StatementEnd\n\n-- +goose Down"
	return strings.Replace(sql, marker, fk+marker, 1)
}

// NextMigrationNumber returns the number after the highest existing migration.
func NextMigrationNumber(root string) (int, error) {
	entries, err := os.ReadDir(filepath.Join(root, "db", "migrations"))
	if err != nil {
		return 0, fmt.Errorf("read migrations: %w", err)
	}
	highest := 0
	for _, e := range entries {
		var n int
		if _, err := fmt.Sscanf(e.Name(), "%d_", &n); err == nil && n > highest {
			highest = n
		}
	}
	return highest + 1, nil
}

const sqlcEntry = `  - name: @@plural@@
    engine: postgresql
    schema: db/migrations
    queries: internal/@@plural@@/postgres
    gen:
      go:
        package: @@plural@@db
        out: internal/gen/db/@@plural@@
        sql_package: pgx/v5
        emit_empty_slices: true
        emit_json_tags: false
        emit_pointers_for_null_types: true
        query_parameter_limit: 2
        overrides:
          - db_type: uuid
            go_type: { import: uuid, type: UUID }
          - db_type: uuid
            nullable: true
            go_type: { import: uuid, type: UUID, pointer: true }
          - db_type: timestamptz
            go_type: { import: time, type: Time }
          - db_type: timestamptz
            nullable: true
            go_type: { import: time, type: Time, pointer: true }
    analyzer:
      database: false
    database:
      uri: ${SQLC_DATABASE_URL}
    rules:
      - sqlc/db-prepare
      - update-needs-where
      - delete-needs-where
      - for-update-uses-no-key
      - many-needs-limit
`

func patchSQLC(root string, n Names) error {
	p := filepath.Join(root, "sqlc.yaml")
	data, err := os.ReadFile(p) //nolint:gosec // fixed file under the project root
	if err != nil {
		return err
	}
	s := string(data)
	marker := "\nrules:\n  - name: update-needs-where"
	i := strings.Index(s, marker)
	if i < 0 {
		return fmt.Errorf("sqlc.yaml: cannot find the top-level rules block; add the %s entry by hand", n.Plural)
	}
	entry := n.replacer().Replace(sqlcEntry)
	return os.WriteFile(p, []byte(s[:i+1]+entry+s[i+1:]), 0o600) //nolint:gosec // p is a fixed file under the operator-chosen project root
}

func patchOpenAPI(root string, n Names) error {
	p := filepath.Join(root, "api", "openapi.yaml")
	data, err := os.ReadFile(p) //nolint:gosec // fixed file under the project root
	if err != nil {
		return err
	}
	s := string(data)
	pathsAt := strings.Index(s, "\ncomponents:")
	tagsAt := strings.Index(s, "\ntags:\n")
	if pathsAt < 0 || tagsAt < 0 {
		return fmt.Errorf("api/openapi.yaml: cannot find tags or components; add the %s paths by hand", n.Plural)
	}
	rep := n.replacer()
	paths := rep.Replace(`  /v1/@@plural@@:
    $ref: paths/@@plural@@.yaml#/collection
  /v1/@@plural@@/{id}:
    $ref: paths/@@plural@@.yaml#/item
  /v1/@@plural@@/{id}/archive:
    $ref: paths/@@plural@@.yaml#/archive
`)
	tag := rep.Replace("  - name: @@plural@@\n    description: @@Plural@@ (scaffolded; describe the resource).\n")
	s = s[:pathsAt+1] + paths + s[pathsAt+1:]
	tagsAt = strings.Index(s, "\ntags:\n") + len("\ntags:\n")
	s = s[:tagsAt] + tag + s[tagsAt:]
	return os.WriteFile(p, []byte(s), 0o600) //nolint:gosec // p is a fixed file under the operator-chosen project root
}
