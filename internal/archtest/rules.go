// Package archtest enforces the feature architecture mechanically.
//
// The rules live here as pure functions over an import graph so they can be
// tested against synthetic packages, and are then run against the real module
// by archtest_test.go. Every violation names the rule and the fix, because the
// reader is often an AI agent that needs to know what to do next.
//
// Layout (see docs/architecture.md, ADR 0023 and ADR 0025): every business
// feature lives under internal/features/<m>/ and holds only Hexagonal + CQRS
// sub-packages:
//
//	internal/features/<m>/domain             pure encapsulated aggregates, value objects,
//	                                         errors and domain events; stdlib, platform/errs
//	                                         and platform/ids only
//	internal/features/<m>/app                application facade (Application{Commands, Queries})
//	internal/features/<m>/app/command        write use cases, command structs & write ports;
//	                                         never imports app, app/query or adapters
//	internal/features/<m>/app/query          read use cases, query structs, DTOs & read ports;
//	                                         never imports app, app/command or adapters
//	internal/features/<m>/adapters/postgres  outbound DB adapter; only importer of internal/gen/db/<m>;
//	                                         imports domain/ and app/query/ (DTOs), never app/command/
//	internal/features/<m>/adapters/httpapi   inbound HTTP adapter; imports app/, app/command, app/query
//	                                         and internal/gen/api (never domain or adapters/postgres)
//	internal/features/<m>/adapters/worker    optional inbound async adapter; imports app/, app/command,
//	                                         app/query and events/
//	internal/features/<m>/events             public versioned event contract: stdlib + platform/ids only
package archtest

import (
	"fmt"
	"slices"
	"strings"
)

// Package is one Go package with its import lists.
type Package struct {
	ImportPath   string
	Imports      []string
	TestImports  []string
	XTestImports []string
}

// Violation is one broken rule.
type Violation struct {
	Package string
	Import  string
	Rule    string
	Fix     string
}

func (v Violation) String() string {
	return fmt.Sprintf("%s imports %s\n    rule: %s\n    fix:  %s", v.Package, v.Import, v.Rule, v.Fix)
}

type kind int

const (
	kindStdlib kind = iota
	kindExternal
	kindPlatform
	kindGen
	kindBootstrap
	kindInfra
	kindHexFeature    // internal/features/<name>/<sub...>
	kindStrayInternal // unexpected top-level folder under internal/
	kindTestutil
	kindArchtest
	kindOther // cmd/, tools/, db/
)

// loc is the architectural position of a package.
type loc struct {
	kind    kind
	feature string // feature name, or provider for infra, or gen/db target
	sub     string // platform package, feature sub-package, or gen sub-tree
}

var reservedInternal = []string{"platform", "infra", "features", "gen", "bootstrap", "archtest", "testutil"}

func classify(modulePath, importPath string) loc {
	prefix := modulePath + "/"
	if !strings.HasPrefix(importPath, prefix) && importPath != modulePath {
		first, _, _ := strings.Cut(importPath, "/")
		if strings.Contains(first, ".") {
			return loc{kind: kindExternal}
		}
		return loc{kind: kindStdlib}
	}
	rel := strings.TrimPrefix(importPath, prefix)
	parts := strings.Split(rel, "/")
	if parts[0] != "internal" || len(parts) < 2 {
		return loc{kind: kindOther}
	}
	switch top := parts[1]; top {
	case "platform":
		return loc{kind: kindPlatform, sub: strings.Join(parts[2:], "/")}
	case "gen":
		l := loc{kind: kindGen}
		if len(parts) > 2 {
			l.sub = parts[2]
		}
		if len(parts) > 3 {
			l.feature = parts[3] // gen/db/<feature>
		}
		return l
	case "bootstrap":
		return loc{kind: kindBootstrap}
	case "infra":
		l := loc{kind: kindInfra}
		if len(parts) > 2 {
			l.feature = parts[2]
		}
		return l
	case "features":
		l := loc{kind: kindHexFeature}
		if len(parts) > 2 {
			l.feature = parts[2]
		}
		if len(parts) > 3 {
			l.sub = strings.Join(parts[3:], "/")
		}
		return l
	case "testutil":
		return loc{kind: kindTestutil}
	case "archtest":
		return loc{kind: kindArchtest}
	default:
		return loc{kind: kindStrayInternal, feature: top, sub: strings.Join(parts[2:], "/")}
	}
}

