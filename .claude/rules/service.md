---
paths:
  - "internal/*/service/**"
---

# Service package rules (`internal/<m>/service`)

The use cases of a feature. It sits between the handler and the domain: handler -> service -> domain rules <- repository.

**Where do I write what?** One file per use case, named by verb (`create.go`, `login.go`). A rule about business meaning is an entity method in `internal/<m>/domain`, not an `if` here. SQL belongs to `repository/`, JSON and HTTP to `handler/`.

- Imports: the domain package `internal/<m>/domain`, your own `events`, `platform/*` except `pg` and `httpx`, and other features' `events`. Never `net/http`, generated code, `integrations/*`, `bootstrap`, your own `repository`/`handler`, or another feature's other packages. The architecture test fails otherwise.
- **Service** (`service.go` has `Service`, `Config` and `New`; one file per use case): orchestrates. Read the clock (`s.clock.Now()`) and ids (`ids.New()`), call entity methods, return the events that happened, and let the repository save and publish them. It does not decide business meaning: if you write an `if` about it, move it to the entity.
- Storage is reached only through `domain.Repository` (declared in `<m>/domain`). Never import `repository` or write SQL.
- Use cases are `Verb(ctx, actor, [id], [VerbInput])`; inputs are plain structs named `<Verb>Input`, declared next to the use case. Do not use `Cmd`/`Query`/`View` names: this is not CQRS.
- Third parties (email, payments, parsers) are reached through a small interface in `ports.go`, declared here because this package consumes it. Reading another feature's data works the same way: declare the interface here, bootstrap wires the other feature's `Service` into it.
- What a background job or event subscriber does is a service method (`Cleanup`, `RecordAudit`, `HandlePasswordReset`); registering the workers and subscribers lives in `<m>/worker` (ADR 0013), which the service never imports. The `Args` of a job that a use case enqueues itself (`PasswordResetArgs`) stays here. Outgoing mail helpers are in `notify.go`. Idempotent, and never change job kinds, subscriber names or event names: queued rows depend on them.
- `service.Service` repeats the package name; this is the one accepted exception to the no-stutter rule (ADR 0011). Bootstrap imports the package as `<m>svc`.
- No goroutines, no SQL. Side effects after commit are events or jobs.
- Service tests are in package `service_test` and run against real Postgres (`repository.New(testutil.NewDB(t), ...)`).
