package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func projectRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found")
		}
		dir = parent
	}
}

// TestTemplatesMatchTheReferenceModule fails when internal/features/notes changed without
// refreshing the templates: that would make new features differ from the reference.
func TestTemplatesMatchTheReferenceModule(t *testing.T) {
	root := projectRoot(t)
	if _, err := os.Stat(filepath.Join(root, "internal", "features", "notes")); err != nil {
		t.Skip("the notes example feature was removed from this project")
	}

	// "notes" is reserved for new features, so Render must refuse it; the
	// comparison renders it through the validation-free helper below.
	if _, err := Render(Names{Plural: "notes", Singular: "note"}, 2); err == nil {
		t.Fatal("expected notes to be a reserved name")
	}
	files := renderUnvalidated(t, Names{Plural: "notes", Singular: "note"})

	for _, f := range files {
		if strings.HasPrefix(f.Path, "db/migrations/") {
			continue // the scaffold appends the users foreign key and renumbers it
		}
		want, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(f.Path)))
		if err != nil {
			t.Errorf("template renders %s but the reference feature has no such file: %v", f.Path, err)
			continue
		}
		if !bytes.Equal(f.Content, want) {
			t.Errorf("%s differs from the reference feature: run `make newfeature-sync` and commit", f.Path)
		}
	}
}

// renderUnvalidated renders without the reserved-name check (used only to compare
// the templates with the reference feature itself).
func renderUnvalidated(t *testing.T, n Names) []File {
	t.Helper()
	saved := reserved["notes"]
	reserved["notes"] = false
	defer func() { reserved["notes"] = saved }()
	files, err := Render(n, 2)
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestNamesValidation(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		n    Names
		ok   bool
	}{
		{"valid", Names{"projects", "project"}, true},
		{"digits allowed", Names{"orders2", "order2"}, true},
		{"uppercase", Names{"Projects", "project"}, false},
		{"hyphen", Names{"my-projects", "project"}, false},
		{"too short", Names{"ab", "ab1"}, false},
		{"leading digit", Names{"2fast", "fast"}, false},
		{"reserved plural", Names{"identity", "identit"}, false},
		{"reserved platform", Names{"platform", "platfor"}, false},
		{"same plural and singular", Names{"sheep", "sheep"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if err := tt.n.Validate(); (err == nil) != tt.ok {
				t.Fatalf("Validate() = %v, want ok=%v", err, tt.ok)
			}
		})
	}
}

func TestRenderUsesTheNamesEverywhere(t *testing.T) {
	t.Parallel()
	files, err := Render(Names{"projects", "project"}, 9)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no templates embedded")
	}
	have := map[string]bool{}
	for _, f := range files {
		have[f.Path] = true
		if strings.Contains(string(f.Content), "@@") || strings.Contains(f.Path, "@@") {
			t.Errorf("%s still contains a sentinel", f.Path)
		}
		if strings.Contains(strings.ToLower(f.Path+string(f.Content)), "notes") {
			t.Errorf("%s still mentions the reference feature name", f.Path)
		}
	}
	for _, want := range []string{
		"internal/features/projects/domain/project.go", "internal/features/projects/ports/inbound.go",
		"internal/features/projects/ports/outbound.go", "internal/features/projects/README.md",
		"internal/features/projects/app/command/create.go", "internal/features/projects/app/query/get.go",
		"internal/features/projects/adapters/postgres/repository.go",
		"internal/features/projects/adapters/httpapi/handler.go", "internal/features/projects/adapters/httpapi/projects.go",
		"internal/features/projects/events/events.go",
		"api/paths/projects.yaml", "api/schemas/project.yaml", "db/migrations/00009_projects.sql",
	} {
		if !have[want] {
			t.Errorf("missing %s", want)
		}
	}
}

