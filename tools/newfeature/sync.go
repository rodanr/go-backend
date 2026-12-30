package main

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// referenceFiles lists the files of the reference feature that become templates.
// Paths are relative to the project root; "notes" and "note" are replaced by
// sentinels in both paths and content.
var referenceFiles = []string{
	"internal/features/notes", // the whole feature directory
	"api/paths/notes.yaml",    // contract paths
	"api/schemas/note.yaml",   // contract schemas
	"db/migrations/00005_notes.sql",
}

var toSentinels = strings.NewReplacer(
	"Notes", sentPluralTitle, "notes", sentPlural,
	"Note", sentSingularTitle, "note", sentSingular,
)

// Sync regenerates the embedded templates from the reference feature. Run it
// (`make newfeature-sync`) after changing internal/features/notes.
func Sync(root string) error {
	dst := filepath.Join(root, "tools", "newfeature", "templates")
	if err := os.RemoveAll(dst); err != nil {
		return err
	}
	for _, ref := range referenceFiles {
		src := filepath.Join(root, filepath.FromSlash(ref))
		info, err := os.Stat(src)
		if err != nil {
			return fmt.Errorf("reference %s: %w (is the notes example feature still present?)", ref, err)
		}
		if !info.IsDir() {
			if err := copyTemplate(root, dst, src); err != nil {
				return err
			}
			continue
		}
		err = filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			return copyTemplate(root, dst, p)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func copyTemplate(root, dst, src string) error {
	rel, err := filepath.Rel(root, src)
	if err != nil {
		return err
	}
	rel = filepath.ToSlash(rel)
	data, err := os.ReadFile(src) //nolint:gosec // reading the project's own reference feature
	if err != nil {
		return err
	}
	out := toSentinels.Replace(rel)
	if strings.HasPrefix(out, "db/migrations/") {
		out = "db/migrations/MIGRATION_" + sentPlural + ".sql"
	}
	target := filepath.Join(dst, filepath.FromSlash(out)+".tmpl")
	if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
		return err
	}
	return os.WriteFile(target, []byte(toSentinels.Replace(string(data))), 0o600) //nolint:gosec // target is under the project's own templates directory
}
