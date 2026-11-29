# Extending the template

The template ships only the foundations every project needs ([ADR 0008](decisions/0008-foundations-only-and-extensions.md)). Everything else is a recipe on this page: add what your project needs, one extension at a time.

How to use this page:

1. Find your extension in the table to see where it plugs in.
2. Follow its recipe below, if it has one.
3. Add tests with the change. If it changes an earlier decision, record it in an ADR (see [write-adr](../.claude/skills/write-adr/SKILL.md)). This applies to every recipe, so it is not repeated in each.

If the thing you need has no recipe, add one here as part of the change.

| Extension | Where it plugs in | Notes |
| --- | --- | --- |
| New feature | `make feature name=<plural> singular=<singular>` then `docs/adding-a-feature.md` | One fixed shape (`domain/`, `service/`, `postgres/`, `httpapi/`); archtest enforces it; templates are kept identical to `internal/notes` by a test |
| Third-party API (Stripe, LlamaParse, ...) | Port in `<m>/service/ports.go`, adapter in `internal/integrations/<p>` with timeouts and `fake.go`, wired in `bootstrap` | Never call from inside a transaction; use a job or event |
| Webhook from a provider | `platform/webhook` (built): add a `Verifier` and handlers to a `webhook.Registry`, pass it with `bootstrap.WithWebhooks` | Handlers are idempotent and re-fetch provider state; see below |
| Durable workflows / concurrency limits | Inngest behind a `Workflows` port, or River Pro if the project accepts the cost | Not in the template; free River covers jobs and the outbox |
| OpenTelemetry | `otelhttp` in the middleware chain, `otelpgx` on the pool, `otelriver` on the job client, `trace_id` in the slog context handler | Recipe below |
| Idempotency keys | `idempotency_keys` table + middleware on opted-in POSTs, 24h retention | Recipe below |
| OAuth / social login | `golang.org/x/oauth2` + `go-oidc`, a `user_identities` table, new `identity` use cases | Recipe below |
| Browser cookies + CSRF | Cookie refresh token mode in `identity`, `http.CrossOriginProtection` | Recipe below |
| Multi-tenancy | `tenant_id` on every table and query, tenant in `authctx`, an sqlc vet rule; **decide before the first migration** | Recipe below |
| CORS | `go-chi/cors` or a small middleware with an allowlist | Recipe below |
| Multi-factor authentication | TOTP secrets and recovery codes in `identity` (new tables, use cases, spec paths), enforced in `Login` before issuing a session | Recipe below |
| Login hardening (lockout abuse, credential stuffing) | Per-(account, client IP) throttling, step-up checks, breached-password screening in `identity` | Recipe below; each option trades one risk for another |
| Refresh-token retry window | A short reuse grace in `identity/postgres` `RotateRefresh` | Recipe below; weakens theft detection slightly |
| Metrics | Prometheus handler or OTel metrics | Recipe below |
| Front end API client | The spec published with each release; the front end repo generates its own typed client | Recipe below; nothing front end specific lands in this repo |
| Release / deploy workflow | `.github/workflows/release.yml` building and pushing the image with provenance | Recipe below |
| Scheduled security scan | `.github/workflows/scheduled.yml` (built): weekly govulncheck, secret scan and fuzzing | Add an image scan and SBOM/provenance when you publish images (release recipe) |
| Account deletion / erasure | A `DELETE /v1/me` use case in `identity`, an event for the other features to react to | Recipe below; decide the policy before storing real users' data |
| Schema docs | tbls generating `docs/schema/` | |
| Claude GitHub workflows | `anthropics/claude-code-action` for PR review | Needs a paid API key, so not included |

## Recipes

### A read model inside one feature (real CQRS, only when it pays off)

The template has no CQRS bus on purpose. Add a read side to **one** feature only when reads and writes genuinely diverge: a reporting query that joins several tables, a search index, a very different read shape or load. Put it in the feature: a `<m>/service/readmodel.go` interface of query methods (declared where it is used, like a port) the service (or a new `Reader`) uses, implemented in `<m>/postgres/` with its own `.sql` file and, if needed, a table filled by an event subscriber (`events.Subscribe`, idempotent). Keep writes on `Repository.Update`; the read side never changes state. Record the reason in an ADR.

### Extracting a feature into its own service

