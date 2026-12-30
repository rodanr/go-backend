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
		{"domain must not import os", archtest.Package{ImportPath: in("notes/domain"), Imports: []string{"os"}}, "pure"},
		{"domain must not import database/sql", archtest.Package{ImportPath: in("notes/domain"), Imports: []string{"database/sql"}}, "pure"},
		{"domain must not import net", archtest.Package{ImportPath: in("notes/domain"), Imports: []string{"net"}}, "pure"},
		{"domain may import net/mail, time, strings and log/slog", archtest.Package{ImportPath: in("notes/domain"), Imports: []string{"net/mail", "time", "strings", "log/slog", "unicode/utf8"}}, ""},
		{"domain must not import net/http", archtest.Package{ImportPath: in("notes/domain"), Imports: []string{"net/http"}}, "net/http"},
		{"domain must not import a third-party library", archtest.Package{ImportPath: in("notes/domain"), Imports: []string{"github.com/jackc/pgx/v5"}}, "domain package may import only"},
		{"domain tests may import anything", archtest.Package{ImportPath: in("notes/domain"), TestImports: []string{in("platform/clock"), in("testutil")}}, ""},
		{"service may import errs, ids, clock, page, its domain and events", archtest.Package{ImportPath: in("notes/service"), Imports: []string{"errors", in("platform/errs"), in("platform/ids"), in("platform/clock"), in("platform/page"), in("notes/domain"), in("notes/events")}}, ""},
		{"service must not import pg", archtest.Package{ImportPath: in("notes/service"), Imports: []string{in("platform/pg")}}, "platform/pg"},
		{"service must not import httpx", archtest.Package{ImportPath: in("notes/service"), Imports: []string{in("platform/httpx")}}, "platform/httpx"},
		{"service must not import generated db code", archtest.Package{ImportPath: in("notes/service"), Imports: []string{in("gen/db/notes")}}, "generated code"},
		{"service must not import generated api code", archtest.Package{ImportPath: in("notes/service"), Imports: []string{in("gen/api")}}, "generated code"},
		{"service must not import net/http", archtest.Package{ImportPath: in("notes/service"), Imports: []string{"net/http"}}, "net/http"},
		{"service must not import integrations", archtest.Package{ImportPath: in("notes/service"), Imports: []string{in("integrations/smtp")}}, "integrations"},
		{"service must not import bootstrap", archtest.Package{ImportPath: in("notes/service"), Imports: []string{in("bootstrap")}}, "bootstrap"},
		{"service must not import its postgres", archtest.Package{ImportPath: in("notes/service"), Imports: []string{in("notes/postgres")}}, "own postgres"},
		{"service must not import its httpapi", archtest.Package{ImportPath: in("notes/service"), Imports: []string{in("notes/httpapi")}}, "own httpapi"},
		{"service must not import its worker", archtest.Package{ImportPath: in("identity/service"), Imports: []string{in("identity/worker")}}, "own worker"},
		{"service may import another feature's events", archtest.Package{ImportPath: in("notes/service"), Imports: []string{in("identity/events")}}, ""},
		{"service must not import another feature's domain", archtest.Package{ImportPath: in("notes/service"), Imports: []string{in("identity/domain")}}, "only through its events"},
		{"service must not import another feature's service", archtest.Package{ImportPath: in("notes/service"), Imports: []string{in("identity/service")}}, "only through its events"},
		{"service tests may use postgres and testutil", archtest.Package{ImportPath: in("notes/service"), XTestImports: []string{in("notes/postgres"), in("testutil")}}, ""},
		{"third-party imports are not judged in service (depguard does that)", archtest.Package{ImportPath: in("notes/service"), Imports: []string{"github.com/jackc/pgx/v5"}}, ""},
		{"worker may import service, domain, events and platform jobs", archtest.Package{ImportPath: in("identity/worker"), Imports: []string{in("identity/service"), in("identity/domain"), in("identity/events"), in("platform/jobs"), in("platform/events")}}, ""},
		{"worker must not import its postgres", archtest.Package{ImportPath: in("identity/worker"), Imports: []string{in("identity/postgres")}}, "worker package must not import its own postgres"},
		{"worker must not import its httpapi", archtest.Package{ImportPath: in("identity/worker"), Imports: []string{in("identity/httpapi")}}, "worker package must not import its own httpapi"},
		{"worker must not import pg", archtest.Package{ImportPath: in("identity/worker"), Imports: []string{in("platform/pg")}}, "platform/pg"},
		{"worker must not import net/http", archtest.Package{ImportPath: in("identity/worker"), Imports: []string{"net/http"}}, "net/http"},
		{"worker must not import integrations", archtest.Package{ImportPath: in("identity/worker"), Imports: []string{in("integrations/smtp")}}, "integrations"},
		{"worker must not import another feature", archtest.Package{ImportPath: in("identity/worker"), Imports: []string{in("notes/service")}}, "only through its events"},
		{"events contract is minimal", archtest.Package{ImportPath: in("notes/events"), Imports: []string{in("platform/errs")}}, "events contract"},
		{"postgres may import its own generated queries, domain and events", archtest.Package{ImportPath: in("notes/postgres"), Imports: []string{in("gen/db/notes"), in("notes/domain"), in("notes/events"), in("platform/pg")}}, ""},
		{"postgres must not import another feature's queries", archtest.Package{ImportPath: in("notes/postgres"), Imports: []string{in("gen/db/identity")}}, "internal/gen/db/<m>"},
		{"postgres must not import another feature", archtest.Package{ImportPath: in("notes/postgres"), Imports: []string{in("identity/domain")}}, "other features"},
		{"postgres must not import service", archtest.Package{ImportPath: in("notes/postgres"), Imports: []string{in("notes/service")}}, "postgres must not import service"},
		{"postgres tests must not import service either", archtest.Package{ImportPath: in("notes/postgres"), XTestImports: []string{in("notes/service")}}, "postgres must not import service"},
		{"postgres must not import httpapi", archtest.Package{ImportPath: in("notes/postgres"), Imports: []string{in("notes/httpapi")}}, "postgres must not import httpapi"},
		{"postgres must not import worker", archtest.Package{ImportPath: in("identity/postgres"), Imports: []string{in("identity/worker")}}, "postgres must not import worker"},
		{"postgres must not import integrations", archtest.Package{ImportPath: in("notes/postgres"), Imports: []string{in("integrations/smtp")}}, "postgres must not import integrations"},
		{"httpapi may import generated api, service, domain and events", archtest.Package{ImportPath: in("notes/httpapi"), Imports: []string{in("gen/api"), in("notes/service"), in("notes/domain"), in("notes/events")}}, ""},
		{"httpapi must not import storage", archtest.Package{ImportPath: in("notes/httpapi"), Imports: []string{in("notes/postgres")}}, "httpapi must not import postgres"},
		{"httpapi must not import generated db code", archtest.Package{ImportPath: in("notes/httpapi"), Imports: []string{in("gen/db/notes")}}, "internal/gen/db/<m>"},
		{"httpapi must not import worker", archtest.Package{ImportPath: in("identity/httpapi"), Imports: []string{in("identity/worker")}}, "httpapi must not import worker"},
		{"httpapi must not import another feature", archtest.Package{ImportPath: in("notes/httpapi"), Imports: []string{in("identity/service")}}, "httpapi must not import other features"},
		{"httpapi must not import integrations", archtest.Package{ImportPath: in("notes/httpapi"), Imports: []string{in("integrations/smtp")}}, "httpapi must not import integrations"},
		{"only httpapi imports generated api", archtest.Package{ImportPath: in("notes/postgres"), Imports: []string{in("gen/api")}}, "internal/gen/api"},
		{"unknown sub-packages are rejected", archtest.Package{ImportPath: in("notes/helpers2"), Imports: []string{in("notes/domain")}}, "only the sub-packages"},
		{"platform must not import a feature", archtest.Package{ImportPath: in("platform/httpx"), Imports: []string{in("identity/domain")}}, "platform packages"},
		{"integration must not import a feature", archtest.Package{ImportPath: in("integrations/smtp"), Imports: []string{in("notes/domain")}}, "integrations must not import"},
		{"only cmd imports bootstrap", archtest.Package{ImportPath: in("notes/httpapi"), Imports: []string{in("bootstrap")}}, "bootstrap"},
		{"cmd may import bootstrap", archtest.Package{ImportPath: mod + "/cmd/app", Imports: []string{in("bootstrap")}}, ""},
		{"apiclient is test-only", archtest.Package{ImportPath: in("bootstrap"), Imports: []string{in("gen/apiclient")}}, "test-only"},
		{"apiclient allowed from tests", archtest.Package{ImportPath: in("bootstrap"), XTestImports: []string{in("gen/apiclient")}}, ""},
		// Hexagonal + CQRS feature rules (internal/features/<m>).
		{"hex domain is pure", archtest.Package{ImportPath: in("features/notes/domain"), Imports: []string{in("platform/errs"), in("platform/ids")}}, ""},
		{"hex domain must not import ports", archtest.Package{ImportPath: in("features/notes/domain"), Imports: []string{in("features/notes/ports")}}, "domain package may import only"},
		{"hex ports may import domain, events and cqrs", archtest.Package{ImportPath: in("features/notes/ports"), Imports: []string{in("features/notes/domain"), in("features/notes/events"), in("platform/cqrs")}}, ""},
		{"hex ports must not import app/command", archtest.Package{ImportPath: in("features/notes/ports"), Imports: []string{in("features/notes/app/command")}}, "ports package may import only"},
		{"hex app/command must not import app/query", archtest.Package{ImportPath: in("features/notes/app/command"), Imports: []string{in("features/notes/app/query")}}, "app/command must not import app/query"},
		{"hex app/query must not import app/command", archtest.Package{ImportPath: in("features/notes/app/query"), Imports: []string{in("features/notes/app/command")}}, "app/query must not import app/command"},
		{"hex app/command must not import infra", archtest.Package{ImportPath: in("features/notes/app/command"), Imports: []string{in("infra/postgres")}}, "app/command must not import infra"},
		{"hex adapters/postgres must not import app/command", archtest.Package{ImportPath: in("features/notes/adapters/postgres"), Imports: []string{in("features/notes/app/command")}}, "adapters/postgres must not import app"},
		{"hex adapters/httpapi may import only ports and gen/api", archtest.Package{ImportPath: in("features/notes/adapters/httpapi"), Imports: []string{in("features/notes/ports"), in("gen/api")}}, ""},
		{"hex adapters/httpapi must not import domain", archtest.Package{ImportPath: in("features/notes/adapters/httpapi"), Imports: []string{in("features/notes/domain")}}, "adapters/httpapi may import only its own ports"},
		{"hex adapters/httpapi must not import adapters/postgres", archtest.Package{ImportPath: in("features/notes/adapters/httpapi"), Imports: []string{in("features/notes/adapters/postgres")}}, "adapters/httpapi may import only its own ports"},
		{"platform must not import infra", archtest.Package{ImportPath: in("platform/events"), Imports: []string{in("infra/river")}}, "platform packages must not import"},
		{"platform must not import pgx", archtest.Package{ImportPath: in("platform/tx"), Imports: []string{"github.com/jackc/pgx/v5"}}, "technology-agnostic"},
		{"platform must not import river", archtest.Package{ImportPath: in("platform/jobs"), Imports: []string{"github.com/riverqueue/river"}}, "technology-agnostic"},
		{"infra must not import features", archtest.Package{ImportPath: in("infra/postgres"), Imports: []string{in("features/notes/domain")}}, "infra adapters must not import"},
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

