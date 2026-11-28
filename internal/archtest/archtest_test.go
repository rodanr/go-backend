package archtest_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"example.com/go-backend/internal/archtest"
)

const mod = "example.com/go-backend"

func in(rel string) string { return mod + "/internal/" + rel }

// TestRulesOnSyntheticPackages proves each rule fires, and that legal imports
// do not, without depending on the current state of the repository.
// staleLayerPath matches the pre-ADR-0015 layer folders in a rule or fix text.
// "/repository.go" (the interface file at the feature root) is fine.
var staleLayerPath = regexp.MustCompile(`/(domain|service|handler)\b|/repository\b[^.]`)

// TestRulesOnSyntheticPackages proves each rule fires, and that legal imports
// do not, without depending on the current state of the repository.
func TestRulesOnSyntheticPackages(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		pkg  archtest.Package
		want string // substring of the expected rule; empty means no violation
	}{
		{"root may import errs, ids, clock, page and its own events", archtest.Package{ImportPath: in("notes"), Imports: []string{"errors", in("platform/errs"), in("platform/ids"), in("platform/clock"), in("platform/page"), in("notes/events")}}, ""},
		{"root must not import pg", archtest.Package{ImportPath: in("notes"), Imports: []string{in("platform/pg")}}, "platform/pg"},
		{"root must not import httpx", archtest.Package{ImportPath: in("notes"), Imports: []string{in("platform/httpx")}}, "platform/httpx"},
		{"root must not import generated db code", archtest.Package{ImportPath: in("notes"), Imports: []string{in("gen/db/notes")}}, "generated code"},
		{"root must not import generated api code", archtest.Package{ImportPath: in("notes"), Imports: []string{in("gen/api")}}, "generated code"},
		{"root must not import net/http", archtest.Package{ImportPath: in("notes"), Imports: []string{"net/http"}}, "net/http"},
		{"root must not import integrations", archtest.Package{ImportPath: in("notes"), Imports: []string{in("integrations/smtp")}}, "integrations"},
		{"root must not import bootstrap", archtest.Package{ImportPath: in("notes"), Imports: []string{in("bootstrap")}}, "bootstrap"},
		{"root must not import its postgres", archtest.Package{ImportPath: in("notes"), Imports: []string{in("notes/postgres")}}, "own postgres"},
		{"root must not import its httpapi", archtest.Package{ImportPath: in("notes"), Imports: []string{in("notes/httpapi")}}, "own httpapi"},
		{"root must not import its worker", archtest.Package{ImportPath: in("identity"), Imports: []string{in("identity/worker")}}, "own worker"},
		{"root may import another feature's events", archtest.Package{ImportPath: in("notes"), Imports: []string{in("identity/events")}}, ""},
		{"root must not import another feature", archtest.Package{ImportPath: in("notes"), Imports: []string{in("identity")}}, "only through its events"},
		{"root must not import another feature's storage", archtest.Package{ImportPath: in("notes"), Imports: []string{in("identity/postgres")}}, "only through its events"},
		{"root tests may use postgres and testutil", archtest.Package{ImportPath: in("notes"), XTestImports: []string{in("notes/postgres"), in("testutil")}}, ""},
		{"third-party imports are not judged in the root (depguard does that)", archtest.Package{ImportPath: in("notes"), Imports: []string{"github.com/jackc/pgx/v5"}}, ""},
		{"worker may import root, events and platform jobs", archtest.Package{ImportPath: in("identity/worker"), Imports: []string{in("identity"), in("identity/events"), in("platform/jobs"), in("platform/events")}}, ""},
		{"worker must not import its postgres", archtest.Package{ImportPath: in("identity/worker"), Imports: []string{in("identity/postgres")}}, "worker package must not import its own postgres"},
		{"worker must not import its httpapi", archtest.Package{ImportPath: in("identity/worker"), Imports: []string{in("identity/httpapi")}}, "worker package must not import its own httpapi"},
		{"worker must not import pg", archtest.Package{ImportPath: in("identity/worker"), Imports: []string{in("platform/pg")}}, "platform/pg"},
		{"worker must not import net/http", archtest.Package{ImportPath: in("identity/worker"), Imports: []string{"net/http"}}, "net/http"},
		{"worker must not import integrations", archtest.Package{ImportPath: in("identity/worker"), Imports: []string{in("integrations/smtp")}}, "integrations"},
		{"worker must not import another feature", archtest.Package{ImportPath: in("identity/worker"), Imports: []string{in("notes")}}, "only through its events"},
		{"events contract is minimal", archtest.Package{ImportPath: in("notes/events"), Imports: []string{in("platform/errs")}}, "events contract"},
		{"postgres may import its own generated queries, root and events", archtest.Package{ImportPath: in("notes/postgres"), Imports: []string{in("gen/db/notes"), in("notes"), in("notes/events"), in("platform/pg")}}, ""},
		{"postgres must not import another feature's queries", archtest.Package{ImportPath: in("notes/postgres"), Imports: []string{in("gen/db/identity")}}, "internal/gen/db/<m>"},
		{"postgres must not import another feature", archtest.Package{ImportPath: in("notes/postgres"), Imports: []string{in("identity")}}, "other features"},
		{"postgres must not import httpapi", archtest.Package{ImportPath: in("notes/postgres"), Imports: []string{in("notes/httpapi")}}, "postgres must not import httpapi"},
		{"postgres must not import worker", archtest.Package{ImportPath: in("identity/postgres"), Imports: []string{in("identity/worker")}}, "postgres must not import worker"},
		{"postgres must not import integrations", archtest.Package{ImportPath: in("notes/postgres"), Imports: []string{in("integrations/smtp")}}, "postgres must not import integrations"},
		{"httpapi may import generated api, root and events", archtest.Package{ImportPath: in("notes/httpapi"), Imports: []string{in("gen/api"), in("notes"), in("notes/events")}}, ""},
		{"httpapi must not import storage", archtest.Package{ImportPath: in("notes/httpapi"), Imports: []string{in("notes/postgres")}}, "httpapi must not import postgres"},
		{"httpapi must not import generated db code", archtest.Package{ImportPath: in("notes/httpapi"), Imports: []string{in("gen/db/notes")}}, "internal/gen/db/<m>"},
		{"httpapi must not import worker", archtest.Package{ImportPath: in("identity/httpapi"), Imports: []string{in("identity/worker")}}, "httpapi must not import worker"},
		{"httpapi must not import another feature", archtest.Package{ImportPath: in("notes/httpapi"), Imports: []string{in("identity")}}, "httpapi must not import other features"},
		{"httpapi must not import integrations", archtest.Package{ImportPath: in("notes/httpapi"), Imports: []string{in("integrations/smtp")}}, "httpapi must not import integrations"},
		{"only httpapi imports generated api", archtest.Package{ImportPath: in("notes/postgres"), Imports: []string{in("gen/api")}}, "internal/gen/api"},
		{"unknown sub-packages are rejected", archtest.Package{ImportPath: in("notes/app"), Imports: []string{in("notes")}}, "only its root package"},
		{"the old layer folders are rejected", archtest.Package{ImportPath: in("notes/service"), Imports: []string{in("notes")}}, "only its root package"},
		{"platform must not import a feature", archtest.Package{ImportPath: in("platform/httpx"), Imports: []string{in("identity")}}, "platform packages"},
		{"integration must not import a feature", archtest.Package{ImportPath: in("integrations/smtp"), Imports: []string{in("notes")}}, "integrations must not import"},
		{"only cmd imports bootstrap", archtest.Package{ImportPath: in("notes/httpapi"), Imports: []string{in("bootstrap")}}, "bootstrap"},
		{"cmd may import bootstrap", archtest.Package{ImportPath: mod + "/cmd/app", Imports: []string{in("bootstrap")}}, ""},
		{"apiclient is test-only", archtest.Package{ImportPath: in("bootstrap"), Imports: []string{in("gen/apiclient")}}, "test-only"},
		{"apiclient allowed from tests", archtest.Package{ImportPath: in("bootstrap"), XTestImports: []string{in("gen/apiclient")}}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := archtest.Check(mod, []archtest.Package{tt.pkg})
			for _, v := range got {
				// Rule and fix texts are the instructions an agent follows, so
				// they must name today's folders, never the old layers.
				if m := staleLayerPath.FindString(v.Rule + " " + v.Fix); m != "" {
					t.Errorf("violation text names an old layer path %q: %v", m, v)
				}
			}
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

	got := archtest.Check(mod, []archtest.Package{{ImportPath: in("notes"), Imports: []string{"net/http", in("gen/api")}}})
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

	complete := []archtest.Package{{ImportPath: in("notes")}, {ImportPath: in("notes/postgres")}, {ImportPath: in("notes/httpapi")}}
	if v := archtest.CheckRequired(mod, complete); len(v) != 0 {
		t.Fatalf("complete feature flagged: %v", v)
	}
	noHTTP := []archtest.Package{{ImportPath: in("notes")}, {ImportPath: in("notes/postgres")}}
	if v := archtest.CheckRequired(mod, noHTTP); len(v) != 1 || !strings.Contains(v[0].Import, "httpapi") || v[0].Fix == "" {
		t.Fatalf("expected one missing httpapi violation, got %v", v)
	}
	noRoot := []archtest.Package{{ImportPath: in("notes/postgres")}, {ImportPath: in("notes/httpapi")}}
	if v := archtest.CheckRequired(mod, noRoot); len(v) != 1 || !strings.Contains(v[0].Import, "root") || v[0].Fix == "" {
		t.Fatalf("expected one missing root package violation, got %v", v)
	}
	// Go files at the feature root are the new normal, not a violation.
	if v := archtest.CheckRequired(mod, []archtest.Package{{ImportPath: in("platform/errs")}}); len(v) != 0 {
		t.Fatalf("platform is not a feature: %v", v)
	}
}

// TestPackageNames proves packages named after what they hold (util, common,
// helpers, models) are rejected anywhere under internal/, cmd/ and tools/.
func TestPackageNames(t *testing.T) {
	t.Parallel()

	ok := []archtest.Package{{ImportPath: in("notes")}, {ImportPath: in("platform/httpx")}, {ImportPath: mod + "/cmd/app"}}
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

const repositoryIface = `package projects

type Repository interface {
	Get(id string) (string, error)
	Save(v string) error
}
`

func TestRepositoryFakesAreRejected(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	write(t, root, "internal/projects/repository.go", repositoryIface)
	// The feature's own Service has the same method names: exempt.
	write(t, root, "internal/projects/service.go", "package projects\n\ntype Service struct{}\n\nfunc (*Service) Get(string) (string, error) { return \"\", nil }\nfunc (*Service) Save(string) error { return nil }\n")
	write(t, root, "internal/projects/postgres/repository.go", "package postgres\n\ntype Repository struct{}\n\nfunc (*Repository) Get(string) (string, error) { return \"\", nil }\nfunc (*Repository) Save(string) error { return nil }\n")
	write(t, root, "internal/projects/service_test.go", "package projects_test\n\ntype fakeRepo struct{}\n\nfunc (fakeRepo) Get(string) (string, error) { return \"\", nil }\nfunc (fakeRepo) Save(string) error { return nil }\n")
	// Another feature's real storage has the same method names: not a fake.
	write(t, root, "internal/tasks/repository.go", "package tasks\n\ntype Repository interface{ Fetch(string) error }\n")
	write(t, root, "internal/tasks/postgres/repository.go", "package postgres\n\ntype Repository struct{}\n\nfunc (*Repository) Get(string) (string, error) { return \"\", nil }\nfunc (*Repository) Save(string) error { return nil }\n")
	// A non-test fake in the root package is caught; the real Service is exempt.
	write(t, root, "internal/projects/memrepo.go", "package projects\n\ntype memRepo struct{}\n\nfunc (memRepo) Get(string) (string, error) { return \"\", nil }\nfunc (memRepo) Save(string) error { return nil }\n")
	write(t, root, "internal/projects/outbox_test.go", "package projects_test\n\ntype recorder struct{}\n\nfunc (recorder) Publish() error { return nil }\n")

	got, err := archtest.CheckNoRepositoryFakes(root)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, v := range got {
		names[v.Import] = true
		if v.Fix == "" || staleLayerPath.MatchString(v.Rule+" "+v.Fix) {
			t.Fatalf("violation without a current fix: %+v", v)
		}
	}
	if len(got) != 2 || !names["type fakeRepo"] || !names["type memRepo"] {
		t.Fatalf("want the fakeRepo and memRepo violations (the real repository, the Service and the outbox recorder are fine), got %v", got)
	}
}

func TestMissingRepositoryInterfaceIsReported(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	// A feature with a postgres package but its Repository interface declared elsewhere.
	write(t, root, "internal/projects/ports.go", "package projects\n\ntype Repository interface{ Get(string) error }\n")
	write(t, root, "internal/projects/postgres/repository.go", "package postgres\n\ntype Repository struct{}\n")
	// A feature without a postgres package is not judged.
	write(t, root, "internal/tasks/task.go", "package tasks\n")

	got, err := archtest.CheckNoRepositoryFakes(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Package != "projects" || !strings.Contains(got[0].Rule, "<m>/repository.go") {
		t.Fatalf("want one missing-interface violation for projects, got %v", got)
	}
}

func TestEntityFieldWritesOutsideTheEntityAreRejected(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	// A real (tiny) module: the check resolves types, so the fixture must compile.
	write(t, root, "go.mod", "module example.com/x\n\ngo 1.22\n")
	// The entity and a child declared in the entity file; both are protected.
	write(t, root, "internal/projects/project.go", "package projects\n\ntype Line struct{ Qty int }\n\ntype Project struct {\n\tID string\n\tName string\n\tVersion int\n\tLines []Line\n}\n\nfunc (p *Project) Rename(n string) { p.Name = n }\nfunc (p *Project) SetQty(q int) { p.Lines[0].Qty = q }\n")
	write(t, root, "internal/projects/service.go", "package projects\n\ntype Service struct{}\n")
	// A use case: writing the entity's field is rejected, but an input struct that
	// merely shares the field name is not (this is why the check uses types).
	write(t, root, "internal/projects/rename.go", "package projects\n\ntype RenameInput struct {\n\tID   string\n\tName string\n}\n\nfunc (s *Service) Rename(in RenameInput, p *Project) {\n\tin.Name = \"input\"\n\tp.Name = in.Name\n\tp.Version++\n}\n")
	write(t, root, "internal/projects/httpapi/handler.go", "package httpapi\n\nimport \"example.com/x/internal/projects\"\n\nfunc h(p *projects.Project) { p.Lines[0].Qty = 5 }\n")
	write(t, root, "internal/projects/postgres/mapping.go", "package postgres\n\nimport \"example.com/x/internal/projects\"\n\nfunc m(p *projects.Project) { p.Name = \"z\" }\n")
	write(t, root, "internal/projects/rename_test.go", "package projects\n\nfunc setup(p *Project) { p.Name = \"t\" }\n")

	got, err := archtest.CheckEntityFieldWrites(root)
	if err != nil {
		t.Fatal(err)
	}
	places := map[string]int{}
	for _, v := range got {
		places[v.Package]++
		if staleLayerPath.MatchString(v.Rule + " " + v.Fix) {
			t.Fatalf("violation text names an old layer path: %+v", v)
		}
	}
	if places["projects/rename.go"] != 2 || places["projects/httpapi/handler.go"] != 1 || len(got) != 3 {
		t.Fatalf("want p.Name and p.Version in rename.go (not in.Name) and the child write in httpapi (the entity file, mapping.go and tests are exempt), got %v", got)
	}
}

func TestEntityCannotBeBuiltOrOverwrittenOutsideItsFile(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	write(t, root, "go.mod", "module example.com/x\n\ngo 1.22\n")
	write(t, root, "internal/projects/project.go", "package projects\n\ntype Project struct {\n\tID string\n\tVersion int\n}\n\n// NewProject is the one place a Project is built, so its rules always apply.\nfunc NewProject(id string) *Project { return &Project{ID: id, Version: 1} }\n")
	write(t, root, "internal/projects/service.go", "package projects\n\ntype Service struct{}\n")
	// Rejected: a literal skips NewProject and its validation; *p = *q overwrites every field.
	write(t, root, "internal/projects/bypass.go", "package projects\n\nfunc (s *Service) Bypass() *Project { return &Project{ID: \"x\"} }\n\nfunc (s *Service) Overwrite(p, q *Project) { *p = *q }\n")
	// Allowed: reading, passing and returning entities, and calling the constructor.
	write(t, root, "internal/projects/ok.go", "package projects\n\nfunc (s *Service) Make() *Project { return NewProject(\"y\") }\n\nfunc (s *Service) Pass(p *Project) *Project { return p }\n")
	// Tests may build entities freely.
	write(t, root, "internal/projects/bypass_test.go", "package projects\n\nfunc fixture() *Project { return &Project{ID: \"t\"} }\n")
	// httpapi may not build one either.
	write(t, root, "internal/projects/httpapi/handler.go", "package httpapi\n\nimport \"example.com/x/internal/projects\"\n\nfunc h() projects.Project { return projects.Project{ID: \"h\"} }\n")

	got, err := archtest.CheckEntityFieldWrites(root)
	if err != nil {
		t.Fatal(err)
	}
	byFile := map[string]int{}
	for _, v := range got {
		byFile[v.Package]++
		if v.Fix == "" || staleLayerPath.MatchString(v.Rule+" "+v.Fix) {
			t.Fatalf("violation without a current fix: %+v", v)
		}
	}
	if len(got) != 3 || byFile["projects/bypass.go"] != 2 || byFile["projects/httpapi/handler.go"] != 1 {
		t.Fatalf("want the literal and the overwrite in bypass.go and the literal in httpapi rejected (NewProject, ok.go and tests are fine), got %v", got)
	}
}

func TestEntityFilesHoldNoUseCases(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	write(t, root, "go.mod", "module example.com/x\n\ngo 1.22\n")
	write(t, root, "internal/projects/service.go", "package projects\n\ntype Service struct{}\n")
	// A use case written inside the entity file would also escape the purity rule.
	write(t, root, "internal/projects/project.go", "package projects\n\ntype Project struct {\n\tID string\n\tVersion int\n}\n\nfunc (s *Service) Archive(p *Project) {}\n")
	write(t, root, "internal/tasks/task.go", "package tasks\n\ntype Task struct {\n\tID string\n\tVersion int\n}\n\nfunc (t *Task) Done() {}\n")

	got, err := archtest.CheckEntityFieldWrites(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Package != "projects/project.go" || !strings.Contains(got[0].Rule, "entity file") || got[0].Fix == "" {
		t.Fatalf("want only the Service method in the projects entity file rejected, got %v", got)
	}
}

func TestCrossFeaturePortFakesAreRejected(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	// users is the provider: its Service satisfies the port projects declares.
	write(t, root, "internal/users/service.go", "package users\n\ntype Service struct{}\n\nfunc (*Service) IsVerified(string) (bool, error) { return true, nil }\n")
	write(t, root, "internal/projects/ports.go", "package projects\n\n// Users is satisfied by another feature's Service.\ntype Users interface{ IsVerified(string) (bool, error) }\n\n// Mailer is a third-party port: no other feature implements it.\ntype Mailer interface{ Send(string) error }\n")
	write(t, root, "internal/projects/service_test.go", "package projects_test\n\ntype fakeUsers struct{}\n\nfunc (fakeUsers) IsVerified(string) (bool, error) { return true, nil }\n\ntype fakeMailer struct{}\n\nfunc (fakeMailer) Send(string) error { return nil }\n")

	got, err := archtest.CheckNoPortFakes(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Import != "type fakeUsers" || got[0].Package != "projects/service_test.go" ||
		!strings.Contains(got[0].Rule, "projects.Users") || !strings.Contains(got[0].Fix, "users") {
		t.Fatalf("want only fakeUsers rejected (a fake of the third-party Mailer port is fine), got %v", got)
	}
	if staleLayerPath.MatchString(got[0].Rule + " " + got[0].Fix) {
		t.Fatalf("violation text names an old layer path: %+v", got[0])
	}
}

func TestPureRootFilesImportOnlyPureDependencies(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	// An entity (ID + Version) may import the standard library, errs, ids and its own events.
	write(t, root, "internal/projects/project.go", "package projects\n\nimport (\n\t\"time\"\n\n\t\"example.com/x/internal/platform/errs\"\n\t\"example.com/x/internal/platform/ids\"\n\t\"example.com/x/internal/projects/events\"\n)\n\nvar _ = []any{time.Time{}, errs.ErrNotFound, ids.ID{}, events.Type}\n\ntype Project struct {\n\tID string\n\tVersion int\n}\n")
	// A use case file (it has a Service method) may import the clock.
	write(t, root, "internal/projects/create.go", "package projects\n\nimport \"example.com/x/internal/platform/clock\"\n\nvar _ clock.Clock\n\nfunc (s *Service) Create() {}\n")
	write(t, root, "internal/projects/service.go", "package projects\n\ntype Service struct{}\n")
	// A second entity file that reads the clock and pulls in pgx is rejected.
	write(t, root, "internal/projects/task.go", "package projects\n\nimport (\n\t\"example.com/x/internal/platform/clock\"\n\t\"github.com/jackc/pgx/v5\"\n)\n\nvar _ clock.Clock\nvar _ pgx.Tx\n\ntype Task struct {\n\tID string\n\tVersion int\n}\n")
	// A value object is not an entity (no ID/Version) but is still pure: no Service method, so no clock.
	write(t, root, "internal/projects/price.go", "package projects\n\nimport \"example.com/x/internal/platform/clock\"\n\nvar _ clock.Clock\n\ntype Price struct{ Cents int64 }\n")
	// Tests are exempt.
	write(t, root, "internal/projects/task_test.go", "package projects\n\nimport \"example.com/x/internal/platform/clock\"\n\nvar _ clock.Clock\n")

	got, err := archtest.CheckEntityImports(root)
	if err != nil {
		t.Fatal(err)
	}
	byFile := map[string]int{}
	for _, v := range got {
		byFile[v.Package]++
		if v.Fix == "" || staleLayerPath.MatchString(v.Rule+" "+v.Fix) {
			t.Fatalf("violation without a current fix: %+v", v)
		}
	}
	if len(got) != 3 || byFile["projects/task.go"] != 2 || byFile["projects/price.go"] != 1 {
		t.Fatalf("want the clock and pgx imports of task.go and the clock import of price.go rejected, nothing else (project.go is pure, create.go is a use case file), got %v", got)
	}
}

func TestPostgresMayNotUseTheService(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	write(t, root, "internal/projects/service.go", "package projects\n\ntype Service struct{}\n\nfunc NewService() *Service { return nil }\n\ntype Project struct{ ID string }\n")
	// Allowed: the entity and constructors used for mapping.
	write(t, root, "internal/projects/postgres/mapping.go", "package postgres\n\nimport \"example.com/x/internal/projects\"\n\nfunc m() projects.Project { return projects.Project{} }\n")
	// Rejected: reaching into the use cases.
	write(t, root, "internal/projects/postgres/repository.go", "package postgres\n\nimport p \"example.com/x/internal/projects\"\n\nvar _ *p.Service\n\nfunc f() { _ = p.NewService() }\n")
	// Tests are exempt.
	write(t, root, "internal/projects/postgres/repository_test.go", "package postgres_test\n\nimport \"example.com/x/internal/projects\"\n\nvar _ *projects.Service\n")

	got, err := archtest.CheckPostgresIsStorageOnly(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("want the Service and NewService references in repository.go rejected, got %v", got)
	}
	for _, v := range got {
		if v.Package != "projects/postgres/repository.go" || v.Fix == "" || staleLayerPath.MatchString(v.Rule+" "+v.Fix) {
			t.Fatalf("unexpected violation: %+v", v)
		}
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
	entityImports, err := archtest.CheckEntityImports(root)
	if err != nil {
		t.Fatal(err)
	}
	violations = append(violations, entityImports...)
	storageOnly, err := archtest.CheckPostgresIsStorageOnly(root)
	if err != nil {
		t.Fatal(err)
	}
	violations = append(violations, storageOnly...)
	portFakes, err := archtest.CheckNoPortFakes(root)
	if err != nil {
		t.Fatal(err)
	}
	violations = append(violations, portFakes...)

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
