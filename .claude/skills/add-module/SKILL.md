---
name: add-module
description: Add a new feature (entity, use cases, repository, handler) following the template's handler/service/repository shape. Use when asked to add a resource, entity or bounded area.
argument-hint: "[plural-name] [singular-name]"
allowed-tools: Bash(make module *) Bash(make gen) Bash(make db-update) Bash(make test-unit) Bash(make test) Bash(make check) Bash(make migration *)
---

# Add a feature (module)

Read `internal/notes` (the reference implementation) and `docs/adding-a-module.md` first.

## 1. Plan before code

Write down (and confirm with the user if anything is unclear): the entity and its invariants, who may do what (permission rules live in entity methods), the use cases, the events they cause, the endpoints, and whether it needs another feature's data (then a consumer-side interface in `<m>/service/ports.go`, never an import of that feature's package).

## 2. Scaffold

`make module name=<plural> singular=<singular>` shows a preview; re-run with `apply=1`. The result is the notes example renamed: the entity and `Repository` interface in `internal/<plural>/domain`, use cases in `internal/<plural>/service`, plus `repository`, `handler`, `events` and a `README.md` (a feature folder holds only sub-packages). It also appends the sqlc entry and the OpenAPI paths.

## 3. Make it yours, in this order

1. Migration (`migrations/NNNNN_<plural>.sql`): your columns, named constraints, an index per foreign key. Then `make db-update`.
2. Spec (`api/paths`, `api/schemas`): your operations and fields.
3. Entity tests first (`internal/<plural>/domain/<singular>_test.go`, no Docker), watch them fail, then change the entity until they pass.
4. Queries (`repository/<plural>.sql`), `make gen`, then `mapping.go`, `repository.go`, `publish.go` and the repository tests (real Postgres, include a concurrency test for any new write rule).
5. Use cases (one file each in `<plural>/service`, returning the events they cause; background jobs or event subscribers go in an optional `<plural>/worker`) and handlers (`handler/`, mapping only).
6. Wire it: copy `internal/bootstrap/wire_notes.go` to `wire_<plural>.go` (the service is imported as `<plural>svc`) and add the handler in `app.go` (the scaffold prints the lines). A missing operation is a compile error.
7. An end-to-end test in `internal/bootstrap` through the generated client.

## 4. Finish

`make check` must pass with real output. Delete scaffold wording that does not fit your domain (archive, title, body). Cheat sheet: rule = entity method (`<m>/domain`), steps = use-case file (`<m>/service`), SQL = `<m>/repository`, JSON/HTTP = `<m>/handler`. If you broke a convention on purpose, write an ADR (`/write-adr`).
