# Production checklist

Go through this before the first real deploy of a project.

**Configuration and secrets**
- [ ] `APP_ENV=production` is set explicitly (startup fails without it); all secrets come from the platform's secret store (`*_FILE` or env), none in the image or repo
- [ ] Every database URL says `sslmode=require` or stricter (startup refuses anything else); two distinct roles (`app` runtime, `app_owner` migrations); `app` has a `CONNECTION LIMIT`
- [ ] `TRUSTED_PROXY_HEADER` and `TRUSTED_PROXY_HOPS` set only if your proxies overwrite/append to that header and the app port is reachable only through them; otherwise empty
- [ ] `API_RATE_LIMIT` and `AUTH_RATE_LIMIT` sized for your real clients (including NAT); `PUBLIC_URL` set so emails contain links
- [ ] SMTP configured for every process that runs workers (startup refuses otherwise); delivery tested

**Database**
- [ ] Role timeouts applied (`ALTER ROLE app SET …`, see deploy.md); `DB_MAX_CONNS` sized per process and the connection budget under half of `max_connections`; API and worker roles run as separate processes
- [ ] Automated backups and point-in-time recovery enabled; **a restore has been rehearsed**
- [ ] Migrations run as a separate step before new instances start

**Runtime**
- [ ] `/livez` and `/readyz` wired to the platform; termination grace period above `SHUTDOWN_GRACE`
- [ ] Logs ship somewhere searchable; alert on 5xx rate, readiness failures, and `job failed` lines with `will_retry=false` (a mail or event that will not be delivered); clocks synchronised (NTP)
- [ ] `METRICS_ADDR` set on an interface only monitoring can reach, scraped, with alerts on 5xx share, p99 latency, `jobs_oldest_age_seconds`, `jobs_discarded_last_hour` and pool waits (suggestions in [deploy.md](deploy.md)); tracing is a recipe in [extending.md](extending.md)
- [ ] Image pinned by digest; build runs `make check` in CI; Renovate (or equivalent) enabled
- [ ] TLS at the edge; request size and timeout limits reviewed for the project's endpoints

**Auth (once `identity` exists)**
- [ ] External security review done; signup mode decided (`invite` default); rate limits tuned
- [ ] Email provider configured and tested; bounce handling decided

**Hygiene**
- [ ] `govulncheck` clean; secret scan clean; `docs/decisions/` up to date
- [ ] Runbook for: failed migration, restoring a backup, rotating database passwords
