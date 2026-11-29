---
name: start-project
description: "Turn this template into a new project: rename the feature and project name, optionally remove the notes example, start fresh git history, and pick extensions. Use only when the user is creating a new project from the template."
disable-model-invocation: true
argument-hint: "[project-name]"
allowed-tools: Bash(go run ./tools/rename *) Bash(make rename *) Bash(make fmt) Bash(make docs-check) Bash(make check) Bash(make test-unit) Bash(git init *) Bash(git status *) Bash(git add *) Bash(git commit *)
---

# Start a new project from this template

Goal: end with a clean repository that has the new project's name, builds, passes `make check`, and has a single initial commit with no template history.

## 1. Ask (one question at a time, skip what the user already said)

1. **Project name**: lowercase kebab-case (`acme-api`). Default to `$ARGUMENTS` if given.
2. **Go module path**: for example `github.com/<owner>/<name>`. This is the import path of every package.
3. **Will this project need organisations / teams (multi-tenancy)?** This is expensive to retrofit. If yes, read `docs/extending.md` "Tenancy" and apply it *before* the first project migration. If unsure, say it can be added later but costs a migration touching every table.
4. **Keep the `notes` example feature?** Keep it as a copy-target while learning the shape, or delete it to start from a bare foundation.

## 2. Preview

Run `go run ./tools/rename --name <name> --module <go-module-path>` (dry run) and show the user the file list and replacement count. Do not apply yet.

## 3. Apply (after the user agrees)

1. `make rename name=<name> module=<go-module-path> apply=1` (it refuses a dirty git tree; the template checkout should be clean).
2. If `notes` is being deleted: remove `internal/notes/` (the entity and use-case files, `postgres/`, `httpapi/`, `events/`, `README.md`), its sqlc entry in `sqlc.yaml`, its `api/paths/notes.yaml` and path reference, its `internal/bootstrap/wire_notes.go`, its handler in `apiHandlers` (`app.go`), and its migration (`db/migrations/00005_notes.sql`, which also holds its owner foreign key; no later file depends on it). Then regenerate (`make gen`) and refresh `db/schema.sql` (`make db-check` shows the diff to commit). Run `make docs-check`: it lists every doc, rule or skill that still mentions the deleted `notes` paths; update those mentions to your own feature (or add the intentional ones to `tools/docscheck/allow.txt`).
3. `make fmt` then `make gen` (when generators exist) then `make check`. Fix anything that fails and report real output.
4. Update `README.md` (what this project is) and set `TEMPLATE_VERSION` handling: keep the file, it records which template version the project started from.

## 4. Fresh history

Delete the template's `.git` directory only with the user's explicit confirmation, then:
`git init -b main && git add -A && git commit -m "chore: start <name> from go-backend template <version>"`
(Conventional Commit, no AI attribution lines.)

## 5. Finish

Print the available extensions from `docs/extending.md` (OpenTelemetry, idempotency keys, Stripe/LlamaParse/Inngest adapters, OAuth login, cookie sessions, tenancy, release workflow, ...) and ask which the project needs now. Add each with its recipe, one at a time, never several at once.
