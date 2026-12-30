---
name: add-endpoint
description: Add or change an API endpoint spec-first (OpenAPI, generated interface, ports, command/query handler, httpapi adapter, end-to-end test). Use when asked for a new route or a change to an existing one.
allowed-tools: Bash(make gen) Bash(make test-unit) Bash(make test) Bash(make check)
---

# Add an endpoint

1. **Spec first.** Edit `api/paths/<feature>.yaml` and `api/schemas/`. `operationId` is `VerbNoun`. Declare every status the handler can return, including errors (`$ref: ../responses.yaml#/Problem`). Public operations set `security: []` explicitly. Evolve additively: a breaking change needs the `breaking-api` label and an ADR.
2. `make gen`. The compile errors now list exactly what to implement (`api.StrictServerInterface`).
3. **Business rule?** If the endpoint changes business state, the rule goes in an aggregate method in `internal/features/<m>/domain/` with a table-driven test first. Never in `adapters/httpapi` or SQL.
4. **Ports:** add the inbound command/query struct and DTO to `internal/features/<m>/ports/inbound.go` (and any new outbound persistence method to `ports/outbound.go`, implemented in `adapters/postgres/`).
5. **Use case:** one new file in `internal/features/<m>/app/command/` (for writes: `tx.Manager.WithinTx`, `GetForUpdate`, aggregate method, `Save`, publish `PullEvents()`) or `app/query/` (for reads: direct DTO projection). Wire and decorate it in `internal/bootstrap/wire_<m>.go`.
6. **Handler** in `internal/features/<m>/adapters/httpapi/`: map the request to `ports.<Verb>Command` / `ports.<Verb>Query` and the result to the response; return errors (never write failure responses).
7. **Test end to end** in `internal/bootstrap` through the generated client. Every response is validated against the spec, so an undeclared status or a missing field fails the test.
8. Needs data or behaviour from another feature? Use `/connect-features` (an outbound port in `ports/outbound.go`), never a direct import.
9. `make check`.

Pagination uses opaque keyset cursors; concurrent updates use `ETag`/`If-Match`; see `docs/api.md`.
