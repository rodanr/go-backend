// Package archtest enforces the feature architecture mechanically.
//
// The rules live here as pure functions over an import graph so they can be
// tested against synthetic packages, and are then run against the real module
// by archtest_test.go. Every violation names the rule and the fix, because the
// reader is often an AI agent that needs to know what to do next.
//
// Layout (see docs/architecture.md and ADR 0017): package by feature, a
// domain/ package for the rules and a service/ package for the use cases, plumbing
// in postgres/ and httpapi/. A feature's own folder holds only sub-packages.
//
//	internal/<m>/domain     entity, value objects, errors and the Repository
//	                        interface; stdlib, platform/errs, platform/ids and its
//	                        own events only
//	internal/<m>/service        use cases, the Service and ports; no net/http, no SQL,
//	                        no generated code; storage only through
//	                        domain.Repository
//	internal/<m>/events     public event contract: stdlib + platform/ids only
//	internal/<m>/postgres   implements domain.Repository; the only importer of
//	                        internal/gen/db/<m>; never imports service
//	internal/<m>/httpapi    calls service; the only importer of internal/gen/api
//	internal/<m>/worker     optional: job workers and event subscribers; calls
//	                        service, like httpapi does for HTTP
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
	kindIntegration
	kindFeature
	kindHexFeature // internal/features/<name>/<sub...>
	kindTestutil
	kindArchtest
	kindOther // cmd/, tools/
)

// loc is the architectural position of a package.
type loc struct {
	kind    kind
	feature string // feature name, or provider for integrations/infra, or gen/db target
	sub     string // platform package, feature sub-package, or gen sub-tree
}

var reservedInternal = []string{"platform", "infra", "features", "gen", "bootstrap", "integrations", "archtest", "testutil"}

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
	case "integrations":
		l := loc{kind: kindIntegration}
		if len(parts) > 2 {
			l.feature = parts[2]
		}
		return l
	case "testutil":
		return loc{kind: kindTestutil}
	case "archtest":
		return loc{kind: kindArchtest}
	default:
		return loc{kind: kindFeature, feature: top, sub: strings.Join(parts[2:], "/")}
	}
}