// IsFeatureName reports whether name is a valid business feature directory name.
func IsFeatureName(name string) bool { return !slices.Contains(reservedInternal, name) }

// Check evaluates every rule against pkgs and returns the violations, sorted by
// package for stable output.
func Check(modulePath string, pkgs []Package) []Violation {
	var out []Violation
	for _, p := range pkgs {
		from := classify(modulePath, p.ImportPath)
		for _, imp := range p.Imports {
			out = append(out, checkImport(modulePath, p.ImportPath, from, imp, false)...)
		}
		for _, imp := range slices.Concat(p.TestImports, p.XTestImports) {
			out = append(out, checkImport(modulePath, p.ImportPath, from, imp, true)...)
		}
	}
	slices.SortFunc(out, func(a, b Violation) int {
		return strings.Compare(a.Package+a.Import, b.Package+b.Import)
	})
	return out
}

func checkImport(modulePath, pkg string, from loc, imp string, inTest bool) []Violation {
	to := classify(modulePath, imp)
	switch to.kind {
	case kindStdlib:
		return stdlibRules(pkg, from, imp)
	case kindExternal:
		if from.kind == kindHexFeature && from.sub == "domain" && !inTest {
			return []Violation{{
				Package: pkg, Import: imp,
				Rule: "a feature's domain package may import only the standard library, platform/errs and platform/ids",
				Fix:  "keep third-party libraries out of the domain; use them in app/ or adapters/",
			}}
		}
		if from.kind == kindPlatform && !inTest && isInfraDriver(imp) {
			return []Violation{{
				Package: pkg, Import: imp,
				Rule: "internal/platform must stay technology-agnostic and never import infrastructure drivers (" + imp + ")",
				Fix:  "define a pure port in internal/platform and implement the driver adapter in internal/infra/",
			}}
		}
		if from.kind == kindHexFeature && from.sub != "adapters/postgres" && !inTest && isDBOrQueueDriver(imp) {
			return []Violation{{
				Package: pkg, Import: imp,
				Rule: "only adapters/postgres and internal/infra may import database or queue drivers (" + imp + ")",
				Fix:  "access persistence through consumer-side interfaces in app/ and background jobs through platform/jobs",
			}}
		}
		return nil
	default:
		// Internal packages are judged below.
	}
	var rules []Violation
	add := func(rule, fix string) {
		rules = append(rules, Violation{Package: pkg, Import: imp, Rule: rule, Fix: fix})
	}

	// Generated code may be imported only from the layer that owns it.
	if to.kind == kindGen && !inTest {
		switch to.sub {
		case "db":
			isPG := from.kind == kindHexFeature && from.sub == "adapters/postgres" && from.feature == to.feature
			if !isPG {
				add("only a feature's adapters/postgres package may import internal/gen/db/<m>",
					"move the query call into the feature's adapters/postgres package and expose it through a port")
			}
		case "api":
			isHTTP := from.kind == kindHexFeature && from.sub == "adapters/httpapi"
			if !isHTTP && from.kind != kindBootstrap && from.kind != kindPlatform {
				add("only adapters/httpapi (and bootstrap/platform wiring) may import internal/gen/api",
					"map generated request/response types to commands and queries inside adapters/httpapi")
			}
		case "apiclient":
			add("internal/gen/apiclient is test-only", "import it from a _test.go file")
		}
	}
	if to.kind == kindGen && inTest && to.sub == "db" {
		if from.kind == kindHexFeature && from.sub != "adapters/postgres" {
			add("only a feature's adapters/postgres package may import internal/gen/db/<m>, even in tests",
				"test through ports, not through generated queries")
		}
	}

	switch from.kind {
	case kindPlatform:
		if to.kind == kindHexFeature || to.kind == kindStrayInternal || to.kind == kindInfra || to.kind == kindBootstrap || (to.kind == kindGen && to.sub != "api") {
			add("platform packages must not import business features, infra or bootstrap",
				"define an interface in platform and implement it in infra or the feature; wire it in bootstrap")
		}
	case kindInfra:
		if to.kind == kindHexFeature || to.kind == kindStrayInternal || to.kind == kindBootstrap {
			add("infra adapters must not import business features or bootstrap",
				"implement a platform port in internal/infra/<tech>; bootstrap wires it into features")
		}
	case kindHexFeature:
		rules = append(rules, hexFeatureRules(pkg, imp, from, to, inTest)...)
	default:
		// cmd/, tools/, testutil and archtest may import freely.
	}

	if to.kind == kindBootstrap && from.kind != kindOther && !inTest {
		add("only cmd/ may import internal/bootstrap", "bootstrap is the composition root; nothing else depends on it")
	}
	return rules
}

