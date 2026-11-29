package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// tree writes files (relative path -> content) into a temp directory and
// returns it. Building fixtures in code keeps each rule's good and bad case next
// to its test.
func tree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for name, content := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func problems(t *testing.T, files map[string]string) string {
	t.Helper()
	got, err := Run(tree(t, files))
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, p := range got {
		b.WriteString(p.String() + "\n")
	}
	return b.String()
}

const makefile = "build: ## build\n\techo build\ndocs-check:\n\techo ok\n"

func TestGoodTreeHasNoProblems(t *testing.T) {
	t.Parallel()
	got := problems(t, map[string]string{
		"Makefile":                    makefile,
		"README.md":                   "See [guide](docs/a.md#heading-one) and `docs/a.md`. Run `make build`.\n\n```\ninternal/missing/in/fence\n```\n",
		"docs/a.md":                   "# Heading One\n\nPlaceholders are fine: `internal/<m>/service`.\n",
		"docs/decisions/0001-x.md":    "# One\n\nHistory mentions `internal/old/gone`.\n",
		"docs/decisions/README.md":    "| [0001](0001-x.md) | x |\n",
		".claude/rules/r.md":          "---\npaths:\n  - \"docs/*.md\"\n---\n\n# Rule\n",
		"tools/docscheck/allow.txt":   "# hypothetical\ninternal/future/thing.go\n",
		"docs/hypo.md":                "# Hypo\n\nLater: `internal/future/thing.go`.\n",
		"internal/notes/README.md":    "# Notes\n\n[docs](../../docs/a.md)\n",
		"AGENTS.md":                   "Use `make docs-check`.\n",
		"CLAUDE.md":                   "@AGENTS.md\n",
		"docs/decisions/0002-y.md":    "# Two\n",
		"docs/decisions/README.md.bk": "ignored\n",
	})
	// 0002 is not in the index: that is the one expected problem here.
	if !strings.Contains(got, "0002-y.md") || strings.Count(got, "\n") != 1 {
		t.Fatalf("want exactly the missing-index problem, got:\n%s", got)
	}
}

func TestBadCases(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		files map[string]string
		want  string
	}{
		"broken link": {
			files: map[string]string{"Makefile": makefile, "README.md": "[x](docs/nope.md)\n"},
			want:  "README.md:1: link target docs/nope.md does not exist",
		},
		"broken anchor": {
			files: map[string]string{"Makefile": makefile, "README.md": "[x](docs/a.md#missing)\n", "docs/a.md": "# Real\n"},
			want:  "README.md:1: anchor #missing not found in docs/a.md",
		},
		"anchor in same file": {
			files: map[string]string{"Makefile": makefile, "README.md": "# Top\n\n[x](#gone)\n"},
			want:  "README.md:3: anchor #gone not found in README.md",
		},
		"missing path": {
			files: map[string]string{"Makefile": makefile, "docs/a.md": "Edit `internal/notes/repository/repository.go`.\n"},
			want:  "docs/a.md:1: path internal/notes/repository/repository.go does not exist",
		},
		"unknown make target": {
			files: map[string]string{"Makefile": makefile, "docs/a.md": "Run `make no-such-target`.\n"},
			want:  "docs/a.md:1: make target no-such-target is not in the Makefile",
		},
		"rule glob matches nothing": {
			files: map[string]string{"Makefile": makefile, ".claude/rules/r.md": "---\npaths:\n  - \"internal/*/domain/**\"\n---\n"},
			want:  ".claude/rules/r.md:3: paths glob internal/*/domain/** matches no file",
		},
		"claim names a test that does not exist": {
			files: map[string]string{"Makefile": makefile, "docs/a.md": "# A\n\nThe log cannot be erased [tests: TestGone].\n", "x/x_test.go": "package x\n\nfunc TestSomethingElse(t *testing.T) {}\n"},
			want:  "docs/a.md:3: test TestGone named in a [tests: ...] marker does not exist",
		},
		"adr missing from index": {
			files: map[string]string{"Makefile": makefile, "docs/decisions/0003-z.md": "# Z\n", "docs/decisions/README.md": "none\n"},
			want:  "docs/decisions/README.md:1: ADR 0003-z.md is not listed",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got := problems(t, tc.files)
			if !strings.Contains(got, tc.want) {
				t.Fatalf("want a problem containing %q, got:\n%s", tc.want, got)
			}
			if !strings.Contains(got, "fix:") {
				t.Fatalf("every problem needs a fix hint, got:\n%s", got)
			}
		})
	}
}

