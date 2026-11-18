// Package archtest enforces the module architecture mechanically.
//
// The rules live here as pure functions over an import graph so they can be
// tested against synthetic packages, and are then run against the real module
// by archtest_test.go. Every violation names the rule and the fix, because the
// reader is often an AI agent that needs to know what to do next.
//
// Layout (see docs/architecture.md):
//
//	internal/<m>            domain: stdlib + platform/errs + platform/ids only
//	internal/<m>/events     public event contract: stdlib + platform/ids only
//	internal/<m>/app        use cases; may import only other modules' events
//	internal/<m>/postgres   the only importer of internal/gen/db/<m>
//	internal/<m>/httpapi    the only importer of internal/gen/api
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
		// Third-party libraries are policed by golangci depguard, not here.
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
			if from.kind != kindModule || from.sub != "postgres" || from.module != to.module {
				add("only internal/<m>/postgres may import internal/gen/db/<m>",
					"move the query call into the module's postgres Store and expose it through a Store method")
			}
		case "api":
			isHTTPAPI := from.kind == kindModule && from.sub == "httpapi"
			if !isHTTPAPI && from.kind != kindBootstrap && from.kind != kindPlatform {
				add("only */httpapi (and bootstrap/platform wiring) may import internal/gen/api",
					"map generated request/response types to commands inside <m>/httpapi")
			}
		case "apiclient":
			add("internal/gen/apiclient is test-only", "import it from a _test.go file")
		}
	}
	if to.kind == kindGen && inTest && to.sub == "db" && from.kind == kindModule && from.sub != "postgres" {
		add("only internal/<m>/postgres may import internal/gen/db/<m>, even in tests",
			"test through the Store, not through generated queries")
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
				"the module declares the port in <m>/app/ports.go; the integration implements it without importing the module")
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
	if from.sub == "app" && (imp == "net/http" || strings.HasPrefix(imp, "net/http/")) {
		return []Violation{{
			Package: pkg, Import: imp,
			Rule: "app must not import net/http",
			Fix:  "keep transport concerns in <m>/httpapi; app works with commands, queries and errs",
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
	case "": // domain
		if inTest {
			return nil
		}
		if to.kind == kindModule || to.kind == kindIntegration || to.kind == kindGen || to.kind == kindBootstrap ||
			to.kind == kindPlatform && to.sub != "errs" && to.sub != "ids" {
			add("domain may import only the standard library, platform/errs and platform/ids",
				"pass time and other inputs as parameters; keep I/O in app or postgres")
		}
	case "events":
		if inTest {
			return nil
		}
		if to.kind != kindPlatform || to.sub != "ids" {
			add("an events contract package may import only the standard library and platform/ids",
				"event payloads are plain versioned structs; map domain types in the Store")
		}
	case "app":
		if to.kind == kindIntegration {
			add("app must not import integrations", "declare a port in <m>/app/ports.go; bootstrap wires the adapter")
		}
		if to.kind == kindModule && !sameModule && to.sub != "events" {
			add("app may import another module only through its events package",
				"declare a small interface in <m>/app/ports.go that the other module's app.Service satisfies; wire it in bootstrap")
		}
		if sameModule && to.sub == "httpapi" {
			add("app must not import its own httpapi", "dependencies point inward: httpapi -> app, never the reverse")
		}
		if to.kind == kindBootstrap {
			add("app must not import bootstrap", "bootstrap wires app, not the other way round")
		}
	case "postgres":
		if to.kind == kindModule && !sameModule {
			add("postgres must not import other modules", "reference other modules by ID only")
		}
		if sameModule && (to.sub == "app" || to.sub == "httpapi") {
			add("postgres must not import app or httpapi", "return domain types or XView read models from the Store")
		}
		if to.kind == kindIntegration {
			add("postgres must not import integrations", "storage code does not call third parties")
		}
	case "httpapi":
		if to.kind == kindModule && !sameModule && to.sub != "events" {
			add("httpapi must not import other modules", "call your own module's app.Service only")
		}
		if sameModule && to.sub == "postgres" && !inTest {
			add("httpapi must not import postgres", "handlers call app use cases; they never touch storage")
		}
		if to.kind == kindIntegration {
			add("httpapi must not import integrations", "handlers call app use cases")
		}
	}
	return out
}

// RequiredSubpackages lists the packages every business module must have.
var RequiredSubpackages = []string{"app", "httpapi"}

// CheckRequired reports business modules that lack a required sub-package.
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
		for _, need := range RequiredSubpackages {
			if !subs[need] {
				out = append(out, Violation{
					Package: modulePath + "/internal/" + module,
					Import:  "(missing " + need + ")",
					Rule:    "every business module needs app and httpapi packages",
					Fix:     "scaffold with `go run ./tools/newmodule " + module + "` or add the package",
				})
			}
		}
	}
	slices.SortFunc(out, func(a, b Violation) int { return strings.Compare(a.Package+a.Import, b.Package+b.Import) })
	return out
}
