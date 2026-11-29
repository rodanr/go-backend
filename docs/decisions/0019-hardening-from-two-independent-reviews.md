# 0019 Hardening decisions from two independent reviews

- Status: accepted (amends [0007](0007-first-party-auth.md) and [0009](0009-jobs-events-and-mail.md); a spent exception to [0004](0004-goose-migrations-forward-only.md) stays spent: the changes below are new migrations)
- Date: 2026-11-29

## Context

Two reviewers read the whole repository independently, one of them a different model, and their findings were merged. Most defects were not in the design but at its edges: a default that weakened a safeguard, a rule that held for one request path and not another, a documented guarantee nobody tested. The review also showed that a claim in the docs ("the audit log is append-only", "webhook signatures cover the event identity") can stay false while every check is green. These decisions fix the defects and the habits that let them through.

## Decisions

Behaviour:

- **`APP_ENV` has no default.** Every production safeguard keys off it; a forgotten variable must stop the process. `app migrate` reads its own minimal configuration (`APP_ENV`, `LOG_LEVEL`, `MIGRATE_DATABASE_URL`, which is required: the runtime role cannot create tables).
- **Production demands TLS to Postgres on every URL**, and SMTP for every process that runs workers.
- **A replacing `PUT` requires `If-Match`** (428 without, 412 stale). A blind overwrite is never the default. `archive` is a one-way transition and takes none.
- **400 versus 422 has one rule:** the contract decides shape and hard size limits (400, with a property pointer, request schemas closed with `additionalProperties: false`); the domain decides what a value means (422).
- **Event payloads and job rows carry ids, never personal data** (no email address, no note title). This closes the "exception" of ADR 0009 for events; queued mail keeps its documented, bounded exception, and retries are limited to the lifetime of the token inside.
- **Sessions have an absolute lifetime** (90 days). Rotating refresh tokens no longer extend a session forever.
- **The audit log is append-only for the runtime role** in the strong sense (no `DELETE`): retention is a `SECURITY DEFINER` function with a fixed cutoff.
- **Webhook signatures are framed with newlines**, not dots, and control characters in the event identity are refused.
- **Anonymous work is throttled before it costs anything:** a per-IP limit on all of `/v1/`, a fail-fast hashing queue, per-address limits on signup, a bounded number of webhook bodies in memory.
- **A worker-only process serves `/livez` and `/readyz`**, so every role can be probed and the image health check works for all of them. Shutdown stops HTTP first and gives each service its own share of the grace period.
- **Failed jobs are logged** as one structured line without arguments, and the request id travels from the request into the jobs it enqueues.

Practices (so the same classes of defect do not return):

- **A guarantee in `docs/security.md` names its tests**, and `make docs-check` fails when one does not exist.
- **Parsers of untrusted input have fuzz targets** (`make fuzz`, weekly in CI). The first run found a real looseness in cursor decoding.
- **No `time.Sleep`** (linter); `testutil.Eventually` waits for conditions. Tests run in random order.
- **A found defect gets a regression test that fails without the fix**, and middleware is tested through the production composition, not only alone (the access log recorded the wrong route behind the nested mux, and no test saw it).
- **A disputed review finding is settled by a failing test**, not by argument: one reviewer called the access log sound, the other called it wrong; a ten-line test decided.
- Node tooling (the OpenAPI bundler, the migration linter) installs from a lockfile with `--ignore-scripts`.

## Consequences

- Clients of the notes `PUT` must send `If-Match` (a breaking change; the template has no released clients). `format: email` is gone from the signup schema (the domain validates; the spec validator never checked it).
- `UserRegisteredV1` and `NoteCreatedV1` lost fields (`email`, `title`) that nothing consumed.
- New migrations 00006 (audit function, `rate_limits` tuning, invite email length) and 00007 (partial index for the default notes list).
- New configuration: `APP_ENV` required, `TRUSTED_PROXY_HOPS`, `API_RATE_LIMIT`, `PUBLIC_URL`. `MIGRATE_DATABASE_URL` is required for `app migrate` and no longer part of the runtime configuration.
- Metrics and tracing stay recipes (ADR 0008); the job failure line and the readiness endpoints are the built-in signals.

## Declined, with reasons

- **A grace window for refresh-token reuse:** it weakens theft detection; the recipe in `extending.md` stays an opt-in.
- **Logging which account locked out, equalising login timing with dummy writes:** the remaining difference is milliseconds against tens of milliseconds of hashing, bounded by the per-address budget, and documented as a known limit.
- **Transactional enqueue of signup mail:** it needs the job client inside the identity service's transaction; the reset path (where a lost mail is unrecoverable for the user) now retries, the signup path is best effort and a repeat signup resends.
- **SBOM and image signing:** this repository publishes no image; the release recipe in `extending.md` covers it.
