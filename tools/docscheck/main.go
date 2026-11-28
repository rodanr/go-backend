// Command docscheck fails when documentation, agent rules or skills point at
// things that no longer exist: broken links and anchors, repository paths,
// make targets, rule globs and ADRs missing from the index.
//
// Stale docs mislead people and agents alike, and a stale `paths:` glob in
// .claude/rules means the rule silently never loads, so this runs in CI.
//
//	go run ./tools/docscheck [-root dir]
package main

import (
	"flag"
	"fmt"
	"os"
)

func main() {
	root := flag.String("root", ".", "repository root")
	flag.Parse()

	problems, err := Run(*root)
	if err != nil {
		fmt.Fprintln(os.Stderr, "docscheck:", err)
		os.Exit(2)
	}
	for _, p := range problems {
		fmt.Println(p)
	}
	if len(problems) > 0 {
		fmt.Fprintf(os.Stderr, "docscheck: %d problem(s)\n", len(problems))
		os.Exit(1)
	}
	fmt.Println("docscheck: docs, rules and skills match the repository")
}
