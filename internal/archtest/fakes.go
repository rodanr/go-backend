package archtest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// CheckNoRepositoryFakes fails when a feature's Repository interface has a
// hand-written implementation outside the feature's own postgres package.
//
// The domain package owns the Repository interface (<m>/domain/repository.go) so
// the use cases do not depend on Postgres, but that makes a fake easy to write,
// and a fake only proves the use cases against themselves. Tests use the real repository
// over a real database (testutil.NewDB). Third-party boundaries (the outbox,
// mail) may be faked: they are not Repository interfaces.
//
// A feature that has a postgres package must declare its Repository interface
// in <m>/domain/repository.go; otherwise the guard would silently skip the feature.
func CheckNoRepositoryFakes(root string) ([]Violation, error) {
	internal := filepath.Join(root, "internal")
	entries, err := os.ReadDir(internal)
	if err != nil {
		return nil, err
	}

	var out []Violation
	for _, e := range entries {
		if !e.IsDir() || !IsFeatureName(e.Name()) {
			continue
		}
		methods, err := repositoryMethods(filepath.Join(internal, e.Name(), "domain", "repository.go"))
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		if len(methods) == 0 {
			if info, statErr := os.Stat(filepath.Join(internal, e.Name(), "postgres")); statErr == nil && info.IsDir() {
				out = append(out, Violation{
					Package: e.Name(),
					Import:  "(missing Repository interface)",
					Rule:    "a feature with a postgres package must declare `type Repository interface` in <m>/domain/repository.go",
					Fix:     "declare the interface in <m>/domain, next to the data types it uses; <m>/postgres implements it and <m>/service consumes it",
				})
			}
			continue
		}

		err = filepath.WalkDir(internal, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !d.IsDir() {
				return nil
			}
			rel, _ := filepath.Rel(internal, path)
			if first, _, _ := strings.Cut(filepath.ToSlash(rel), "/"); first == "gen" {
				return filepath.SkipDir
			}
			// Real repositories (this feature's and every other feature's) are the
			// implementations the rule wants; only look elsewhere for fakes.
			if filepath.Base(path) == "postgres" && filepath.Dir(path) != internal && IsFeatureName(filepath.Base(filepath.Dir(path))) {
				return nil
			}
			// A feature's Service legitimately has the same method names as a
			// Repository (Create, Get, ...), so in the feature's service package that
			// one receiver is exempt; any other type there, in a test or not, is
			// checked.
			isFeaturePkg := filepath.Base(path) == "service" && filepath.Dir(filepath.Dir(path)) == internal &&
				IsFeatureName(filepath.Base(filepath.Dir(path)))
			types, err := methodSets(path, false)
			if err != nil {
				return err
			}
			for name, have := range types {
				if isFeaturePkg && name == "Service" {
					continue
				}
				if hasAll(have, methods) {
					out = append(out, Violation{
						Package: filepath.ToSlash(rel),
						Import:  "type " + name,
						Rule:    "no hand-written fake of " + e.Name() + ".Repository",
						Fix:     "test against the real repository: " + e.Name() + "/postgres.New(testutil.NewDB(t), ...). Only third-party boundaries (outbox, mail) get fakes",
					})
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	embedded, err := embeddedRepositoryFakes(internal)
	if err != nil {
		return nil, err
	}
	return append(out, embedded...), nil
}

// embeddedRepositoryFakes finds structs that embed a feature's domain.Repository
// interface. A fake that embeds it and overrides only what a test needs has too
// few methods of its own for the method-set check above, yet it is still a fake.
func embeddedRepositoryFakes(internal string) ([]Violation, error) {
	var out []Violation
	err := filepath.WalkDir(internal, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(internal, path)
		if first, _, _ := strings.Cut(filepath.ToSlash(rel), "/"); first == "gen" {
			return filepath.SkipDir
		}
		names, err := repositoryEmbedders(path)
		if err != nil {
			return err
		}
		for _, name := range names {
			out = append(out, Violation{
				Package: filepath.ToSlash(rel),
				Import:  "type " + name,
				Rule:    "no hand-written fake of a feature's domain.Repository (embedding the interface is still a fake)",
				Fix:     "test against the real repository: <m>/postgres.New(testutil.NewDB(t), ...). Only third-party boundaries (outbox, mail) get fakes",
			})
		}
		return nil
	})
	return out, err
}

// repositoryEmbedders returns the struct types in the Go files directly in dir
// that embed domain.Repository (by that import name; an aliased import is not seen).
func repositoryEmbedders(dir string) ([]string, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		return nil, err
	}
	var names []string
	for _, file := range files {
		f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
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
				for _, field := range st.Fields.List {
					if len(field.Names) == 0 && isDomainRepository(field.Type) {
						names = append(names, ts.Name.Name)
					}
				}
			}
		}
	}
	return names, nil
}

func isDomainRepository(e ast.Expr) bool {
	if star, ok := e.(*ast.StarExpr); ok {
		e = star.X
	}
	sel, ok := e.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Repository" {
		return false
	}
	x, ok := sel.X.(*ast.Ident)
	return ok && x.Name == "domain"
}

// repositoryMethods returns the method names of `type Repository interface` in file.
func repositoryMethods(file string) ([]string, error) {
	f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, decl := range f.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, spec := range gd.Specs {
			ts, ok := spec.(*ast.TypeSpec)
			if !ok || ts.Name.Name != "Repository" {
				continue
			}
			it, ok := ts.Type.(*ast.InterfaceType)
			if !ok {
				continue
			}
			for _, m := range it.Methods.List {
				for _, n := range m.Names {
					names = append(names, n.Name)
				}
			}
		}
	}
	return names, nil
}