// IsFeatureName reports whether name is a business feature directory name.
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
		// Third-party libraries are policed by golangci depguard, except in a
		// feature's domain package (stdlib only) and internal/platform (no pgx,
		// river, or otel SDK drivers).
		if (from.kind == kindFeature || from.kind == kindHexFeature) && from.sub == "domain" && !inTest {
			return []Violation{{
				Package: pkg, Import: imp,
				Rule: "a feature's domain package may import only the standard library, platform/errs, platform/ids and its own events",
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
		return nil
	default:
		// Packages of this feature are judged below.
	}
	var rules []Violation
	add := func(rule, fix string) {
		rules = append(rules, Violation{Package: pkg, Import: imp, Rule: rule, Fix: fix})
	}

	// Generated code may be imported only from the layer that owns it.
	if to.kind == kindGen && !inTest {
		switch to.sub {
		case "db":
			isOldPG := from.kind == kindFeature && from.sub == "postgres" && from.feature == to.feature
			isNewPG := from.kind == kindHexFeature && from.sub == "adapters/postgres" && from.feature == to.feature
			if !isOldPG && !isNewPG {
				add("only a feature's postgres adapter may import internal/gen/db/<m>",
					"move the query call into the feature's adapters/postgres package and expose it through a port")
			}
		case "api":
			isHTTP := (from.kind == kindFeature && from.sub == "httpapi") || (from.kind == kindHexFeature && from.sub == "adapters/httpapi")
			if !isHTTP && from.kind != kindBootstrap && from.kind != kindPlatform {
				add("only */httpapi (and bootstrap/platform wiring) may import internal/gen/api",
					"map generated request/response types to inbound ports inside adapters/httpapi")
			}
		case "apiclient":
			add("internal/gen/apiclient is test-only", "import it from a _test.go file")
		}
	}
	if to.kind == kindGen && inTest && to.sub == "db" {
		if (from.kind == kindFeature && from.sub != "postgres") || (from.kind == kindHexFeature && from.sub != "adapters/postgres") {
			add("only a feature's postgres adapter may import internal/gen/db/<m>, even in tests",
				"test through ports, not through generated queries")
		}
	}

	switch from.kind {
	case kindPlatform:
		if to.kind == kindFeature || to.kind == kindHexFeature || to.kind == kindIntegration || to.kind == kindInfra || to.kind == kindBootstrap || to.kind == kindGen && to.sub != "api" {
			add("platform packages must not import business features, infra, integrations or bootstrap",
				"define an interface in platform and implement it in infra or the feature; wire it in bootstrap")
		}
	case kindInfra:
		if to.kind == kindFeature || to.kind == kindHexFeature || to.kind == kindBootstrap {
			add("infra adapters must not import business features or bootstrap",
				"implement a platform port in internal/infra/<tech>; bootstrap wires it into features")
		}
	case kindIntegration:
		if to.kind == kindFeature || to.kind == kindHexFeature || to.kind == kindBootstrap {
			add("integrations must not import business features",
				"the feature declares the port; the integration implements it without importing the feature")
		}
	case kindFeature:
		rules = append(rules, featureRules(pkg, imp, from, to, inTest)...)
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

// domainBannedStdlib are standard-library packages whose whole purpose is I/O or
// escaping the type system; the pure domain has no use for them.
var domainBannedStdlib = []string{"os", "os/exec", "os/signal", "database/sql", "database/sql/driver", "net", "syscall", "unsafe", "plugin", "io/ioutil"}

func stdlibRules(pkg string, from loc, imp string) []Violation {
	if from.kind != kindFeature && from.kind != kindHexFeature {
		return nil
	}
	if from.sub == "domain" && slices.Contains(domainBannedStdlib, imp) {
		return []Violation{{
			Package: pkg, Import: imp,
			Rule: "a feature's domain package is pure: it must not import " + imp + " (files, processes, sockets, SQL and unsafe memory are I/O)",
			Fix:  "do I/O in adapters/ and pass plain values into the domain",
		}}
	}
	noHTTP := from.sub == "domain" || from.sub == "ports" || from.sub == "service" || from.sub == "worker" ||
		from.sub == "app/command" || from.sub == "app/query" || from.sub == "adapters/worker"
	if noHTTP && (imp == "net/http" || strings.HasPrefix(imp, "net/http/")) {
		return []Violation{{
			Package: pkg, Import: imp,
			Rule: "a feature's domain, ports, app and worker packages must not import net/http",
			Fix:  "keep transport concerns in adapters/httpapi; use cases work with plain inputs and errs",
		}}
	}
	return nil
}

func featureRules(pkg, imp string, from, to loc, inTest bool) []Violation {
	var out []Violation
	add := func(rule, fix string) {
		out = append(out, Violation{Package: pkg, Import: imp, Rule: rule, Fix: fix})
	}
	sameFeature := to.kind == kindFeature && to.feature == from.feature
	const otherFeature = "a feature may import another feature only through its events package"
	const otherFeatureFix = "declare a small interface in <m>/service/ports.go that the other feature's Service satisfies; wire it in bootstrap (internal/bootstrap/adapters.go)"

	switch from.sub {
	case "": // a Go package directly in the feature folder; CheckRequired reports it once
		return nil
	case "domain":
		if inTest {
			return nil
		}
		allowed := to.kind == kindPlatform && (to.sub == "errs" || to.sub == "ids") ||
			to.kind == kindFeature && sameFeature && to.sub == "events"
		if !allowed {
			add("a feature's domain package may import only the standard library, platform/errs, platform/ids and its own events",
				"use cases and their dependencies belong in <m>/service; the domain only holds rules, value types, errors and the Repository interface")
		}
	case "service":
		if inTest {
			return nil
		}
		switch {
		case to.kind == kindIntegration || to.kind == kindInfra:
			add("a feature's service package must not import integrations or infra",
				"declare a port (small interface) in <m>/service/ports.go; bootstrap wires the adapter")
		case to.kind == kindGen:
			add("a feature's service package must not import generated code",
				"generated database code belongs to <m>/postgres, generated API code to <m>/httpapi")
		case to.kind == kindBootstrap:
			add("a feature's service package must not import bootstrap", "bootstrap wires features, not the other way round")
		case to.kind == kindPlatform && (to.sub == "pg" || to.sub == "httpx"):
			add("a feature's service package must not import platform/"+to.sub,
				"database access belongs to <m>/postgres and HTTP mapping to <m>/httpapi; use cases use domain.Repository")
		case sameFeature && (to.sub == "postgres" || to.sub == "httpapi" || to.sub == "worker"):
			add("a feature's service package must not import its own "+to.sub,
				"dependencies point inward: httpapi, worker and postgres import service or domain, never the other way round; storage is reached through the domain.Repository interface")
		case to.kind == kindFeature && !sameFeature && to.sub != "events":
			add(otherFeature, otherFeatureFix)
		}
	case "worker":
		if inTest {
			return nil
		}
		switch {
		case to.kind == kindIntegration || to.kind == kindInfra:
			add("a feature's worker package must not import integrations or infra",
				"call a use case on the Service; it reaches third parties through its ports")
		case to.kind == kindGen:
			add("a feature's worker package must not import generated code",
				"generated database code belongs to <m>/postgres, generated API code to <m>/httpapi")
		case to.kind == kindBootstrap:
			add("a feature's worker package must not import bootstrap", "bootstrap wires features, not the other way round")
		case to.kind == kindPlatform && (to.sub == "pg" || to.sub == "httpx"):
			add("a feature's worker package must not import platform/"+to.sub,
				"a worker calls use cases on the Service; storage belongs to <m>/postgres and HTTP to <m>/httpapi")
		case sameFeature && (to.sub == "postgres" || to.sub == "httpapi"):
			add("a feature's worker package must not import its own "+to.sub,
				"a worker calls use cases on the Service; storage and HTTP are other packages")
		case to.kind == kindFeature && !sameFeature && to.sub != "events":
			add(otherFeature, otherFeatureFix)
		}
	case "events":
		if inTest {
			return nil
		}
		if to.kind != kindPlatform || to.sub != "ids" {
			add("an events contract package may import only the standard library and platform/ids",
				"event payloads are plain versioned structs; map entities to them in the use case")
		}
	case "postgres":
		if to.kind == kindFeature && !sameFeature {
			add("postgres must not import other features", "reference other features by ID only")
		}
		if sameFeature && to.sub == "service" {
			add("postgres must not import service",
				"implement domain.Repository from <m>/domain; the use cases depend on storage, never the other way round, and storage never calls a use case")
		}
		if sameFeature && to.sub == "httpapi" {
			add("postgres must not import httpapi", "return entities from the Repository; HTTP types belong to <m>/httpapi")
		}
		if sameFeature && to.sub == "worker" {
			add("postgres must not import worker", "a worker calls use cases on the Service; postgres only stores")
		}
		if to.kind == kindIntegration || (to.kind == kindInfra && to.feature != "postgres" && !inTest) {
			add("postgres must not import integrations or non-postgres infra", "storage code only uses internal/infra/postgres")
		}
	case "httpapi":
		if to.kind == kindFeature && !sameFeature && to.sub != "events" {
			add("httpapi must not import other features", "call your own feature's service Service only")
		}
		if sameFeature && to.sub == "worker" && !inTest {
			add("httpapi must not import worker", "httpapi and worker are separate entry points; both call the Service")
		}
		if sameFeature && to.sub == "postgres" && !inTest {
			add("httpapi must not import postgres", "httpapi calls use cases on the Service; it never touches storage")
		}
		if to.kind == kindIntegration || to.kind == kindInfra {
			add("httpapi must not import integrations or infra", "httpapi calls use cases on the Service")
		}
	default:
		add("a feature has only the sub-packages domain, service, httpapi, postgres, events and worker",
			"put rules in <m>/domain and use cases in <m>/service; split a large feature into sub-features (ADR 0014) instead of adding packages")
	}
	return out
}

func hexFeatureRules(pkg, imp string, from, to loc, inTest bool) []Violation {
	var out []Violation
	add := func(rule, fix string) {
		out = append(out, Violation{Package: pkg, Import: imp, Rule: rule, Fix: fix})
	}
	isFeatureTo := to.kind == kindFeature || to.kind == kindHexFeature
	sameFeature := isFeatureTo && to.feature == from.feature
	const otherFeature = "a feature may import another feature only through its events package"
	const otherFeatureFix = "declare a narrow outbound port in ports/outbound.go and wire an adapter in internal/bootstrap/adapters.go"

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
				"keep domain pure; ports live in ports/, orchestration in app/, and infra in adapters/")
		}
	case "events":
		if inTest {
			return nil
		}
		if to.kind != kindPlatform || to.sub != "ids" {
			add("an events contract package may import only the standard library and platform/ids",
				"event payloads are plain versioned structs")
		}
	case "ports":
		if inTest {
			return nil
		}
		allowed := (to.kind == kindPlatform && (to.sub == "authctx" || to.sub == "cqrs" || to.sub == "errs" || to.sub == "ids" || to.sub == "page")) ||
			(sameFeature && (to.sub == "domain" || to.sub == "events"))
		if !allowed {
			add("a feature's ports package may import only its domain, events and pure platform value/cqrs packages",
				"ports define interfaces and DTOs with zero implementations")
		}
	case "app/command":
		if inTest {
			return nil
		}
		switch {
		case to.kind == kindInfra || to.kind == kindIntegration || to.kind == kindGen || to.kind == kindBootstrap:
			add("app/command must not import infra, integrations, generated code or bootstrap",
				"depend on pure platform/ or feature ports/; bootstrap wires concrete adapters")
		case to.kind == kindPlatform && to.sub == "httpx":
			add("app/command must not import platform/httpx", "HTTP mapping belongs in adapters/httpapi")
		case sameFeature && (to.sub == "app/query" || strings.HasPrefix(to.sub, "adapters/")):
			add("app/command must not import app/query or adapters",
				"commands and queries stay separated; depend only on domain/ and ports/")
		case isFeatureTo && !sameFeature && to.sub != "events":
			add(otherFeature, otherFeatureFix)
		}
	case "app/query":
		if inTest {
			return nil
		}
		switch {
		case to.kind == kindInfra || to.kind == kindIntegration || to.kind == kindGen || to.kind == kindBootstrap:
			add("app/query must not import infra, integrations, generated code or bootstrap",
				"depend on pure platform/ or feature ports/; bootstrap wires concrete adapters")
		case to.kind == kindPlatform && to.sub == "httpx":
			add("app/query must not import platform/httpx", "HTTP mapping belongs in adapters/httpapi")
		case sameFeature && (to.sub == "app/command" || strings.HasPrefix(to.sub, "adapters/")):
			add("app/query must not import app/command or adapters",
				"queries and commands stay separated; depend only on ports/ and domain/ value types")
		case isFeatureTo && !sameFeature && to.sub != "events":
			add(otherFeature, otherFeatureFix)
		}
	case "adapters/httpapi":
		if inTest {
			return nil
		}
		switch {
		case isFeatureTo && !sameFeature && to.sub != "events":
			add("adapters/httpapi must not import other features", "call your own feature's inbound ports only")
		case sameFeature && to.sub != "ports" && to.sub != "events":
			add("adapters/httpapi may import only its own ports (and events)",
				"depend on inbound command/query ports in ports/, never on domain, app, or other adapters")
		case to.kind == kindInfra || to.kind == kindIntegration:
			add("adapters/httpapi must not import infra or integrations", "call inbound ports only")
		}
	case "adapters/worker":
		if inTest {
			return nil
		}
		switch {
		case isFeatureTo && !sameFeature && to.sub != "events":
			add(otherFeature, otherFeatureFix)
		case sameFeature && to.sub != "ports" && to.sub != "events":
			add("adapters/worker may import only its own ports and events",
				"call inbound command ports in ports/, never domain, app, or other adapters")
		case to.kind == kindInfra || to.kind == kindIntegration || to.kind == kindGen || to.kind == kindBootstrap:
			add("adapters/worker must not import infra, integrations, generated code or bootstrap",
				"call inbound command ports in ports/")
		}
	case "adapters/postgres":
		if isFeatureTo && !sameFeature {
			add("adapters/postgres must not import other features", "reference other features by ID only")
		}
		if sameFeature && (strings.HasPrefix(to.sub, "app/") || to.sub == "adapters/httpapi" || to.sub == "adapters/worker") {
			add("adapters/postgres must not import app, httpapi or worker",
				"implement outbound ports from ports/ using domain/; storage never calls use cases")
		}
		if to.kind == kindIntegration || (to.kind == kindInfra && to.feature != "postgres" && !inTest) {
			add("adapters/postgres must not import integrations or non-postgres infra",
				"storage code only uses internal/infra/postgres")
		}
	default:
		add("a Hexagonal feature has only domain, ports, app/command, app/query, adapters/httpapi, adapters/postgres, adapters/worker and events",
			"place code in the matching Hexagonal layer")
	}
	return out
}