func TestClaimsWithExistingTestsPass(t *testing.T) {
	t.Parallel()
	got := problems(t, map[string]string{
		"Makefile":                 makefile,
		"docs/a.md":                "# A\n\nOne [tests: TestReal, FuzzParser]. Another [test: TestOther].\n\n```\n[tests: TestInsideAFence]\n```\n",
		"x/x_test.go":              "package x\n\nfunc TestReal(t *testing.T) {}\nfunc FuzzParser(f *testing.F) {}\nfunc TestOther(t *testing.T) {}\n",
		"docs/decisions/README.md": "none\n",
	})
	if got != "" {
		t.Fatalf("want no problems, got:\n%s", got)
	}
}

func TestSlug(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"Heading One":            "heading-one",
		"Where do I write what?": "where-do-i-write-what",
		"`make gen` and more":    "make-gen-and-more",
		"A/B tests - and C_D":    "ab-tests---and-c_d",
	} {
		if got := slug(in); got != want {
			t.Errorf("slug(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestStaleWordingFlagsOldVocabularyEverywhereButHistory(t *testing.T) {
	t.Parallel()
	got := problems(t, map[string]string{
		"Makefile":                  makefile,
		"tools/docscheck/stale.txt": "# old vocabulary\nfeature root\tthe feature is now domain/ + service/\nroot (package|file)\tsay domain or service\n",
		"docs/a.md":                 "# A\n\nThe feature root holds it.\n",
		"internal/x/x.go":           "package x\n\n// the root package decides\n",
		"scripts/s.sh":              "# a root file\n",
		"internal/x/ok.go":          "package x\n\n// fine\n",
		// History is exempt: ADRs describe what was true then, the changelog too.
		"docs/decisions/0001-x.md": "feature root, at the time\n",
		"docs/decisions/README.md": "| [0001](0001-x.md) | x |\n",
		"CHANGELOG.md":             "- the feature root moved\n",
		// Env files and unknown extensions are never read.
		".env.example": "feature root=1\n",
		"data.bin":     "feature root\n",
	})
	for _, want := range []string{
		`docs/a.md:3: stale wording "feature root"`,
		`internal/x/x.go:3: stale wording "root package"`,
		`scripts/s.sh:1: stale wording "root file"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing problem %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "fix: the feature is now domain/ + service/") == false {
		t.Errorf("the hint from stale.txt must be reported:\n%s", got)
	}
	if n := strings.Count(got, "stale wording"); n != 3 {
		t.Errorf("want exactly 3 stale-wording problems (decisions, CHANGELOG, .env.example and .bin are exempt), got %d:\n%s", n, got)
	}
}

func TestStaleWordingNeedsNoRuleFile(t *testing.T) {
	t.Parallel()
	for name, files := range map[string]map[string]string{
		"no stale.txt":    {"Makefile": makefile, "docs/a.md": "feature root\n"},
		"only comments":   {"Makefile": makefile, "docs/a.md": "feature root\n", "tools/docscheck/stale.txt": "# nothing yet\n\n"},
		"empty stale.txt": {"Makefile": makefile, "docs/a.md": "feature root\n", "tools/docscheck/stale.txt": ""},
	} {
		if got := problems(t, files); got != "" {
			t.Errorf("%s: want no problems, got:\n%s", name, got)
		}
	}
}

func TestStaleRuleWithABadRegexpIsAnError(t *testing.T) {
	t.Parallel()
	_, err := Run(tree(t, map[string]string{"Makefile": makefile, "tools/docscheck/stale.txt": "([unclosed\thint\n"}))
	if err == nil || !strings.Contains(err.Error(), "stale.txt") {
		t.Fatalf("want an error naming stale.txt, got %v", err)
	}
}

func TestInternalReadmeIsChecked(t *testing.T) {
	t.Parallel()
	got := problems(t, map[string]string{"Makefile": makefile, "internal/README.md": "See [x](nope.md).\n"})
	if !strings.Contains(got, "internal/README.md:1: link target nope.md does not exist") {
		t.Fatalf("internal/README.md must be in scope, got:\n%s", got)
	}
}
