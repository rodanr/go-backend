# 0023 Tech-agnostic `internal/platform/` and swappable `internal/infra/`

- Status: accepted
- Date: 2026-12-30

## Context

Previously, `internal/platform/` mixed pure domain/application abstractions with concrete infrastructure drivers (`pgx` in `platform/pg`, `platform/events`, `platform/mail`, `platform/ratelimit`, `platform/webhook`, `platform/metrics`; `river` in `platform/jobs`). That locked business features and platform packages directly to PostgreSQL and River.

## Decision

1. **`internal/platform/` is 100% technology-agnostic.** It defines pure ports (`tx.Manager`, `events.Publisher`, `jobs.Enqueuer`, `jobs.Inspector`, `mail.Enqueuer`, `ratelimit.Limiter`, `idempotency.Store`, `webhook.Store`, `telemetry.Tracer`, `resilience`) and standard-library middleware. `internal/archtest` and `golangci-lint` (`depguard`) reject any `pgx`, `river`, `otel/sdk`, or `internal/infra` import inside `internal/platform/`.
2. **`internal/infra/` holds swappable reference adapters**:
   - `internal/infra/postgres/` — `pgxpool`, migrations, deadlock-retrying `tx.Manager` (propagating `pgx.Tx` via `context.Context`, retrying SQLSTATE `40P01` only on the outermost transaction, joining nested transactions), Postgres `ratelimit.Limiter`, `idempotency.Store`, `webhook.Store`, and pool metrics.
   - `internal/infra/river/` — River `jobs.Enqueuer` (fail-closed `EnqueueTx` returning `tx.ErrNoActiveTransaction` outside `WithinTx`), `Runner`, redacted `jobs.Inspector` (DLQ), and queue metrics.
   - `internal/infra/otel/` — OpenTelemetry `telemetry.Tracer`, `otelhttp` middleware (excluding `/livez`/`/readyz`), and `slog` `trace_id`/`span_id` log handler.
   - `internal/infra/smtp/` — SMTP `mail.Sender` wrapped with `resilience.CircuitBreaker`.

## Consequences

- Replacing PostgreSQL, River, SMTP, or OpenTelemetry requires adding an adapter under `internal/infra/` and updating wiring in `internal/bootstrap/`, with zero changes to `domain/`, `ports/`, `app/`, or `platform/`.
- Transactional outbox and mail enqueueing remain strictly atomic and fail closed if invoked outside `tx.Manager.WithinTx`.
