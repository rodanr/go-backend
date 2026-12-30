# Architecture

This template is a **modular monolith**: one program you deploy as a single unit, with the business code split into separate features that are kept apart by rules the build enforces. Postgres is the only infrastructure you need (version pinned in `compose.yaml`).

Unfamiliar word? See the [glossary](glossary.md).

## Repository map

```
api/                     the HTTP contract (openapi.yaml, paths/, schemas/) and its tooling (redocly.yaml, codegen/)
cmd/app/                 the binary: serve | migrate | healthcheck | version | admin
db/                      everything database: the migrations folder (goose SQL, forward-only, embedded in the binary), schema.sql (snapshot of the migrated schema), init-roles.sql (role bootstrap)
internal/features/<m>/   business features, one folder each: domain/, app/, app/{command,query}/, ports/{httpapi,worker}, adapters/postgres/, events/ (plus a README)
internal/platform/       shared technology-agnostic contracts and packages (zero pgx/river/smtp/otel-sdk imports)
internal/infra/          concrete swappable infrastructure adapters (postgres/, river/, smtp/, otel/)
internal/bootstrap/      composition root: one wire_<feature>.go each; only cmd/ imports it
internal/gen/            generated code, never edited (make gen)
internal/archtest/       tests that enforce the architecture; internal/testutil/ test database helpers
docs/  scripts/ (shell)  tools/ (Go dev programs: feature scaffolder, rename, docs check)
sqlc.yaml  Makefile  Dockerfile  compose.yaml  tools.mod  lefthook.yml   build and tooling config at the root
```

## Feature shape: Hexagonal Ports & Adapters + Lightweight CQRS

Every feature is one folder under `internal/features/`, and the folder holds only sub-packages: no Go files sit directly in it. Each sub-package has one job ([ADR 0025](decisions/0025-application-facade-and-colocated-cqrs.md), which supersedes [ADR 0022](decisions/0022-hexagonal-ports-and-cqrs-feature-layout.md)).

```
internal/features/<m>/
  README.md             what the feature is, its language, who it talks to
  domain/               pure business rules: encapsulated aggregates raising domain events via PullEvents(), value objects, value types, error codes (no I/O, no clock)
  app/
    app.go              Application{Commands, Queries} facade (and optional Config)
    command/            write use cases, one file per command: command struct, handler contract, consumer-side write interface, handler (decorated with platform/cqrs)
    query/              read use cases, one file per query: query struct, view DTO, consumer-side read interface, handler (no aggregate loading)
  ports/
    httpapi/            inbound HTTP port (external -> us; handler.go + one file per resource) calling app.Application; the only importer of internal/gen/api
    worker/             (optional) inbound job workers and event subscribers calling app.Commands
  adapters/
    postgres/           outbound DB adapter (us -> external) implementing write persistence (via domain/) and read projections (via app/query/ DTOs) over Postgres; the only importer of internal/gen/db/<m>
  events/               public, versioned event contract (the only thing other features may import)
```

Bootstrap (`internal/bootstrap/wire_<m>.go`) wires adapters, command/query handlers, and decorators together.

### Where do I write what?

| I want to... | Write it in |
| --- | --- |
| change the API contract | `api/*.yaml`, then `make gen` |
| add a business rule | `internal/features/<m>/domain/<entity>.go` (a method on the aggregate) |
| add a write use case (and its consumer interface) | `internal/features/<m>/app/command/<cmd>.go` (exposed via `app/app.go`) |
| add a read use case (and its view DTO / read interface) | `internal/features/<m>/app/query/<query>.go` (exposed via `app/app.go`) |
| change SQL, saving or locking | `internal/features/<m>/adapters/postgres/` and its `.sql` file |
| map JSON/HTTP to commands/queries | `internal/features/<m>/ports/httpapi/` |
| add concrete infrastructure (DB, queue, mailer, tracing) | a tech-agnostic contract in `internal/platform/`, the adapter in `internal/infra/<tech>/` |
| read another feature's data | a consumer-side interface in `internal/features/<m>/app/{command,query}/`, wired in `internal/bootstrap/` |
| background work | the command in `internal/features/<m>/app/command`, the registration in `internal/features/<m>/ports/worker` |

A quick way to decide: if the code is a **rule**, it belongs in `domain/`. If it is a **write orchestration**, it belongs in `app/command/`; a **read**, in `app/query/` (both grouped in `app/app.go`). **SQL** goes in `adapters/postgres/`, and **JSON or HTTP** goes in `ports/httpapi/`.

