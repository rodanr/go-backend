---
paths:
  - "internal/*/*.go"
---

# Feature root rules (`internal/<m>`)

Business code lives here: the entity and its rules, errors, the `Repository` interface, the `Service` and one file per use case, and ports. Plumbing sits in `<m>/postgres` and `<m>/httpapi` (ADR 0015). The flow is httpapi -> use case -> entity rules <- postgres (the `Repository` interface is declared here).

**Where do I write what?** A business rule is a method on the entity (`<entity>.go`). A use case, meaning a sequence of steps, is its own file named by verb (`create.go`, `login.go`). SQL, saving and locking belong to `postgres/`; JSON and HTTP mapping to `httpapi/`. Needing another feature? Read "Features working together" in `docs/architecture.md`.

## Imports (the architecture test fails otherwise)

- Use cases and other files: the standard library, `platform/*` except `pg` and `httpx`, your own `events`, and other features' `events` only. Never `net/http`, generated code, `integrations/*`, `bootstrap`, your own `postgres`/`httpapi`/`worker`, or another feature's other packages.
- **A file with no `Service` method** (entities, value objects, `errors.go`, `repository.go`, `ports.go`) is held to a stricter rule: the standard library, `platform/errs`, `platform/ids` and your own `events` only. No `clock`, `jobs`, `ratelimit`, `pg`, `httpx`, nothing third-party. Only use case files (the ones with `Service` methods) may import more.

## Entity (`<entity>.go`)

- A plain struct with exported fields so `postgres/` can load and save it. The constructor (`New<Entity>`) validates and returns `*errs.Error`; methods (`Edit`, `Archive`) enforce rules and take the actor and the time as parameters. Never call `time.Now`.
- Outside the entity file and `postgres/mapping.go`, never assign its fields, overwrite it (`*p = ...`) or build it with a struct literal; always go through `New<Entity>` and its methods (architecture test). Add a method if none fits. An entity file holds no use cases (no `Service` method).
- Permission rules ("only the owner may archive") are entity methods taking the actor, never SQL or `httpapi` code.
- Error codes (`errors.go`) are `"<feature>.<reason>"` constants (for example `notes.archived`); document each in `docs/api.md`. Never rename a published code.
- The entity tests are pure table-driven tests (package `<m>_test`, no Docker, `t.Parallel()`).
- Patterns for complex logic (value objects, aggregates with children with unexported child collections, domain services, policies): `docs/modelling.md` (ADR 0016).

## Service and use cases

- `service.go` has `Service`, `Config` and `NewService`; one file per use case. They orchestrate: read the clock (`s.clock.Now()`) and ids (`ids.New()`), call entity methods, return the events that happened, and let the repository save and publish them. An `if` about business meaning belongs in the entity.
- Storage is reached only through the `Repository` interface in `repository.go` (with the plain data types its methods use). Tests use the real `postgres.New(testutil.NewDB(t), ...)`; a hand-written fake of it fails the architecture test.
- Use cases are `Verb(ctx, actor, [id], [VerbInput])`; inputs are plain structs named `<Verb>Input`. Do not use `Cmd`/`Query`/`View` names: this is not CQRS.
- Third parties (email, payments, parsers) are reached through a small interface in `ports.go`, declared here because this package consumes it. Reading another feature's data works the same way: declare the interface here, bootstrap wires the other feature's `*Service` (or a small adapter in `internal/bootstrap/adapters.go`) into it. The patterns are in "Features working together" in `docs/architecture.md`.
- What a background job or event subscriber does is a use case (`Cleanup`, `RecordAudit`); registering the workers and subscribers lives in `<m>/worker` (ADR 0013), which this package never imports. The `Args` of a job that a use case enqueues itself stay here. Job kinds, subscriber names and event names never change: queued rows depend on them.
- No goroutines, no SQL. Side effects after commit are events or jobs.
- Use case tests are in package `<m>_test` and run against real Postgres.
