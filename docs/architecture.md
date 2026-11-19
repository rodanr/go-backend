# Architecture

This template is a **modular monolith**: one program you deploy as a single unit, with the business code split into separate features (modules) that are kept apart by rules the build enforces. Postgres 18 is the only infrastructure you need.

Unfamiliar word? See the [glossary](glossary.md).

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

A quick way to decide: if the code is a **rule**, it belongs in the domain (the entity). If it is a sequence of **steps**, it belongs in the service. **SQL** goes in the repository, and **JSON or HTTP** goes in the handler. In everyday terms, the service holds the use cases and the repository is the store.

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

Three kinds of types never mix: database rows (`repository`), the entity (`domain`) and API types (`handler`). Dependencies point inward, toward the domain.

### Rules the build enforces

`internal/archtest` fails the build on a wrong import and prints how to fix it. It checks that:

- the domain package imports only `errs`, `ids` and its own `events`;
- the service imports no `net/http`, SQL or generated code, and reaches storage through `domain.Repository`;
- no Go files sit directly in a feature folder;
- the repository implements that interface and never imports the service;
- another feature imports only your `events`;
- `platform` never imports a feature;
- only `cmd/` imports `bootstrap`;
- nobody writes a `Repository` fake by hand or assigns entity fields outside the entity.

### Growing

A feature that passes 3,000 non-test Go lines is a candidate for splitting into sub-features (`billing/invoices`, `billing/subscriptions`), each with the same layers; split when it holds distinct aggregates, not for size alone (ADR 0014). Extend the architecture rules to nested features when that first happens. Features talk only through events and small consumer-side interfaces, so one can later be extracted into its own service (recipe in `docs/extending.md`). Each feature has one `internal/bootstrap/wire_<m>.go`. If reads and writes genuinely diverge, add a read model inside that feature (also in `docs/extending.md`); there is no CQRS bus.

## Write path

All changes to existing data go through `Repository.Update(ctx, id, fn)`. It:

1. opens a transaction (or joins one);
2. locks the row with `SELECT … FOR NO KEY UPDATE`;
3. loads the entity and runs your function `fn`, which must be **pure** (no I/O, no clock) and returns the events the change caused;
4. saves the entity, publishes those events and commits.

Because every write takes this path, a use case cannot forget the lock, the save or the events. If Postgres picks your transaction to cancel after a deadlock, it is retried up to three times (`pg.InTx`), so `fn` must be safe to run again.

Features talk to each other through events. An event is saved in the same transaction as a River job (the transactional outbox), so a committed change always gets its follow-up work, and a rolled-back change never does.

## Errors

Entities and services return `*errs.Error`, which carries a kind, a stable code, a safe message and optional field errors. `platform/httpx` turns these into standard problem responses (RFC 9457) in exactly one place. An unknown error becomes a generic 500: the cause is logged, never sent to the client.

## Operations model

`APP_ROLE=all|api|worker` chooses what a process runs.

- **Readiness** (`/readyz`) checks the database and that migrations are current. It reports not ready as soon as the process receives SIGTERM.
- **Liveness** (`/livez`) never touches dependencies.
- **Shutdown order:** report not ready, wait for the drain delay, stop HTTP, stop workers, close the database pool.

## What exists today

- Shared platform packages, bootstrap, health checks and migrations
- Test database tooling and architecture tests
- The OpenAPI and sqlc pipeline
- The `notes` reference feature and the `identity` feature
- River-backed jobs and the transactional event outbox
- Queued email with an SMTP adapter, and a generic webhook receiver
- The feature scaffolder, and the Claude skills and agents

All of it has end-to-end tests. See [platform.md](platform.md) for the shared packages and [request-walkthrough.md](request-walkthrough.md) to follow one request through the code.

## Notes: what was verified while building the template

- OpenAPI 3.1 works end to end: redocly lint and bundle, oapi-codegen (strict server, client), kin-openapi request and response validation, including `type: [T, "null"]`. The contract validator evaluates security before parameters and body, so anonymous callers get 401 before any 400.
- The standard-library `ServeMux` works with the generated strict server and the validator middleware; no router dependency is needed.
- The standard-library `uuid` type round-trips through pgx and sqlc (value, pointer, NULL, array).
- sqlc generates statically; the database analyzer is used only by `sqlc vet`. PostgreSQL 18 syntax that sqlc cannot parse yet stays out of queries.
- River exports its migration SQL (`river migrate-get`), so it can be vendored into goose files when jobs land.
