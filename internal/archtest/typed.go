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

// CheckEntityFieldWrites enforces aggregate encapsulation across every feature
// under internal/features/<m>/, using Go type information.
//
// In ADR 0022, aggregates in domain/ keep their state fields unexported and are
// created only via New<Entity> or Rehydrate<Entity>(<Entity>Snapshot). This
// check guarantees that:
//   - aggregate structs in domain/ do not expose exported state fields (except
//     mechanical *Snapshot DTOs used for rehydration);
//   - non-domain packages (ports, app/*, adapters/*) never construct an
//     aggregate with a struct literal (&domain.Note{}), overwrite one (*n = ...),
//     take the address of a protected field, or assign fields of protected
//     domain structs.
//
// It returns the violations and the count of protected aggregate types found so
// callers (such as TestRepository) can assert the check is not silently a no-op.
func CheckEntityFieldWrites(root string) ([]Violation, int, error) {
	pkgs, err := packages.Load(&packages.Config{
		// No NeedDeps: dependencies come from compiled export data, which keeps
		// the check fast; only the feature's own packages are type-checked from source.
		Mode: packages.NeedName | packages.NeedFiles | packages.NeedSyntax | packages.NeedTypes | packages.NeedTypesInfo,
		Dir:  root,
	}, "./internal/...")
	if err != nil {
		return nil, 0, fmt.Errorf("load packages: %w", err)
	}
	for _, p := range pkgs {
		if len(p.Errors) > 0 {
			return nil, 0, fmt.Errorf("package %s does not compile: %w", p.PkgPath, p.Errors[0])
		}
	}

	var out []Violation

	// Pass 1: identify aggregate types in internal/features/<m>/domain and verify
	// their state fields are unexported. Mechanical *Snapshot DTOs are exempt.
	protected := map[string]bool{} // "<pkg path>.<type name>"
	aggregates := 0
	for _, p := range pkgs {
		feature, sub := splitFeature(p.PkgPath)
		if feature == "" || sub != "domain" {
			continue
		}
		for _, f := range p.Syntax {
			file := p.Fset.Position(f.Pos()).Filename
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			fileAggs := aggregateStructs(f)
			if len(fileAggs) == 0 {
				continue
			}
			rel, _ := filepath.Rel(filepath.Join(root, "internal"), file)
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
					st, isStruct := ts.Type.(*ast.StructType)
					if !isStruct || strings.HasSuffix(ts.Name.Name, "Snapshot") {
						continue
					}
					protected[p.PkgPath+"."+ts.Name.Name] = true
					if !fileAggs[ts.Name.Name] {
						continue
					}
					aggregates++
					for _, fl := range st.Fields.List {
						for _, name := range fl.Names {
							if name.IsExported() {
								out = append(out, Violation{
									Package: filepath.ToSlash(rel),
									Import:  ts.Name.Name + "." + name.Name,
									Rule:    "domain aggregate fields must be unexported so state changes only through aggregate methods (ADR 0022)",
									Fix:     "make " + name.Name + " unexported, expose a getter if needed, and use " + ts.Name.Name + "Snapshot + Rehydrate" + ts.Name.Name + " for persistence",
								})
							}
						}
					}
				}
			}
		}
	}

	// Pass 2: forbid struct literals, whole-struct overwrites, field writes and
	// field pointers of protected domain types outside domain/.
	for _, p := range pkgs {
		feature, sub := splitFeature(p.PkgPath)
		if feature == "" || sub == "domain" || sub == "events" {
			continue
		}
		for _, f := range p.Syntax {
			file := p.Fset.Position(f.Pos()).Filename
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			rel, _ := filepath.Rel(filepath.Join(root, "internal"), file)
			report := func(pos token.Pos, rule, fix string) {
				out = append(out, Violation{Package: filepath.ToSlash(rel), Import: p.Fset.Position(pos).String(), Rule: rule, Fix: fix})
			}
			ast.Inspect(f, func(n ast.Node) bool {
				if lit, ok := n.(*ast.CompositeLit); ok && isProtected(p.TypesInfo.TypeOf(lit), protected) {
					report(lit.Pos(),
						"do not build a domain aggregate with a struct literal outside the domain package: it skips New<Entity> and Rehydrate<Entity>",
						"call domain.New<Entity> for new aggregates or domain.Rehydrate<Entity>(domain.<Entity>Snapshot{...}) in adapters/postgres")
					return true
				}
				if u, ok := n.(*ast.UnaryExpr); ok && u.Op == token.AND {
					if sel := assignedSelector(u.X); sel != nil && writesProtectedField(p.TypesInfo, sel, protected) {
						report(u.Pos(),
							"do not take the address of an entity field outside the domain package: a pointer lets the field be changed without its rules",
							"change the entity through its methods; add a method if none fits")
					}
				}
				var targets []ast.Expr
				switch st := n.(type) {
				case *ast.AssignStmt:
					targets = st.Lhs
				case *ast.IncDecStmt:
					targets = []ast.Expr{st.X}
				}
				for _, t := range targets {
					if star, ok := ast.Unparen(t).(*ast.StarExpr); ok && isProtected(p.TypesInfo.TypeOf(star), protected) {
						report(star.Pos(),
							"do not overwrite a whole entity (*p = ...) outside the domain package: it bypasses every rule",
							"change the entity through its methods; add a method if none fits")
						continue
					}
					sel := assignedSelector(t)
					if sel == nil || !writesProtectedField(p.TypesInfo, sel, protected) {
						continue
					}
					report(sel.Pos(),
						"do not assign entity fields outside the domain package",
						"change the entity through its methods (New<Entity>, Edit, Archive, ...) so its rules apply; add a method if none fits")
				}
				return true
			})
		}
	}
	return out, aggregates, nil
}

