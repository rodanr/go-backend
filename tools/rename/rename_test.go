package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, root, rel, content string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, root, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func fixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	write(t, root, "go.mod", "module example.com/go-backend\n\ngo 1.27\n")
	write(t, root, "cmd/app/main.go", "package main\n\nimport \"example.com/go-backend/internal/x\"\n")
	write(t, root, "compose.yaml", "name: go-backend\n")
	write(t, root, "README.md", "# go-backend\n")
	write(t, root, "go.sum", "example.com/go-backend v0.0.0 h1:abc\n")
	write(t, root, ".git/config", "go-backend\n")
	write(t, root, "bin/app", "go-backend\x00binary")
	write(t, root, "tools/rename/note.md", "go-backend stays here\n")
	return root
}

func opts(root string) Options {
	return Options{
		Root: root, OldModule: "example.com/go-backend", OldName: "go-backend",
		NewModule: "github.com/acme/acme-api", NewName: "acme-api",
	}
}

func TestPlanRewritesModuleAndNameButSkipsProtectedFiles(t *testing.T) {
	t.Parallel()
	root := fixture(t)

	changes, err := Plan(opts(root))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, c := range changes {
		got[c.Path] = true
	}
	for _, want := range []string{"go.mod", "cmd/app/main.go", "compose.yaml", "README.md"} {
		if !got[want] {
			t.Errorf("expected %s to be rewritten", want)
		}
	}
	for _, skip := range []string{"go.sum", ".git/config", "bin/app", "tools/rename/note.md"} {
		if got[skip] {
			t.Errorf("%s must not be touched", skip)
		}
	}
}

func TestPlanWritesNothing(t *testing.T) {
	t.Parallel()
	root := fixture(t)
	before := read(t, root, "go.mod")

	if _, err := Plan(opts(root)); err != nil {
		t.Fatal(err)
	}
	if read(t, root, "go.mod") != before {
		t.Fatal("a dry run must not modify files")
	}
}

func TestApplyRewritesAndIsIdempotent(t *testing.T) {
	t.Parallel()
	root := fixture(t)

	changes, err := Plan(opts(root))
	if err != nil {
		t.Fatal(err)
	}
	if err := Apply(root, changes); err != nil {
		t.Fatal(err)
	}

	if got := read(t, root, "go.mod"); !strings.Contains(got, "module github.com/acme/acme-api") {
		t.Fatalf("go.mod = %q", got)
	}
	if got := read(t, root, "cmd/app/main.go"); !strings.Contains(got, `"github.com/acme/acme-api/internal/x"`) {
		t.Fatalf("import not rewritten: %q", got)
	}
	if got := read(t, root, "compose.yaml"); got != "name: acme-api\n" {
		t.Fatalf("compose.yaml = %q", got)
	}

	// Nothing mentioning the old identity should remain.
	left, err := Plan(opts(root))
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 0 {
		t.Fatalf("old names still present in: %+v", left)
	}
}

func TestRunDryRunWritesNothingAndSecondRunIsNoOp(t *testing.T) {
	t.Parallel()
	root := fixture(t)
	args := []string{"--root", root, "--name", "acme-api", "--module", "github.com/acme/acme-api"}

	var out, errOut strings.Builder
	if code := run(args, &out, &errOut); code != 0 {
		t.Fatalf("dry run exit %d: %s", code, errOut.String())
	}
	if !strings.Contains(out.String(), "Dry run") || read(t, root, "compose.yaml") != "name: go-backend\n" {
		t.Fatalf("dry run must not write: %s", out.String())
	}

	out.Reset()
	if code := run(append(args, "--apply"), &out, &errOut); code != 0 {
		t.Fatalf("apply exit %d: %s", code, errOut.String())
	}
	out.Reset()
	if code := run(append(args, "--apply"), &out, &errOut); code != 0 || !strings.Contains(out.String(), "Nothing to do") {
		t.Fatalf("second run should be a no-op: code=%d out=%s", code, out.String())
	}
}

func TestNewNameContainingOldNameIsNotDoubleReplaced(t *testing.T) {
	t.Parallel()
	root := fixture(t)
	o := opts(root)
	o.NewModule, o.NewName = "github.com/acme/go-backend-v2", "go-backend-v2"

	changes, err := Plan(o)
	if err != nil {
		t.Fatal(err)
	}
	if err := Apply(root, changes); err != nil {
		t.Fatal(err)
	}
	if got := read(t, root, "go.mod"); !strings.Contains(got, "module github.com/acme/go-backend-v2\n") {
		t.Fatalf("go.mod = %q", got)
	}
	if got := read(t, root, "README.md"); got != "# go-backend-v2\n" {
		t.Fatalf("README = %q", got)
	}
}

func TestValidateRejectsBadNames(t *testing.T) {
	t.Parallel()

	for name, o := range map[string]Options{
		"uppercase name":     {OldModule: "m", OldName: "m", NewModule: "github.com/a/b", NewName: "Acme"},
		"spaces in name":     {OldModule: "m", OldName: "m", NewModule: "github.com/a/b", NewName: "my app"},
		"leading digit":      {OldModule: "m", OldName: "m", NewModule: "github.com/a/b", NewName: "1app"},
		"bad module":         {OldModule: "m", OldName: "m", NewModule: "github.com/a b/c", NewName: "app"},
		"missing old module": {NewModule: "github.com/a/b", NewName: "app"},
	} {
		if err := o.Validate(); err == nil {
			t.Errorf("%s: expected a validation error", name)
		}
	}
}

func TestCurrentModule(t *testing.T) {
	t.Parallel()
	root := fixture(t)

	mod, name, err := CurrentModule(root)
	if err != nil || mod != "example.com/go-backend" || name != "go-backend" {
		t.Fatalf("got %q %q %v", mod, name, err)
	}
}

func TestApplyRewritesTemplateGitHubRepoURL(t *testing.T) {
	t.Parallel()
	root := fixture(t)
	write(t, root, "README.md", "[![CI](https://github.com/rodanr/go-backend/actions/workflows/ci.yml/badge.svg)](https://github.com/rodanr/go-backend)\n")

	changes, err := Plan(opts(root))
	if err != nil {
		t.Fatal(err)
	}
	if err := Apply(root, changes); err != nil {
		t.Fatal(err)
	}
	got := read(t, root, "README.md")
	if strings.Contains(got, "rodanr") || !strings.Contains(got, "https://github.com/acme/acme-api/actions/workflows/ci.yml/badge.svg") {
		t.Fatalf("README.md = %q", got)
	}
}
