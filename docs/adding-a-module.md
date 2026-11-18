# Adding a feature (module)

Every feature follows the shape of `internal/notes`, the reference implementation: handler -> service -> repository, one package per layer under one folder, with no Go files directly in the feature folder ([ADR 0011](decisions/0011-layer-subpackages.md), [ADR 0012](decisions/0012-domain-folder.md)). Read it first: it is small and every convention appears in it, and `docs/request-walkthrough.md` follows one request through it. Scaffold it with `make module name=projects singular=project` (a preview; add `apply=1` to write). The generator renders templates that are kept identical to `internal/notes` by a test, writes the files, a migration, the sqlc entry and the OpenAPI paths, and prints the few lines for `internal/bootstrap`. `make scaffold-smoke` proves the whole flow builds and passes in CI.

## Steps

0. **Scaffold** (optional but recommended): `make module name=<plural> singular=<singular>` then `apply=1`. The result is the notes example renamed: edit the migration, spec, entity, queries and tests so they describe your resource.
1. **Plan** the entity, its invariants, its use cases, the events it causes and the endpoints. Write the plan down before code (agents: use plan mode).
2. **Contract**: add `api/paths/<m>.yaml` and schemas, reference them from `api/openapi.yaml`, one tag per feature, `operationId` as `VerbNoun`. Run `make gen`; the generated interface now lists the operations you must implement.
3. **Migration**: `make migration name=<m>_init` (feature first in the name). Named constraints, an index per foreign key, `version bigint`, a `COMMENT ON TABLE`. Run `make db-update` to refresh `db/schema.sql`.
4. **Queries**: `internal/<m>/repository/<m>.sql` (`GetXForUpdate`, `ListX` with a `LIMIT`, `CreateX`, `UpdateX … RETURNING *`). Add the feature to `sqlc.yaml`, then `make gen`.
5. **Domain** (`internal/<m>/domain/`: `<entity>.go`, `errors.go`, `repository.go`): a plain struct, a validating `New`, methods that enforce rules and take the actor and the time, error codes `"<m>.<reason>"`. Write the table-driven tests first; they need no Docker.
6. **Events contract** (`internal/<m>/events`): versioned payload structs other features may import.
7. **Service** (`internal/<m>/service/`: `service.go` and one file per use case): declare the `Repository` interface in `internal/<m>/domain/repository.go`; each use case reads the clock before the `Update` closure, calls entity methods and returns the events that happened.
8. **Repository** (`internal/<m>/repository`): `Create`, `Update(ctx, id, fn)`, `Get`, `List`; `mapping.go`; `publish.go` mapping events to envelopes. Test against real Postgres, including a concurrency test.
9. **Handler** (`internal/<m>/handler`): map only. Add `internal/bootstrap/wire_<m>.go` (copy `wire_notes.go`) and embed the handler in `apiHandlers` in `app.go`; a missing operation is a compile error.
10. Add an end-to-end test through the generated client and run `make check`.

Background work (a job or an event subscriber) goes in an optional `internal/<m>/worker` package that registers the worker and calls a service use case (ADR 0013; the scaffold does not generate one, see `internal/identity/worker`). If you need another feature's data, declare a small interface in `<m>/service/ports.go` and let `bootstrap` wire the other feature's `Service` into it; never import another feature's packages (except its `events`). If you deviate from a convention, write an ADR.
