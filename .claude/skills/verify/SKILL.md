---
name: verify
description: Run the full verification (format, vet, generated code, lint, tests with real Postgres, database checks, vulnerability scan, tidy, docs links and paths) and report the real output. Use before claiming work is done, fixed or passing.
allowed-tools: Bash(make check) Bash(make test) Bash(make test-unit) Bash(make db-check) Bash(make gen-check) Bash(make docs-check)
---

# Verify

1. Run `make check` and read the whole output.
2. Report what actually happened, quoting the last lines of each failing step. Say so plainly if Docker was unavailable: a skipped database test is **not** a pass (`make test` sets `REQUIRE_DOCKER=1` so it fails instead).
3. On failure, find the cause; do not weaken a test, add a skip, or silence a linter to get green. `gen-check` failing means run `make gen` and commit the result; `tidy-check` means `go mod tidy`; `docs-check` lists docs, rules or skills that point at paths, make targets or links that no longer exist: fix the doc.
4. Claim success only after a run that ended with `All checks passed.`, and say which command you ran.

For a quick loop while editing use `make test-unit` (no Docker); it does not replace this skill.
