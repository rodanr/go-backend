// Command newfeature scaffolds a business feature with the shape of the reference
// feature (internal/notes): the domain package (entity and Repository interface),
// the service package (Service and use cases), and its events, postgres and httpapi
// packages, a README, a migration, sqlc queries, OpenAPI paths and tests.
//
//	go run ./tools/newfeature --name projects --singular project          # preview
//	go run ./tools/newfeature --name projects --singular project --apply  # write
//	go run ./tools/newfeature sync                                         # refresh templates from internal/notes
//
// It writes the files, appends the sqlc entry and adds the paths and tag to
// api/openapi.yaml; it then prints the few lines to add to internal/bootstrap,
// which is wired by hand on purpose. Run `make gen` afterwards.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "sync" {
		fs := flag.NewFlagSet("sync", flag.ContinueOnError)
		fs.SetOutput(stderr)
		root := fs.String("root", ".", "project root")
		if err := fs.Parse(args[1:]); err != nil {
			return 2
		}
		if err := Sync(*root); err != nil {
			_, _ = fmt.Fprintln(stderr, "newfeature:", err)
			return 1
		}
		_, _ = fmt.Fprintln(stdout, "templates refreshed from internal/notes")
		return 0
	}

	fs := flag.NewFlagSet("newfeature", flag.ContinueOnError)
	fs.SetOutput(stderr)
	plural := fs.String("name", "", "feature name, plural, lowercase (package and route), e.g. projects")
	singular := fs.String("singular", "", "singular name (type and operations), e.g. project")
	root := fs.String("root", ".", "project root")
	apply := fs.Bool("apply", false, "write the files (default is a preview)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	names := Names{Plural: *plural, Singular: *singular}

	if err := Scaffold(*root, names, *apply, stdout); err != nil {
		_, _ = fmt.Fprintln(stderr, "newfeature:", err)
		return 1
	}
	return 0
}

// Scaffold renders and (when apply) writes a feature under root.
func Scaffold(root string, n Names, apply bool, out io.Writer) error {
	if err := n.Validate(); err != nil {
		return err
	}
	modulePath, err := currentModule(root)
	if err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(root, "internal", n.Plural)); err == nil {
		return fmt.Errorf("internal/%s already exists", n.Plural)
	}
	number, err := NextMigrationNumber(root)
	if err != nil {
		return err
	}
	files, err := Render(n, number)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return fmt.Errorf("no templates are embedded: run `go run ./tools/newfeature sync` from a checkout that has internal/notes")
	}

	_, _ = fmt.Fprintf(out, "feature %s (%s) -> internal/%s, migration %05d\n", n.Plural, n.Singular, n.Plural, number)
	for _, f := range files {
		_, _ = fmt.Fprintf(out, "  create  %s\n", f.Path)
	}
	_, _ = fmt.Fprintln(out, "  edit    sqlc.yaml (append the feature's entry)")
	_, _ = fmt.Fprintln(out, "  edit    api/openapi.yaml (tag and paths)")

	if !apply {
		_, _ = fmt.Fprintln(out, "\nPreview only. Re-run with --apply to write.")
		return nil
	}
	for _, f := range files {
		target := filepath.Join(root, filepath.FromSlash(f.Path))
		if _, err := os.Stat(target); err == nil {
			return fmt.Errorf("%s already exists", f.Path)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
			return err
		}
		if err := os.WriteFile(target, f.Content, 0o600); err != nil {
			return err
		}
	}
	if err := patchSQLC(root, n); err != nil {
		return err
	}
	if err := patchOpenAPI(root, n); err != nil {
		return err
	}
	_, _ = fmt.Fprint(out, nextSteps(modulePath, n))
	return nil
}

func currentModule(root string) (string, error) {
	data, err := os.ReadFile(filepath.Join(root, "go.mod")) //nolint:gosec // fixed file under the project root
	if err != nil {
		return "", fmt.Errorf("read go.mod: %w", err)
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "module "); ok {
			return strings.TrimSpace(rest), nil
		}
	}
	return "", fmt.Errorf("go.mod has no module line")
}

func nextSteps(modulePath string, n Names) string {
	p, t := n.Plural, title(n.Singular)
	return fmt.Sprintf(`
Written. Next:

 1. Edit the migration, the entity (internal/%[1]s/domain) and the use cases
    (internal/%[1]s/service) so they describe your resource (the scaffold is the notes
    example renamed: title/body/archive). Keep names and shapes consistent: spec,
    SQL, entity and internal/%[1]s/httpapi must agree.
 2. make gen        # generates the API interface and typed SQL
 3. Wire the feature: add internal/bootstrap/wire_%[1]s.go (copy wire_notes.go):

      func wire%[4]s(d deps) *%[1]shttp.Handler {
          svc := %[1]ssvc.NewService(%[1]spg.New(d.pool, d.publisher), d.clock)
          %[1]sworker.Register(d.evReg, svc) // erases the user's data when an account is deleted
          return %[1]shttp.New(svc)
      }

    with these imports:

          %[1]ssvc    "%[2]s/internal/%[1]s/service"
          %[1]shttp   "%[2]s/internal/%[1]s/httpapi"
          %[1]spg     "%[2]s/internal/%[1]s/postgres"
          %[1]sworker "%[2]s/internal/%[1]s/worker"

    then call it from internal/bootstrap/app.go:

      type apiHandlers struct {
          ...
          *%[1]sAPI
      }
      type (
          ...
          %[1]sAPI = %[1]shttp.Handler
      )

      handlers := apiHandlers{..., %[1]sAPI: wire%[4]s(d)}

    (a missing operation is a compile error: that is the safety net)
 4. make db-update  # refresh db/schema.sql
 5. Add an end-to-end test in internal/bootstrap (see e2e_test.go for %[3]s-style tests).
 6. make check

Then rename %[3]s-specific wording and fields to fit your domain. Read docs/adding-a-feature.md.
`, p, modulePath, t, title(n.Plural))
}
