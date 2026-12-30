# Adding a feature

Every feature follows the Hexagonal + CQRS shape of `internal/features/notes`, the reference implementation: rules in `domain/`, explicit inbound/outbound interfaces in `ports/`, commands and queries in `app/{command,query}/`, and swappable adapters in `adapters/{httpapi,worker,postgres}/`. It is small and shows every convention, so read it first. [request-walkthrough.md](request-walkthrough.md) follows one request through it.

The quickest way to start is the scaffolder:

```sh
make feature name=projects singular=project           # preview what it would write
make feature name=projects singular=project apply=1  # write it
```

It copies the `notes` example under your names and writes the files, a migration, the sqlc entry and the OpenAPI paths. It then prints the few lines you add to `internal/bootstrap`. A test keeps its templates identical to `internal/features/notes`, and `make scaffold-smoke` proves in CI that a freshly scaffolded feature builds and passes.

## Steps

0. **Scaffold** (optional but recommended): `make feature name=<plural> singular=<singular>` then `apply=1`. The result is the notes example renamed: edit the migration, spec, entity, queries and tests so they describe your resource.
1. **Plan** the entity, its invariants, its use cases, the events it causes and the endpoints. Write the plan down before code (agents: use plan mode).
2. **Contract**: add `api/paths/<m>.yaml` and schemas, reference them from `api/openapi.yaml`, one tag per feature, `operationId` as `VerbNoun`. Run `make gen`; the generated interface now lists the operations you must implement.
3. **Migration**: `make migration name=<m>_init` (feature first in the name). Named constraints, an index per foreign key, `version bigint`, a `COMMENT ON TABLE`. Run `make db-update` to refresh `db/schema.sql`.
4. **Queries**: `internal/<m>/postgres/<m>.sql` (`GetXForUpdate`, `ListX` with a `LIMIT`, `CreateX`, `UpdateX … RETURNING *`). Add the feature to `sqlc.yaml`, then `make gen`.
5. **Entity** (`internal/<m>/domain/<entity>.go`, `errors.go`, `repository.go`): a plain struct, a validating `New<Entity>`, methods that enforce rules and take the actor and the time, error codes `"<m>.<reason>"`. Declare the `Repository` interface in `repository.go`. Write the table-driven tests first; they need no Docker.
6. **Events contract** (`internal/<m>/events`): versioned payload structs other features may import.
7. **Use cases** (`internal/<m>/service/service.go` and one file per use case): each reads the clock before the `Update` closure, calls entity methods and returns the events that happened.
8. **Storage** (`internal/<m>/postgres`): `Create`, `Update(ctx, id, fn)`, `Get`, `List`; `mapping.go`; `publish.go` mapping events to envelopes. Test against real Postgres, including a concurrency test.
9. **HTTP** (`internal/<m>/httpapi`): map only. `handler.go` holds the `Handler` type; the operations go in a file named for the resource (`<plural>.go`). Add `internal/bootstrap/wire_<m>.go` (copy `wire_notes.go`) and embed the handler in `apiHandlers` in `app.go`; a missing operation is a compile error.
10. Add an end-to-end test through the generated client and run `make check`.

Background work (a job or an event subscriber) goes in `internal/features/<m>/adapters/worker` (see `internal/features/identity/adapters/worker`). If you need another feature's data, declare a small outbound port in `internal/features/<m>/ports/outbound.go` and let `bootstrap` wire an adapter in `internal/bootstrap/adapters.go`; never import another feature's packages (except its `events`). If you deviate from a convention, write an ADR.

## Feature settings (per-feature config)

A feature that needs its own settings declares a `Config` type and a `DefaultConfig()` in `ports/` (`identity` already does this, in `internal/features/identity/ports/inbound.go`) and passes it to command/query handlers. Its environment variables carry the feature name as a prefix (`NOTES_*`, `IDENTITY_*`) and are mapped to that `Config` in `internal/bootstrap/wire_<m>.go`. `internal/platform/config` holds only process and infrastructure settings (database, HTTP, shutdown, roles), so it does not grow with every feature. Add the new variables to `.env.example` and `docs/deploy.md`.
