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
		{"domain may import errs, ids and its own events", archtest.Package{ImportPath: in("notes/domain"), Imports: []string{"errors", in("platform/errs"), in("platform/ids"), in("notes/events")}}, ""},
		{"domain must not import clock", archtest.Package{ImportPath: in("notes/domain"), Imports: []string{in("platform/clock")}}, "domain package may import only"},
		{"domain must not import jobs", archtest.Package{ImportPath: in("identity/domain"), Imports: []string{in("platform/jobs")}}, "domain package may import only"},
		{"domain must not import its service", archtest.Package{ImportPath: in("notes/domain"), Imports: []string{in("notes/service")}}, "domain package may import only"},
		{"domain must not import net/http", archtest.Package{ImportPath: in("notes/domain"), Imports: []string{"net/http"}}, "net/http"},
		{"domain must not import a third-party library", archtest.Package{ImportPath: in("notes/domain"), Imports: []string{"github.com/jackc/pgx/v5"}}, "domain package may import only"},
		{"domain tests may import anything", archtest.Package{ImportPath: in("notes/domain"), TestImports: []string{in("platform/clock"), in("testutil")}}, ""},
		{"service may import errs and ids", archtest.Package{ImportPath: in("notes/service"), Imports: []string{"errors", in("platform/errs"), in("platform/ids"), in("notes/domain")}}, ""},
		{"service may import clock, page and its own events", archtest.Package{ImportPath: in("notes/service"), Imports: []string{in("platform/clock"), in("platform/page"), in("notes/events")}}, ""},
		{"service must not import pg", archtest.Package{ImportPath: in("notes/service"), Imports: []string{in("platform/pg")}}, "platform/pg"},
		{"service must not import httpx", archtest.Package{ImportPath: in("notes/service"), Imports: []string{in("platform/httpx")}}, "platform/httpx"},
		{"service must not import generated db code", archtest.Package{ImportPath: in("notes/service"), Imports: []string{in("gen/db/notes")}}, "generated code"},
		{"service must not import generated api code", archtest.Package{ImportPath: in("notes/service"), Imports: []string{in("gen/api")}}, "generated code"},
		{"service must not import net/http", archtest.Package{ImportPath: in("notes/service"), Imports: []string{"net/http"}}, "net/http"},
		{"service may import its domain", archtest.Package{ImportPath: in("notes/service"), Imports: []string{in("notes/domain")}}, ""},
		{"worker may import service, domain, events and platform jobs", archtest.Package{ImportPath: in("identity/worker"), Imports: []string{in("identity/service"), in("identity/domain"), in("identity/events"), in("platform/jobs"), in("platform/events")}}, ""},
		{"worker must not import its repository", archtest.Package{ImportPath: in("identity/worker"), Imports: []string{in("identity/repository")}}, "worker package must not import its own repository"},
		{"worker must not import its handler", archtest.Package{ImportPath: in("identity/worker"), Imports: []string{in("identity/handler")}}, "worker package must not import its own handler"},
		{"worker must not import pg", archtest.Package{ImportPath: in("identity/worker"), Imports: []string{in("platform/pg")}}, "platform/pg"},
		{"worker must not import net/http", archtest.Package{ImportPath: in("identity/worker"), Imports: []string{"net/http"}}, "net/http"},
		{"worker must not import integrations", archtest.Package{ImportPath: in("identity/worker"), Imports: []string{in("integrations/smtp")}}, "integrations"},
		{"worker must not import another feature", archtest.Package{ImportPath: in("identity/worker"), Imports: []string{in("notes/service")}}, "only through its events"},
		{"service must not import its worker", archtest.Package{ImportPath: in("identity/service"), Imports: []string{in("identity/worker")}}, "own worker"},
		{"repository must not import worker", archtest.Package{ImportPath: in("identity/repository"), Imports: []string{in("identity/worker")}}, "must not import worker"},
		{"handler must not import worker", archtest.Package{ImportPath: in("identity/handler"), Imports: []string{in("identity/worker")}}, "handler must not import worker"},
		{"service must not import its repository", archtest.Package{ImportPath: in("notes/service"), Imports: []string{in("notes/repository")}}, "own repository"},
		{"service must not import its handler", archtest.Package{ImportPath: in("notes/service"), Imports: []string{in("notes/handler")}}, "own handler"},
		{"service may import another feature's events", archtest.Package{ImportPath: in("notes/service"), Imports: []string{in("identity/events")}}, ""},
		{"service must not import another feature", archtest.Package{ImportPath: in("notes/service"), Imports: []string{in("identity/domain")}}, "only through its events"},
		{"service must not import another feature's service", archtest.Package{ImportPath: in("notes/service"), Imports: []string{in("identity/service")}}, "only through its events"},
		{"service must not import integrations", archtest.Package{ImportPath: in("notes/service"), Imports: []string{in("integrations/smtp")}}, "integrations"},
		{"service must not import bootstrap", archtest.Package{ImportPath: in("notes/service"), Imports: []string{in("bootstrap")}}, "bootstrap"},
		{"service tests may use the repository", archtest.Package{ImportPath: in("notes/service"), XTestImports: []string{in("notes/repository"), in("testutil")}}, ""},
		{"events contract is minimal", archtest.Package{ImportPath: in("notes/events"), Imports: []string{in("platform/errs")}}, "events contract"},
		{"repository may import its own generated queries and domain", archtest.Package{ImportPath: in("notes/repository"), Imports: []string{in("gen/db/notes"), in("notes/domain"), in("notes/events"), in("platform/pg")}}, ""},
		{"repository must not import another feature's queries", archtest.Package{ImportPath: in("notes/repository"), Imports: []string{in("gen/db/identity")}}, "internal/gen/db/<m>"},
		{"repository must not import another feature", archtest.Package{ImportPath: in("notes/repository"), Imports: []string{in("identity/domain")}}, "other features"},
		{"repository must not import handler", archtest.Package{ImportPath: in("notes/repository"), Imports: []string{in("notes/handler")}}, "must not import handler"},
		{"repository must not import service", archtest.Package{ImportPath: in("notes/repository"), Imports: []string{in("notes/service")}}, "must not import service"},
		{"handler may import generated api, its service and domain", archtest.Package{ImportPath: in("notes/handler"), Imports: []string{in("gen/api"), in("notes/service"), in("notes/domain")}}, ""},
		{"handler must not import storage", archtest.Package{ImportPath: in("notes/handler"), Imports: []string{in("notes/repository")}}, "handler must not import repository"},
		{"handler must not import generated db code", archtest.Package{ImportPath: in("notes/handler"), Imports: []string{in("gen/db/notes")}}, "internal/gen/db/<m>"},
		{"only handler imports generated api", archtest.Package{ImportPath: in("notes/repository"), Imports: []string{in("gen/api")}}, "internal/gen/api"},
		{"unknown sub-packages are rejected", archtest.Package{ImportPath: in("notes/app"), Imports: []string{in("notes/domain")}}, "only the sub-packages"},
		{"platform must not import a feature", archtest.Package{ImportPath: in("platform/httpx"), Imports: []string{in("identity/domain")}}, "platform packages"},
		{"integration must not import a feature", archtest.Package{ImportPath: in("integrations/smtp"), Imports: []string{in("notes/domain")}}, "integrations must not import"},
		{"only cmd imports bootstrap", archtest.Package{ImportPath: in("notes/handler"), Imports: []string{in("bootstrap")}}, "bootstrap"},
		{"cmd may import bootstrap", archtest.Package{ImportPath: mod + "/cmd/app", Imports: []string{in("bootstrap")}}, ""},
		{"apiclient is test-only", archtest.Package{ImportPath: in("bootstrap"), Imports: []string{in("gen/apiclient")}}, "test-only"},
		{"apiclient allowed from tests", archtest.Package{ImportPath: in("bootstrap"), XTestImports: []string{in("gen/apiclient")}}, ""},
		{"third-party imports are not judged in service (depguard does that)", archtest.Package{ImportPath: in("notes/service"), Imports: []string{"github.com/jackc/pgx/v5"}}, ""},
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

	got := archtest.Check(mod, []archtest.Package{{ImportPath: in("notes/service"), Imports: []string{"net/http", in("gen/api")}}})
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

	complete := []archtest.Package{{ImportPath: in("notes/domain")}, {ImportPath: in("notes/service")}, {ImportPath: in("notes/repository")}, {ImportPath: in("notes/handler")}}
	if v := archtest.CheckRequired(mod, complete); len(v) != 0 {
		t.Fatalf("complete feature flagged: %v", v)
	}
	missing := []archtest.Package{{ImportPath: in("notes/domain")}, {ImportPath: in("notes/service")}, {ImportPath: in("notes/repository")}}
	if v := archtest.CheckRequired(mod, missing); len(v) != 1 || !strings.Contains(v[0].Import, "handler") {
		t.Fatalf("expected one missing handler violation, got %v", v)
	}
	noService := []archtest.Package{{ImportPath: in("notes/domain")}, {ImportPath: in("notes/handler")}}
	if v := archtest.CheckRequired(mod, noService); len(v) != 1 || !strings.Contains(v[0].Import, "service") {
		t.Fatalf("expected one missing service violation, got %v", v)
	}
	noDomain := []archtest.Package{{ImportPath: in("notes/service")}, {ImportPath: in("notes/handler")}}
	if v := archtest.CheckRequired(mod, noDomain); len(v) != 1 || !strings.Contains(v[0].Import, "domain") {
		t.Fatalf("expected one missing domain violation, got %v", v)
	}
	// A Go package directly in the feature folder is rejected, once.
	looseFiles := append([]archtest.Package{{ImportPath: in("notes")}}, complete...)
	if v := archtest.CheckRequired(mod, looseFiles); len(v) != 1 || !strings.Contains(v[0].Rule, "holds only sub-packages") || v[0].Fix == "" {
		t.Fatalf("expected one feature-folder violation, got %v", v)
	}
	if v := archtest.CheckRequired(mod, []archtest.Package{{ImportPath: in("platform/errs")}}); len(v) != 0 {
		t.Fatalf("platform is not a feature: %v", v)
	}
}

