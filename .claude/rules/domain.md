---
paths:
  - "internal/*/domain/**"
---

# Domain package rules (`internal/<m>/domain`)

This package is the core of a feature: the entity (business rules), value types, domain errors and the `Repository` interface. Use cases live in `internal/<m>/service`. A feature folder holds only sub-packages, so there are no Go files directly in `internal/<m>`. The flow is handler -> service -> domain rules <- repository.

**Where do I write what?** A business rule is a method on the entity (`<entity>.go`). A use case, meaning a sequence of steps, is a file in `<m>/service`. SQL, saving and locking belong to `repository/`. JSON and HTTP mapping belong to `handler/`.

- Imports: the standard library, `platform/errs`, `platform/ids` and your own `events`. Nothing else: no `clock`, `jobs`, `ratelimit`, `pg`, `httpx`, no `net/http`, generated code, `integrations/*`, `bootstrap`, your own `service`/`repository`/`handler`, or another feature. The architecture test fails otherwise.
- **Entity** (`<entity>.go`): a plain struct with exported fields so the repository can load and save it. The constructor (`New…`) validates and returns `*errs.Error`; methods (`Edit`, `Archive`) enforce rules and take the actor and the time as parameters. Never call `time.Now`. Outside the entity file and `repository/mapping.go`, never assign its fields (architecture test).
- Permission rules ("only the owner may archive") are entity methods taking the actor, never SQL or handler code.
- **Repository interface** lives in `repository.go`, with the plain data types its methods use (`ListParams`, token hashes, cleanup cutoffs). This package owns it: the domain defines what it needs from storage. `<m>/repository` implements it, `<m>/service` consumes it. Tests use the real `repository.New(testutil.NewDB(t), ...)`; a hand-written fake of it fails the architecture test.
- Error codes (`errors.go`) are `"<feature>.<reason>"` constants (for example `notes.archived`); document each in `docs/api.md`. Never rename a published code.
- One file carries the package comment (`// Package domain ...`); describe the feature's folders in `<m>/README.md`, not in a `doc.go`.
- No goroutines, no SQL, no I/O.
- Domain tests are pure table-driven tests (package `domain_test`, no Docker, `t.Parallel()`).