Features interact only through events and small consumer-side interfaces, so a feature can be pulled out. (1) Move `internal/<m>` with its migrations and `sqlc` entry into a new repository from this template. (2) Replace each interface other features use with an HTTP/gRPC client implementing the same interface in `internal/integrations/<m>`. (3) Replace its `events` subscriptions with the event transport you choose (River on a shared database, or a broker) keeping the versioned payload types in `<m>/events`. (4) Delete the feature and its tables from the original once traffic is moved. Foreign keys to `app.users` become ids only.


### A webhook provider (Stripe example)

1. Write a `Verifier` for the provider's scheme in `internal/integrations/<provider>` (Stripe signs `timestamp.body` with HMAC-SHA256 and a replay tolerance; use the provider's official verification helper if it has one). It returns `webhook.Event{ID, Type}`. **Make sure the signature covers the event id and type** (or that you read them from the signed body) and has a timestamp window: otherwise a captured delivery can be replayed under a new id. The bundled `HMACVerifier` signs `timestamp.id.type.body`.
2. In the project's wiring, build a `webhook.Registry`: `reg.Add("stripe", verifier)` and `reg.Handle("stripe", "invoice.paid", handler)`. Handlers get only the event id and type: fetch the current object from the provider API by id (never trust arrival order) and make the effect idempotent.
3. Pass the registry to `bootstrap.New` with `bootstrap.WithWebhooks(reg)`. The route is `POST /webhooks/stripe`. Test with a signed request like `internal/platform/webhook/webhook_test.go`.
4. Configure the provider's webhook secret as an environment variable or `*_FILE` secret; add it to `config` and `.env.example`.

### A new event subscriber

Import the producing feature's public `events` package, then in the feature's `worker` package (ADR 0013): `events.Subscribe(reg, "<feature>.<purpose>", events.TypeX, 1, func(ctx, env, payload events.XV1) error {...})`, called from the worker's `Register`, which `bootstrap` invokes before building the job runner. Handlers must be idempotent (delivery is at least once); use the event id as the idempotency key.

### A new background job

Define args (ids only) with a stable `Kind()`, implement `jobs.Worker[Args]`, register it with `jobs.Register` (and `jobs.RegisterPeriodic` for housekeeping) in the feature's `worker.Register` (`internal/<m>/worker`, ADR 0013), and enqueue with `Client.InsertTx` inside the transaction that makes the job necessary.

### Upgrading River

River's SQL is vendored (`db/migrations/00003_river.sql`). To upgrade: bump the `river` modules, run `river migrate-get --version <N>[,<M>] --up --line main` for only the new versions, put the output in a NEW goose migration (never edit 00003), append `INSERT INTO river_migration (line, version)` rows for those versions, run `make db-update`, and run the full test suite. Also re-check the `Start`/`Stop` context semantics (see `internal/platform/jobs`): the shutdown test fails if River starts cancelling running jobs on a different signal. Renovate labels River bumps `needs-migration-review` and never auto-merges them.

### Sending email through a provider

The SMTP adapter works with any provider's SMTP relay (set `SMTP_ADDR`, `SMTP_USERNAME`, `SMTP_PASSWORD_FILE`, `SMTP_FROM`, `SMTP_REQUIRE_TLS=true`). For an HTTP API provider, add an adapter implementing `mail.Sender` in `internal/integrations/<provider>` and pass it with `bootstrap.WithSender`.

### OpenTelemetry tracing

Adds traces for HTTP, Postgres and River. Off unless `OTEL_EXPORTER_OTLP_ENDPOINT` is set; everything else uses the standard `OTEL_*` environment variables (service name, sampler, headers).

