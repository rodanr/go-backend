---
name: add-endpoint
description: Add or change an API endpoint spec-first (OpenAPI, generated interface, command/query handler, app facade, httpapi adapter, end-to-end test). Use when asked for a new route or a change to an existing one.
allowed-tools: Bash(make gen) Bash(make test-unit) Bash(make test) Bash(make check)
---

# Add an endpoint

1. **Spec first.** Edit `api/paths/<feature>.yaml` and `api/schemas/`. `operationId` is `VerbNoun`. Declare every status the handler can return, including errors (`$ref: ../responses.yaml#/Problem`). Public operations set `security: []` explicitly. Evolve additively: a breaking change needs the `breaking-api` label and an ADR.
2. `make gen`. The compile errors now list exactly what to implement (`api.StrictServerInterface`).
3. **Business rule?** If the endpoint changes business state, the rule goes in an aggregate method in `internal/features/<m>/domain/` with a table-driven test first. Never in `adapters/httpapi` or SQL.
4. **Use case & facade:** add one new file in `internal/features/<m>/app/command/` (for writes: command struct, handler contract, consumer-side write interface, handler using `tx.Manager.WithinTx`, `GetForUpdate`, aggregate method, `Save`, publish `PullEvents()`) or `app/query/` (for reads: query struct, view DTO, read interface, handler). Expose the handler field on `app/app.go`, implement any new persistence method in `adapters/postgres/`, and wire/decorate it in `internal/bootstrap/wire_<m>.go`.
5. **Handler** in `internal/features/<m>/adapters/httpapi/`: map the request to `command.<Verb>` / `query.<Verb>` and the result to the response; return errors (never write failure responses).
6. **Test end to end** in `internal/bootstrap` through the generated client. Every response is validated against the spec, so an undeclared status or a missing field fails the test.
7. Needs data or behaviour from another feature? Use `/connect-features` (a consumer-side interface in `app/command/` or `app/query/`), never a direct import.
8. `make check`.

Pagination uses opaque keyset cursors; concurrent updates use `ETag`/`If-Match`; see `docs/api.md`.
