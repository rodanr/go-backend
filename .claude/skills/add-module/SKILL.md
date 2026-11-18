---
name: add-module
description: Add a new business module (aggregate, use cases, storage, HTTP) following the template's fixed module shape. Use when asked to add a resource, entity, aggregate or bounded area.
argument-hint: "[plural-name] [singular-name]"
allowed-tools: Bash(make module *) Bash(make gen) Bash(make db-update) Bash(make test-unit) Bash(make test) Bash(make check) Bash(make migration *)
---

# Add a module

Read `internal/notes` (the reference implementation) and `docs/adding-a-module.md` first.

## 1. Plan before code

Write down (and confirm with the user if anything is unclear): the aggregate and its invariants, who may do what (permission rules live in aggregate methods), the use cases, the events it records, the endpoints, and whether it needs another module's data (then a consumer-side port in `app/ports.go`, never an import of that module's `app`).

## 2. Scaffold

`make module name=<plural> singular=<singular>` shows a preview; re-run with `apply=1`. The result is the notes example renamed. It also appends the sqlc entry and the OpenAPI paths.

## 3. Make it yours, in this order

1. Migration (`migrations/NNNNN_<plural>.sql`): your columns, named constraints, an index per foreign key. Then `make db-update`.
2. Spec (`api/paths`, `api/schemas`): your operations and fields.
3. Domain tests first (`internal/<plural>/*_test.go`, no Docker), watch them fail, then change the aggregate until they pass.
4. Queries (`postgres/<plural>.sql`), `make gen`, then `mapping.go`, `store.go`, `publish.go` and the store tests (real Postgres, include a concurrency test for any new write rule).
5. Use cases (`app/`, one file each) and handlers (`httpapi/`, mapping only).
6. Wire it in `internal/bootstrap/app.go` (the scaffold prints the lines). A missing operation is a compile error.
7. An end-to-end test in `internal/bootstrap` through the generated client.

## 4. Finish

`make check` must pass with real output. Delete scaffold wording that does not fit your domain (archive, title, body). If you broke a convention on purpose, write an ADR (`/write-adr`).
