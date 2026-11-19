// Package archtest enforces the module architecture mechanically.
//
// The rules live here as pure functions over an import graph so they can be
// tested against synthetic packages, and are then run against the real module
// by archtest_test.go. Every violation names the rule and the fix, because the
// reader is often an AI agent that needs to know what to do next.
//
// Layout (see docs/architecture.md): package by feature, one sub-package per
// layer, handler -> service -> domain <- repository. A feature's own folder holds
// only sub-packages, no Go files.
//
//	internal/<m>/domain     entity: rules, value types, errors and the Repository
//	                        interface; stdlib, platform/errs, platform/ids and its
//	                        own events only
//	internal/<m>/service    use cases; no net/http, no SQL, no generated code;
//	                        talks to storage through domain.Repository
//	internal/<m>/events     public event contract: stdlib + platform/ids only
//	internal/<m>/repository implements domain.Repository; the only importer of
//	                        internal/gen/db/<m>; never imports service
//	internal/<m>/handler    calls service; the only importer of internal/gen/api
//	internal/<m>/worker     optional: job workers and event subscribers; calls
//	                        service, like handler does for HTTP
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
	kindIntegration
	kindModule
	kindTestutil
	kindArchtest
	kindOther // cmd/, tools/
)

// loc is the architectural position of a package.
type loc struct {
	kind   kind
	module string // module name, or provider for integrations, or gen/db target
	sub    string // platform package, module sub-package, or gen sub-tree
}

var reservedInternal = []string{"platform", "gen", "bootstrap", "integrations", "archtest", "testutil"}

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
			l.module = parts[3] // gen/db/<module>
		}
		return l
	case "bootstrap":
		return loc{kind: kindBootstrap}
	case "integrations":
		l := loc{kind: kindIntegration}
		if len(parts) > 2 {
			l.module = parts[2]
		}
		return l
	case "testutil":
		return loc{kind: kindTestutil}
	case "archtest":
		return loc{kind: kindArchtest}
	default:
		return loc{kind: kindModule, module: top, sub: strings.Join(parts[2:], "/")}
	}
}

// IsModuleName reports whether name is a business module directory name.
func IsModuleName(name string) bool { return !slices.Contains(reservedInternal, name) }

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
		// feature's domain package, which may use the standard library only.
		if f := from; f.kind == kindModule && f.sub == "domain" && !inTest {
			return []Violation{{
				Package: pkg, Import: imp,
				Rule: "a feature's domain package may import only the standard library, platform/errs, platform/ids and its own events",
				Fix:  "keep third-party libraries out of the domain; use them in <m>/service, <m>/repository or <m>/handler",
			}}
		}
		return nil
	default:
		// Packages of this module are judged below.
	}
	var rules []Violation
	add := func(rule, fix string) {
		rules = append(rules, Violation{Package: pkg, Import: imp, Rule: rule, Fix: fix})
	}

	// Generated code may be imported only from the layer that owns it.
	if to.kind == kindGen && !inTest {
		switch to.sub {
		case "db":
			if from.kind != kindModule || from.sub != "repository" || from.module != to.module {
				add("only internal/<m>/repository may import internal/gen/db/<m>",
					"move the query call into the feature's repository and expose it through a Repository method")
			}
		case "api":
			isHandler := from.kind == kindModule && from.sub == "handler"
			if !isHandler && from.kind != kindBootstrap && from.kind != kindPlatform {
				add("only */handler (and bootstrap/platform wiring) may import internal/gen/api",
					"map generated request/response types to use-case inputs inside <m>/handler")
			}
		case "apiclient":
			add("internal/gen/apiclient is test-only", "import it from a _test.go file")
		}
	}
	if to.kind == kindGen && inTest && to.sub == "db" && from.kind == kindModule && from.sub != "repository" {
		add("only internal/<m>/repository may import internal/gen/db/<m>, even in tests",
			"test through the Repository, not through generated queries")
	}

	switch from.kind {
	case kindPlatform:
		if to.kind == kindModule || to.kind == kindIntegration || to.kind == kindBootstrap || to.kind == kindGen && to.sub != "api" {
			add("platform packages must not import business modules, integrations or bootstrap",
				"define an interface in platform and implement it in the module; wire it in bootstrap")
		}
	case kindIntegration:
		if to.kind == kindModule || to.kind == kindBootstrap {
			add("integrations must not import business modules",
				"the feature declares the port in <m>/service/ports.go; the integration implements it without importing the feature")
		}
	case kindModule:
		rules = append(rules, moduleRules(pkg, imp, from, to, inTest)...)
	default:
		// cmd/, tools/, testutil and archtest may import freely.
	}

	if to.kind == kindBootstrap && from.kind != kindOther && !inTest {
		add("only cmd/ may import internal/bootstrap", "bootstrap is the composition root; nothing else depends on it")
	}
	return rules
}

