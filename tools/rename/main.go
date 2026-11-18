// Command rename turns this template into a new project: it rewrites the Go
// module path and the project name across the tree.
//
//	go run ./tools/rename --name acme-api --module github.com/acme/acme-api          # dry run
//	go run ./tools/rename --name acme-api --module github.com/acme/acme-api --apply  # write
//
// It refuses to run on a dirty git tree (so the rewrite is one reviewable
// diff) unless --force is given, and never touches .git, bin or go.sum.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("rename", flag.ContinueOnError)
	fs.SetOutput(stderr)
	name := fs.String("name", "", "new project name, lowercase kebab-case (e.g. acme-api)")
	module := fs.String("module", "", "new Go module path (e.g. github.com/acme/acme-api)")
	root := fs.String("root", ".", "project root")
	apply := fs.Bool("apply", false, "write the changes (default is a dry run)")
	force := fs.Bool("force", false, "allow running on a dirty git tree")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	oldModule, oldName, err := CurrentModule(*root)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "rename:", err)
		return 1
	}
	opts := Options{Root: *root, OldModule: oldModule, OldName: oldName, NewModule: *module, NewName: *name}

	if oldModule == *module && oldName == *name {
		_, _ = fmt.Fprintln(stdout, "Nothing to do: the project already has this name and module path.")
		return 0
	}

	changes, err := Plan(opts)
	if err != nil {
		_, _ = fmt.Fprintln(stderr, "rename:", err)
		return 1
	}

	_, _ = fmt.Fprintf(stdout, "%s -> %s   (name %s -> %s)\n", oldModule, *module, oldName, *name)
	total := 0
	for _, c := range changes {
		_, _ = fmt.Fprintf(stdout, "  %4d  %s\n", c.Replacements, c.Path)
		total += c.Replacements
	}
	_, _ = fmt.Fprintf(stdout, "%d replacements in %d files\n", total, len(changes))

	if !*apply {
		_, _ = fmt.Fprintln(stdout, "Dry run: nothing written. Re-run with --apply (or apply=1 with make).")
		return 0
	}
	if !*force && dirtyGitTree(*root) {
		_, _ = fmt.Fprintln(stderr, "rename: the git working tree has uncommitted changes; commit or stash them first, or pass --force")
		return 1
	}
	if err := Apply(*root, changes); err != nil {
		_, _ = fmt.Fprintln(stderr, "rename:", err)
		return 1
	}
	_, _ = fmt.Fprintln(stdout, "Done. Next: make fmt gen && make check")
	return 0
}

func dirtyGitTree(root string) bool {
	cmd := exec.CommandContext(context.Background(), "git", "-C", root, "status", "--porcelain") //nolint:gosec // root is the operator's own --root flag
	out, err := cmd.Output()
	if err != nil {
		return false // not a git repository
	}
	return strings.TrimSpace(string(out)) != ""
}