1. Add the OpenTelemetry Go SDK (`go.opentelemetry.io/otel`, `.../sdk`) and the OTLP exporter (`.../exporters/otlp/otlptrace/otlptracehttp`). Put the setup in a small new package `internal/platform/telemetry` (a new platform package needs a short ADR, so write one) with `Setup(ctx) (shutdown func(context.Context) error, err error)`. When the endpoint variable is empty it installs nothing and returns a no-op shutdown.
2. In `cmd/app/main.go` call `Setup` in `serve` before `pg.Connect`, and stop it as a `lifecycle.Service` (or in the same shutdown path) so spans flush after the HTTP server drains.
3. HTTP: add `otelhttp.NewMiddleware("http")` (`go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp`) to the root `httpx.Chain` in `internal/bootstrap/app.go`, right after `httpx.RequestIDMiddleware()`. `Chain` lists the outermost first, so the span then covers access log, recovery and everything inside, and the request id exists for the log line. Skip health probes with `otelhttp.WithFilter` returning false for `/livez` and `/readyz`.
4. Postgres: in `internal/platform/pg` set `cfg.ConnConfig.Tracer = otelpgx.NewTracer()` (`github.com/exaring/otelpgx`) on the pool config before creating the pool.
5. Jobs: pass the `otelriver` middleware (`github.com/riverqueue/rivercontrib/otelriver`) in the River client config in `internal/platform/jobs`.
6. Logs: in `internal/platform/logging` wrap the handler (next to `contextHandler`) so `Handle` adds `trace_id` and `span_id` from `trace.SpanContextFromContext(ctx)` when valid.
7. Test: use the SDK's in-memory span recorder to assert a request produces a span named by the route and no span for `/livez`; assert the no-op path when the endpoint is unset. Run `make check`.

### Metrics

Prefer OpenTelemetry metrics (same SDK as tracing) over a second library.

1. Add the OTel metric SDK and either the Prometheus exporter (`go.opentelemetry.io/otel/exporters/prometheus`) or the OTLP metric exporter, chosen per hosting environment. Extend the `telemetry` package from the tracing recipe (or create it, with its ADR) to install a meter provider.
2. RED metrics (rate, errors, duration) come from the same `otelhttp` middleware. Keep label cardinality low: use the route pattern (`r.Pattern`), never the raw path, and never user or object ids as labels.
3. Pool metrics: read `pool.Stat()` in an observable gauge callback registered where the pool is created (`internal/platform/pg`). River queue depth: an observable gauge that counts available jobs by queue with a read-only query, or use River's own metrics middleware if the project already adopted `otelriver`.
4. Prometheus only: serve `/metrics` on a separate internal listener and port (a new config value, for example `METRICS_ADDR`, empty means off), started as a second `lifecycle.Service` in `Run`. Never mount it on the public mux or under `/v1`.
5. Test: scrape the handler in a unit test and assert the expected metric names; assert the public handler returns 404 for `/metrics`.

### CORS

Only needed when a browser client on another origin calls the API. Off by default.

1. Add `CORS_ALLOWED_ORIGINS` (comma-separated, exact origins) to `internal/platform/config` and `.env.example`. Empty means no CORS headers at all.
2. Write one file, `internal/platform/httpx/cors.go`: a `Middleware` that checks `Origin` against the allowlist, sets `Access-Control-Allow-Origin` to that exact origin (never `*`), always adds `Vary: Origin`, and answers `OPTIONS` preflight itself with `204`, `Access-Control-Allow-Methods`, `Access-Control-Allow-Headers` (at least `Authorization`, `Content-Type`, and `Idempotency-Key` if used) and a `Max-Age`.
3. Add it to the root `httpx.Chain` in `internal/bootstrap/app.go`, before the `/v1` mux, so preflight is answered before authentication and contract validation (a preflight carries no token and would fail both). Place it after `RequestIDMiddleware` so it is logged.
4. Set `Access-Control-Expose-Headers` for response headers the client must read (`ETag`, `Location`, `Retry-After`) if the API uses them.
5. This template is Bearer-only, so credentials mode (`Allow-Credentials`) is not needed; do not add it. It is not CSRF protection: that is `http.CrossOriginProtection` for cookie sessions (see the cookie recipe).
6. Test: table test for allowed origin, unknown origin, preflight, and no `Origin`.

### Idempotency keys

Lets clients retry a POST safely. Opt in per operation.

1. New migration (`make migration name=idempotency_keys`, follow `.claude/rules/migrations.md` and the `add-migration` skill): table `idempotency_keys` with `principal_id`, `key`, `request_hash`, `status` (`in_progress` or `done`), `response_status`, `response_body`, `created_at`, primary key `(principal_id, key)`. Grant the runtime role only what it needs.
2. In `api/`, add an `Idempotency-Key` header parameter to each opted-in POST operation, then `make gen`.
3. Middleware in `internal/platform/httpx` (or a small `internal/platform/idempotency` package, with an ADR), applied only to the opted-in operations and placed after authentication so the principal is known. It hashes method, path and body, then inserts the `in_progress` row (`ON CONFLICT DO NOTHING`).
4. Outcomes: same key and same hash with a `done` row replays the stored status and body; same key and a different hash returns a 422 problem; a row still `in_progress` returns 409. A handler cannot share a transaction with the middleware, so the row is written first as `in_progress` and updated to `done` with the response afterwards. If the handler fails with a 5xx, delete the row so the client may retry.
5. Cleanup: a periodic job deleting rows older than 24 hours, with a `RegisterJobs(jr, db, clk)` function registered in `internal/bootstrap/app.go` like `ratelimit.RegisterJobs`.
6. Test against real Postgres: first call, replay, mismatched body, concurrent in-flight call, and the purge.

