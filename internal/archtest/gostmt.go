package archtest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
)

// goStmtAllowed lists directories under internal/ where `go` statements are
// permitted. Business code never spawns goroutines: concurrency lives in
// platform packages (lifecycle, jobs) that own shutdown and error handling.
var goStmtAllowed = []string{"platform", "infra", "gen", "archtest"}

// CheckNoGoStatements scans non-test Go files under root/internal for `go`
// statements outside the allowed directories.
func CheckNoGoStatements(root string) ([]Violation, error) {
	internal := filepath.Join(root, "internal")
	var out []Violation

	err := filepath.WalkDir(internal, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel, _ := filepath.Rel(internal, path)
		top, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
		if slices.Contains(goStmtAllowed, top) {
			return nil
		}

		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		ast.Inspect(file, func(n ast.Node) bool {
			if g, ok := n.(*ast.GoStmt); ok {
				out = append(out, Violation{
					Package: filepath.ToSlash(rel),
					Import:  fset.Position(g.Pos()).String(),
					Rule:    "no go statements outside internal/platform",
					Fix:     "use a platform helper (jobs for background work, lifecycle for goroutines) so shutdown and errors are handled",
				})
			}
			return true
		})
		return nil
	})
	return out, err
}
