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
// hand-written implementation outside the feature's own repository package.
//
// The domain package owns the Repository interface (<m>/domain/repository.go) so the
// service does not depend on Postgres, but that makes a fake easy to write, and
// a fake only proves the service against itself. Tests use the real repository
// over a real database (testutil.NewDB). Third-party boundaries (the outbox,
// mail) may be faked: they are not Repository interfaces.
//
// A feature that has a repository package must declare its Repository interface
// in <m>/domain/repository.go; otherwise the guard would silently skip the feature.
func CheckNoRepositoryFakes(root string) ([]Violation, error) {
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
		methods, err := repositoryMethods(filepath.Join(internal, e.Name(), "domain", "repository.go"))
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		if len(methods) == 0 {
			if info, statErr := os.Stat(filepath.Join(internal, e.Name(), "repository")); statErr == nil && info.IsDir() {
				out = append(out, Violation{
					Package: e.Name(),
					Import:  "(missing Repository interface)",
					Rule:    "a feature with a repository package must declare `type Repository interface` in <m>/domain/repository.go",
					Fix:     "declare the interface in <m>/domain, next to the data types it uses; <m>/repository implements it and <m>/service consumes it",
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
			if filepath.Base(path) == "repository" && filepath.Dir(path) != internal && IsModuleName(filepath.Base(filepath.Dir(path))) {
				return nil
			}
			// A feature's Service legitimately has the same method names as a
			// Repository (Create, Get, ...), so in the feature's domain and service
			// packages that one receiver is exempt; any other type there, in a test
			// or not, is checked.
			parent := filepath.Dir(path)
			isFeaturePkg := (filepath.Base(path) == "domain" || filepath.Base(path) == "service") &&
				filepath.Dir(parent) == internal && IsModuleName(filepath.Base(parent))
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
						Fix:     "test against the real repository: " + e.Name() + "/repository.New(testutil.NewDB(t), ...). Only third-party boundaries (outbox, mail) get fakes",
					})
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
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
	files, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		return nil, err
	}
	sets := map[string][]string{}
	for _, file := range files {
		if testsOnly && !strings.HasSuffix(file, "_test.go") {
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