### Tenancy (multi-tenancy)

Decide before the first project migration: retrofitting touches every table and query.

1. Migration: a `tenants` table, and a `tenant_id uuid NOT NULL REFERENCES tenants` column on every tenant-owned table. Make `tenant_id` the leading column of every index and unique constraint on those tables (a unique name is unique per tenant, not globally).
2. Put the tenant in the principal in `internal/platform/authctx`, resolved by the `Authenticator` from the session. Handlers and use cases read it from `ctx`; it is never taken from the request body or a path parameter.
3. Every sqlc query on tenant-owned tables takes and filters by `tenant_id`. Enforce it with a rule in `sqlc.yaml` under `rules:` (same style as `update-needs-where`) that fails any query touching a tenant table without `tenant_id` in its `WHERE`, and add the rule to each feature's `rules` list.
4. Repository methods take the tenant from `ctx`, so a caller cannot forget it. A row from another tenant is reported as `errs` not found, never forbidden.
5. Optional defence in depth: Postgres row-level security with a policy on `tenant_id = current_setting('app.tenant_id')::uuid`, set per transaction with `set_config(..., true)`. This needs the setting in every transaction, so decide it in an ADR.
6. Test with two tenants against real Postgres: a read, update and delete of tenant A's row as tenant B returns not found, for each feature. Jobs and events carry the tenant id alongside the entity id. Record an ADR.

### OAuth / social login

1. Add `golang.org/x/oauth2` and `github.com/coreos/go-oidc/v3/oidc`. Provider client id and secret come from config (`*_FILE` secret for the secret); add to `.env.example`.
2. Migration: `user_identities` (`id`, `user_id` FK to `app.users`, `provider`, `subject`, `email`, `created_at`) with `UNIQUE (provider, subject)`.
3. New use cases in `internal/identity`, one file each: start login (generate `state`, a nonce and a PKCE verifier, store them short-lived server side or in a signed cookie, return the provider URL) and callback (check `state`, exchange the code with the verifier, verify the ID token and nonce with `go-oidc`).
4. Callback logic: find the identity by `(provider, subject)` and log that user in; otherwise link or create a user. Only trust the provider's email when it is marked verified; never link to an existing account by an unverified email. The linking rule is an entity method in `domain`.
5. Issue our own access and refresh tokens exactly as `Login` does today; the provider token is discarded. Keep the provider calls behind the `Authenticator`-style port with a fake for tests (a third-party boundary), and add the spec paths in `api/` first.
6. Test with a fake provider: new user, returning user, unverified email, bad state. Record an ADR.

### Browser cookie sessions + CSRF

Only for browser clients that should not hold tokens in JavaScript. The template is Bearer-only on purpose.

1. Add a config switch (for example `AUTH_COOKIE_MODE`) documented in `.env.example` and `docs/`. In cookie mode login and refresh set the refresh token in a cookie: `HttpOnly`, `Secure`, `SameSite=Lax` (or `Strict`), `Path=/v1/auth`, with the same lifetime as the refresh token; the body no longer returns it.
2. Refresh and logout read the cookie; change the spec in `api/` accordingly and regenerate.
3. Wrap state-changing routes with `http.CrossOriginProtection` (standard library, Go 1.25+) as a middleware in `internal/platform/httpx`, configured with the trusted origins if the front end is on another origin. Place it in the root chain before the `/v1` mux.
4. Keep Bearer access tokens short-lived and in memory on the client; only the refresh token is a cookie.
5. If the front end is on another origin also add the CORS recipe, with credentials allowed for that one exact origin.
6. Test: refresh with and without the cookie, a cross-origin POST is rejected, cookie attributes are set. Record an ADR.

### Multi-factor authentication (TOTP)

