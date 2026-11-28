---
paths:
  - "internal/*/service/**"
---

# Service package rules (`internal/<m>/service`)

The use cases of a feature. It sits between `httpapi`/`worker` and the domain: httpapi -> service -> domain rules <- postgres (ADR 0017).

**Where do I write what?** One file per use case, named by verb (`create.go`, `login.go`). A rule about business meaning is an entity method in `internal/<m>/domain`, not an `if` here. SQL belongs to `postgres/`, JSON and HTTP to `httpapi/`. Needing another feature? Read "Features working together" in `docs/architecture.md`.

- Imports (the architecture test fails otherwise): `internal/<m>/domain`, your own `events`, `platform/*` except `pg` and `httpx`, and other features' `events`. Never `net/http`, generated code, `integrations/*`, `bootstrap`, your own `postgres`/`httpapi`/`worker`, or another feature's other packages.
- `service.go` has `Service`, `Config` and `NewService`; one file per use case. They orchestrate: read the clock (`s.clock.Now()`) and ids (`ids.New()`), call entity methods, return the events that happened, and let the repository save and publish them. It does not decide business meaning: an `if` about it belongs in the entity.
- Storage is reached only through `domain.Repository`. Never import `postgres` or write SQL.
- Use cases are `Verb(ctx, actor, [id], [VerbInput])`; inputs are plain structs named `<Verb>Input`, declared next to the use case. Do not use `Cmd`/`Query`/`View` names: this is not CQRS.
- Third parties (email, payments, parsers) are reached through a small interface in `ports.go`, declared here because this package consumes it. Reading another feature's data works the same way: declare the interface here, bootstrap wires the other feature's `*service.Service` (or a small adapter in `internal/bootstrap/adapters.go`) into it. A port another feature satisfies is tested with that feature's real `Service`, never a fake (architecture test).
- What a background job or event subscriber does is a use case (`Cleanup`, `RecordAudit`); registering the workers and subscribers lives in `<m>/worker` (ADR 0013), which this package never imports. The `Args` of a job that a use case enqueues itself stay here. Job kinds, subscriber names and event names never change: queued rows depend on them.
- `service.Service` repeats the package name; this is the one accepted exception to the no-stutter rule (ADR 0011, 0017). Bootstrap imports the package as `<m>svc`.
- No goroutines, no SQL. Side effects after commit are events or jobs.
- Service tests are in package `service_test` and run against real Postgres (`postgres.New(testutil.NewDB(t), ...)`).
