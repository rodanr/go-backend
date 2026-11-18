---
paths:
  - "internal/*/*.go"
---

# Feature package rules (`internal/<m>`: entity and service)

This package holds the entity (business rules) and the service (use cases). It is the middle of handler -> service -> entity rules -> repository.

**Where do I write what?** A business rule is a method on the entity (`<entity>.go`). A use case, meaning a sequence of steps, is one file with one `Service` method (`create.go`). SQL, saving and locking belong to `repository/`. JSON and HTTP mapping belong to `handler/`.

- Imports: standard library, `platform/*` except `pg` and `httpx`, and your own `events`. Never `net/http`, generated code, `integrations/*`, `bootstrap`, your own `repository`/`handler`, or another feature (only its `events`). The architecture test fails otherwise.
- **Entity** (`<entity>.go`): a plain struct with exported fields so the repository can load and save it. The constructor (`New…`) validates and returns `*errs.Error`; methods (`Edit`, `Archive`) enforce rules and take the actor and the time as parameters. Never call `time.Now`. Outside the entity file and `repository/mapping.go`, never assign its fields (architecture test).
- Permission rules ("only the owner may archive") are entity methods taking the actor, never SQL or handler code.
- **Service** (`service.go` + one file per use case): orchestrates. Read the clock (`s.clock.Now()`) and ids (`ids.New()`), call entity methods, return the events that happened, and let the repository save and publish them. It does not decide business meaning: if you write an `if` about it, move it to the entity.
- **Repository interface** is declared in `service.go` (the consumer defines it). Tests use the real `repository.New(testutil.NewDB(t), ...)`; a hand-written fake of it fails the architecture test.
- Use cases are `Verb(ctx, actor, [id], [VerbInput])`; inputs are plain structs named `<Verb>Input`. Do not use `Cmd`/`Query`/`View` names: this is not CQRS.
- Third parties (email, payments, parsers) are reached through a small interface in `ports.go`, declared here because this package consumes it. Reading another feature's data works the same way: declare the interface here, bootstrap wires the other feature's `Service` into it.
- Error codes are `"<feature>.<reason>"` constants (for example `notes.archived`); document each in `docs/api.md`. Never rename a published code.
- No goroutines, no SQL. Side effects after commit are events or jobs.
- Entity tests are pure table-driven tests (no Docker, `t.Parallel()`); service tests run in package `<m>_test` against real Postgres.
