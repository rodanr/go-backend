# Deploying

The template produces a plain OCI image (`make image`): a static binary on distroless, non-root (uid 65532), with a built-in `HEALTHCHECK`. It runs anywhere that runs a container and has a PostgreSQL database of the version pinned in `compose.yaml`. No platform-specific files are included.

## Database roles (one-time, per database)

Roles are cluster-wide, so they are created outside migrations (locally: `db/init-roles.sql`). On a managed database run as an admin:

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
ALTER ROLE app CONNECTION LIMIT 60;         -- see the connection budget in data.md; leave room for migrations and admin sessions
```

Use SCRAM passwords and TLS. In production every database URL must say `sslmode=require`, `verify-ca` or `verify-full` (`prefer`, `allow`, `disable` or no value are refused at startup); prefer `verify-full` with your provider's CA. The role settings apply to new connections only.

## Configuration

Environment variables, documented in `.env.example`. Secrets can be mounted as files with `<NAME>_FILE`.

- **`APP_ENV` is required** (`development` or `production`): it has no default, so a forgotten variable stops the process instead of running as development.
- Database: `DATABASE_URL` (runtime role; may be a transaction pooler), `DATABASE_DIRECT_URL` (session mode, for the job workers), `MIGRATE_DATABASE_URL` (schema owner, used only by `app migrate`, which needs just this and `APP_ENV`).
- Email: `SMTP_ADDR`, `SMTP_FROM` (a plain address), `SMTP_REQUIRE_TLS`: required in production for every process that runs workers. `PUBLIC_URL` (https in production) makes emails contain links to your client app (`<PUBLIC_URL>/verify-email?token=...`, `/reset-password?token=...`); without it they contain the bare token.
- Behind proxies: `TRUSTED_PROXY_HEADER` and `TRUSTED_PROXY_HOPS` (how many proxies append to it; a CDN in front of a load balancer is 2). Set them only if your edge overwrites that header and the app port is reachable only through it.
- Limits: `AUTH_RATE_LIMIT` (per IP per minute on `/v1/auth/`), `API_RATE_LIMIT` (per IP per minute on all of `/v1/`, default 600: size it above what a real client or a NAT of clients sends), `REQUEST_TIMEOUT` (at most 55s), `DB_MAX_CONNS`, `JOB_WORKERS`.
- `METRICS_ADDR` (optional): where `/metrics` is served, on a listener of its own; set `DEBUG_PPROF=true` alongside `METRICS_ADDR` to expose `/debug/pprof/*` on that internal listener only.
- Process: `APP_ROLE`, `HTTP_ADDR` (a worker-only process serves only `/livez` and `/readyz` there), `SHUTDOWN_GRACE`, `DRAIN_DELAY`, `LOG_LEVEL`, `SIGNUP_MODE`.
- HSTS is sent in production. The app speaks plain HTTP: terminate TLS in front of it.
- Keep the clocks of all instances in sync (NTP). Rate-limit windows, token expiry and lockouts use the instance clock; a skew of seconds is harmless, minutes is not.

## First account

With invite-only signup (default) nobody can register until an operator acts. On the server:
`app admin create-user you@example.com` (password on stdin) or `app admin invite friend@example.com` (prints a single-use code). `app admin revoke-sessions <email>` signs an account out everywhere, `app admin delete-account <email>` erases one.

## Rollout

1. Run `app migrate` as a separate step with `MIGRATE_DATABASE_URL` (release command, one-off job, or pre-start), **before** the new version starts. Migrations are forward-only; keep each deploy compatible with the previous schema (expand/contract).
2. Start instances. `/readyz` stays unready until the database is reachable and migrations are current.
3. Probes: liveness `/livez`, readiness `/readyz`, on `HTTP_ADDR`, for every role (a worker-only process serves just these two); the image `HEALTHCHECK` uses `/livez`. On SIGTERM the instance turns unready, keeps serving for `DRAIN_DELAY`, then stops HTTP first and the job workers last, sharing `SHUTDOWN_GRACE` between them. Set the platform's termination grace period above `SHUTDOWN_GRACE`.
4. Metrics: set `METRICS_ADDR` (for example `127.0.0.1:9090` or an internal interface) and scrape `/metrics`; it is a listener of its own and the public port never serves it. What it exposes: `http_requests_total` and `http_request_duration_seconds` (per route pattern), `db_pool_*`, `jobs{state}`, `jobs_queue{queue,state}`, `jobs_oldest_age_seconds{state}`, `jobs_discarded_last_hour`, `jobs_collector_up`, `process_uptime_seconds`. Suggested alerts: the 5xx share of `http_requests_total` above 1% for 5 minutes; `histogram_quantile(0.99, ...)` of the duration above your target; `jobs_oldest_age_seconds{state="available"}` above 120 (workers are not keeping up or are down); `jobs_discarded_last_hour` above 0 (an email or event will not be delivered); `jobs_collector_up` 0; `db_pool_empty_acquires_total` growing (the pool is too small); `/readyz` failing. ADR 0020.
5. Watch the logs for `job failed` (one line per failed attempt: `kind`, `attempt`, `will_retry`; no arguments) and alert on `will_retry=false`: that is an email or event that will not be delivered. Without a metrics endpoint (a recipe in [extending.md](extending.md)) these lines, the access log (`status`, `route`, `duration`) and `/readyz` are the signals.

## Runbooks

**A migration failed.** `app migrate` stops at the failing file and migrations run in one transaction each, so the database is at the last file that succeeded. Read the error, fix forward with a new migration (never edit a merged one), and run `app migrate` again. Do not start the new version until `/readyz` of an instance reports ready (it requires every embedded migration to be applied). The River file (`00003`) is one transaction: if it fails nothing of it is applied.

**Restore a backup.** Restore into a new database, run `app migrate` against it (a no-op when the backup is current), point `DATABASE_URL` and the others at it, and start the instances. Rehearse this before you need it: restore the latest backup into a scratch database, run `app migrate` and `app admin create-user`, and sign in. Rate-limit counters are `UNLOGGED` and come back empty; that is expected. Audit-log retention is a function of the database (`purge_audit_log`) and is restored with the schema.

**Rotate a database password.** Create the new secret, update `DATABASE_URL` (or its `_FILE`) and `DATABASE_DIRECT_URL` for the runtime role, then restart the instances one at a time (URLs are read once at start; connections last at most an hour). Change the role's password in the database only after every instance runs with the new one, or keep both working by rotating through a second role. Do the same for `MIGRATE_DATABASE_URL` and the schema owner.

**Remove a user's data.** The user calls `POST /v1/me/delete` (password required). An operator does the same with `app admin delete-account <email>` (no password; the same erasure and the same event). Watch `jobs_discarded_last_hour` afterwards: a failed erasure subscriber shows up there. See "Account deletion" in [extending.md](extending.md).

## Notes per platform

- **VM / Docker:** run the image with `--restart unless-stopped`; put a TLS-terminating proxy in front and set `TRUSTED_PROXY_HEADER`.
- **PaaS (Fly, Railway, Render, …):** use the migrate command as the release/pre-deploy command; one small always-on instance is enough.
- **Cloud Run / scale-to-zero:** background workers (River) need CPU always allocated and at least one instance; run migrations as a Cloud Run job. A pooler is fine for the API role but not for workers. Run the API and worker roles as separate services and size each with `DB_MAX_CONNS` (see [data.md](data.md#connections)). If `DATABASE_URL` points at a transaction-mode pooler, add `default_query_exec_mode=exec` to it (see the same section).
