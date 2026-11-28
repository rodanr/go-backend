# Production checklist

Go through this before the first real deploy of a project.

**Configuration and secrets**
- [ ] `APP_ENV=production`; all secrets come from the platform's secret store (`*_FILE` or env), none in the image or repo
- [ ] `DATABASE_URL` uses TLS; two distinct roles (`app` runtime, `app_owner` migrations)
- [ ] `TRUSTED_PROXY_HEADER` set only if a proxy overwrites that header; otherwise empty

**Database**
- [ ] Role timeouts applied (`ALTER ROLE app SET …`, see deploy.md); `DB_MAX_CONNS` sized per process and the connection budget under half of `max_connections`; API and worker roles run as separate processes
- [ ] Automated backups and point-in-time recovery enabled; **a restore has been rehearsed**
- [ ] Migrations run as a separate step before new instances start

**Runtime**
- [ ] `/livez` and `/readyz` wired to the platform; termination grace period above `SHUTDOWN_GRACE`
- [ ] Logs ship somewhere searchable; alert on 5xx rate and readiness failures
- [ ] Image pinned by digest; build runs `make check` in CI; Renovate (or equivalent) enabled
- [ ] TLS at the edge; request size and timeout limits reviewed for the project's endpoints

**Auth (once `identity` exists)**
- [ ] External security review done; signup mode decided (`invite` default); rate limits tuned
- [ ] Email provider configured and tested; bounce handling decided

**Hygiene**
- [ ] `govulncheck` clean; secret scan clean; `docs/decisions/` up to date
- [ ] Runbook for: failed migration, restoring a backup, rotating database passwords
