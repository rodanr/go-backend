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
// pure and every change goes through its methods, so two checks guard it:
// CheckEntityImports (here, per file) and CheckEntityFieldWrites (typed.go).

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