func stdlibRules(pkg string, from loc, imp string) []Violation {
	if from.kind != kindModule {
		return nil
	}
	if (from.sub == "domain" || from.sub == "service" || from.sub == "worker") && (imp == "net/http" || strings.HasPrefix(imp, "net/http/")) {
		return []Violation{{
			Package: pkg, Import: imp,
			Rule: "a feature's domain, service and worker packages must not import net/http",
			Fix:  "keep transport concerns in <m>/handler; the service works with plain inputs and errs",
		}}
	}
	return nil
}

func moduleRules(pkg, imp string, from, to loc, inTest bool) []Violation {
	var out []Violation
	add := func(rule, fix string) {
		out = append(out, Violation{Package: pkg, Import: imp, Rule: rule, Fix: fix})
	}
	sameModule := to.kind == kindModule && to.module == from.module

	switch from.sub {
	case "": // a Go package directly in the feature folder; CheckRequired reports it once
		return nil
	case "domain":
		if inTest {
			return nil
		}
		allowed := to.kind == kindPlatform && (to.sub == "errs" || to.sub == "ids") ||
			to.kind == kindModule && sameModule && to.sub == "events"
		if !allowed {
			add("a feature's domain package may import only the standard library, platform/errs, platform/ids and its own events",
				"use cases and their dependencies belong in <m>/service; the domain only holds rules, value types, errors and the Repository interface")
		}
	case "service":
		if inTest {
			return nil
		}
		switch {
		case to.kind == kindIntegration:
			add("a feature's service package must not import integrations",
				"declare a port (small interface) in <m>/service/ports.go; bootstrap wires the adapter")
		case to.kind == kindGen:
			add("a feature's service package must not import generated code",
				"generated database code belongs to <m>/repository, generated API code to <m>/handler")
		case to.kind == kindBootstrap:
			add("a feature's service package must not import bootstrap", "bootstrap wires features, not the other way round")
		case to.kind == kindPlatform && (to.sub == "pg" || to.sub == "httpx"):
			add("a feature's service package must not import platform/"+to.sub,
				"database access belongs to <m>/repository and HTTP mapping to <m>/handler; the service uses domain.Repository")
		case to.kind == kindModule && sameModule && (to.sub == "repository" || to.sub == "handler" || to.sub == "worker"):
			add("a feature's service package must not import its own "+to.sub,
				"dependencies point inward: handler -> service -> domain; storage is reached through the domain.Repository interface")
		case to.kind == kindModule && !sameModule && to.sub != "events":
			add("a feature may import another feature only through its events package",
				"declare a small interface in <m>/service/ports.go that the other feature's Service satisfies; wire it in bootstrap")
		}
	case "worker":
		if inTest {
			return nil
		}
		switch {
		case to.kind == kindIntegration:
			add("a feature's worker package must not import integrations",
				"call a service use case; the service reaches third parties through its ports")
		case to.kind == kindGen:
			add("a feature's worker package must not import generated code",
				"generated database code belongs to <m>/repository, generated API code to <m>/handler")
		case to.kind == kindBootstrap:
			add("a feature's worker package must not import bootstrap", "bootstrap wires features, not the other way round")
		case to.kind == kindPlatform && (to.sub == "pg" || to.sub == "httpx"):
			add("a feature's worker package must not import platform/"+to.sub,
				"a worker calls service use cases; storage belongs to <m>/repository and HTTP to <m>/handler")
		case to.kind == kindModule && sameModule && (to.sub == "repository" || to.sub == "handler"):
			add("a feature's worker package must not import its own "+to.sub,
				"a worker calls <m>/service use cases; storage and HTTP are other layers")
		case to.kind == kindModule && !sameModule && to.sub != "events":
			add("a feature may import another feature only through its events package",
				"declare a small interface in <m>/service/ports.go that the other feature's Service satisfies; wire it in bootstrap")
		}
	case "events":
		if inTest {
			return nil
		}
		if to.kind != kindPlatform || to.sub != "ids" {
			add("an events contract package may import only the standard library and platform/ids",
				"event payloads are plain versioned structs; map entities to them in the service")
		}
	case "repository":
		if to.kind == kindModule && !sameModule {
			add("repository must not import other features", "reference other features by ID only")
		}
		if sameModule && to.sub == "handler" {
			add("repository must not import handler", "return entities from the Repository; HTTP types belong to handler")
		}
		if sameModule && to.sub == "worker" {
			add("repository must not import worker", "a worker calls service use cases; the repository only stores")
		}
		if sameModule && to.sub == "service" {
			add("repository must not import service",
				"implement domain.Repository from <m>/domain; the service depends on storage, not the other way round")
		}
		if to.kind == kindIntegration {
			add("repository must not import integrations", "storage code does not call third parties")
		}
	case "handler":
		if to.kind == kindModule && !sameModule && to.sub != "events" {
			add("handler must not import other features", "call your own feature's Service only")
		}
		if sameModule && to.sub == "worker" && !inTest {
			add("handler must not import worker", "handlers and workers are separate entry points; both call <m>/service")
		}
		if sameModule && to.sub == "repository" && !inTest {
			add("handler must not import repository", "handlers call service use cases; they never touch storage")
		}
		if to.kind == kindIntegration {
			add("handler must not import integrations", "handlers call service use cases")
		}
	default:
		add("a feature has only the sub-packages domain, service, handler, repository, events and worker",
			"put entity code in <m>/domain and use cases in <m>/service; split a large feature into sub-features instead of adding layers")
	}
	return out
}

