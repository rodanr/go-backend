package migrations_test

import (
	"io/fs"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"example.com/go-backend/db/migrations"
)

var versionRe = regexp.MustCompile(`^(\d+)_.+\.sql$`)

// TestVersionsAreUnique guards against two branches that each add the next
// number (both pass CI alone, then goose fails at startup after the merge).
func TestVersionsAreUnique(t *testing.T) {
	t.Parallel()

	entries, err := fs.ReadDir(migrations.FS, ".")
	if err != nil {
		t.Fatal(err)
	}
	byVersion := map[int][]string{}
	highest := 0
	for _, e := range entries {
		m := versionRe.FindStringSubmatch(e.Name())
		if m == nil {
			t.Errorf("%s: migration files are named <number>_<name>.sql", e.Name())
			continue
		}
		v, _ := strconv.Atoi(m[1])
		byVersion[v] = append(byVersion[v], e.Name())
		highest = max(highest, v)
	}
	for v, names := range byVersion {
		if len(names) > 1 {
			t.Errorf("version %d is used by %s: renumber the newer file above %d (rebase, then run `make migration name=<change>` again)",
				v, strings.Join(names, " and "), highest)
		}
	}
}