```mermaid
flowchart LR
    Client --> httpx["platform/httpx<br/>middleware, idempotency, errors"]
    httpx --> http["ports/httpapi<br/>map DTO to command/query"]
    http --> app["app/app.go<br/>Application{Commands, Queries}"]
    app --> cmd["app/command<br/>write use cases & write interfaces"]
    app --> qry["app/query<br/>read use cases, DTOs & read interfaces"]
    cmd --> ent["domain<br/>pure aggregates & rules"]
    cmd -. write interface .-> pgpkg["adapters/postgres<br/>Postgres & transactional outbox"]
    qry -. read interface .-> pgpkg
    pgpkg --> db[(Postgres)]
    pgpkg -- "same transaction" --> outbox[(infra/river = outbox)]
    outbox --> worker["ports/worker<br/>jobs, subscribers"]
    worker --> app
```

Three kinds of types never mix: database rows (`adapters/postgres`), the aggregate (`domain`) and API types (`ports/httpapi`). Dependencies point inward: `ports/httpapi` and `ports/worker` depend on `app/`, `app/command/`, and `app/query/` (never `domain/` or `adapters/postgres/`), `adapters/postgres` imports `domain/` and `app/query/` (for read DTOs, never `app/` or `app/command/`), `app/command` depends on `domain/`, and `domain/` depends on nothing outside the standard library, `errs`, `ids` and its own `events`.

### HTTP handlers

Each feature's handlers live in `internal/features/<m>/ports/httpapi/` and only map JSON to and from `app.Application` command/query handlers; failures are returned as `*errs.Error`, never written by the handler. `internal/bootstrap/app.go` combines every feature's handlers into the one generated `api.StrictServerInterface` (a missing operation is a compile error) and mounts it under `/v1/` with the middleware chain from `platform/httpx` (including OpenTelemetry tracing and idempotency support). `handler.go` holds only the `Handler` type, its constructor and shared helpers; the operations live in one file per resource (`notes.go`; `identity` has `accounts.go`, `sessions.go` and `passwords.go`).

### Rules the build enforces

`internal/archtest` fails the build on a wrong import and prints how to fix it. It checks that:

- `domain` imports only the standard library, `errs` and `ids`: no clock, no database, no HTTP, no third-party library;
- `app` (`app/app.go`) imports only its own `app/command`, `app/query`, and pure platform types;
- `app/command` and `app/query` never import each other or `app`, import no `net/http`, SQL, `internal/infra`, or generated code, and `app/query` never hydrates write aggregates or imports write repositories;
- `adapters/postgres` is the only importer of `internal/gen/db/<m>`, never imports `app` or `app/command`, and `ports/httpapi` is the only importer of `internal/gen/api`;
- `adapters/postgres`, `ports/httpapi` and `ports/worker` never import each other, and no feature imports another feature's code except its `events`;
- `internal/platform` is 100% technology-agnostic (zero `pgx`, `river`, `smtp`, or `otel/sdk` imports — [ADR 0023](decisions/0023-tech-agnostic-platform-and-infra-separation.md)) and never imports a feature or `internal/infra`;
- only `cmd/` imports `internal/bootstrap`;
- aggregates are encapsulated: state fields in `domain` are unexported, and nobody constructs an aggregate with a struct literal or overwrites it outside `domain` (use `New<Entity>` / `Rehydrate<Entity>`).

What imports cannot see (for example business rules creeping into `ports/httpapi` or SQL) is covered by the `architecture-reviewer` agent.

### Growing

A feature that passes 3,000 non-test Go lines is a candidate for splitting into sub-features (`billing/invoices`, `billing/subscriptions`), each with the same shape; split when it holds distinct aggregates, not for size alone (ADR 0014). Extend the architecture rules to nested features when that first happens. Features talk only through events and small consumer-side interfaces, so one can later be extracted into its own service (recipe in `docs/extending.md`). Each feature has one `internal/bootstrap/wire_<m>.go`. For complex logic inside a feature (value objects, aggregates with children, policies), see [modelling.md](modelling.md).

## Features working together

One principle covers every case: **a feature imports another feature only through its `events` package.** Otherwise it declares a small consumer-side interface (a *port*) in its own `internal/features/<m>/app/command/` or `app/query/` for what it needs, and `internal/bootstrap` plugs the other feature in. The build enforces this; this section says what to do instead.

| Situation | Do | Don't |
| --- | --- | --- |
| Use another feature's logic or data during a request | A consumer-side interface in the consumer's `app/command/` or `app/query/`, using only the consumer's own or standard-library types. Bootstrap wires the provider's query/command handler or a small adapter in `internal/bootstrap/adapters.go`. | Import the provider; move the logic into `platform` |
| React to something that happened elsewhere | Subscribe to the provider's versioned event in the consumer's `ports/worker/`. The handler must be safe to run twice and calls a command port. | Have the provider call the consumer |
| Two features' data must change together | Events: let it settle shortly after, and add a compensating use case for failures. If it truly must be one transaction, the two belong to one feature (merge them, or make them sub-features of one, ADR 0014). | Pass a `pgx.Tx` through a port |
| Show data from several features together | A batch port `Xs(ctx, ids []ids.ID) (map[ids.ID]X, error)` (one call, not one per row), or a read model fed by events (see `docs/extending.md`) | A SQL join on another feature's tables |
| The same pure helper is needed in two places | No business meaning: `platform`, with a short ADR. A business rule: one feature owns it and the others use a port. A little duplication is fine. | `shared`, `common`, `utils` (the architecture test bans these names) |
| The same entity is needed (a user, say) | The owner keeps the entity; others keep the id plus their own small view type | Share the struct |
| A needs B and B needs A | One direction is a port (a direct call), the other an event; bootstrap builds the provider first | Setting fields after construction |
| Who is calling, and may they? | Caller identity comes from `authctx.Principal`; feature-specific permissions are entity methods in the owning feature, reached through a port | Re-implementing another feature's rules |