func TestRequiredPackages(t *testing.T) {
	t.Parallel()

	complete := []archtest.Package{{ImportPath: in("notes/domain")}, {ImportPath: in("notes/service")}, {ImportPath: in("notes/postgres")}, {ImportPath: in("notes/httpapi")}}
	if v := archtest.CheckRequired(mod, complete); len(v) != 0 {
		t.Fatalf("complete feature flagged: %v", v)
	}
	for missing, others := range map[string][]string{
		"httpapi": {"notes/domain", "notes/service", "notes/postgres"},
		"service": {"notes/domain", "notes/httpapi"},
		"domain":  {"notes/service", "notes/httpapi"},
	} {
		var pkgs []archtest.Package
		for _, o := range others {
			pkgs = append(pkgs, archtest.Package{ImportPath: in(o)})
		}
		if v := archtest.CheckRequired(mod, pkgs); len(v) != 1 || !strings.Contains(v[0].Import, missing) || v[0].Fix == "" {
			t.Fatalf("expected one missing %s violation with a fix, got %v", missing, v)
		}
	}
	// A Go package directly in the feature folder is rejected, once.
	loose := append([]archtest.Package{{ImportPath: in("notes")}}, complete...)
	if v := archtest.CheckRequired(mod, loose); len(v) != 1 || !strings.Contains(v[0].Rule, "holds only sub-packages") || v[0].Fix == "" {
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
	// The feature's own Service has the same method names: exempt.
	write(t, root, "internal/projects/service/service.go", "package service\n\ntype Service struct{}\n\nfunc (*Service) Get(string) (string, error) { return \"\", nil }\nfunc (*Service) Save(string) error { return nil }\n")
	write(t, root, "internal/projects/postgres/repository.go", "package postgres\n\ntype Repository struct{}\n\nfunc (*Repository) Get(string) (string, error) { return \"\", nil }\nfunc (*Repository) Save(string) error { return nil }\n")
	write(t, root, "internal/projects/service/service_test.go", "package app_test\n\ntype fakeRepo struct{}\n\nfunc (fakeRepo) Get(string) (string, error) { return \"\", nil }\nfunc (fakeRepo) Save(string) error { return nil }\n")
	// Another feature's real storage has the same method names: not a fake.
	write(t, root, "internal/tasks/domain/repository.go", "package domain\n\ntype Repository interface{ Fetch(string) error }\n")
	write(t, root, "internal/tasks/postgres/repository.go", "package postgres\n\ntype Repository struct{}\n\nfunc (*Repository) Get(string) (string, error) { return \"\", nil }\nfunc (*Repository) Save(string) error { return nil }\n")
	// A non-test fake in the service package is caught; the real Service is exempt.
	write(t, root, "internal/projects/service/memrepo.go", "package service\n\ntype memRepo struct{}\n\nfunc (memRepo) Get(string) (string, error) { return \"\", nil }\nfunc (memRepo) Save(string) error { return nil }\n")
	write(t, root, "internal/projects/service/outbox_test.go", "package app_test\n\ntype recorder struct{}\n\nfunc (recorder) Publish() error { return nil }\n")

	// Embedding the interface and overriding one method is a fake too.
	write(t, root, "internal/projects/service/embedding_test.go", "package app_test\n\nimport \"example.com/x/internal/projects/domain\"\n\ntype partialRepo struct{ domain.Repository }\n\nfunc (partialRepo) Get(string) (string, error) { return \"\", nil }\n")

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
	if len(got) != 3 || !names["type fakeRepo"] || !names["type memRepo"] || !names["type partialRepo"] {
		t.Fatalf("want the fakeRepo, memRepo and partialRepo violations (the real repository, the Service and the outbox recorder are fine), got %v", got)
	}
}

func TestMissingRepositoryInterfaceIsReported(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	// A feature with a postgres package but its Repository interface declared elsewhere.
	write(t, root, "internal/projects/service/ports.go", "package service\n\ntype Repository interface{ Get(string) error }\n")
	write(t, root, "internal/projects/postgres/repository.go", "package postgres\n\ntype Repository struct{}\n")
	// A feature without a postgres package is not judged.
	write(t, root, "internal/tasks/domain/task.go", "package domain\n")

	got, err := archtest.CheckNoRepositoryFakes(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Package != "projects" || !strings.Contains(got[0].Rule, "<m>/domain/repository.go") {
		t.Fatalf("want one missing-interface violation for projects, got %v", got)
	}
}

func TestEntityFieldWritesOutsideTheEntityAreRejected(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	// A real (tiny) feature: the check resolves types, so the fixture must compile.
	write(t, root, "go.mod", "module example.com/x\n\ngo 1.22\n")
	// The entity and a child declared in the entity file; both are protected.
	write(t, root, "internal/projects/domain/project.go", "package domain\n\ntype Line struct{ Qty int }\n\ntype Project struct {\n\tID string\n\tName string\n\tVersion int\n\tLines []Line\n}\n\nfunc (p *Project) Rename(n string) { p.Name = n }\nfunc (p *Project) SetQty(q int) { p.Lines[0].Qty = q }\n")
	write(t, root, "internal/projects/service/service.go", "package service\n\ntype Service struct{}\n")
	// A use case: writing the entity's field is rejected, but an input struct that
	// merely shares the field name is not (this is why the check uses types).
	write(t, root, "internal/projects/service/rename.go", "package service\n\nimport \"example.com/x/internal/projects/domain\"\n\ntype RenameInput struct {\n\tID   string\n\tName string\n}\n\nfunc (s *Service) Rename(in RenameInput, p *domain.Project) {\n\tin.Name = \"input\"\n\tp.Name = in.Name\n\tp.Version++\n}\n")
	write(t, root, "internal/projects/httpapi/handler.go", "package httpapi\n\nimport \"example.com/x/internal/projects/domain\"\n\nfunc h(p *domain.Project) { p.Lines[0].Qty = 5 }\n")
	write(t, root, "internal/projects/postgres/mapping.go", "package postgres\n\nimport \"example.com/x/internal/projects/domain\"\n\nfunc m(p *domain.Project) { p.Name = \"z\" }\n")
	write(t, root, "internal/projects/service/rename_test.go", "package service\n\nimport \"example.com/x/internal/projects/domain\"\n\nfunc setup(p *domain.Project) { p.Name = \"t\" }\n")

	got, err := archtest.CheckEntityFieldWrites(root)
	if err != nil {
		t.Fatal(err)
	}
	places := map[string]int{}
	for _, v := range got {
		places[v.Package]++
	}
	if places["projects/service/rename.go"] != 2 || places["projects/httpapi/handler.go"] != 1 || len(got) != 3 {
		t.Fatalf("want p.Name and p.Version in service/rename.go (not in.Name) and the child write in httpapi (the domain package, mapping.go and tests are exempt), got %v", got)
	}
}

func TestEntityCannotBeBuiltOrOverwrittenOutsideItsPackage(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	write(t, root, "go.mod", "module example.com/x\n\ngo 1.22\n")
	write(t, root, "internal/projects/domain/project.go", "package domain\n\ntype Project struct {\n\tID string\n\tVersion int\n}\n\n// NewProject is the one place a Project is built, so its rules always apply.\nfunc NewProject(id string) *Project { return &Project{ID: id, Version: 1} }\n")
	write(t, root, "internal/projects/service/service.go", "package service\n\ntype Service struct{}\n")
	// Rejected: a literal skips NewProject and its validation; *p = *q overwrites every field.
	write(t, root, "internal/projects/service/bypass.go", "package service\n\nimport \"example.com/x/internal/projects/domain\"\n\nfunc (s *Service) Bypass() *domain.Project { return &domain.Project{ID: \"x\"} }\n\nfunc (s *Service) Overwrite(p, q *domain.Project) { *p = *q }\n")
	// Allowed: reading, passing and returning entities, and calling the constructor.
	write(t, root, "internal/projects/service/ok.go", "package service\n\nimport \"example.com/x/internal/projects/domain\"\n\nfunc (s *Service) Make() *domain.Project { return domain.NewProject(\"y\") }\n\nfunc (s *Service) Pass(p *domain.Project) *domain.Project { return p }\n")
	// Tests may build entities freely.
	write(t, root, "internal/projects/service/bypass_test.go", "package service\n\nimport \"example.com/x/internal/projects/domain\"\n\nfunc fixture() *domain.Project { return &domain.Project{ID: \"t\"} }\n")
	// httpapi may not build one either.
	write(t, root, "internal/projects/httpapi/handler.go", "package httpapi\n\nimport \"example.com/x/internal/projects/domain\"\n\nfunc h() domain.Project { return domain.Project{ID: \"h\"} }\n")
	// Rejected: a pointer to a field is a way to change it without its rules.
	write(t, root, "internal/projects/service/pointer.go", "package service\n\nimport \"example.com/x/internal/projects/domain\"\n\nfunc (s *Service) Alias(p *domain.Project) *int { return &p.Version }\n")

	got, err := archtest.CheckEntityFieldWrites(root)
	if err != nil {
		t.Fatal(err)
	}
	byFile := map[string]int{}
	for _, v := range got {
		byFile[v.Package]++
		if v.Fix == "" {
			t.Fatalf("violation without a fix: %+v", v)
		}
	}
	if len(got) != 4 || byFile["projects/service/bypass.go"] != 2 || byFile["projects/httpapi/handler.go"] != 1 || byFile["projects/service/pointer.go"] != 1 {
		t.Fatalf("want the literal and the overwrite in service/bypass.go and the literal in httpapi rejected (NewProject, ok.go and tests are fine), got %v", got)
	}
}

func TestAFuzzTargetNobodyRunsIsReported(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	write(t, root, "scripts/fuzz.sh", "targets=(\"./internal/a FuzzListed\")\n")
	write(t, root, "internal/a/a_test.go", "package a\n\nfunc FuzzListed(f *testing.F) {}\nfunc FuzzForgotten(f *testing.F) {}\n")

	got, err := archtest.CheckFuzzTargetsAreScripted(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Import != "func FuzzForgotten" || got[0].Fix == "" {
		t.Fatalf("want only FuzzForgotten reported, got %v", got)
	}
}

func TestCrossFeaturePortFakesAreRejected(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	// users is the provider: its Service satisfies the port projects declares.
	write(t, root, "internal/users/service/service.go", "package service\n\ntype Service struct{}\n\nfunc (*Service) IsVerified(string) (bool, error) { return true, nil }\n")
	write(t, root, "internal/projects/service/ports.go", "package service\n\n// Users is satisfied by another feature's Service.\ntype Users interface{ IsVerified(string) (bool, error) }\n\n// Mailer is a third-party port: no other feature implements it.\ntype Mailer interface{ Send(string) error }\n")
	write(t, root, "internal/projects/service/service_test.go", "package app_test\n\ntype fakeUsers struct{}\n\nfunc (fakeUsers) IsVerified(string) (bool, error) { return true, nil }\n\ntype fakeMailer struct{}\n\nfunc (fakeMailer) Send(string) error { return nil }\n")

	got, err := archtest.CheckNoPortFakes(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Import != "type fakeUsers" || got[0].Package != "projects/service/service_test.go" ||
		!strings.Contains(got[0].Rule, "projects.Users") || !strings.Contains(got[0].Fix, "users") {
		t.Fatalf("want only fakeUsers rejected (a fake of the third-party Mailer port is fine), got %v", got)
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
	portFakes, err := archtest.CheckNoPortFakes(root)
	if err != nil {
		t.Fatal(err)
	}
	violations = append(violations, portFakes...)
	fuzz, err := archtest.CheckFuzzTargetsAreScripted(root)
	if err != nil {
		t.Fatal(err)
	}
	violations = append(violations, fuzz...)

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
