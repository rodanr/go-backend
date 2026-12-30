---
paths:
  - "internal/features/*/domain/**"
---

# Domain package rules (`internal/<m>/domain`)

The rules of a feature: the entity and its methods, value objects, error codes, and the `Repository` interface with the plain data types its methods use. It is pure: no I/O, no clock, no database, no HTTP. Use cases live in `internal/<m>/service`; storage in `internal/<m>/postgres`; HTTP in `internal/<m>/httpapi` (ADR 0017). The flow is httpapi -> service -> domain <- postgres.

**Where do I write what?** A business rule is a method on the entity (`<entity>.go`). A use case, meaning a sequence of steps, is a file in `<m>/service`. SQL, saving and locking belong to `postgres/`; JSON and HTTP mapping to `httpapi/`.

- Imports (the architecture test fails otherwise): the standard library, `platform/errs`, `platform/ids` and your own `events`. Nothing else: no `clock`, `jobs`, `ratelimit`, `pg`, `httpx`, no `net/http`, no third-party library, generated code, `integrations/*`, `bootstrap`, your own `service`/`postgres`/`httpapi`, or another feature.
- **Entity** (`<entity>.go`): a plain struct with exported fields so `postgres/` can load and save it. The constructor (`New<Entity>`) validates and returns `*errs.Error`; methods (`Edit`, `Archive`) enforce rules and take the actor and the time as parameters. Never call `time.Now`.
- Outside this package and `postgres/mapping.go`, never assign an entity's fields, overwrite it (`*p = ...`) or build it with a struct literal; go through `New<Entity>` and its methods (architecture test). Add a method if none fits.
- Permission rules ("only the owner may archive") are entity methods taking the actor, never SQL or `httpapi` code.
- **Repository interface** lives in `repository.go`, with the plain data types its methods use (`ListParams`, token hashes, cleanup cutoffs). This package owns it so `postgres/` can implement it without importing `service/` (a deliberate exception to "interfaces belong to the consumer", ADR 0017). Tests use the real `postgres.New(testutil.NewDB(t), ...)`; a hand-written fake of it fails the architecture test.
- Error codes (`errors.go`) are `"<feature>.<reason>"` constants (for example `notes.archived`); document each in `docs/api.md`. Never rename a published code.
- Patterns for complex logic (value objects, aggregates with unexported child collections, domain services, policies): `docs/modelling.md` (ADR 0016).
- One file carries the package comment (`// Package domain ...`); describe the feature's folders in `<m>/README.md`, not in a `doc.go`.
- No goroutines, no SQL, no I/O. Domain tests are pure table-driven tests (package `domain_test`, no Docker, `t.Parallel()`).
