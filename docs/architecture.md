# Architecture

This template is a **modular monolith**: one program you deploy as a single unit, with the business code split into separate features (modules) that are kept apart by rules the build enforces. Postgres 18 is the only infrastructure you need.

Unfamiliar word? See the [glossary](glossary.md).

## Repository map

```
api/                 the HTTP contract (openapi.yaml, paths/, schemas/) and its tooling (redocly.yaml, codegen/)
cmd/app/             the binary: serve | migrate | healthcheck | version
db/                  schema.sql, the checked-in snapshot of the migrated schema
migrations/          goose SQL, forward-only (also embedded in the binary)
internal/<feature>/  business features: entity and use cases at the top, then postgres/, httpapi/, events/, optional worker/ (plus a README)
internal/platform/   shared technical packages, no business logic
internal/integrations/  third-party adapters behind ports declared by features
internal/bootstrap/  composition root: one wire_<feature>.go each; only cmd/ imports it
internal/gen/        generated code, never edited (make gen)
internal/archtest/   tests that enforce the architecture; internal/testutil/ test database helpers
deploy/  docs/  scripts/ (shell)  tools/ (Go dev programs: scaffolder, rename)
sqlc.yaml  Makefile  Dockerfile  compose.yaml  tools.mod  lefthook.yml   build and tooling config at the root
```

## Feature shape: business code at the root, plumbing in sub-folders

Every feature (module) is one folder under `internal/`. Everything a developer writes by hand to express the business sits at the top of that folder, in one package named after the feature. The code that talks to the outside world (SQL, JSON) sits in two sub-packages that the scaffolder writes and that rarely change ([ADR 0015](decisions/0015-business-code-at-feature-root.md), which replaces the one-package-per-layer shape of ADRs [0011](decisions/0011-layer-subpackages.md) and [0012](decisions/0012-domain-folder.md)).

```
internal/<m>/             package <m>: open this folder to see what the feature does
  <entity>.go             the entity and its rules (a method per rule)
  errors.go               error codes ("<m>.<reason>")
  repository.go           the Repository interface and its parameter types
  service.go              Service, NewService
  <usecase>.go            one file per use case (create.go, update.go, ...)
  ports.go                (optional) small interfaces for third parties and for other features
  README.md               files here, the feature's language, who it talks to
  events/                 public, versioned event contract (the only thing other features may import)
  postgres/               implements Repository over Postgres; the only importer of internal/gen/db/<m>
  httpapi/                the HTTP handlers; the only importer of internal/gen/api
  worker/                 (optional) job workers and event subscribers; they call the Service
```

### Where do I write what?

| I want to... | Write it in |
| --- | --- |
| change the API contract | `api/*.yaml`, then `make gen` |
| add a business rule | `internal/<m>/<entity>.go` (a method on the entity) |
| add a use case (a sequence of steps) | `internal/<m>/<usecase>.go`, one file each |
| change SQL, saving or locking | `internal/<m>/postgres/` and its `.sql` file |
| map JSON/HTTP to a use case | `internal/<m>/httpapi/` |
| call a third party | a port in `internal/<m>/ports.go`, the adapter in `internal/integrations/<p>` |
| read another feature's data | a port in `internal/<m>/ports.go`, wired in bootstrap |
| background work | the use case at the feature root, the registration in `internal/<m>/worker` |

A quick way to decide: if the code is a **rule**, it belongs in the entity. If it is a sequence of **steps**, it belongs in a use-case file. **SQL** goes in `postgres/`, and **JSON or HTTP** goes in `httpapi/`. In everyday terms, the use cases are the feature and `postgres/` is the store.

```mermaid
flowchart LR
    Client --> httpx["platform/httpx<br/>middleware, errors"]
    httpx --> http["<m>/httpapi<br/>map DTO to input"]
    http --> uc["<m> use cases<br/>(feature root)"]
    uc --> ent["<m> entity<br/>rules"]
    uc -- "Repository interface" --> pgpkg["<m>/postgres<br/>Postgres"]
    pgpkg --> db[(Postgres 18)]
    uc -. port .-> integ["integrations/*<br/>third parties"]
    pgpkg -- "same transaction" --> outbox[(River jobs = outbox)]
    outbox --> worker["<m>/worker<br/>jobs, subscribers"]
    worker --> uc
```

Three kinds of types never mix: database rows (`postgres`), the entity (feature root) and API types (`httpapi`). Dependencies point inward, toward the feature root: `httpapi`, `postgres` and `worker` import it, never the other way round.

### HTTP handlers

Each feature's handlers live in `internal/<m>/httpapi/` and only map JSON to and from use cases; failures are returned as `*errs.Error`, never written by the handler. `internal/bootstrap/app.go` combines every feature's handlers into the one generated `api.StrictServerInterface` (a missing operation is a compile error) and mounts it under `/v1/` with the middleware chain from `platform/httpx`. A growing `httpapi/` splits into files (one per resource), never into more packages.

### Rules the build enforces

`internal/archtest` fails the build on a wrong import and prints how to fix it. It checks that:

- the feature root imports no `net/http`, SQL or generated code, and not its own `postgres`, `httpapi` or `worker`;
- a file that declares an entity (a struct with `ID` and `Version`) imports only the standard library, `errs`, `ids` and its own `events`;
- `postgres` is the only importer of `internal/gen/db/<m>`, and `httpapi` the only importer of `internal/gen/api`;
- `postgres` and `httpapi` never import each other, `worker` or an integration, and no feature imports another's code except its `events`;
- a feature has no sub-package besides `events`, `postgres`, `httpapi` and `worker`, and always has a root package and an `httpapi`;
- `platform` never imports a feature; only `cmd/` imports `bootstrap`;
- nobody writes a `Repository` fake by hand or assigns entity fields outside the entity file and `postgres/mapping.go`.

What imports cannot see (for example a `postgres` file calling a use case) is covered by the `architecture-reviewer` agent.

### Growing

A feature that passes 3,000 non-test Go lines is a candidate for splitting into sub-features (`billing/invoices`, `billing/subscriptions`), each with the same shape; split when it holds distinct aggregates, not for size alone (ADR 0014). Extend the architecture rules to nested features when that first happens. Features talk only through events and small consumer-side interfaces, so one can later be extracted into its own service (recipe in `docs/extending.md`). Each feature has one `internal/bootstrap/wire_<m>.go`. If reads and writes genuinely diverge, add a read model inside that feature (also in `docs/extending.md`); there is no CQRS bus.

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
