# Deploying

The template produces a plain OCI image (`make image`): a static binary on distroless, non-root (uid 65532), ~23 MB, with a built-in `HEALTHCHECK`. It runs anywhere that runs a container and has a PostgreSQL 18 database. No platform-specific files are included.

## Database roles (one-time, per database)

Roles are cluster-wide, so they are created outside migrations (locally: `deploy/postgres/init-roles.sql`). On a managed database run as an admin:

```sql
CREATE ROLE app_owner LOGIN PASSWORD '…';   -- owns objects, used only by `app migrate`
CREATE ROLE app       LOGIN PASSWORD '…';   -- runtime, DML only
ALTER DATABASE <db> OWNER TO app_owner;
CREATE SCHEMA app AUTHORIZATION app_owner;
REVOKE ALL ON SCHEMA public FROM PUBLIC;
REVOKE TEMPORARY ON DATABASE <db> FROM PUBLIC;
ALTER ROLE app_owner SET search_path = app;
ALTER ROLE app       SET search_path = app;
ALTER ROLE app SET statement_timeout = '10s';
ALTER ROLE app SET lock_timeout = '5s';
ALTER ROLE app SET idle_in_transaction_session_timeout = '30s';
ALTER ROLE app SET transaction_timeout = '60s';
```

Use SCRAM passwords and TLS (`sslmode=require` or stricter); production rejects `sslmode=disable`.

## Configuration

Environment variables, documented in `.env.example`. Secrets can be mounted as files with `<NAME>_FILE`. Important ones: `JOB_WORKERS`, `SMTP_ADDR`/`SMTP_FROM`/`SMTP_REQUIRE_TLS` (required in production for email), `DATABASE_URL`, `DATABASE_DIRECT_URL` (session mode, for workers and migrations), `MIGRATE_DATABASE_URL` (schema owner), `APP_ROLE`, `SHUTDOWN_GRACE`, `DRAIN_DELAY`, `TRUSTED_PROXY_HEADER`.

## First account

With invite-only signup (default) nobody can register until an operator acts. On the server:
`app admin create-user you@example.com` (password on stdin) or `app admin invite friend@example.com` (prints a single-use code). `app admin revoke-sessions <email>` signs an account out everywhere.

## Rollout

1. Run `app migrate` as a separate step with `MIGRATE_DATABASE_URL` (release command, one-off job, or pre-start), **before** the new version starts. Migrations are forward-only; keep each deploy compatible with the previous schema (expand/contract).
2. Start instances. `/readyz` stays unready until the database is reachable and migrations are current.
3. Probes: liveness `/livez`, readiness `/readyz`. On SIGTERM the instance turns unready, keeps serving for `DRAIN_DELAY`, then stops within `SHUTDOWN_GRACE`. Set the platform's termination grace period above `SHUTDOWN_GRACE`.

## Notes per platform

- **VM / Docker:** run the image with `--restart unless-stopped`; put a TLS-terminating proxy in front and set `TRUSTED_PROXY_HEADER`.
- **PaaS (Fly, Railway, Render, …):** use the migrate command as the release/pre-deploy command; one small always-on instance is enough.
- **Cloud Run / scale-to-zero:** background workers (River) need CPU always allocated and at least one instance; run migrations as a Cloud Run job. A pooler is fine for the API role but not for workers. Run the API and worker roles as separate services and size each with `DB_MAX_CONNS` (see [data.md](data.md#connections)). If `DATABASE_URL` points at a transaction-mode pooler, add `default_query_exec_mode=exec` to it (see the same section).
