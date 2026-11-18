---
paths:
  - "internal/*/postgres/**"
---

# Postgres adapter rules (`internal/<m>/postgres`)

- This is the only package that imports `internal/gen/db/<m>`. `pgtype` appears only in `mapping.go`.
- `Store` is concrete (no interface) and has `WithTx(tx)` so it can join a caller's transaction.
- `Update(ctx, id, fn)` opens a transaction (or joins one), locks with `SELECT … FOR NO KEY UPDATE`, rehydrates, runs the PURE closure, saves, publishes the aggregate's events, commits. The closure must not do I/O or read the clock: it may run again after a deadlock retry.
- `Create` and `Save` also publish the aggregate's events in the same transaction. Events must never be skipped.
- Map database errors to domain errors here: unique violations by constraint name (`pg.UniqueViolation`), foreign keys with `pg.ForeignKeyViolation` (PostgreSQL 18 raises 23001 for RESTRICT). No rule logic.
- Queries: `GetXForUpdate`, `ListX`, `CreateX`. `UPDATE`/`DELETE` always have a `WHERE`; `*ForUpdate` uses `FOR NO KEY UPDATE`. Avoid PostgreSQL-18-only syntax that sqlc cannot parse yet (virtual generated columns, `RETURNING OLD/NEW`).
- UUIDs are generated in Go (`ids.New()`); never rely on a database default for the primary key you need to publish in an event.
- Test every Store method against real Postgres.
