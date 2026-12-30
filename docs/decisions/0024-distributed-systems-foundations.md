# 0024 Built-in distributed systems foundations

- Status: accepted (amends [0008](0008-foundations-only-and-extensions.md))
- Date: 2026-12-30

## Context

To serve as a production-grade reusable backend template aligned with distributed-systems best practices, key reliability and observability primitives (idempotency keys, tracing hooks, outbound circuit breaking/jittered retry, and DLQ inspection/replay) are needed from day one rather than only as prose recipes.

## Decision

We ship four additional foundations by default behind pure `internal/platform/` ports:

1. **Idempotency Keys (`platform/idempotency`, `platform/httpx`, `infra/postgres`, table `idempotency_keys` in `00002_platform.sql`)**: scoped by `(principal_id, key)`, mounted inside `ValidateAndAuthenticate` for opted-in write routes (`POST /v1/notes`), validated with `FuzzParseKey`, crash-recoverable via `locked_until` lease expiry, 1 MiB response cap, allowlisted replay headers (`Content-Type`, `Location`, `ETag`), and automatic release on `5xx`.
2. **OpenTelemetry Tracing (`platform/telemetry`, `infra/otel`)**: zero-overhead no-op by default, wiring W3C propagation, `otelhttp` (skipping health probes), CQRS spans, and `slog` `trace_id`/`span_id` correlation.
3. **Outbound Resilience (`platform/resilience`)**: pure-stdlib `CircuitBreaker`, bounded full-jitter `Retry`, and composable `Policy`. `infra/smtp` uses `CircuitBreaker` alone (avoiding retry amplification inside River's retrying worker).
4. **Redacted DLQ Inspection & Replay (`platform/jobs.Inspector`, `infra/river/dlq.go`, `cmd/app admin jobs`)**: lists discarded jobs without ever exposing raw `Args` payloads (protecting single-use tokens), reports queue stats, and safely re-enqueues discarded jobs by ID.

## Consequences

- Clients can safely retry `POST /v1/notes` (and every newly scaffolded feature's `POST` endpoint) using `Idempotency-Key`.
- Operators can inspect and replay failed background jobs via `app admin jobs {stats,list-failed,retry}` without leaking secrets.
