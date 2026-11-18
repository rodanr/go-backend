# Data conventions

PostgreSQL 18, schema `app`, accessed by two roles: `app_owner` (owns objects, runs migrations) and `app` (runtime, DML only through default privileges). A read-only `app_ro` exists locally for tooling.

## Schema rules

- Primary keys: `uuid`, generated in Go (`ids.New()`, UUIDv7). `DEFAULT uuidv7()` is only a safety net.
- Time: `timestamptz`. `created_at`/`updated_at` default to `now()`; `updated_at` is set in the UPDATE statement, never by triggers.
- `version bigint NOT NULL DEFAULT 1` on entities, incremented on every update; it backs `ETag` / `If-Match`.
- Enumerations: `text` with a named `CHECK`, not Postgres enums. Emails: `text`, normalised to lower case in Go, with `CHECK (email = lower(email))`.
- Name every constraint and index explicitly: `<table>_<cols>_{pkey,key,idx,fkey,check}`. The repository maps violations by constraint name (`pg.UniqueViolation`), never by message text. Index every foreign key. `COMMENT ON TABLE` for each table.
- No soft delete. Foreign keys inside a module cascade for owned children; across modules reference only `app.users`, with NO ACTION. PostgreSQL 18 reports a violated RESTRICT as SQLSTATE 23001; `pg.ForeignKeyViolation` accepts both 23001 and 23503.
- Avoid until sqlc supports them: virtual generated columns and `RETURNING OLD/NEW`.

## Connections

- River's LISTEN needs a session-mode connection, so it cannot sit behind a transaction-mode pooler (PgBouncer, Supabase/Neon pooler). `DATABASE_DIRECT_URL` (worker/all roles and migrations) must be session mode; `DATABASE_URL` may point at a pooler for the API role.
- Default pool: 10 connections (`pg.DefaultPoolOptions`), lifetime one hour. Budget: sum over instances of pool size (+1 for River's listener) plus a few for migrations and admin must stay under half of `max_connections`.
- Timeouts are set on the role (`ALTER ROLE app SET statement_timeout = '10s'`, lock timeout 5s, idle-in-transaction 30s, transaction timeout 60s), not as connection parameters, because poolers drop startup parameters. Long jobs use `SET LOCAL`.
- Isolation is READ COMMITTED. Correctness comes from row locks (`FOR NO KEY UPDATE`), not from SERIALIZABLE.

## Migrations

Forward-only, immutable once merged, applied by `app migrate` as `app_owner` (goose advisory lock serialises concurrent runners). Safe patterns are in `.claude/rules/migrations.md`. Create one with `make migration name=<change>`.
