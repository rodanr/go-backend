---
name: add-integration
description: Integrate a third-party API (payments, document parsing, email provider, workflow engine) behind a port with timeouts and a fake. Use when code must call an external service.
allowed-tools: Bash(make test-unit) Bash(make test) Bash(make check)
---

# Add an integration

1. **Port, owned by the consumer.** In the feature that needs it, add a small interface to `internal/<m>/service/ports.go` describing what the use case needs in domain terms (not the vendor's API).
2. **Adapter** in `internal/integrations/<provider>/`: a client with an `http.Client` that has a timeout (never `http.DefaultClient`), context on every call, retries left to the job layer, secrets from config. It imports no business feature. Add `fake.go` (an in-memory implementation with a way to inject errors) and tests, including a stalled-server timeout and a rejection case. See `internal/integrations/smtp` for the pattern.
3. **Never call it inside a transaction or an `Update` closure.** Make the call from a job (enqueue in the writing transaction via an event or `Client.InsertTx`), from a use case after commit, or from a webhook handler.
4. **Config**: add variables to `internal/platform/config` (validated, secrets also via `*_FILE`) and `.env.example`; fail fast in production when required settings are missing.
5. **Wire** in `internal/bootstrap`, injecting the adapter into the service; tests inject the fake.
6. **Webhooks from the provider**: see the recipe in `docs/extending.md` (`platform/webhook`).
7. `make check`. Record notable choices in an ADR.
