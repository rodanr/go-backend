@AGENTS.md

## Claude Code notes

- Path-scoped rules in `.claude/rules/` load automatically when you edit matching files. Skills in `.claude/skills/` cover recurring tasks (`/add-feature`, `/add-endpoint`, `/connect-features`, `/add-migration`, `/add-integration`, `/verify`, `/write-adr`, `/start-project`, `/review`) and three review subagents (`architecture-reviewer`, `sql-reviewer`, `security-reviewer`) to use after changes to features or migrations.
- Hooks block edits to generated code and applied migrations, format Go files after edits, and run `make test-unit` and `make docs-check` when you stop. If a hook blocks you, follow its message instead of working around it.
- Plan first (plan mode) for a new feature, a new aggregate, or any cross-feature change.
- Put personal notes in `CLAUDE.local.md` (gitignored).
