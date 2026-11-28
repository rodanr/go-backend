package archtest

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"path/filepath"
	"strings"

	"golang.org/x/tools/go/packages"
)

// CheckEntityFieldWrites enforces "never assign entity fields outside the entity
// file and postgres/mapping.go", using type information.
//
// The entity has exported fields so the repository can load and save it, but its
// rules (who may edit, what is valid) are only guaranteed if every change goes
// through its methods. Use cases, httpapi and worker code must therefore not
// assign the fields of an entity, or of a struct declared in an entity file (an
// order line, say).
//
// It resolves the type of the thing being assigned to, so an input struct that
// merely shares a field name (in.Title = ...) is not flagged, and a child
// entity without an ID/Version is still protected. Files that declare an entity
// are exempt (they are the entity), and so is postgres/mapping.go, which is not
// scanned: only the feature root, httpapi and worker are.
func CheckEntityFieldWrites(root string) ([]Violation, error) {
	pkgs, err := packages.Load(&packages.Config{
		// No NeedDeps: dependencies come from compiled export data, which keeps
		// the check fast; only the module's own packages are type-checked from source.
		Mode: packages.NeedName | packages.NeedFiles | packages.NeedSyntax | packages.NeedTypes | packages.NeedTypesInfo,
		Dir:  root,
	}, "./internal/...")
	if err != nil {
		return nil, fmt.Errorf("load packages: %w", err)
	}
	for _, p := range pkgs {
		if len(p.Errors) > 0 {
			return nil, fmt.Errorf("package %s does not compile: %w", p.PkgPath, p.Errors[0])
		}
	}

	// Pass 1: the protected types, and the files that declare an entity.
	protected := map[string]bool{} // "<pkg path>.<type name>"
	entityFiles := map[string]bool{}
	for _, p := range pkgs {
		if feature, sub := splitInternal(p.PkgPath); feature == "" || sub != "" {
			continue
		}
		for _, f := range p.Syntax {
			if !declaresEntity(f) {
				continue
			}
			entityFiles[p.Fset.Position(f.Pos()).Filename] = true
			for _, d := range f.Decls {
				gd, ok := d.(*ast.GenDecl)
				if !ok || gd.Tok != token.TYPE {
					continue
				}
				for _, spec := range gd.Specs {
					if ts, ok := spec.(*ast.TypeSpec); ok {
						if _, isStruct := ts.Type.(*ast.StructType); isStruct {
							protected[p.PkgPath+"."+ts.Name.Name] = true
						}
					}
				}
			}
		}
	}

	// Pass 2: assignments to a protected type's fields.
	var out []Violation
	for _, p := range pkgs {
		feature, sub := splitInternal(p.PkgPath)
		if feature == "" || (sub != "" && sub != "httpapi" && sub != "worker") {
			continue
		}
		for _, f := range p.Syntax {
			file := p.Fset.Position(f.Pos()).Filename
			if entityFiles[file] || strings.HasSuffix(file, "_test.go") {
				continue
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
					sel := assignedSelector(t)
					if sel == nil || !writesProtectedField(p.TypesInfo, sel, protected) {
						continue
					}
					rel, _ := filepath.Rel(filepath.Join(root, "internal"), file)
					out = append(out, Violation{
						Package: filepath.ToSlash(rel),
						Import:  p.Fset.Position(sel.Pos()).String(),
						Rule:    "do not assign entity fields outside the entity file and postgres/mapping.go",
						Fix:     "change the entity through its methods (New<Entity>, Edit, Archive, ...) so its rules apply; add a method if none fits",
					})
				}
				return true
			})
		}
	}
	return out, nil
}

// splitInternal returns the feature and the sub-package ("" for the feature
// root) of an import path under internal/, or "" when the path is not a feature.
func splitInternal(pkgPath string) (feature, sub string) {
	_, rel, ok := strings.Cut(pkgPath, "/internal/")
	if !ok {
		return "", ""
	}
	feature, sub, _ = strings.Cut(rel, "/")
	if !IsModuleName(feature) {
		return "", ""
	}
	return feature, sub
}

// declaresEntity reports whether f declares a struct with ID and Version fields.
func declaresEntity(f *ast.File) bool {
	for _, d := range f.Decls {
		gd, ok := d.(*ast.GenDecl)
		if !ok || gd.Tok != token.TYPE {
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
			names := map[string]bool{}
			for _, fl := range st.Fields.List {
				for _, n := range fl.Names {
					names[n.Name] = true
				}
			}
			if names["ID"] && names["Version"] {
				return true
			}
		}
	}
	return false
}

// assignedSelector finds the field selector an assignment writes through:
// p.Name, p.Lines[0].Qty (the outer selector) or p.Lines[0] = x (p.Lines).
func assignedSelector(e ast.Expr) *ast.SelectorExpr {
	for {
		switch x := e.(type) {
		case *ast.SelectorExpr:
			return x
		case *ast.IndexExpr:
			e = x.X
		case *ast.ParenExpr:
			e = x.X
		case *ast.StarExpr:
			e = x.X
		default:
			return nil
		}
	}
}

// writesProtectedField reports whether sel selects a field of a protected struct.
func writesProtectedField(info *types.Info, sel *ast.SelectorExpr, protected map[string]bool) bool {
	s := info.Selections[sel]
	if s == nil || s.Kind() != types.FieldVal {
		return false
	}
	t := s.Recv()
	if ptr, ok := t.(*types.Pointer); ok {
		t = ptr.Elem()
	}
	named, ok := t.(*types.Named)
	if !ok || named.Obj().Pkg() == nil {
		return false
	}
	return protected[named.Obj().Pkg().Path()+"."+named.Obj().Name()]
}
