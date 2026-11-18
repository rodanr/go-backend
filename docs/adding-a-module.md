# Adding a module

Every module follows the shape of `internal/notes`, the reference implementation. Read it first: it is small and every convention appears in it. Scaffold it with `make module name=projects singular=project` (a preview; add `apply=1` to write). The generator renders templates that are kept identical to `internal/notes` by a test, writes the files, a migration, the sqlc entry and the OpenAPI paths, and prints the few lines to add to `internal/bootstrap`. `make scaffold-smoke` proves the whole flow builds and passes in CI.

## Steps

0. **Scaffold** (optional but recommended): `make module name=<plural> singular=<singular>` then `--apply`. The result is the notes example renamed: edit the migration, spec, domain, queries and tests so they describe your resource.
1. **Plan** the aggregate, its invariants, its use cases, the events it records and the endpoints. Write the plan down before code (agents: use plan mode).
2. **Contract**: add `api/paths/<m>.yaml` and schemas, reference them from `api/openapi.yaml`, one tag per module, `operationId` as `VerbNoun`. Run `make gen`; the generated interface now lists the operations you must implement.
3. **Migration**: `make migration name=<m>_init`. Named constraints, an index per foreign key, `version bigint`, a `COMMENT ON TABLE`. Run `make db-update` to refresh `db/schema.sql`.
4. **Queries**: `internal/<m>/postgres/<m>.sql` (`GetXForUpdate`, `ListX` with a `LIMIT`, `CreateX`, `UpdateX … RETURNING *`). Add the module to `sqlc.yaml`, then `make gen`.
5. **Domain** (`internal/<m>`): the aggregate with unexported fields, `Create`/`Rehydrate`/`State`, methods that enforce rules and take the actor and the time, recorded events, error codes `"<m>.<reason>"`, a `View` read model. Write the table-driven tests first; they need no Docker.
6. **Events contract** (`internal/<m>/events`): versioned payload structs other modules may import.
7. **Store** (`internal/<m>/postgres`): `Create`, `Update(ctx, id, fn)`, `Get`, `List`; `mapping.go`; `publish.go` mapping domain events to envelopes. Test against real Postgres, including a concurrency test.
8. **Use cases** (`internal/<m>/app`): one file per use case. Read the clock before the `Update` closure, not inside it.
9. **Handlers** (`internal/<m>/httpapi`): map only. Embed the handler in `apiHandlers` in `internal/bootstrap`; a missing operation is a compile error.
10. **Wire** the constructor in `internal/bootstrap/app.go`, add an end-to-end test through the generated client, run `make check`.

If you need another module's data, declare a small interface in `<m>/app/ports.go` and let `bootstrap` wire the other module's `app.Service` into it; never import another module's packages (except its `events`). If you deviate from a convention, write an ADR.