1. Migration: `user_mfa` (`user_id`, `secret_encrypted`, `confirmed_at`) and `mfa_recovery_codes` (`user_id`, `code_hash`, `used_at`). Encrypt the secret with a key from config (`*_FILE`); hash recovery codes the way `platform/token` stores tokens.
2. Use cases in `internal/identity`, one file each: begin enrollment (generate a secret, return the `otpauth://` URI), confirm enrollment (verify a code, set `confirmed_at`, return recovery codes once), disable. Use a maintained TOTP library; do not write the algorithm.
3. Enforce it in `Login`: when the user has MFA confirmed, return a short-lived "mfa pending" token instead of a session. A new `VerifyMFA` use case takes that token plus a TOTP or recovery code and then issues the session. Reject a TOTP time step already used.
4. Rate-limit verification with the existing `ratelimit.Limiter` per user and per IP, like the auth endpoints in `internal/bootstrap/app.go`.
5. Add spec paths in `api/` first, then regenerate. Audit enrollment, disable and recovery-code use.
6. Test: login without MFA, with MFA and a good code, a bad code, a reused code, a recovery code once, and throttling. Record an ADR.

### Harden login against lockout abuse and credential stuffing

The template locks an account after repeated failures (`identity/user.go`). That stops guessing spread over many addresses, but anyone who knows an email can keep that account locked, because a locked account refuses even the correct password. Decide what your product needs; each option trades one risk for another, so change one thing at a time:

1. **Throttle per account and client IP instead of per account.** Key the limiter on a hash of the address plus the client IP (a `ratelimit.KeyForEmailIP` next to `KeyForEmail`), and stop refusing the correct password on the account lock. A stranger then exhausts only their own budget. The cost: a botnet gets that budget per address it controls, which makes credential stuffing easier. To get the client IP into the service, set it from `httpx.ClientIP` in a middleware, read it in the handler and pass it in `LoginInput`; the service must not import `httpx`.
2. **Set `TRUSTED_PROXY_HEADER` behind a proxy.** Without it every client shares the proxy's address, so any per-IP key collapses into one shared budget.
3. **Add a step-up check instead of a hard refusal.** After repeated failures require a CAPTCHA or an emailed code rather than refusing outright. This needs a small provider port in `service/ports.go` (see the third-party recipe).
4. **Screen new passwords against a breached-password list** (for example a k-anonymity range lookup) in the use cases (`Signup`, `ChangePassword`, `ConfirmPasswordReset`) through a port, because the entity does no I/O. This raises the cost of stuffing without touching availability.
5. **Multi-factor authentication** (recipe below) is the strongest answer to stuffing and makes the lockout less necessary.
6. Whichever you pick: keep the password-reset recovery path working and tested, keep identical failure responses and the dummy hashing, and add tests for an attacker who knows only the email address and for a botnet using many addresses. Record an ADR.

### Tolerate a retried refresh (reuse grace window)

The template follows the OAuth 2.0 Security BCP: refresh tokens are single use, and presenting a used one revokes the whole session as a theft signal. A client that retries after losing the response (a flaky mobile network) is therefore signed out. Prefer fixing this in the client first: serialise refreshes so only one is in flight, and store the new pair before using it. Add a server-side window only if that is not enough:

1. Add a constant such as `RefreshReuseGrace = 10 * time.Second` in `internal/identity`. Keep it short: it is the time during which a stolen token still works once.
2. Extend `GetRefreshTokenState` in `internal/identity/postgres/identity.sql` to also return the token's `expires_at` and the session's `revoked_at`, then `make gen`.
3. In `RotateRefresh` (`internal/identity/postgres/sessions.go`), when the token is already used but unexpired, its session is live and `now - used_at <= RefreshReuseGrace`, issue a fresh pair on the same session and return `Rotated`. Outside the window keep today's behaviour: revoke the session and return `Reused`.
4. The trade-off: inside the window a thief holding the same token also gets a valid pair, and the earlier pair stays valid until its own expiry. Log every grace-window use (session id only) so it is visible, and record an ADR that amends the single-use rule.
5. Test: a retry inside the window succeeds and the new pair works; a replay after the window revokes the session; expired and revoked sessions stay invalid; two concurrent retries do not create two live chains.

### Account deletion

The template has no way to delete an account, on purpose, because the right behaviour is a policy decision: what must go, what must stay (audit, invoices), and how fast. `notes.owner_id` is a plain foreign key (no cascade) so deleting a user fails loudly until each feature has dealt with its rows. A recipe that keeps features independent:

