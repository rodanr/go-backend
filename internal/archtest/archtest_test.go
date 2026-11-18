package archtest_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"example.com/go-backend/internal/archtest"
)

const mod = "example.com/go-backend"

func in(rel string) string { return mod + "/internal/" + rel }

// TestRulesOnSyntheticPackages proves each rule fires, and that legal imports
// do not, without depending on the current state of the repository.
func TestRulesOnSyntheticPackages(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		pkg  archtest.Package
		want string // substring of the expected rule; empty means no violation
	}{
		{"domain may import errs", archtest.Package{ImportPath: in("notes"), Imports: []string{"errors", in("platform/errs"), in("platform/ids")}}, ""},
		{"domain must not import clock", archtest.Package{ImportPath: in("notes"), Imports: []string{in("platform/clock")}}, "domain may import only"},
		{"domain must not import pgx wrappers", archtest.Package{ImportPath: in("notes"), Imports: []string{in("platform/pg")}}, "domain may import only"},
		{"domain must not import generated code", archtest.Package{ImportPath: in("notes"), Imports: []string{in("gen/db/notes")}}, "domain may import only"},
		{"events contract is minimal", archtest.Package{ImportPath: in("notes/events"), Imports: []string{in("platform/errs")}}, "events contract"},
		{"app may use its own postgres and domain", archtest.Package{ImportPath: in("notes/app"), Imports: []string{in("notes"), in("notes/postgres"), in("platform/pg")}}, ""},
		{"app must not import net/http", archtest.Package{ImportPath: in("notes/app"), Imports: []string{"net/http"}}, "net/http"},
		{"app must not import generated api", archtest.Package{ImportPath: in("notes/app"), Imports: []string{in("gen/api")}}, "internal/gen/api"},
		{"app may import another module's events", archtest.Package{ImportPath: in("notes/app"), Imports: []string{in("identity/events")}}, ""},
		{"app must not import another module's app", archtest.Package{ImportPath: in("notes/app"), Imports: []string{in("identity/app")}}, "only through its events"},
		{"app must not import integrations", archtest.Package{ImportPath: in("notes/app"), Imports: []string{in("integrations/smtp")}}, "integrations"},
		{"app must not import httpapi", archtest.Package{ImportPath: in("notes/app"), Imports: []string{in("notes/httpapi")}}, "own httpapi"},
		{"postgres may import its own generated queries", archtest.Package{ImportPath: in("notes/postgres"), Imports: []string{in("gen/db/notes"), in("notes")}}, ""},
		{"postgres must not import another module's queries", archtest.Package{ImportPath: in("notes/postgres"), Imports: []string{in("gen/db/identity")}}, "internal/gen/db/<m>"},
		{"httpapi may import generated api and its app", archtest.Package{ImportPath: in("notes/httpapi"), Imports: []string{in("gen/api"), in("notes/app")}}, ""},
		{"httpapi must not import storage", archtest.Package{ImportPath: in("notes/httpapi"), Imports: []string{in("notes/postgres")}}, "httpapi must not import postgres"},
		{"app must not import generated db", archtest.Package{ImportPath: in("notes/app"), Imports: []string{in("gen/db/notes")}}, "internal/gen/db/<m>"},
		{"platform must not import a module", archtest.Package{ImportPath: in("platform/httpx"), Imports: []string{in("identity/app")}}, "platform packages"},
		{"integration must not import a module", archtest.Package{ImportPath: in("integrations/smtp"), Imports: []string{in("notes")}}, "integrations must not import"},
		{"only cmd imports bootstrap", archtest.Package{ImportPath: in("notes/app"), Imports: []string{in("bootstrap")}}, "bootstrap"},
		{"cmd may import bootstrap", archtest.Package{ImportPath: mod + "/cmd/app", Imports: []string{in("bootstrap")}}, ""},
		{"apiclient is test-only", archtest.Package{ImportPath: in("bootstrap"), Imports: []string{in("gen/apiclient")}}, "test-only"},
		{"apiclient allowed from tests", archtest.Package{ImportPath: in("bootstrap"), XTestImports: []string{in("gen/apiclient")}}, ""},
		{"third-party imports are not judged here", archtest.Package{ImportPath: in("notes"), Imports: []string{"github.com/jackc/pgx/v5"}}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := archtest.Check(mod, []archtest.Package{tt.pkg})
			if tt.want == "" {
				if len(got) != 0 {
					t.Fatalf("unexpected violations: %v", got)
				}
				return
			}
			for _, v := range got {
				if strings.Contains(v.Rule, tt.want) {
					return
				}
			}
			t.Fatalf("expected a violation whose rule contains %q, got %v", tt.want, got)
		})
	}
}

func TestEveryViolationNamesTheFix(t *testing.T) {
	t.Parallel()

	got := archtest.Check(mod, []archtest.Package{{ImportPath: in("notes/app"), Imports: []string{"net/http", in("gen/api")}}})
	if len(got) < 2 {
		t.Fatalf("expected at least two violations, got %v", got)
	}
	for _, v := range got {
		if v.Fix == "" || v.Rule == "" {
			t.Fatalf("violation without rule or fix: %+v", v)
		}
	}
}

func TestRequiredSubpackages(t *testing.T) {
	t.Parallel()

	complete := []archtest.Package{{ImportPath: in("notes")}, {ImportPath: in("notes/app")}, {ImportPath: in("notes/httpapi")}}
	if v := archtest.CheckRequired(mod, complete); len(v) != 0 {
		t.Fatalf("complete module flagged: %v", v)
	}
	missing := []archtest.Package{{ImportPath: in("notes")}, {ImportPath: in("notes/app")}}
	if v := archtest.CheckRequired(mod, missing); len(v) != 1 || !strings.Contains(v[0].Import, "httpapi") {
		t.Fatalf("expected one missing httpapi violation, got %v", v)
	}
	if v := archtest.CheckRequired(mod, []archtest.Package{{ImportPath: in("platform/errs")}}); len(v) != 0 {
		t.Fatalf("platform is not a business module: %v", v)
	}
}

// TestRepository runs every rule against the real module.
func TestRepository(t *testing.T) {
	root := moduleRoot(t)

	cmd := exec.CommandContext(t.Context(), "go", "list", "-e", "-json", "./...")
	cmd.Dir = root
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("go list: %v\n%s", err, stderr.String())
	}

	var pkgs []archtest.Package
	dec := json.NewDecoder(&stdout)
	for dec.More() {
		var p archtest.Package
		if err := dec.Decode(&p); err != nil {
			t.Fatalf("decode go list output: %v", err)
		}
		pkgs = append(pkgs, p)
	}
	if len(pkgs) == 0 {
		t.Fatal("go list returned no packages")
	}

	violations := archtest.Check(mod, pkgs)
	violations = append(violations, archtest.CheckRequired(mod, pkgs)...)
	goStmts, err := archtest.CheckNoGoStatements(root)
	if err != nil {
		t.Fatal(err)
	}
	violations = append(violations, goStmts...)

	for _, v := range violations {
		t.Error("\n" + v.String())
	}
}

func moduleRoot(t *testing.T) string {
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
			t.Fatal("go.mod not found above the test directory")
		}
		dir = parent
	}
}
