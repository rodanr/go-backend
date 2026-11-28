---
name: add-endpoint
description: Add or change an API endpoint spec-first (OpenAPI, generated interface, use case, handler, end-to-end test). Use when asked for a new route or a change to an existing one.
allowed-tools: Bash(make gen) Bash(make test-unit) Bash(make test) Bash(make check)
---

# Add an endpoint

1. **Spec first.** Edit `api/paths/<feature>.yaml` and `api/schemas/`. `operationId` is `VerbNoun`. Declare every status the handler can return, including errors (`$ref: ../responses.yaml#/Problem`). Public operations set `security: []` explicitly. Evolve additively: a breaking change needs the `breaking-api` label and an ADR.
2. `make gen`. The compile errors now list exactly what to implement (`api.StrictServerInterface`).
3. **Business rule?** If the endpoint changes business state, the rule goes in an entity method with a table-driven test first. Never in the handler or SQL.
4. **Use case**: one new file in `internal/<m>/` with a `Service` method `Verb(ctx, actor, [id], <Verb>Input)`; writes go through `Repository.Update` (pure closure that returns the events, clock read outside it). If it needs a new storage operation, add it to the `Repository` interface in `internal/<m>/domain/repository.go` and implement it in `<m>/postgres`.
5. **Handler** in `internal/<m>/httpapi/`: map the request to `service.<Verb>Input` and the result to the response; return errors (never write failure responses).
6. **Test end to end** in `internal/bootstrap` through the generated client. Every response is validated against the spec, so an undeclared status or a missing field fails the test.
7. Needs data or behaviour from another feature? Use `/connect-features` (a port in `<m>/service/ports.go`), never an import.
8. `make check`.

Pagination uses opaque keyset cursors; concurrent updates use `ETag`/`If-Match`; see `docs/api.md`.