func TestMigrationHasTheOwnerForeignKey(t *testing.T) {
	t.Parallel()
	files, _ := Render(Names{"projects", "project"}, 9)
	for _, f := range files {
		if f.Path != "db/migrations/00009_projects.sql" {
			continue
		}
		s := string(f.Content)
		if !strings.Contains(s, "projects_owner_id_fkey FOREIGN KEY (owner_id) REFERENCES users (id)") {
			t.Fatalf("no foreign key to users:\n%s", s)
		}
		if strings.Index(s, "FOREIGN KEY") > strings.Index(s, "-- +goose Down") {
			t.Fatal("the foreign key must be in the Up section")
		}
		return
	}
	t.Fatal("migration not rendered")
}

func fixture(t *testing.T) string {
	t.Helper()
	root := projectRoot(t)
	tmp := t.TempDir()
	for _, f := range []string{"go.mod", "sqlc.yaml", "api/openapi.yaml"} {
		data, err := os.ReadFile(filepath.Join(root, f))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(filepath.Join(tmp, f)), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(tmp, f), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(tmp, "db", "migrations"), 0o750); err != nil {
		t.Fatal(err)
	}
	for _, m := range []string{"00001_a.sql", "00007_b.sql"} {
		if err := os.WriteFile(filepath.Join(tmp, "db", "migrations", m), []byte("-- x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return tmp
}

func TestPreviewWritesNothing(t *testing.T) {
	t.Parallel()
	tmp := fixture(t)
	var out bytes.Buffer

	if err := Scaffold(tmp, Names{"projects", "project"}, false, &out); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(filepath.Join(tmp, "internal")); err == nil {
		t.Fatal("a preview must not write files")
	}
	if !strings.Contains(out.String(), "Preview only") || !strings.Contains(out.String(), "00008_projects.sql") {
		t.Fatalf("output = %s", out.String())
	}
}

func TestApplyWritesFilesAndPatchesSQLCAndOpenAPI(t *testing.T) {
	t.Parallel()
	tmp := fixture(t)
	var out bytes.Buffer

	if err := Scaffold(tmp, Names{"projects", "project"}, true, &out); err != nil {
		t.Fatal(err)
	}

	for _, rel := range []string{"internal/features/projects/app/command/create.go", "db/migrations/00008_projects.sql", "api/paths/projects.yaml"} {
		if _, err := os.Stat(filepath.Join(tmp, rel)); err != nil {
			t.Errorf("missing %s: %v", rel, err)
		}
	}
	sqlc, _ := os.ReadFile(filepath.Join(tmp, "sqlc.yaml"))
	if !strings.Contains(string(sqlc), "queries: internal/features/projects/adapters/postgres") || !strings.Contains(string(sqlc), "out: internal/gen/db/projects") {
		t.Errorf("sqlc.yaml was not patched:\n%s", sqlc)
	}
	if strings.Index(string(sqlc), "internal/features/projects/adapters/postgres") > strings.Index(string(sqlc), "\nrules:\n  - name: update-needs-where") {
		t.Error("the sqlc entry must be inserted before the top-level rules")
	}
	spec, _ := os.ReadFile(filepath.Join(tmp, "api", "openapi.yaml"))
	for _, want := range []string{"/v1/projects:", "paths/projects.yaml#/collection", "- name: projects"} {
		if !strings.Contains(string(spec), want) {
			t.Errorf("openapi.yaml lacks %q", want)
		}
	}
	if !strings.Contains(out.String(), "internal/bootstrap/app.go") {
		t.Error("the next steps must explain the bootstrap wiring")
	}
}

func TestScaffoldRefusesToOverwriteAnExistingModule(t *testing.T) {
	t.Parallel()
	tmp := fixture(t)
	if err := os.MkdirAll(filepath.Join(tmp, "internal", "features", "projects"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := Scaffold(tmp, Names{"projects", "project"}, true, &bytes.Buffer{}); err == nil {
		t.Fatal("an existing feature must not be overwritten")
	}
}