// isInfraDriver reports whether imp is a concrete infrastructure driver package
// that must never be imported inside internal/platform.
func isInfraDriver(imp string) bool {
	for _, prefix := range []string{
		"github.com/jackc/pgx",
		"github.com/riverqueue/river",
		"go.opentelemetry.io/otel/sdk",
		"go.opentelemetry.io/otel/exporters",
	} {
		if imp == prefix || strings.HasPrefix(imp, prefix+"/") {
			return true
		}
	}
	return false
}

// isDBOrQueueDriver reports whether imp is a database or queue driver that must
// stay confined to adapters/postgres and internal/infra.
func isDBOrQueueDriver(imp string) bool {
	for _, prefix := range []string{
		"github.com/jackc/pgx",
		"github.com/riverqueue/river",
	} {
		if imp == prefix || strings.HasPrefix(imp, prefix+"/") {
			return true
		}
	}
	return false
}

// domainBannedStdlib are standard-library packages whose whole purpose is I/O or
// escaping the type system; the pure domain has no use for them.
var domainBannedStdlib = []string{"os", "os/exec", "os/signal", "database/sql", "database/sql/driver", "net", "syscall", "unsafe", "plugin", "io/ioutil"}

func stdlibRules(pkg string, from loc, imp string) []Violation {
	if from.kind != kindHexFeature {
		return nil
	}
	if from.sub == "domain" && slices.Contains(domainBannedStdlib, imp) {
		return []Violation{{
			Package: pkg, Import: imp,
			Rule: "a feature's domain package is pure: it must not import " + imp + " (files, processes, sockets, SQL and unsafe memory are I/O)",
			Fix:  "do I/O in adapters/ and pass plain values into the domain",
		}}
	}
	noHTTP := from.sub == "domain" || from.sub == "app" ||
		from.sub == "app/command" || from.sub == "app/query" || from.sub == "adapters/worker"
	if noHTTP && (imp == "net/http" || strings.HasPrefix(imp, "net/http/")) {
		return []Violation{{
			Package: pkg, Import: imp,
			Rule: "a feature's domain, app and worker packages must not import net/http",
			Fix:  "keep transport concerns in adapters/httpapi; use cases work with plain inputs and errs",
		}}
	}
	return nil
}