// TestPackageNames proves packages named after what they hold (util, common,
// helpers, models) are rejected anywhere under internal/, cmd/ and tools/.
func TestPackageNames(t *testing.T) {
	t.Parallel()

	ok := []archtest.Package{{ImportPath: in("notes/domain")}, {ImportPath: in("platform/httpx")}, {ImportPath: mod + "/cmd/app"}}
	if v := archtest.CheckPackageNames(mod, ok); len(v) != 0 {
		t.Fatalf("good names flagged: %v", v)
	}
	for _, bad := range []string{"platform/util", "notes/helpers", "common", "identity/models", "platform/httpx/utils"} {
		v := archtest.CheckPackageNames(mod, []archtest.Package{{ImportPath: in(bad)}})
		if len(v) != 1 || !strings.Contains(v[0].Rule, "package names") || v[0].Fix == "" {
			t.Fatalf("%s: expected one package-name violation with a fix, got %v", bad, v)
		}
	}
}

// write creates a Go file (and its directories) under root for the source
// checks below.
func write(t *testing.T, root, rel, src string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
}

const repositoryIface = `package domain

type Repository interface {
	Get(id string) (string, error)
	Save(v string) error
}
`

func TestRepositoryFakesAreRejected(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	write(t, root, "internal/projects/domain/repository.go", repositoryIface)
	write(t, root, "internal/projects/service/service.go", "package service\n\ntype Service struct{}\n\nfunc (*Service) Get(string) (string, error) { return \"\", nil }\nfunc (*Service) Save(string) error { return nil }\n")
	write(t, root, "internal/projects/repository/repository.go", "package repository\n\ntype Repository struct{}\n\nfunc (*Repository) Get(string) (string, error) { return \"\", nil }\nfunc (*Repository) Save(string) error { return nil }\n")
	write(t, root, "internal/projects/service/service_test.go", "package service_test\n\ntype fakeRepo struct{}\n\nfunc (fakeRepo) Get(string) (string, error) { return \"\", nil }\nfunc (fakeRepo) Save(string) error { return nil }\n")
	// Another feature's real repository has the same method names: not a fake.
	write(t, root, "internal/tasks/domain/repository.go", "package domain\n\ntype Repository interface{ Fetch(string) error }\n")
	write(t, root, "internal/tasks/repository/repository.go", "package repository\n\ntype Repository struct{}\n\nfunc (*Repository) Get(string) (string, error) { return \"\", nil }\nfunc (*Repository) Save(string) error { return nil }\n")
	// A non-test fake in the service package is caught; the real Service is exempt.
	write(t, root, "internal/projects/service/memrepo.go", "package service\n\ntype memRepo struct{}\n\nfunc (memRepo) Get(string) (string, error) { return \"\", nil }\nfunc (memRepo) Save(string) error { return nil }\n")
	write(t, root, "internal/projects/service/outbox_test.go", "package service_test\n\ntype recorder struct{}\n\nfunc (recorder) Publish() error { return nil }\n")

	got, err := archtest.CheckNoRepositoryFakes(root)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, v := range got {
		names[v.Import] = true
		if v.Fix == "" {
			t.Fatalf("violation without a fix: %+v", v)
		}
	}
	if len(got) != 2 || !names["type fakeRepo"] || !names["type memRepo"] {
		t.Fatalf("want the fakeRepo and memRepo violations (the real repository, the Service and the outbox recorder are fine), got %v", got)
	}
}

