# Architecture

A **modular monolith**: one deployable binary, business capabilities separated into modules with enforced boundaries. Postgres 18 is the only required infrastructure.

## Module shape

Every business module has the same flat sibling packages:

```
internal/<m>/            domain: aggregates, value objects, read models (XView), errors, recorded events
internal/<m>/events/     public, versioned event contract (the only thing other modules may import)
internal/<m>/app/        use cases: one Service, one file and method per use case; ports for third parties
internal/<m>/postgres/   concrete Store over sqlc; the only importer of internal/gen/db/<m>
internal/<m>/httpapi/    strict-server handlers; maps DTOs to commands; the only importer of internal/gen/api
```

```mermaid
flowchart LR
    Client --> httpx["platform/httpx<br/>middleware, errors"]
    httpx --> httpapi["<m>/httpapi<br/>map DTO to command"]
    httpapi --> app["<m>/app<br/>use cases"]
    app --> domain["<m><br/>rules (pure)"]
    app --> store["<m>/postgres<br/>Store"]
    store --> pg[(Postgres 18)]
    app -. port .-> integ["integrations/*<br/>third parties"]
    store -- "same transaction" --> outbox[(River jobs = outbox)]
    outbox --> worker["subscribers / workers"]
```

Dependencies point inward. `internal/archtest` fails the build on a wrong import and prints the fix. Rules: the domain imports only the standard library, `platform/errs` and `platform/ids`; `app` never imports another module's `app` (only its `events`); `platform` never imports modules; only `cmd/` imports `bootstrap`.

## Write path

`Store.Update(ctx, id, fn)` opens a transaction (or joins one), locks the row with `SELECT … FOR NO KEY UPDATE`, rehydrates the aggregate, runs a **pure** closure (no I/O, no clock), saves, publishes the aggregate's recorded events and commits. The use case cannot forget the lock, the save or the events. A deadlock victim is retried up to three times (`pg.InTx`), which is why closures must be safe to re-run.

Cross-module writes happen through events published in the same transaction as a River job (transactional outbox), so a committed change always has its follow-up work and a rolled-back one never does.

## Errors

Domain and app return `*errs.Error` (kind, stable code, safe message, optional field errors). `platform/httpx` maps kinds to RFC 9457 problem responses in exactly one place. Unknown errors become a generic 500; the cause is logged, never returned.

## Operations model

`APP_ROLE=all|api|worker` selects what a process runs. Readiness (`/readyz`) checks the database and that migrations are current and turns unready on SIGTERM; liveness (`/livez`) never touches dependencies. Shutdown order: unready, drain delay, stop HTTP, stop workers, close the pool.

## What exists today

Platform packages, bootstrap, health, migrations, test database tooling, architecture tests, the OpenAPI/sqlc pipeline, the `notes` reference module, the `identity` module, River-backed jobs and the transactional event outbox, queued email with an SMTP adapter, and a generic webhook receiver, all with end-to-end tests. Still to come: `tools/newmodule`, the remaining Claude skills and agents.

## Verified in the build (spikes)

- OpenAPI 3.1 works end to end: redocly lint and bundle, oapi-codegen (strict server, client), kin-openapi request and response validation, including `type: [T, "null"]`. The contract validator evaluates security before parameters and body, so anonymous callers get 401 before any 400.
- The standard-library `ServeMux` works with the generated strict server and the validator middleware; no router dependency is needed.
- The standard-library `uuid` type round-trips through pgx and sqlc (value, pointer, NULL, array).
- sqlc generates statically; the database analyzer is used only by `sqlc vet`. PostgreSQL 18 syntax that sqlc cannot parse yet stays out of queries.
- River exports its migration SQL (`river migrate-get`), so it can be vendored into goose files when jobs land.
