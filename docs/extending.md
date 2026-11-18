# Extending the template

The template ships foundations only (ADR 0008). Each project adds what it needs, one extension at a time, with its own tests and an ADR when it changes a decision. This page says where each extension plugs in. Recipes marked *planned* are written when the supporting step lands.

| Extension | Where it plugs in | Notes |
| --- | --- | --- |
| New business module | `go run ./tools/newmodule <m>` (Step 5) then `docs/adding-a-module.md` | One fixed shape; archtest enforces it |
| Third-party API (Stripe, LlamaParse, ...) | Port in `<m>/app/ports.go`, adapter in `internal/integrations/<p>` with timeouts and `fake.go`, wired in `bootstrap` | Never call from inside a transaction; use a job or event |
| Webhook from a provider | `platform/webhook` receiver (Step 4): verify signature, dedupe on `(provider, event_id)`, enqueue a job | Handlers are idempotent and re-fetch provider state |
| Durable workflows / concurrency limits | Inngest behind a `Workflows` port, or River Pro if the project accepts the cost | Not in the template; free River covers jobs and the outbox |
| OpenTelemetry | `otelhttp` in the middleware chain, `otelpgx` on the pool, `otelriver` on the job client, `trace_id` in the slog context handler | Exporter off by default |
| Idempotency keys | `idempotency_keys` table + middleware on opted-in POSTs, 24h retention | Add a spec header parameter per operation |
| OAuth / social login | `golang.org/x/oauth2` + `go-oidc`, a `user_identities` table, new `identity` use cases | Keep behind the `Authenticator` port |
| Browser cookies + CSRF | Cookie refresh token mode in `identity`, `http.CrossOriginProtection` | Template is Bearer-only on purpose |
| Multi-tenancy | `tenant_id` on every table and query, tenant in `authctx`, an sqlc vet rule; **decide before the first migration** | Costly to retrofit: `start-project` asks up front |
| CORS | `go-chi/cors` or a small middleware with an allowlist | Off by default |
| Metrics | Prometheus handler or OTel metrics | Choose per hosting environment |
| Release / deploy workflow | `.github/workflows/release.yml` building and pushing the image with provenance | Registry-agnostic; GHCR optional |
| Scheduled security scan | Weekly workflow: govulncheck, image scan | |
| Schema docs | tbls generating `docs/schema/` | |
| Claude GitHub workflows | `anthropics/claude-code-action` for PR review | Needs a paid API key, so not included |