// RequiredHexSubpackages lists the packages every internal/features/<m> feature must have.
var RequiredHexSubpackages = []string{"domain", "ports", "app/command", "app/query", "adapters/httpapi"}

// RequiredSubpackages lists the packages every business feature must have.
var RequiredSubpackages = []string{"domain", "service", "httpapi"}

// CheckRequired reports business features that lack a required sub-package, and
// Go packages sitting directly in a feature folder (a feature holds only
// sub-packages).
func CheckRequired(modulePath string, pkgs []Package) []Violation {
	present := map[string]map[string]bool{}
	hexPresent := map[string]map[string]bool{}
	for _, p := range pkgs {
		l := classify(modulePath, p.ImportPath)
		switch l.kind {
		case kindFeature:
			if present[l.feature] == nil {
				present[l.feature] = map[string]bool{}
			}
			present[l.feature][l.sub] = true
		case kindHexFeature:
			if hexPresent[l.feature] == nil {
				hexPresent[l.feature] = map[string]bool{}
			}
			hexPresent[l.feature][l.sub] = true
		default:
			// Non-feature packages are not checked for feature sub-packages.
		}
	}

	var out []Violation
	for feature, subs := range present {
		if subs[""] {
			out = append(out, Violation{
				Package: modulePath + "/internal/" + feature,
				Import:  "(Go files in the feature folder)",
				Rule:    "a feature's top-level folder holds only sub-packages",
				Fix:     "rules belong in <m>/domain and use cases in <m>/service; describe the folders in <m>/README.md instead of a doc.go",
			})
		}
		for _, need := range RequiredSubpackages {
			if !subs[need] {
				out = append(out, Violation{
					Package: modulePath + "/internal/" + feature,
					Import:  "(missing " + need + ")",
					Rule:    "every feature needs a domain package, a service package and an httpapi package",
					Fix:     "scaffold with `go run ./tools/newfeature " + feature + "` or add the package",
				})
			}
		}
	}
	for feature, subs := range hexPresent {
		if subs[""] {
			out = append(out, Violation{
				Package: modulePath + "/internal/features/" + feature,
				Import:  "(Go files in the feature folder)",
				Rule:    "a feature's top-level folder holds only sub-packages",
				Fix:     "place files in domain/, ports/, app/{command,query}/, adapters/ or events/",
			})
		}
		for _, need := range RequiredHexSubpackages {
			if !subs[need] {
				out = append(out, Violation{
					Package: modulePath + "/internal/features/" + feature,
					Import:  "(missing " + need + ")",
					Rule:    "every feature needs domain, ports, app/command, app/query and adapters/httpapi",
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