func TestMissingRepositoryInterfaceIsReported(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	// A feature with a repository package but its Repository interface declared elsewhere.
	write(t, root, "internal/projects/service/ports.go", "package service\n\ntype Repository interface{ Get(string) error }\n")
	write(t, root, "internal/projects/repository/repository.go", "package repository\n\ntype Repository struct{}\n")
	// A feature without a repository package is not judged.
	write(t, root, "internal/tasks/domain/task.go", "package domain\n")

	got, err := archtest.CheckNoRepositoryFakes(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Package != "projects" || !strings.Contains(got[0].Rule, "domain/repository.go") {
		t.Fatalf("want one missing-interface violation for projects, got %v", got)
	}
}

func TestEntityFieldWritesOutsideTheEntityAreRejected(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	write(t, root, "internal/projects/domain/project.go", "package domain\n\ntype Project struct {\n\tID string\n\tName string\n\tVersion int\n}\n\nfunc (p *Project) Rename(n string) { p.Name = n }\n")
	write(t, root, "internal/projects/service/rename.go", "package service\n\nimport \"example.com/x/internal/projects/domain\"\n\nfunc rename(p *domain.Project) { p.Name = \"x\"; p.Version++ }\n")
	write(t, root, "internal/projects/handler/handler.go", "package handler\n\nimport \"example.com/x/internal/projects/domain\"\n\nfunc h(p *domain.Project) { p.Name = \"y\" }\n")
	write(t, root, "internal/projects/repository/mapping.go", "package repository\n\nimport \"example.com/x/internal/projects/domain\"\n\nfunc m(p *domain.Project) { p.Name = \"z\" }\n")
	write(t, root, "internal/projects/service/rename_test.go", "package service\n\nimport \"example.com/x/internal/projects/domain\"\n\nfunc setup(p *domain.Project) { p.Name = \"t\" }\n")

	got, err := archtest.CheckEntityFieldWrites(root)
	if err != nil {
		t.Fatal(err)
	}
	places := map[string]int{}
	for _, v := range got {
		places[v.Package]++
	}
	if places["projects/service/rename.go"] != 2 || places["projects/handler/handler.go"] != 1 || len(got) != 3 {
		t.Fatalf("want 2 writes in rename.go and 1 in the handler (entity file, mapping.go and tests are exempt), got %v", got)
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
	violations = append(violations, archtest.CheckPackageNames(mod, pkgs)...)
	goStmts, err := archtest.CheckNoGoStatements(root)
	if err != nil {
		t.Fatal(err)
	}
	violations = append(violations, goStmts...)
	fakes, err := archtest.CheckNoRepositoryFakes(root)
	if err != nil {
		t.Fatal(err)
	}
	violations = append(violations, fakes...)
	writes, err := archtest.CheckEntityFieldWrites(root)
	if err != nil {
		t.Fatal(err)
	}
	violations = append(violations, writes...)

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
