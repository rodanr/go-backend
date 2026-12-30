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

// CheckPortsHaveNoImplementations verifies that every feature's ports/ package
// under internal/features/<m>/ports contains only interfaces, DTOs, commands,
// queries and configuration structs—never concrete implementations of outbound
// or inbound port methods (ADR 0022).
//
// It returns the violations and the number of feature ports/ packages scanned
// so TestRepository can assert the check is not silently a no-op.
func CheckPortsHaveNoImplementations(root string) ([]Violation, int, error) {
	featuresDir := filepath.Join(root, "internal", "features")
	entries, err := os.ReadDir(featuresDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, 0, nil
		}
		return nil, 0, err
	}

	var out []Violation
	scanned := 0
	for _, e := range entries {
		if !e.IsDir() || !IsFeatureName(e.Name()) {
			continue
		}
		portsDir := filepath.Join(featuresDir, e.Name(), "ports")
		files, err := filepath.Glob(filepath.Join(portsDir, "*.go"))
		if err != nil {
			return nil, scanned, err
		}
		hasNonTest := false
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			hasNonTest = true
			f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.SkipObjectResolution)
			if err != nil {
				return nil, scanned, err
			}
			for _, decl := range f.Decls {
				fd, ok := decl.(*ast.FuncDecl)
				if !ok || fd.Recv == nil || len(fd.Recv.List) == 0 {
					continue
				}
				// Plain value/contract marker methods (String, LogValue, and jobs.Args Kind)
				// are allowed on DTOs; any other method on a type in ports/ indicates behavior
				// or an implementation leaking into the contract package.
				if fd.Name.Name == "String" || fd.Name.Name == "LogValue" || fd.Name.Name == "Kind" {
					continue
				}
				recv := recvTypeName(fd.Recv.List[0].Type)
				out = append(out, Violation{
					Package: "features/" + e.Name() + "/ports/" + filepath.Base(file),
					Import:  "func (" + recv + ") " + fd.Name.Name,
					Rule:    "a feature's ports/ package defines contracts and DTOs only, with zero implementations (ADR 0022)",
					Fix:     "move behavior to domain/, orchestration to app/{command,query}/, or persistence/transport to adapters/",
				})
			}
		}
		if hasNonTest {
			scanned++
		}
	}
	slices.SortFunc(out, func(a, b Violation) int { return strings.Compare(a.Package+a.Import, b.Package+b.Import) })
	return out, scanned, nil
}
