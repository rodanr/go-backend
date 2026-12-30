package main

import (
	"bufio"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// Problem is one stale reference, with a hint on how to fix it.
type Problem struct {
	File string
	Line int
	Msg  string
	Fix  string
}

func (p Problem) String() string {
	return fmt.Sprintf("%s:%d: %s — fix: %s", p.File, p.Line, p.Msg, p.Fix)
}

var (
	linkRe   = regexp.MustCompile(`!?\[[^\]]*\]\(([^)\s]+)\)`)
	spanRe   = regexp.MustCompile("`([^`]+)`")
	targetRe = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)
	makeRe   = regexp.MustCompile(`^([a-zA-Z0-9_-]+):`)
	adrRe    = regexp.MustCompile(`^\d{4}-.*\.md$`)
	lineNoRe = regexp.MustCompile(`(:\d+)+$`)
	// claimRe finds the marker that ties a sentence in the docs to the tests that
	// prove it: [tests: TestA, FuzzB].
	claimRe  = regexp.MustCompile(`\[tests?:\s*([^\]]+)\]`)
	testFnRe = regexp.MustCompile(`(?m)^func ((?:Test|Fuzz|Benchmark)\w*)\(`)
)

// repoPrefixes are the folders whose paths we verify when a doc mentions them.
var repoPrefixes = []string{"internal/", "api/", "db/migrations/", "docs/", "tools/", "scripts/", "cmd/", "db/", ".claude/"}

// Run checks every Markdown file that agents or people read and returns the
// problems found, sorted by file and line.
func Run(root string) ([]Problem, error) {
	targets, err := makeTargets(root)
	if err != nil {
		return nil, err
	}
	allow := readAllow(root)

	files, err := docFiles(root)
	if err != nil {
		return nil, err
	}
	var out []Problem
	for _, rel := range files {
		ps, err := checkFile(root, rel, targets, allow)
		if err != nil {
			return nil, err
		}
		out = append(out, ps...)
	}
	rules, err := ruleGlobs(root)
	if err != nil {
		return nil, err
	}
	out = append(out, rules...)
	adrs, err := adrIndex(root)
	if err != nil {
		return nil, err
	}
	out = append(out, adrs...)
	stale, err := staleWording(root)
	if err != nil {
		return nil, err
	}
	out = append(out, stale...)
	claims, err := claimTests(root, files)
	if err != nil {
		return nil, err
	}
	out = append(out, claims...)

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].File != out[j].File {
			return out[i].File < out[j].File
		}
		return out[i].Line < out[j].Line
	})
	return out, nil
}

// docFiles lists the Markdown files in scope, relative to root, slash-separated.
func docFiles(root string) ([]string, error) {
	var files []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "bin", "testdata":
				return filepath.SkipDir
			}
			return nil
		}
		if inScope(rel) {
			files = append(files, rel)
		}
		return nil
	})
	sort.Strings(files)
	return files, err
}

func inScope(rel string) bool {
	switch {
	case rel == "README.md", rel == "AGENTS.md", rel == "CLAUDE.md", rel == "internal/README.md":
		return true
	case strings.HasPrefix(rel, "docs/") && strings.HasSuffix(rel, ".md"):
		return true
	case strings.HasPrefix(rel, ".claude/") && strings.HasSuffix(rel, ".md"):
		return true
	}
	if ok, _ := path.Match("internal/*/README.md", rel); ok {
		return true
	}
	if ok, _ := path.Match("internal/features/*/README.md", rel); ok {
		return true
	}
	return strings.HasPrefix(rel, "tools/newfeature/templates/") && strings.HasSuffix(rel, "README.md.tmpl")
}

func makeTargets(root string) (map[string]bool, error) {
	f, err := os.Open(filepath.Join(root, "Makefile")) //nolint:gosec // root is the repository being checked
	if err != nil {
		return nil, fmt.Errorf("open Makefile: %w", err)
	}
	defer func() { _ = f.Close() }()
	targets := map[string]bool{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if m := makeRe.FindStringSubmatch(sc.Text()); m != nil {
			targets[m[1]] = true
		}
	}
	return targets, sc.Err()
}

