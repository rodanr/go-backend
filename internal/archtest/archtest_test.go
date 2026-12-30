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
		// Hexagonal + CQRS feature rules (internal/features/<m>).
		{"domain may import stdlib, errs and ids", archtest.Package{ImportPath: in("features/notes/domain"), Imports: []string{"errors", "time", "strings", "log/slog", "unicode/utf8", in("platform/errs"), in("platform/ids")}}, ""},
		{"domain must not import clock", archtest.Package{ImportPath: in("features/notes/domain"), Imports: []string{in("platform/clock")}}, "domain package may import only"},
		{"domain must not import jobs", archtest.Package{ImportPath: in("features/identity/domain"), Imports: []string{in("platform/jobs")}}, "domain package may import only"},
		{"domain must not import ports", archtest.Package{ImportPath: in("features/notes/domain"), Imports: []string{in("features/notes/ports")}}, "domain package may import only"},
		{"domain must not import os", archtest.Package{ImportPath: in("features/notes/domain"), Imports: []string{"os"}}, "pure"},
		{"domain must not import database/sql", archtest.Package{ImportPath: in("features/notes/domain"), Imports: []string{"database/sql"}}, "pure"},
		{"domain must not import net", archtest.Package{ImportPath: in("features/notes/domain"), Imports: []string{"net"}}, "pure"},
		{"domain must not import net/http", archtest.Package{ImportPath: in("features/notes/domain"), Imports: []string{"net/http"}}, "net/http"},
		{"domain must not import a third-party library", archtest.Package{ImportPath: in("features/notes/domain"), Imports: []string{"github.com/jackc/pgx/v5"}}, "domain package may import only"},
		{"domain tests may import anything", archtest.Package{ImportPath: in("features/notes/domain"), TestImports: []string{in("platform/clock"), in("testutil")}}, ""},

		{"ports may import domain, events and cqrs", archtest.Package{ImportPath: in("features/notes/ports"), Imports: []string{in("features/notes/domain"), in("features/notes/events"), in("platform/cqrs"), in("platform/ids")}}, ""},
		{"ports must not import app/command", archtest.Package{ImportPath: in("features/notes/ports"), Imports: []string{in("features/notes/app/command")}}, "ports package may import only"},
		{"ports must not import net/http", archtest.Package{ImportPath: in("features/notes/ports"), Imports: []string{"net/http"}}, "net/http"},
		{"ports must not import pgx", archtest.Package{ImportPath: in("features/notes/ports"), Imports: []string{"github.com/jackc/pgx/v5"}}, "database or queue drivers"},

		{"app/command may import domain, ports, events and pure platform", archtest.Package{ImportPath: in("features/notes/app/command"), Imports: []string{in("features/notes/domain"), in("features/notes/ports"), in("features/notes/events"), in("platform/tx"), in("platform/clock")}}, ""},
		{"app/command must not import app/query", archtest.Package{ImportPath: in("features/notes/app/command"), Imports: []string{in("features/notes/app/query")}}, "app/command must not import app/query"},
		{"app/command must not import adapters/postgres", archtest.Package{ImportPath: in("features/notes/app/command"), Imports: []string{in("features/notes/adapters/postgres")}}, "app/command must not import app/query or adapters"},
		{"app/command must not import infra", archtest.Package{ImportPath: in("features/notes/app/command"), Imports: []string{in("infra/postgres")}}, "app/command must not import infra"},
		{"app/command must not import net/http", archtest.Package{ImportPath: in("features/notes/app/command"), Imports: []string{"net/http"}}, "net/http"},
		{"app/command must not import httpx", archtest.Package{ImportPath: in("features/notes/app/command"), Imports: []string{in("platform/httpx")}}, "platform/httpx"},
		{"app/command must not import generated db", archtest.Package{ImportPath: in("features/notes/app/command"), Imports: []string{in("gen/db/notes")}}, "internal/gen/db/<m>"},
		{"app/command must not import another feature's domain", archtest.Package{ImportPath: in("features/notes/app/command"), Imports: []string{in("features/identity/domain")}}, "only through its events"},
		{"app/command may import another feature's events", archtest.Package{ImportPath: in("features/notes/app/command"), Imports: []string{in("features/identity/events")}}, ""},

		{"app/query must not import app/command", archtest.Package{ImportPath: in("features/notes/app/query"), Imports: []string{in("features/notes/app/command")}}, "app/query must not import app/command"},
		{"app/query must not import infra", archtest.Package{ImportPath: in("features/notes/app/query"), Imports: []string{in("infra/postgres")}}, "app/query must not import infra"},
		{"app/query must not import pgx", archtest.Package{ImportPath: in("features/notes/app/query"), Imports: []string{"github.com/jackc/pgx/v5"}}, "database or queue drivers"},

		{"adapters/postgres may import its own generated queries, domain, ports and infra/postgres", archtest.Package{ImportPath: in("features/notes/adapters/postgres"), Imports: []string{in("gen/db/notes"), in("features/notes/domain"), in("features/notes/ports"), in("infra/postgres")}}, ""},
		{"adapters/postgres must not import another feature's queries", archtest.Package{ImportPath: in("features/notes/adapters/postgres"), Imports: []string{in("gen/db/identity")}}, "internal/gen/db/<m>"},
		{"adapters/postgres must not import app/command", archtest.Package{ImportPath: in("features/notes/adapters/postgres"), Imports: []string{in("features/notes/app/command")}}, "adapters/postgres must not import app"},
		{"adapters/postgres tests must not import app/command either", archtest.Package{ImportPath: in("features/notes/adapters/postgres"), XTestImports: []string{in("features/notes/app/command")}}, "adapters/postgres must not import app"},
		{"adapters/postgres must not import adapters/httpapi", archtest.Package{ImportPath: in("features/notes/adapters/postgres"), Imports: []string{in("features/notes/adapters/httpapi")}}, "adapters/postgres must not import app, httpapi or worker"},
		{"adapters/postgres must not import generated api", archtest.Package{ImportPath: in("features/notes/adapters/postgres"), Imports: []string{in("gen/api")}}, "internal/gen/api"},

		{"adapters/httpapi may import only ports and gen/api", archtest.Package{ImportPath: in("features/notes/adapters/httpapi"), Imports: []string{in("features/notes/ports"), in("gen/api")}}, ""},
		{"adapters/httpapi must not import domain", archtest.Package{ImportPath: in("features/notes/adapters/httpapi"), Imports: []string{in("features/notes/domain")}}, "adapters/httpapi may import only its own ports"},
		{"adapters/httpapi must not import adapters/postgres", archtest.Package{ImportPath: in("features/notes/adapters/httpapi"), Imports: []string{in("features/notes/adapters/postgres")}}, "adapters/httpapi may import only its own ports"},
		{"adapters/httpapi must not import pgx", archtest.Package{ImportPath: in("features/notes/adapters/httpapi"), Imports: []string{"github.com/jackc/pgx/v5"}}, "database or queue drivers"},
		{"adapters/httpapi must not import river", archtest.Package{ImportPath: in("features/notes/adapters/httpapi"), Imports: []string{"github.com/riverqueue/river"}}, "database or queue drivers"},

		{"adapters/worker may import ports and another feature's events", archtest.Package{ImportPath: in("features/notes/adapters/worker"), Imports: []string{in("features/notes/ports"), in("features/identity/events"), in("platform/events")}}, ""},
		{"adapters/worker must not import domain", archtest.Package{ImportPath: in("features/notes/adapters/worker"), Imports: []string{in("features/notes/domain")}}, "adapters/worker may import only its own ports"},
		{"adapters/worker must not import river directly", archtest.Package{ImportPath: in("features/notes/adapters/worker"), Imports: []string{"github.com/riverqueue/river"}}, "database or queue drivers"},
		{"adapters/worker must not import net/http", archtest.Package{ImportPath: in("features/notes/adapters/worker"), Imports: []string{"net/http"}}, "net/http"},

		{"events contract is minimal", archtest.Package{ImportPath: in("features/notes/events"), Imports: []string{in("platform/errs")}}, "events contract"},
		{"events must not import pgx", archtest.Package{ImportPath: in("features/notes/events"), Imports: []string{"github.com/jackc/pgx/v5"}}, "database or queue drivers"},
		{"unknown feature sub-packages are rejected", archtest.Package{ImportPath: in("features/notes/misc2"), Imports: []string{in("features/notes/domain")}}, "Hexagonal feature has only"},

		{"platform must not import a feature", archtest.Package{ImportPath: in("platform/httpx"), Imports: []string{in("features/identity/domain")}}, "platform packages"},
		{"platform must not import infra", archtest.Package{ImportPath: in("platform/events"), Imports: []string{in("infra/river")}}, "platform packages must not import"},
		{"platform must not import pgx", archtest.Package{ImportPath: in("platform/tx"), Imports: []string{"github.com/jackc/pgx/v5"}}, "technology-agnostic"},
		{"platform must not import river", archtest.Package{ImportPath: in("platform/jobs"), Imports: []string{"github.com/riverqueue/river"}}, "technology-agnostic"},
		{"infra must not import features", archtest.Package{ImportPath: in("infra/postgres"), Imports: []string{in("features/notes/domain")}}, "infra adapters must not import"},
		{"only cmd imports bootstrap", archtest.Package{ImportPath: in("features/notes/adapters/httpapi"), Imports: []string{in("bootstrap")}}, "bootstrap"},
		{"cmd may import bootstrap", archtest.Package{ImportPath: mod + "/cmd/app", Imports: []string{in("bootstrap")}}, ""},
		{"apiclient is test-only", archtest.Package{ImportPath: in("bootstrap"), Imports: []string{in("gen/apiclient")}}, "test-only"},
		{"apiclient allowed from tests", archtest.Package{ImportPath: in("bootstrap"), XTestImports: []string{in("gen/apiclient")}}, ""},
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

	got := archtest.Check(mod, []archtest.Package{{ImportPath: in("features/notes/app/command"), Imports: []string{"net/http", in("gen/api")}}})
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

	complete := []archtest.Package{
		{ImportPath: in("features/notes/domain")},
		{ImportPath: in("features/notes/ports")},
		{ImportPath: in("features/notes/app/command")},
		{ImportPath: in("features/notes/app/query")},
		{ImportPath: in("features/notes/adapters/httpapi")},
	}
	if v := archtest.CheckRequired(mod, complete); len(v) != 0 {
		t.Fatalf("complete feature flagged: %v", v)
	}
	for missing, idx := range map[string]int{
		"domain":           0,
		"ports":            1,
		"app/command":      2,
		"app/query":        3,
		"adapters/httpapi": 4,
	} {
		var pkgs []archtest.Package
		for i, p := range complete {
			if i != idx {
				pkgs = append(pkgs, p)
			}
		}
		if v := archtest.CheckRequired(mod, pkgs); len(v) != 1 || !strings.Contains(v[0].Import, missing) || v[0].Fix == "" {
			t.Fatalf("expected one missing %s violation with a fix, got %v", missing, v)
		}
	}
	// A Go package directly in the feature folder is rejected, once.
	loose := append([]archtest.Package{{ImportPath: in("features/notes")}}, complete...)
	if v := archtest.CheckRequired(mod, loose); len(v) != 1 || !strings.Contains(v[0].Rule, "holds only sub-packages") || v[0].Fix == "" {
		t.Fatalf("expected one feature-folder violation, got %v", v)
	}
	// A stray package directly under internal/ (outside internal/features/) is rejected.
	if v := archtest.CheckRequired(mod, []archtest.Package{{ImportPath: in("orders/domain")}}); len(v) != 1 || !strings.Contains(v[0].Rule, "internal/features/<name>/") {
		t.Fatalf("expected stray internal/orders violation, got %v", v)
	}
	if v := archtest.CheckRequired(mod, []archtest.Package{{ImportPath: in("platform/errs")}}); len(v) != 0 {
		t.Fatalf("platform is not a feature: %v", v)
	}
}