func hexFeatureRules(pkg, imp string, from, to loc, inTest bool) []Violation {
	var out []Violation
	add := func(rule, fix string) {
		out = append(out, Violation{Package: pkg, Import: imp, Rule: rule, Fix: fix})
	}
	sameFeature := to.kind == kindHexFeature && to.feature == from.feature
	const otherFeature = "a feature may import another feature only through its events package"
	const otherFeatureFix = "declare a narrow consumer-side interface in app/command or app/query and wire an adapter in internal/bootstrap/adapters.go"

	switch from.sub {
	case "":
		return nil
	case "domain":
		if inTest {
			return nil
		}
		allowed := to.kind == kindPlatform && (to.sub == "errs" || to.sub == "ids")
		if !allowed {
			add("a feature's domain package may import only the standard library, platform/errs and platform/ids",
				"keep domain pure; orchestration and interfaces live in app/, and infra in adapters/")
		}
	case "events":
		if inTest {
			return nil
		}
		if to.kind != kindPlatform || to.sub != "ids" {
			add("an events contract package may import only the standard library and platform/ids",
				"event payloads are plain versioned structs")
		}
	case "app":
		if inTest {
			return nil
		}
		allowed := (sameFeature && (to.sub == "app/command" || to.sub == "app/query")) ||
			(to.kind == kindPlatform && to.sub != "httpx")
		if !allowed {
			add("a feature's app facade package may import only its own app/command, app/query and pure platform packages",
				"keep app/app.go as a thin Application{Commands, Queries} facade wired in internal/bootstrap")
		}
	case "app/command":
		if inTest {
			return nil
		}
		switch {
		case to.kind == kindInfra || to.kind == kindGen || to.kind == kindBootstrap:
			add("app/command must not import infra, generated code or bootstrap",
				"depend on pure platform/ or consumer-side interfaces in app/command; bootstrap wires concrete adapters")
		case to.kind == kindPlatform && to.sub == "httpx":
			add("app/command must not import platform/httpx", "HTTP mapping belongs in adapters/httpapi")
		case sameFeature && (to.sub == "app" || to.sub == "app/query" || strings.HasPrefix(to.sub, "adapters/")):
			add("app/command must not import app, app/query or adapters",
				"commands and queries stay separated; depend only on domain/, events/ and pure platform/")
		case to.kind == kindHexFeature && !sameFeature && to.sub != "events":
			add(otherFeature, otherFeatureFix)
		}
	case "app/query":
		if inTest {
			return nil
		}
		switch {
		case to.kind == kindInfra || to.kind == kindGen || to.kind == kindBootstrap:
			add("app/query must not import infra, generated code or bootstrap",
				"depend on pure platform/ or consumer-side interfaces in app/query; bootstrap wires concrete adapters")
		case to.kind == kindPlatform && to.sub == "httpx":
			add("app/query must not import platform/httpx", "HTTP mapping belongs in adapters/httpapi")
		case sameFeature && (to.sub == "app" || to.sub == "app/command" || strings.HasPrefix(to.sub, "adapters/")):
			add("app/query must not import app, app/command or adapters",
				"queries and commands stay separated; depend only on domain/ value types and pure platform/")
		case to.kind == kindHexFeature && !sameFeature && to.sub != "events":
			add(otherFeature, otherFeatureFix)
		}
	case "adapters/httpapi":
		if inTest {
			return nil
		}
		switch {
		case to.kind == kindHexFeature && !sameFeature && to.sub != "events":
			add("adapters/httpapi must not import other features", "call your own feature's app facade only")
		case sameFeature && to.sub != "app" && to.sub != "app/command" && to.sub != "app/query" && to.sub != "events":
			add("adapters/httpapi may import only its own app, app/command, app/query and events",
				"call handlers through app.Application, never import domain or other adapters")
		case to.kind == kindInfra:
			add("adapters/httpapi must not import infra", "call app.Application handlers only")
		}
	case "adapters/worker":
		if inTest {
			return nil
		}
		switch {
		case to.kind == kindHexFeature && !sameFeature && to.sub != "events":
			add(otherFeature, otherFeatureFix)
		case sameFeature && to.sub != "app" && to.sub != "app/command" && to.sub != "app/query" && to.sub != "events":
			add("adapters/worker may import only its own app, app/command, app/query and events",
				"call handlers through app.Commands, never import domain or other adapters")
		case to.kind == kindInfra || to.kind == kindGen || to.kind == kindBootstrap:
			add("adapters/worker must not import infra, generated code or bootstrap",
				"call handlers through app.Commands")
		}
	case "adapters/postgres":
		if to.kind == kindHexFeature && !sameFeature {
			add("adapters/postgres must not import other features", "reference other features by ID only")
		}
		if sameFeature && (to.sub == "app" || to.sub == "app/command" || to.sub == "adapters/httpapi" || to.sub == "adapters/worker") {
			add("adapters/postgres must not import app, app/command, httpapi or worker",
				"implement write persistence using domain/ and read projections using app/query/; storage never calls use cases")
		}
		if to.kind == kindInfra && to.feature != "postgres" && !inTest {
			add("adapters/postgres must not import non-postgres infra", "storage code only uses internal/infra/postgres")
		}
	default:
		add("a Hexagonal feature has only domain, app, app/command, app/query, adapters/httpapi, adapters/postgres, adapters/worker and events",
			"place code in the matching Hexagonal layer")
	}
	return out
}