// readAllow reads tools/docscheck/allow.txt: paths that are deliberately
// mentioned although they do not exist (examples, future files).
func readAllow(root string) map[string]bool {
	allow := map[string]bool{}
	b, err := os.ReadFile(filepath.Join(root, "tools", "docscheck", "allow.txt")) //nolint:gosec // fixed path under root
	if err != nil {
		return allow
	}
	for line := range strings.SplitSeq(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line != "" && !strings.HasPrefix(line, "#") {
			allow[line] = true
		}
	}
	return allow
}

func checkFile(root, rel string, targets, allow map[string]bool) ([]Problem, error) {
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel))) //nolint:gosec // rel comes from walking root
	if err != nil {
		return nil, err
	}
	lines := strings.Split(string(b), "\n")
	exemptPaths := strings.HasPrefix(rel, "docs/decisions/") && rel != "docs/decisions/README.md"
	slugs := headingSlugs(lines)

	var out []Problem
	add := func(line int, msg, fix string) { out = append(out, Problem{File: rel, Line: line, Msg: msg, Fix: fix}) }

	inFence := false
	for i, text := range lines {
		n := i + 1
		trimmed := strings.TrimSpace(text)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		for _, m := range linkRe.FindAllStringSubmatch(text, -1) {
			if p := checkLink(root, rel, m[1], slugs); p != "" {
				add(n, p, "update or remove the link")
			}
		}
		for _, m := range spanRe.FindAllStringSubmatch(text, -1) {
			span := strings.TrimSpace(m[1])
			if rest, ok := strings.CutPrefix(span, "make "); ok {
				target := strings.Fields(rest)
				if len(target) > 0 && targetRe.MatchString(target[0]) && !targets[target[0]] {
					add(n, "make target "+target[0]+" is not in the Makefile", "use a real target (run `make help`) or add it")
				}
				continue
			}
			if exemptPaths {
				continue
			}
			if p, ok := repoPath(span); ok && !allow[p] && !exists(root, p) {
				add(n, "path "+p+" does not exist", "fix the path, or list it with a reason in tools/docscheck/allow.txt if it is intentionally hypothetical")
			}
		}
	}
	return out, nil
}

// repoPath reports whether span is a plain repository path worth verifying.
func repoPath(span string) (string, bool) {
	if strings.ContainsAny(span, " <>@*{}…|()$\"'") || strings.HasSuffix(span, "...") {
		return "", false
	}
	span = lineNoRe.ReplaceAllString(span, "")
	span = strings.TrimPrefix(span, "./")
	if !slices.ContainsFunc(repoPrefixes, func(p string) bool { return strings.HasPrefix(span, p) }) {
		return "", false
	}
	return strings.TrimSuffix(span, "/"), true
}

func exists(root, rel string) bool {
	_, err := os.Stat(filepath.Join(root, filepath.FromSlash(rel))) //nolint:gosec // G703: only tests existence of a path mentioned in our own docs
	return err == nil
}

func checkLink(root, rel, target string, ownSlugs map[string]bool) string {
	if strings.Contains(target, "://") || strings.HasPrefix(target, "mailto:") || strings.ContainsAny(target, "<>@") {
		return ""
	}
	file, anchor, _ := strings.Cut(target, "#")
	if file == "" {
		if anchor != "" && !ownSlugs[anchor] {
			return "anchor #" + anchor + " not found in " + rel
		}
		return ""
	}
	resolved := path.Join(path.Dir(rel), file)
	if !exists(root, resolved) {
		return "link target " + file + " does not exist"
	}
	if anchor == "" || !strings.HasSuffix(resolved, ".md") {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(resolved))) //nolint:gosec // resolved stays under root
	if err != nil {
		return ""
	}
	if !headingSlugs(strings.Split(string(b), "\n"))[anchor] {
		return "anchor #" + anchor + " not found in " + resolved
	}
	return ""
}

// headingSlugs returns the GitHub-style anchors of every heading in lines.
func headingSlugs(lines []string) map[string]bool {
	slugs := map[string]bool{}
	seen := map[string]int{}
	inFence := false
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
			inFence = !inFence
			continue
		}
		if inFence || !strings.HasPrefix(l, "#") {
			continue
		}
		s := slug(strings.TrimLeft(l, "# "))
		if n := seen[s]; n > 0 {
			slugs[fmt.Sprintf("%s-%d", s, n)] = true
		} else {
			slugs[s] = true
		}
		seen[s]++
	}
	return slugs
}

