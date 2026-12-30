# Adding a feature

Every feature follows the Hexagonal + CQRS shape of `internal/features/notes`, the reference implementation: rules in `domain/`, explicit inbound/outbound interfaces in `ports/`, commands and queries in `app/{command,query}/`, and swappable adapters in `adapters/{httpapi,worker,postgres}/` (ADR 0022). It is small and shows every convention, so read it first. [request-walkthrough.md](request-walkthrough.md) follows one request through it.

The quickest way to start is the scaffolder:

```sh
make feature name=projects singular=project           # preview what it would write
make feature name=projects singular=project apply=1  # write it
```

It copies the `notes` example under your names and writes the files, a migration, the sqlc entry and the OpenAPI paths. It then prints the few lines you add to `internal/bootstrap`. A test keeps its templates identical to `internal/features/notes`, and `make scaffold-smoke` proves in CI that a freshly scaffolded feature builds and passes.

## Steps

0. **Scaffold** (optional but recommended): `make feature name=<plural> singular=<singular>` then `apply=1`. The result is the notes example renamed: edit the migration, spec, aggregate, ports, queries and tests so they describe your resource.
1. **Plan** the aggregate, its invariants, its commands and queries, the events it causes and the endpoints. Write the plan down before code (agents: use plan mode).
2. **Contract**: add `api/paths/<m>.yaml` and schemas, reference them from `api/openapi.yaml`, one tag per feature, `operationId` as `VerbNoun`. Run `make gen`; the generated interface now lists the operations you must implement.
3. **Migration**: `make migration name=<m>_init` (feature first in the name). Named constraints, an index per foreign key, `version bigint`, a `COMMENT ON TABLE`. Run `make db-update` to refresh `db/schema.sql`.
4. **Queries**: `internal/features/<m>/adapters/postgres/<m>.sql` (`GetXForUpdate`, `ListX` with a `LIMIT`, `CreateX`, `UpdateX … RETURNING *`). Add the feature to `sqlc.yaml`, then `make gen`.
5. **Domain** (`internal/features/<m>/domain/<entity>.go`, `errors.go`, `events.go`): an encapsulated aggregate with unexported fields, a validating `New<Entity>`, mechanical `Rehydrate<Entity>(<Entity>Snapshot)`, methods that enforce rules and record domain events (`PullEvents()`), and error codes `"<m>.<reason>"`. Write the table-driven tests first; they need no Docker.
6. **Ports & Events contract** (`internal/features/<m>/ports/{inbound,outbound}.go` and `events/`): inbound command/query structs and DTOs, segregated outbound persistence interfaces (`Writer`, `Reader`), and versioned public event structs other features may import.
7. **Use cases** (`internal/features/<m>/app/command/` and `app/query/`): one file per command (orchestrating `tx.Manager.WithinTx`, `GetForUpdate`, aggregate method, `Save`, and publishing `PullEvents()`) and one file per query (projecting directly to DTOs). Unit-test them Docker-free with narrow fakes.
8. **Storage** (`internal/features/<m>/adapters/postgres/`): implement the outbound ports (`Create`, `GetForUpdate`, `Save`, `Get`, `List`) plus `mapping.go`. Test against real Postgres (`testutil.NewDB`), including a concurrency test.
9. **HTTP** (`internal/features/<m>/adapters/httpapi/`): map only. `handler.go` holds the `Handler` type; operations go in a file named for the resource (`<plural>.go`). Add `internal/bootstrap/wire_<m>.go` (copy `wire_notes.go`) and embed the handler in `apiHandlers` in `app.go`; a missing operation is a compile error.
10. Add an end-to-end test in `internal/bootstrap` through the generated client and run `make check`.

Background work (a job or an event subscriber) goes in `internal/features/<m>/adapters/worker` (see `internal/features/identity/adapters/worker`). If you need another feature's data, declare a small outbound port in `internal/features/<m>/ports/outbound.go` and let `bootstrap` wire an adapter in `internal/bootstrap/adapters.go`; never import another feature's packages (except its `events`). If you deviate from a convention, write an ADR.

## Feature settings (per-feature config)

A feature that needs its own settings declares a `Config` type and a `DefaultConfig()` in `ports/` (`identity` already does this, in `internal/features/identity/ports/inbound.go`) and passes it to command/query handlers. Its environment variables carry the feature name as a prefix (`NOTES_*`, `IDENTITY_*`) and are mapped to that `Config` in `internal/bootstrap/wire_<m>.go`. `internal/platform/config` holds only process and infrastructure settings (database, HTTP, shutdown, roles), so it does not grow with every feature. Add the new variables to `.env.example` and `docs/deploy.md`.
