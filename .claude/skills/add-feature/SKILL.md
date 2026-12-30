---
name: add-feature
description: Add a new feature (domain, app, app/command, app/query, ports/{httpapi,worker}, adapters/postgres, events) following the template's Hexagonal + CQRS shape (ADR 0025). Use when asked to add a resource, entity or bounded area.
argument-hint: "[plural-name] [singular-name]"
allowed-tools: Bash(make feature *) Bash(make gen) Bash(make db-update) Bash(make test-unit) Bash(make test) Bash(make check) Bash(make migration *)
---

# Add a feature

Read `internal/features/notes` (the reference implementation) and `docs/adding-a-feature.md` first.

## 1. Plan before code

Write down (and confirm with the user if anything is unclear): the aggregate and its invariants, who may do what (permission rules live in aggregate methods in `domain/`), the commands and queries, the events they cause, the endpoints, and whether it needs another feature's data (then a consumer-side interface in `app/command/` or `app/query/`, never an import of that feature's non-event packages).

## 2. Scaffold

`make feature name=<plural> singular=<singular>` shows a preview; re-run with `apply=1`. The result is the `notes` reference feature renamed under `internal/features/<plural>/`: `domain/`, `app/`, `app/command/`, `app/query/`, `ports/{httpapi,worker}, adapters/postgres/`, `events/`, and `README.md`. It also appends the `sqlc.yaml` entry and the OpenAPI paths.

## 3. Make it yours, in this order

1. **Migration** (`db/migrations/NNNNN_<plural>.sql`): your columns, named constraints, an index per foreign key. Then `make db-update`.
2. **Spec** (`api/paths`, `api/schemas`): your operations and fields.
3. **Domain tests first** (`internal/features/<plural>/domain/<singular>_test.go`, no Docker), watch them fail, then update the encapsulated aggregate until they pass.
4. **Commands, queries & facade** (`app/app.go`, `app/command/`, `app/query/`): one file per command (colocating the command struct, handler contract, narrow consumer-side write interface, and handler using `tx.Manager.WithinTx` + `PullEvents()`) and one file per query (colocating the query struct, view DTO, narrow read interface, and handler), grouped in `app.Application`.
5. **Queries & Postgres adapter** (`adapters/postgres/<plural>.sql`), `make gen`, then `adapters/postgres/mapping.go`, `repository.go`, and real-Postgres tests (include a concurrency test for any new write rule).
6. **Inbound adapters**: HTTP mapping in `ports/httpapi/` (accepting `app.Application`), and optional async handlers in `ports/worker/` (accepting `app.Commands`).
7. **Wire it**: add `internal/bootstrap/wire_<plural>.go` (copy `wire_notes.go`) and embed the handler in `apiHandlers` in `internal/bootstrap/app.go`. A missing operation is a compile error.
8. **End-to-end test** in `internal/bootstrap` through the generated client.

## 4. Finish

`make check` must pass with real output. Delete scaffold wording that does not fit your domain (archive, title, body). Cheat sheet: rule = aggregate method (`domain/`), facade = `app/app.go`, write orchestration = `app/command/`, read projection = `app/query/`, SQL = `adapters/postgres/`, JSON/HTTP = `ports/httpapi/`. If you broke a convention on purpose, write an ADR (`/write-adr`).