// slug converts heading text to its GitHub anchor: lowercase, spaces to
// hyphens, punctuation dropped except hyphen and underscore.
func slug(heading string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(heading)) {
		switch {
		case r == ' ':
			b.WriteByte('-')
		case r == '-' || r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r > 127:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// ruleGlobs checks that every paths: glob in .claude/rules/*.md matches a file.
func ruleGlobs(root string) ([]Problem, error) {
	rules, _ := filepath.Glob(filepath.Join(root, ".claude", "rules", "*.md"))
	var out []Problem
	for _, abs := range rules {
		b, err := os.ReadFile(abs) //nolint:gosec // found by Glob under root
		if err != nil {
			return nil, err
		}
		rel, _ := filepath.Rel(root, abs)
		rel = filepath.ToSlash(rel)
		lines := strings.Split(string(b), "\n")
		if len(lines) == 0 || strings.TrimSpace(lines[0]) != "---" {
			continue
		}
		inPaths := false
		for i := 1; i < len(lines) && strings.TrimSpace(lines[i]) != "---"; i++ {
			t := strings.TrimSpace(lines[i])
			switch {
			case t == "paths:":
				inPaths = true
			case inPaths && strings.HasPrefix(t, "- "):
				glob := strings.Trim(strings.TrimPrefix(t, "- "), `"'`)
				if !globMatchesAny(root, glob) {
					out = append(out, Problem{
						File: rel, Line: i + 1, Msg: "paths glob " + glob + " matches no file",
						Fix: "update the glob to the current layout, otherwise this rule never loads",
					})
				}
			default:
				inPaths = false
			}
		}
	}
	return out, nil
}

func globMatchesAny(root, glob string) bool {
	found := false
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || found {
			return filepath.SkipAll
		}
		if d.IsDir() && (d.Name() == ".git" || d.Name() == "node_modules") {
			return filepath.SkipDir
		}
		if d.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		if matchSegments(strings.Split(glob, "/"), strings.Split(filepath.ToSlash(rel), "/")) {
			found = true
		}
		return nil
	})
	return found
}

// matchSegments matches a glob split on "/" where "**" spans any number of
// path segments (including none).
func matchSegments(pat, name []string) bool {
	if len(pat) == 0 {
		return len(name) == 0
	}
	if pat[0] == "**" {
		for i := 0; i <= len(name); i++ {
			if matchSegments(pat[1:], name[i:]) {
				return true
			}
		}
		return false
	}
	if len(name) == 0 {
		return false
	}
	if ok, _ := path.Match(pat[0], name[0]); !ok {
		return false
	}
	return matchSegments(pat[1:], name[1:])
}

// adrIndex checks that docs/decisions/README.md mentions every ADR file.
func adrIndex(root string) ([]Problem, error) {
	dir := filepath.Join(root, "docs", "decisions")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil //nolint:nilerr // a repo without ADRs has nothing to index
	}
	idx, _ := os.ReadFile(filepath.Join(dir, "README.md")) //nolint:gosec // fixed path under root
	var out []Problem
	for _, e := range entries {
		if adrRe.MatchString(e.Name()) && !strings.Contains(string(idx), e.Name()) {
			out = append(out, Problem{
				File: "docs/decisions/README.md", Line: 1, Msg: "ADR " + e.Name() + " is not listed",
				Fix: "add a row for it with its status (accepted, or superseded by NNNN)",
			})
		}
	}
	return out, nil
}

// staleRule is one line of tools/docscheck/stale.txt.
type staleRule struct {
	re   *regexp.Regexp
	hint string
}

// readStale reads tools/docscheck/stale.txt: one `regexp<TAB>fix hint` per line,
// `#` for comments. A missing file means no rules.
func readStale(root string) ([]staleRule, error) {
	b, err := os.ReadFile(filepath.Join(root, "tools", "docscheck", "stale.txt")) //nolint:gosec // fixed path under root
	if err != nil {
		return nil, nil //nolint:nilerr // no rule file means nothing is stale yet
	}
	var rules []staleRule
	for i, line := range strings.Split(string(b), "\n") {
		if strings.TrimSpace(line) == "" || strings.HasPrefix(line, "#") {
			continue
		}
		pattern, hint, _ := strings.Cut(line, "\t")
		re, err := regexp.Compile(pattern)
		if err != nil {
			return nil, fmt.Errorf("tools/docscheck/stale.txt:%d: %w", i+1, err)
		}
		rules = append(rules, staleRule{re: re, hint: strings.TrimSpace(hint)})
	}
	return rules, nil
}