// RequiredHexSubpackages lists the packages every internal/features/<m> feature must have.
var RequiredHexSubpackages = []string{"domain", "app", "app/command", "app/query", "adapters/httpapi"}

// CheckRequired reports business features that lack a required sub-package,
// Go packages sitting directly in a feature folder, and stray top-level
// directories under internal/ that do not belong under internal/features/.
func CheckRequired(modulePath string, pkgs []Package) []Violation {
	hexPresent := map[string]map[string]bool{}
	strayReported := map[string]bool{}
	var out []Violation

	for _, p := range pkgs {
		l := classify(modulePath, p.ImportPath)
		switch l.kind {
		case kindHexFeature:
			if hexPresent[l.feature] == nil {
				hexPresent[l.feature] = map[string]bool{}
			}
			hexPresent[l.feature][l.sub] = true
		case kindStrayInternal:
			if !strayReported[l.feature] {
				strayReported[l.feature] = true
				out = append(out, Violation{
					Package: modulePath + "/internal/" + l.feature,
					Import:  "(top-level internal/" + l.feature + ")",
					Rule:    "business features live under internal/features/<name>/ and infrastructure under internal/infra/<tech>/ (ADR 0022, ADR 0023)",
					Fix:     "move this package into internal/features/" + l.feature + "/ (or internal/infra/" + l.feature + "/ if it is an infrastructure adapter)",
				})
			}
		default:
			// Non-feature packages are not checked for feature sub-packages.
		}
	}

	for feature, subs := range hexPresent {
		if subs[""] {
			out = append(out, Violation{
				Package: modulePath + "/internal/features/" + feature,
				Import:  "(Go files in the feature folder)",
				Rule:    "a feature's top-level folder holds only sub-packages",
				Fix:     "place files in domain/, app/, app/{command,query}/, adapters/ or events/",
			})
		}
		for _, need := range RequiredHexSubpackages {
			if !subs[need] {
				out = append(out, Violation{
					Package: modulePath + "/internal/features/" + feature,
					Import:  "(missing " + need + ")",
					Rule:    "every feature needs domain, app, app/command, app/query and adapters/httpapi",
					Fix:     "scaffold with `make feature name=" + feature + " singular=...` or add the package",
				})
			}
		}
	}
	slices.SortFunc(out, func(a, b Violation) int { return strings.Compare(a.Package+a.Import, b.Package+b.Import) })
	return out
}

// bannedPackageNames are names that describe what a package holds instead of
// what it does. They become dumping grounds, so AGENTS.md forbids them.
var bannedPackageNames = []string{"util", "utils", "common", "helper", "helpers", "model", "models", "misc"}

// CheckPackageNames reports packages whose own name is one of the banned
// catch-all names.
func CheckPackageNames(modulePath string, pkgs []Package) []Violation {
	var out []Violation
	for _, p := range pkgs {
		name := p.ImportPath[strings.LastIndex(p.ImportPath, "/")+1:]
		if p.ImportPath == modulePath || !slices.Contains(bannedPackageNames, name) {
			continue
		}
		out = append(out, Violation{
			Package: p.ImportPath,
			Import:  "(package name " + name + ")",
			Rule:    "package names say what a package does, never util, common, helpers or models",
			Fix:     "name the package after its purpose (for example `page`, `password`) or move the code next to its only caller",
		})
	}
	slices.SortFunc(out, func(a, b Violation) int { return strings.Compare(a.Package, b.Package) })
	return out
}
