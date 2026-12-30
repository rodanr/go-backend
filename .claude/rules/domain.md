---
paths:
  - "internal/features/*/domain/**"
---

# Domain package rules (`internal/features/<m>/domain`)

The pure business rules of a feature: encapsulated aggregates, value objects, domain events, and error codes. No I/O, no clock, no database, no HTTP. Use cases and consumer-side interfaces live in `app/{command,query}/` (grouped in `app/app.go`); inbound entry points in `ports/{httpapi,worker}/`; persistence in `adapters/postgres/` (ADR 0025).

**Where do I write what?** A business rule is a method on the aggregate (`<entity>.go`). A write orchestration is a file in `app/command/`; a read projection in `app/query/`. SQL, saving and locking belong to `adapters/postgres/`; JSON and HTTP mapping to `ports/httpapi/`.

- **Imports (enforced by `archtest`):** the standard library (no `os`, `database/sql`, `net`, `net/http`, `unsafe`), `platform/errs`, and `platform/ids`. Nothing else: no `clock`, `jobs`, `ratelimit`, `httpx`, third-party libraries, generated code, `internal/infra/*`, `bootstrap`, your own `ports`/`app`/`adapters`, or another feature.
- **Aggregate** (`<entity>.go`): unexported state fields with getters so state changes happen exclusively through domain methods (enforced by `archtest`). `New<Entity>` validates and returns `*errs.Error`; `Rehydrate<Entity>(<Entity>Snapshot)` mechanically rebuilds trusted rows from `adapters/postgres/mapping.go`. Behavior methods (`Edit`, `Archive`) enforce invariants, take the actor and `time.Time` as parameters, and record internal domain events drained via `PullEvents()`. Never call `time.Now`.
- Outside `domain/`, never build an aggregate with a struct literal (`&domain.Note{}`), overwrite it (`*p = ...`), or mutate protected fields (`archtest` fails the build).
- Permission rules ("only the owner may archive") are aggregate methods taking the actor, never SQL or `ports/httpapi` code.
- **Outbound persistence interfaces** live in `ports/outbound.go`, not in `domain/`.
- Error codes (`errors.go`) are `"<feature>.<reason>"` constants (for example `notes.archived`); document each in `docs/api.md`. Never rename a published code.
- Patterns for complex logic (value objects, aggregates with unexported child collections, domain services, policies): `docs/modelling.md` (ADR 0016).
- One file carries the package comment (`// Package domain ...`); describe the feature's folders in `internal/features/<m>/README.md`, not in a `doc.go`.
- No goroutines, no SQL, no I/O. Domain tests are pure table-driven tests (package `domain_test`, no Docker, `t.Parallel()`).
