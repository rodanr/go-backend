package archtest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// An entity is a struct with both an ID and a Version field, declared in a
// non-test file at the feature root. Its rules are only guaranteed if it stays
// pure and every change goes through its methods, so two checks guard it.

// CheckEntityFieldWrites enforces "never assign entity fields outside the entity
// file and postgres/mapping.go".
//
// The entity has exported fields so the repository can load and save it, but
// its rules (who may edit, what is valid) are only guaranteed if every change
// goes through its methods. So use cases, httpapi and worker code must not
// assign its fields directly. The check is a name-based heuristic (no type
// information): it flags assignments to a selector whose name is an entity
// field, in non-test files of the feature's root package (other than the entity
// files themselves), httpapi and worker.
func CheckEntityFieldWrites(root string) ([]Violation, error) {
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
		fields, entityFiles, err := entityFields(feature)
		if err != nil {
			return nil, err
		}
		if len(fields) == 0 {
			continue
		}

		for _, dir := range []string{feature, filepath.Join(feature, "worker"), filepath.Join(feature, "httpapi")} {
			files, _ := filepath.Glob(filepath.Join(dir, "*.go"))
			for _, file := range files {
				if strings.HasSuffix(file, "_test.go") || slices.Contains(entityFiles, file) {
					continue
				}
				fset := token.NewFileSet()
				f, err := parser.ParseFile(fset, file, nil, parser.SkipObjectResolution)
				if err != nil {
					return nil, err
				}
				ast.Inspect(f, func(n ast.Node) bool {
					var targets []ast.Expr
					switch st := n.(type) {
					case *ast.AssignStmt:
						targets = st.Lhs
					case *ast.IncDecStmt:
						targets = []ast.Expr{st.X}
					}
					for _, t := range targets {
						if sel, ok := t.(*ast.SelectorExpr); ok && slices.Contains(fields, sel.Sel.Name) {
							rel, _ := filepath.Rel(internal, file)
							out = append(out, Violation{
								Package: filepath.ToSlash(rel),
								Import:  fset.Position(sel.Pos()).String(),
								Rule:    "do not assign entity fields outside the entity file and postgres/mapping.go",
								Fix:     "change the entity through its methods (New<Entity>, Edit, Archive, ...) so its rules apply; add a method if none fits",
							})
						}
					}
					return true
				})
			}
		}
	}
	return out, nil
}

// CheckEntityImports enforces that a file declaring an entity stays pure: it may
// import only the standard library, platform/errs, platform/ids and the
// feature's own events.
//
// Entities take the actor and the time as parameters and do no I/O, so a rule
// can be tested without a database and cannot depend on the clock or on SQL.
// Use cases and other files at the feature root are not entity files and may
// import more (clock, page, ...); the file is the unit because the entity and
// the use cases share one package.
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
		_, entityFiles, err := entityFields(feature)
		if err != nil {
			return nil, err
		}
		for _, file := range entityFiles {
			f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
			if err != nil {
				return nil, err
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
					Rule:    "a file that declares an entity may import only the standard library, platform/errs, platform/ids and its own events",
					Fix:     "move I/O and clock use into a use case at the feature root; the entity takes the actor and the time as parameters",
				})
			}
		}
	}
	return out, nil
}

func allowedInEntity(path, feature string) bool {
	first, _, _ := strings.Cut(path, "/")
	if !strings.Contains(first, ".") {
		return true // standard library
	}
	return strings.HasSuffix(path, "/internal/platform/errs") ||
		strings.HasSuffix(path, "/internal/platform/ids") ||
		strings.HasSuffix(path, "/internal/"+feature+"/events")
}

// entityFields finds structs in the feature's root package that look like
// entities (they have both ID and Version fields) and returns their field names
// and files.
func entityFields(feature string) (fields, files []string, err error) {
	paths, _ := filepath.Glob(filepath.Join(feature, "*.go"))
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, nil, err
		}
		for _, decl := range f.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if !ok {
				continue
			}
			for _, spec := range gd.Specs {
				ts, ok := spec.(*ast.TypeSpec)
				if !ok {
					continue
				}
				st, ok := ts.Type.(*ast.StructType)
				if !ok {
					continue
				}
				var names []string
				for _, fl := range st.Fields.List {
					for _, n := range fl.Names {
						names = append(names, n.Name)
					}
				}
				if slices.Contains(names, "ID") && slices.Contains(names, "Version") {
					fields = append(fields, names...)
					if !slices.Contains(files, path) {
						files = append(files, path)
					}
				}
			}
		}
	}
	return fields, files, nil
}
