# Data conventions

PostgreSQL 18, schema `app`, accessed by two roles: `app_owner` (owns objects, runs migrations) and `app` (runtime, DML only through default privileges). A read-only `app_ro` exists locally for tooling.

## Schema rules

- Primary keys: `uuid`, generated in Go (`ids.New()`, UUIDv7). `DEFAULT uuidv7()` is only a safety net.
- Time: `timestamptz`. `created_at`/`updated_at` default to `now()`; `updated_at` is set in the UPDATE statement, never by triggers.
- `version bigint NOT NULL DEFAULT 1` on entities, incremented on every update; it backs `ETag` / `If-Match`.
- Enumerations: `text` with a named `CHECK`, not Postgres enums. Emails: `text`, normalised to lower case in Go, with `CHECK (email = lower(email))`.
- Name every constraint and index explicitly: `<table>_<cols>_{pkey,key,idx,fkey,check}`. The `adapters/postgres` package maps violations by constraint name (`infra/postgres.UniqueViolation`), never by message text. Index every foreign key. `COMMENT ON TABLE` for each table.
- **The audit log is append-only for the runtime role**: no `UPDATE`, `DELETE` or `TRUNCATE`. Retention goes through `purge_audit_log(batch)`, a `SECURITY DEFINER` function owned by the schema owner with a fixed one-year cutoff: the application can call it but cannot choose what it deletes.
- `rate_limits` is `UNLOGGED` (counters are minute-long and worthless after a crash) with a low fill factor, because every request rewrites a row.
- No soft delete. Foreign keys inside a feature cascade for owned children; across features reference only `app.users`, with NO ACTION. PostgreSQL 18 reports a violated RESTRICT as SQLSTATE 23001; `infra/postgres.ForeignKeyViolation` accepts both 23001 and 23503.
- Avoid until sqlc supports them: virtual generated columns and `RETURNING OLD/NEW`.

## Connections

- River's LISTEN needs a session-mode connection, so it cannot sit behind a transaction-mode pooler (PgBouncer, Supabase/Neon pooler). `DATABASE_DIRECT_URL` (worker/all roles and migrations) must be session mode; `DATABASE_URL` may point at a pooler for the API role.
- Pool size is `DB_MAX_CONNS` (default 10), the only place it is set: `pool_max_conns` in a URL is rejected at startup. Connections live for one hour (`infra/postgres.DefaultPoolOptions`).
- Job workers run their business code on this same pool, so with `APP_ROLE=all` or `worker`, `DB_MAX_CONNS` must exceed `JOB_WORKERS + 1` (startup fails otherwise). In production run `APP_ROLE=api` and `APP_ROLE=worker` as separate processes so a burst of jobs cannot starve HTTP requests.
- Budget: the sum over instances of `DB_MAX_CONNS`, plus River's own pool when `DATABASE_DIRECT_URL` differs (`JOB_WORKERS + 2` per worker process), plus a few for migrations and admin, must stay under half of `max_connections`.
- **Transaction-mode poolers** (PgBouncer, Supavisor, the Neon pooler): pgx caches prepared statements by default, which fails behind a pooler that does not track them (`prepared statement ... already exists` / `does not exist`). Append `default_query_exec_mode=exec` to `DATABASE_URL` (pgx v5.13 also accepts `simple_protocol`, `describe_exec`, `cache_describe` and `cache_statement`). It is not needed on PgBouncer 1.21+ with `max_prepared_statements` set, and never on `DATABASE_DIRECT_URL`, which must be a direct session-mode connection. Check this against the pgx version in `go.mod` when upgrading.
- Timeouts are set on the role (`ALTER ROLE app SET statement_timeout = '10s'`, lock timeout 5s, idle-in-transaction 30s, transaction timeout 60s), not as connection parameters, because poolers drop startup parameters. Long jobs use `SET LOCAL`.
- Isolation is READ COMMITTED. Correctness comes from row locks (`FOR NO KEY UPDATE`), not from SERIALIZABLE.

## Migrations

Forward-only, immutable once merged, applied by `app migrate` as `app_owner` (goose advisory lock serialises concurrent runners). Safe patterns are in `.claude/rules/migrations.md`. Create one with `make migration name=<change>`.
