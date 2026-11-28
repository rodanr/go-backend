package archtest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// An entity's rules are only guaranteed if it stays pure and every change goes
// through its methods, so checks guard it: CheckEntityImports (here, per file),
// CheckEntityFieldWrites (typed.go) and CheckPostgresIsStorageOnly (here).

// CheckEntityImports enforces that the pure files at the feature root stay pure:
// they may import only the standard library, platform/errs, platform/ids and the
// feature's own events.
//
// A root file is pure unless it belongs to the use cases, meaning it declares
// the Service or a method on it. That covers entities, value objects, error
// codes, the Repository interface and ports: everything that decides or
// describes but does not orchestrate. Entities take the actor and the time as
// parameters and do no I/O, so a rule can be tested without a database and
// cannot depend on the clock or on SQL. Use case files may import more (clock,
// page, ...). The file is the unit because entities and use cases share one
// package (ADR 0015).
func CheckEntityImports(root string) ([]Violation, error) {
	internal := filepath.Join(root, "internal")
	entries, err := os.ReadDir(internal)
	if err != nil {
		return nil, err
	}

	var out []Violation
	for _, e := range entries {
		if !e.IsDir() || !IsModuleName(e.Name()) {
			continue
		}
		feature := filepath.Join(internal, e.Name())
		files, _ := filepath.Glob(filepath.Join(feature, "*.go"))
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.SkipObjectResolution)
			if err != nil {
				return nil, err
			}
			if usesService(f) {
				continue
			}
			for _, imp := range f.Imports {
				path, _ := strconv.Unquote(imp.Path.Value)
				if allowedInEntity(path, e.Name()) {
					continue
				}
				rel, _ := filepath.Rel(internal, file)
				out = append(out, Violation{
					Package: filepath.ToSlash(rel),
					Import:  path,
					Rule:    "a feature root file that is not a use case (no Service method) may import only the standard library, platform/errs, platform/ids and its own events",
					Fix:     "move I/O, the clock and orchestration into a use case file (a method on Service); entities and value objects take the actor and the time as parameters",
				})
			}
		}
	}
	return out, nil
}

// usesService reports whether f declares the Service type or a method on it.
func usesService(f *ast.File) bool {
	for _, d := range f.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			if d.Recv != nil && len(d.Recv.List) > 0 && receiverName(d.Recv.List[0].Type) == "Service" {
				return true
			}
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				if ts, ok := spec.(*ast.TypeSpec); ok && ts.Name.Name == "Service" {
					return true
				}
			}
		}
	}
	return false
}

// CheckPostgresIsStorageOnly enforces that a feature's postgres package never
// reaches into the use cases.
//
// postgres must import the feature root (it implements the Repository and maps
// rows to the entity), and the root also holds Service and every use case, so an
// import alone cannot keep storage from calling them. The rule is therefore on
// what it references: no Service and no NewService from the feature root. Tests
// are exempt (they build a Service to exercise the real repository).
func CheckPostgresIsStorageOnly(root string) ([]Violation, error) {
	internal := filepath.Join(root, "internal")
	entries, err := os.ReadDir(internal)
	if err != nil {
		return nil, err
	}

	var out []Violation
	for _, e := range entries {
		if !e.IsDir() || !IsModuleName(e.Name()) {
			continue
		}
		files, _ := filepath.Glob(filepath.Join(internal, e.Name(), "postgres", "*.go"))
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, file, nil, parser.SkipObjectResolution)
			if err != nil {
				return nil, err
			}
			name := rootImportName(f, e.Name())
			if name == "" {
				continue
			}
			ast.Inspect(f, func(n ast.Node) bool {
				sel, ok := n.(*ast.SelectorExpr)
				if !ok || (sel.Sel.Name != "Service" && sel.Sel.Name != "NewService") {
					return true
				}
				if id, ok := sel.X.(*ast.Ident); ok && id.Name == name {
					rel, _ := filepath.Rel(internal, file)
					out = append(out, Violation{
						Package: filepath.ToSlash(rel),
						Import:  fset.Position(sel.Pos()).String(),
						Rule:    "postgres must not use the feature's Service: storage never calls use cases",
						Fix:     "return entities and plain values from the Repository and let the use case decide what to do next; postgres only stores",
					})
				}
				return true
			})
		}
	}
	return out, nil
}

// rootImportName returns the name under which f imports the feature root
// package, or "" when it does not.
func rootImportName(f *ast.File, feature string) string {
	for _, imp := range f.Imports {
		path, _ := strconv.Unquote(imp.Path.Value)
		if !strings.HasSuffix(path, "/internal/"+feature) {
			continue
		}
		if imp.Name != nil {
			return imp.Name.Name
		}
		return feature
	}
	return ""
}

func allowedInEntity(path, feature string) bool {
	first, _, _ := strings.Cut(path, "/")
	if !strings.Contains(first, ".") {
		return true // standard library
	}
	// Only this module's own packages: the module path is a prefix of the
	// import, so match "/internal/..." after exactly one module prefix.
	_, rest, ok := strings.Cut(path, "/internal/")
	if !ok || strings.Contains(rest, "/internal/") {
		return false
	}
	return rest == "platform/errs" || rest == "platform/ids" || rest == feature+"/events"
}
