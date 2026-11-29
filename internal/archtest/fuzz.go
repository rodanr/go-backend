package archtest

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var fuzzFunc = regexp.MustCompile(`(?m)^func (Fuzz\w+)\(`)

// CheckFuzzTargetsAreScripted fails when a fuzz target exists that scripts/fuzz.sh
// (what `make fuzz` and the weekly CI job run) does not list: a fuzz test nobody
// runs for longer than its seed corpus finds nothing.
func CheckFuzzTargetsAreScripted(root string) ([]Violation, error) {
	script, err := os.ReadFile(filepath.Join(root, "scripts", "fuzz.sh")) //nolint:gosec // fixed path under root
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	var out []Violation
	err = filepath.WalkDir(filepath.Join(root, "internal"), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, "_test.go") {
			return nil
		}
		b, err := os.ReadFile(path) //nolint:gosec // found by walking root
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		for _, m := range fuzzFunc.FindAllStringSubmatch(string(b), -1) {
			if !strings.Contains(string(script), m[1]) {
				out = append(out, Violation{
					Package: filepath.ToSlash(rel),
					Import:  "func " + m[1],
					Rule:    "every fuzz target is run by `make fuzz` and the weekly CI job",
					Fix:     "add `./<package> " + m[1] + "` to the targets in scripts/fuzz.sh",
				})
			}
		}
		return nil
	})
	return out, err
}