// RequiredSubpackages lists the packages every business module must have.
var RequiredSubpackages = []string{"domain", "service", "handler"}

// CheckRequired reports business modules that lack a required sub-package, and
// Go packages sitting directly in a feature folder (a feature holds only
// sub-packages).
func CheckRequired(modulePath string, pkgs []Package) []Violation {
	present := map[string]map[string]bool{} // module -> sub-package -> exists
	for _, p := range pkgs {
		l := classify(modulePath, p.ImportPath)
		if l.kind != kindModule {
			continue
		}
		if present[l.module] == nil {
			present[l.module] = map[string]bool{}
		}
		present[l.module][l.sub] = true
	}

	var out []Violation
	for module, subs := range present {
		if subs[""] {
			out = append(out, Violation{
				Package: modulePath + "/internal/" + module,
				Import:  "(Go files in the feature folder)",
				Rule:    "a feature's top-level folder holds only sub-packages",
				Fix:     "entity code belongs in <m>/domain and use cases in <m>/service; describe the folders in <m>/README.md instead of a doc.go",
			})
		}
		for _, need := range RequiredSubpackages {
			if !subs[need] {
				out = append(out, Violation{
					Package: modulePath + "/internal/" + module,
					Import:  "(missing " + need + ")",
					Rule:    "every feature needs a domain package, a service package and a handler package",
					Fix:     "scaffold with `go run ./tools/newmodule " + module + "` or add the package",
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