// staleTextExt are the file types scanned for stale wording. Env files and
// anything else are never read.
var staleTextExt = []string{".md", ".go", ".tmpl", ".sh", ".yml", ".yaml", ".txt"}

// staleWording reports every line of every text file that matches a rule in
// stale.txt. It is how a rename or a layout change is proven to have landed
// everywhere: the old words are listed once and CI fails while any remain.
// History (ADRs, the changelog), generated files and the rule file itself are
// exempt.
func staleWording(root string) ([]Problem, error) {
	rules, err := readStale(root)
	if err != nil || len(rules) == 0 {
		return nil, err
	}
	var out []Problem
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if d.IsDir() {
			switch {
			case d.Name() == ".git", d.Name() == "node_modules", d.Name() == "bin", d.Name() == "testdata",
				rel == "internal/gen", rel == "docs/decisions":
				return filepath.SkipDir
			}
			return nil
		}
		switch rel {
		case "CHANGELOG.md", "api/bundled.yaml", "tools/docscheck/stale.txt", "tools/docscheck/check_test.go":
			return nil
		}
		if !slices.Contains(staleTextExt, filepath.Ext(rel)) {
			return nil
		}
		b, err := os.ReadFile(p) //nolint:gosec // found by walking root
		if err != nil {
			return err
		}
		for i, line := range strings.Split(string(b), "\n") {
			for _, r := range rules {
				if m := r.re.FindString(line); m != "" {
					out = append(out, Problem{File: rel, Line: i + 1, Msg: fmt.Sprintf("stale wording %q", m), Fix: r.hint})
				}
			}
		}
		return nil
	})
	return out, err
}

// claimTests checks that every test named in a [tests: ...] marker exists. A
// documented guarantee ("the audit log cannot be deleted from") is only as good
// as the test behind it; the marker makes the link checkable, so renaming or
// deleting the test breaks the docs check instead of silently leaving a claim
// nothing verifies.
func claimTests(root string, files []string) ([]Problem, error) {
	var marked []string
	for _, rel := range files {
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel))) //nolint:gosec // rel comes from walking root
		if err != nil {
			return nil, err
		}
		if claimRe.Match(b) {
			marked = append(marked, rel)
		}
	}
	if len(marked) == 0 {
		return nil, nil
	}
	known, err := testFunctions(root)
	if err != nil {
		return nil, err
	}
	var out []Problem
	for _, rel := range marked {
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel))) //nolint:gosec // rel comes from walking root
		if err != nil {
			return nil, err
		}
		inFence := false
		for i, text := range strings.Split(string(b), "\n") {
			if t := strings.TrimSpace(text); strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
				inFence = !inFence
				continue
			}
			if inFence {
				continue
			}
			for _, m := range claimRe.FindAllStringSubmatch(text, -1) {
				for _, name := range strings.FieldsFunc(m[1], func(r rune) bool { return r == ',' || r == ' ' }) {
					if !known[name] {
						out = append(out, Problem{
							File: rel, Line: i + 1, Msg: "test " + name + " named in a [tests: ...] marker does not exist",
							Fix: "name an existing test, or write the test the claim needs; a guarantee in the docs must have one",
						})
					}
				}
			}
		}
	}
	return out, nil
}

// testFunctions returns the names of every Test, Fuzz and Benchmark function in
// the repository's _test.go files.
func testFunctions(root string) (map[string]bool, error) {
	known := map[string]bool{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "bin":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, "_test.go") {
			return nil
		}
		b, err := os.ReadFile(p) //nolint:gosec // found by walking root
		if err != nil {
			return err
		}
		for _, m := range testFnRe.FindAllStringSubmatch(string(b), -1) {
			known[m[1]] = true
		}
		return nil
	})
	return known, err
}