### The four patterns in code

A port, declared by the consumer, using only its own and standard-library types:

```go
// internal/features/notes/app/command/users.go
package command

// Users answers questions about accounts. Wired in bootstrap.
type Users interface {
	IsVerified(ctx context.Context, id ids.ID) (bool, error)
}
```

Wiring in bootstrap:

```go
// internal/bootstrap/adapters.go
type notesUsers struct{ getMe identityqry.GetMeHandler }

func (u notesUsers) IsVerified(ctx context.Context, id ids.ID) (bool, error) {
	acct, err := u.getMe.Handle(ctx, identityqry.GetMe{UserID: id})
	return acct.EmailVerified, err
}
```

A subscriber in the consumer's `ports/worker/`, reacting to the provider's event and calling its own command handler:

```go
// internal/features/notes/ports/worker/worker.go
events.Subscribe(evReg, "notes.welcome", idevents.TypeUserRegistered, 1,
	func(ctx context.Context, _ events.Envelope, e idevents.UserRegisteredV1) error {
		return cmds.CreateWelcome.Handle(ctx, command.CreateWelcome{UserID: e.UserID}) // idempotent
	})
```

A batch port, so listing 50 notes asks for 50 owners in one call:

```go
type Authors interface {
	DisplayNames(ctx context.Context, ids []ids.ID) (map[ids.ID]string, error)
}
```

### Testing pyramid

- **Fast Docker-free unit tests** in `domain/` and `app/{command,query}/` verify business rules and orchestration against in-memory test doubles.
- **Real Postgres adapter tests** in `adapters/postgres/` verify SQL, locking, constraints, and transactional outbox publishing against real Postgres (`testutil.NewDB`).
- **End-to-end tests** in `internal/bootstrap/` test the full HTTP + middleware + Postgres + River composition.

## Write path

All changes to existing aggregates go through `tx.Manager.WithinTx` and the feature's write repository (`Create`, `GetForUpdate`, `Save`). The command handler:

1. opens (or joins) a transaction via `tx.Manager.WithinTx`;
2. locks and loads the aggregate via `GetForUpdate` (`SELECT … FOR NO KEY UPDATE`);
3. invokes pure domain methods on the aggregate, which record domain events internally;
4. saves the aggregate and drains `PullEvents()` to the transactional outbox (`events.Publisher`) before committing.

If Postgres cancels a transaction after a deadlock or serialization conflict, `WithinTx` retries up to three times, so command closures must be safe to replay.

Features talk to each other through events. An event is saved in the same transaction as a River job (the transactional outbox), so a committed change always gets its follow-up work, and a rolled-back change never does. See [ADR 0024](decisions/0024-distributed-systems-foundations.md) for idempotency keys, OpenTelemetry tracing, outbound resilience, and redacted DLQ inspection/replay.

## Errors

Entities and services return `*errs.Error`, which carries a kind, a stable code, a safe message and optional field errors. `platform/httpx` turns these into standard problem responses (RFC 9457) in exactly one place. An unknown error becomes a generic 500: the cause is logged, never sent to the client.

## Operations model

`APP_ROLE=all|api|worker` chooses what a process runs.

- **Readiness** (`/readyz`) checks the database and that every migration the binary embeds is applied, not only that the highest number matches [tests: TestMigrationsAreNotCurrentWhenAVersionInTheMiddleIsMissing]. It reports not ready as soon as the process receives SIGTERM.
- **Liveness** (`/livez`) never touches dependencies.
- **Shutdown order:** report not ready, wait for the drain delay (skipped when a service failed), stop HTTP, stop workers, close the database pool. Each service gets an equal share of what is left of `SHUTDOWN_GRACE`, so one that does not stop cannot take the others' time; jobs still running at their deadline are cancelled and retried by the next process. A worker-only process (`APP_ROLE=worker`) still serves `/livez` and `/readyz` on `HTTP_ADDR`, so every role can be probed. [tests: TestEachServiceGetsItsOwnSliceOfTheGracePeriod, TestFailureDoesNotWaitForTheGracePeriodOrTheDrainDelay, TestWorkerRoleServesOnlyTheProbes]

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
