# Extending the template

The template ships foundations only (ADR 0008). Each project adds what it needs, one extension at a time, with its own tests and an ADR when it changes a decision. This page says where each extension plugs in. Recipes marked *planned* are written when the supporting step lands.

| Extension | Where it plugs in | Notes |
| --- | --- | --- |
| New feature (module) | `make module name=<plural> singular=<singular>` then `docs/adding-a-module.md` | One fixed shape (handler -> service -> repository); archtest enforces it; templates are kept identical to `internal/notes` by a test |
| Third-party API (Stripe, LlamaParse, ...) | Port in `<m>/service/ports.go`, adapter in `internal/integrations/<p>` with timeouts and `fake.go`, wired in `bootstrap` | Never call from inside a transaction; use a job or event |
| Webhook from a provider | `platform/webhook` (built): add a `Verifier` and handlers to a `webhook.Registry`, pass it with `bootstrap.WithWebhooks` | Handlers are idempotent and re-fetch provider state; see below |
| Durable workflows / concurrency limits | Inngest behind a `Workflows` port, or River Pro if the project accepts the cost | Not in the template; free River covers jobs and the outbox |
| OpenTelemetry | `otelhttp` in the middleware chain, `otelpgx` on the pool, `otelriver` on the job client, `trace_id` in the slog context handler | Exporter off by default |
| Idempotency keys | `idempotency_keys` table + middleware on opted-in POSTs, 24h retention | Add a spec header parameter per operation |
| OAuth / social login | `golang.org/x/oauth2` + `go-oidc`, a `user_identities` table, new `identity` use cases | Keep behind the `Authenticator` port |
| Browser cookies + CSRF | Cookie refresh token mode in `identity`, `http.CrossOriginProtection` | Template is Bearer-only on purpose |
| Multi-tenancy | `tenant_id` on every table and query, tenant in `authctx`, an sqlc vet rule; **decide before the first migration** | Costly to retrofit: `start-project` asks up front |
| CORS | `go-chi/cors` or a small middleware with an allowlist | Off by default |
| Multi-factor authentication | TOTP secrets and recovery codes in `identity` (new tables, use cases, spec paths), enforced in `Login` before issuing a session | Template has none; add before real users if the data warrants it |
| Metrics | Prometheus handler or OTel metrics | Choose per hosting environment |
| Release / deploy workflow | `.github/workflows/release.yml` building and pushing the image with provenance | Registry-agnostic; GHCR optional |
| Scheduled security scan | Weekly workflow: govulncheck, image scan | |
| Schema docs | tbls generating `docs/schema/` | |
| Claude GitHub workflows | `anthropics/claude-code-action` for PR review | Needs a paid API key, so not included |

## Recipes

### A read model inside one feature (real CQRS, only when it pays off)

The template has no CQRS bus on purpose. Add a read side to **one** feature only when reads and writes genuinely diverge: a reporting query that joins several tables, a search index, a very different read shape or load. Put it in the feature: a `<m>/readmodel.go` interface of query methods the service (or a new `Reader`) uses, implemented in `<m>/repository/` with its own `.sql` file and, if needed, a table filled by an event subscriber (`events.Subscribe`, idempotent). Keep writes on `Repository.Update`; the read side never changes state. Record the reason in an ADR.

### Extracting a feature into its own service

Features interact only through events and small consumer-side interfaces, so a feature can be pulled out. (1) Move `internal/<m>` with its migrations and `sqlc` entry into a new repository from this template. (2) Replace each interface other features use with an HTTP/gRPC client implementing the same interface in `internal/integrations/<m>`. (3) Replace its `events` subscriptions with the event transport you choose (River on a shared database, or a broker) keeping the versioned payload types in `<m>/events`. (4) Delete the feature and its tables from the original once traffic is moved. Foreign keys to `app.users` become ids only.


### A webhook provider (Stripe example)

1. Write a `Verifier` for the provider's scheme in `internal/integrations/<provider>` (Stripe signs `timestamp.body` with HMAC-SHA256 and a replay tolerance; use the provider's official verification helper if it has one). It returns `webhook.Event{ID, Type}`. **Make sure the signature covers the event id and type** (or that you read them from the signed body) and has a timestamp window: otherwise a captured delivery can be replayed under a new id. The bundled `HMACVerifier` signs `timestamp.id.type.body`.
2. In the project's wiring, build a `webhook.Registry`: `reg.Add("stripe", verifier)` and `reg.Handle("stripe", "invoice.paid", handler)`. Handlers get only the event id and type: fetch the current object from the provider API by id (never trust arrival order) and make the effect idempotent.
3. Pass the registry to `bootstrap.New` with `bootstrap.WithWebhooks(reg)`. The route is `POST /webhooks/stripe`. Test with a signed request like `internal/platform/webhook/webhook_test.go`.
4. Configure the provider's webhook secret as an environment variable or `*_FILE` secret; add it to `config` and `.env.example`.

### A new event subscriber

Import the producing module's public `events` package, then in the feature's `worker` package (ADR 0013): `events.Subscribe(reg, "<module>.<purpose>", events.TypeX, 1, func(ctx, env, payload events.XV1) error {...})`, called from the worker's `Register`, which `bootstrap` invokes before building the job runner. Handlers must be idempotent (delivery is at least once); use the event id as the idempotency key.

### A new background job

Define args (ids only) with a stable `Kind()`, implement `jobs.Worker[Args]`, register it with `jobs.Register` (and `jobs.RegisterPeriodic` for housekeeping) in the feature's `worker.Register` (`internal/<m>/worker`, ADR 0013), and enqueue with `Client.InsertTx` inside the transaction that makes the job necessary.

### Upgrading River

River's SQL is vendored (`migrations/00005_river.sql`). To upgrade: bump the `river` modules, run `river migrate-get --version <N>[,<M>] --up --line main` for only the new versions, put the output in a NEW goose migration (never edit 00005), append `INSERT INTO river_migration (line, version)` rows for those versions, run `make db-update`, and run the full test suite. Renovate labels River bumps `needs-migration-review` and never auto-merges them.

### Sending email through a provider

The SMTP adapter works with any provider's SMTP relay (set `SMTP_ADDR`, `SMTP_USERNAME`, `SMTP_PASSWORD_FILE`, `SMTP_FROM`, `SMTP_REQUIRE_TLS=true`). For an HTTP API provider, add an adapter implementing `mail.Sender` in `internal/integrations/<provider>` and pass it with `bootstrap.WithSender`.