// splitFeature returns the feature name and sub-package ("domain", "ports",
// "app/command", "adapters/postgres", ...) of an import path under
// internal/features/<feature>/, or "" when the path is not a feature package.
func splitFeature(pkgPath string) (feature, sub string) {
	_, rel, ok := strings.Cut(pkgPath, "/internal/features/")
	if !ok {
		return "", ""
	}
	feature, sub, _ = strings.Cut(rel, "/")
	if feature == "" || !IsFeatureName(feature) {
		return "", ""
	}
	return feature, sub
}

// aggregateStructs returns the names of struct types in f that are aggregates:
// non-*Snapshot structs with (id/ID and version/Version) fields, or structs
// that declare a PullEvents method.
func aggregateStructs(f *ast.File) map[string]bool {
	pullEvents := map[string]bool{}
	for _, d := range f.Decls {
		fd, ok := d.(*ast.FuncDecl)
		if !ok || fd.Recv == nil || len(fd.Recv.List) == 0 || fd.Name.Name != "PullEvents" {
			continue
		}
		if name := recvTypeName(fd.Recv.List[0].Type); name != "" {
			pullEvents[name] = true
		}
	}

	out := map[string]bool{}
	for _, d := range f.Decls {
		gd, ok := d.(*ast.GenDecl)
		if !ok || gd.Tok != token.TYPE {
			continue
		}
		for _, spec := range gd.Specs {
			ts, ok := spec.(*ast.TypeSpec)
			if !ok || strings.HasSuffix(ts.Name.Name, "Snapshot") {
				continue
			}
			st, ok := ts.Type.(*ast.StructType)
			if !ok {
				continue
			}
			if pullEvents[ts.Name.Name] {
				out[ts.Name.Name] = true
				continue
			}
			names := map[string]bool{}
			for _, fl := range st.Fields.List {
				for _, n := range fl.Names {
					names[strings.ToLower(n.Name)] = true
				}
			}
			if names["id"] && names["version"] {
				out[ts.Name.Name] = true
			}
		}
	}
	return out
}

func recvTypeName(e ast.Expr) string {
	switch t := e.(type) {
	case *ast.StarExpr:
		return recvTypeName(t.X)
	case *ast.Ident:
		return t.Name
	case *ast.IndexExpr:
		return recvTypeName(t.X)
	}
	return ""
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

// isProtected reports whether t is a protected struct type or a pointer to one.
func isProtected(t types.Type, protected map[string]bool) bool {
	if ptr, ok := t.(*types.Pointer); ok {
		t = ptr.Elem()
	}
	named, ok := t.(*types.Named)
	return ok && named.Obj().Pkg() != nil && protected[named.Obj().Pkg().Path()+"."+named.Obj().Name()]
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