// TestPackageNames proves packages named after what they hold (util, common,
// helpers, models) are rejected anywhere under internal/, cmd/ and tools/.
func TestPackageNames(t *testing.T) {
	t.Parallel()

	ok := []archtest.Package{{ImportPath: in("features/notes/domain")}, {ImportPath: in("platform/httpx")}, {ImportPath: mod + "/cmd/app"}}
	if v := archtest.CheckPackageNames(mod, ok); len(v) != 0 {
		t.Fatalf("good names flagged: %v", v)
	}
	for _, bad := range []string{"platform/util", "features/notes/helpers", "common", "features/identity/models", "platform/httpx/utils"} {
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

func TestPortsHaveNoImplementations(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	write(t, root, "internal/features/projects/ports/inbound.go", "package ports\n\ntype ProjectView struct{ ID string }\nfunc (p ProjectView) String() string { return p.ID }\n")
	write(t, root, "internal/features/projects/ports/bad.go", "package ports\n\ntype memRepo struct{}\nfunc (memRepo) Save(string) error { return nil }\n")

	got, scanned, err := archtest.CheckPortsHaveNoImplementations(root)
	if err != nil {
		t.Fatal(err)
	}
	if scanned != 1 {
		t.Fatalf("scanned = %d, want 1", scanned)
	}
	if len(got) != 1 || !strings.Contains(got[0].Import, "Save") || got[0].Fix == "" {
		t.Fatalf("want one violation for memRepo.Save, got %v", got)
	}
}

func TestEntityEncapsulationIsEnforcedUnderFeatures(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	write(t, root, "go.mod", "module example.com/x\n\ngo 1.22\n")
	// Encapsulated aggregate + Snapshot DTO (allowed) + exported child field (protected).
	write(t, root, "internal/features/projects/domain/project.go", `package domain

type ProjectSnapshot struct {
	ID      string
	Version int
}

type Project struct {
	id      string
	version int
}

func NewProject(id string) *Project { return &Project{id: id, version: 1} }
func RehydrateProject(s ProjectSnapshot) *Project { return &Project{id: s.ID, version: s.Version} }
`)
	// A second aggregate with an accidentally exported field must be flagged.
	write(t, root, "internal/features/projects/domain/leaky.go", `package domain

type Leaky struct {
	ID      string
	Version int
}
`)
	// app/command bypassing NewProject via zero-value literal or whole-struct overwrite.
	write(t, root, "internal/features/projects/app/command/bypass.go", `package command

import "example.com/x/internal/features/projects/domain"

func Bypass() *domain.Project { return &domain.Project{} }
func Overwrite(p, q *domain.Project) { *p = *q }
func MutateLeaky(l *domain.Leaky) { l.ID = "bad" }
func Ok(id string) *domain.Project { return domain.NewProject(id) }
`)
	// adapters/postgres may build ProjectSnapshot (allowed), but not &domain.Project{}.
	write(t, root, "internal/features/projects/adapters/postgres/mapping.go", `package postgres

import "example.com/x/internal/features/projects/domain"

func Good() *domain.Project { return domain.RehydrateProject(domain.ProjectSnapshot{ID: "1", Version: 1}) }
func Bad() *domain.Project  { return &domain.Project{} }
`)

	got, aggs, err := archtest.CheckEntityFieldWrites(root)
	if err != nil {
		t.Fatal(err)
	}
	if aggs != 2 {
		t.Fatalf("aggregates = %d, want 2 (Project and Leaky)", aggs)
	}
	byFile := map[string]int{}
	for _, v := range got {
		byFile[v.Package]++
		if v.Fix == "" {
			t.Fatalf("violation without a fix: %+v", v)
		}
	}
	if byFile["features/projects/domain/leaky.go"] != 2 ||
		byFile["features/projects/app/command/bypass.go"] != 3 ||
		byFile["features/projects/adapters/postgres/mapping.go"] != 1 ||
		len(got) != 6 {
		t.Fatalf("unexpected violations: %v", got)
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

	portsViolations, scannedPorts, err := archtest.CheckPortsHaveNoImplementations(root)
	if err != nil {
		t.Fatal(err)
	}
	if scannedPorts < 1 {
		t.Fatalf("CheckPortsHaveNoImplementations scanned %d feature ports packages; expected >= 1 (check is silently a no-op)", scannedPorts)
	}
	violations = append(violations, portsViolations...)

	writes, scannedAggs, err := archtest.CheckEntityFieldWrites(root)
	if err != nil {
		t.Fatal(err)
	}
	if scannedAggs < 1 {
		t.Fatalf("CheckEntityFieldWrites scanned %d domain aggregates; expected >= 1 (check is silently a no-op)", scannedAggs)
	}
	violations = append(violations, writes...)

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