1. In `identity`, add `DeleteAccount(ctx, userID, in DeleteAccountInput)`: re-verify the password, revoke every session, then in one `Repository.Update`/transaction mark the user deleted (or delete the row) and return a new public event `identity.account_deleted` (id only, in `identity/events`).
2. Every feature that stores user data subscribes to that event in its `worker/` package and deletes or anonymises its rows (idempotently: the event is delivered at least once). The `notes` subscriber deletes the user's notes.
3. Only after all subscribers ran can the `users` row go: either delete it from a final subscriber step, or keep the row with the email replaced by a tombstone (`deleted-<id>@invalid`) so audit rows keep their user id.
4. The audit log keeps ids only (no personal data), so it can be kept for its retention period; decide whether that is acceptable for your regulator and document it.
5. Test the whole path with the real subscribers (`e2e_test.go`), including a user who still has notes.

### Front end API client (React, separate repo)

This repo stays backend only. The contract is the OpenAPI spec; the front end repo generates its own typed client from it, so no front end code or tooling lands here.

1. **Publish the spec with each release.** `api/bundled.yaml` is generated and not committed, so build it in the release workflow (see "Release workflow"): `npm ci --ignore-scripts --prefix tools/npm`, then `tools/npm/node_modules/.bin/redocly bundle api/openapi.yaml --config api/redocly.yaml -o bundled.yaml`, then attach `bundled.yaml` to the GitHub release for the tag (`gh release upload` or `softprops/action-gh-release`, pinned like `ci.yml`). The `oasdiff` check already in `ci.yml` is what keeps a released spec from breaking clients; keep the `breaking-api` label and ADR rule.
2. **Get the spec in the front end repo.** While the repo is private the release asset needs a token: locally `gh release download v1.4.0 -R <owner>/<repo> -p bundled.yaml -D api/`, and in front end CI a fine-grained read-only token stored as a secret. To try unreleased API changes, point the generator at a sibling checkout (`../go-backend/api/bundled.yaml` after `make gen`).
3. **Generate with Orval** (default: hooks for TanStack Query from one config). In the front end repo: `npm i -D -E orval` (exact version, because 8.x minors have changed behaviour, for example the Zod v4 default and the `$ref` allow-list; read the release notes before upgrading), an `orval.config.ts` whose `input` is the downloaded spec and whose `output` writes under `src/api/`, and an `"api:gen": "orval"` script.
4. **Commit the generated output** for a small team so API changes show up in review, and never edit it by hand: change the spec here and regenerate. If you prefer not to commit it, run `api:gen` in `postinstall` and in CI.
5. **Upgrade deliberately.** The front end pins a spec version; moving to a new one is a PR that regenerates and lets TypeScript show what broke.
6. **Alternatives.** `openapi-typescript` with `openapi-fetch` generates types only and keeps the lock-in smallest, at the cost of writing your own TanStack Query layer. `@hey-api/openapi-ts` gives a lean SDK but is pre-1.0 and ships breaking changes in minor releases, so pin it exactly. If several apps need the client, publish it once as a private package (GitHub Packages) from the release workflow instead of generating it in each repo.
7. Test: download the spec for a tag, run `api:gen`, and check the front end type-checks; then make a breaking change in a branch and check the `oasdiff` job fails.

### Release workflow

1. Add `.github/workflows/release.yml` triggered on tags `v*`, with `permissions` limited to `contents: read`, `packages: write`, `id-token: write`, `attestations: write` (drop what you do not use).
2. Steps: `actions/checkout`, `docker/setup-buildx-action`, `docker/login-action` for your registry, `docker/metadata-action` for tags from the git tag, then `docker/build-push-action` with the repository `Dockerfile`, `push: true`, `provenance: mode=max` and `sbom: true`. Pass the version as a build argument so `main.version` is set (see `app version`). Pin actions the same way `ci.yml` does.
3. Keep it registry-agnostic: the registry host, image name and credentials are variables and secrets, not hard-coded (GHCR is one choice).
4. Optionally sign the image by digest with cosign keyless signing, using the build step's `digest` output.
5. Gate it: run `make check` (or call the CI workflow) before building, and never publish on a failing run.
6. Test by pushing a tag on a fork or a pre-release tag first and pulling the image to check `docker run ... version`.
