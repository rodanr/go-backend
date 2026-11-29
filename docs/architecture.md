# Architecture

This template is a **modular monolith**: one program you deploy as a single unit, with the business code split into separate features that are kept apart by rules the build enforces. Postgres is the only infrastructure you need (version pinned in `compose.yaml`).

Unfamiliar word? See the [glossary](glossary.md).

## Repository map

```
api/                 the HTTP contract (openapi.yaml, paths/, schemas/) and its tooling (redocly.yaml, codegen/)
cmd/app/             the binary: serve | migrate | healthcheck | version
db/                  everything database: the migrations folder (goose SQL, forward-only, embedded in the binary), schema.sql (snapshot of the migrated schema), init-roles.sql (role bootstrap)
internal/<feature>/  business features, one folder each: domain/, service/, postgres/, httpapi/, events/, optional worker/ (plus a README)
internal/platform/   shared technical packages, no business logic
internal/integrations/  third-party adapters behind ports declared by features
internal/bootstrap/  composition root: one wire_<feature>.go each; only cmd/ imports it
internal/gen/        generated code, never edited (make gen)
internal/archtest/   tests that enforce the architecture; internal/testutil/ test database helpers
docs/  scripts/ (shell)  tools/ (Go dev programs: feature scaffolder, rename, docs check)
sqlc.yaml  Makefile  Dockerfile  compose.yaml  tools.mod  lefthook.yml   build and tooling config at the root
```

## Feature shape: rules, use cases and plumbing in separate folders

Every feature is one folder under `internal/`, and the folder holds only sub-packages: no Go files sit directly in it. Each sub-package has one job, named for it ([ADR 0017](decisions/0017-domain-and-service-packages.md), which refines [ADR 0015](decisions/0015-business-code-at-feature-root.md)).

```
internal/<m>/
  README.md        what the feature is, its language, who it talks to
  domain/          the rules: entity, value objects, error codes, the Repository interface (pure: no I/O, no clock)
  service/         the use cases: Service and one file per use case, plus ports.go
  postgres/        implements domain.Repository over Postgres; the only importer of internal/gen/db/<m>
  httpapi/         the HTTP handlers (handler.go is the Handler type; one file per resource); the only importer of internal/gen/api
  events/          public, versioned event contract (the only thing other features may import)
  worker/          (optional) job workers and event subscribers; they call the service
```

Call sites read `domain.Note`, `domain.NewNote`, `service.Service`, `service.NewService`. Bootstrap imports the packages with short aliases (`notessvc`, `notespg`, `noteshttp`).

### Where do I write what?

| I want to... | Write it in |
| --- | --- |
| change the API contract | `api/*.yaml`, then `make gen` |
| add a business rule | `internal/<m>/domain/<entity>.go` (a method on the entity) |
| add a use case (a sequence of steps) | `internal/<m>/service/<usecase>.go`, one file each |
| change SQL, saving or locking | `internal/<m>/postgres/` and its `.sql` file |
| map JSON/HTTP to a use case | `internal/<m>/httpapi/` |
| call a third party | a port in `internal/<m>/service/ports.go`, the adapter in `internal/integrations/<p>` |
| read another feature's data | a port in `internal/<m>/service/ports.go`, wired in bootstrap |
| background work | the use case in `internal/<m>/service`, the registration in `internal/<m>/worker` |

A quick way to decide: if the code is a **rule**, it belongs in the entity. If it is a sequence of **steps**, it belongs in a use-case file. **SQL** goes in `postgres/`, and **JSON or HTTP** goes in `httpapi/`. In everyday terms, `domain/` holds what is true, `service/` holds what happens, and `postgres/` is the store.

```mermaid
flowchart LR
    Client --> httpx["platform/httpx<br/>middleware, errors"]
    httpx --> http["<m>/httpapi<br/>map DTO to input"]
    http --> uc["<m>/service<br/>use cases"]
    uc --> ent["<m>/domain<br/>rules"]
    uc -- "domain.Repository" --> pgpkg["<m>/postgres<br/>Postgres"]
    pgpkg -. implements .-> ent
    pgpkg --> db[(Postgres)]
    uc -. port .-> integ["integrations/*<br/>third parties"]
    pgpkg -- "same transaction" --> outbox[(River jobs = outbox)]
    outbox --> worker["<m>/worker<br/>jobs, subscribers"]
    worker --> uc
```

Three kinds of types never mix: database rows (`postgres`), the entity (`domain`) and API types (`httpapi`). Dependencies point inward, toward `domain`: `service`, `postgres`, `httpapi` and `worker` import it, never the other way round, and `postgres` never imports `service`.

### HTTP handlers

Each feature's handlers live in `internal/<m>/httpapi/` and only map JSON to and from use cases; failures are returned as `*errs.Error`, never written by the handler. `internal/bootstrap/app.go` combines every feature's handlers into the one generated `api.StrictServerInterface` (a missing operation is a compile error) and mounts it under `/v1/` with the middleware chain from `platform/httpx`. `handler.go` holds only the `Handler` type, its constructor and shared helpers; the operations live in one file per resource (`notes.go`; `identity` has `accounts.go`, `sessions.go` and `passwords.go`). A growing feature adds a resource file, never another package.

### Rules the build enforces

`internal/archtest` fails the build on a wrong import and prints how to fix it. It checks that:

- `domain` imports only the standard library, `errs`, `ids` and its own `events`: no clock, no database, no HTTP, no third-party library;
- `service` imports no `net/http`, SQL or generated code, and not its own `postgres`, `httpapi` or `worker`;
- `postgres` may import `domain` but never `service`, so storage cannot call a use case; it is the only importer of `internal/gen/db/<m>`, and `httpapi` the only importer of `internal/gen/api`;
- `postgres` and `httpapi` never import each other, `worker` or an integration, and no feature imports another's code except its `events`;
- a feature folder holds only the sub-packages `domain`, `service`, `postgres`, `httpapi`, `events` and `worker`, and always has `domain`, `service` and `httpapi`;
- `platform` never imports a feature; only `cmd/` imports `bootstrap`;
- nobody writes a `Repository` fake by hand (or a fake of a port another feature satisfies), or changes an entity from outside `domain` (assigning its fields, overwriting it with `*p = ...`, or building it with a struct literal instead of `New<Entity>`).

What imports cannot see (for example business rules creeping into `httpapi` or SQL) is covered by the `architecture-reviewer` agent.

### Growing

A feature that passes 3,000 non-test Go lines is a candidate for splitting into sub-features (`billing/invoices`, `billing/subscriptions`), each with the same shape; split when it holds distinct aggregates, not for size alone (ADR 0014). Extend the architecture rules to nested features when that first happens. Features talk only through events and small consumer-side interfaces, so one can later be extracted into its own service (recipe in `docs/extending.md`). Each feature has one `internal/bootstrap/wire_<m>.go`. If reads and writes genuinely diverge, add a read model inside that feature (also in `docs/extending.md`); there is no CQRS bus. For complex logic inside a feature (value objects, aggregates with children, policies), see [modelling.md](modelling.md).

## Features working together

One principle covers every case: **a feature imports another feature only through its `events` package.** Otherwise it declares a small interface (a *port*) in its own `internal/<m>/service/ports.go` for what it needs, and `internal/bootstrap` plugs the other feature in. The build enforces this; this section says what to do instead.

| Situation | Do | Don't |
| --- | --- | --- |
| Use another feature's logic or data during a request | A port in the consumer's `ports.go`, using only the consumer's own or standard-library types. Bootstrap passes in the provider's `*Service` when it already matches, otherwise a small adapter in `internal/bootstrap/adapters.go`. | Import the provider; move the logic into `platform` |
| React to something that happened elsewhere | Subscribe to the provider's versioned event in the consumer's `worker/`. The handler must be safe to run twice and calls a use case. | Have the provider call the consumer |
| Two features' data must change together | Events: let it settle shortly after, and add a compensating use case for failures. If it truly must be one transaction, the two belong to one feature (merge them, or make them sub-features of one, ADR 0014). | Pass a `pgx.Tx` through a port or hide it in `ctx` |
| Show data from several features together | A batch port `Xs(ctx, ids []ids.ID) (map[ids.ID]X, error)` (one call, not one per row), or a read model fed by events (see `docs/extending.md`) | A SQL join on another feature's tables |
| The same pure helper is needed in two places | No business meaning: `platform`, with a short ADR. A business rule: one feature owns it and the others use a port. A little duplication is fine. | `shared`, `common`, `utils` (the architecture test bans these names) |
| The same entity is needed (a user, say) | The owner keeps the entity; others keep the id plus their own small view type | Share the struct |
| A needs B and B needs A | One direction is a port (a direct call), the other an event; bootstrap builds the provider first | Setting fields after construction |
| Who is calling, and may they? | Caller identity comes from `authctx.Principal`; feature-specific permissions are entity methods in the owning feature, reached through a port | Re-implementing another feature's rules |

### The four patterns in code

A port, declared by the consumer, using only its own and standard-library types:

```go
// internal/notes/service/ports.go
package notes

// Users answers questions about accounts. Another feature's Service satisfies it.
type Users interface {
	IsVerified(ctx context.Context, id ids.ID) (bool, error)
}
```

Wiring in bootstrap, passing the provider directly when its method already matches, or an adapter when the types differ:

```go
// internal/bootstrap/adapters.go
type notesUsers struct{ svc *identity.Service }

func (u notesUsers) IsVerified(ctx context.Context, id ids.ID) (bool, error) {
	acct, err := u.svc.Me(ctx, id)
	return acct.EmailVerified, err
}

// internal/bootstrap/wire_notes.go
svc := notessvc.NewService(notespg.New(d.pool, d.publisher), notesUsers{identitySvc}, d.clock)
```

A subscriber in the consumer's `worker/`, reacting to the provider's event and calling its own use case:

```go
// internal/notes/worker/worker.go
events.Subscribe(evReg, "notes.welcome", idevents.TypeUserRegistered, 1,
	func(ctx context.Context, _ events.Envelope, e idevents.UserRegisteredV1) error {
		return svc.CreateWelcomeNote(ctx, e.UserID) // idempotent: a repeated event changes nothing
	})
```

A batch port, so listing 50 notes asks for 50 owners in one call:

```go
type Authors interface {
	DisplayNames(ctx context.Context, ids []ids.ID) (map[ids.ID]string, error)
}
```

### Testing a port

A use case that depends on another feature is tested with that feature's **real** `Service` over the same test database (`testutil.NewDB`), exactly like the `Repository`. The architecture test rejects a hand-written fake of a port another feature satisfies; a port for a third party (a mailer, a hasher) can still be faked. The `/connect-features` skill walks through the steps.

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
