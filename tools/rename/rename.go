package main

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Options describe one rename.
type Options struct {
	Root      string
	OldModule string // read from go.mod
	OldName   string // last element of OldModule
	NewModule string
	NewName   string
}

// Change is one file that will be rewritten.
type Change struct {
	Path         string
	Replacements int
	content      []byte
	mode         fs.FileMode
}

var (
	namePattern   = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)
	modulePattern = regexp.MustCompile(`^[A-Za-z0-9._~-]+(/[A-Za-z0-9._~-]+)*$`)
)

// skippedDirs are never scanned. tools/rename is skipped because its own tests
// and docs mention the template's names on purpose.
var skippedDirs = map[string]bool{
	".git": true, "bin": true, "tmp": true, "node_modules": true,
	".claude/worktrees": true, "tools/rename": true,
}

// skippedFiles hold checksums, not names.
var skippedFiles = map[string]bool{"go.sum": true, "tools.sum": true}

const maxFileSize = 2 << 20

// Validate checks the requested names before touching anything.
func (o Options) Validate() error {
	var problems []error
	if !namePattern.MatchString(o.NewName) {
		problems = append(problems, fmt.Errorf("name %q must be lowercase kebab-case, e.g. acme-api", o.NewName))
	}
	if !modulePattern.MatchString(o.NewModule) {
		problems = append(problems, fmt.Errorf("module %q is not a valid Go module path, e.g. github.com/acme/acme-api", o.NewModule))
	}
	if o.OldModule == "" || o.OldName == "" {
		problems = append(problems, errors.New("could not determine the current module from go.mod"))
	}
	return errors.Join(problems...)
}

// Plan computes every change without writing anything.
func Plan(o Options) ([]Change, error) {
	if err := o.Validate(); err != nil {
		return nil, err
	}
	var changes []Change

	err := filepath.WalkDir(o.Root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, relErr := filepath.Rel(o.Root, path)
		if relErr != nil {
			return relErr
		}
		rel = filepath.ToSlash(rel)

		if d.IsDir() {
			if skippedDirs[rel] {
				return filepath.SkipDir
			}
			return nil
		}
		if skippedFiles[d.Name()] || !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Size() > maxFileSize {
			return nil
		}
		data, err := os.ReadFile(path) //nolint:gosec // walking the project tree we were asked to rename
		if err != nil {
			return err
		}
		if isBinary(data) {
			return nil
		}

		out, n := replace(data, o)
		if n > 0 {
			changes = append(changes, Change{Path: rel, Replacements: n, content: out, mode: info.Mode().Perm()})
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("scan project: %w", err)
	}
	sort.Slice(changes, func(i, j int) bool { return changes[i].Path < changes[j].Path })
	return changes, nil
}

// replace rewrites the module path (and template GitHub repository URL when
// NewModule is a github.com/<owner>/<repo> path) first, then the bare project
// name. Placeholders stop the second pass from touching text the first pass
// just wrote.
func replace(data []byte, o Options) ([]byte, int) {
	const placeholder = "\x00MODULE\x00"
	const templateRepo = "github.com/rodanr/go-backend"
	mod := bytes.Count(data, []byte(o.OldModule))
	out := bytes.ReplaceAll(data, []byte(o.OldModule), []byte(placeholder))
	if strings.HasPrefix(o.NewModule, "github.com/") {
		mod += bytes.Count(out, []byte(templateRepo))
		out = bytes.ReplaceAll(out, []byte(templateRepo), []byte(placeholder))
	}
	name := bytes.Count(out, []byte(o.OldName))
	out = bytes.ReplaceAll(out, []byte(o.OldName), []byte(o.NewName))
	out = bytes.ReplaceAll(out, []byte(placeholder), []byte(o.NewModule))
	return out, mod + name
}

// Apply writes the planned changes, each through a temp file and rename so a
// crash cannot leave a half-written file.
func Apply(root string, changes []Change) error {
	for _, c := range changes {
		target := filepath.Join(root, filepath.FromSlash(c.Path))
		tmp, err := os.CreateTemp(filepath.Dir(target), ".rename-*")
		if err != nil {
			return fmt.Errorf("write %s: %w", c.Path, err)
		}
		if _, err := tmp.Write(c.content); err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
			return fmt.Errorf("write %s: %w", c.Path, err)
		}
		if err := tmp.Close(); err != nil {
			_ = os.Remove(tmp.Name())
			return fmt.Errorf("write %s: %w", c.Path, err)
		}
		if err := os.Chmod(tmp.Name(), c.mode); err != nil {
			_ = os.Remove(tmp.Name())
			return fmt.Errorf("chmod %s: %w", c.Path, err)
		}
		if err := os.Rename(tmp.Name(), target); err != nil {
			_ = os.Remove(tmp.Name())
			return fmt.Errorf("replace %s: %w", c.Path, err)
		}
	}
	return nil
}

// CurrentModule reads the module path from root/go.mod.
func CurrentModule(root string) (module, name string, err error) {
	data, err := os.ReadFile(filepath.Join(root, "go.mod")) //nolint:gosec // fixed file name under the project root
	if err != nil {
		return "", "", fmt.Errorf("read go.mod: %w", err)
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "module "); ok {
			module = strings.TrimSpace(rest)
			name = module[strings.LastIndex(module, "/")+1:]
			return module, name, nil
		}
	}
	return "", "", errors.New("go.mod has no module line")
}

func isBinary(data []byte) bool {
	n := min(len(data), 8000)
	return bytes.IndexByte(data[:n], 0) >= 0
}
