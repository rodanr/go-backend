# Architecture

A **modular monolith**: one deployable binary, business capabilities separated into features (modules) with enforced boundaries. Postgres 18 is the only required infrastructure.

## Repository map

```
api/                 the HTTP contract (openapi.yaml, paths/, schemas/) and its tooling (redocly.yaml, codegen/)
cmd/app/             the binary: serve | migrate | healthcheck | version
db/                  schema.sql, the checked-in snapshot of the migrated schema
migrations/          goose SQL, forward-only (also embedded in the binary)
internal/<feature>/  business features: domain/, service/, repository/, handler/, events/, optional worker/ (folders only, plus a README)
internal/platform/   shared technical packages, no business logic
internal/integrations/  third-party adapters behind ports declared by features
internal/bootstrap/  composition root: one wire_<feature>.go each; only cmd/ imports it
internal/gen/        generated code, never edited (make gen)
internal/archtest/   tests that enforce the architecture; internal/testutil/ test database helpers
deploy/  docs/  scripts/ (shell)  tools/ (Go dev programs: scaffolder, rename)
sqlc.yaml  Makefile  Dockerfile  compose.yaml  tools.mod  lefthook.yml   build and tooling config at the root
```

## Feature shape: handler -> service -> repository

Every feature (module) is grouped under its own folder, one package per layer ([ADR 0011](decisions/0011-layer-subpackages.md) and [ADR 0012](decisions/0012-domain-folder.md), which refine [ADR 0010](decisions/0010-package-by-feature-handler-service-repository.md)). The feature folder itself holds no Go files:

```
internal/<m>/domain/      entity: rules, value types, domain errors and the Repository interface
internal/<m>/service/     use cases (one file each) and ports for third parties
internal/<m>/repository/  Repository over Postgres; the only importer of internal/gen/db/<m>
internal/<m>/handler/     strict-server handlers; maps DTOs to use-case inputs; the only importer of internal/gen/api
internal/<m>/events/      public, versioned event contract (the only thing other features may import)
internal/<m>/worker/      optional: job workers and event subscribers; they call the service, like handler does for HTTP
```

### Where do I write what?

| I want to... | Layer | Write it in |
| --- | --- | --- |
| change the API contract | contract | `api/*.yaml`, then `make gen` |
| add a business rule | domain | `<m>/domain/<entity>.go` (a method) |
| add a use case (a sequence of steps) | service | `<m>/service/<usecase>.go` (one file each) |
| change SQL, saving or locking | repository | `<m>/repository/` and the `.sql` file |
| map JSON/HTTP to a use case | handler | `<m>/handler/` |
| call a third party | port + adapter | interface in `<m>/service/ports.go`, adapter in `internal/integrations/<p>` |
| read another feature's data | interface | declared in `<m>/service/ports.go`, wired in bootstrap |
| background work | job or subscriber | the use case in `<m>/service`, the registration in `<m>/worker` |

Quick test: if the code decides a **rule**, it is the domain (the entity); if it decides **steps**, the service; **SQL**, the repository; **JSON or HTTP**, the handler. In everyday words: Service = the use cases, Repository = the store.

```mermaid
flowchart LR
    Client --> httpx["platform/httpx<br/>middleware, errors"]
    httpx --> handler["<m>/handler<br/>map DTO to input"]
    handler --> service["<m>/service<br/>use cases"]
    service --> domain["<m>/domain<br/>rules, Repository interface"]
    service -- "domain.Repository" --> repo["<m>/repository<br/>Postgres"]
    repo -. implements .-> domain
    repo --> pg[(Postgres 18)]
    service -. port .-> integ["integrations/*<br/>third parties"]
    repo -- "same transaction" --> outbox[(River jobs = outbox)]
    outbox --> worker["<m>/worker<br/>jobs, subscribers"]
    worker --> service
```

Three kinds of types never mix: database rows (`repository`), the entity (`domain`) and API types (`handler`). Dependencies point inward and `internal/archtest` fails the build on a wrong import and prints the fix: the domain package imports only `errs`, `ids` and its own `events`; the service imports no `net/http`, SQL or generated code and reaches storage through `domain.Repository`; no Go files sit directly in a feature folder; the repository implements that interface and never imports the service; another feature may import only your `events`; `platform` never imports features; only `cmd/` imports `bootstrap`. It also fails on a hand-written `Repository` fake and on assigning entity fields outside the entity.

### Growing

A feature that passes 3,000 non-test Go lines is a candidate for splitting into sub-features (`billing/invoices`, `billing/subscriptions`), each with the same layers; split when it holds distinct aggregates, not for size alone (ADR 0014). Extend the architecture rules to nested features when that first happens. Features talk only through events and small consumer-side interfaces, so one can later be extracted into its own service (recipe in `docs/extending.md`). Each feature has one `internal/bootstrap/wire_<m>.go`. If reads and writes genuinely diverge, add a read model inside that feature (also in `docs/extending.md`); there is no CQRS bus.

## Write path

`Repository.Update(ctx, id, fn)` opens a transaction (or joins one), locks the row with `SELECT … FOR NO KEY UPDATE`, loads the entity, runs a **pure** closure (no I/O, no clock) that returns the events the change caused, saves, publishes those events and commits. The use case cannot forget the lock, the save or the events. A deadlock victim is retried up to three times (`pg.InTx`), which is why closures must be safe to re-run.

Cross-feature writes happen through events published in the same transaction as a River job (transactional outbox), so a committed change always has its follow-up work and a rolled-back one never does.

## Errors

Entities and services return `*errs.Error` (kind, stable code, safe message, optional field errors). `platform/httpx` maps kinds to RFC 9457 problem responses in exactly one place. Unknown errors become a generic 500; the cause is logged, never returned.

## Operations model

`APP_ROLE=all|api|worker` selects what a process runs. Readiness (`/readyz`) checks the database and that migrations are current and turns unready on SIGTERM; liveness (`/livez`) never touches dependencies. Shutdown order: unready, drain delay, stop HTTP, stop workers, close the pool.

## What exists today

Platform packages, bootstrap, health, migrations, test database tooling, architecture tests, the OpenAPI/sqlc pipeline, the `notes` reference feature, the `identity` feature, River-backed jobs and the transactional event outbox, queued email with an SMTP adapter, a generic webhook receiver, the feature scaffolder and the Claude skills and agents, all with end-to-end tests. See `docs/platform.md` for the shared packages and `docs/request-walkthrough.md` to follow one request through the code.

## Verified in the build (spikes)

- OpenAPI 3.1 works end to end: redocly lint and bundle, oapi-codegen (strict server, client), kin-openapi request and response validation, including `type: [T, "null"]`. The contract validator evaluates security before parameters and body, so anonymous callers get 401 before any 400.
- The standard-library `ServeMux` works with the generated strict server and the validator middleware; no router dependency is needed.
- The standard-library `uuid` type round-trips through pgx and sqlc (value, pointer, NULL, array).
- sqlc generates statically; the database analyzer is used only by `sqlc vet`. PostgreSQL 18 syntax that sqlc cannot parse yet stays out of queries.
- River exports its migration SQL (`river migrate-get`), so it can be vendored into goose files when jobs land.
