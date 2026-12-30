---
name: add-integration
description: Integrate a third-party API (payments, document parsing, email provider, workflow engine) behind a port with timeouts, resilience, and a fake. Use when code must call an external service.
allowed-tools: Bash(make test-unit) Bash(make test) Bash(make check)
---

# Add an integration

1. **Port, owned by the consumer.** In the feature that needs it, add a small consumer-side interface in `internal/features/<m>/app/command/` (or `app/query/`) describing what the use case needs in domain terms (not the vendor's API). If shared across features, define the pure port in `internal/platform/`.
2. **Adapter** in `internal/infra/<provider>/`: a client with an `http.Client` that has a timeout (never `http.DefaultClient`), context on every call, `platform/resilience` circuit breaker/retry where appropriate (don't stack retries inside a retrying job worker), and secrets from config. It imports no business feature. Add `fake.go` (an in-memory implementation with a way to inject errors) and tests, including a stalled-server timeout and a rejection case. See `internal/infra/smtp` for the pattern.
3. **Never call it inside a `tx.Manager.WithinTx` closure.** Make the call from a background job (enqueue in the writing transaction via an event or `jobs.Enqueuer.EnqueueTx`), from a use case after commit, or from a webhook handler.
4. **Config**: add variables to `internal/platform/config` (validated, secrets also via `*_FILE`) and `.env.example`; fail fast in production when required settings are missing.
5. **Wire** in `internal/bootstrap`, injecting the adapter into the command/query handler; tests inject the fake.
6. **Webhooks from the provider**: see the recipe in `docs/extending.md` (`platform/webhook`).
7. `make check`. Record notable choices in an ADR.