// methodSets returns, for the Go files directly in dir (only the tests when
// testsOnly), the method names declared on each receiver type.
func methodSets(dir string, testsOnly bool) (map[string][]string, error) {
	return methodSetsOf(dir, func(file string) bool { return !testsOnly || strings.HasSuffix(file, "_test.go") })
}

// methodSetsOf returns the method names declared on each receiver type in the
// Go files directly in dir for which keep returns true.
func methodSetsOf(dir string, keep func(file string) bool) (map[string][]string, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		return nil, err
	}
	sets := map[string][]string{}
	for _, file := range files {
		if !keep(file) {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		for _, decl := range f.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Recv == nil || len(fd.Recv.List) == 0 {
				continue
			}
			if name := receiverName(fd.Recv.List[0].Type); name != "" {
				sets[name] = append(sets[name], fd.Name.Name)
			}
		}
	}
	return sets, nil
}

func receiverName(e ast.Expr) string {
	switch t := e.(type) {
	case *ast.StarExpr:
		return receiverName(t.X)
	case *ast.Ident:
		return t.Name
	case *ast.IndexExpr:
		return receiverName(t.X)
	}
	return ""
}

func hasAll(have, want []string) bool {
	for _, w := range want {
		if !slices.Contains(have, w) {
			return false
		}
	}
	return true
}

// CheckNoPortFakes fails when a test hand-writes a fake of a port that another
// feature satisfies.
//
// A port is an interface a feature declares in its service package for something it
// needs from outside (service/ports.go). When a port is third-party (a mailer, a hasher)
// a fake in tests is fine. When another feature's types already have all the
// port's methods, the port is a cross-feature seam and a fake only proves the
// consumer against itself: the test must wire the real provider (over
// testutil.NewDB) instead, like it does for the Repository.
//
// Like CheckNoRepositoryFakes this matches method names, not types: a type
// whose methods include all of the port's methods is treated as satisfying it.
func CheckNoPortFakes(root string) ([]Violation, error) {
	internal := filepath.Join(root, "internal")
	entries, err := os.ReadDir(internal)
	if err != nil {
		return nil, err
	}
	var features []string
	for _, e := range entries {
		if e.IsDir() && IsFeatureName(e.Name()) {
			features = append(features, e.Name())
		}
	}

	// Each feature's non-test method sets, and the interfaces its service package declares.
	provided := map[string]map[string][]string{}
	ports := map[string]map[string][]string{}
	for _, f := range features {
		dir := filepath.Join(internal, f, "service")
		sets, err := methodSetsOf(dir, func(file string) bool { return !strings.HasSuffix(file, "_test.go") })
		if err != nil {
			return nil, err
		}
		provided[f] = sets
		ifaces, err := interfaceMethods(dir)
		if err != nil {
			return nil, err
		}
		ports[f] = ifaces
	}

	var out []Violation
	for _, consumer := range features {
		tests, err := methodSetsOf(filepath.Join(internal, consumer, "service"), func(file string) bool { return strings.HasSuffix(file, "_test.go") })
		if err != nil {
			return nil, err
		}
		for port, methods := range ports[consumer] {
			provider := providerOf(features, consumer, provided, methods)
			if provider == "" {
				continue // a third-party port: fakes are fine
			}
			for typeName, have := range tests {
				if !hasAll(have, methods) {
					continue
				}
				out = append(out, Violation{
					Package: consumer + "/service/" + testFileDeclaring(filepath.Join(internal, consumer, "service"), typeName),
					Import:  "type " + typeName,
					Rule:    "no hand-written fake of " + consumer + "." + port + ", a port that " + provider + " satisfies",
					Fix:     "wire the real " + provider + " service.Service in the test (service.NewService over " + provider + "/postgres.New(testutil.NewDB(t), ...)); only third-party ports get fakes",
				})
			}
		}
	}
	slices.SortFunc(out, func(a, b Violation) int { return strings.Compare(a.Package+a.Import, b.Package+b.Import) })
	return out, nil
}

// providerOf returns another feature with a type that has every method, or "".
func providerOf(features []string, consumer string, provided map[string]map[string][]string, methods []string) string {
	if len(methods) == 0 {
		return ""
	}
	for _, f := range features {
		if f == consumer {
			continue
		}
		for _, have := range provided[f] {
			if hasAll(have, methods) {
				return f
			}
		}
	}
	return ""
}

// interfaceMethods returns the method names of each interface declared in the
// non-test files directly in dir.
func interfaceMethods(dir string) (map[string][]string, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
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
				it, ok := ts.Type.(*ast.InterfaceType)
				if !ok {
					continue
				}
				var names []string
				for _, m := range it.Methods.List {
					for _, n := range m.Names {
						names = append(names, n.Name)
					}
				}
				if len(names) > 0 {
					out[ts.Name.Name] = names
				}
			}
		}
	}
	return out, nil
}

// testFileDeclaring returns the _test.go file in dir that declares typeName.
func testFileDeclaring(dir, typeName string) string {
	files, _ := filepath.Glob(filepath.Join(dir, "*_test.go"))
	for _, file := range files {
		f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.SkipObjectResolution)
		if err != nil {
			continue
		}
		for _, decl := range f.Decls {
			if gd, ok := decl.(*ast.GenDecl); ok {
				for _, spec := range gd.Specs {
					if ts, ok := spec.(*ast.TypeSpec); ok && ts.Name.Name == typeName {
						return filepath.Base(file)
					}
				}
			}
		}
	}
	return "(test file)"
}
