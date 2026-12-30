---
paths:
  - "internal/features/*/adapters/postgres/**"
---

# Postgres adapter rules (`internal/features/<m>/adapters/postgres`)

The outbound storage adapter: it implements the feature's consumer-side persistence interfaces declared in `app/command/` (implicitly via `domain/` types) and `app/query/` (for read DTOs) over PostgreSQL. It imports `domain/` and `app/query/`, never `app/`, `app/command/`, `adapters/httpapi`, or `adapters/worker` (ADR 0025).

- This is the only package that imports `internal/gen/db/<m>`. `pgtype` appears only in `mapping.go`, the only place database rows and domain aggregates/DTOs meet (mechanical, no rules, no validation: rows are trusted).
- `Repository` is concrete and joins any active transaction in `ctx` via `internal/infra/postgres.QuerierFromContext(ctx, r.db)`.
- Transaction orchestration and outbox publishing happen in `app/command/` via `platform/tx.Manager.WithinTx` and `platform/events.Publisher`. `GetForUpdate` locks rows with `SELECT … FOR NO KEY UPDATE` and must be called inside an active transaction (`WithinTx`).
- Map database errors to domain errors here: unique violations by constraint name (`infra/postgres.UniqueViolation`), foreign keys with `infra/postgres.ForeignKeyViolation` (PostgreSQL 18 raises 23001 for RESTRICT). No business rules. Never import `app/` or `app/command/` or call a use case from here (`archtest`).
- Queries: `GetXForUpdate`, `ListX`, `CreateX`, `UpdateX`, in `adapters/postgres/<m>.sql` (keep the file name: sqlc names its output after it). `UPDATE`/`DELETE` always have a `WHERE`; `*ForUpdate` uses `FOR NO KEY UPDATE`. Avoid PostgreSQL-18-only syntax that sqlc cannot parse yet (virtual generated columns, `RETURNING OLD/NEW`).
- Read queries project directly to `query.*View` DTOs (never loading credentials like `password_hash` or hydrating write aggregates).
- UUIDs are generated in Go (`ids.New()`); never rely on a database default for the primary key you need to publish in an event.
- Test every method against real Postgres (`testutil.NewDB(t)`).
