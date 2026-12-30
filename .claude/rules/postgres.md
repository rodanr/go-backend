---
paths:
  - "internal/features/*/adapters/postgres/**"
---

# Postgres rules (`internal/<m>/postgres`)

The storage layer: it implements the feature's `Repository` interface (declared in `internal/<m>/domain/repository.go`) over Postgres. It imports `domain`, never `service`.

- This is the only package that imports `internal/gen/db/<m>`. `pgtype` appears only in `mapping.go`, the only place rows and the entity meet (mechanical, no rules, no validation: rows are trusted).
- `Repository` is concrete; the interface it satisfies lives in `domain` (`var _ domain.Repository = (*Repository)(nil)`). `WithTx(tx)` is on the concrete type so it can join a caller's transaction; a `pg.Runner` chooses between joining and starting a deadlock-retried transaction.
- `Update(ctx, id, fn)` opens a transaction (or joins one), locks with `SELECT … FOR NO KEY UPDATE`, maps the row, runs the PURE closure, saves, publishes the events the closure returned, commits. The closure must not do I/O or read the clock: it may run again after a deadlock retry.
- `Create` also publishes its events in the same transaction. Events must never be skipped; an unmapped event type fails the write (`toEnvelope`).
- Map database errors to domain errors here: unique violations by constraint name (`pg.UniqueViolation`), foreign keys with `pg.ForeignKeyViolation` (PostgreSQL 18 raises 23001 for RESTRICT). No rule logic. Never import `service` or call a use case from here (architecture test).
- Queries: `GetXForUpdate`, `ListX`, `CreateX`, in `<m>/postgres/<m>.sql` (keep the file name: sqlc names its output after it). `UPDATE`/`DELETE` always have a `WHERE`; `*ForUpdate` uses `FOR NO KEY UPDATE`. Avoid PostgreSQL-18-only syntax that sqlc cannot parse yet (virtual generated columns, `RETURNING OLD/NEW`).
- UUIDs are generated in Go (`ids.New()`); never rely on a database default for the primary key you need to publish in an event.
- Test every method against real Postgres.
