package archtest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// CheckEntityFieldWrites enforces "never assign entity fields outside the entity
// file and repository/mapping.go".
//
// The entity (a struct with ID and Version fields in the feature's domain package) has
// exported fields so the repository can load and save it. Its rules are only
// guaranteed if every change goes through its methods, so service and handler
// code must not assign its fields directly. The check is a name-based heuristic
// (no type information): it flags assignments to a selector whose name is an
// entity field, in non-test files of the feature's service and handler packages.
// The entity itself lives in the feature's domain package.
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

		for _, dir := range []string{filepath.Join(feature, "service"), filepath.Join(feature, "worker"), filepath.Join(feature, "handler")} {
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
								Rule:    "do not assign entity fields outside the entity file and repository/mapping.go",
								Fix:     "change the entity through its methods (New, Edit, Archive, ...) so its rules apply; add a method if none fits",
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

// entityFields finds structs in the feature's domain package that look like
// entities (they have both ID and Version fields) and returns their field names
// and files.
func entityFields(feature string) (fields, files []string, err error) {
	paths, _ := filepath.Glob(filepath.Join(feature, "domain", "*.go"))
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
					files = append(files, path)
				}
			}
		}
	}
	return fields, files, nil
}
